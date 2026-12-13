package hub

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// Hub chaining, the remote side (docs/architecture.md §11.2,
// docs/protocol.md §11.7): a hub that chains this one connects with a
// hublink token. To it, this hub is a daemon of the machines the token's
// scope names. The link follows the fleet like an app does and reports
// what it sees as their daemons would; items go from this hub's copy, a
// page at a time. What the other hub asks for its clients is done as if
// one of this hub's apps asked.

const (
	// Events waiting to go to the other hub; past this it is dropped and
	// catches up when it reconnects.
	linkQueue = 8192
	// A report of items not acknowledged by then goes again.
	linkAckWait = 30 * time.Second
)

// linkPeer is a hub chaining this one.
type linkPeer struct {
	h *Hub
	// The token's device, with the role its scope gives it here.
	dev   *Device
	scope LinkScope
	t     protocol.Transport
	conn  *protocol.Conn
	log   *slog.Logger
	in    chan *pb.Envelope
	// Whether anyone at the other hub can answer cards (LinkState).
	canAnswer atomic.Bool
	runtime   atomic.Bool
	welcomed  atomic.Bool
	dropped   atomic.Bool

	// Only the worker touches these.
	machines map[string]bool                         // machines reported
	lists    map[string]map[string]*pb.DaemonSession // last list of each env, by session
	ixs      map[string]pb.InteractionState          // last state reported of each card

	// Item streams, also touched by acknowledgements.
	smu     sync.Mutex
	streams map[string]*linkStream
	kicks   map[string]bool
	wake    chan struct{}

	attMu       sync.Mutex
	attTimer    *time.Timer
	lastWaiting uint32
	attSent     bool
}

// linkStream is where the other hub's copy of a session's items ends.
type linkStream struct {
	history string
	sent    uint64
	// A report is out, not acknowledged since then.
	waiting time.Time
	more    bool
}

// ServeLink runs a link from a hub that chains this one until it ends.
func (h *Hub) ServeLink(ctx context.Context, t protocol.Transport, dev *Device) error {
	h.serving.Add(1)
	defer h.serving.Done()
	scope, err := ParseLinkScope(dev.Scope)
	if err != nil {
		return err
	}
	p := &linkPeer{
		h: h, scope: scope, t: t, log: h.log.With("hublink", dev.ID),
		dev:      &Device{ID: dev.ID, Name: dev.Name, Role: scope.Role()},
		in:       make(chan *pb.Envelope, linkQueue),
		machines: map[string]bool{}, lists: map[string]map[string]*pb.DaemonSession{}, ixs: map[string]pb.InteractionState{},
		streams: map[string]*linkStream{}, kicks: map[string]bool{}, wake: make(chan struct{}, 1),
	}
	p.conn = protocol.NewConn(t, p, p.log)
	started := make(chan struct{})
	go func() {
		defer close(started)
		p.start(ctx)
	}()
	err = p.conn.Run(ctx)
	// Once it no longer signs the link up for anything.
	<-started
	p.stopAttention()
	h.mu.Lock()
	delete(h.peers, p)
	h.mu.Unlock()
	h.drop(p)
	h.closeTunnels(p, nil)
	p.log.Info("hub link ended", "name", logText(dev.Name))
	return err
}

func (p *linkPeer) close(code websocketCode, reason string) {
	if cc, ok := p.t.(codeCloser); ok {
		cc.CloseWith(code, reason)
	}
	p.conn.Close(reason)
}

