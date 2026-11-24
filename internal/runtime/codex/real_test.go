package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// TestRealAgent talks to a local codex app-server once.
// It stays skipped unless BONFIRE_REAL_AGENTS contains "codex" or "all".
func TestRealAgent(t *testing.T) {
	if !realAgentOn("codex") {
		t.Skip("set BONFIRE_REAL_AGENTS=codex to run")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex is not on PATH")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	dir := t.TempDir()
	init := exec.Command("git", "init")
	init.Dir = dir
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, bytes.TrimSpace(out))
	}

	host := newRealHost(t, dir)
	var runner runtime.Runner
	t.Cleanup(func() {
		if runner != nil {
			id := runner.Ref().NativeID
			if id != "" {
				// A parent with a live fork cannot be deleted. This test does not fork.
				host.deleteThread(id)
			}
			cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer ccancel()
			_ = runner.Close(cctx, true)
		}
		host.kill()
	})

	var err error
	runner, err = New().Open(ctx, host, runtime.OpenReq{
		SessionKey: "real-codex",
		Cwd:        dir,
		Launcher:   runtime.LauncherConfig{Name: "codex", Agent: runtime.KindCodex, Command: []string{"codex"}},
		Options: runtime.SessionOptions{
			Effort:      "low",
			ServiceTier: "default",
		},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if runner.Ref().NativeID == "" {
		t.Fatal("open returned no thread id")
	}

	sent, err := runner.Send(ctx, runtime.TurnInput{Text: "只回复 ok，不要调用工具。"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if sent.Disposition != runtime.DispositionStarted {
		t.Fatalf("disposition = %s", sent.Disposition)
	}

	wire := host.written()
	if !strings.Contains(wire, `"effort":"low"`) || !strings.Contains(wire, `"serviceTier":"default"`) {
		t.Fatal("effort or service tier was not overridden on the wire")
	}
	if strings.Contains(wire, "disabledPluginIds") || strings.Contains(wire, "plugin/list") {
		t.Fatal("real session listed or disabled plugins")
	}

	var messages, deltas []string
	for {
		select {
		case ev, ok := <-runner.Events():
			if !ok {
				t.Fatal("event stream closed before the turn ended")
			}
			switch e := ev.(type) {
			case runtime.TextDeltaEvent:
				deltas = append(deltas, e.Delta)
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant && e.Text != "" {
					messages = append(messages, e.Text)
				}
			case runtime.InteractionOpenedEvent:
				t.Fatalf("unexpected interaction %s", e.Kind)
			case runtime.TurnEndedEvent:
				text := strings.Join(messages, "\n")
				if text == "" {
					text = strings.Join(deltas, "")
				}
				if e.Status != runtime.TurnCompleted {
					t.Fatalf("turn %s: %v", e.Status, e.Error)
				}
				if !strings.Contains(strings.ToLower(text), "ok") {
					t.Fatalf("reply = %q", text)
				}
				return
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for the turn: %v", ctx.Err())
		}
	}
}

func realAgentOn(name string) bool {
	raw := os.Getenv("BONFIRE_REAL_AGENTS")
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';'
	}) {
		if part == name || part == "all" {
			return true
		}
	}
	return false
}

type realHost struct {
	t       *testing.T
	dir     string
	mu      sync.Mutex
	proc    *exec.Cmd
	stdin   io.WriteCloser
	frames  chan runtime.Frame
	seq     uint64
	waiters map[string]chan []byte
	writes  []string
	done    chan struct{}
}

func newRealHost(t *testing.T, dir string) *realHost {
	t.Helper()
	return &realHost{
		t:       t,
		dir:     dir,
		frames:  make(chan runtime.Frame, 1024),
		waiters: map[string]chan []byte{},
		done:    make(chan struct{}),
	}
}

func (h *realHost) Spawn(_ context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	if len(spec.Argv) == 0 {
		return runtime.SpawnResult{}, fmt.Errorf("empty argv")
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = envList(runtime.SanitizeEnv(osEnv(), spec.Env))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return runtime.SpawnResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return runtime.SpawnResult{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return runtime.SpawnResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return runtime.SpawnResult{}, err
	}
	h.mu.Lock()
	h.proc = cmd
	h.stdin = stdin
	h.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		h.scan(stdout, runtime.StreamStdout)
	}()
	go func() {
		defer wg.Done()
		h.scan(stderr, runtime.StreamStderr)
	}()
	go func() {
		err := cmd.Wait()
		wg.Wait()
		payload := runtime.ExitPayload{}
		if err != nil {
			payload.Error = err.Error()
			payload.ExitCode = 1
			if ee, ok := err.(*exec.ExitError); ok {
				payload.ExitCode = ee.ExitCode()
			}
		}
		data, _ := json.Marshal(payload)
		h.push(runtime.StreamExit, data)
		close(h.frames)
		close(h.done)
	}()
	return runtime.SpawnResult{Transport: &realTransport{h: h}, HolderID: "holder-real"}, nil
}

func (h *realHost) scan(r io.Reader, stream runtime.StreamID) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := append([]byte{}, sc.Bytes()...)
		h.note(line)
		h.push(stream, append(line, '\n'))
	}
}

