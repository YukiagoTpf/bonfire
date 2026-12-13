package hub

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// mirror is a fleet subscriber that applies updates like a client would.
type mirror struct {
	mu       sync.Mutex
	rev      uint64
	sessions map[string]*pb.SessionSummary
	ixs      map[string]*pb.Interaction
	machines map[string]*pb.Machine
	personas map[string]*pb.Persona
	events   []*pb.Envelope
}

func newMirror() *mirror {
	return &mirror{sessions: map[string]*pb.SessionSummary{}, ixs: map[string]*pb.Interaction{}, machines: map[string]*pb.Machine{},
		personas: map[string]*pb.Persona{}}
}

func (m *mirror) push(ev *pb.Envelope) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, ev)
	u := ev.GetFleetUpdate()
	if u == nil {
		return
	}
	if u.Rev < m.rev {
		panic("fleet revisions out of order")
	}
	m.rev = u.Rev
	for _, s := range u.Sessions {
		m.sessions[sessionKey(s.Ref)] = s
	}
	for _, ix := range u.Interactions {
		m.ixs[ix.Id] = ix
	}
	for _, mc := range u.Machines {
		m.machines[mc.MachineId] = mc
	}
	for _, p := range u.Personas {
		m.personas[p.Family] = p
	}
	for _, d := range u.Deleted {
		switch d.Kind {
		case kindSession:
			delete(m.sessions, d.Key)
		case kindInteraction:
			delete(m.ixs, d.Key)
		case kindMachine:
			delete(m.machines, d.Key)
		case kindPersona:
			delete(m.personas, d.Key)
		}
	}
}

func (m *mirror) persona(family string) *pb.Persona {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.personas[family]
}

func (m *mirror) session(key string) *pb.SessionSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[key]
}

func (m *mirror) ix(id string) *pb.Interaction {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ixs[id]
}

func (m *mirror) machine(id string) *pb.Machine {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.machines[id]
}

func (m *mirror) count(match func(*pb.Envelope) bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, ev := range m.events {
		if match(ev) {
			n++
		}
	}
	return n
}

// fakeDaemon is the machine end of a daemon connection.
type fakeDaemon struct {
	conn     *protocol.Conn
	welcome  *pb.DaemonWelcome
	resolves chan *pb.ResolveInteraction
	acks     chan *pb.ItemsAck
	sends    chan *pb.SendMessage
	// Reply to ResolveInteraction; blocks until released when set.
	mu         sync.Mutex
	resolveErr error
	gate       chan struct{}
	gone       chan struct{}
	// Terminal streams: what the hub asked for, and the reply.
	termOpens  chan *pb.TerminalOpen
	termEvents chan *pb.Envelope
	termReply  func(*pb.TerminalOpen) *pb.TerminalState
	watches    chan *pb.WatchLive
	focuses    chan *pb.FocusSession
	// Files: what the hub put here (by blob id) and for which session,
	// what this machine keeps for the hub to read, and how many parts it
	// read.
	put    map[string][]byte
	putFor map[string]string
	kept   map[string][]byte
	reads  int
	// Tunnels: what the hub opened, and what it passed on.
	tunnelOpens chan *pb.TunnelOpen
	tunnelEvs   chan *pb.Envelope
	// The computer's input idle time; nil answers "unsupported".
	idle *pb.InputIdle
	// Answers requests before the cases below when it returns a reply or
	// an error (team_test.go).
	onRequest func(req *pb.Envelope) (*pb.Envelope, error)
}

func (f *fakeDaemon) setIdle(idle *pb.InputIdle) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.idle = idle
}

func (f *fakeDaemon) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	f.mu.Lock()
	on := f.onRequest
	f.mu.Unlock()
	if on != nil {
		if reply, err := on(req); reply != nil || err != nil {
			return reply, err
		}
	}
	if r := req.GetResolveInteraction(); r != nil {
		f.resolves <- r
		f.mu.Lock()
		gate, err := f.gate, f.resolveErr
		f.mu.Unlock()
		if gate != nil {
			<-gate
		}
		return nil, err
	}
	if o := req.GetTerminalOpen(); o != nil {
		f.termOpens <- o
		f.mu.Lock()
		reply := f.termReply
		f.mu.Unlock()
		st := &pb.TerminalState{Session: o.Session, Mode: pb.TerminalMode_TERMINAL_MODE_MIRROR, Cols: 100, Rows: 30}
		if o.Control != nil {
			st.Mode, st.Cols, st.Rows = pb.TerminalMode_TERMINAL_MODE_CONTROL, o.Control.Cols, o.Control.Rows
		}
		if reply != nil {
			st = reply(o)
		}
		return &pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: st}}, nil
	}
	if p := req.GetPutFile(); p != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := p.File.BlobId + "/" + p.File.Name
		f.putFor[p.File.BlobId] = p.Session.GetSessionId()
		if p.Offset == 0 {
			f.put[id] = nil
		}
		f.put[id] = append(f.put[id], p.Data...)
		return &pb.Envelope{Body: &pb.Envelope_FileState{FileState: &pb.FileState{Have: p.Last}}}, nil
	}
	if r := req.GetReadBlob(); r != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		data, ok := f.kept[r.BlobId]
		if !ok {
			return nil, protocol.Errorf(protocol.CodeNotFound, "no such file")
		}
		f.reads++
		end := min(len(data), int(r.Offset)+int(r.Limit))
		return &pb.Envelope{Body: &pb.Envelope_BlobPart{BlobPart: &pb.BlobPart{
			Data: data[r.Offset:end], Size: uint64(len(data)), Mime: "image/png", Name: "shot.png"}}}, nil
	}
	if fs := req.GetFocusSession(); fs != nil {
		f.focuses <- fs
		return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
	}
	if req.GetRewind() != nil {
		return &pb.Envelope{Body: &pb.Envelope_Rewound{Rewound: &pb.Rewound{}}}, nil
	}
	if o := req.GetTunnelOpen(); o != nil {
		f.tunnelOpens <- o
		if o.Port == 1 {
			return nil, protocol.Errorf(protocol.CodeNotFound, "nothing answers on port 1")
		}
		return &pb.Envelope{Body: &pb.Envelope_TunnelOpened{TunnelOpened: &pb.TunnelOpened{TunnelId: o.TunnelId}}}, nil
	}
	if req.GetUpdateDaemon() != nil {
		return &pb.Envelope{Body: &pb.Envelope_UpdateStarted{UpdateStarted: &pb.UpdateStarted{Build: 141, Message: "updating to build 141"}}}, nil
	}
	if req.GetInputIdleRequest() != nil {
		f.mu.Lock()
		idle := f.idle
		f.mu.Unlock()
		if idle != nil {
			return &pb.Envelope{Body: &pb.Envelope_InputIdle{InputIdle: idle}}, nil
		}
	}
	if m := req.GetSendMessage(); m != nil {
		f.sends <- m
		return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}}}, nil
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "fake")
}