// start says hello, then follows the fleet.
func (p *linkPeer) start(ctx context.Context) {
	h := p.h
	hello := &pb.LinkHello{ProtocolVersion: protocol.Version, HubId: h.ID, HubName: h.Name, ServerVersion: version.Version, Capabilities: linkCaps}
	if !p.scope.Relay {
		h.mu.Lock()
		for id, m := range h.machines {
			if p.ownLocked(id) && p.scope.Machine(id) {
				hello.Machines = append(hello.Machines, p.machineLocked(m))
				p.machines[id] = true
			}
		}
		h.mu.Unlock()
	}
	hctx, cancel := context.WithTimeout(ctx, callTimeout)
	reply, err := p.conn.Call(hctx, &pb.Envelope{Body: &pb.Envelope_LinkHello{LinkHello: hello}})
	cancel()
	w := reply.GetDaemonWelcome()
	if err != nil || w == nil {
		p.log.Info("hub link hello failed", "err", err)
		p.conn.Close("hello failed")
		return
	}
	p.runtime.Store(protocol.HasCap(w.GetCapabilities(), protocol.CapRuntime))
	p.smu.Lock()
	for _, c := range w.Cursors {
		p.streams[sessionKey(&pb.SessionRef{MachineId: c.MachineId, EnvId: c.EnvId, SessionId: c.SessionId})] = &linkStream{
			history: c.History, sent: cursorSeq(c.Cursor)}
	}
	p.smu.Unlock()
	p.welcomed.Store(true)
	h.mu.Lock()
	h.peers[p] = true
	h.mu.Unlock()
	if p.scope.Relay {
		p.log.Info("hub linked", "name", logText(p.dev.Name), "relay", true)
		p.kickAttention()
		return
	}
	p.log.Info("hub linked", "name", logText(p.dev.Name), "machines", len(hello.Machines))
	if err := h.subscribeFleet(p, 0); err != nil {
		p.log.Error("following the fleet failed", "err", err)
		p.conn.Close("internal error")
		return
	}
	go p.work(ctx)
}

// cursorSeq reads a cursor of a link's items: the last seq sent.
func cursorSeq(c string) uint64 {
	n, _ := strconv.ParseUint(c, 10, 64)
	return n
}

