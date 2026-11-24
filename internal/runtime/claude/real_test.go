package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// TestRealClaude drives the installed Claude Code in an empty git repository. It runs
// only when BONFIRE_REAL_AGENTS lists claude (or is "all"); rerun it after each Claude Code
// upgrade. It spends two short turns on the haiku model and leaves the session transcript
// in the user's Claude config directory, like any other session.
func TestRealClaude(t *testing.T) {
	if !realAgentEnabled("claude") {
		t.Skip("set BONFIRE_REAL_AGENTS=claude to run against the installed Claude Code")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	host := newExecHost(t)
	launcher := runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}}
	ad := New()

	probe, err := ad.Probe(ctx, host, launcher)
	if err != nil || !probe.OK {
		t.Fatalf("probe %+v %v", probe, err)
	}
	t.Logf("Claude Code %s", probe.Version)

	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "real-test", Cwd: dir, Launcher: launcher,
		Options: runtime.SessionOptions{Model: "haiku", PermissionMode: "default"},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = r.Close(context.Background(), true)
		}
	})
	ref := r.Ref()
	if models, _ := r.Models(ctx); len(models) == 0 {
		t.Error("no models after the handshake")
	}
	if cmds, _ := r.Commands(ctx); !slices.ContainsFunc(cmds, func(c runtime.Command) bool { return c.Name == "compact" }) {
		t.Errorf("commands lack compact: %d commands", len(cmds))
	}

	// 1. a plain answer
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Reply with just the word: ok"}); err != nil {
		t.Fatal(err)
	}
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	answer := assistantText(evs)
	if len(find[runtime.CheckpointEvent](evs)) == 0 {
		t.Error("no checkpoint during the first turn")
	}
	if end.Status != runtime.TurnCompleted || !strings.Contains(strings.ToLower(answer), "ok") {
		t.Fatalf("turn 1 ended %s (%+v), answer %q", end.Status, end.Error, answer)
	}
	if st := find[runtime.TurnStartedEvent](evs); len(st) != 1 || st[0].Trigger != runtime.TriggerUser || st[0].AgentInitiated {
		t.Errorf("turn 1 start %+v", st)
	}

	// 2. a tool call that asks first in default mode (read-only shell commands such as echo
	// are approved by the CLI itself); the user's own allow rules may still skip the card
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Use the Write tool to create note.txt containing exactly: bonfire-real-test"}); err != nil {
		t.Fatal(err)
	}
	evs = runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		switch ev.(type) {
		case runtime.InteractionOpenedEvent, runtime.TurnEndedEvent:
			return true
		}
		return false
	})
	if op := find[runtime.InteractionOpenedEvent](evs); len(op) == 1 {
		if op[0].Permission == nil || op[0].Permission.ToolName != "Write" || len(op[0].Permission.Options) < 2 {
			t.Fatalf("permission card %+v", op[0])
		}
		t.Logf("permission card: %s", optionLabels(op[0].Permission.Options))
		if err := r.Respond(ctx, op[0].ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
			t.Fatal(err)
		}
		evs = append(evs, until[runtime.TurnEndedEvent](t, ctx, r, nil)...)
	} else {
		t.Log("no permission card: the user's settings allow this write")
	}
	var wrote bool
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		wrote = wrote || !c.IsError
	}
	got, _ := os.ReadFile(filepath.Join(dir, "note.txt"))
	if !wrote || !strings.Contains(string(got), "bonfire-real-test") || find[runtime.TurnEndedEvent](evs)[0].Status != runtime.TurnCompleted {
		t.Errorf("Write did not run: %d completions, file %q", len(find[runtime.ToolCompletedEvent](evs)), got)
	}
	turns := 2

	// 3. stop while a card waits: the card must close and the turn end as interrupted
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Use the Write tool to create stop.txt containing exactly: no"}); err != nil {
		t.Fatal(err)
	}
	evs = runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		switch ev.(type) {
		case runtime.InteractionOpenedEvent, runtime.TurnEndedEvent:
			return true
		}
		return false
	})
	turns++
	if op := find[runtime.InteractionOpenedEvent](evs); len(op) == 1 {
		ir, err := r.Interrupt(ctx)
		if err != nil || ir.Unconfirmed {
			t.Fatalf("Interrupt with a card open: %+v %v", ir, err)
		}
		evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
		cl := find[runtime.InteractionClosedEvent](evs)
		end := find[runtime.TurnEndedEvent](evs)[0]
		if len(cl) != 1 || cl[0].ID != op[0].ID || end.Status != runtime.TurnInterrupted {
			t.Errorf("after interrupt: closed %+v, turn %s", cl, end.Status)
		} else {
			t.Logf("interrupt with a card open: card closed as %s, turn %s", cl[0].Reason, end.Status)
		}
		if _, err := os.Stat(filepath.Join(dir, "stop.txt")); err == nil {
			t.Error("the stopped write happened anyway")
		}
	} else {
		t.Log("no permission card for the second write; interrupt step skipped")
	}

	// 4. close gracefully, then import the transcript the CLI wrote
	if err := r.Close(ctx, false); err != nil {
		t.Fatal(err)
	}
	closed = true
	evs = until[runtime.SessionClosedEvent](t, ctx, r, nil)
	if c := find[runtime.SessionClosedEvent](evs)[0]; c.Reason != runtime.CloseNormal {
		t.Errorf("closed %+v", c)
	}
	list, err := ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: dir, Limit: 5})
	if err != nil || len(list) != 1 || list[0].Ref.NativeID != ref.NativeID {
		t.Fatalf("ListSessions %+v %v", list, err)
	}
	b, err := ad.ReadHistory(ctx, host, ref, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(find[runtime.TurnStartedEvent](b.Events)); n != turns {
		t.Errorf("history has %d turns, want %d", n, turns)
	}
}