func (f *fakeDaemon) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if a := ev.GetItemsAck(); a != nil {
		f.acks <- a
	}
	switch b := ev.Body.(type) {
	case *pb.Envelope_TerminalInput, *pb.Envelope_TerminalResize, *pb.Envelope_TerminalScroll, *pb.Envelope_TerminalClose:
		f.termEvents <- ev
	case *pb.Envelope_TunnelData, *pb.Envelope_TunnelAck, *pb.Envelope_TunnelClose:
		f.tunnelEvs <- ev
	case *pb.Envelope_WatchLive:
		select {
		case f.watches <- b.WatchLive:
		default:
		}
	}
}

func (f *fakeDaemon) send(t *testing.T, ev *pb.Envelope) {
	t.Helper()
	if err := f.conn.Notify(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
}

// disconnect closes the connection and waits until the hub noticed.
func (f *fakeDaemon) disconnect() {
	f.conn.Close("bye")
	<-f.gone
}

type testHub struct {
	*Hub
	store         *Store
	clock         *clock
	dev           *Device
	fleet         *mirror
	herdrInstance string
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestHub(t *testing.T) *testHub {
	t.Helper()
	store := openTestStore(t)
	h, err := New(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.UnixMilli(1_800_000_000_000)}
	h.now = c.now
	code, _ := store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "mac", time.Minute)
	dev, _, err := store.RedeemPairCode(code, "darwin")
	if err != nil {
		t.Fatal(err)
	}
	th := &testHub{Hub: h, store: store, clock: c, dev: dev, fleet: newMirror()}
	if err := h.subscribeFleet(th.fleet, 0); err != nil {
		t.Fatal(err)
	}
	return th
}

// reloadHub loads a Hub from a snapshot of s, as a process restart would
// see the files, without writing s. New(s) on a live hub marks machines
// offline and advances the store revision, so the live hub then logs
// "fleet revision out of step".
func reloadHub(t *testing.T, s *Store) *Hub {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "hub.db")
	if _, err := s.db.Exec("VACUUM INTO " + sqliteString(dst)); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h, err := New(store, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func sqliteString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func (th *testHub) connect(t *testing.T) *fakeDaemon {
	t.Helper()
	return th.connectWith(t, nil)
}

// connectWith connects a daemon whose hello edit changes.
func (th *testHub) connectWith(t *testing.T, edit func(*pb.DaemonHello)) *fakeDaemon {
	t.Helper()
	return th.connectDev(t, th.dev, edit)
}

// connectDev connects the daemon of a machine device.
func (th *testHub) connectDev(t *testing.T, dev *Device, edit func(*pb.DaemonHello)) *fakeDaemon {
	t.Helper()
	a, b := protocol.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeDaemon{resolves: make(chan *pb.ResolveInteraction, 8), acks: make(chan *pb.ItemsAck, 64), sends: make(chan *pb.SendMessage, 8), gone: make(chan struct{}),
		termOpens: make(chan *pb.TerminalOpen, 16), termEvents: make(chan *pb.Envelope, 64), watches: make(chan *pb.WatchLive, 64),
		focuses: make(chan *pb.FocusSession, 8), tunnelOpens: make(chan *pb.TunnelOpen, 8), tunnelEvs: make(chan *pb.Envelope, 64),
		put: map[string][]byte{}, putFor: map[string]string{}, kept: map[string][]byte{}}
	go func() {
		th.ServeDaemon(ctx, a, dev)
		close(f.gone)
	}()
	f.conn = protocol.NewConn(b, f, nil)
	go f.conn.Run(ctx)
	t.Cleanup(func() {
		cancel()
		<-f.gone
	})
	hello := &pb.DaemonHello{
		ProtocolVersion: protocol.Version, DaemonVersion: "test", Hostname: "host", Capabilities: []string{protocol.CapTerminal},
		// A daemon as it is now: herdr, and the headless runtime beside it
		// on the same filesystem.
		Envs: []*pb.EnvInfo{
			{EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: herdrHostKind},
			{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: runtimeHostKind, FilesEnvId: "native"},
		},
	}
	if edit != nil {
		edit(hello)
	}
	reply, err := f.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: hello}})
	if err != nil {
		t.Fatal(err)
	}
	f.welcome = reply.GetDaemonWelcome()
	return f
}

func (th *testHub) skey(sid string) string { return th.dev.ID + "/native/" + sid }