func (h *realHost) note(line []byte) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(line, &msg) != nil || msg.Method != "" || len(msg.ID) == 0 {
		return
	}
	key := strings.Trim(string(msg.ID), `"`)
	h.mu.Lock()
	ch := h.waiters[key]
	h.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- append([]byte(nil), line...):
	default:
	}
}

func (h *realHost) push(stream runtime.StreamID, data []byte) {
	h.mu.Lock()
	h.seq++
	frame := runtime.Frame{Seq: h.seq, Stream: stream, At: time.Now(), Data: data}
	h.mu.Unlock()
	h.frames <- frame
}

func (h *realHost) deleteThread(id string) {
	body, err := json.Marshal(map[string]any{
		"id":     9001,
		"method": "thread/delete",
		"params": map[string]any{"threadId": id},
	})
	if err != nil {
		h.t.Errorf("thread/delete encode: %v", err)
		return
	}
	body = append(body, '\n')
	ch := make(chan []byte, 1)
	h.mu.Lock()
	h.waiters["9001"] = ch
	stdin := h.stdin
	h.mu.Unlock()
	if stdin == nil {
		h.t.Errorf("thread/delete: process stdin is gone, thread %s may still exist", id)
		return
	}
	if err := h.write(body); err != nil {
		h.t.Errorf("thread/delete write: %v (thread %s)", err, id)
		return
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case raw := <-ch:
		var msg struct {
			Error json.RawMessage `json:"error"`
		}
		_ = json.Unmarshal(raw, &msg)
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			h.t.Errorf("thread/delete %s: %s", id, msg.Error)
		}
	case <-timer.C:
		h.t.Errorf("thread/delete timed out for %s", id)
	}
}

func (h *realHost) write(p []byte) error {
	h.mu.Lock()
	w := h.stdin
	h.writes = append(h.writes, string(p))
	h.mu.Unlock()
	if w == nil {
		return fmt.Errorf("stdin closed")
	}
	_, err := w.Write(p)
	return err
}

func (h *realHost) written() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.writes, "\n")
}

func (h *realHost) kill() {
	h.mu.Lock()
	proc := h.proc
	h.mu.Unlock()
	if proc == nil || proc.Process == nil {
		return
	}
	_ = syscall.Kill(-proc.Process.Pid, syscall.SIGKILL)
	_ = proc.Process.Kill()
}

func (h *realHost) Exec(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(spec.Argv) == 0 {
		return nil, fmt.Errorf("empty argv")
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = envList(runtime.SanitizeEnv(osEnv(), spec.Env))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	es := &realExec{
		cmd:    cmd,
		stdin:  stdin,
		lines:  make(chan execLine, 64),
		closed: make(chan struct{}),
	}
	go es.drainErr(stderr)
	go es.readStdout(stdout)
	go func() { _ = cmd.Wait() }()
	go func() {
		select {
		case <-ctx.Done():
			es.kill()
		case <-es.closed:
		}
	}()
	return es, nil
}

type execLine struct {
	line []byte
	err  error
}

type realExec struct {
	cmd    *exec.Cmd
	mu     sync.Mutex
	stdin  io.WriteCloser
	lines  chan execLine
	errBuf bytes.Buffer
	once   sync.Once
	closed chan struct{}
}

func (e *realExec) readStdout(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		e.emit(execLine{line: append([]byte(nil), sc.Bytes()...)})
	}
	err := sc.Err()
	if err == nil {
		err = io.EOF
	}
	e.emit(execLine{err: err})
}