func seqCursor(n uint64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

// push takes what the hub sends this link as a subscriber: fleet changes,
// live tails, terminal frames and tunnel bytes. It never blocks.
func (p *linkPeer) push(ev *pb.Envelope) {
	select {
	case p.in <- ev:
	default:
		if p.dropped.CompareAndSwap(false, true) {
			p.log.Warn("hub link too slow; disconnecting")
			go p.close(protocol.CloseOverloaded, "too slow")
		}
	}
}

// kick asks for a session's new items to be sent. The caller may hold
// the hub's lock.
func (p *linkPeer) kick(skey string) {
	p.smu.Lock()
	p.kicks[skey] = true
	p.smu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// kickLinksLocked tells the links that reach a session about its new
// items.
func (h *Hub) kickLinksLocked(skey string) {
	if len(h.peers) == 0 {
		return
	}
	ref := splitKey(skey)
	for p := range h.peers {
		if p.reachLocked(ref.MachineId, ref.EnvId) {
			p.kick(skey)
		}
	}
}

// work reports to the other hub, in order.
func (p *linkPeer) work(ctx context.Context) {
	t := time.NewTicker(linkAckWait / 3)
	defer t.Stop()
	for {
		select {
		case <-p.conn.Done():
			return
		case ev := <-p.in:
			p.handle(ctx, ev)
		case <-p.wake:
			p.syncItems(ctx)
		case <-t.C:
			p.retry()
			p.syncItems(ctx)
		}
	}
}

func (p *linkPeer) notify(ctx context.Context, ev *pb.Envelope) {
	nctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := p.conn.Notify(nctx, ev); err != nil {
		p.log.Debug("notify failed", "err", err)
	}
}

func (p *linkPeer) supportsRuntime() bool { return p.runtime.Load() }

// handle turns what the hub pushed into what a daemon would report.
func (p *linkPeer) handle(ctx context.Context, ev *pb.Envelope) {
	switch b := ev.Body.(type) {
	case *pb.Envelope_FleetUpdate:
		for _, out := range p.fleet(b.FleetUpdate) {
			p.notify(ctx, out)
		}
	case *pb.Envelope_LiveTail, *pb.Envelope_TerminalFrame, *pb.Envelope_TunnelData, *pb.Envelope_TunnelClose:
		p.notify(ctx, ev)
	case *pb.Envelope_TerminalState:
		// To the other hub only the stream's own changes matter: another
		// device here took the pane, or the stream ended.
		switch b.TerminalState.GetMode() {
		case pb.TerminalMode_TERMINAL_MODE_TAKEN, pb.TerminalMode_TERMINAL_MODE_ENDED:
			p.notify(ctx, ev)
		}
	}
}

// ownLocked reports whether a machine is this hub's own: chained ones are
// not passed on.
func (p *linkPeer) ownLocked(machineID string) bool {
	m := p.h.machines[machineID]
	return m != nil && m.HubId == ""
}

// reachLocked reports whether the link reaches an environment.
func (p *linkPeer) reachLocked(machineID, envID string) bool {
	return p.ownLocked(machineID) && p.scope.Env(machineID, envID)
}

// machineLocked is a machine as the link reports it, with its
// environments in the scope.
func (p *linkPeer) machineLocked(m *pb.Machine) *pb.LinkMachine {
	lm := &pb.LinkMachine{Machine: proto.Clone(m).(*pb.Machine)}
	for _, e := range p.h.envs {
		if e.MachineId == m.MachineId && p.scope.Env(e.MachineId, e.EnvId) {
			lm.Envs = append(lm.Envs, envInfo(e))
		}
	}
	return lm
}

func envInfo(e *pb.Env) *pb.EnvInfo {
	caps := slices.DeleteFunc(slices.Clone(e.Caps), func(cap string) bool {
		return cap == protocol.EnvCapWorktrees
	})
	return &pb.EnvInfo{EnvId: e.EnvId, Name: e.Name, Os: e.Os, Arch: e.Arch, Status: e.Status, Error: e.Error,
		HostKind: e.HostKind, HostVersion: e.HostVersion, Agents: e.Agents, Caps: caps, Setup: e.Setup, Board: e.Board,
		FilesEnvId: e.FilesEnvId}
}

// fleet turns a fleet change into the events a daemon of these machines
// would send.
func (p *linkPeer) fleet(u *pb.FleetUpdate) []*pb.Envelope {
	h := p.h
	var out []*pb.Envelope
	envs := map[string]bool{} // "machine/env" whose sessions changed
	h.mu.Lock()
	defer h.mu.Unlock()
	gone := func(id string) {
		if p.machines[id] {
			delete(p.machines, id)
			out = append(out, &pb.Envelope{Body: &pb.Envelope_LinkMachine{LinkMachine: &pb.LinkMachine{
				Machine: &pb.Machine{MachineId: id}, Gone: true}}})
		}
	}
	for _, m := range u.Machines {
		if p.ownLocked(m.MachineId) && p.scope.Machine(m.MachineId) {
			p.machines[m.MachineId] = true
			out = append(out, &pb.Envelope{Body: &pb.Envelope_LinkMachine{LinkMachine: p.machineLocked(m)}})
		} else {
			gone(m.MachineId)
		}
	}
	for _, e := range u.Envs {
		if p.machines[e.MachineId] && p.scope.Env(e.MachineId, e.EnvId) {
			out = append(out, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{MachineId: e.MachineId, Env: envInfo(e)}}})
			if u.Full {
				// Its sessions, none or not: the other hub may hold some
				// that went meanwhile.
				envs[e.MachineId+"/"+e.EnvId] = true
			}
		}
	}
	for _, s := range u.Sessions {
		ref := s.GetRef()
		if p.machines[ref.GetMachineId()] && p.scope.Env(ref.MachineId, ref.EnvId) {
			envs[ref.MachineId+"/"+ref.EnvId] = true
			if u.Full {
				// Whatever the other hub misses of it.
				p.kick(sessionKey(ref))
			}
		}
	}
	for _, ix := range u.Interactions {
		ref := ix.GetSession()
		if p.machines[ref.GetMachineId()] && p.scope.Env(ref.MachineId, ref.EnvId) {
			if ev := p.interaction(ix); ev != nil {
				out = append(out, ev)
			}
		}
	}
	for _, d := range u.Deleted {
		switch d.Kind {
		case kindMachine:
			gone(d.Key)
		case kindSession:
			ref := splitKey(d.Key)
			if p.machines[ref.MachineId] && p.scope.Env(ref.MachineId, ref.EnvId) {
				envs[ref.MachineId+"/"+ref.EnvId] = true
			}
		case kindInteraction:
			delete(p.ixs, d.Key)
		}
	}
	for key := range envs {
		if ev := p.sessionsLocked(key); ev != nil {
			out = append(out, ev)
		}
	}
	return out
}

