package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// TestRealAgents runs minimal end-to-end smoke tests against real installed agy
// and/or grok binaries when BONFIRE_REAL_AGENTS includes "agy", "grok", or "all".
func TestRealAgents(t *testing.T) {
	raw := strings.TrimSpace(os.Getenv("BONFIRE_REAL_AGENTS"))
	if raw == "" {
		t.Skip("set BONFIRE_REAL_AGENTS=agy,grok|all to run real agent smoke tests")
	}
	want := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			want[p] = true
		}
	}

	if want["all"] || want["agy"] {
		t.Run("agy", func(t *testing.T) {
			runRealSmoke(t, NewAgyAdapter(), runtime.LauncherConfig{
				Name:    "agy",
				Agent:   runtime.KindAgy,
				Command: []string{"agy", "acp"},
			}, runtime.SessionOptions{Model: "gemini-3.8-flash"})
		})
	}
	if want["all"] || want["grok"] {
		t.Run("grok", func(t *testing.T) {
			runRealSmoke(t, NewGrokAdapter(), runtime.LauncherConfig{
				Name:    "grok",
				Agent:   runtime.KindGrok,
				Command: []string{"grok", "agent", "stdio"},
			}, runtime.SessionOptions{})
		})
	}
}

func runRealSmoke(t *testing.T, ad *Adapter, launcher runtime.LauncherConfig, opts runtime.SessionOptions) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// Create an isolated empty git repo in t.TempDir().
	projDir := t.TempDir()
	initCmd := exec.CommandContext(ctx, "git", "-C", projDir, "init", "-q")
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}

	host := newRealTestHost(t)

	// 1. Passive Probe must succeed and satisfy MinVersion without spawning a holder.
	pr, err := ad.Probe(ctx, host, launcher)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !pr.Found || !pr.OK {
		t.Fatalf("Probe not OK: %+v", pr)
	}
	t.Logf("[%s] Probe OK: version=%s (min=%s)", ad.Kind(), pr.Version, pr.MinVersion)

	// 1b. Passive ListSessions via Host.Exec must succeed without spawning a holder.
	if sessions, err := ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: projDir, Limit: 5}); err != nil {
		t.Fatalf("ListSessions via Host.Exec: %v", err)
	} else {
		t.Logf("[%s] ListSessions via Host.Exec OK: count=%d", ad.Kind(), len(sessions))
	}

	// 2. Open live session.
	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "real-smoke-" + string(ad.Kind()),
		Launcher:   launcher,
		Cwd:        projDir,
		Options:    opts,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer closeCancel()
		_ = r.Close(closeCtx, false)
	}()

	if r.Ref().NativeID == "" {
		t.Fatalf("Open returned empty NativeID")
	}
	t.Logf("[%s] Open OK: ref=%s caps.Images=%v caps.Steer=%v", ad.Kind(), r.Ref().SessionID(), r.Caps().Images, r.Caps().Steer)

	// 3. Minimal shortest turn.
	res, err := r.Send(ctx, runtime.TurnInput{
		ClientMsgID: "smoke-1",
		When:        runtime.WhenNowIfIdle,
		Text:        "Reply with only: ok",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send disposition = %q, want started", res.Disposition)
	}

	var (
		sawStart    bool
		sawEnd      bool
		boundHistID string
		liveTurn1ID string
		reply       strings.Builder
	)
	for !sawEnd {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for TurnEndedEvent (sawStart=%v reply=%q)", sawStart, reply.String())
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatalf("events closed before TurnEndedEvent")
			}
			switch e := ev.(type) {
			case runtime.SessionBoundEvent:
				boundHistID = e.HistoryID
			case runtime.TurnStartedEvent:
				sawStart = true
				liveTurn1ID = e.TurnID
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant {
					reply.WriteString(e.Text)
				}
			case runtime.TurnEndedEvent:
				if e.Status != runtime.TurnCompleted {
					t.Fatalf("TurnEndedEvent status=%q err=%+v", e.Status, e.Error)
				}
				sawEnd = true
			}
		}
	}
	if !sawStart || strings.TrimSpace(reply.String()) == "" || liveTurn1ID == "" {
		t.Fatalf("incomplete smoke turn: sawStart=%v turn1=%q reply=%q", sawStart, liveTurn1ID, reply.String())
	}
	t.Logf("[%s] Turn 1 completed: turnID=%q reply=%q historyID=%s", ad.Kind(), liveTurn1ID, strings.TrimSpace(reply.String()), boundHistID)

	// 4. While the live session is STILL OPEN inside its holder, run ReadHistory in a
	// separate Host.Exec process using the encoded HistoryID (skipping session/list),
	// then run a second turn on the still-open holder to prove concurrent load did not
	// corrupt or lock the live session (rev4 #8).
	ref := r.Ref()
	liveBatch, err := ad.ReadHistory(ctx, host, ref, boundHistID, "")
	if err != nil {
		t.Fatalf("[%s] live-holder ReadHistory via Host.Exec: %v", ad.Kind(), err)
	}
	var liveStarts, liveMsgs int
	var liveHistIDs []string
	for _, ev := range liveBatch.Events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			liveStarts++
			liveHistIDs = append(liveHistIDs, e.TurnID)
		case runtime.MessageEvent:
			liveMsgs++
		}
	}
	if liveStarts < 1 || liveMsgs < 2 || liveHistIDs[0] != liveTurn1ID {
		t.Fatalf("[%s] live-holder ReadHistory mismatch: starts=%d msgs=%d histIDs=%v want[0]=%q", ad.Kind(), liveStarts, liveMsgs, liveHistIDs, liveTurn1ID)
	}
	t.Logf("[%s] live-holder ReadHistory OK: turns=%d msgs=%d turnIDs=%v cursor=%s", ad.Kind(), liveStarts, liveMsgs, liveHistIDs, liveBatch.Cursor)

	// 5. Run Turn 2 on the still-open live session.
	if _, err := r.Send(ctx, runtime.TurnInput{
		ClientMsgID: "smoke-2",
		When:        runtime.WhenNowIfIdle,
		Text:        "Reply with only: ok2",
	}); err != nil {
		t.Fatalf("[%s] Send turn 2 after live ReadHistory: %v", ad.Kind(), err)
	}
	var sawEnd2 bool
	var liveTurn2ID string
	var reply2 strings.Builder
	for !sawEnd2 {
		select {
		case <-ctx.Done():
			t.Fatalf("[%s] timed out waiting for Turn 2 end", ad.Kind())
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatalf("[%s] events closed before Turn 2 end", ad.Kind())
			}
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				liveTurn2ID = e.TurnID
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant {
					reply2.WriteString(e.Text)
				}
			case runtime.TurnEndedEvent:
				if e.Status != runtime.TurnCompleted {
					t.Fatalf("[%s] Turn 2 status=%q err=%+v", ad.Kind(), e.Status, e.Error)
				}
				sawEnd2 = true
			}
		}
	}
	t.Logf("[%s] Turn 2 completed after live ReadHistory: turnID=%q reply=%q", ad.Kind(), liveTurn2ID, strings.TrimSpace(reply2.String()))

	// 6. Close the session and verify post-close ReadHistory returns the EXACT same
	// TurnIDs as live Turns 1 & 2 (rev5 #1).
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = r.Close(closeCtx, false)
	closeCancel()

	batch, err := ad.ReadHistory(ctx, host, ref, ref.NativeID, "")
	if err != nil {
		t.Fatalf("ReadHistory via Host.Exec: %v", err)
	}
	var histIDs []string
	var histMsgs int
	for _, ev := range batch.Events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			histIDs = append(histIDs, e.TurnID)
		case runtime.MessageEvent:
			histMsgs++
		}
	}
	if len(histIDs) != 2 || histMsgs < 4 || histIDs[0] != liveTurn1ID || histIDs[1] != liveTurn2ID {
		t.Fatalf("[%s] post-close ReadHistory TurnID mismatch: histIDs=%v msgs=%d, want [%q %q]", ad.Kind(), histIDs, histMsgs, liveTurn1ID, liveTurn2ID)
	}
	t.Logf("[%s] post-close ReadHistory via Host.Exec OK: turnIDs=%v msgs=%d cursor=%s", ad.Kind(), histIDs, histMsgs, batch.Cursor)

	// 7. Resume the session in a fresh process (via session/load) and run Turn 3; verify
	// resumed Turn 3's TurnID continues cleanly and matches post-close ReadHistory (rev5 #1).
	r2, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey:     "real-smoke-resume-" + string(ad.Kind()),
		Launcher:       launcher,
		Cwd:            projDir,
		Options:        opts,
		ResumeNativeID: ref.NativeID,
	})
	if err != nil {
		t.Fatalf("[%s] Open(ResumeNativeID): %v", ad.Kind(), err)
	}
	defer func() {
		cc, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer ccancel()
		_ = r2.Close(cc, false)
	}()
	if _, err := r2.Send(ctx, runtime.TurnInput{
		ClientMsgID: "smoke-3",
		When:        runtime.WhenNowIfIdle,
		Text:        "Reply with only: ok3",
	}); err != nil {
		t.Fatalf("[%s] Send turn 3 on resumed session: %v", ad.Kind(), err)
	}
	var sawEnd3 bool
	var liveTurn3ID string
	var reply3 strings.Builder
	for !sawEnd3 {
		select {
		case <-ctx.Done():
			t.Fatalf("[%s] timed out waiting for Turn 3 end", ad.Kind())
		case ev, ok := <-r2.Events():
			if !ok {
				t.Fatalf("[%s] resumed events closed before Turn 3 end", ad.Kind())
			}
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				liveTurn3ID = e.TurnID
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant {
					reply3.WriteString(e.Text)
				}
			case runtime.TurnEndedEvent:
				if e.Status != runtime.TurnCompleted {
					t.Fatalf("[%s] Turn 3 status=%q err=%+v", ad.Kind(), e.Status, e.Error)
				}
				sawEnd3 = true
			}
		}
	}
	closeCtx2, closeCancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	_ = r2.Close(closeCtx2, false)
	closeCancel2()

	batch3, err := ad.ReadHistory(ctx, host, ref, boundHistID, "")
	if err != nil {
		t.Fatalf("[%s] post-resume ReadHistory: %v", ad.Kind(), err)
	}
	var hist3IDs []string
	for _, ev := range batch3.Events {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			hist3IDs = append(hist3IDs, ts.TurnID)
		}
	}
	wantAll := []string{liveTurn1ID, liveTurn2ID, liveTurn3ID}
	if !slices.Equal(hist3IDs, wantAll) {
		t.Fatalf("[%s] resumed ReadHistory TurnIDs = %v, want exact live match %v", ad.Kind(), hist3IDs, wantAll)
	}
	t.Logf("[%s] Resumed Turn 3 + ReadHistory TurnID exact match OK: %v reply3=%q", ad.Kind(), hist3IDs, strings.TrimSpace(reply3.String()))
}

