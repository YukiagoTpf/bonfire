package hub

import (
	"context"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Terminal streams (docs/protocol.md §9, docs/architecture.md §8.4).
const (
	terminalTopic = "terminal/"
	// Keepalives to daemons for the streams still wanted; the daemon gives
	// up after 75 s without one.
	termKeepaliveEvery = 20 * time.Second
	// Past this, the replay buffer is dropped until the next full frame.
	// The daemon sends one after 256 KB of changes.
	termBufferMax = 4 << 20
)

// termGrace is how long a driver whose connection dropped keeps the pane
// (a variable for tests).
var termGrace = 25 * time.Second

// term is one session's stream as the hub relays it.
type term struct {
	ref *pb.SessionRef
	// op serializes changes of mode, which wait for the daemon.
	op sync.Mutex

	// Guarded by Hub.tmu:
	subs   map[sink]*termSub
	open   bool // the daemon runs the stream
	mode   pb.TerminalMode
	epoch  string
	frames []*pb.TerminalFrame // the last full frame and the changes since
	size   int
	cols   uint32
	rows   uint32
	// The device that drives, and its connection.
	driver    *Device
	driverC   sink
	release   *time.Timer
	releaseOf sink // connection whose release is pending
}

// termSub is one watcher. Live frames go only to ready watchers: a new one
// first gets the replay.
type termSub struct {
	dev   *Device
	ready bool
}

// parseTerminalTopic reads "terminal/<machine>/<env>/<session>".
func parseTerminalTopic(topic string) (*pb.SessionRef, bool) {
	ref := splitKey(strings.TrimPrefix(topic, terminalTopic))
	ok := validID(ref.MachineId) && validID(ref.EnvId) && validID(ref.SessionId)
	return ref, ok
}

// stateFor is the stream's state as one subscriber sees it.
func (t *term) stateFor(c sink) *pb.TerminalState {
	st := &pb.TerminalState{Session: proto.Clone(t.ref).(*pb.SessionRef), Mode: t.mode, Cols: t.cols, Rows: t.rows}
	if t.driver != nil {
		st.DriverDeviceId, st.DriverName = t.driver.ID, t.driver.Name
		if t.driverC == c {
			st.Mode = pb.TerminalMode_TERMINAL_MODE_CONTROL
		} else {
			st.Mode = pb.TerminalMode_TERMINAL_MODE_MIRROR
		}
	}
	return st
}

func termEvent(st *pb.TerminalState) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: st}}
}

// subscribeTerminal adds a watcher, starting the daemon's stream if needed,
// and replays what the client is missing (docs/protocol.md §9.1).
func (h *Hub) subscribeTerminal(c sink, dev *Device, ref *pb.SessionRef, since uint64, ts *pb.TerminalSubscribe) error {
	key := sessionKey(ref)
	h.mu.Lock()
	known := h.sessions[key] != nil
	h.mu.Unlock()
	if !known {
		return errNotFound("session")
	}
	if ts.GetControl() != nil && dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return protocol.Errorf(protocol.CodeForbidden, "this device may not take over terminals")
	}

	h.tmu.Lock()
	t := h.terms[key]
	if t == nil {
		t = &term{ref: proto.Clone(ref).(*pb.SessionRef), subs: map[sink]*termSub{}}
		h.terms[key] = t
	}
	// Joining first keeps the stream from being closed under us.
	t.subs[c] = &termSub{dev: dev}
	h.tmu.Unlock()

	t.op.Lock()
	defer t.op.Unlock()
	h.tmu.Lock()
	open := t.open
	h.tmu.Unlock()
	if !open {
		if err := h.openTerminal(t, nil, false); err != nil {
			h.tmu.Lock()
			delete(t.subs, c)
			h.tmu.Unlock()
			h.closeTerminal(t)
			return err
		}
	}
	busy := false
	if size := ts.GetControl(); size != nil {
		err := h.controlLocked(t, c, dev, size, ts.GetForce())
		if pe, ok := err.(*protocol.Error); ok && pe.Msg.GetCode() == protocol.CodeAttachBusy {
			busy = true
		} else if err != nil {
			return err
		}
	}

	h.tmu.Lock()
	defer h.tmu.Unlock()
	start := 0
	if ts.GetEpoch() != "" && ts.GetEpoch() == t.epoch && len(t.frames) > 0 && since >= t.frames[0].Seq {
		for start < len(t.frames) && t.frames[start].Seq <= since {
			start++
		}
	}
	st := t.stateFor(c)
	if busy {
		st.Mode = pb.TerminalMode_TERMINAL_MODE_BUSY
	}
	c.push(termEvent(st))
	for _, f := range t.frames[start:] {
		c.push(&pb.Envelope{Body: &pb.Envelope_TerminalFrame{TerminalFrame: f}})
	}
	if sub := t.subs[c]; sub != nil {
		sub.ready = true
	}
	return nil
}