func sessionsReport(sessions ...*pb.DaemonSession) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "native", Sessions: sessions}}}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDaemonSessionsAndState(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	if d.welcome.MachineId != th.dev.ID || d.welcome.HubId != th.ID {
		t.Fatalf("welcome %v", d.welcome)
	}
	if m := th.fleet.machine(th.dev.ID); m == nil || !m.Online || m.Name != "mac" || m.Os != "darwin" {
		t.Fatalf("machine %v", m)
	}
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	key := th.skey("claude:a")
	waitFor(t, "working session", func() bool {
		s := th.fleet.session(key)
		return s != nil && s.State == pb.SessionState_SESSION_STATE_WORKING && s.Title == "fix"
	})
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", Cursor: "1", Items: []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "hi"}},
	}}})
	<-d.acks
	// /clear: the pane now runs another session.
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:b", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "old session ended", func() bool {
		s := th.fleet.session(key)
		return s.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING && s.State == pb.SessionState_SESSION_STATE_OFFLINE && s.ContinuedBy == "claude:b"
	})
	n := th.fleet.count(func(*pb.Envelope) bool { return true })
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:b", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	d.disconnect()
	waitFor(t, "machine offline", func() bool { return !th.fleet.machine(th.dev.ID).Online })
	if got := th.fleet.count(func(*pb.Envelope) bool { return true }); got != n+1 {
		t.Fatalf("an unchanged report must not publish (got %d updates, want 1)", got-n)
	}
	if s := th.fleet.session(th.skey("claude:b")); s.State != pb.SessionState_SESSION_STATE_OFFLINE {
		t.Fatalf("sessions of an offline machine: %v", s.State)
	}
}

func TestUpdatedAtSurvivesDaemonRestart(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	report := func(st pb.HostStatus, at int64) {
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: st, UpdatedAtMs: at}))
	}
	report(pb.HostStatus_HOST_STATUS_IDLE, 1000)
	waitFor(t, "session", func() bool { s := th.fleet.session(key); return s != nil && s.UpdatedAtMs == 1000 })
	// The daemon restarted: same state, a new time.
	report(pb.HostStatus_HOST_STATUS_IDLE, 5000)
	report(pb.HostStatus_HOST_STATUS_WORKING, 6000)
	waitFor(t, "working", func() bool { return th.fleet.session(key).HostStatus == pb.HostStatus_HOST_STATUS_WORKING })
	if at := th.fleet.session(key).UpdatedAtMs; at != 6000 {
		t.Fatalf("updated at %d, want 6000", at)
	}
}

func TestItemsFoldAndResync(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	items := fixtureItems(t)
	key := th.skey("claude:a")
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	report := func(prev, cur string, its []*pb.Item) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: prev, Cursor: cur, Items: its,
		}}})
	}
	report("", "100", items[:20])
	if a := <-d.acks; a.Resync || a.Cursor != "100" {
		t.Fatalf("ack %v", a)
	}
	report("999", "200", items[20:])
	a := <-d.acks
	if !a.Resync || a.Cursor != "100" || a.History != "h1" {
		t.Fatalf("a gap must ask for a resync from the hub's cursor: %v", a)
	}
	report("100", "200", items[20:])
	if a := <-d.acks; a.Resync {
		t.Fatalf("ack %v", a)
	}
	stored, _ := th.store.Items(key, 1, 0, 1000)
	if len(stored) != len(items) || stored[len(stored)-1].Seq != uint64(len(items)) {
		t.Fatalf("stored %d items", len(stored))
	}
	turns, _ := th.store.Turns(key, 0, 100)
	if len(turns) != 8 {
		t.Fatalf("stored %d turns", len(turns))
	}
	waitFor(t, "unread session with the last answer", func() bool {
		s := th.fleet.session(key)
		return s.State == pb.SessionState_SESSION_STATE_UNREAD && s.LastText == "The background build passed."
	})
	th.clock.add(time.Second)
	if err := th.markSeen(splitKey(key)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "seen", func() bool { return th.fleet.session(key).State == pb.SessionState_SESSION_STATE_IDLE })

	// After a reconnect the daemon resumes from the hub's cursor.
	d.disconnect()
	d2 := th.connect(t)
	if c := d2.welcome.Cursors; len(c) != 1 || c[0].SessionId != "claude:a" || c[0].Cursor != "200" || c[0].History != "h1" {
		t.Fatalf("cursors %v", c)
	}
	// A rewritten transcript starts over; it stops in a command.
	d2.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h2", Cursor: "5", Rewritten: true, Items: items[:2],
	}}})
	if a := <-d2.acks; a.Resync || a.History != "h2" {
		t.Fatalf("ack %v", a)
	}
	stored, _ = th.store.Items(key, 1, 0, 1000)
	if len(stored) != 2 {
		t.Fatalf("after rewrite: %d items", len(stored))
	}
	waitFor(t, "the command as the session's activity", func() bool {
		s := th.fleet.session(key)
		return s.ActivityKind == pb.ToolKind_TOOL_KIND_RUN && s.Activity == "touch spike-marker.txt"
	})
	d2.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h2", PrevCursor: "5", Cursor: "6", Items: items[2:5],
	}}})
	<-d2.acks
	waitFor(t, "no activity once the turn ends", func() bool {
		s := th.fleet.session(key)
		return s.Activity == "" && s.ActivitySinceMs == 0
	})
}

func openQuestion(d *fakeDaemon, t *testing.T, id string) {
	d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: id, Session: &pb.SessionRef{SessionId: "claude:a"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
			Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a color"}}}},
		},
	}}})
}

func answer(label string) *pb.Resolution {
	return &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{{Question: "Pick a color", Selected: []string{label}}}}}}
}