func realAgentEnabled(name string) bool {
	for _, v := range strings.Split(os.Getenv("BONFIRE_REAL_AGENTS"), ",") {
		if v = strings.TrimSpace(v); v == name || v == "all" {
			return true
		}
	}
	return false
}

func assistantText(evs []runtime.Event) string {
	var sb strings.Builder
	for _, m := range find[runtime.MessageEvent](evs) {
		if m.Role == runtime.RoleAssistant && m.ParentToolUseID == "" {
			sb.WriteString(m.Text)
		}
	}
	return sb.String()
}

func optionLabels(opts []runtime.PermissionOption) string {
	var s []string
	for _, o := range opts {
		s = append(s, o.ID+"="+o.Label)
	}
	return strings.Join(s, ", ")
}

// execHost is a minimal Host for the real-agent test: the agent runs as a direct child
// with no holder, under the environment the daemon's Host would give it.
type execHost struct {
	t     *testing.T
	env   map[string]string
	state string
	inbox string
	mu    sync.Mutex
	blobs map[string][]byte
}

func newExecHost(t *testing.T) *execHost {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if !strippedVar(k) {
			env[k] = v
		}
	}
	return &execHost{t: t, env: env, state: t.TempDir(), inbox: t.TempDir(), blobs: map[string][]byte{}}
}

// strippedVar mirrors the variables runtime.LaunchSpec says the Host strips: they tie a
// child to the parent agent session or terminal pane.
func strippedVar(k string) bool {
	switch k {
	case "CLAUDECODE", "CLAUDE_PID", "CLAUDE_EFFORT", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID",
		"CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_SSE_PORT":
		return true
	}
	return strings.HasPrefix(k, "HERDR_") || strings.HasPrefix(k, "CLAUDE_CODE_MESSAGING_") || strings.HasPrefix(k, "PI_SESSION_")
}

func (h *execHost) command(ctx context.Context, spec runtime.LaunchSpec) *exec.Cmd {
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	env := h.BaseEnv()
	for k, v := range spec.Env {
		env[k] = v
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return cmd
}

func (h *execHost) Spawn(_ context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	tr, err := startExec(h.command(context.Background(), spec))
	if err != nil {
		return runtime.SpawnResult{}, err
	}
	h.t.Cleanup(tr.kill)
	h.t.Cleanup(func() {
		if n := tr.acks.Load(); n != 0 {
			h.t.Errorf("adapter called Ack %d times; only runtimeenv acks", n)
		}
	})
	return runtime.SpawnResult{Transport: tr, HolderID: "exec-" + tr.id}, nil
}

func (h *execHost) RunOnce(ctx context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
	cmd := h.command(ctx, spec)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), errb.Bytes(), ee.ExitCode(), nil
	}
	return out.Bytes(), errb.Bytes(), 0, err
}