// openTerminal asks the daemon to run the stream in a mode. The caller
// holds t.op.
func (h *Hub) openTerminal(t *term, size *pb.TerminalSize, force bool) error {
	h.mu.Lock()
	d := h.daemons[t.ref.MachineId]
	h.mu.Unlock()
	if d != nil && !protocol.HasCap(d.caps, protocol.CapTerminal) {
		h.tmu.Lock()
		t.mode = pb.TerminalMode_TERMINAL_MODE_UNSUPPORTED
		h.tmu.Unlock()
		return nil
	}
	reply, err := h.forward(t.ref.MachineId, t.ref.EnvId, &pb.Envelope{Body: &pb.Envelope_TerminalOpen{TerminalOpen: &pb.TerminalOpen{
		Session: t.ref, Control: size, Force: force,
	}}}, callTimeout)
	if err != nil {
		return err
	}
	st := reply.GetTerminalState()
	if st == nil {
		return protocol.Errorf(protocol.CodeInternal, "machine sent no terminal state")
	}
	h.tmu.Lock()
	defer h.tmu.Unlock()
	switch st.Mode {
	case pb.TerminalMode_TERMINAL_MODE_MIRROR, pb.TerminalMode_TERMINAL_MODE_CONTROL:
		t.open, t.mode, t.cols, t.rows = true, pb.TerminalMode_TERMINAL_MODE_MIRROR, st.Cols, st.Rows
	case pb.TerminalMode_TERMINAL_MODE_BUSY:
		t.open = true // the daemon keeps observing
	case pb.TerminalMode_TERMINAL_MODE_UNSUPPORTED:
		t.open, t.mode = false, st.Mode
	case pb.TerminalMode_TERMINAL_MODE_ENDED:
		h.endTerminalLocked(t, st.Reason)
		return protocol.Errorf(protocol.CodeNotFound, "the session is not running")
	}
	if st.Mode == pb.TerminalMode_TERMINAL_MODE_BUSY {
		return &protocol.Error{Msg: &pb.Error{Code: protocol.CodeAttachBusy, Message: "a program on the computer holds the terminal"}}
	}
	return nil
}

// controlLocked makes c's device the driver. The caller holds t.op.
func (h *Hub) controlLocked(t *term, c sink, dev *Device, size *pb.TerminalSize, force bool) error {
	if size.GetCols() == 0 || size.GetRows() == 0 {
		return protocol.Errorf(protocol.CodeInvalid, "terminal size missing")
	}
	h.tmu.Lock()
	if t.release != nil && t.releaseOf != nil && t.driver != nil && t.driver.ID == dev.ID {
		// Back within the delay: keep driving.
		t.release.Stop()
		t.release, t.releaseOf = nil, nil
	}
	h.tmu.Unlock()
	if err := h.openTerminal(t, size, force); err != nil {
		return err
	}
	h.tmu.Lock()
	defer h.tmu.Unlock()
	prev := t.driverC
	t.driver, t.driverC, t.cols, t.rows = dev, c, size.Cols, size.Rows
	if prev != nil && prev != c {
		if _, still := t.subs[prev]; still {
			st := t.stateFor(prev)
			st.Mode, st.Reason = pb.TerminalMode_TERMINAL_MODE_TAKEN, "device"
			prev.push(termEvent(st))
		}
	}
	for s, sub := range t.subs {
		if sub.ready && (s != prev || prev == c) {
			s.push(termEvent(t.stateFor(s)))
		}
	}
	return nil
}

// terminalControl handles TerminalControl from a subscriber.
func (h *Hub) terminalControl(c sink, dev *Device, m *pb.TerminalControl) (*pb.TerminalState, error) {
	if dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return nil, protocol.Errorf(protocol.CodeForbidden, "this device may not take over terminals")
	}
	h.tmu.Lock()
	t := h.terms[sessionKey(m.GetSession())]
	_, subscribed := t.subscribed(c)
	h.tmu.Unlock()
	if !subscribed {
		return nil, protocol.Errorf(protocol.CodeInvalid, "subscribe to the terminal first")
	}
	t.op.Lock()
	defer t.op.Unlock()
	if err := h.controlLocked(t, c, dev, m.GetSize(), m.GetForce()); err != nil {
		return nil, err
	}
	h.tmu.Lock()
	defer h.tmu.Unlock()
	return t.stateFor(c), nil
}