// sessionsLocked is the full list of an environment's sessions, ended
// ones too, when it changed since the last.
func (p *linkPeer) sessionsLocked(key string) *pb.Envelope {
	m, env, _ := strings.Cut(key, "/")
	list := map[string]*pb.DaemonSession{}
	r := &pb.SessionsReport{MachineId: m, EnvId: env}
	for _, skey := range p.h.sessionsOfLocked(key + "/") {
		ds := daemonSession(p.h.sessions[skey].sum)
		list[ds.SessionId] = ds
		r.Sessions = append(r.Sessions, ds)
	}
	last := p.lists[key]
	same := len(last) == len(list)
	for id, ds := range list {
		if same && !proto.Equal(last[id], ds) {
			same = false
		}
	}
	if same && last != nil {
		return nil
	}
	p.lists[key] = list
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: r}}
}

// daemonSession is a session as a daemon reports it, with what this hub
// knows of it beyond the host.
func daemonSession(s *pb.SessionSummary) *pb.DaemonSession {
	ds := &pb.DaemonSession{
		SessionId: s.GetRef().GetSessionId(), Agent: s.Agent, Title: agentTitle(s), Cwd: s.Cwd, Launcher: s.Launcher,
		WorkspaceName: s.WorkspaceName, TabName: s.TabName, PaneId: s.PaneId, HostStatus: s.HostStatus,
		LaunchedByBonfire: s.LaunchedByBonfire, HooksAttached: s.HooksAttached, Waiting: s.Waiting,
		ContinuedBy: s.ContinuedBy, UpdatedAtMs: s.UpdatedAtMs, Repo: s.Repo, RepoAvatar: s.RepoAvatar, Group: s.Group, Subgroup: s.Subgroup, BoardColumn: s.BoardColumn,
		Settings: &pb.SessionMeta{
			Model: s.Model, Effort: s.Effort, PermissionMode: s.PermissionMode, Efforts: s.Efforts,
			ContextTokens: s.ContextTokens, ContextWindow: s.ContextWindow, CostUsd: s.CostUsd,
		},
		SeenAtMs: s.SeenAtMs, AccountId: s.AccountId,
		Emoji: s.AgentEmoji, UserEmoji: userEmoji(s),
		UserTitle:   userTitle(s),
		DigestBrief: s.Brief,
		Trouble:     proto.CloneOf(s.Trouble),
	}
	if s.Role == pb.SessionRole_SESSION_ROLE_KEEPER {
		ds.TeamRole = s.Role
	}
	return ds
}

// userEmoji is the user's choice of a session's emoji, if any.
func userEmoji(s *pb.SessionSummary) string {
	if s.EmojiByUser {
		return s.Emoji
	}
	return ""
}

// interaction reports a card when its state changed for the other hub.
func (p *linkPeer) interaction(ix *pb.Interaction) *pb.Envelope {
	prev, known := p.ixs[ix.Id]
	p.ixs[ix.Id] = ix.State
	if known && prev == ix.State {
		return nil
	}
	ref := ix.GetSession()
	if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING {
		return &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: ref.GetEnvId(), Interaction: proto.Clone(ix).(*pb.Interaction)}}}
	}
	c := &pb.InteractionClosed{MachineId: ref.GetMachineId(), EnvId: ref.GetEnvId(), InteractionId: ix.Id,
		ResolvedBy: cloneMsg(ix.ResolvedBy), Resolution: cloneMsg(ix.Resolution)}
	switch ix.State {
	case pb.InteractionState_INTERACTION_STATE_RESOLVED:
		c.Reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED
		if ix.GetResolvedBy().GetDeviceId() == localDeviceID {
			c.Reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY
		}
	case pb.InteractionState_INTERACTION_STATE_HANDED_BACK:
		c.Reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK
	case pb.InteractionState_INTERACTION_STATE_EXPIRED:
		c.Reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED
	default:
		c.Reason = pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE
	}
	return &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: c}}
}

// syncItems sends the sessions' items the other hub misses, a page per
// session at a time.
func (p *linkPeer) syncItems(ctx context.Context) {
	p.smu.Lock()
	keys := make([]string, 0, len(p.kicks))
	for k := range p.kicks {
		keys = append(keys, k)
	}
	clear(p.kicks)
	p.smu.Unlock()
	for _, skey := range keys {
		if r := p.itemsReport(skey); r != nil {
			p.notify(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: r}})
		}
	}
}