func (e *realExec) emit(res execLine) {
	select {
	case e.lines <- res:
	case <-e.closed:
	}
}

func (e *realExec) drainErr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			e.mu.Lock()
			if e.errBuf.Len() < 1<<16 {
				e.errBuf.Write(buf[:n])
			}
			e.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (e *realExec) Write(ctx context.Context, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	w := e.stdin
	e.mu.Unlock()
	if w == nil {
		return fmt.Errorf("stdin closed")
	}
	_, err := w.Write(p)
	return err
}

func (e *realExec) CloseStdin() error {
	e.mu.Lock()
	w := e.stdin
	e.stdin = nil
	e.mu.Unlock()
	if w == nil {
		return nil
	}
	return w.Close()
}

func (e *realExec) ReadLine(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		e.kill()
		return nil, ctx.Err()
	case res := <-e.lines:
		if res.err != nil {
			return nil, res.err
		}
		return res.line, nil
	}
}

func (e *realExec) Stderr() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.errBuf.Len() == 0 {
		return nil
	}
	return append([]byte(nil), e.errBuf.Bytes()...)
}

func (e *realExec) Close() error {
	e.kill()
	return nil
}

func (e *realExec) kill() {
	e.once.Do(func() {
		if e.cmd != nil && e.cmd.Process != nil {
			_ = syscall.Kill(-e.cmd.Process.Pid, syscall.SIGKILL)
			_ = e.cmd.Process.Kill()
		}
		close(e.closed)
	})
}

func (h *realHost) RunOnce(ctx context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
	if len(spec.Argv) == 0 {
		return nil, nil, 1, fmt.Errorf("empty argv")
	}
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = envList(runtime.SanitizeEnv(osEnv(), spec.Env))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return stdout.Bytes(), stderr.Bytes(), ee.ExitCode(), nil
		}
		return stdout.Bytes(), stderr.Bytes(), 1, err
	}
	return stdout.Bytes(), stderr.Bytes(), code, nil
}

func (h *realHost) LookupBinary(name string) (string, error) { return exec.LookPath(name) }

func (h *realHost) BaseEnv() map[string]string { return runtime.SanitizeEnv(osEnv(), nil) }

func (h *realHost) StateDir() string { return h.dir }

func (h *realHost) InboxDir(sessionID string) string { return h.dir + "/" + sessionID }

func (h *realHost) StoreBlob(_ string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (h *realHost) ReadBlob(_, _ string) (string, []byte, error) {
	return "", nil, os.ErrNotExist
}

func (h *realHost) Now() time.Time { return time.Now() }

type realTransport struct{ h *realHost }

func (rt *realTransport) Write(ctx context.Context, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return rt.h.write(p)
}

func (rt *realTransport) CloseStdin() error {
	rt.h.mu.Lock()
	w := rt.h.stdin
	rt.h.stdin = nil
	rt.h.mu.Unlock()
	if w == nil {
		return nil
	}
	return w.Close()
}

func (rt *realTransport) Frames() <-chan runtime.Frame { return rt.h.frames }

func (rt *realTransport) Ack(uint64) error { return nil }

func (rt *realTransport) HolderVersion() string { return "real" }

func (rt *realTransport) Detach() error { return nil }

func (rt *realTransport) Terminate(_ context.Context, force bool) error {
	if !force {
		_ = rt.CloseStdin()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-rt.h.done:
			return nil
		case <-timer.C:
		}
	}
	rt.h.kill()
	return nil
}

func osEnv() map[string]string {
	out := make(map[string]string)
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

func envList(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}
