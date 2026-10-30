package daemon

import (
	"context"
	"sync"
	"testing"
	"time"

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
	if _, _, closed := obs.state(); !closed {
		t.Fatal("observer kept running next to the controller")
	}
	r.t.Input(&pb.TerminalInput{Session: s1, Data: []byte("ls\r")})
	if in, _, _ := ctl.state(); len(in) != 1 || in[0] != "ls\r" {
		t.Fatalf("input %q", in)
	}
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
