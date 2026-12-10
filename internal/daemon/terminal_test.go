package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakeProc is a herdr terminal stream driven by the test.
type fakeProc struct {
	opts herdr.TerminalOptions
	msgs chan herdr.TerminalMessage
	done chan struct{}
	once sync.Once

	mu       sync.Mutex
	inputs   []string
	resizes  [][2]int
	released bool
	closed   bool
}

func (p *fakeProc) Messages() <-chan herdr.TerminalMessage { return p.msgs }
func (p *fakeProc) Done() <-chan struct{}                  { return p.done }
func (p *fakeProc) Err() error                             { return nil }
func (p *fakeProc) Input(b []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inputs = append(p.inputs, string(b))
	return nil
}
func (p *fakeProc) Resize(c, r int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resizes = append(p.resizes, [2]int{c, r})
	return nil
}
func (p *fakeProc) Scroll(int) error { return nil }
func (p *fakeProc) Release() {
	p.mu.Lock()
	p.released = true
	p.mu.Unlock()
	p.end()
}
func (p *fakeProc) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.end()
}
func (p *fakeProc) end() {
	p.once.Do(func() {
		close(p.msgs)
		close(p.done)
	})
}
func (p *fakeProc) frame(full bool, data string) {
	p.msgs <- herdr.TerminalMessage{Type: "terminal.frame", Full: full, Width: 100, Height: 30, Bytes: []byte(data)}
}
func (p *fakeProc) closedWith(reason string) {
	p.msgs <- herdr.TerminalMessage{Type: "terminal.closed", Reason: reason}
	p.end()
}
func (p *fakeProc) state() (inputs []string, released, closed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.inputs...), p.released, p.closed
}

type termRig struct {
	t     *Terminals
	up    *fakeUplink
	procs chan *fakeProc
	now   time.Time
	mu    sync.Mutex
}

func newTermRig(t *testing.T) *termRig {
	t.Helper()
	cfg, _, _ := claudeSetup(t, 0)
	env, _, ctx := newTestEnv(t, cfg)
	if err := env.Attach(ctx, &fakeUplink{}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "session", func() bool { _, _, _, live := env.lookup("claude:s1"); return live })
	r := &termRig{up: &fakeUplink{}, procs: make(chan *fakeProc, 8), now: time.Unix(1000, 0)}
	r.t = NewTerminals(env, nil, "", "", nil, nil)
	r.t.start = func(_ context.Context, o herdr.TerminalOptions) (termProc, error) {
		p := &fakeProc{opts: o, msgs: make(chan herdr.TerminalMessage, 16), done: make(chan struct{})}
		r.procs <- p
		return p, nil
	}
	r.t.size = func(context.Context, string) (int, int, error) { return 100, 30, nil }
	r.t.now = func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now }
	r.t.SetUplink(r.up)
	return r
}

func (r *termRig) proc(t *testing.T) *fakeProc {
	t.Helper()
	select {
	case p := <-r.procs:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no stream started")
		return nil
	}
}

func (r *termRig) frames() []*pb.TerminalFrame {
	var out []*pb.TerminalFrame
	for _, ev := range r.up.snapshot() {
		if f := ev.GetTerminalFrame(); f != nil {
			out = append(out, f)
		}
	}
	return out
}

func (r *termRig) states() []*pb.TerminalState {
	var out []*pb.TerminalState
	for _, ev := range r.up.snapshot() {
		if s := ev.GetTerminalState(); s != nil {
			out = append(out, s)
		}
	}
	return out
}

func control(c, rows uint32) *pb.TerminalOpen {
	return &pb.TerminalOpen{Session: s1, Control: &pb.TerminalSize{Cols: c, Rows: rows}}
}

