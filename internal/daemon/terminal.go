package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Terminal stream timing (docs/protocol.md §9).
const (
	frameCoalesce = 30 * time.Millisecond
	// After this many bytes of changes since the last full frame, start
	// over with a full one so the hub's replay buffer stays small.
	deltaLimit = 256 << 10
	termLease  = 75 * time.Second
	// How often observed panes are checked for a new size and leases for
	// expiry.
	termCheckEvery = 2 * time.Second
	// How long taking control may take before it counts as failed.
	controlWait = 5 * time.Second
	// A stream that fails this many times in a row ends.
	termMaxRestarts = 3
	termInputQueue  = 64
	// Keep bounded burst space while a live writer drains the normal FIFO.
	termInputBurst = 32 << 10
	termInputBytes = 2 << 20
	termInputGrace = 2 * time.Second
)

// termProc is a running herdr terminal stream (herdr.Terminal).
type termProc interface {
	Messages() <-chan herdr.TerminalMessage
	Done() <-chan struct{}
	Err() error
	Input(data []byte) error
	Resize(cols, rows int) error
	Scroll(lines int) error
	Release()
	Close()
}

// Terminals relays the terminal streams of the environment's sessions to
// the hub. Each watched session has one stream: an observer at the pane's
// size, or a controller at the driving device's size.
type Terminals struct {
	env *Env
	// check verifies before control that the pane still runs the session
	// and returns the pane.
	check func(ctx context.Context, sessionID string) (string, error)
	start func(ctx context.Context, o herdr.TerminalOptions) (termProc, error)
	size  func(ctx context.Context, paneID string) (int, int, error)
	log   *slog.Logger
	now   func() time.Time

	mu      sync.Mutex
	up      Uplink
	streams map[string]*termStream // by session id
	changed chan struct{}
}

type termStream struct {
	sessionID string
	mu        sync.Mutex // one change of mode at a time
	// Guarded by Terminals.mu:
	paneID    string
	control   *pb.TerminalSize // nil while observing
	proc      termProc
	epoch     string
	cols      int
	rows      int
	lease     time.Time
	restarts  int
	closed    bool
	binding   terminalBinding
	input     *terminalQueue
	failure   string
	finishing bool
}

// NewTerminals creates the relay. binary is the herdr executable ("" when
// not found: streams are unsupported); socket is passed on when set.
func NewTerminals(env *Env, host *herdr.Client, binary, socket string, check func(context.Context, string) (string, error), log *slog.Logger) *Terminals {
	if log == nil {
		log = slog.Default()
	}
	t := &Terminals{env: env, check: check, log: log.With("part", "terminal"), now: time.Now, streams: map[string]*termStream{}, changed: make(chan struct{}, 1)}
	if binary != "" {
		t.start = func(ctx context.Context, o herdr.TerminalOptions) (termProc, error) {
			o.Binary, o.Socket = binary, socket
			return herdr.StartTerminal(ctx, o)
		}
	}
	if host != nil {
		t.size = host.PaneSize
	}
	return t
}

// Run expires streams whose lease ran out and follows observed panes'
// sizes until ctx ends.
func (t *Terminals) Run(ctx context.Context) {
	tick := time.NewTicker(termCheckEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			t.closeAll()
			return
		case <-t.changed:
			t.checkControllers()
		case <-tick.C:
			t.checkControllers()
			t.sweep(ctx)
		}
	}
}

// SetUplink switches the hub connection; streams do not outlive it.
func (t *Terminals) SetUplink(up Uplink) {
	t.mu.Lock()
	t.up = up
	t.mu.Unlock()
	if up == nil {
		t.closeAll()
	}
}

func (t *Terminals) ref(sessionID string) *pb.SessionRef {
	return &pb.SessionRef{EnvId: t.env.ID, SessionId: sessionID}
}

func (t *Terminals) state(s *termStream, mode pb.TerminalMode, reason string) *pb.TerminalState {
	st := &pb.TerminalState{Session: t.ref(s.sessionID), Mode: mode, Reason: reason}
	if mode == pb.TerminalMode_TERMINAL_MODE_MIRROR || mode == pb.TerminalMode_TERMINAL_MODE_CONTROL {
		st.Cols, st.Rows = uint32(s.cols), uint32(s.rows)
	}
	return st
}