// realTestHost is a minimal test-only runtime.Host backed by os/exec for BONFIRE_REAL_AGENTS.
type realTestHost struct {
	stateDir string
	inboxDir string
	seq      atomic.Int64
}

func newRealTestHost(t *testing.T) *realTestHost {
	t.Helper()
	root := t.TempDir()
	s := filepath.Join(root, "state")
	i := filepath.Join(root, "inbox")
	_ = os.MkdirAll(s, 0o755)
	_ = os.MkdirAll(i, 0o755)
	return &realTestHost{stateDir: s, inboxDir: i}
}

func (h *realTestHost) BaseEnv() map[string]string {
	ambient := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			ambient[k] = v
		}
	}
	return runtime.SanitizeEnv(ambient, nil)
}

func mapToEnvSlice(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}

func (h *realTestHost) Spawn(_ context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = mapToEnvSlice(runtime.SanitizeEnv(h.BaseEnv(), spec.Env))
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
	tr := newStdioTransport(cmd, stdin, stdout, stderr)
	id := fmt.Sprintf("real-holder-%d", h.seq.Add(1))
	return runtime.SpawnResult{Transport: tr, HolderID: id}, nil
}

func (h *realTestHost) RunOnce(ctx context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = mapToEnvSlice(runtime.SanitizeEnv(h.BaseEnv(), spec.Env))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
			err = nil
		}
	}
	return stdout.Bytes(), stderr.Bytes(), code, err
}