func TestTerminalObserverMergesFrames(t *testing.T) {
	r := newTermRig(t)
	st, err := r.t.Open(context.Background(), &pb.TerminalOpen{Session: s1})
	if err != nil || st.Mode != pb.TerminalMode_TERMINAL_MODE_MIRROR || st.Cols != 100 {
		t.Fatalf("open %v %v", st, err)
	}
	p := r.proc(t)
	if p.opts.Control || p.opts.Target != "w1:p1" || p.opts.Cols != 100 || p.opts.Rows != 30 {
		t.Fatalf("observer options %+v", p.opts)
	}
	// Frames close together go out as one.
	p.frame(true, "A")
	p.frame(false, "b")
	p.frame(false, "c")
	waitFor(t, "first frame", func() bool { return len(r.frames()) == 1 })
	f := r.frames()[0]
	if !f.Full || string(f.Data) != "Abc" || f.Seq != 1 || f.Epoch == "" || f.Session.SessionId != "claude:s1" {
		t.Fatalf("merged frame %v", f)
	}
	time.Sleep(3 * frameCoalesce)
	p.frame(false, "d")
	waitFor(t, "second frame", func() bool { return len(r.frames()) == 2 })
	if g := r.frames()[1]; g.Full || g.Seq != 2 || g.Epoch != f.Epoch {
		t.Fatalf("second frame %v", g)
	}
	// Input is for drivers only.
	r.t.Input(&pb.TerminalInput{Session: s1, Data: []byte("x")})
	if in, _, _ := p.state(); len(in) != 0 {
		t.Fatal("observer got input")
	}
	r.t.Close("claude:s1")
	if _, _, closed := p.state(); !closed {
		t.Fatal("stream not stopped")
	}
}

func TestTerminalControlAndRelease(t *testing.T) {
	r := newTermRig(t)
	r.t.Open(context.Background(), &pb.TerminalOpen{Session: s1})
	obs := r.proc(t)

	done := make(chan *pb.TerminalState, 1)
	go func() {
		st, err := r.t.Open(context.Background(), control(80, 24))
		if err != nil {
			t.Error(err)
		}
		done <- st
	}()
	ctl := r.proc(t)
	if !ctl.opts.Control || ctl.opts.Takeover || ctl.opts.Cols != 80 {
		t.Fatalf("controller options %+v", ctl.opts)
	}
	ctl.frame(true, "C")
	if st := <-done; st.Mode != pb.TerminalMode_TERMINAL_MODE_CONTROL || st.Cols != 80 {
		t.Fatalf("control %v", st)
	}
	r.t.mu.Lock()
	initialCapacity := cap(r.t.streams[s1.SessionId].input.pending)
	r.t.mu.Unlock()
	if initialCapacity != 0 {
		t.Fatalf("idle controller allocated %d command slots", initialCapacity)
	}
	if _, _, closed := obs.state(); !closed {
		t.Fatal("observer kept running next to the controller")
	}
	r.t.Input(&pb.TerminalInput{Session: s1, Data: []byte("ls\r")})
	waitFor(t, "ordered terminal input", func() bool {
		in, _, _ := ctl.state()
		return len(in) == 1 && in[0] == "ls\r"
	})
	// Another device drives: same controller, new size.
	if st, _ := r.t.Open(context.Background(), control(60, 40)); st.Cols != 60 {
		t.Fatalf("resize %v", st)
	}
	// Back to watching.
	st, err := r.t.Open(context.Background(), &pb.TerminalOpen{Session: s1})
	if err != nil || st.Mode != pb.TerminalMode_TERMINAL_MODE_MIRROR {
		t.Fatalf("release %v %v", st, err)
	}
	if _, released, _ := ctl.state(); !released {
		t.Fatal("controller not released")
	}
	if p := r.proc(t); p.opts.Control {
		t.Fatal("expected an observer after release")
	}
}

func TestTerminalControlBusy(t *testing.T) {
	r := newTermRig(t)
	r.t.Open(context.Background(), &pb.TerminalOpen{Session: s1})
	r.proc(t)
	done := make(chan *pb.TerminalState, 1)
	go func() {
		st, _ := r.t.Open(context.Background(), control(80, 24))
		done <- st
	}()
	r.proc(t).closedWith("terminal attach failed: terminal t1 already has an attached client; retry with --takeover")
	if st := <-done; st.Mode != pb.TerminalMode_TERMINAL_MODE_BUSY {
		t.Fatalf("state %v", st)
	}
	if p := r.proc(t); p.opts.Control {
		t.Fatal("expected to keep watching")
	}
}

