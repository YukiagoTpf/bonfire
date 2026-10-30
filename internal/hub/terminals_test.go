package hub

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

var (
	phoneA = &Device{ID: "phone-a", Name: "Fold", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}
	phoneB = &Device{ID: "phone-b", Name: "iPad", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}
	viewer = &Device{ID: "viewer", Name: "Guest", Role: pb.DeviceRole_DEVICE_ROLE_LIMITED}
)

// termRig is a hub with one running session and its daemon.
type termRig struct {
	*testHub
	d   *fakeDaemon
	ref *pb.SessionRef
}

func newTermRig(t *testing.T) *termRig {
	t.Helper()
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	ref := &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "claude:a"}
	waitFor(t, "session", func() bool { return th.fleet.session(sessionKey(ref)) != nil })
	return &termRig{testHub: th, d: d, ref: ref}
}

func (r *termRig) frame(t *testing.T, epoch string, seq uint64, full bool, data string) {
	t.Helper()
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_TerminalFrame{TerminalFrame: &pb.TerminalFrame{
		Session: &pb.SessionRef{EnvId: "native", SessionId: "claude:a"}, Epoch: epoch, Seq: seq, Full: full, Cols: 100, Rows: 30, Data: []byte(data),
	}}})
}

func (r *termRig) open(t *testing.T) *pb.TerminalOpen {
	t.Helper()
	select {
	case o := <-r.d.termOpens:
		return o
	case <-time.After(5 * time.Second):
		t.Fatal("no TerminalOpen")
		return nil
	}
}

func (r *termRig) event(t *testing.T) *pb.Envelope {
	t.Helper()
	select {
	case ev := <-r.d.termEvents:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no terminal event at the daemon")
		return nil
	}
}

func (r *termRig) noEvent(t *testing.T) {
	t.Helper()
	select {
	case ev := <-r.d.termEvents:
		t.Fatalf("unexpected event at the daemon: %v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func frameData(m *mirror) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, ev := range m.events {
		if f := ev.GetTerminalFrame(); f != nil {
			out = append(out, string(f.Data))
		}
	}
	return out
}

func lastState(m *mirror) *pb.TerminalState {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.events) - 1; i >= 0; i-- {
		if st := m.events[i].GetTerminalState(); st != nil {
			return st
		}
	}
	return nil
}