func (h *realTestHost) Exec(ctx context.Context, spec runtime.LaunchSpec) (runtime.ExecStream, error) {
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = mapToEnvSlice(runtime.SanitizeEnv(h.BaseEnv(), spec.Env))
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
	es := &stdioExecStream{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdout, 256<<10),
		done:   make(chan struct{}),
	}
	go func() {
		defer close(es.done)
		buf := make([]byte, 4096)
		for {
			n, rerr := stderr.Read(buf)
			if n > 0 {
				es.errMu.Lock()
				es.stderrBuf.Write(buf[:n])
				es.errMu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	return es, nil
}

type stdioExecStream struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	writeMu   sync.Mutex
	errMu     sync.Mutex
	stderrBuf bytes.Buffer
	closeOnce sync.Once
	done      chan struct{}
}

func (s *stdioExecStream) Write(_ context.Context, p []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.stdin.Write(p)
	return err
}

func (s *stdioExecStream) CloseStdin() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.stdin.Close()
}

func (s *stdioExecStream) ReadLine(ctx context.Context) ([]byte, error) {
	type res struct {
		line []byte
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		line, err := s.stdout.ReadBytes('\n')
		line = bytes.TrimRight(line, "\r\n")
		if len(line) > 0 && errors.Is(err, io.EOF) {
			err = nil
		}
		ch <- res{line: line, err: err}
	}()
	select {
	case r := <-ch:
		return r.line, r.err
	case <-ctx.Done():
		_ = s.Close()
		return nil, ctx.Err()
	}
}