func TestTerminalTakeRefusesChangedPane(t *testing.T) {
	r := newTermRig(t)
	r.t.check = func(context.Context, string) (string, error) { return "w1:p2", nil }
	if _, err := r.t.Open(t.Context(), control(80, 24)); refusalOf(err) != pb.Refusal_REFUSAL_PANE_CHANGED {
		t.Fatalf("control while pane changed: %v", err)
	}
	if len(r.procs) != 0 {
		t.Fatal("controller started after the pane changed")
	}
}

func TestTerminalTakenByProgram(t *testing.T) {
	r := newTermRig(t)
	done := make(chan struct{})
	go func() {
		r.t.Open(context.Background(), control(80, 24))
		close(done)
	}()
	ctl := r.proc(t)
	ctl.frame(true, "C")
	<-done
	ctl.closedWith("terminal attach taken over")
	waitFor(t, "taken", func() bool {
		for _, st := range r.states() {
			if st.Mode == pb.TerminalMode_TERMINAL_MODE_TAKEN && st.Reason == "program" {
				return true
			}
		}
		return false
	})
	if p := r.proc(t); p.opts.Control {
		t.Fatal("expected an observer after the takeover")
	}
}

func TestTerminalLeaseAndGoneSession(t *testing.T) {
	r := newTermRig(t)
	r.t.Open(context.Background(), &pb.TerminalOpen{Session: s1})
	p := r.proc(t)
	r.mu.Lock()
	r.now = r.now.Add(termLease / 2)
	r.mu.Unlock()
	r.t.Keepalive([]*pb.SessionRef{s1})
	r.mu.Lock()
	r.now = r.now.Add(termLease - time.Second)
	r.mu.Unlock()
	r.t.sweep(context.Background())
	if _, _, closed := p.state(); closed {
		t.Fatal("expired despite the keepalive")
	}
	r.mu.Lock()
	r.now = r.now.Add(2 * time.Second)
	r.mu.Unlock()
	r.t.sweep(context.Background())
	if _, _, closed := p.state(); !closed {
		t.Fatal("not expired")
	}
	if st := r.states(); len(st) == 0 || st[len(st)-1].Reason != "lease_expired" {
		t.Fatalf("states %v", st)
	}

	st, err := r.t.Open(context.Background(), &pb.TerminalOpen{Session: &pb.SessionRef{EnvId: "native", SessionId: "claude:nope"}})
	if err != nil || st.Mode != pb.TerminalMode_TERMINAL_MODE_ENDED || st.Reason != "session_gone" {
		t.Fatalf("unknown session %v %v", st, err)
	}
}

