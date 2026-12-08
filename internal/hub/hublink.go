package hub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// Hub chaining, the aggregating side (docs/architecture.md §11.2,
// docs/protocol.md §11.7): the hub dials a remote hub and shows that hub's
// machines to its own clients. On the link the remote hub is one daemon of
// many machines; here each of them gets a daemonConn of its own over the
// link's connection, named "<remote hub id>:<its id there>", so the rest
// of the hub routes to them like to any machine.

// Link timing.
const (
	linkPingEvery = 30 * time.Second
	linkPingWait  = 60 * time.Second
)

// How often a link checks whether it was dropped and whether anyone here
// can answer; how long it waits for a token (variables for tests).
var (
	linkCheckEvery = 5 * time.Second
	linkTokenWait  = 30 * time.Second
)

// Link states, as `firelink link list` shows them.
const (
	LinkConnected = "connected"
	LinkOffline   = "offline"
	LinkDropped   = "dropped"
	LinkNoToken   = "no token"
	LinkRevoked   = "revoked"
	LinkRejected  = "rejected"
)

// LinkConfig is a remote hub to chain: a [[links]] entry of config.toml.
type LinkConfig struct {
	Name string
	// The remote hub's address, e.g. "https://hub.example.com:8443";
	// unused through tailcat.
	URL string
	// The remote hub's certificate pin when it is self-signed.
	Pin string
	// Holds the hublink token (`firelink link add` writes it). A secret.
	TokenFile string
	// Set to reach the remote hub through a tailcat tunnel (tailcat.go).
	Tailcat *TailcatConfig
	// Relay: this hub offers CONNECT to the remote hub (docs/spaces.md).
	Relay bool
}

// uplink is this hub's side of a link to a remote hub.
type uplink struct {
	h   *Hub
	cfg LinkConfig
	log *slog.Logger

	// Set while connected, under hub.mu.
	t          protocol.Transport
	conn       *protocol.Conn
	remoteID   string
	remoteName string
	caps       []string
	machines   map[string]*daemonConn // by the remote hub's id
	welcomed   bool
	// TCP address of the remote hub's TLS listener, for CONNECT.
	relayAddr string
	waiting   uint32
	// Wakes watch: the remote hub was welcomed.
	wake chan struct{}
	// Closed when run returns.
	done chan struct{}
}

// RunLinks keeps the hub's links to remote hubs up until ctx ends. A
// chained hub's machines whose link is gone from the config go too.
func (h *Hub) RunLinks(ctx context.Context, links []LinkConfig) {
	h.forgetUnlinked(links)
	for _, cfg := range links {
		u := &uplink{h: h, cfg: cfg, log: h.log.With("link", cfg.Name), machines: map[string]*daemonConn{},
			wake: make(chan struct{}, 1), done: make(chan struct{})}
		h.mu.Lock()
		h.uplinks = append(h.uplinks, u)
		h.mu.Unlock()
		go u.run(ctx)
	}
}

// forgetUnlinked removes the machines of chained hubs no link reaches.
func (h *Hub) forgetUnlinked(links []LinkConfig) {
	keep := map[string]bool{}
	for _, l := range links {
		row, err := h.store.Link(l.Name)
		if err != nil {
			h.log.Warn("reading a link failed", "link", l.Name, "err", err)
			return
		}
		if row.RemoteID != "" && !row.Off {
			keep[row.RemoteID] = true
		}
	}
	h.mu.Lock()
	var gone []string
	for id, m := range h.machines {
		if m.HubId != "" && !keep[m.HubId] {
			gone = append(gone, id)
		}
	}
	h.mu.Unlock()
	h.forgetMachines(gone)
}