func (s *stdioExecStream) Stderr() []byte {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	b := s.stderrBuf.Bytes()
	if len(b) == 0 {
		return nil
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}

func (s *stdioExecStream) Close() error {
	s.closeOnce.Do(func() {
		_ = s.CloseStdin()
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		_ = s.cmd.Wait()
		select {
		case <-s.done:
		case <-time.After(500 * time.Millisecond):
		}
	})
	return nil
}

func (h *realTestHost) LookupBinary(name string) (string, error) { return exec.LookPath(name) }
func (h *realTestHost) StateDir() string                         { return h.stateDir }
func (h *realTestHost) InboxDir(string) string                   { return h.inboxDir }
func (h *realTestHost) StoreBlob(string, []byte) (string, error) { return "", runtime.ErrUnsupported }
func (h *realTestHost) ReadBlob(string, string) (string, []byte, error) {
	return "", nil, runtime.ErrUnsupported
}
func (h *realTestHost) Now() time.Time { return time.Now().UTC() }

type stdioTransport struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex
	frames  chan runtime.Frame
	seq     atomic.Uint64
	done    chan struct{}
}

func newStdioTransport(cmd *exec.Cmd, stdin io.WriteCloser, stdout, stderr io.ReadCloser) *stdioTransport {
	st := &stdioTransport{
		cmd:    cmd,
		stdin:  stdin,
		frames: make(chan runtime.Frame, 256),
		done:   make(chan struct{}),
	}
	var wg sync.WaitGroup
	wg.Add(2)
	pump := func(r io.Reader, stream runtime.StreamID) {
		defer wg.Done()
		br := bufio.NewReaderSize(r, 256<<10)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				st.frames <- runtime.Frame{
					Seq:    st.seq.Add(1),
					Stream: stream,
					At:     time.Now().UTC(),
					Data:   line,
				}
			}
			if err != nil {
				return
			}
		}
	}
	go pump(stdout, runtime.StreamStdout)
	go pump(stderr, runtime.StreamStderr)
	go func() {
		defer close(st.done)
		defer close(st.frames)
		err := cmd.Wait()
		wg.Wait()
		ep := runtime.ExitPayload{}
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				ep.ExitCode = exitErr.ExitCode()
			} else {
				ep.ExitCode = -1
			}
			ep.Error = err.Error()
		}
		b, _ := json.Marshal(ep)
		st.frames <- runtime.Frame{
			Seq:    st.seq.Add(1),
			Stream: runtime.StreamExit,
			At:     time.Now().UTC(),
			Data:   b,
		}
	}()
	return st
}

func (t *stdioTransport) Write(_ context.Context, p []byte) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_, err := t.stdin.Write(p)
	return err
}

func (t *stdioTransport) CloseStdin() error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.stdin.Close()
}

func (t *stdioTransport) Frames() <-chan runtime.Frame { return t.frames }
func (t *stdioTransport) Ack(uint64) error             { return nil }
func (t *stdioTransport) HolderVersion() string        { return "real-test-1" }
func (t *stdioTransport) Detach() error                { return nil }

func (t *stdioTransport) Terminate(ctx context.Context, force bool) error {
	_ = t.CloseStdin()
	if !force {
		select {
		case <-t.done:
			return nil
		case <-time.After(1500 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
	return nil
}