func (t *term) subscribed(c sink) (*Device, bool) {
	if t == nil {
		return nil, false
	}
	sub, ok := t.subs[c]
	if !ok {
		return nil, false
	}
	return sub.dev, true
}

// releaseTerminal gives the pane back, now or after a delay.
func (h *Hub) releaseTerminal(c sink, ref *pb.SessionRef, after time.Duration) {
	h.tmu.Lock()
	t := h.terms[sessionKey(ref)]
	if t == nil || t.driverC != c {
		h.tmu.Unlock()
		return
	}
	h.scheduleReleaseLocked(t, c, after)
	h.tmu.Unlock()
}

// scheduleReleaseLocked arranges for c's control to end. The caller holds
// h.tmu.
func (h *Hub) scheduleReleaseLocked(t *term, c sink, after time.Duration) {
	if t.release != nil {
		t.release.Stop()
	}
	t.releaseOf = c
	t.release = time.AfterFunc(after, func() { h.doRelease(t, c) })
}

func (h *Hub) doRelease(t *term, c sink) {
	t.op.Lock()
	defer t.op.Unlock()
	h.tmu.Lock()
	if t.driverC != c || h.terms[sessionKey(t.ref)] != t {
		h.tmu.Unlock()
		return
	}
	t.driver, t.driverC, t.release, t.releaseOf = nil, nil, nil, nil
	empty := len(t.subs) == 0
	h.tmu.Unlock()
	if empty {
		h.closeTerminal(t)
		return
	}
	if err := h.openTerminal(t, nil, false); err != nil {
		h.log.Debug("giving the terminal back failed", "err", err)
	}
	h.tmu.Lock()
	defer h.tmu.Unlock()
	for s, sub := range t.subs {
		if sub.ready {
			s.push(termEvent(t.stateFor(s)))
		}
	}
}

// unsubscribeTerminal removes a watcher. A driver that leaves without
// releasing gives the pane back now.
func (h *Hub) unsubscribeTerminal(c sink, ref *pb.SessionRef) {
	h.leaveTerminal(c, sessionKey(ref), 0)
}

// leaveTerminal removes c from a stream; a driver's control ends after
// grace (0: now), unless a release is already pending.
func (h *Hub) leaveTerminal(c sink, key string, grace time.Duration) {
	h.tmu.Lock()
	t := h.terms[key]
	if t == nil {
		h.tmu.Unlock()
		return
	}
	delete(t.subs, c)
	driving := t.driverC == c
	pending := t.release != nil && t.releaseOf == c
	if driving && !pending {
		h.scheduleReleaseLocked(t, c, grace)
	}
	idle := len(t.subs) == 0 && t.driverC == nil
	h.tmu.Unlock()
	if idle {
		t.op.Lock()
		h.closeTerminal(t)
		t.op.Unlock()
	}
}

// closeTerminal stops the daemon's stream when nobody watches. The caller
// holds t.op.
func (h *Hub) closeTerminal(t *term) {
	key := sessionKey(t.ref)
	h.tmu.Lock()
	if len(t.subs) > 0 || t.driverC != nil || h.terms[key] != t {
		h.tmu.Unlock()
		return
	}
	delete(h.terms, key)
	open := t.open
	t.open = false
	h.tmu.Unlock()
	if !open {
		return
	}
	h.mu.Lock()
	d := h.daemons[t.ref.MachineId]
	h.mu.Unlock()
	if d != nil {
		go d.notify(&pb.Envelope{Body: &pb.Envelope_TerminalClose{TerminalClose: &pb.TerminalClose{Session: t.ref}}})
	}
}

// dropTerminals removes a gone connection from every stream.
func (h *Hub) dropTerminals(c sink) {
	h.tmu.Lock()
	var keys []string
	for k, t := range h.terms {
		if _, ok := t.subs[c]; ok || t.driverC == c {
			keys = append(keys, k)
		}
	}
	h.tmu.Unlock()
	for _, k := range keys {
		h.leaveTerminal(c, k, termGrace)
	}
}

// terminalFrame relays a frame from a daemon.
func (h *Hub) terminalFrame(d *daemonConn, f *pb.TerminalFrame) {
	if f.Session == nil {
		return
	}
	f.Session.MachineId = d.dev.ID
	key := sessionKey(f.Session)
	h.tmu.Lock()
	defer h.tmu.Unlock()
	t := h.terms[key]
	if t == nil {
		return
	}
	switch {
	case f.Epoch != t.epoch:
		if !f.Full {
			return // the rest of a stream we no longer follow
		}
		t.epoch, t.frames, t.size = f.Epoch, nil, 0
	case f.Full:
		t.frames, t.size = nil, 0
	}
	if t.size+len(f.Data) > termBufferMax {
		// Nothing to replay until the next full frame.
		t.frames, t.size = nil, 0
	} else if f.Full || len(t.frames) > 0 {
		t.frames = append(t.frames, f)
		t.size += len(f.Data)
	}
	if t.driver == nil {
		t.cols, t.rows = f.Cols, f.Rows
	}
	ev := &pb.Envelope{Body: &pb.Envelope_TerminalFrame{TerminalFrame: f}}
	for s, sub := range t.subs {
		if sub.ready {
			s.push(ev)
		}
	}
}