// itemsReport is the next page of a session's items for the other hub,
// nil when it has them all or waits for an acknowledgement.
func (p *linkPeer) itemsReport(skey string) *pb.ItemsReport {
	h := p.h
	p.smu.Lock()
	ls := p.streams[skey]
	if ls == nil {
		ls = &linkStream{}
		p.streams[skey] = ls
	}
	if !ls.waiting.IsZero() {
		ls.more = true
		p.smu.Unlock()
		return nil
	}
	sent, hist := ls.sent, ls.history
	p.smu.Unlock()

	ref := splitKey(skey)
	h.mu.Lock()
	s := h.sessions[skey]
	if s == nil || !p.reachLocked(ref.MachineId, ref.EnvId) {
		h.mu.Unlock()
		return nil
	}
	if err := h.streamLocked(skey, s); err != nil {
		h.mu.Unlock()
		p.log.Warn("loading a stream failed", "session", skey, "err", err)
		return nil
	}
	st := s.stream
	last := st.NextSeq - 1
	// The other hub's copy is of another transcript: start over.
	rewritten := (hist != "" && hist != st.History) || sent > last
	from := sent + 1
	if rewritten {
		from = 1
	}
	var items []*pb.Item
	more := false
	if from <= last {
		var err error
		if items, more, err = h.pageLocked(skey, from, last); err != nil {
			h.mu.Unlock()
			p.log.Warn("reading items failed", "session", skey, "err", err)
			return nil
		}
	}
	h.mu.Unlock()
	if len(items) == 0 && (!rewritten || last > 0) {
		return nil
	}
	to := uint64(0)
	if !rewritten {
		to = sent
	}
	if n := len(items); n > 0 {
		to = items[n-1].Seq
	}
	p.smu.Lock()
	ls.waiting, ls.more = time.Now(), more
	p.smu.Unlock()
	return &pb.ItemsReport{MachineId: ref.MachineId, EnvId: ref.EnvId, SessionId: ref.SessionId, History: st.History,
		PrevCursor: seqCursor(sent), Cursor: seqCursor(to), Items: items, Rewritten: rewritten}
}

// ack takes the other hub's word on where its copy ends.
func (p *linkPeer) ack(a *pb.ItemsAck) {
	skey := sessionKey(&pb.SessionRef{MachineId: a.MachineId, EnvId: a.EnvId, SessionId: a.SessionId})
	p.smu.Lock()
	ls := p.streams[skey]
	if ls == nil {
		ls = &linkStream{}
		p.streams[skey] = ls
	}
	ls.sent, ls.history, ls.waiting = cursorSeq(a.Cursor), a.History, time.Time{}
	if ls.more || a.Resync {
		ls.more = false
		p.kicks[skey] = true
	}
	p.smu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// retry sends again what was not acknowledged in time.
func (p *linkPeer) retry() {
	p.smu.Lock()
	defer p.smu.Unlock()
	for skey, ls := range p.streams {
		if !ls.waiting.IsZero() && time.Since(ls.waiting) > linkAckWait {
			ls.waiting = time.Time{}
			p.kicks[skey] = true
		}
	}
}

// HandleEvent takes the other hub's acknowledgements, its word on
// answering, and what its clients do with streams.
func (p *linkPeer) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	h := p.h
	if p.scope.Relay {
		return
	}
	if b := ev.GetLinkState(); b != nil {
		p.canAnswer.Store(b.GetCanAnswer())
		return
	}
	if !p.welcomed.Load() {
		return
	}
	if !p.allowed(ev) {
		return
	}
	switch b := ev.Body.(type) {
	case *pb.Envelope_ItemsAck:
		p.ack(b.ItemsAck)
	case *pb.Envelope_WatchLive:
		p.watchLive(b.WatchLive.GetSession(), b.WatchLive.GetOn())
	case *pb.Envelope_TerminalInput:
		h.forwardTerminalEvent(p, b.TerminalInput.GetSession(), ev)
	case *pb.Envelope_TerminalResize:
		h.forwardTerminalEvent(p, b.TerminalResize.GetSession(), ev)
	case *pb.Envelope_TerminalScroll:
		h.forwardTerminalEvent(p, b.TerminalScroll.GetSession(), ev)
	case *pb.Envelope_TerminalClose:
		h.unsubscribeTerminal(p, b.TerminalClose.GetSession())
	case *pb.Envelope_TunnelData, *pb.Envelope_TunnelAck, *pb.Envelope_TunnelClose:
		h.tunnelFromClient(p, ev)
	}
}