func (t *Terminals) notify(ev *pb.Envelope) {
	t.mu.Lock()
	up := t.up
	t.mu.Unlock()
	if up == nil {
		return
	}
	if err := up.Notify(context.Background(), ev); err != nil {
		t.log.Debug("terminal report failed", "err", err)
	}
}

// Open runs the session's stream in the mode the hub asks for and reports
// the mode it got.
func (t *Terminals) Open(ctx context.Context, m *pb.TerminalOpen) (*pb.TerminalState, error) {
	sid := m.GetSession().GetSessionId()
	if t.start == nil {
		return &pb.TerminalState{Session: t.ref(sid), Mode: pb.TerminalMode_TERMINAL_MODE_UNSUPPORTED}, nil
	}
	s := t.lockStream(sid)
	defer s.mu.Unlock()
	t.mu.Lock()
	failure := s.failure
	t.mu.Unlock()
	if failure != "" {
		return nil, terminalStreamError(failure)
	}
	if t.env.unverifiedPane(sid) {
		t.drop(s)
		return nil, paneUnverified()
	}
	paneID, _, _, live := t.env.lookup(sid)
	if !live || paneID == "" {
		t.drop(s)
		return &pb.TerminalState{Session: t.ref(sid), Mode: pb.TerminalMode_TERMINAL_MODE_ENDED, Reason: "session_gone"}, nil
	}
	if c := m.GetControl(); c != nil && c.Cols > 0 && c.Rows > 0 {
		t.env.noteRemote(sid)
		return t.takeControl(ctx, s, paneID, c, m.GetForce())
	}
	return t.observe(ctx, s, paneID)
}

// lockStream returns the current stream with its mode lock held. A new
// Open waits for any release already in progress for this session.
func (t *Terminals) lockStream(sid string) *termStream {
	for {
		t.mu.Lock()
		s := t.streams[sid]
		if s == nil {
			s = &termStream{sessionID: sid}
			t.streams[sid] = s
		}
		s.lease = t.now().Add(termLease)
		t.mu.Unlock()

		s.mu.Lock()
		t.mu.Lock()
		current := t.streams[sid] == s
		t.mu.Unlock()
		if current {
			return s
		}
		s.mu.Unlock()
	}
}