type slowInputProc struct {
	*fakeProc
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (p *slowInputProc) Input(data []byte) error {
	p.once.Do(func() {
		close(p.started)
		<-p.resume
	})
	return p.fakeProc.Input(data)
}

func TestCodexTerminalQueuesInputAndEndsOnPaneChange(t *testing.T) {
	const pane = "w1:p1"
	ref := &pb.SessionRef{SessionId: "codex:00000000-0000-7000-8000-000000000001"}
	host := newFakeHost()
	host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "codex", Cwd: "/home/me/project"}}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 100, Argv0: "codex"}}}
	host.setScreen(pane, codexScreen(t, "thread_id_composer_border"))
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[tui]\nstatus_line = [\"thread-id\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ad := []agent.Adapter{&codex.Adapter{Home: home}}
	env := NewEnv("native", host, ad, nil)
	action := NewActions(env, &Config{}, ad, "", "", nil)
	checks := 0
	terms := NewTerminals(env, nil, "", "", func(ctx context.Context, sid string) (string, error) {
		checks++
		pane, _, _, err := action.resolvePane(ctx, sid, "", true)
		return pane, err
	}, nil)
	env.onReconcile = terms.wake
	env.reconcile(t.Context())
	up := &fakeUplink{}
	terms.SetUplink(up)
	go terms.Run(t.Context())
	s := &stack{env: env, terms: terms}
	p := &slowInputProc{
		fakeProc: &fakeProc{msgs: make(chan herdr.TerminalMessage, 8), done: make(chan struct{})},
		started:  make(chan struct{}), resume: make(chan struct{}),
	}
	var release sync.Once
	unblock := func() { release.Do(func() { close(p.resume) }) }
	t.Cleanup(unblock)
	terms.start = func(context.Context, herdr.TerminalOptions) (termProc, error) { return p, nil }
	p.frame(true, "terminal")
	st, err := terms.Open(t.Context(), &pb.TerminalOpen{Session: ref, Control: &pb.TerminalSize{Cols: 100, Rows: 30}})
	if err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_CONTROL {
		t.Fatalf("take control: %v, %v", st, err)
	}
	deliver := func(data string) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			s.HandleEvent(t.Context(), &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{Session: ref, Data: []byte(data)}}})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("hub event blocked on the terminal")
		}
	}
	deliver("a")
	select {
	case <-p.started:
	case <-time.After(time.Second):
		t.Fatal("terminal writer did not start")
	}
	deliver("b")
	unblock()
	waitFor(t, "terminal inputs in order", func() bool {
		in, _, _ := p.state()
		return slices.Equal(in, []string{"a", "b"})
	})
	if checks != 1 {
		t.Fatalf("ownership checked %d times, want once at take", checks)
	}
	host.setScreen(pane, "")
	if _, err := terms.Open(t.Context(), &pb.TerminalOpen{Session: ref, Control: &pb.TerminalSize{Cols: 80, Rows: 24}}); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED {
		t.Fatalf("second take without footer: %v", err)
	}
	deliver("still driving")
	want := []string{"a", "b", "still driving"}
	waitFor(t, "original controller still forwards input", func() bool {
		in, _, _ := p.state()
		return slices.Equal(in, want)
	})
	host.setScreen(pane, codexScreen(t, "thread_id_composer_border"))
	host.procs[pane].Foreground[0].PID++
	env.reconcile(t.Context())
	waitFor(t, "terminal ownership refusal", func() bool {
		for _, ev := range up.snapshot() {
			if st := ev.GetTerminalState(); st.GetMode() == pb.TerminalMode_TERMINAL_MODE_ENDED && st.GetReason() == "pane_unverified" {
				return true
			}
		}
		return false
	})
	deliver("c")
	if in, _, _ := p.state(); !slices.Equal(in, want) {
		t.Fatalf("stale stream received %q", in)
	}
}

type terminalPipeErrorProc struct {
	*fakeProc
	writeFailed chan struct{}
}

func (p *terminalPipeErrorProc) Input([]byte) error {
	close(p.writeFailed)
	return io.ErrClosedPipe
}

func TestTerminalTakenDuringInputRestartsObserver(t *testing.T) {
	r := newTermRig(t)
	p := &terminalPipeErrorProc{
		fakeProc:    &fakeProc{msgs: make(chan herdr.TerminalMessage, 8), done: make(chan struct{})},
		writeFailed: make(chan struct{}),
	}
	start := r.t.start
	r.t.start = func(ctx context.Context, o herdr.TerminalOptions) (termProc, error) {
		if o.Control {
			return p, nil
		}
		return start(ctx, o)
	}
	p.frame(true, "controller")
	if st, err := r.t.Open(t.Context(), control(80, 24)); err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_CONTROL {
		t.Fatalf("control = %v, %v", st, err)
	}
	t.Cleanup(func() { r.t.Close(s1.SessionId) })
	go r.t.Run(t.Context())
	r.t.Input(&pb.TerminalInput{Session: s1, Data: []byte("x")})
	select {
	case <-p.writeFailed:
	case <-time.After(time.Second):
		t.Fatal("input did not reach the terminal")
	}
	// Wait until the writer has processed the failed input before delivering
	// herdr's exit message. A resize on the same FIFO provides that ordering.
	r.t.Resize(&pb.TerminalResize{Session: s1, Size: &pb.TerminalSize{Cols: 90, Rows: 30}})
	waitFor(t, "resize or unexpected terminal failure", func() bool {
		p.mu.Lock()
		resized := len(p.resizes) != 0
		p.mu.Unlock()
		return resized || len(r.states()) != 0
	})
	if states := r.states(); len(states) != 0 {
		t.Fatalf("pipe write ended the stream before herdr exited: %v", states)
	}
	p.closedWith("terminal attach taken over")
	observer := r.proc(t)
	if observer.opts.Control || observer.opts.Target != "w1:p1" {
		t.Fatalf("replacement observer options = %+v", observer.opts)
	}
	observer.frame(true, "observer")
	waitFor(t, "observer frame", func() bool {
		for _, frame := range r.frames() {
			if string(frame.Data) == "observer" {
				return true
			}
		}
		return false
	})
	if states := r.states(); len(states) != 1 || states[0].GetMode() != pb.TerminalMode_TERMINAL_MODE_TAKEN || states[0].GetReason() != "program" {
		t.Fatalf("terminal states = %v", states)
	}
}