// watchLive follows a session's live tail for the other hub, or stops.
func (p *linkPeer) watchLive(ref *pb.SessionRef, on bool) {
	h := p.h
	skey := sessionKey(ref)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return
	}
	switch {
	case on && !s.subs[p]:
		if len(s.subs) == 0 {
			h.watchLiveLocked(skey, true)
		}
		s.subs[p] = true
		if s.live != nil {
			p.push(&pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: s.live}})
		}
	case !on && s.subs[p]:
		delete(s.subs, p)
		h.unfollowedLocked(skey, s)
	}
}

// target is the environment a message from the other hub is about: its
// session's, or its machine and env ids.
func target(env *pb.Envelope) (machineID, envID string, ok bool) {
	m := env.ProtoReflect()
	od := m.Descriptor().Oneofs().ByName("body")
	fd := m.WhichOneof(od)
	if fd == nil || fd.Message() == nil {
		return "", "", false
	}
	body := m.Get(fd).Message()
	fields := body.Descriptor().Fields()
	if f := fields.ByName("session"); f != nil && f.Message() != nil && !f.IsList() && body.Has(f) {
		if ref, isRef := body.Get(f).Message().Interface().(*pb.SessionRef); isRef {
			return ref.GetMachineId(), ref.GetEnvId(), true
		}
	}
	if f := fields.ByName("machine_id"); f != nil && f.Kind() == protoreflect.StringKind {
		mid := body.Get(f).String()
		if e := fields.ByName("env_id"); e != nil && e.Kind() == protoreflect.StringKind {
			envID = body.Get(e).String()
		}
		return mid, envID, mid != ""
	}
	return "", "", false
}

// allowed reports whether the scope reaches what a message is about.
// Messages about nothing in particular (acks, tunnel bytes) are judged by
// what they name elsewhere.
func (p *linkPeer) allowed(env *pb.Envelope) bool {
	if p.scope.Relay {
		return false
	}
	h := p.h
	if r := env.GetResolveInteraction(); r != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		it := h.ixs[r.GetInteractionId()]
		return it != nil && p.reachLocked(it.ix.GetSession().GetMachineId(), it.ix.GetSession().GetEnvId())
	}
	if a := env.GetItemsAck(); a != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		return p.reachLocked(a.MachineId, a.EnvId)
	}
	m, e, ok := target(env)
	if !ok {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e == "" {
		return p.ownLocked(m) && p.scope.Machine(m)
	}
	return p.reachLocked(m, e)
}