// observe makes sure an observer runs, giving back control first.
func (t *Terminals) observe(ctx context.Context, s *termStream, paneID string) (*pb.TerminalState, error) {
	t.mu.Lock()
	proc, controlling := s.proc, s.control != nil
	if controlling {
		s.proc, s.control = nil, nil
		s.stopInputLocked()
	}
	t.mu.Unlock()
	if controlling && proc != nil {
		proc.Release()
	}
	t.mu.Lock()
	running := s.proc != nil && s.paneID == paneID
	t.mu.Unlock()
	if !running {
		if err := t.startObserver(ctx, s, paneID); err != nil {
			return nil, err
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state(s, pb.TerminalMode_TERMINAL_MODE_MIRROR, ""), nil
}

func (t *Terminals) startObserver(ctx context.Context, s *termStream, paneID string) error {
	cols, rows := 0, 0
	if t.size != nil {
		if c, r, err := t.size(ctx, paneID); err == nil {
			cols, rows = c, r
		}
	}
	p, err := t.start(context.WithoutCancel(ctx), herdr.TerminalOptions{Target: paneID, Cols: cols, Rows: rows})
	if err != nil {
		return protocol.Errorf(protocol.CodeInternal, "terminal stream: %v", err)
	}
	t.mu.Lock()
	if failure := s.failure; failure != "" {
		t.mu.Unlock()
		p.Close()
		return terminalStreamError(failure)
	}
	old := s.proc
	s.proc, s.control, s.paneID, s.epoch, s.cols, s.rows = p, nil, paneID, newEpoch(), cols, rows
	s.stopInputLocked()
	epoch := s.epoch
	t.mu.Unlock()
	if old != nil {
		old.Close()
	}
	go t.pump(s, p, epoch, nil)
	return nil
}

// takeControl starts a controller, or resizes the one we have.
func (t *Terminals) takeControl(ctx context.Context, s *termStream, paneID string, c *pb.TerminalSize, force bool) (*pb.TerminalState, error) {
	binding := t.env.terminalBinding(s.sessionID)
	t.mu.Lock()
	if !binding.footer && binding.paneID == paneID && s.failure == "" && s.input != nil && s.binding.endReason(binding) == "" {
		st, err := t.retakeLocked(s, c)
		t.mu.Unlock()
		return st, err
	}
	t.mu.Unlock()

	if t.check != nil {
		current, err := t.check(ctx, s.sessionID)
		if err != nil {
			return nil, err
		}
		if current != paneID {
			return nil, terminalBindingError(binding.footer)
		}
	}
	binding = t.env.terminalBinding(s.sessionID)
	if binding.paneID != paneID {
		return nil, terminalBindingError(binding.footer)
	}
	t.mu.Lock()
	if failure := s.failure; failure != "" {
		t.mu.Unlock()
		return nil, terminalStreamError(failure)
	}
	if s.input != nil && s.binding == binding {
		st, err := t.retakeLocked(s, c)
		t.mu.Unlock()
		return st, err
	}
	t.mu.Unlock()
	p, err := t.start(context.WithoutCancel(ctx), herdr.TerminalOptions{Target: paneID, Cols: int(c.Cols), Rows: int(c.Rows), Control: true, Takeover: force})
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "terminal stream: %v", err)
	}
	input := &terminalQueue{ready: make(chan struct{}, 1)}
	t.mu.Lock()
	if failure := s.failure; failure != "" {
		t.mu.Unlock()
		p.Close()
		return nil, terminalStreamError(failure)
	}
	old := s.proc
	s.proc, s.control, s.paneID, s.epoch, s.cols, s.rows = p, c, paneID, newEpoch(), int(c.Cols), int(c.Rows)
	s.stopInputLocked()
	s.binding, s.input = binding, input
	epoch := s.epoch
	t.mu.Unlock()
	go t.writeControl(s, p, input)
	if old != nil {
		old.Close()
	}
	first := make(chan herdr.TerminalMessage, 1)
	go t.pump(s, p, epoch, first)

	var msg herdr.TerminalMessage
	select {
	case msg = <-first:
	case <-time.After(controlWait):
		msg = herdr.TerminalMessage{Type: "timeout"}
	}
	if msg.Type == "terminal.frame" {
		t.mu.Lock()
		defer t.mu.Unlock()
		if failure := s.failure; failure != "" {
			return nil, terminalStreamError(failure)
		}
		return t.state(s, pb.TerminalMode_TERMINAL_MODE_CONTROL, ""), nil
	}
	// Not ours: keep watching.
	t.mu.Lock()
	if s.proc == p {
		s.proc, s.control = nil, nil
		s.stopInputLocked()
	}
	t.mu.Unlock()
	p.Close()
	if _, err := t.observe(ctx, s, paneID); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if strings.Contains(msg.Reason, herdr.ClosedBusy) {
		return t.state(s, pb.TerminalMode_TERMINAL_MODE_BUSY, ""), nil
	}
	reason := msg.Reason
	if reason == "" {
		reason = msg.Type
	}
	return nil, protocol.Errorf(protocol.CodeInternal, "taking control failed: %s", reason)
}

// Another device drives now. Keep its resize ordered with accepted input.
func (t *Terminals) retakeLocked(s *termStream, c *pb.TerminalSize) (*pb.TerminalState, error) {
	if !t.queueLocked(s, t.resizeControl(s.sessionID, c), 0) {
		return nil, protocol.Errorf(protocol.CodeInternal, "terminal input queue is full")
	}
	st := t.state(s, pb.TerminalMode_TERMINAL_MODE_CONTROL, "")
	st.Cols, st.Rows = c.Cols, c.Rows
	return st, nil
}

func terminalBindingError(footer bool) error {
	if footer {
		return paneUnverified()
	}
	return refused(pb.Refusal_REFUSAL_PANE_CHANGED, "the session's pane changed while taking terminal control")
}

func terminalStreamError(reason string) error {
	switch reason {
	case "pane_unverified":
		return paneUnverified()
	case "session_gone":
		return refused(pb.Refusal_REFUSAL_PANE_CHANGED, "the terminal pane changed")
	case "terminal_input_failed":
		return protocol.Errorf(protocol.CodeInternal, "the terminal input queue overflowed or stopped draining")
	default:
		return protocol.Errorf(protocol.CodeInternal, "terminal stream ended: %s", reason)
	}
}