func TestFirstAnswerWins(t *testing.T) {
	th := newTestHub(t)
	th.answerers = 1
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	openQuestion(d, t, "ix_1")
	waitFor(t, "card", func() bool {
		ix, s := th.fleet.ix("ix_1"), th.fleet.session(th.skey("claude:a"))
		return ix != nil && ix.State == pb.InteractionState_INTERACTION_STATE_PENDING &&
			s.State == pb.SessionState_SESSION_STATE_NEEDS_YOU && s.PendingInteractions == 1
	})

	d.gate = make(chan struct{})
	phone := &Device{ID: "d1", Name: "phone"}
	tablet := &Device{ID: "d2", Name: "tablet"}
	first := make(chan error, 1)
	go func() {
		first <- th.resolve(phone, &pb.ResolveInteraction{InteractionId: "ix_1", Resolution: answer("Blue"), RequestId: "r1"})
	}()
	got := <-d.resolves
	if got.GetResolution().GetAnswers().GetAnswers()[0].Selected[0] != "Blue" {
		t.Fatalf("forwarded %v", got)
	}
	// While the machine is still applying the first answer, a second loses.
	err := th.resolve(tablet, &pb.ResolveInteraction{InteractionId: "ix_1", Resolution: answer("Red"), RequestId: "r2"})
	pe, ok := err.(*protocol.Error)
	if !ok || pe.Code() != protocol.CodeAlreadyResolved {
		t.Fatalf("second answer: %v", err)
	}
	if by := pe.Msg.GetAlreadyResolved().GetResolvedBy(); by.GetDeviceName() != "phone" {
		t.Fatalf("already_resolved detail %v", pe.Msg)
	}
	close(d.gate)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	// A retry of the winning answer is fine.
	if err := th.resolve(phone, &pb.ResolveInteraction{InteractionId: "ix_1", Resolution: answer("Blue"), RequestId: "r1"}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-d.resolves:
		t.Fatalf("the machine must get exactly one answer, got another: %v", r)
	default:
	}
	d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: "native", InteractionId: "ix_1", Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED,
	}}})
	waitFor(t, "resolved card", func() bool {
		ix, s := th.fleet.ix("ix_1"), th.fleet.session(th.skey("claude:a"))
		return ix.State == pb.InteractionState_INTERACTION_STATE_RESOLVED && ix.ResolvedBy.GetDeviceId() == "d1" &&
			s.PendingInteractions == 0 && s.State == pb.SessionState_SESSION_STATE_WORKING
	})
}

func TestNobodyToAnswerHandsBack(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	openQuestion(d, t, "ix_1")
	r := <-d.resolves
	if r.InteractionId != "ix_1" || r.GetResolution().GetHandBack() == nil {
		t.Fatalf("got %v, want a hand-back", r)
	}
	if th.fleet.ix("ix_1") != nil {
		t.Fatal("a handed-back card must not reach the fleet")
	}

	// A question waiting in a transcript is on the computer's screen
	// already: it stays for whoever comes.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: "ix_2", Session: &pb.SessionRef{SessionId: "codex:a"}, Via: pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT,
			Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a color"}}}},
		},
	}}})
	waitFor(t, "transcript card", func() bool { return th.fleet.ix("ix_2") != nil })
	select {
	case r := <-d.resolves:
		t.Fatalf("handed back %v", r)
	default:
	}
}

func TestRuntimeInteractionDoesNotHandBack(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{
		SessionId: "claude:rt1", Agent: "claude", HostStatus: pb.HostStatus_HOST_STATUS_BLOCKED,
	}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey("claude:rt1")) != nil })

	// Headless runtime interactions have no terminal to hand back to: even when
	// nobody is connected or pushable, they must remain PENDING in fleet.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id:      "ix_rt_1",
			Session: &pb.SessionRef{SessionId: "claude:rt1"},
			Via:     pb.InteractionVia_INTERACTION_VIA_RUNTIME,
			Title:   "Allow bash command?",
			Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
				ToolName: "Bash",
				Summary:  "go test ./...",
				Options: []*pb.PermissionOption{
					{Id: "allow_once", Label: "Allow once", Kind: "allow_once"},
					{Id: "deny_once", Label: "Deny", Kind: "deny_once"},
				},
			}},
		},
	}}})
	waitFor(t, "runtime card pending", func() bool {
		ix := th.fleet.ix("ix_rt_1")
		return ix != nil && ix.State == pb.InteractionState_INTERACTION_STATE_PENDING
	})
	select {
	case r := <-d.resolves:
		t.Fatalf("runtime interaction was unexpectedly resolved/handed back: %v", r)
	default:
	}

	// Explicit HandBack against a runtime card is rejected with unsupported
	// and a plain Chinese message shown verbatim by older apps, leaving the card PENDING.
	err := th.resolve(&Device{ID: "d1", Name: "phone"}, &pb.ResolveInteraction{
		InteractionId: "ix_rt_1",
		Resolution:    &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}},
	})
	if protocol.CodeOf(err) != protocol.CodeUnsupported || !strings.Contains(err.Error(), "这个问题要在新版 App 里回答") {
		t.Fatalf("HandBack on runtime card err = %v, want unsupported with Chinese message", err)
	}
	if ix := th.fleet.ix("ix_rt_1"); ix == nil || ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
		t.Fatalf("runtime card state changed after rejected HandBack: %v", ix)
	}
}

