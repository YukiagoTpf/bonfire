package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"time"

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
}

type termStream struct {
	sessionID string
	mu        sync.Mutex // one change of mode at a time
	// Guarded by Terminals.mu:
	paneID   string
	control  *pb.TerminalSize // nil while observing
	proc     termProc
	epoch    string
	cols     int
	rows     int
	lease    time.Time
	restarts int
	closed   bool
}

// NewTerminals creates the relay. binary is the herdr executable ("" when
// not found: streams are unsupported); socket is passed on when set.
func NewTerminals(env *Env, host *herdr.Client, binary, socket string, check func(context.Context, string) (string, error), log *slog.Logger) *Terminals {
	if log == nil {
		log = slog.Default()
	}
	t := &Terminals{env: env, check: check, log: log.With("part", "terminal"), now: time.Now, streams: map[string]*termStream{}}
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
		case <-tick.C:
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
	t.mu.Lock()
	s := t.streams[sid]
	if s == nil {
		s = &termStream{sessionID: sid}
		t.streams[sid] = s
	}
	s.lease = t.now().Add(termLease)
	t.mu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if t.env.unverifiedCodexPane(sid) {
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

// observe makes sure an observer runs, giving back control first.
func (t *Terminals) observe(ctx context.Context, s *termStream, paneID string) (*pb.TerminalState, error) {
	t.mu.Lock()
	proc, controlling := s.proc, s.control != nil
	if controlling {
		s.proc, s.control = nil, nil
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
	old := s.proc
	s.proc, s.control, s.paneID, s.epoch, s.cols, s.rows = p, nil, paneID, newEpoch(), cols, rows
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
	if t.check != nil {
		current, err := t.check(ctx, s.sessionID)
		if err != nil {
			return nil, err
		}
		if current != paneID {
			return nil, paneUnverified()
		}
	}
	t.mu.Lock()
	if s.control != nil && s.proc != nil && s.paneID == paneID {
		// Another device drives now: same controller, its size.
		proc := s.proc
		s.control, s.cols, s.rows = c, int(c.Cols), int(c.Rows)
		st := t.state(s, pb.TerminalMode_TERMINAL_MODE_CONTROL, "")
		t.mu.Unlock()
		if err := proc.Resize(int(c.Cols), int(c.Rows)); err != nil {
			return nil, protocol.Errorf(protocol.CodeInternal, "terminal resize: %v", err)
		}
		return st, nil
	}
	t.mu.Unlock()
	p, err := t.start(context.WithoutCancel(ctx), herdr.TerminalOptions{Target: paneID, Cols: int(c.Cols), Rows: int(c.Rows), Control: true, Takeover: force})
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "terminal stream: %v", err)
	}
	t.mu.Lock()
	old := s.proc
	s.proc, s.control, s.paneID, s.epoch, s.cols, s.rows = p, c, paneID, newEpoch(), int(c.Cols), int(c.Rows)
	epoch := s.epoch
	t.mu.Unlock()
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
		return t.state(s, pb.TerminalMode_TERMINAL_MODE_CONTROL, ""), nil
	}
	// Not ours: keep watching.
	t.mu.Lock()
	if s.proc == p {
		s.proc, s.control = nil, nil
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
		p.Resize(cols, rows)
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
	controlling := s.control != nil
	s.proc, s.control = nil, nil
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
	proc, controlling := s.proc, s.control != nil
	s.proc, s.control, s.closed = nil, nil, true
	if t.streams[s.sessionID] == s {
		delete(t.streams, s.sessionID)
	}
	t.mu.Unlock()
	if proc == nil {
		return
	}
	if controlling {
		proc.Release()
	} else {
		proc.Close()
	}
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

// controller returns the session's controller, if a device drives it.
func (t *Terminals) controller(sessionID string) termProc {
	pane, ad, _, live := t.env.lookup(sessionID)
	if !live {
		return nil
	}
	if ad != nil && ad.Kind() == "codex" && t.check != nil {
		ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
		current, err := t.check(ctx, sessionID)
		cancel()
		if err != nil || current != pane {
			return nil
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := t.streams[sessionID]; s != nil && s.control != nil && s.paneID == pane {
		return s.proc
	}
	return nil
}

// Input, Resize and Scroll pass the driver's events on.
func (t *Terminals) Input(m *pb.TerminalInput) {
	if p := t.controller(m.GetSession().GetSessionId()); p != nil {
		if err := p.Input(m.GetData()); err != nil {
			t.log.Debug("terminal input failed", "err", err)
		}
	}
}

func (t *Terminals) Resize(m *pb.TerminalResize) {
	sid := m.GetSession().GetSessionId()
	c := m.GetSize()
	if c.GetCols() == 0 || c.GetRows() == 0 {
		return
	}
	p := t.controller(sid)
	if p == nil {
		return
	}
	t.mu.Lock()
	s := t.streams[sid]
	current := s != nil && s.control != nil && s.proc == p
	if current {
		s.control, s.cols, s.rows = c, int(c.Cols), int(c.Rows)
	}
	t.mu.Unlock()
	if current {
		p.Resize(int(c.Cols), int(c.Rows))
	}
}

func (t *Terminals) Scroll(m *pb.TerminalScroll) {
	if p := t.controller(m.GetSession().GetSessionId()); p != nil && m.GetLines() != 0 {
		p.Scroll(int(m.GetLines()))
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
		t.finish(s, "lease_expired")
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
