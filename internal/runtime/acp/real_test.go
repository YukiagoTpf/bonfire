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

// realTurn is what one real turn produced on Runner.Events().
type realTurn struct {
	turnIDs []string // every TurnStartedEvent seen while waiting (normally one)
	anchor  string   // NativeAnchor late-bound on the TurnEndedEvent
	reply   string
	status  runtime.TurnStatus
}

// runRealTurn sends in and consumes events until the turn ends, approving any
// permission card with its first allow option. When steer is non-nil it is sent
// once (concurrently, so the event loop keeps draining) after the turn shows a
// tool or a permission card, or two seconds into the turn.
func runRealTurn(t *testing.T, ctx context.Context, r runtime.Runner, in runtime.TurnInput, steer *runtime.TurnInput) realTurn {
	t.Helper()
	res, err := r.Send(ctx, in)
	if err != nil {
		t.Fatalf("Send(%q): %v", in.ClientMsgID, err)
	}
	if res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send(%q) disposition = %q, want started", in.ClientMsgID, res.Disposition)
	}
	var (
		out       realTurn
		reply     strings.Builder
		steerErr  = make(chan error, 1)
		steerSent bool
	)
	sendSteer := func() {
		if steer == nil || steerSent {
			return
		}
		steerSent = true
		go func() {
			sr, err := r.Send(ctx, *steer)
			if err == nil && sr.Disposition != runtime.DispositionSteered {
				err = fmt.Errorf("steer disposition %q", sr.Disposition)
			}
			steerErr <- err
		}()
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for out.status == "" {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for turn %q to end (turns=%v reply=%q)", in.ClientMsgID, out.turnIDs, reply.String())
		case <-timer.C:
			sendSteer()
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatalf("events closed during turn %q", in.ClientMsgID)
			}
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				out.turnIDs = append(out.turnIDs, e.TurnID)
			case runtime.ToolStartedEvent:
				sendSteer()
			case runtime.InteractionOpenedEvent:
				sendSteer()
				if e.Kind == runtime.InteractionPermission && e.Permission != nil {
					opt := ""
					for _, o := range e.Permission.Options {
						if o.Kind == runtime.PermAllowOnce || o.Kind == runtime.PermAllowSession || o.Kind == runtime.PermAllowAlways {
							opt = o.ID
							break
						}
					}
					if opt == "" {
						t.Fatalf("permission card without an allow option: %+v", e.Permission.Options)
					}
					if err := r.Respond(ctx, e.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: opt}}); err != nil {
						t.Fatalf("Respond permission: %v", err)
					}
				}
			case runtime.MessageEvent:
				if e.Role == runtime.RoleAssistant {
					reply.WriteString(e.Text)
				}
			case runtime.TurnEndedEvent:
				if e.Status != runtime.TurnCompleted {
					t.Fatalf("turn %q ended %q err=%+v", in.ClientMsgID, e.Status, e.Error)
				}
				out.status = e.Status
				out.anchor = e.NativeAnchor
			}
		}
	}
	if steer != nil {
		sendSteer()
		if err := <-steerErr; err != nil {
			t.Fatalf("steer during %q: %v", in.ClientMsgID, err)
		}
	}
	out.reply = strings.TrimSpace(reply.String())
	return out
}

// realHistory reads a session's whole history: its TurnIDs, their native anchors, and
// whether the batch says the anchors are positional.
type realHistory struct {
	turnIDs  []string
	anchors  []string
	unstable bool
}

func readRealHistory(t *testing.T, ctx context.Context, ad *Adapter, host runtime.Host, ref runtime.SessionRef, historyID string) realHistory {
	t.Helper()
	var h realHistory
	cursor := ""
	for {
		b, err := ad.ReadHistory(ctx, host, ref, historyID, cursor)
		if err != nil {
			t.Fatalf("ReadHistory: %v", err)
		}
		if b.Reset {
			h = realHistory{}
		}
		h.unstable = b.UnstableAnchors
		for _, ev := range b.Events {
			if ts, ok := ev.(runtime.TurnStartedEvent); ok {
				h.turnIDs = append(h.turnIDs, ts.TurnID)
				if ts.NativeAnchor != "" {
					h.anchors = append(h.anchors, ts.NativeAnchor)
				}
			}
		}
		if len(b.Events) < maxHistoryBatchEvents {
			return h
		}
		cursor = b.Cursor
		historyID = b.HistoryID
	}
}