func TestRuntimeCapabilityGating(t *testing.T) {
	th := newTestHub(t)

	// Connect a legacy daemon (without CapRuntime).
	dLegacy := th.connect(t)
	dLegacy.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		t.Errorf("legacy daemon without CapRuntime received runtime request: %T", req.Body)
		return nil, protocol.Errorf(protocol.CodeUnsupported, "should not be called")
	}
	dLegacy.send(t, sessionsReport(&pb.DaemonSession{
		SessionId: "claude:s1", Agent: "claude", HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
	}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey("claude:s1")) != nil })

	// Connect a legacy client (no CapRuntime) and a runtime-capable client.
	cLegacy, wLegacy := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	if !protocol.HasCap(wLegacy.GetCapabilities(), protocol.CapRuntime) {
		t.Fatalf("Welcome missing CapRuntime: %v", wLegacy.GetCapabilities())
	}
	cRuntime, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, func(h *pb.ClientHello) {
		h.Capabilities = []string{protocol.CapRuntime}
	})

	ref := &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "claude:s1"}
	runtimeReqs := []*pb.Envelope{
		{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref}}},
		{Body: &pb.Envelope_ListImportableSessions{ListImportableSessions: &pb.ListImportableSessions{MachineId: th.dev.ID, EnvId: "native"}}},
		{Body: &pb.Envelope_SideQuestion{SideQuestion: &pb.SideQuestion{Session: ref, Question: "hi?"}}},
		{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}},
	}

	// 1. Legacy client cannot call 800-range requests.
	for _, req := range runtimeReqs {
		if _, err := cLegacy.call(t, req); protocol.CodeOf(err) != protocol.CodeUnsupported {
			t.Errorf("legacy client %T err = %v, want unsupported", req.Body, err)
		}
	}

	// 2. Runtime client targeting daemon without CapRuntime gets unsupported (daemon not called).
	for _, req := range runtimeReqs {
		if _, err := cRuntime.call(t, req); protocol.CodeOf(err) != protocol.CodeUnsupported {
			t.Errorf("runtime client -> legacy daemon %T err = %v, want unsupported", req.Body, err)
		}
	}

	// 3. Reconnect daemon WITH CapRuntime and verify all 4 requests succeed.
	dLegacy.disconnect()
	dRt := th.connectWith(t, func(h *pb.DaemonHello) {
		h.Capabilities = append(h.Capabilities, protocol.CapRuntime)
	})
	if !protocol.HasCap(dRt.welcome.GetCapabilities(), protocol.CapRuntime) {
		t.Fatalf("DaemonWelcome missing CapRuntime: %v", dRt.welcome.GetCapabilities())
	}
	dRt.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		switch req.Body.(type) {
		case *pb.Envelope_ForkSession:
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
				Ref: &pb.SessionRef{EnvId: "native", SessionId: "claude:s2"},
			}}}, nil
		case *pb.Envelope_ListImportableSessions:
			return &pb.Envelope{Body: &pb.Envelope_ImportableSessionList{ImportableSessionList: &pb.ImportableSessionList{
				Sessions: []*pb.ImportableSession{{Agent: "claude", NativeId: "old-1"}},
			}}}, nil
		case *pb.Envelope_SideQuestion:
			return &pb.Envelope{Body: &pb.Envelope_SideQuestionReply{SideQuestionReply: &pb.SideQuestionReply{Answer: "42"}}}, nil
		case *pb.Envelope_ReleaseSession:
			return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
		}
		return nil, nil
	}

	if rep, err := cRuntime.call(t, runtimeReqs[0]); err != nil || rep.GetSessionSummary().GetRef().GetMachineId() != th.dev.ID {
		t.Fatalf("ForkSession = (%v, %v)", rep, err)
	}
	if rep, err := cRuntime.call(t, runtimeReqs[1]); err != nil || len(rep.GetImportableSessionList().GetSessions()) != 1 {
		t.Fatalf("ListImportableSessions = (%v, %v)", rep, err)
	}
	if rep, err := cRuntime.call(t, runtimeReqs[2]); err != nil || rep.GetSideQuestionReply().GetAnswer() != "42" {
		t.Fatalf("SideQuestion = (%v, %v)", rep, err)
	}
	if _, err := cRuntime.call(t, runtimeReqs[3]); err != nil {
		t.Fatalf("ReleaseSession = %v", err)
	}

	// 4. Form interaction: runtime client gets Form content; legacy client gets
	// Title only with Content stripped (both live push and initial snapshot).
	if _, err := cLegacy.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	_ = cLegacy.take(t, 1)
	if _, err := cRuntime.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	_ = cRuntime.take(t, 1)

	dRt.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id:      "ix_form_1",
			Session: &pb.SessionRef{SessionId: "claude:s1"},
			Via:     pb.InteractionVia_INTERACTION_VIA_RUNTIME,
			Title:   "Fill deploy details",
			Content: &pb.Interaction_Form{Form: &pb.FormRequest{
				Title:      "Deploy form",
				Message:    "Pick target",
				SchemaJson: `{"type":"object"}`,
			}},
		},
	}}})

	legacyUpd := cLegacy.take(t, 1)[0].GetFleetUpdate()
	if len(legacyUpd.GetInteractions()) != 1 {
		t.Fatalf("legacy client interactions = %v", legacyUpd.GetInteractions())
	}
	if lix := legacyUpd.Interactions[0]; lix.GetContent() != nil || lix.GetTitle() != "Fill deploy details" {
		t.Fatalf("legacy client form card not stripped cleanly: content=%v title=%q", lix.GetContent(), lix.GetTitle())
	}

	rtUpd := cRuntime.take(t, 1)[0].GetFleetUpdate()
	if len(rtUpd.GetInteractions()) != 1 || rtUpd.Interactions[0].GetForm().GetSchemaJson() != `{"type":"object"}` {
		t.Fatalf("runtime client did not receive full Form interaction: %v", rtUpd.GetInteractions())
	}

	// Late-subscribing legacy client snapshot also strips Form content.
	cLegacySnap, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	if _, err := cLegacySnap.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	snap := cLegacySnap.take(t, 1)[0].GetFleetUpdate()
	var found *pb.Interaction
	for _, ix := range snap.GetInteractions() {
		if ix.Id == "ix_form_1" {
			found = ix
		}
	}
	if found == nil || found.GetContent() != nil || found.GetTitle() != "Fill deploy details" {
		t.Fatalf("legacy snapshot form card not stripped: %v", found)
	}

	// 5. AlreadyResolved detail: runtime client sees FormDecision; legacy client
	// gets ResolvedBy with FormDecision stripped (no content_json leaked).
	formRes := &pb.Resolution{Decision: &pb.Resolution_Form{Form: &pb.FormDecision{
		Action: "accept", ContentJson: `{"env":"prod"}`,
	}}}
	if _, err := cRuntime.call(t, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: "ix_form_1", Resolution: formRes, RequestId: "req-win",
	}}}); err != nil {
		t.Fatalf("resolve form interaction: %v", err)
	}
	_, errRt := cRuntime.call(t, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: "ix_form_1", Resolution: formRes, RequestId: "req-dup-rt",
	}}})
	var peRt *protocol.Error
	if !errors.As(errRt, &peRt) || peRt.Msg.GetAlreadyResolved().GetResolution().GetForm().GetContentJson() != `{"env":"prod"}` {
		t.Fatalf("runtime client AlreadyResolved = %v, want FormDecision preserved", errRt)
	}
	_, errLegacy := cLegacy.call(t, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: "ix_form_1", Resolution: formRes, RequestId: "req-dup-old",
	}}})
	var peLegacy *protocol.Error
	if !errors.As(errLegacy, &peLegacy) || peLegacy.Msg.GetCode() != protocol.CodeAlreadyResolved {
		t.Fatalf("legacy client AlreadyResolved err = %v", errLegacy)
	}
	arLegacy := peLegacy.Msg.GetAlreadyResolved()
	if arLegacy.GetResolvedBy().GetDeviceId() == "" || arLegacy.GetResolution() != nil {
		t.Fatalf("legacy AlreadyResolved did not strip FormDecision cleanly: %+v", arLegacy)
	}
}