func TestTerminalMirrorAndReplay(t *testing.T) {
	r := newTermRig(t)
	a := newMirror()
	if err := r.subscribeTerminal(a, phoneA, r.ref, 0, nil); err != nil {
		t.Fatal(err)
	}
	if o := r.open(t); o.Control != nil {
		t.Fatalf("a watcher must not take control: %v", o)
	}
	if st := lastState(a); st.Mode != pb.TerminalMode_TERMINAL_MODE_MIRROR || st.Cols != 100 {
		t.Fatalf("state %v", st)
	}
	r.frame(t, "e1", 1, true, "full")
	r.frame(t, "e1", 2, false, "d2")
	waitFor(t, "live frames", func() bool { return len(frameData(a)) == 2 })

	// A late watcher gets the full frame and what followed.
	b := newMirror()
	if err := r.subscribeTerminal(b, phoneB, r.ref, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got := frameData(b); len(got) != 2 || got[0] != "full" || got[1] != "d2" {
		t.Fatalf("replay %q", got)
	}
	// A watcher coming back resumes after what it has.
	c := newMirror()
	if err := r.subscribeTerminal(c, phoneB, r.ref, 1, &pb.TerminalSubscribe{Epoch: "e1"}); err != nil {
		t.Fatal(err)
	}
	if got := frameData(c); len(got) != 1 || got[0] != "d2" {
		t.Fatalf("resume %q", got)
	}
	// Changes of a stream the hub does not follow any more are dropped; a
	// new epoch starts with its full frame.
	r.frame(t, "e0", 9, false, "stale")
	r.frame(t, "e2", 1, true, "full2")
	waitFor(t, "new epoch", func() bool { f := frameData(a); return f[len(f)-1] == "full2" })
	for _, f := range frameData(a) {
		if f == "stale" {
			t.Fatal("stale frame relayed")
		}
	}

	r.unsubscribeTerminal(a, r.ref)
	r.unsubscribeTerminal(b, r.ref)
	r.noEvent(t)
	r.unsubscribeTerminal(c, r.ref)
	if ev := r.event(t); ev.GetTerminalClose() == nil {
		t.Fatalf("want TerminalClose, got %v", ev)
	}
}

func TestTerminalControlAndTakeover(t *testing.T) {
	r := newTermRig(t)
	a, b := newMirror(), newMirror()
	if err := r.subscribeTerminal(a, phoneA, r.ref, 0, &pb.TerminalSubscribe{Control: &pb.TerminalSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	r.open(t) // the stream
	if o := r.open(t); o.Control.GetCols() != 80 {
		t.Fatalf("control open %v", o)
	}
	if st := lastState(a); st.Mode != pb.TerminalMode_TERMINAL_MODE_CONTROL || st.DriverDeviceId != phoneA.ID {
		t.Fatalf("driver state %v", st)
	}
	if err := r.subscribeTerminal(b, phoneB, r.ref, 0, nil); err != nil {
		t.Fatal(err)
	}
	if st := lastState(b); st.Mode != pb.TerminalMode_TERMINAL_MODE_MIRROR || st.DriverName != "Fold" {
		t.Fatalf("watcher state %v", st)
	}

	input := func(c sink, s string) {
		r.forwardTerminalEvent(c, r.ref, &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{Session: r.ref, Data: []byte(s)}}})
	}
	input(a, "ls\r")
	if ev := r.event(t); string(ev.GetTerminalInput().GetData()) != "ls\r" {
		t.Fatalf("input %v", ev)
	}
	input(b, "rm\r")
	r.noEvent(t)

	// B takes over; A is told and falls back to watching.
	st, err := r.terminalControl(b, phoneB, &pb.TerminalControl{Session: r.ref, Size: &pb.TerminalSize{Cols: 60, Rows: 40}})
	if err != nil || st.Mode != pb.TerminalMode_TERMINAL_MODE_CONTROL {
		t.Fatalf("takeover %v %v", st, err)
	}
	if o := r.open(t); o.Control.GetCols() != 60 {
		t.Fatalf("resize for the new driver %v", o)
	}
	if st := lastState(a); st.Mode != pb.TerminalMode_TERMINAL_MODE_TAKEN || st.Reason != "device" || st.DriverName != "iPad" {
		t.Fatalf("old driver %v", st)
	}
	input(a, "x")
	r.noEvent(t)

	// Released: back to watching.
	r.releaseTerminal(b, r.ref, 0)
	if o := r.open(t); o.Control != nil {
		t.Fatalf("release must reopen as a watcher: %v", o)
	}
	waitFor(t, "mirror again", func() bool {
		st := lastState(b)
		return st.Mode == pb.TerminalMode_TERMINAL_MODE_MIRROR && st.DriverDeviceId == ""
	})

	// A limited device only watches.
	v := newMirror()
	if err := r.subscribeTerminal(v, viewer, r.ref, 0, &pb.TerminalSubscribe{Control: &pb.TerminalSize{Cols: 80, Rows: 24}}); err == nil {
		t.Fatal("a limited device took control")
	}
}

func TestTerminalReleaseAfterDelay(t *testing.T) {
	r := newTermRig(t)
	a := newMirror()
	r.subscribeTerminal(a, phoneA, r.ref, 0, &pb.TerminalSubscribe{Control: &pb.TerminalSize{Cols: 80, Rows: 24}})
	r.open(t)
	r.open(t)
	// The app went to the background and came back in time.
	r.releaseTerminal(a, r.ref, time.Hour)
	if _, err := r.terminalControl(a, phoneA, &pb.TerminalControl{Session: r.ref, Size: &pb.TerminalSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	r.open(t)
	r.tmu.Lock()
	pending := r.terms[sessionKey(r.ref)].release
	r.tmu.Unlock()
	if pending != nil {
		t.Fatal("taking control again must cancel the release")
	}
}

func TestTerminalDriverDropsThenGrace(t *testing.T) {
	old := termGrace
	termGrace = 400 * time.Millisecond
	t.Cleanup(func() { termGrace = old })
	r := newTermRig(t)
	a := newMirror()
	r.subscribeTerminal(a, phoneA, r.ref, 0, &pb.TerminalSubscribe{Control: &pb.TerminalSize{Cols: 80, Rows: 24}})
	r.open(t)
	r.open(t)
	r.drop(a)
	r.noEvent(t) // not before the grace period ends ...
	if ev := r.event(t); ev.GetTerminalClose() == nil {
		t.Fatalf("want TerminalClose after the grace period, got %v", ev)
	}
}

func TestTerminalBusyAndMachineGone(t *testing.T) {
	r := newTermRig(t)
	r.d.mu.Lock()
	r.d.termReply = func(o *pb.TerminalOpen) *pb.TerminalState {
		if o.Control != nil {
			return &pb.TerminalState{Session: o.Session, Mode: pb.TerminalMode_TERMINAL_MODE_BUSY}
		}
		return &pb.TerminalState{Session: o.Session, Mode: pb.TerminalMode_TERMINAL_MODE_MIRROR, Cols: 100, Rows: 30}
	}
	r.d.mu.Unlock()
	a := newMirror()
	if err := r.subscribeTerminal(a, phoneA, r.ref, 0, &pb.TerminalSubscribe{Control: &pb.TerminalSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	if st := lastState(a); st.Mode != pb.TerminalMode_TERMINAL_MODE_BUSY {
		t.Fatalf("state %v", st)
	}
	r.d.disconnect()
	waitFor(t, "ended", func() bool {
		st := lastState(a)
		return st.Mode == pb.TerminalMode_TERMINAL_MODE_ENDED && st.Reason == "env_offline"
	})
}