func TestTerminalCloseCanReopenImmediately(t *testing.T) {
	r := newTermRig(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if st, err := r.t.Open(t.Context(), control(80, 24)); err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_CONTROL {
			t.Errorf("control = %v, %v", st, err)
		}
	}()
	first := r.proc(t)
	first.frame(true, "controller")
	<-done

	s := &stack{env: r.t.env, terms: r.t}
	s.HandleEvent(t.Context(), &pb.Envelope{Body: &pb.Envelope_TerminalClose{TerminalClose: &pb.TerminalClose{Session: s1}}})
	if _, released, closed := first.state(); !released || closed {
		t.Fatalf("client close: released=%t, closed=%t", released, closed)
	}
	if st, err := r.t.Open(t.Context(), &pb.TerminalOpen{Session: s1}); err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_MIRROR {
		t.Fatalf("reopen = %v, %v", st, err)
	}
	second := r.proc(t)
	if _, _, closed := second.state(); closed {
		t.Fatal("closing the old generation closed its replacement")
	}
	r.t.Close(s1.GetSessionId())
}

func TestTerminalPasteSurvivesLockedReconcile(t *testing.T) {
	r := newTermRig(t)
	p := &slowInputProc{
		fakeProc: &fakeProc{msgs: make(chan herdr.TerminalMessage, 8), done: make(chan struct{})},
		started:  make(chan struct{}),
		resume:   make(chan struct{}),
	}
	var release sync.Once
	unblock := func() { release.Do(func() { close(p.resume) }) }
	t.Cleanup(unblock)
	r.t.start = func(context.Context, herdr.TerminalOptions) (termProc, error) { return p, nil }
	p.frame(true, "terminal")
	if st, err := r.t.Open(t.Context(), control(80, 24)); err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_CONTROL {
		t.Fatalf("take control: %v, %v", st, err)
	}
	t.Cleanup(func() { r.t.Close(s1.SessionId) })
	s := &stack{env: r.t.env, terms: r.t}
	paste := strings.Repeat("a123456789", 400)
	const largeChunk = 128
	largePaste := strings.Repeat("0123456789abcdef", (1<<20)/16)
	done := make(chan struct{})
	// Simulate reconcile holding its state lock across a slow read.
	r.t.env.mu.Lock()
	defer r.t.env.mu.Unlock()
	go func() {
		for offset := range len(paste) {
			s.HandleEvent(t.Context(), &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{
				Session: s1, Data: []byte(paste[offset : offset+1]),
			}}})
		}
		for offset := 0; offset < len(largePaste); offset += largeChunk {
			s.HandleEvent(t.Context(), &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{
				Session: s1, Data: []byte(largePaste[offset : offset+largeChunk]),
			}}})
		}
		s.HandleEvent(t.Context(), &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{
			Session: s1, Data: []byte(largePaste[:1_000_000]),
		}}})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("paste blocked the hub event reader")
	}
	select {
	case <-p.started:
	case <-time.After(time.Second):
		t.Fatal("terminal writer waited for the reconcile lock")
	}
	unblock()
	waitFor(t, "entire paste written in order", func() bool {
		got, _, _ := p.state()
		return strings.Join(got, "") == paste+largePaste+largePaste[:1_000_000]
	})
}