func TestFilterFleetForLegacyCopiesAllFields(t *testing.T) {
	upd := &pb.FleetUpdate{
		Rev:      42,
		Full:     true,
		Machines: []*pb.Machine{{MachineId: "m1"}},
		Envs:     []*pb.Env{{MachineId: "m1", EnvId: "runtime"}},
		Sessions: []*pb.SessionSummary{{Ref: &pb.SessionRef{MachineId: "m1", EnvId: "runtime", SessionId: "claude:1"}}},
		Interactions: []*pb.Interaction{{
			Id:      "ix_form",
			Title:   "Form title",
			Via:     pb.InteractionVia_INTERACTION_VIA_RUNTIME,
			Content: &pb.Interaction_Form{Form: &pb.FormRequest{Title: "Inner", SchemaJson: `{}`}},
		}},
		Deleted:       []*pb.Deleted{{Kind: "session", Key: "m1/runtime/old"}},
		Personas:      []*pb.Persona{{Family: "claude", ImageId: "img1"}},
		Projects:      []*pb.Project{{Id: "project-one"}},
		Tasks:         []*pb.Task{{Id: "task-one", ProjectId: "project-one"}},
		Spaces:        []*pb.LinkedSpace{{HubId: "h1", Name: "work", Waiting: 1, Reachable: true, Relay: true}},
		Cursor:        &pb.FleetCursor{Seq: 9, Epoch: "new"},
		AfterCursor:   &pb.FleetCursor{Seq: 8, Epoch: "old"},
		Replay:        []*pb.FleetUpdate{{Rev: 42}},
		ReplaceSpaces: true,
	}

	// Ensure our test fixture populates every descriptor field on FleetUpdate so
	// future additions cannot silently skip coverage.
	fields := upd.ProtoReflect().Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if !upd.ProtoReflect().Has(fd) {
			t.Fatalf("test fixture missing FleetUpdate field %q; update TestFilterFleetForLegacyCopiesAllFields", fd.Name())
		}
	}

	filtered := filterFleetForLegacy(upd)
	if len(filtered.Interactions) != 1 || filtered.Interactions[0].GetContent() != nil || filtered.Interactions[0].GetTitle() != "Form title" {
		t.Fatalf("filtered interaction = %+v", filtered.Interactions)
	}
	// Every non-interaction field must match upd verbatim.
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Name() == "interactions" {
			continue
		}
		got := filtered.ProtoReflect().Get(fd)
		want := upd.ProtoReflect().Get(fd)
		if fd.IsList() {
			gl, wl := got.List(), want.List()
			if gl.Len() != wl.Len() {
				t.Errorf("field %s len = %d, want %d", fd.Name(), gl.Len(), wl.Len())
				continue
			}
			for j := range wl.Len() {
				if !proto.Equal(gl.Get(j).Message().Interface(), wl.Get(j).Message().Interface()) {
					t.Errorf("field %s[%d] mismatch", fd.Name(), j)
				}
			}
		} else if !got.Equal(want) {
			t.Errorf("field %s = %v, want %v", fd.Name(), got, want)
		}
	}
}

type welcomeOnlyHandler struct {
	caps []string
}

func (w *welcomeOnlyHandler) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetLinkHello() != nil {
		return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: &pb.DaemonWelcome{
			HubId: "up", MachineId: "m1", Capabilities: w.caps,
		}}}, nil
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "")
}

func (w *welcomeOnlyHandler) HandleEvent(_ context.Context, _ *pb.Envelope) {}