// runRealSmoke drives one real agent through: two text turns, an attachment-only
// turn, a turn with one mid-turn steer/interjection, then a resumed session with one
// more turn. Contract v4: live TurnIDs are random and unique across the resume; history
// derives its own ("h:<promptId>" with the anchor for Grok, whose live turns late-bind
// the same anchor; positional with UnstableAnchors for Agy).
func runRealSmoke(t *testing.T, ad *Adapter, launcher runtime.LauncherConfig, opts runtime.SessionOptions) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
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
	ref := r.Ref()
	if ref.NativeID == "" {
		t.Fatalf("Open returned empty NativeID")
	}
	historyID := encodeHistoryID(ref.NativeID, projDir)
	t.Logf("[%s] Open OK: ref=%s caps.Images=%v caps.Steer=%v", ad.Kind(), ref.SessionID(), r.Caps().Images, r.Caps().Steer)

	var (
		live        []string
		liveAnchors []string
	)
	record := func(name string, tr realTurn) {
		t.Helper()
		if len(tr.turnIDs) == 0 {
			t.Fatalf("[%s] %s: no TurnStartedEvent", ad.Kind(), name)
		}
		live = append(live, tr.turnIDs...)
		if tr.anchor != "" {
			liveAnchors = append(liveAnchors, tr.anchor)
		}
		t.Logf("[%s] %s: turnIDs=%v anchor=%q reply=%q", ad.Kind(), name, tr.turnIDs, tr.anchor, tr.reply)
	}
	checkHistory := func(phase string) {
		t.Helper()
		h := readRealHistory(t, ctx, ad, host, ref, historyID)
		t.Logf("[%s] %s ReadHistory TurnIDs = %v unstable=%v (live %v)", ad.Kind(), phase, h.turnIDs, h.unstable, live)
		if len(h.turnIDs) == 0 {
			t.Fatalf("[%s] %s: ReadHistory has no turns", ad.Kind(), phase)
		}
		seen := map[string]bool{}
		for _, id := range h.turnIDs {
			if !strings.HasPrefix(id, "h:") || seen[id] {
				t.Fatalf("[%s] %s: history TurnIDs %v: want unique h: ids", ad.Kind(), phase, h.turnIDs)
			}
			seen[id] = true
		}
		switch ad.Kind() {
		case runtime.KindGrok:
			if h.unstable {
				t.Fatalf("[%s] %s: Grok history has positional turns: %v", ad.Kind(), phase, h.turnIDs)
			}
			for _, a := range liveAnchors {
				if !slices.Contains(h.anchors, a) {
					t.Fatalf("[%s] %s: live anchor %q missing from history anchors %v", ad.Kind(), phase, a, h.anchors)
				}
			}
		case runtime.KindAgy:
			if !h.unstable {
				t.Fatalf("[%s] %s: Agy history must set UnstableAnchors", ad.Kind(), phase)
			}
		}
	}

	// 3. Two plain text turns.
	t1 := runRealTurn(t, ctx, r, runtime.TurnInput{ClientMsgID: "smoke-1", Text: "Reply with only: ok"}, nil)
	if t1.reply == "" {
		t.Fatalf("[%s] turn 1 had no reply", ad.Kind())
	}
	record("turn 1", t1)

	// 3b. While the live session is STILL OPEN inside its holder, ReadHistory runs in a
	// separate Host.Exec process (rev4 #8); the next turn proves the holder is unharmed.
	checkHistory("live-holder")
	record("turn 2", runRealTurn(t, ctx, r, runtime.TurnInput{ClientMsgID: "smoke-2", Text: "Reply with only: ok2"}, nil))

	// 4. An attachment-only turn (an image and no text).
	sessionID := ref.SessionID()
	host.seedBlob(sessionID, "img-1", "image/png", makePNG(64, 64))
	imgTurn := runRealTurn(t, ctx, r, runtime.TurnInput{
		ClientMsgID: "smoke-img",
		Attachments: []runtime.Attachment{{BlobID: "img-1", Name: "red.png", Mime: "image/png", Width: 64, Height: 64}},
	}, nil)
	record("attachment-only turn", imgTurn)

	// 5. A turn with one mid-turn steer (Agy: second session/prompt; Grok: _x.ai/interject).
	record("steered turn", runRealTurn(t, ctx, r, runtime.TurnInput{
		ClientMsgID: "smoke-steer",
		Text:        "Run the shell command `sleep 6` (do not skip it), then reply exactly A_DONE.",
	}, &runtime.TurnInput{ClientMsgID: "smoke-steer-msg", When: runtime.WhenSteer, Text: "Also say STEER_OK."}))

	closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = r.Close(closeCtx, false)
	closeCancel()
	for range r.Events() {
	}

	checkHistory("post-close")

	// 6. Resume in a fresh process and run one more turn: its TurnID is new.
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
	resumed := runRealTurn(t, ctx, r2, runtime.TurnInput{ClientMsgID: "smoke-resumed", Text: "Reply with only: ok5"}, nil)
	record("resumed turn", resumed)
	closeCtx2, closeCancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	_ = r2.Close(closeCtx2, false)
	closeCancel2()
	for range r2.Events() {
	}

	checkHistory("post-resume")
	if n := len(live); n != 5 {
		t.Fatalf("[%s] live turns = %v, want 5 (two text, attachment-only, steered, resumed)", ad.Kind(), live)
	}
	seenLive := map[string]bool{}
	for _, id := range live {
		if !strings.HasPrefix(id, "t_") || seenLive[id] {
			t.Fatalf("[%s] live TurnIDs %v: want unique runtime.NewTurnID ids", ad.Kind(), live)
		}
		seenLive[id] = true
	}
	if ad.Kind() == runtime.KindGrok && len(liveAnchors) != len(live) {
		t.Fatalf("[%s] live late-bound anchors %v for turns %v: want one per turn", ad.Kind(), liveAnchors, live)
	}
}

// realTestHost is a minimal test-only runtime.Host backed by os/exec for BONFIRE_REAL_AGENTS.
type realTestHost struct {
	stateDir string
	inboxDir string
	seq      atomic.Int64
	blobMu   sync.Mutex
	blobs    map[string]realBlob
}

type realBlob struct {
	mime string
	data []byte
}

func (h *realTestHost) seedBlob(sessionID, blobID, mime string, data []byte) {
	h.blobMu.Lock()
	defer h.blobMu.Unlock()
	if h.blobs == nil {
		h.blobs = map[string]realBlob{}
	}
	h.blobs[sessionID+"/"+blobID] = realBlob{mime: mime, data: append([]byte(nil), data...)}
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
func (h *realTestHost) ReadBlob(sessionID, blobID string) (string, []byte, error) {
	h.blobMu.Lock()
	defer h.blobMu.Unlock()
	b, ok := h.blobs[sessionID+"/"+blobID]
	if !ok {
		return "", nil, runtime.ErrNotFound
	}
	return b.mime, append([]byte(nil), b.data...), nil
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