func (h *execHost) LookupBinary(name string) (string, error) { return exec.LookPath(name) }

// Exec is not needed: the Claude adapter reads transcripts directly.
func (h *execHost) Exec(context.Context, runtime.LaunchSpec) (runtime.ExecStream, error) {
	return nil, runtime.ErrUnsupported
}

func (h *execHost) BaseEnv() map[string]string {
	out := make(map[string]string, len(h.env))
	for k, v := range h.env {
		out[k] = v
	}
	return out
}

func (h *execHost) StateDir() string           { return h.state }
func (h *execHost) InboxDir(sid string) string { return h.inbox + string(os.PathSeparator) + sid }
func (h *execHost) Now() time.Time             { return time.Now() }
func (h *execHost) StoreBlob(_ string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:16])
	h.mu.Lock()
	h.blobs[id] = data
	h.mu.Unlock()
	return id, nil
}

func (h *execHost) ReadBlob(_, id string) (string, []byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.blobs[id]; ok {
		return "application/octet-stream", b, nil
	}
	return "", nil, runtime.ErrNotFound
}

// execTransport numbers the child's stdout and stderr lines as holder frames.
type execTransport struct {
	id     string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	frames chan runtime.Frame
	mu     sync.Mutex
	seq    uint64
	wmu    sync.Mutex
	exited chan struct{}
	acks   atomic.Int32
}

func startExec(cmd *exec.Cmd) (*execTransport, error) {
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
	tr := &execTransport{id: randomUUID(), cmd: cmd, stdin: stdin, frames: make(chan runtime.Frame, 256), exited: make(chan struct{})}
	var wg sync.WaitGroup
	wg.Add(2)
	go tr.pump(&wg, stdout, runtime.StreamStdout)
	go tr.pump(&wg, stderr, runtime.StreamStderr)
	go func() {
		wg.Wait()
		err := cmd.Wait()
		p := runtime.ExitPayload{ExitCode: cmd.ProcessState.ExitCode()}
		if err != nil && p.ExitCode < 0 {
			p.Error = err.Error()
		}
		b, _ := json.Marshal(p)
		tr.emit(runtime.StreamExit, b)
		close(tr.frames)
		close(tr.exited)
	}()
	return tr, nil
}

func (tr *execTransport) pump(wg *sync.WaitGroup, r io.Reader, s runtime.StreamID) {
	defer wg.Done()
	br := bufio.NewReader(r)
	for {
		b, err := br.ReadBytes('\n')
		if len(b) > 0 {
			tr.emit(s, b)
		}
		if err != nil {
			return
		}
	}
}

func (tr *execTransport) emit(s runtime.StreamID, b []byte) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.seq++
	tr.frames <- runtime.Frame{Seq: tr.seq, Stream: s, At: time.Now(), Data: b}
}

func (tr *execTransport) Write(_ context.Context, p []byte) error {
	tr.wmu.Lock()
	defer tr.wmu.Unlock()
	_, err := tr.stdin.Write(p)
	return err
}

func (tr *execTransport) CloseStdin() error            { return tr.stdin.Close() }
func (tr *execTransport) Frames() <-chan runtime.Frame { return tr.frames }
func (tr *execTransport) Ack(uint64) error {
	tr.acks.Add(1)
	return nil
}
func (tr *execTransport) HolderVersion() string { return "exec-test" }
func (tr *execTransport) Detach() error         { return errors.New("exec transport cannot detach") }

func (tr *execTransport) Terminate(_ context.Context, force bool) error {
	if force || tr.cmd.Process.Signal(syscall.SIGTERM) != nil {
		return tr.cmd.Process.Kill()
	}
	return nil
}

// kill makes sure the child is gone when the test ends.
func (tr *execTransport) kill() {
	select {
	case <-tr.exited:
	default:
		_ = tr.cmd.Process.Kill()
		select {
		case <-tr.exited:
		case <-time.After(5 * time.Second):
		}
	}
}