// run connects and reconnects until ctx ends.
func (u *uplink) run(ctx context.Context) {
	defer close(u.done)
	delay := backoffMin
	var refused string // a token the remote hub turned away
	for ctx.Err() == nil {
		row, err := u.h.store.Link(u.cfg.Name)
		if err != nil {
			u.log.Warn("reading the link failed", "err", err)
		}
		if row.Off {
			u.status(LinkDropped, "")
			u.clearRelayState()
			if row.RemoteID != "" {
				u.h.forgetHub(row.RemoteID)
			}
			sleep(ctx, linkCheckEvery)
			continue
		}
		token, err := readTokenFile(u.cfg.TokenFile)
		if err != nil || token == refused {
			if err != nil {
				u.status(LinkNoToken, "run `firelink link add "+u.cfg.Name+" <code>`")
			}
			sleep(ctx, linkTokenWait)
			continue
		}
		start := time.Now()
		err = u.session(ctx, token)
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, errLinkDropped):
			delay = backoffMin
			continue
		case websocket.CloseStatus(err) == protocol.CloseRevoked:
			u.log.Warn("the remote hub revoked this link")
			u.status(LinkRevoked, "the remote hub revoked the token; get a new one")
			u.clearRelayState()
			u.forgetRemote()
			refused = token
			continue
		case websocket.CloseStatus(err) == protocol.CloseAuth, websocket.CloseStatus(err) == protocol.CloseVersion:
			u.log.Warn("the remote hub refused this link", "err", err)
			u.status(LinkRejected, err.Error())
			refused = token
			continue
		}
		if time.Since(start) > stableAfter {
			delay = backoffMin
		}
		wait := time.Duration(float64(delay) * (0.7 + 0.3*rand.Float64()))
		u.status(LinkOffline, errText(err))
		u.log.Info("link lost", "err", errText(err), "retry_in", wait.Round(time.Millisecond))
		sleep(ctx, wait)
		delay = min(delay*2, backoffMax)
	}
}

// Reconnect timing, as daemons have it (docs/protocol.md §3.2).
const (
	backoffMin  = time.Second
	backoffMax  = 30 * time.Second
	stableAfter = 10 * time.Second
)

var errLinkDropped = errors.New("the link was dropped")

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// errText is an error for the link's status and logs, which may hold
// the local end of a tailcat tunnel but never its address or the token.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return redactTailcat(err.Error())
}

func (u *uplink) status(st, errText string) {
	if err := u.h.store.SetLinkStatus(u.cfg.Name, st, errText); err != nil {
		u.log.Warn("recording the link's state failed", "err", err)
	}
}

func readTokenFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return t, nil
}

// session runs one connection, from dial to its end.
func (u *uplink) session(ctx context.Context, token string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	base := u.cfg.URL
	if u.cfg.Tailcat != nil {
		fw, err := startTailcat(ctx, *u.cfg.Tailcat, u.log)
		if err != nil {
			return err
		}
		defer fw.stop()
		base = "https://" + fw.addr
		go func() {
			// The tunnel went: so did the link.
			select {
			case <-fw.done:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	if addr, err := relayTCPAddr(base); err == nil {
		u.h.mu.Lock()
		u.relayAddr = addr
		u.h.mu.Unlock()
	}
	dctx, dcancel := context.WithTimeout(ctx, callTimeout)
	ws, _, err := websocket.Dial(dctx, linkURL(base), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bonfire " + token}},
		HTTPClient: certpin.Client(u.cfg.Pin),
	})
	dcancel()
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	t := protocol.NewWebSocket(ws)
	conn := protocol.NewConn(t, u, u.log)
	u.h.mu.Lock()
	u.t, u.conn, u.welcomed = t, conn, false
	u.h.mu.Unlock()
	go u.watch(ctx, conn)
	go linkPings(ctx, ws)
	err = conn.Run(ctx)
	conn.Close("bye")
	dropped := u.detach()
	if dropped {
		return errLinkDropped
	}
	return err
}

// linkURL is the WebSocket address of a hub's /v1/hublink.
func linkURL(base string) string {
	u := strings.TrimRight(base, "/")
	u = strings.Replace(u, "https://", "wss://", 1)
	u = strings.Replace(u, "http://", "ws://", 1)
	return u + "/v1/hublink"
}

// linkPings pings the remote hub so a dead link ends.
func linkPings(ctx context.Context, ws *websocket.Conn) {
	t := time.NewTicker(linkPingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, linkPingWait)
			err := ws.Ping(pctx)
			cancel()
			if err != nil {
				ws.Close(websocket.StatusGoingAway, "ping timeout")
				return
			}
		}
	}
}