// HandleRequest does what the other hub asks for its clients, as one of
// this hub's apps would have it done.
func (p *linkPeer) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	h := p.h
	if !p.welcomed.Load() {
		return nil, protocol.Errorf(protocol.CodeUnauthenticated, "not welcomed yet")
	}
	if p.scope.Relay {
		return nil, protocol.Errorf(protocol.CodeForbidden, "this link is relay-only")
	}
	if !p.allowed(req) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "outside this link's scope")
	}
	owner := p.dev.Role == pb.DeviceRole_DEVICE_ROLE_OWNER
	forbidden := func(what string) error {
		return protocol.Errorf(protocol.CodeForbidden, "this link may not %s", what)
	}
	switch b := req.Body.(type) {
	case *pb.Envelope_GetPairRequest, *pb.Envelope_AnswerPairRequest, *pb.Envelope_RequestLocalPairing:
		return nil, forbidden("access sign-in requests")
	case *pb.Envelope_SendMessage:
		r, err := h.sendMessage(b.SendMessage)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: r}}, err)
	case *pb.Envelope_StartSession:
		if !owner {
			return nil, forbidden("start sessions")
		}
		m := b.StartSession
		if m.GetDeferFirstMessage() {
			return nil, forbidden("defer the first message")
		}
		if m.GetParentSessionId() != "" {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
		}
		if m.GetValidateHeadlessMove() {
			return nil, forbidden("validate a headless move")
		}
		if m.GetWorktree() != nil {
			return nil, worktreeUnsupported()
		}
		m.Agent = ""
		// As from an app: team roles come from this hub's own team
		// requests only, and teams do not reach over a link.
		m.Role, m.ParentPaneId, m.TaskTitle = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "", ""
		// As from an app, too: it runs in the runtime environment sharing
		// the filesystem of the environment it names, and a session that
		// still runs in a terminal stays there.
		h.mu.Lock()
		err := h.routeStartLocked(m)
		if err == nil && !p.reachLocked(m.MachineId, m.EnvId) {
			err = protocol.Errorf(protocol.CodeForbidden, "outside this link's scope")
		}
		var running *pb.SessionSummary
		if err == nil {
			running = h.runningElsewhereLocked(m)
			if running == nil && h.resumingMovingSessionLocked(m) {
				err = protocol.Errorf("conflict", "the session is moving to headless")
			}
			if err == nil && running == nil && h.resumesFireKeeperLocked(m) {
				err = invalidf("start a new Fire Keeper instead of resuming the old session")
			}
		}
		h.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if running != nil {
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: proto.CloneOf(running)}}, nil
		}
		return h.executeCommand("start", "link/"+p.dev.ID, m.RequestId, func(t *transition) error {
			return h.queueStartLocked(t, proto.CloneOf(m), effectPlan{})
		})
	case *pb.Envelope_EndSession:
		if !owner {
			return nil, forbidden("end sessions")
		}
		return h.forwardSession(b.EndSession.GetSession(), req)
	case *pb.Envelope_NudgeSession, *pb.Envelope_ResolveTrouble:
		if !owner {
			return nil, forbidden("handle session trouble")
		}
		return h.troubleRequest(req)
	case *pb.Envelope_FocusSession:
		if !owner {
			return nil, forbidden("hand sessions back")
		}
		return h.forwardSession(b.FocusSession.GetSession(), req)
	case *pb.Envelope_SendKeys, *pb.Envelope_Interrupt, *pb.Envelope_SetSessionOptions, *pb.Envelope_Compact,
		*pb.Envelope_ListCommands, *pb.Envelope_ListChanges, *pb.Envelope_ListFiles, *pb.Envelope_FetchFile,
		*pb.Envelope_ReadScreen, *pb.Envelope_SourceItemFull:
		m, e, _ := target(req)
		return h.forward(m, e, req, callTimeout)
	case *pb.Envelope_ListModels:
		if s := b.ListModels.GetSession(); s != nil {
			return h.forwardSession(s, req)
		}
		m := b.ListModels
		// The models of a new session come from the environment it would
		// run in, as for an app.
		h.mu.Lock()
		m.EnvId = h.routeListLocked(m.MachineId, m.EnvId)
		reach := p.reachLocked(m.MachineId, m.EnvId)
		h.mu.Unlock()
		if !reach {
			return nil, protocol.Errorf(protocol.CodeForbidden, "outside this link's scope")
		}
		return h.forward(m.MachineId, m.EnvId, req, callTimeout)
	case *pb.Envelope_ListLaunchers:
		m := b.ListLaunchers
		h.mu.Lock()
		m.EnvId = h.routeListLocked(m.MachineId, m.EnvId)
		reach := p.reachLocked(m.MachineId, m.EnvId)
		h.mu.Unlock()
		if !reach {
			return nil, protocol.Errorf(protocol.CodeForbidden, "outside this link's scope")
		}
		return h.forward(m.MachineId, m.EnvId, req, callTimeout)
	case *pb.Envelope_QueueAction:
		return h.queueAction(b.QueueAction.GetSession(), req, callTimeout)
	case *pb.Envelope_Rewind:
		reply, err := h.queueAction(b.Rewind.GetSession(), req, rewindTimeout)
		if err == nil && b.Rewind.GetTurnId() != "" {
			h.abandonFrom(b.Rewind.GetSession(), b.Rewind.GetTurnId())
		}
		return reply, err
	case *pb.Envelope_ResolveInteraction:
		return nil, h.resolveFor(p.dev, b.ResolveInteraction, p.supportsRuntime())
	case *pb.Envelope_MarkSeen:
		return nil, h.markSeen(b.MarkSeen.GetSession())
	case *pb.Envelope_SetSessionEmoji:
		return okReply(h.setSessionEmoji(b.SetSessionEmoji))
	case *pb.Envelope_SetSessionTitle:
		return okReply(h.setSessionTitle(b.SetSessionTitle))
	case *pb.Envelope_MoveCard:
		return h.moveCard(req)
	case *pb.Envelope_TerminalOpen:
		if b.TerminalOpen.GetControl() != nil && !owner {
			return nil, forbidden("take over terminals")
		}
		st, err := p.terminalOpen(b.TerminalOpen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: st}}, err)
	case *pb.Envelope_PutFile:
		// Straight on to the machine, part by part: the other hub keeps
		// the file for its clients.
		return h.forwardSession(b.PutFile.GetSession(), req)
	case *pb.Envelope_ReadBlob:
		return p.readBlob(req)
	case *pb.Envelope_TunnelOpen:
		if !owner {
			return nil, forbidden("forward ports")
		}
		r, err := h.openTunnel(p, b.TunnelOpen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TunnelOpened{TunnelOpened: r}}, err)
	case *pb.Envelope_UpdateMachine:
		if !owner {
			return nil, forbidden("update machines")
		}
		r, err := h.updateMachine(b.UpdateMachine)
		return wrap(&pb.Envelope{Body: &pb.Envelope_UpdateStarted{UpdateStarted: r}}, err)
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
}