// pump forwards a stream's frames, merging those that come close
// together. first, if set, receives the first message.
func (t *Terminals) pump(s *termStream, p termProc, epoch string, first chan<- herdr.TerminalMessage) {
	var (
		pending *pb.TerminalFrame
		timer   <-chan time.Time
		seq     uint64
		changes int
		closed  string
	)
	signal := func(m herdr.TerminalMessage) {
		if first != nil {
			first <- m
			first = nil
		}
	}
	flush := func() {
		if pending == nil {
			return
		}
		t.mu.Lock()
		current := s.proc == p
		t.mu.Unlock()
		if current {
			seq++
			pending.Seq = seq
			t.notify(&pb.Envelope{Body: &pb.Envelope_TerminalFrame{TerminalFrame: pending}})
		}
		pending = nil
	}
	for {
		select {
		case m, ok := <-p.Messages():
			if !ok {
				flush()
				<-p.Done()
				signal(herdr.TerminalMessage{Type: "terminal.closed", Reason: closed})
				t.ended(s, p, closed)
				return
			}
			switch m.Type {
			case "terminal.frame":
				signal(m)
				switch {
				case m.Full:
					// Earlier changes are drawn over; a full frame followed
					// by changes is still a full frame.
					changes = 0
					pending = &pb.TerminalFrame{Session: t.ref(s.sessionID), Epoch: epoch, Full: true, Data: append([]byte(nil), m.Bytes...)}
				case pending == nil:
					changes += len(m.Bytes)
					pending = &pb.TerminalFrame{Session: t.ref(s.sessionID), Epoch: epoch, Data: append([]byte(nil), m.Bytes...)}
				default:
					changes += len(m.Bytes)
					pending.Data = append(pending.Data, m.Bytes...)
				}
				pending.Cols, pending.Rows = uint32(m.Width), uint32(m.Height)
				if timer == nil {
					timer = time.After(frameCoalesce)
				}
			case "terminal.closed":
				closed = m.Reason
				signal(m)
			}
		case <-timer:
			timer = nil
			flush()
			if changes > deltaLimit {
				changes = 0
				go t.refresh(s, p)
			}
		}
	}
}

// refresh restarts an observer so the next frame is full. A controller is
// asked to resize to its own size, which redraws it.
func (t *Terminals) refresh(s *termStream, p termProc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.mu.Lock()
	current, controlling, paneID, cols, rows := s.proc == p, s.control != nil, s.paneID, s.cols, s.rows
	t.mu.Unlock()
	if !current {
		return
	}
	if controlling {
		t.enqueue(s.sessionID, func(p termProc) { p.Resize(cols, rows) }, 0)
		return
	}
	if err := t.startObserver(context.Background(), s, paneID); err != nil {
		t.log.Debug("terminal refresh failed", "err", err)
	}
}

// ended handles a stream whose process exited.
func (t *Terminals) ended(s *termStream, p termProc, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.mu.Lock()
	if s.proc != p || s.closed {
		t.mu.Unlock()
		return
	}
	if reason := s.failure; reason != "" {
		t.mu.Unlock()
		t.finishFailure(s, reason)
		return
	}
	controlling := s.control != nil
	s.proc, s.control = nil, nil
	s.stopInputLocked()
	t.mu.Unlock()

	paneID, _, _, live := t.env.lookup(s.sessionID)
	switch {
	case !live || paneID == "":
		t.finish(s, "session_gone")
		return
	case controlling && strings.Contains(reason, herdr.ClosedTaken):
		// A program on the computer took the pane; watch it instead.
		t.notify(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: t.state(s, pb.TerminalMode_TERMINAL_MODE_TAKEN, "program")}})
	default:
		t.mu.Lock()
		s.restarts++
		n := s.restarts
		t.mu.Unlock()
		t.log.Info("terminal stream ended", "session", s.sessionID, "reason", reason, "err", p.Err())
		if n > termMaxRestarts {
			t.finish(s, "error")
			return
		}
		if controlling {
			t.notify(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: t.state(s, pb.TerminalMode_TERMINAL_MODE_TAKEN, "program")}})
		}
	}
	if err := t.startObserver(context.Background(), s, paneID); err != nil {
		t.finish(s, "error")
	}
}