// watch ends the connection once the link is dropped, and tells the
// remote hub whether anyone here can answer cards.
func (u *uplink) watch(ctx context.Context, conn *protocol.Conn) {
	t := time.NewTicker(linkCheckEvery)
	defer t.Stop()
	sent, known := false, false
	for {
		u.h.mu.Lock()
		ready := u.welcomed && u.conn == conn
		// Not the hubs chaining this one: they do not get the remote
		// hub's cards.
		can := u.h.answerers > 0 || u.h.pushable > 0
		u.h.mu.Unlock()
		if ready && (!known || can != sent) {
			nctx, cancel := context.WithTimeout(ctx, callTimeout)
			err := conn.Notify(nctx, &pb.Envelope{Body: &pb.Envelope_LinkState{LinkState: &pb.LinkState{CanAnswer: can}}})
			cancel()
			if err == nil {
				sent, known = can, true
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-conn.Done():
			return
		case <-u.wake:
			continue
		case <-t.C:
		}
		if row, err := u.h.store.Link(u.cfg.Name); err == nil && row.Off {
			u.log.Info("link dropped")
			conn.Close("dropped")
			return
		}
	}
}

// detach takes the remote machines offline as the connection ends; a
// dropped link's go entirely. It reports whether the link was dropped.
func (u *uplink) detach() bool {
	h := u.h
	h.mu.Lock()
	ds := u.machines
	u.machines = map[string]*daemonConn{}
	u.t, u.conn, u.welcomed, u.relayAddr = nil, nil, false, ""
	relay := u.cfg.Relay
	h.mu.Unlock()
	for _, d := range ds {
		h.daemonGone(d)
		h.closeTunnels(nil, d)
	}
	if relay {
		h.publishSpaces()
	}
	row, err := h.store.Link(u.cfg.Name)
	if err == nil && row.Off {
		u.clearRelayState()
		u.forgetRemote()
		return true
	}
	return false
}

// clearRelayState forgets the remote identity of a dropped or revoked link and
// closes any active CONNECT tunnels that were using it.
func (u *uplink) clearRelayState() {
	h := u.h
	h.mu.Lock()
	oldID := u.remoteID
	u.remoteID, u.welcomed, u.relayAddr = "", false, ""
	relay := u.cfg.Relay
	h.mu.Unlock()
	if oldID != "" {
		h.relays.closeSpace(oldID)
	}
	if relay {
		h.publishSpaces()
	}
}

// forgetRemote removes the remote hub's machines from the fleet.
func (u *uplink) forgetRemote() {
	row, err := u.h.store.Link(u.cfg.Name)
	if err == nil && row.RemoteID != "" {
		u.h.forgetHub(row.RemoteID)
	}
}

// remoteHub is the id of the hub a chained machine belongs to. Its
// fields never change, so callers may hold the hub's lock or not.
func (d *daemonConn) remoteHub() string {
	return strings.TrimSuffix(d.dev.ID, ":"+d.remote)
}

// toRemote is a message for the machine's hub: with its own machine ids.
func (d *daemonConn) toRemote(env *pb.Envelope) *pb.Envelope {
	prefix := d.remoteHub() + ":"
	return remapped(env, func(id string) string { return strings.TrimPrefix(id, prefix) })
}

// fromRemote is a message from the machine's hub, with this hub's names
// for its machines.
func (d *daemonConn) fromRemote(env *pb.Envelope) *pb.Envelope {
	hubID := d.remoteHub()
	return remapped(env, func(id string) string {
		if id == "" {
			return ""
		}
		return chainedID(hubID, id)
	})
}

// HandleRequest takes the remote hub's hello.
func (u *uplink) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	hello := req.GetLinkHello()
	if hello == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
	}
	w, err := u.hello(hello)
	if err != nil {
		return nil, err
	}
	return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: w}}, nil
}

// linkCaps is what this hub passes on over a link, either way.
var linkCaps = []string{protocol.CapTerminal, protocol.CapTunnel}