// terminalStateReport handles a daemon's report that a stream changed on
// its own: a program took the pane, or the stream ended.
func (h *Hub) terminalStateReport(d *daemonConn, st *pb.TerminalState) {
	if st.Session == nil {
		return
	}
	st.Session.MachineId = d.dev.ID
	h.tmu.Lock()
	defer h.tmu.Unlock()
	t := h.terms[sessionKey(st.Session)]
	if t == nil {
		return
	}
	switch st.Mode {
	case pb.TerminalMode_TERMINAL_MODE_TAKEN:
		prev := t.driverC
		if t.release != nil {
			t.release.Stop()
		}
		t.driver, t.driverC, t.release, t.releaseOf = nil, nil, nil, nil
		for s, sub := range t.subs {
			if !sub.ready {
				continue
			}
			ev := t.stateFor(s)
			if s == prev {
				ev.Mode, ev.Reason = pb.TerminalMode_TERMINAL_MODE_TAKEN, "program"
			}
			s.push(termEvent(ev))
		}
	case pb.TerminalMode_TERMINAL_MODE_ENDED:
		h.endTerminalLocked(t, st.Reason)
	}
}

// endTerminalLocked tells every watcher the stream ended and forgets it.
// The caller holds h.tmu.
func (h *Hub) endTerminalLocked(t *term, reason string) {
	if t.release != nil {
		t.release.Stop()
	}
	st := &pb.TerminalState{Session: proto.Clone(t.ref).(*pb.SessionRef), Mode: pb.TerminalMode_TERMINAL_MODE_ENDED, Reason: reason}
	for s := range t.subs {
		s.push(termEvent(st))
	}
	t.subs, t.driver, t.driverC, t.release, t.releaseOf, t.open = map[sink]*termSub{}, nil, nil, nil, nil, false
	if key := sessionKey(t.ref); h.terms[key] == t {
		delete(h.terms, key)
	}
}

// terminalsGone ends the streams of a machine that went offline.
func (h *Hub) terminalsGone(machineID string) {
	h.tmu.Lock()
	defer h.tmu.Unlock()
	for _, t := range h.terms {
		if t.ref.MachineId == machineID {
			h.endTerminalLocked(t, "env_offline")
		}
	}
}

// forwardTerminalEvent passes a driver's input, resize or scroll on.
func (h *Hub) forwardTerminalEvent(c sink, ref *pb.SessionRef, ev *pb.Envelope) {
	h.tmu.Lock()
	t := h.terms[sessionKey(ref)]
	if t == nil || t.driverC != c {
		h.tmu.Unlock()
		return
	}
	if r := ev.GetTerminalResize(); r != nil && r.GetSize().GetCols() > 0 && r.GetSize().GetRows() > 0 {
		t.cols, t.rows = r.Size.Cols, r.Size.Rows
	}
	h.tmu.Unlock()
	h.mu.Lock()
	d := h.daemons[ref.GetMachineId()]
	h.mu.Unlock()
	if d != nil {
		d.notify(&pb.Envelope{Body: ev.Body})
	}
}

// terminalKeepalives tells each daemon which streams are still wanted.
func (h *Hub) terminalKeepalives() {
	byMachine := map[string][]*pb.SessionRef{}
	h.tmu.Lock()
	for _, t := range h.terms {
		if t.open {
			byMachine[t.ref.MachineId] = append(byMachine[t.ref.MachineId], proto.Clone(t.ref).(*pb.SessionRef))
		}
	}
	h.tmu.Unlock()
	for m, refs := range byMachine {
		h.mu.Lock()
		d := h.daemons[m]
		h.mu.Unlock()
		if d != nil {
			go d.notify(&pb.Envelope{Body: &pb.Envelope_TerminalKeepalive{TerminalKeepalive: &pb.TerminalKeepalive{Sessions: refs}}})
		}
	}
}

// runTerminalKeepalives sends keepalives until ctx ends.
func (h *Hub) runTerminalKeepalives(ctx context.Context) {
	t := time.NewTicker(termKeepaliveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.terminalKeepalives()
		}
	}
}