// finish ends a stream and tells the hub why.
func (t *Terminals) finish(s *termStream, reason string) {
	t.drop(s)
	t.notify(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: t.state(s, pb.TerminalMode_TERMINAL_MODE_ENDED, reason)}})
}

// drop stops a stream and forgets it. The caller holds s.mu.
func (t *Terminals) drop(s *termStream) {
	t.mu.Lock()
	proc, graceful := s.proc, s.control != nil && s.failure == ""
	s.proc, s.control, s.closed = nil, nil, true
	s.stopInputLocked()
	t.mu.Unlock()
	if proc != nil {
		if graceful {
			proc.Release()
		} else {
			proc.Close()
		}
	}
	// Keep the session's mode lock discoverable until release completes.
	// Otherwise a concurrent Open could try to attach before herdr lets go.
	t.mu.Lock()
	if t.streams[s.sessionID] == s {
		delete(t.streams, s.sessionID)
	}
	t.mu.Unlock()
}

// Close stops a session's stream: nobody watches it any more.
func (t *Terminals) Close(sessionID string) {
	t.mu.Lock()
	s := t.streams[sessionID]
	t.mu.Unlock()
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.drop(s)
}

func (t *Terminals) closeAll() {
	t.mu.Lock()
	var ids []string
	for id := range t.streams {
		ids = append(ids, id)
	}
	t.mu.Unlock()
	for _, id := range ids {
		t.Close(id)
	}
}

// Keepalive extends the leases of the streams the hub still wants.
func (t *Terminals) Keepalive(refs []*pb.SessionRef) {
	t.mu.Lock()
	defer t.mu.Unlock()
	until := t.now().Add(termLease)
	for _, r := range refs {
		if s := t.streams[r.GetSessionId()]; s != nil {
			s.lease = until
		}
	}
}

type terminalCommand func(termProc)

// A control stream is pinned to its pane and terminal. Only a Codex footer
// binding also names a foreground process.
type terminalBinding struct {
	paneID     string
	terminalID string
	pid        int
	footer     bool
	ambiguous  bool
}

func (b terminalBinding) endReason(current terminalBinding) string {
	if current.ambiguous {
		return "pane_unverified"
	}
	if current.footer {
		if b != current {
			return "pane_unverified"
		}
	} else if current.paneID != "" && (b.paneID != current.paneID || b.terminalID != current.terminalID) {
		return "session_gone"
	}
	// A missed identification or a new conversation can remove the old
	// session from discovery while its herdr stream is still attached.
	return ""
}

type terminalBindingSnapshot struct {
	bySession   map[string]terminalBinding
	codexFooter bool
}

// Publish only after a successful host snapshot. A failed read leaves the
// last view available while the herdr process and lease govern the stream.
func (e *Env) publishTerminalBindingsLocked(observed map[string]*agent.Identity, footerMode bool) {
	bindings := make(map[string]terminalBinding, len(e.byPane))
	for _, s := range e.byPane {
		if !s.live {
			continue
		}
		b := terminalBinding{paneID: s.paneID, terminalID: s.pane.TerminalID}
		if footerMode && s.adapter.Kind() == "codex" {
			id := observed[s.paneID]
			if id == nil || !id.PaneVerified || e.footerUnverified[s.id] {
				continue
			}
			b.pid, b.footer = id.PID, true
		}
		bindings[s.id] = b
	}
	for sid := range e.ambiguous {
		if e.unboundCodexLocked(sid) {
			bindings[sid] = terminalBinding{ambiguous: true}
		}
	}
	e.terminalBindings.Store(&terminalBindingSnapshot{bySession: bindings, codexFooter: footerMode})
}

func (e *Env) terminalBinding(sid string) terminalBinding {
	if snapshot := e.terminalBindings.Load(); snapshot != nil {
		if b, ok := snapshot.bySession[sid]; ok {
			return b
		}
		return terminalBinding{footer: snapshot.codexFooter && strings.HasPrefix(sid, "codex:")}
	}
	return terminalBinding{}
}

type queuedTerminalCommand struct {
	write terminalCommand
	bytes int
}