func (u *uplink) hello(m *pb.LinkHello) (*pb.DaemonWelcome, error) {
	h := u.h
	if m.ProtocolVersion != protocol.Version {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "protocol version %d is not supported", m.ProtocolVersion)
	}
	if !validID(m.HubId) || strings.Contains(m.HubId, ":") || m.HubId == h.ID {
		return nil, protocol.Errorf(protocol.CodeInvalid, "bad hub id")
	}
	row, err := h.store.Link(u.cfg.Name)
	if err != nil {
		return nil, err
	}
	if row.RemoteID != "" && row.RemoteID != m.HubId {
		// Another hub at this address now: the old one's machines go.
		h.forgetHub(row.RemoteID)
	}
	if err := h.store.SetLinkRemote(u.cfg.Name, m.HubId, m.HubName); err != nil {
		return nil, err
	}
	var caps []string
	for _, c := range linkCaps {
		if protocol.HasCap(m.Capabilities, c) {
			caps = append(caps, c)
		}
	}
	h.mu.Lock()
	u.remoteID, u.remoteName, u.caps = m.HubId, logText(m.HubName), caps
	h.mu.Unlock()

	listed := map[string]bool{}
	if u.cfg.Relay {
		if len(m.Machines) > 0 {
			u.log.Warn("ignoring machines on relay-only link", "remote_hub", m.HubId, "count", len(m.Machines))
		}
	} else {
		for _, lm := range m.Machines {
			if id := u.attach(lm); id != "" {
				listed[id] = true
			}
		}
	}
	// Machines the remote hub no longer passes on.
	var gone []string
	h.mu.Lock()
	for id, mach := range h.machines {
		if mach.HubId == m.HubId && !listed[id] {
			gone = append(gone, id)
		}
	}
	h.mu.Unlock()
	h.forgetMachines(gone)

	w := &pb.DaemonWelcome{HubId: h.ID, ServerVersion: version.Version, Capabilities: linkCaps}
	h.mu.Lock()
	ds := make([]*daemonConn, 0, len(u.machines))
	for _, d := range u.machines {
		ds = append(ds, d)
	}
	h.mu.Unlock()
	for _, d := range ds {
		cursors, err := h.store.Streams(d.dev.ID + "/")
		if err != nil {
			return nil, err
		}
		for skey, st := range cursors {
			ref := splitKey(skey)
			w.Cursors = append(w.Cursors, &pb.ItemCursor{MachineId: d.remote, EnvId: ref.EnvId, SessionId: ref.SessionId, History: st.History, Cursor: st.Cursor})
		}
	}
	h.mu.Lock()
	u.welcomed = true
	h.mu.Unlock()
	select {
	case u.wake <- struct{}{}:
	default:
	}
	u.status(LinkConnected, "")
	u.log.Info("linked", "remote_hub", m.HubId, "name", logText(m.HubName), "machines", len(ds), "relay", u.cfg.Relay)
	if u.cfg.Relay {
		h.publishSpaces()
	}
	return w, nil
}

