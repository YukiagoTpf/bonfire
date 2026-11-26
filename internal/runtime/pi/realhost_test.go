package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// TestRealAgent runs one minimal turn against a real Pi binary. It is skipped
// unless BONFIRE_REAL_AGENTS lists "pi" (or "all") and never touches the user's
// configuration: the session lives in a throwaway git repository and the prompt
// is deliberately tiny.
func TestRealAgent(t *testing.T) {
	if !realAgentsEnabled("pi") {
		t.Skip("set BONFIRE_REAL_AGENTS=pi to run against a real Pi binary")
	}
	if _, err := exec.LookPath(defaultBinary); err != nil {
		t.Skipf("pi is not on PATH: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	host := newLocalHost(t)
	ad := New()

	probe, err := ad.Probe(ctx, host, launcher())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !probe.Found || !probe.OK {
		t.Fatalf("Probe: %+v", probe)
	}
	t.Logf("pi %s", probe.Version)

	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "real-pi-1",
		Launcher:   launcher(),
		Cwd:        repo,
		Options:    runtime.SessionOptions{Effort: "off"},
		// Proves Pi accepts the appended-system-prompt file we write, which is
		// what Caps.AppendSystemPrompt promises.
		AppendSystemPrompt: "Answer with lowercase words only.",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = r.Close(context.Background(), true) })
	if r.Ref().NativeID == "" {
		t.Fatalf("Open returned no session id")
	}

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Reply with the single word: ok", When: runtime.WhenNowIfIdle, ClientMsgID: "real-1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	var text string
	var ended runtime.TurnEndedEvent
	deadline := time.After(2 * time.Minute)
loop:
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatal("event stream closed before the turn ended")
			}
			switch e := ev.(type) {
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant {
					text = e.Text
				}
			case runtime.TurnEndedEvent:
				ended = e
				break loop
			}
		case <-deadline:
			t.Fatalf("timed out waiting for the turn (text so far: %q)", text)
		}
	}
	if ended.Status != runtime.TurnCompleted {
		t.Fatalf("turn status = %q (error %+v)", ended.Status, ended.Error)
	}
	if strings.TrimSpace(text) == "" {
		t.Fatalf("no assistant text")
	}
	if ended.Usage == nil || ended.Usage.ContextWindow == 0 {
		t.Fatalf("usage missing context window: %+v", ended.Usage)
	}
	t.Logf("reply %q, %d in / %d out tokens, $%.6f", text, ended.Usage.InputTokens, ended.Usage.OutputTokens, ended.Usage.CostUSD)

	// Fork runs a throwaway Pi on the same session file and must hand back a
	// session whose file already exists (Pi writes session files lazily).
	forkCtx, cancelFork := context.WithTimeout(ctx, 60*time.Second)
	defer cancelFork()
	forked, err := r.Fork(forkCtx, runtime.TurnRef{})
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if forked.NativeID == "" || forked.NativeID == r.Ref().NativeID {
		t.Fatalf("Fork returned %+v (current %v)", forked, r.Ref())
	}
	if r.Ref().NativeID != r.State().Ref.NativeID {
		t.Fatalf("Fork moved the running session")
	}
	t.Logf("forked session %s", forked.NativeID)

	// Pi must accept the session file this adapter wrote itself: open it and check
	// that the copied history is there.
	r2, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey:     "real-pi-fork",
		Launcher:       launcher(),
		Cwd:            repo,
		ResumeNativeID: forked.NativeID,
	})
	if err != nil {
		t.Fatalf("Open(forked session): %v", err)
	}
	if r2.Ref().NativeID != forked.NativeID {
		t.Fatalf("opened %v, want the forked session", r2.Ref())
	}
	copied, err := readSessionEntries(r2.State().HistoryID)
	if err != nil {
		t.Fatalf("read forked session: %v", err)
	}
	if len(copied) == 0 {
		t.Fatal("the forked session has no copied history")
	}
	t.Logf("forked session loads in pi with %d copied entries", len(copied))
	if err := r2.Close(ctx, true); err != nil {
		t.Fatalf("Close forked: %v", err)
	}

	// The session file must exist so Bonfire can resume or import it.
	if _, err := os.Stat(r.State().HistoryID); err != nil {
		t.Fatalf("session file %q: %v", r.State().HistoryID, err)
	}
	if err := r.Close(ctx, false); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func realAgentsEnabled(kind string) bool {
	want := strings.ToLower(strings.TrimSpace(os.Getenv("BONFIRE_REAL_AGENTS")))
	if want == "" {
		return false
	}
	for _, part := range strings.Split(want, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "all" || p == kind {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- local host

// localHost is a minimal runtime.Host that runs the agent as a plain child
// process. It exists so the real-agent test needs no holder; production uses the
// daemon's holder-backed Host.
type localHost struct {
	t        *testing.T
	stateDir string
	inboxDir string
	blobDir  string
	extraEnv map[string]string

	mu   sync.Mutex
	proc []*localProc
}

type localProc struct {
	cmd    *exec.Cmd
	frames chan runtime.Frame

	mu     sync.Mutex
	seq    uint64
	closed bool
}

func newLocalHost(t *testing.T) *localHost {
	t.Helper()
	root := t.TempDir()
	h := &localHost{
		t:        t,
		stateDir: filepath.Join(root, "state"),
		inboxDir: filepath.Join(root, "inbox"),
		blobDir:  filepath.Join(root, "blobs"),
		// Keep the real agent's sessions out of the user's own store.
		extraEnv: map[string]string{"PI_CODING_AGENT_SESSION_DIR": filepath.Join(root, "sessions")},
	}
	for _, d := range []string{h.stateDir, h.inboxDir, h.blobDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	return h
}

func (h *localHost) Spawn(ctx context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	if len(spec.Argv) == 0 {
		return runtime.SpawnResult{}, fmt.Errorf("empty argv")
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	env := runtime.SanitizeEnv(envMap(), spec.Env)
	for k, v := range h.extraEnv {
		env[k] = v
	}
	cmd.Env = make([]string, 0, len(env))
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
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
	p := &localProc{cmd: cmd, frames: make(chan runtime.Frame, 256)}
	go p.pump(runtime.StreamStdout, stdout)
	go p.pump(runtime.StreamStderr, stderr)
	go func() {
		err := cmd.Wait()
		payload, _ := json.Marshal(runtime.ExitPayload{ExitCode: cmd.ProcessState.ExitCode(), Error: errString(err)})
		p.push(runtime.StreamExit, payload)
		close(p.frames)
	}()
	h.mu.Lock()
	h.proc = append(h.proc, p)
	h.mu.Unlock()
	return runtime.SpawnResult{Transport: &localTransport{p: p, stdin: stdin}, HolderID: fmt.Sprintf("local-%d", len(h.proc))}, nil
}

func (h *localHost) RunOnce(ctx context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	env := runtime.SanitizeEnv(envMap(), spec.Env)
	for k, v := range h.extraEnv {
		env[k] = v
	}
	cmd.Env = make([]string, 0, len(env))
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	return []byte(stdout.String()), []byte(stderr.String()), code, err
}

// Exec runs a short-lived interactive child; the adapter uses it to run fork/clone
// in a throwaway Pi process.
func (h *localHost) Exec(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error) {
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	env := runtime.SanitizeEnv(envMap(), spec.Env)
	for k, v := range h.extraEnv {
		env[k] = v
	}
	cmd.Env = make([]string, 0, len(env))
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &localExec{cmd: cmd, stdin: stdin, out: bufio.NewReaderSize(stdout, 64<<10), stderr: &stderr}, nil
}

func (h *localHost) LookupBinary(name string) (string, error) { return exec.LookPath(name) }

func (h *localHost) BaseEnv() map[string]string { return runtime.SanitizeEnv(envMap(), nil) }

func (h *localHost) StateDir() string { return h.stateDir }

func (h *localHost) InboxDir(sessionID string) string {
	return filepath.Join(h.inboxDir, sanitizeName(sessionID))
}

func (h *localHost) StoreBlob(mime string, data []byte) (string, error) {
	name := sanitizeName(strings.ReplaceAll(mime, "/", "_")) + "-" + fmt.Sprint(len(data)) + "-" + fmt.Sprint(time.Now().UnixNano())
	if err := os.WriteFile(filepath.Join(h.blobDir, name), data, 0o644); err != nil {
		return "", err
	}
	return name, nil
}

func (h *localHost) ReadBlob(sessionID, blobID string) (string, []byte, error) {
	data, err := os.ReadFile(filepath.Join(h.blobDir, blobID))
	if err != nil {
		return "", nil, err
	}
	return "", data, nil
}

func (h *localHost) Now() time.Time { return time.Now() }

func (p *localProc) push(stream runtime.StreamID, data []byte) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.seq++
	frame := runtime.Frame{Seq: p.seq, Stream: stream, At: time.Now(), Data: data}
	if stream == runtime.StreamExit {
		p.closed = true
	}
	p.mu.Unlock()
	p.frames <- frame
}

// pump forwards a pipe in chunks, keeping line-sized frames where possible.
func (p *localProc) pump(stream runtime.StreamID, r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			p.push(stream, line)
		}
		if err != nil {
			return
		}
	}
}

type localTransport struct {
	p     *localProc
	stdin io.WriteCloser
}

func (t *localTransport) Write(_ context.Context, p []byte) error {
	_, err := t.stdin.Write(p)
	return err
}

func (t *localTransport) CloseStdin() error { return t.stdin.Close() }

func (t *localTransport) Frames() <-chan runtime.Frame { return t.p.frames }

func (t *localTransport) Ack(uint64) error { return nil }

func (t *localTransport) HolderVersion() string { return "local-test" }

func (t *localTransport) Detach() error { return nil }

func (t *localTransport) Terminate(_ context.Context, force bool) error {
	if force {
		return t.p.cmd.Process.Kill()
	}
	return t.p.cmd.Process.Signal(os.Interrupt)
}

// localExec is a runtime.ExecStream over a plain child process.
type localExec struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *bufio.Reader
	stderr *bytes.Buffer

	mu     sync.Mutex
	closed bool
}

func (e *localExec) Write(_ context.Context, p []byte) error {
	_, err := e.stdin.Write(p)
	return err
}

func (e *localExec) CloseStdin() error { return e.stdin.Close() }

func (e *localExec) ReadLine(ctx context.Context) ([]byte, error) {
	type res struct {
		line []byte
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		line, err := e.out.ReadBytes('\n')
		ch <- res{line: bytes.TrimRight(line, "\r\n"), err: err}
	}()
	select {
	case r := <-ch:
		if len(r.line) == 0 && r.err != nil {
			return nil, r.err
		}
		return r.line, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *localExec) Stderr() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	return bytes.Clone(e.stderr.Bytes())
}

func (e *localExec) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.mu.Unlock()
	_ = e.stdin.Close()
	if e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
	}
	return e.cmd.Wait()
}

func envMap() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