// A controller owns one FIFO. Its ring allocates only on demand, and all
// queue state is guarded by Terminals.mu.
type terminalQueue struct {
	ready         chan struct{}
	pending       []queuedTerminalCommand
	head, count   int
	bytes         int
	writeProgress uint64
	overload      *time.Timer
}

func (q *terminalQueue) push(command queuedTerminalCommand) {
	if q.count == len(q.pending) {
		grown := make([]queuedTerminalCommand, min(termInputBurst, max(termInputQueue, 2*q.count)))
		n := copy(grown, q.pending[q.head:])
		copy(grown[n:], q.pending[:q.head])
		q.pending, q.head = grown, 0
	}
	q.pending[(q.head+q.count)%len(q.pending)] = command
	q.count++
	q.bytes += command.bytes
}

func (q *terminalQueue) pop() queuedTerminalCommand {
	command := q.pending[q.head]
	q.pending[q.head] = queuedTerminalCommand{}
	q.head = (q.head + 1) % len(q.pending)
	q.count--
	q.bytes -= command.bytes
	return command
}

func (s *termStream) stopInputLocked() {
	if q := s.input; q != nil {
		if q.overload != nil {
			q.overload.Stop()
		}
		q.pending = nil
		s.input = nil
	}
}

func (t *Terminals) wake() {
	select {
	case t.changed <- struct{}{}:
	default:
	}
}

// enqueue never waits on herdr's pipe or for ownership I/O on the hub link.
func (t *Terminals) enqueue(sid string, command terminalCommand, bytes int) {
	t.mu.Lock()
	if s := t.streams[sid]; s != nil && s.input != nil && s.failure == "" {
		t.queueLocked(s, command, bytes)
	}
	t.mu.Unlock()
}

func (t *Terminals) queueLocked(s *termStream, command terminalCommand, bytes int) bool {
	q := s.input
	if q.count == termInputBurst || q.bytes+bytes > termInputBytes {
		t.log.Warn("terminal input queue limit exceeded", "session", s.sessionID, "queued_commands", q.count, "queued_bytes", q.bytes, "incoming_bytes", bytes)
		s.failure = "terminal_input_failed"
		t.wake()
		return false
	}
	q.push(queuedTerminalCommand{write: command, bytes: bytes})
	if q.count == 1 {
		select {
		case q.ready <- struct{}{}:
		default:
		}
	}
	if q.count >= termInputQueue && q.overload == nil {
		t.watchInputProgressLocked(s, q, q.writeProgress)
	}
	return true
}

// Watch a saturated queue off the hub link. A stalled consumer gets a
// short grace period, while a draining paste can keep using the reserve.
func (t *Terminals) watchInputProgressLocked(s *termStream, q *terminalQueue, progress uint64) {
	q.overload = time.AfterFunc(termInputGrace, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if s.input != q {
			return
		}
		q.overload = nil
		if s.failure != "" || q.count < termInputQueue {
			return
		}
		if q.writeProgress != progress {
			t.watchInputProgressLocked(s, q, q.writeProgress)
			return
		}
		t.log.Warn("terminal input queue stalled", "session", s.sessionID, "queued_commands", q.count, "queued_bytes", q.bytes, "grace", termInputGrace)
		s.failure = "terminal_input_failed"
		t.wake()
	})
}

func (t *Terminals) writeControl(s *termStream, p termProc, q *terminalQueue) {
	for {
		select {
		case <-p.Done():
			return
		default:
		}
		t.mu.Lock()
		if s.input != q || s.failure != "" {
			t.mu.Unlock()
			return
		}
		if q.count == 0 {
			t.mu.Unlock()
			select {
			case <-p.Done():
				return
			case <-q.ready:
				continue
			}
		}
		if reason := s.binding.endReason(t.env.terminalBinding(s.sessionID)); reason != "" {
			s.failure = reason
			t.wake()
			t.mu.Unlock()
			return
		}
		command := q.pop()
		t.mu.Unlock()

		command.write(p)
		t.mu.Lock()
		q.writeProgress++
		t.mu.Unlock()
	}
}