// attach takes in a remote machine, or the news of one, and returns its
// id here; "" when it is not one to take.
func (u *uplink) attach(lm *pb.LinkMachine) string {
	h := u.h
	rm := lm.GetMachine()
	rid := rm.GetMachineId()
	// Only the remote hub's own machines: no chains of chains.
	if !validID(rid) || strings.Contains(rid, ":") || rm.GetHubId() != "" {
		return ""
	}
	h.mu.Lock()
	id := chainedID(u.remoteID, rid)
	if old := h.daemons[id]; u.conn == nil || (old != nil && old.link != u) {
		// Gone, or the same hub came over another link first.
		h.mu.Unlock()
		return ""
	}
	now := h.now()
	d := u.machines[rid]
	if d == nil {
		d = &daemonConn{hub: h, dev: &Device{ID: id, Name: rm.Name, Role: pb.DeviceRole_DEVICE_ROLE_MACHINE},
			t: u.t, conn: u.conn, log: u.log.With("machine", id), link: u, remote: rid}
		d.hello.Store(true)
		h.gen++
		d.gen, d.since, d.caps = h.gen, now, u.caps
		u.machines[rid] = d
		h.daemons[id] = d
		delete(h.offline, id)
	}
	mach := h.machines[id]
	if mach == nil {
		mach = &pb.Machine{MachineId: id}
		h.machines[id] = mach
	}
	before := proto.Clone(mach)
	mach.Name, mach.Online, mach.LastSeenMs = rm.Name, rm.Online, rm.LastSeenMs
	mach.DaemonVersion, mach.DaemonBuild, mach.UpdatesItself = rm.DaemonVersion, rm.DaemonBuild, rm.UpdatesItself
	mach.Os, mach.Arch, mach.Usage = rm.Os, rm.Arch, rm.Usage
	mach.LatestBuild, mach.LatestAtMs = rm.LatestBuild, rm.LatestAtMs
	mach.HubId, mach.HubName = u.remoteID, u.remoteName
	if mach.Name == "" {
		mach.Name = rid
	}
	d.dev.Name = mach.Name
	var changed []proto.Message
	if !proto.Equal(before, mach) {
		changed = append(changed, mach)
	}
	seen := map[string]bool{}
	for _, info := range lm.Envs {
		if !validID(info.GetEnvId()) {
			continue
		}
		seen[info.EnvId] = true
		e := h.envs[id+"/"+info.EnvId]
		var old proto.Message
		if e != nil {
			old = proto.Clone(e)
		}
		e, _ = h.putEnvLocked(id, info)
		if old == nil || !proto.Equal(old, e) {
			changed = append(changed, e)
		}
	}
	for _, e := range h.envs {
		if e.MachineId == id && !seen[e.EnvId] && e.Status != pb.EnvStatus_ENV_STATUS_OFFLINE {
			e.Status = pb.EnvStatus_ENV_STATUS_OFFLINE
			changed = append(changed, e)
		}
	}
	for _, skey := range h.sessionsOfLocked(id + "/") {
		s := h.sessions[skey]
		if st := h.stateLocked(s.sum); st != s.sum.State {
			s.sum.State = st
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
	h.mu.Unlock()
	h.renewLiveWatches(id)
	return id
}

// daemon is the machine a message from the remote hub is about.
func (u *uplink) daemon(remoteID string) *daemonConn {
	u.h.mu.Lock()
	defer u.h.mu.Unlock()
	if !u.welcomed {
		return nil
	}
	return u.machines[remoteID]
}

// HandleEvent applies what the remote hub reports, as its machines'
// daemons would.
func (u *uplink) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if u.cfg.Relay {
		if b, ok := ev.Body.(*pb.Envelope_LinkAttention); ok {
			u.applyAttention(b.LinkAttention)
			return
		}
		u.log.Warn("dropping non-attention event on relay-only link", "body", fmt.Sprintf("%T", ev.Body))
		return
	}
	h := u.h
	switch b := ev.Body.(type) {
	case *pb.Envelope_LinkMachine:
		lm := b.LinkMachine
		if lm.GetGone() {
			if d := u.daemon(lm.GetMachine().GetMachineId()); d != nil {
				u.forgetMachine(d)
			}
		} else if u.isWelcomed() {
			u.attach(lm)
		}
	case *pb.Envelope_EnvUpdate:
		if d := u.daemon(b.EnvUpdate.GetMachineId()); d != nil {
			h.envUpdate(d, b.EnvUpdate.GetEnv())
		}
	case *pb.Envelope_SessionsReport:
		if d := u.daemon(b.SessionsReport.GetMachineId()); d != nil {
			h.sessionsReport(d, b.SessionsReport)
		}
	case *pb.Envelope_ItemsReport:
		r := b.ItemsReport
		if d := u.daemon(r.GetMachineId()); d != nil {
			if ack := h.itemsReport(d, r); ack != nil {
				ack.MachineId = r.MachineId
				d.conn.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: ack}})
			}
		}
	case *pb.Envelope_InteractionOpened:
		if d := u.daemon(b.InteractionOpened.GetInteraction().GetSession().GetMachineId()); d != nil {
			h.interactionOpened(d, b.InteractionOpened)
		}
	case *pb.Envelope_InteractionClosed:
		if d := u.daemon(b.InteractionClosed.GetMachineId()); d != nil {
			h.interactionClosed(d, b.InteractionClosed)
		}
	case *pb.Envelope_LiveTail:
		if d := u.daemon(b.LiveTail.GetSession().GetMachineId()); d != nil {
			h.liveTail(d, b.LiveTail)
		}
	case *pb.Envelope_TerminalFrame:
		if d := u.daemon(b.TerminalFrame.GetSession().GetMachineId()); d != nil {
			h.terminalFrame(d, b.TerminalFrame)
		}
	case *pb.Envelope_TerminalState:
		if d := u.daemon(b.TerminalState.GetSession().GetMachineId()); d != nil {
			h.terminalStateReport(d, b.TerminalState)
		}
	case *pb.Envelope_TunnelData, *pb.Envelope_TunnelClose:
		id := ev.GetTunnelData().GetTunnelId()
		if c := ev.GetTunnelClose(); c != nil {
			id = c.GetTunnelId()
		}
		h.unMu.Lock()
		t := h.tunnels[id]
		h.unMu.Unlock()
		if t != nil && t.d.link == u {
			h.tunnelFromDaemon(t.d, ev)
		}
	case *pb.Envelope_LinkAttention:
		u.applyAttention(b.LinkAttention)
	default:
		u.log.Debug("ignoring event", "body", fmt.Sprintf("%T", ev.Body))
	}
}