func TestLinkPeerSupportsRuntimeFollowsWelcome(t *testing.T) {
	for _, tc := range []struct {
		name string
		caps []string
		want bool
	}{
		{"without_runtime", []string{protocol.CapTeams}, false},
		{"with_runtime", []string{protocol.CapTeams, protocol.CapRuntime}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th := newTestHub(t)
			a, b := protocol.Pipe()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			up := protocol.NewConn(b, &welcomeOnlyHandler{caps: tc.caps}, nil)
			go up.Run(ctx)

			done := make(chan error, 1)
			go func() {
				done <- th.ServeLink(ctx, a, &Device{ID: "link-1", Name: "up", Role: pb.DeviceRole_DEVICE_ROLE_HUBLINK})
			}()

			var peer *linkPeer
			waitFor(t, "peer welcomed", func() bool {
				th.mu.Lock()
				defer th.mu.Unlock()
				for p := range th.peers {
					if p.welcomed.Load() {
						peer = p
						return true
					}
				}
				return false
			})
			if got := peer.supportsRuntime(); got != tc.want {
				t.Fatalf("linkPeer.supportsRuntime() = %v, want %v (caps=%v)", got, tc.want, tc.caps)
			}
			cancel()
			<-done
		})
	}
}

func TestAnsweredOnComputer(t *testing.T) {
	th := newTestHub(t)
	th.answerers = 1
	d := th.connect(t)
	openQuestion(d, t, "ix_1")
	waitFor(t, "card", func() bool { return th.fleet.ix("ix_1") != nil })
	d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: "native", InteractionId: "ix_1", Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY,
	}}})
	waitFor(t, "answered locally", func() bool {
		ix := th.fleet.ix("ix_1")
		return ix.State == pb.InteractionState_INTERACTION_STATE_RESOLVED && ix.ResolvedBy.GetDeviceId() == localDeviceID
	})
	err := th.resolve(&Device{ID: "d1"}, &pb.ResolveInteraction{InteractionId: "ix_1", Resolution: answer("Blue")})
	if protocol.CodeOf(err) != protocol.CodeAlreadyResolved {
		t.Fatalf("late answer: %v", err)
	}
}

func TestCardsOfGoneMachinesExpire(t *testing.T) {
	th := newTestHub(t)
	th.answerers = 1
	d := th.connect(t)
	openQuestion(d, t, "ix_1")
	openQuestion(d, t, "ix_2")
	waitFor(t, "cards", func() bool { return th.fleet.ix("ix_2") != nil })
	d.disconnect()

	// Back within the grace period, re-announcing only one card.
	th.clock.add(time.Minute)
	th.sweep()
	d2 := th.connect(t)
	openQuestion(d2, t, "ix_2")
	waitFor(t, "re-announced", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return th.ixs["ix_2"].gen == th.gen
	})
	th.clock.add(reannounceGrace + time.Second)
	th.sweep()
	if th.fleet.ix("ix_1").State != pb.InteractionState_INTERACTION_STATE_EXPIRED {
		t.Fatal("a card the machine did not re-announce must expire")
	}
	if th.fleet.ix("ix_2").State != pb.InteractionState_INTERACTION_STATE_PENDING {
		t.Fatal("a re-announced card stays open")
	}
	// Closed cards are forgotten after a while.
	th.clock.add(closedKeep + time.Second)
	th.sweep()
	if th.fleet.ix("ix_1") != nil {
		t.Fatal("old closed cards must be deleted")
	}
}

func TestResolveRetriedAfterReconnect(t *testing.T) {
	th := newTestHub(t)
	th.answerers = 1
	d := th.connect(t)
	openQuestion(d, t, "ix_1")
	waitFor(t, "card", func() bool { return th.fleet.ix("ix_1") != nil })
	d.resolveErr = protocol.Errorf(protocol.CodeDisconnected, "lost")
	if err := th.resolve(&Device{ID: "d1"}, &pb.ResolveInteraction{InteractionId: "ix_1", Resolution: answer("Blue")}); err != nil {
		t.Fatalf("an answer lost on the way is kept: %v", err)
	}
	<-d.resolves
	d.disconnect()
	d2 := th.connect(t)
	openQuestion(d2, t, "ix_1")
	r := <-d2.resolves
	if r.GetResolution().GetAnswers() == nil {
		t.Fatalf("the hub must send the kept answer again: %v", r)
	}
}

func TestRenamedSessionReplacesTheOld(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "codex:pane-w1:p1", Agent: "codex", PaneId: "w1:p1", HostStatus: pb.HostStatus_HOST_STATUS_BLOCKED}))
	waitFor(t, "provisional", func() bool { return th.fleet.session(th.skey("codex:pane-w1:p1")) != nil })
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "codex:s1", Agent: "codex", PaneId: "w1:p1", RenamedFrom: "codex:pane-w1:p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "renamed", func() bool {
		return th.fleet.session(th.skey("codex:s1")) != nil && th.fleet.session(th.skey("codex:pane-w1:p1")) == nil
	})
}

func TestEndedEmptySessionIsDeleted(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "codex:pane-w1:p1", Agent: "codex", PaneId: "w1:p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey("codex:pane-w1:p1")) != nil })
	d.send(t, sessionsReport())
	waitFor(t, "deleted", func() bool { return th.fleet.session(th.skey("codex:pane-w1:p1")) == nil })
}

// A session the host says is gone for good goes with its transcript; one
// it only stops listing ends as before.
func TestForgottenSession(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "acme:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE},
		&pb.DaemonSession{SessionId: "acme:b", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	for _, sid := range []string{"acme:a", "acme:b"} {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: sid, History: "h", Cursor: "1", Items: []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "hi"}},
		}}})
		<-d.acks
	}
	r := sessionsReport()
	r.GetSessionsReport().Forget = []string{"acme:a", "acme:nope"}
	d.send(t, r)
	waitFor(t, "forgotten", func() bool {
		b := th.fleet.session(th.skey("acme:b"))
		return th.fleet.session(th.skey("acme:a")) == nil && b != nil && b.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING
	})
	if items, _ := th.store.Items(th.skey("acme:a"), 1, 0, 10); len(items) != 0 {
		t.Fatalf("transcript kept: %v", items)
	}
	if items, _ := th.store.Items(th.skey("acme:b"), 1, 0, 10); len(items) != 1 {
		t.Fatalf("ended one lost its transcript: %v", items)
	}
}