// checkControllers runs off the hub link. Catch ownership loss even when
// no input is being sent, and release only the affected stream generation.
func (t *Terminals) checkControllers() {
	type generation struct {
		stream *termStream
		epoch  string
	}
	t.mu.Lock()
	checks := make([]generation, 0, len(t.streams))
	for _, s := range t.streams {
		if !s.closed && (s.input != nil || s.failure != "") {
			checks = append(checks, generation{stream: s, epoch: s.epoch})
		}
	}
	t.mu.Unlock()
	for _, c := range checks {
		s := c.stream
		t.mu.Lock()
		if t.streams[s.sessionID] == s && s.epoch == c.epoch && !s.closed {
			if s.failure == "" && s.input != nil {
				s.failure = s.binding.endReason(t.env.terminalBinding(s.sessionID))
			}
			if s.failure != "" && !s.finishing {
				s.finishing = true
				reason := s.failure
				go func() {
					s.mu.Lock()
					defer s.mu.Unlock()
					t.finishFailure(s, reason)
				}()
			}
		}
		t.mu.Unlock()
	}
}

// finishFailure is called with s.mu held. An ended old generation cannot
// clear the hub's replacement stream.
func (t *Terminals) finishFailure(s *termStream, reason string) {
	t.mu.Lock()
	current := t.streams[s.sessionID] == s
	t.mu.Unlock()
	if current {
		// Publish before dropping the stream, so a later Open cannot be
		// followed by an ended event from this generation.
		t.notify(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: t.state(s, pb.TerminalMode_TERMINAL_MODE_ENDED, reason)}})
	}
	t.drop(s)
}

func (t *Terminals) Input(m *pb.TerminalInput) {
	data := m.GetData()
	t.enqueue(m.GetSession().GetSessionId(), func(p termProc) {
		if err := p.Input(data); err != nil {
			// The process exit, including a taken terminal, is handled
			// by the pump. A command error alone does not end the stream.
			t.log.Debug("terminal input failed", "err", err)
		}
	}, len(data))
}

func (t *Terminals) Resize(m *pb.TerminalResize) {
	c := m.GetSize()
	if c.GetCols() == 0 || c.GetRows() == 0 {
		return
	}
	sid := m.GetSession().GetSessionId()
	t.enqueue(sid, t.resizeControl(sid, c), 0)
}

func (t *Terminals) resizeControl(sid string, c *pb.TerminalSize) terminalCommand {
	cols, rows := int(c.Cols), int(c.Rows)
	return func(p termProc) {
		t.mu.Lock()
		if s := t.streams[sid]; s != nil && s.proc == p {
			s.control, s.cols, s.rows = c, cols, rows
		}
		t.mu.Unlock()
		p.Resize(cols, rows)
	}
}

func (t *Terminals) Scroll(m *pb.TerminalScroll) {
	if lines := int(m.GetLines()); lines != 0 {
		t.enqueue(m.GetSession().GetSessionId(), func(p termProc) { p.Scroll(lines) }, 0)
	}
}

// sweep expires streams without a lease and restarts observers whose
// pane changed size.
func (t *Terminals) sweep(ctx context.Context) {
	now := t.now()
	type obs struct {
		s          *termStream
		pane       string
		cols, rows int
	}
	var expired []*termStream
	var watching []obs
	t.mu.Lock()
	for _, s := range t.streams {
		switch {
		case now.After(s.lease):
			expired = append(expired, s)
		case s.control == nil && s.proc != nil:
			watching = append(watching, obs{s, s.paneID, s.cols, s.rows})
		}
	}
	t.mu.Unlock()
	for _, s := range expired {
		s.mu.Lock()
		t.mu.Lock()
		stillExpired := !s.closed && now.After(s.lease)
		t.mu.Unlock()
		if stillExpired {
			t.finish(s, "lease_expired")
		}
		s.mu.Unlock()
	}
	if t.size == nil {
		return
	}
	for _, o := range watching {
		cols, rows, err := t.size(ctx, o.pane)
		if err != nil || (cols == o.cols && rows == o.rows) {
			continue
		}
		o.s.mu.Lock()
		t.mu.Lock()
		still := o.s.control == nil && o.s.proc != nil && !o.s.closed
		t.mu.Unlock()
		if still {
			t.startObserver(ctx, o.s, o.pane)
		}
		o.s.mu.Unlock()
	}
}

func newEpoch() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}