func (u *uplink) isWelcomed() bool {
	u.h.mu.Lock()
	defer u.h.mu.Unlock()
	return u.welcomed
}

// forgetMachine removes a machine the remote hub no longer passes on.
func (u *uplink) forgetMachine(d *daemonConn) {
	h := u.h
	h.mu.Lock()
	if u.machines[d.remote] == d {
		delete(u.machines, d.remote)
	}
	h.mu.Unlock()
	h.daemonGone(d)
	h.closeTunnels(nil, d)
	h.forgetMachines([]string{d.dev.ID})
}

// forgetHub removes every machine of a chained hub.
func (h *Hub) forgetHub(hubID string) {
	h.mu.Lock()
	var gone []string
	for id, m := range h.machines {
		if m.HubId == hubID {
			gone = append(gone, id)
		}
	}
	h.mu.Unlock()
	h.forgetMachines(gone)
}

// forgetMachines removes machines from the fleet with all they had: their
// environments, sessions, items and cards.
func (h *Hub) forgetMachines(ids []string) {
	if len(ids) == 0 {
		return
	}
	h.mu.Lock()
	var dels []*pb.Deleted
	for _, id := range ids {
		if d := h.daemons[id]; d != nil && d.link != nil {
			delete(h.daemons, id)
		}
		delete(h.offline, id)
		if _, ok := h.machines[id]; ok {
			delete(h.machines, id)
			dels = append(dels, &pb.Deleted{Kind: kindMachine, Key: id})
		}
		for key, e := range h.envs {
			if e.MachineId == id {
				delete(h.envs, key)
				dels = append(dels, &pb.Deleted{Kind: kindEnv, Key: key})
			}
		}
		for _, skey := range h.sessionsOfLocked(id + "/") {
			delete(h.sessions, skey)
			delete(h.sendLocks, skey)
			dels = append(dels, &pb.Deleted{Kind: kindSession, Key: skey})
		}
		for ixID, it := range h.ixs {
			if it.machine == id {
				delete(h.ixs, ixID)
				dels = append(dels, &pb.Deleted{Kind: kindInteraction, Key: ixID})
			}
		}
	}
	h.publishLocked(nil, dels)
	h.mu.Unlock()
	for _, id := range ids {
		if err := h.store.DeleteStreams(id + "/"); err != nil {
			h.log.Warn("removing a machine's items failed", "machine", id, "err", err)
		}
		h.terminalsGone(id)
	}
	h.log.Info("chained machines removed", "count", len(ids))
}