// terminalOpen puts the link's view of a session's terminal in a mode,
// as a daemon does for its hub (docs/protocol.md §11.5): watching, or
// driving at a size.
func (p *linkPeer) terminalOpen(m *pb.TerminalOpen) (*pb.TerminalState, error) {
	h := p.h
	ref := m.GetSession()
	key := sessionKey(ref)
	h.tmu.Lock()
	_, subscribed := h.terms[key].subscribed(p)
	h.tmu.Unlock()
	if !subscribed {
		if err := h.subscribeTerminal(p, p.dev, ref, 0, nil); err != nil {
			return nil, err
		}
	}
	if size := m.GetControl(); size != nil {
		st, err := h.terminalControl(p, p.dev, &pb.TerminalControl{Session: ref, Size: size, Force: m.GetForce()})
		if protocol.CodeOf(err) == protocol.CodeAttachBusy {
			return &pb.TerminalState{Session: ref, Mode: pb.TerminalMode_TERMINAL_MODE_BUSY}, nil
		}
		return st, err
	}
	// Watching again: let go of the pane if the link drove it.
	h.tmu.Lock()
	t := h.terms[key]
	driving := t != nil && t.driverC == p
	if driving && t.release != nil {
		t.release.Stop()
	}
	h.tmu.Unlock()
	if driving {
		h.doRelease(t, p)
	}
	h.tmu.Lock()
	defer h.tmu.Unlock()
	if t = h.terms[key]; t == nil {
		return &pb.TerminalState{Session: ref, Mode: pb.TerminalMode_TERMINAL_MODE_ENDED, Reason: "session_gone"}, nil
	}
	return t.stateFor(p), nil
}

// readBlob reads a part of a file for the other hub: from this hub's
// store when it has the file, else from the machine.
func (p *linkPeer) readBlob(req *pb.Envelope) (*pb.Envelope, error) {
	h := p.h
	m := req.GetReadBlob()
	if !protocol.ValidBlobID(m.GetBlobId()) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "bad file id")
	}
	var meta *BlobMeta
	var f *os.File
	if h.blobs != nil {
		var err error
		if meta, f, err = h.blobs.Open(m.GetBlobId()); err != nil {
			return nil, err
		}
	}
	if meta == nil {
		return h.forwardSession(m.GetSession(), req)
	}
	defer f.Close()
	limit := int(m.GetLimit())
	if limit <= 0 || limit > filePart {
		limit = filePart
	}
	buf := make([]byte, limit)
	n, err := f.ReadAt(buf, int64(m.GetOffset()))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return &pb.Envelope{Body: &pb.Envelope_BlobPart{BlobPart: &pb.BlobPart{
		Data: buf[:n], Size: uint64(meta.Size), Mime: meta.Mime, Name: meta.Name}}}, nil
}