func TestTerminalQueueGrowsAfterWrap(t *testing.T) {
	var q terminalQueue
	for i := 1; i <= termInputQueue; i++ {
		q.push(queuedTerminalCommand{bytes: i})
	}
	const drained = 17
	for i := 1; i <= drained; i++ {
		if cmd := q.pop(); cmd.bytes != i {
			t.Fatalf("initial pop = %d, want %d", cmd.bytes, i)
		}
	}
	const last = termInputQueue + drained + 1
	for i := termInputQueue + 1; i <= last; i++ {
		q.push(queuedTerminalCommand{bytes: i})
	}
	for i := drained + 1; i <= last; i++ {
		if cmd := q.pop(); cmd.bytes != i {
			t.Fatalf("pop after growth = %d, want %d", cmd.bytes, i)
		}
	}
	if q.count != 0 || q.bytes != 0 {
		t.Fatalf("drained queue has %d commands and %d bytes", q.count, q.bytes)
	}
}

func TestTerminalDefaultRetakeSkipsCheck(t *testing.T) {
	r := newTermRig(t)
	r.t.check = func(context.Context, string) (string, error) { return "w1:p1", nil }
	result := make(chan error, 1)
	go func() {
		_, err := r.t.Open(t.Context(), control(80, 24))
		result <- err
	}()
	p := r.proc(t)
	p.frame(true, "terminal")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.t.Close(s1.SessionId) })
	r.t.check = func(context.Context, string) (string, error) { return "", context.DeadlineExceeded }
	if st, err := r.t.Open(t.Context(), control(90, 30)); err != nil || st.GetCols() != 90 || st.GetRows() != 30 {
		t.Fatalf("takeover = %v, %v", st, err)
	}
	r.t.checkControllers()
	r.t.Input(&pb.TerminalInput{Session: s1, Data: []byte("still driving")})
	waitFor(t, "original controller still forwards input", func() bool {
		got, _, _ := p.state()
		return slices.Equal(got, []string{"still driving"})
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Equal(p.resizes, [][2]int{{90, 30}}) {
		t.Fatalf("controller resizes = %v", p.resizes)
	}
}

type failingTerminalHost struct {
	*fakeHost
	snapshotErr error
	processErr  error
}

func (h *failingTerminalHost) Snapshot(ctx context.Context) (*herdr.Snapshot, error) {
	if h.snapshotErr != nil {
		return nil, h.snapshotErr
	}
	return h.fakeHost.Snapshot(ctx)
}

func (h *failingTerminalHost) ProcessInfo(ctx context.Context, pane string) (*herdr.ProcessInfo, error) {
	if h.processErr != nil {
		return nil, h.processErr
	}
	return h.fakeHost.ProcessInfo(ctx, pane)
}

func TestTerminalDefaultSurvivesSessionAndSnapshotChanges(t *testing.T) {
	const pane, cwd = "w1:p1", "/home/me/project"
	const oldID = "00000000-0000-7000-8000-000000000001"
	const newID = "00000000-0000-7000-8000-000000000002"
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			var adapter agent.Adapter = &claude.Adapter{ConfigDir: t.TempDir()}
			if kind == "codex" {
				adapter = &codex.Adapter{Home: defaultCodexRollouts(t, cwd, oldID, newID)}
			}
			hint := func(id string) *herdr.AgentSession {
				return &herdr.AgentSession{Agent: kind, Kind: "id", Value: id, Source: "herdr:" + kind}
			}
			host := &failingTerminalHost{fakeHost: newFakeHost()}
			host.snap.Panes = []herdr.Pane{{PaneID: pane, TerminalID: "t1", Agent: kind, Cwd: cwd, AgentSession: hint(oldID)}}
			host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 100, Argv0: kind}}}
			adapters := []agent.Adapter{adapter}
			env := NewEnv("native", host, adapters, nil)
			actions := NewActions(env, &Config{}, adapters, "", "", nil)
			terms := NewTerminals(env, nil, "", "", func(ctx context.Context, sid string) (string, error) {
				pane, _, _, err := actions.resolvePane(ctx, sid, "", true)
				return pane, err
			}, nil)
			up := &fakeUplink{}
			terms.SetUplink(up)
			p := &fakeProc{msgs: make(chan herdr.TerminalMessage, 8), done: make(chan struct{})}
			terms.start = func(context.Context, herdr.TerminalOptions) (termProc, error) { return p, nil }
			env.reconcile(t.Context())
			ref := &pb.SessionRef{SessionId: kind + ":" + oldID}
			p.frame(true, "terminal")
			if st, err := terms.Open(t.Context(), &pb.TerminalOpen{Session: ref, Control: &pb.TerminalSize{Cols: 80, Rows: 24}}); err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_CONTROL {
				t.Fatalf("initial control = %v, %v", st, err)
			}
			t.Cleanup(func() { terms.Close(ref.SessionId) })

			var want []string
			verifyInput := func(data string) {
				t.Helper()
				env.reconcile(t.Context())
				terms.checkControllers()
				terms.Input(&pb.TerminalInput{Session: ref, Data: []byte(data)})
				want = append(want, data)
				waitFor(t, data, func() bool {
					got, _, _ := p.state()
					return slices.Equal(got, want)
				})
			}
			host.processErr = errors.New("process info unavailable")
			verifyInput("input after a missed identification")
			host.processErr = nil
			verifyInput("input after identification recovers")
			host.snapshotErr = errors.New("snapshot unavailable")
			verifyInput("input after a failed snapshot")
			host.snapshotErr = nil
			verifyInput("input after snapshot recovers")
			host.procs[pane].Foreground[0].PID++
			verifyInput("input after a process change in the same terminal")
			// Claude /clear and Codex /new change the reported session ID
			// without replacing the terminal or its attached controller.
			host.snap.Panes[0].AgentSession = hint(newID)
			verifyInput("input after switching conversations")
			if got := env.sessionInPane(pane); got != kind+":"+newID {
				t.Fatalf("pane session = %q", got)
			}
			host.snap.Panes[0].AgentSession = hint(oldID)
			host.snap.Panes[0].TerminalID = "t2"
			env.reconcile(t.Context())
			terms.checkControllers()
			waitFor(t, "controller ends when the terminal is replaced", func() bool {
				for _, ev := range up.snapshot() {
					if st := ev.GetTerminalState(); st.GetMode() == pb.TerminalMode_TERMINAL_MODE_ENDED && st.GetReason() == "session_gone" {
						return true
					}
				}
				return false
			})
		})
	}
}