// page is a session page subscribed to a session.
type page struct {
	*mirror
	front bool
}

func (p *page) inFront() bool { return p.front }

func TestSeenWhileWatched(t *testing.T) {
	for _, front := range []bool{true, false} {
		th := newTestHub(t)
		d := th.connect(t)
		items := fixtureItems(t)
		key := th.skey("claude:a")
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
		waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })
		p := &page{mirror: newMirror(), front: front}
		if err := th.subscribeSession(p, splitKey(key), 0, ""); err != nil {
			t.Fatal(err)
		}
		th.clock.add(time.Second)
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: "claude:a", History: "h1", Cursor: "100", Items: items,
		}}})
		<-d.acks
		want := pb.SessionState_SESSION_STATE_UNREAD
		if front {
			want = pb.SessionState_SESSION_STATE_IDLE
		}
		waitFor(t, want.String(), func() bool {
			s := th.fleet.session(key)
			return s.LastText != "" && s.State == want
		})
	}
}

// TestQueueClearedWhenIdle: what an agent queued is gone once it stops
// working, even when its transcript never said it took it (F15).
func TestQueueClearedWhenIdle(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	working := &pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}
	d.send(t, sessionsReport(working))
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", Cursor: "1", Items: []*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true},
			{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: "and then lint"},
		},
	}}})
	<-d.acks
	waitFor(t, "queued", func() bool { return len(th.fleet.session(key).GetQueued()) == 1 })
	// Still working, reported again: the queue stays.
	d.send(t, sessionsReport(working))
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	waitFor(t, "queue cleared", func() bool {
		s := th.fleet.session(key)
		return s.HostStatus == pb.HostStatus_HOST_STATUS_DONE && len(s.Queued) == 0
	})
}

// R7 low 12: an App without CapRuntime shows what it sent to a working
// Codex or Pi as queued by itself; a headless runtime session also reports
// that queue, so the App showed it twice. For such an App a runtime session
// of an agent other than Claude carries no queue; Claude's stays, and an
// App with CapRuntime sees every queue.
func TestLegacyAppSeesNoRuntimeQueueOfOtherAgents(t *testing.T) {
	th := newTestHub(t)
	d := th.connectWith(t, func(h *pb.DaemonHello) {
		h.Capabilities = append(h.Capabilities, protocol.CapRuntime)
		h.Envs[0].HostKind = "herdr"
		h.Envs = append(h.Envs, &pb.EnvInfo{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: "runtime"})
	})
	cLegacy, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	cRuntime, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, func(h *pb.ClientHello) {
		h.Capabilities = []string{protocol.CapRuntime}
	})
	working := func(sid, agent string) *pb.DaemonSession {
		return &pb.DaemonSession{SessionId: sid, Agent: agent, HostStatus: pb.HostStatus_HOST_STATUS_WORKING}
	}
	// A SessionsReport lists every session of its environment.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "runtime", Sessions: []*pb.DaemonSession{
		working("codex:a", "codex"), working("claude:b", "claude"),
	}}}})
	d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "native", Sessions: []*pb.DaemonSession{
		working("pi:c", "pi"),
	}}}})
	queue := func(env, sid, text string) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: env, SessionId: sid, History: "h1", Cursor: "1", Items: []*pb.Item{
				{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true},
				{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: text},
			},
		}}})
		<-d.acks
		key := th.dev.ID + "/" + env + "/" + sid
		waitFor(t, "queued "+key, func() bool { return len(th.fleet.session(key).GetQueued()) == 1 })
	}
	queue("runtime", "codex:a", "codex next")
	queue("runtime", "claude:b", "claude next")
	queue("native", "pi:c", "pi under herdr")

	queuedOf := func(c *fakeClient) map[string][]string {
		if _, err := c.call(t, subscribe("fleet", 0, "")); err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, s := range c.take(t, 1)[0].GetFleetUpdate().GetSessions() {
			out[s.GetRef().GetSessionId()] = s.GetQueued()
		}
		return out
	}
	legacy := queuedOf(cLegacy)
	if len(legacy["codex:a"]) != 0 {
		t.Fatalf("legacy App gets the runtime Codex queue: %v", legacy["codex:a"])
	}
	if len(legacy["claude:b"]) != 1 || len(legacy["pi:c"]) != 1 {
		t.Fatalf("legacy App lost a queue it shows: %v", legacy)
	}
	rt := queuedOf(cRuntime)
	if len(rt["codex:a"]) != 1 || len(rt["claude:b"]) != 1 {
		t.Fatalf("runtime App: %v", rt)
	}
	// A live update too: the Codex session changes (a title), its queue
	// still in the summary.
	renamed := working("codex:a", "codex")
	renamed.Title = "renamed"
	d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "runtime", Sessions: []*pb.DaemonSession{
		renamed, working("claude:b", "claude"),
	}}}})
	waitFor(t, "renamed", func() bool { return th.fleet.session(th.dev.ID+"/runtime/codex:a").GetTitle() == "renamed" })
	if q := th.fleet.session(th.dev.ID + "/runtime/codex:a").GetQueued(); len(q) != 1 {
		t.Fatalf("the hub's own view lost the queue: %v", q)
	}
	for _, ev := range cLegacy.take(t, 1) {
		for _, s := range ev.GetFleetUpdate().GetSessions() {
			if len(s.GetQueued()) != 0 && s.GetAgent() == "codex" {
				t.Fatalf("legacy App live update carries the runtime Codex queue: %v", s.GetQueued())
			}
		}
	}
}