func TestTerminalQueueGivesStalledWriterGrace(t *testing.T) {
	r := newTermRig(t)
	p := &slowInputProc{
		fakeProc: &fakeProc{msgs: make(chan herdr.TerminalMessage, 8), done: make(chan struct{})},
		started:  make(chan struct{}),
		resume:   make(chan struct{}),
	}
	t.Cleanup(func() { close(p.resume) })
	r.t.start = func(context.Context, herdr.TerminalOptions) (termProc, error) { return p, nil }
	p.frame(true, "terminal")
	if _, err := r.t.Open(t.Context(), control(80, 24)); err != nil {
		t.Fatal(err)
	}
	go r.t.Run(t.Context())
	input := &pb.TerminalInput{Session: s1, Data: []byte("x")}
	r.t.Input(input)
	select {
	case <-p.started:
	case <-time.After(time.Second):
		t.Fatal("no write started")
	}
	for range termInputQueue {
		r.t.Input(input)
	}
	r.t.mu.Lock()
	failure := r.t.streams[s1.SessionId].failure
	r.t.mu.Unlock()
	if failure != "" {
		t.Fatalf("terminal did not give the writer time to drain: %q", failure)
	}
	waitFor(t, "visible failure for the permanently stalled writer", func() bool {
		for _, ev := range r.up.snapshot() {
			if st := ev.GetTerminalState(); st.GetMode() == pb.TerminalMode_TERMINAL_MODE_ENDED && st.GetReason() == "terminal_input_failed" {
				return true
			}
		}
		return false
	})
}
