package hub

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Timing of the hub's housekeeping.
const (
	sweepEvery = 30 * time.Second
	// A disconnected machine's hooks keep waiting about two minutes before
	// they give up (daemon/hookclient.go); its cards outlive that a little.
	offlineGrace = 3 * time.Minute
	// After a reconnect the daemon re-announces what is still open.
	reannounceGrace = 30 * time.Second
	// Closed cards stay in the fleet so other devices can show who answered.
	closedKeep    = 10 * time.Minute
	tombstoneRevs = 100_000
	callTimeout   = 15 * time.Second
	// ResolvedBy.device_id when someone answered on the computer.
	localDeviceID = "local"
)

// sink receives events pushed to one client connection. push must not
// block; a client that cannot keep up is disconnected and resyncs.
type sink interface {
	push(ev *pb.Envelope)
}

// Hub keeps the fleet in memory over the store. Every change is written to
// the store before it is pushed, under one lock, so all subscribers see
// fleet revisions in order.
type Hub struct {
	store *Store
	log   *slog.Logger
	// Connections being served, so a stopping hub lets them finish
	// writing before its store closes (Drain).
	serving sync.WaitGroup
	now     func() time.Time
	ID      string
	Name    string

	mu           sync.Mutex
	rev          uint64
	gen          uint64
	machines     map[string]*pb.Machine
	envs         map[string]*pb.Env  // machine/env
	sessions     map[string]*session // machine/env/session
	ixs          map[string]*interaction
	personas     map[string]*pb.Persona // by family
	daemons      map[string]*daemonConn
	clients      map[*clientConn]bool
	offline      map[string]time.Time // machine → when its daemon left
	fleet        map[sink]bool
	pluginStates map[string]*pb.PluginState
	pluginRev    uint64
	hubPlugins   hubPluginState
	pairRequests pairRequestStore // guarded by mu
	// Connected clients that can answer interactions.
	answerers int
	outbox    outboxState
	sendLocks map[string]*sync.Mutex // one SendMessage at a time per session

	// Devices whose owner went back to the computer: no "done" pushes
	// (handoff.go).
	quiet map[string]quiet

	// Hub chaining (docs/architecture.md §11.2): the hubs that chain this
	// one (hublink_peer.go), and this hub's links to others (hublink.go).
	peers   map[*linkPeer]bool
	uplinks []*uplink
	// CONNECT relays (relay.go): tests replace dial/lookup; relays tracks limits.
	relayDial   func(context.Context, string, string) (net.Conn, error)
	relayLookup func(context.Context, string) ([]netip.Addr, error)
	relays      relayGate
	// Zero means the defaults in relay.go.
	relayMaxPerDevice, relayMaxPerSpace, relayMaxTotal, relayBytesPerSec int
	relayIdle                                                            time.Duration

	// Port forwarding (tunnels.go), apart from the fleet lock: by the
	// hub's id, and the hub's id by the phone's.
	unMu      sync.Mutex
	tunnels   map[string]*tunnel
	tunnelIDs map[tunnelKey]string

	// Push senders by platform, and how many devices would get a card's
	// push.
	senders  map[pb.PushPlatform]PushSender
	pushable int
	// Keeps iPhones' Live Activities while it runs (live_activity.go).
	activities *liveActivities

	// Terminal streams, apart from the fleet lock: frames are frequent.
	tmu   sync.Mutex
	terms map[string]*term // by session key

	// App releases for updates; nil turns them off.
	releases *Releases
	// Owner devices may publish bonfire builds over HTTP; otherwise only
	// `firelink release` on the hub's machine does (docs/architecture.md §14.2).
	daemonUploads bool
	// Behind a TLS-terminating proxy on this machine, and the header it
	// puts the client's address in (proxy.go).
	proxied     bool
	proxyHeader string
	// The built web client served at the root; nil serves nothing there
	// (web.go). allowedOrigins lists exact web origins permitted cross-origin
	// access to pairing, socket tickets, blobs, personas and ticket upgrades
	// (web_spaces.go).
	web            *Web
	allowedOrigins map[origin]bool

	// Files between phones and machines; nil turns them off.
	blobs *Blobs
	pmu   sync.Mutex
	pulls map[string]*blobPull // fetches from machines in flight, by id

	// Agent teams beyond the summaries (team.go). Under mu.
	team   teamState
	ledger ledgerState
	// Terminal-to-runtime moves, keyed by the old session. Under mu.
	headlessMoves map[string]*headlessMove
	headlessWaits headlessMoveWaits
	// The home page (attention.go), under mu: per session, the rules, and
	// the sessions brought back from the archive; nil until needed.
	attn  map[string]*attnState
	rules *pb.AttentionRules
	kept  map[string]int64
	// The hub's address for invites and install scripts (invite.go).
	inv invites
	// A newer firelink at the release address (hub_update.go), under mu.
	hubUpdate *pb.HubUpdate
}

type quiet struct{ since, until time.Time }

type session struct {
	sum    *pb.SessionSummary
	stream Stream
	loaded bool    // stream read from the store
	fold   *folder // nil until needed
	subs   map[sink]bool
	live   *pb.LiveTail // what the agent is writing, while followed
	// Each turn's edits by turn id, for the summary's totals (wall.go); nil
	// until read from the store.
	edits map[string][]*pb.FileEdit
	// To-do calls whose results are still to come, by tool_use_id.
	todoCalls      map[string]todoCall
	recent         []recentLine
	queueTurnPush  bool // set by the fold, consumed by the next fleet commit
	awaitingReport bool // committed launch not yet seen in a full report
	// Worktree operations on this session, guarded by Hub.mu.
	worktreeRemoving bool
	worktreeResuming int
	// Native conversation id and previous hub id, from the latest reports.
	agentSessionID, reportRenamedFrom string
	headlessStart                     *headlessStart
	reportedFire                      bool // exclude a provisional Fire Keeper from project discovery
	// When the agent was seen to stop working, and when items last came:
	// for a turn its transcript leaves open (stalled.go).
	stoppedAt, itemsAt time.Time
	// A card of the open turn was handed back to the computer: the agent
	// waits there, not stalled, until it writes or works again.
	handedBack bool
	trouble    troubleHistory
	// The attribution mode when the session was last reported or held.
	defaultCodexPaneAttribution bool
	// Real host status before the hub hid a missing default-mode Codex session.
	preDiscoveryStatus pb.HostStatus
	discoverySince     time.Time
}

type interaction struct {
	ix        *pb.Interaction
	machine   string
	gen       uint64 // daemon connection that last announced it
	delivered bool   // the daemon took the resolution
	requestID string
	answerErr error // an async answer may have reached the agent
	closedAt  time.Time
}

// New loads the hub's state. The store must have been initialized.
func New(store *Store, log *slog.Logger) (*Hub, error) {
	if log == nil {
		log = slog.Default()
	}
	// Embedded hubs can be created from an ordinary administrative Store.
	if marker, err := store.Meta(splitMarker); err != nil {
		return nil, err
	} else if merged, err := store.Meta(filesMergeMarker); err != nil {
		return nil, err
	} else if marker != splitV2 && marker != unsplitV2 || merged != filesMergedV1 {
		if err := store.initialize(true); err != nil {
			return nil, err
		}
	}
	id, name, err := store.Init("")
	if err != nil {
		return nil, err
	}
	h := &Hub{
		store: store, log: log, now: time.Now, ID: id, Name: name,
		machines:      map[string]*pb.Machine{},
		envs:          map[string]*pb.Env{},
		sessions:      map[string]*session{},
		ixs:           map[string]*interaction{},
		personas:      map[string]*pb.Persona{},
		daemons:       map[string]*daemonConn{},
		clients:       map[*clientConn]bool{},
		offline:       map[string]time.Time{},
		fleet:         map[sink]bool{},
		outbox:        newOutbox(),
		sendLocks:     map[string]*sync.Mutex{},
		terms:         map[string]*term{},
		senders:       map[pb.PushPlatform]PushSender{},
		pulls:         map[string]*blobPull{},
		quiet:         map[string]quiet{},
		peers:         map[*linkPeer]bool{},
		tunnels:       map[string]*tunnel{},
		tunnelIDs:     map[tunnelKey]string{},
		team:          newTeamState(),
		ledger:        newLedgerState(),
		headlessMoves: make(map[string]*headlessMove),
		headlessWaits: headlessMoveWaits{idle: 5 * time.Minute, handoff: 5 * time.Minute, end: 30 * time.Second},
		pairRequests: pairRequestStore{
			entries: make(map[string]*pairRequestEntry),
			created: make(map[string][]time.Time),
		},
	}
	h.team.escalateAfter = h.escalateAfterRuleLocked
	if h.rev, err = store.Rev(); err != nil {
		return nil, err
	}
	if err := h.load(); err != nil {
		return nil, fmt.Errorf("load: %w", err)
	}
	if err := store.pruneCommands(h.now()); err != nil {
		return nil, fmt.Errorf("pruning command history: %w", err)
	}
	h.pruneTroubleMeta(h.now())
	return h, nil
}

func (h *Hub) load() error {
	// Machines and environments first: where a project sits on a
	// filesystem is judged by the environments the machine has.
	for _, kind := range []string{kindMachine, kindEnv} {
		if err := h.loadKind(kind); err != nil {
			return err
		}
	}
	if err := h.loadArchivedProjects(); err != nil {
		return err
	}
	if err := h.loadProjectAliases(); err != nil {
		return err
	}
	for _, kind := range []string{kindSession, kindInteraction, kindPersona, kindProject, kindTask} {
		if err := h.loadKind(kind); err != nil {
			return err
		}
	}
	if err := h.loadUnreported(); err != nil {
		return err
	}
	// Nothing is connected yet.
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.upgradeTeamTimersLocked(); err != nil {
		return err
	}
	now := h.now()
	var changed []proto.Message
	for id, m := range h.machines {
		h.offline[id] = now
		if m.Online {
			m.Online = false
			changed = append(changed, m)
		}
	}
	for _, e := range h.envs {
		if e.Status != pb.EnvStatus_ENV_STATUS_OFFLINE {
			e.Status = pb.EnvStatus_ENV_STATUS_OFFLINE
			changed = append(changed, e)
		}
	}
	for _, s := range h.sessions {
		migrated := false
		if s.sum.TaskId == "" {
			for parent, depth := s, 0; parent != nil && depth <= teamDepthMax; depth++ {
				if task := h.findTaskLocked(sessionKey(parent.sum.Ref)); task != nil {
					s.sum.TaskId, migrated = task.Id, true
					break
				}
				if parent.sum.Parent == nil {
					break
				}
				parent = h.sessions[sessionKey(parent.sum.Parent)]
			}
		}
		// Recompute a hidden member's parent's counts even when the stored
		// status already reflects that the hub is offline.
		if st := h.stateLocked(s.sum); migrated || st != s.sum.State || paneUnverified(s.sum) && s.sum.GetParent() != nil {
			s.sum.State = st
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
	if err := h.restoreWakesLocked(); err != nil {
		return err
	}
	if err := h.restoreOutboxLocked(); err != nil {
		return err
	}
	if err := h.recoverFireKeeperSwapLocked(); err != nil {
		return err
	}
	if err := h.recoverHeadlessMovesLocked(); err != nil {
		return err
	}
	return h.recoverHandoffsLocked()
}

func (h *Hub) loadKind(kind string) error {
	objs, err := h.store.Load(kind)
	if err != nil {
		return err
	}
	for _, o := range objs {
		if err := h.loadObject(o); err != nil {
			h.log.Warn("skipping unreadable object", "kind", o.Kind, "key", o.Key, "err", err)
		}
	}
	return nil
}

func (h *Hub) loadObject(o Object) error {
	switch o.Kind {
	case kindProject:
		p := &pb.Project{}
		if err := proto.Unmarshal(o.Data, p); err != nil {
			return err
		}
		h.retainProject(&h.ledger.projectIndex, p)
	case kindTask:
		t := &pb.Task{}
		if err := proto.Unmarshal(o.Data, t); err != nil {
			return err
		}
		h.ledger.retainTask(t)
	case kindMachine:
		m := &pb.Machine{}
		if err := proto.Unmarshal(o.Data, m); err != nil {
			return err
		}
		h.machines[o.Key] = m
	case kindEnv:
		e := &pb.Env{}
		if err := proto.Unmarshal(o.Data, e); err != nil {
			return err
		}
		h.envs[o.Key] = e
	case kindSession:
		s := &pb.SessionSummary{}
		if err := proto.Unmarshal(o.Data, s); err != nil {
			return err
		}
		for i, task := range s.Background {
			s.Background[i] = withReportPreview(task)
		}
		h.sessions[o.Key] = &session{sum: s, subs: map[sink]bool{}}
	case kindInteraction:
		ix := &pb.Interaction{}
		if err := proto.Unmarshal(o.Data, ix); err != nil {
			return err
		}
		it := &interaction{ix: ix, machine: ix.GetSession().GetMachineId(), delivered: true}
		if ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
			it.closedAt = h.now()
		}
		h.ixs[o.Key] = it
	case kindPersona:
		p := &pb.Persona{}
		if err := proto.Unmarshal(o.Data, p); err != nil {
			return err
		}
		h.personas[o.Key] = p
	}
	return nil
}

// Run does housekeeping until ctx ends.
func (h *Hub) Run(ctx context.Context) {
	go h.runOutbox(ctx)
	go h.runTerminalKeepalives(ctx)
	go h.runLiveWatches(ctx)
	go h.runPusher(ctx)
	go h.runSummaryPusher(ctx)
	go h.runLiveActivities(ctx)
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	history := time.NewTicker(time.Hour)
	defer history.Stop()
	stall := time.NewTicker(stallEvery)
	defer stall.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-history.C:
			if err := h.store.pruneCommands(now); err != nil {
				h.log.Error("pruning command history", "err", err)
			}
		case <-stall.C:
			h.closeStalled()
		case <-t.C:
			h.sweep()
			h.teamSweep()
			h.sweepAttention()
			h.closeRevoked()
			h.refreshBuilds()
			if h.blobs != nil {
				h.blobs.Sweep()
			}
		}
	}
}

// Drain waits, up to d, for the connections being served to end: after
// Serve returns their handlers still write what the ends changed.
func (h *Hub) Drain(d time.Duration) {
	h.relays.closeAll()
	done := make(chan struct{})
	go func() {
		h.serving.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(d):
		h.log.Warn("connections still open at shutdown")
	}
}

// sweep expires cards nobody can answer, forgets old ones and ends stale holds.
func (h *Hub) sweep() {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	var changed []proto.Message
	var dels []*pb.Deleted
	h.expirePairRequestsLocked(now)
	touched := map[string]bool{}
	for id, it := range h.ixs {
		switch {
		case it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING:
			if h.lostLocked(it, now) {
				h.closeLocked(it, pb.InteractionState_INTERACTION_STATE_EXPIRED, now)
				changed = append(changed, it.ix)
				touched[sessionKey(it.ix.GetSession())] = true
			}
		case now.Sub(it.closedAt) > closedKeep:
			delete(h.ixs, id)
			dels = append(dels, &pb.Deleted{Kind: kindInteraction, Key: id})
		}
	}
	for skey := range touched {
		if s := h.refreshLocked(skey); s != nil {
			changed = append(changed, s)
		}
	}
	for id, at := range h.offline {
		if _, ok := h.machines[id]; !ok && now.Sub(at) > closedKeep {
			delete(h.offline, id)
		}
	}
	var endedHolds []*pb.SessionSummary
	for skey, s := range h.sessions {
		if !s.discoveryExpired(now) {
			continue
		}
		updated, deleted := h.endMissingSessionLocked(skey, s, now, "")
		if deleted != nil {
			dels = append(dels, deleted)
			continue
		}
		if h.refreshHeadlessOfferLocked(s) || updated {
			changed = append(changed, s.sum)
		}
		endedHolds = append(endedHolds, s.sum)
	}
	if err := h.publishWithLocked(changed, dels, nil); err != nil {
		h.log.Error("writing fleet changes failed", "err", err)
	} else {
		for _, sum := range endedHolds {
			h.taskAfterReportLocked(sum)
		}
	}
	if err := h.store.PruneTombstones(tombstoneRevs); err != nil {
		h.log.Warn("pruning tombstones failed", "err", err)
	}
	h.pruneTroubleMeta(now)
}

// closeRevoked ends the connections of devices revoked meanwhile (e.g. by
// `firelink revoke` while the hub runs).
func (h *Hub) closeRevoked() {
	devs, err := h.store.Devices()
	if err != nil {
		h.log.Warn("listing devices failed", "err", err)
		return
	}
	revoked := map[string]bool{}
	for _, d := range devs {
		if d.Revoked {
			revoked[d.ID] = true
		}
	}
	var gone []func()
	h.mu.Lock()
	for id, d := range h.daemons {
		if revoked[id] {
			gone = append(gone, func() { d.close(protocol.CloseRevoked, "revoked") })
		}
	}
	for c := range h.clients {
		if revoked[c.dev.ID] {
			gone = append(gone, func() { c.close(protocol.CloseRevoked, "revoked") })
		}
	}
	for p := range h.peers {
		if revoked[p.dev.ID] {
			gone = append(gone, func() { p.close(protocol.CloseRevoked, "revoked") })
		}
	}
	h.mu.Unlock()
	for _, f := range gone {
		f()
	}
	for id := range revoked {
		h.relays.closeDevice(id)
	}
}

// lostLocked reports whether a pending card can no longer be answered:
// its expiry passed, its machine is gone, or the machine came back without
// re-announcing it.
func (h *Hub) lostLocked(it *interaction, now time.Time) bool {
	if exp := it.ix.GetExpiresAtMs(); exp > 0 && now.UnixMilli() > exp {
		return true
	}
	d := h.daemons[it.machine]
	if d == nil {
		at, ok := h.offline[it.machine]
		return !ok || now.Sub(at) > offlineGrace
	}
	return d.gen != it.gen && now.Sub(d.since) > reannounceGrace
}

// publishLocked writes changed fleet objects under one new revision and
// pushes them to fleet subscribers.
func (h *Hub) publishLocked(objs []proto.Message, dels []*pb.Deleted) {
	if err := h.publishWithLocked(objs, dels, nil); err != nil {
		h.log.Error("writing fleet changes failed", "err", err)
	}
}

func (h *Hub) publishWithLocked(objs []proto.Message, dels []*pb.Deleted, write func(*sql.Tx) error) error {
	if len(objs) == 0 && len(dels) == 0 {
		if write == nil {
			return nil
		}
		tx, err := h.store.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := write(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	objs = h.teamPublishLocked(objs)

	objs = h.attendAllLocked(objs)
	rev := h.rev + 1
	upd := &pb.FleetUpdate{Rev: rev}
	changes := make([]Change, 0, len(objs)+len(dels))
	seen := map[proto.Message]bool{}
	for _, o := range objs {
		if seen[o] {
			continue
		}
		seen[o] = true
		switch m := o.(type) {
		case *pb.Machine:
			m.Rev = rev
			changes = append(changes, Change{kindMachine, m.MachineId, m})
			upd.Machines = append(upd.Machines, proto.Clone(m).(*pb.Machine))
		case *pb.Env:
			m.Rev = rev
			changes = append(changes, Change{kindEnv, m.MachineId + "/" + m.EnvId, m})
			upd.Envs = append(upd.Envs, proto.Clone(m).(*pb.Env))
		case *pb.SessionSummary:
			m.Rev = rev
			changes = append(changes, Change{kindSession, sessionKey(m.Ref), m})
			upd.Sessions = append(upd.Sessions, proto.Clone(m).(*pb.SessionSummary))
		case *pb.Interaction:
			m.Rev = rev
			changes = append(changes, Change{kindInteraction, m.Id, m})
			upd.Interactions = append(upd.Interactions, proto.Clone(m).(*pb.Interaction))
		case *pb.Persona:
			m.Rev = rev
			changes = append(changes, Change{kindPersona, m.Family, m})
			upd.Personas = append(upd.Personas, proto.Clone(m).(*pb.Persona))
		case *pb.Project:
			m.Rev = rev
			changes = append(changes, Change{kindProject, m.Id, m})
			upd.Projects = append(upd.Projects, proto.CloneOf(m))
		case *pb.Task:
			m.Rev = rev
			changes = append(changes, Change{kindTask, m.Id, m})
			h.ledger.appendFleetTask(upd, proto.CloneOf(m))
		}
	}
	for _, d := range dels {
		changes = append(changes, Change{Kind: d.Kind, Key: d.Key})
		upd.Deleted = append(upd.Deleted, d)
	}
	// Loading the rules can query SQLite. Do it before taking the connection.
	var handoffAfter time.Duration
	if len(upd.Interactions) != 0 {
		handoffAfter = h.escalateAfterLocked()
	}
	got, err := h.store.put(changes, func(tx *sql.Tx) error {
		if write != nil {
			if err := write(tx); err != nil {
				return err
			}
		}
		return h.storeTeamLocked(tx, upd, handoffAfter)
	})
	if err != nil {
		return err
	}
	if got != rev {
		// Another writer advanced the store, or this hub's memory lagged.
		// Clients that reconnect with `since` can skip or reorder objects.
		h.log.Error("fleet revision out of step", "want", rev, "got", got)
	}
	h.rev = got
	for _, sum := range upd.Sessions {
		if s := h.sessions[sessionKey(sum.Ref)]; s != nil {
			s.queueTurnPush = false
		}
	}
	if len(upd.Interactions) > 0 {
		h.dispatchLocked()
	}
	h.team.kickLocked()
	h.pluginFleetLocked(upd)
	events := map[fleetCaps]*pb.Envelope{}
	for s := range h.fleet {
		features := fleetFeatures(s)
		ev := events[features]
		if ev == nil {
			ev = &pb.Envelope{Body: &pb.Envelope_FleetUpdate{FleetUpdate: h.fleetViewLocked(upd, features)}}
			events[features] = ev
		}
		s.push(ev)
	}
	h.kickRelayAttentionLocked()
	return nil
}

type runtimeAwareSink interface {
	supportsRuntime() bool
}

// hideRuntimeQueueLocked is upd for a client without protocol.CapRuntime.
// Such an App shows what it sent to a working agent other than Claude as
// queued by itself, as under herdr only Claude's queue reached the hub. A
// headless runtime session reports its queue for every agent, so that App
// would show each message twice: for it, a working runtime session of
// another agent carries no queue, as under herdr. Only while working: the
// App shows its own "queued" only then, and a queue left when the session
// stopped (a failed head waiting for the user) is the hub's to show, so
// the user can withdraw it or send it now.
func (h *Hub) hideRuntimeQueueLocked(upd *pb.FleetUpdate) *pb.FleetUpdate {
	var hide []int
	for i, s := range upd.GetSessions() {
		if len(s.GetQueued()) == 0 || s.GetAgent() == "claude" || s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
			continue
		}
		r := s.GetRef()
		if h.envs[r.GetMachineId()+"/"+r.GetEnvId()].GetHostKind() == runtimeHostKind {
			hide = append(hide, i)
		}
	}
	if len(hide) == 0 {
		return upd
	}
	cp := proto.Clone(upd).(*pb.FleetUpdate)
	for _, i := range hide {
		cp.Sessions[i].Queued = nil
		cp.Sessions[i].TeamQueued = nil
	}
	return cp
}

// runtimeHostKind is EnvInfo.host_kind of a daemon's headless runtime.
const runtimeHostKind = "runtime"

// filterFleetForLegacy removes runtime-only oneof variants (FormRequest /
// FormDecision) before sending a FleetUpdate to a peer that did not negotiate
// protocol.CapRuntime, preserving the interaction's Title.
func filterFleetForLegacy(upd *pb.FleetUpdate) *pb.FleetUpdate {
	if upd == nil || len(upd.Interactions) == 0 {
		return upd
	}
	needsCopy := false
	for _, ix := range upd.Interactions {
		if ix.GetForm() != nil || ix.GetResolution().GetForm() != nil {
			needsCopy = true
			break
		}
	}
	if !needsCopy {
		return upd
	}
	cp := &pb.FleetUpdate{}
	src, dst := upd.ProtoReflect(), cp.ProtoReflect()
	src.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Name() == "interactions" {
			return true
		}
		switch {
		case fd.IsList():
			sl := v.List()
			dl := dst.Mutable(fd).List()
			for i := range sl.Len() {
				dl.Append(sl.Get(i))
			}
		case fd.IsMap():
			sm := v.Map()
			dm := dst.Mutable(fd).Map()
			sm.Range(func(k protoreflect.MapKey, mv protoreflect.Value) bool {
				dm.Set(k, mv)
				return true
			})
		default:
			dst.Set(fd, v)
		}
		return true
	})
	cp.Interactions = make([]*pb.Interaction, len(upd.Interactions))
	for i, ix := range upd.Interactions {
		if ix.GetForm() == nil && ix.GetResolution().GetForm() == nil {
			cp.Interactions[i] = ix
			continue
		}
		cix := proto.Clone(ix).(*pb.Interaction)
		if f := cix.GetForm(); f != nil {
			if cix.Title == "" {
				cix.Title = f.GetTitle()
			}
			cix.Content = nil
		}
		if cix.GetResolution().GetForm() != nil {
			cix.Resolution = nil
		}
		cp.Interactions[i] = cix
	}
	return cp
}

// subscribeFleet sends a snapshot (full, or the changes since rev) and then
// every change.
func (h *Hub) subscribeFleet(s sink, since uint64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	full := since == 0 || since > h.rev || since < h.store.TombstoneFloor()
	from := since
	if full {
		from = 0
	}
	objs, err := h.store.Since(from)
	if err != nil {
		return err
	}
	upd := &pb.FleetUpdate{Rev: h.rev, Full: full}
	for _, o := range objs {
		if o.Deleted {
			upd.Deleted = append(upd.Deleted, &pb.Deleted{Kind: o.Kind, Key: o.Key})
			continue
		}
		var err error
		switch o.Kind {
		case kindMachine:
			m := &pb.Machine{}
			err = proto.Unmarshal(o.Data, m)
			upd.Machines = append(upd.Machines, m)
		case kindEnv:
			m := &pb.Env{}
			err = proto.Unmarshal(o.Data, m)
			upd.Envs = append(upd.Envs, m)
		case kindSession:
			m := &pb.SessionSummary{}
			err = proto.Unmarshal(o.Data, m)
			upd.Sessions = append(upd.Sessions, m)
		case kindInteraction:
			m := &pb.Interaction{}
			err = proto.Unmarshal(o.Data, m)
			upd.Interactions = append(upd.Interactions, m)
		case kindPersona:
			m := &pb.Persona{}
			err = proto.Unmarshal(o.Data, m)
			upd.Personas = append(upd.Personas, m)
		case kindProject:
			m := &pb.Project{}
			err = proto.Unmarshal(o.Data, m)
			upd.Projects = append(upd.Projects, m)
		case kindTask:
			m := &pb.Task{}
			err = proto.Unmarshal(o.Data, m)
			h.ledger.appendFleetTask(upd, m)
		}
		if err != nil {
			return err
		}
	}
	if full {
		upd.Spaces = h.linkedSpacesLocked()
	}
	upd = h.fleetViewLocked(upd, fleetFeatures(s))
	s.push(&pb.Envelope{Body: &pb.Envelope_FleetUpdate{FleetUpdate: upd}})
	h.fleet[s] = true
	return nil
}

// drop forgets a client's subscriptions.
func (h *Hub) drop(s sink) {
	h.mu.Lock()
	delete(h.fleet, s)
	for project, subs := range h.ledger.subscribers {
		delete(subs, s)
		if len(subs) == 0 {
			delete(h.ledger.subscribers, project)
		}
	}
	if c, ok := s.(*clientConn); ok {
		delete(h.clients, c)
	}
	for skey, ss := range h.sessions {
		if ss.subs[s] {
			delete(ss.subs, s)
			h.unfollowedLocked(skey, ss)
		}
	}
	h.mu.Unlock()
	h.dropTerminals(s)
}

// --- sessions

func sessionKey(r *pb.SessionRef) string {
	return r.GetMachineId() + "/" + r.GetEnvId() + "/" + r.GetSessionId()
}

func splitKey(skey string) *pb.SessionRef {
	p := strings.SplitN(skey, "/", 3)
	if len(p) != 3 {
		return &pb.SessionRef{}
	}
	return &pb.SessionRef{MachineId: p[0], EnvId: p[1], SessionId: p[2]}
}

// validID rejects ids that would break "/"-joined keys.
func validID(id string) bool {
	return id != "" && len(id) <= 200 && !strings.ContainsAny(id, "/\x00")
}

// sessionLocked returns the session, creating it if needed.
func (h *Hub) sessionLocked(ref *pb.SessionRef) *session {
	skey := sessionKey(ref)
	s := h.sessions[skey]
	if s == nil {
		s = &session{sum: &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: ref.MachineId, EnvId: ref.EnvId, SessionId: ref.SessionId}}, subs: map[sink]bool{}}
		h.sessions[skey] = s
	}
	return s
}

// streamLocked loads the session's stream position and folder.
func (h *Hub) streamLocked(skey string, s *session) error {
	if s.loaded {
		return nil
	}
	st, err := h.store.Stream(skey)
	if err != nil {
		return err
	}
	turns, err := h.store.Turns(skey, 0, 1)
	if err != nil {
		return err
	}
	s.stream, s.fold, s.loaded = st, &folder{}, true
	if len(turns) == 1 {
		t := turns[0]
		s.fold.cur = t
		s.fold.guessed = t.State == pb.TurnState_TURN_STATE_INTERRUPTED && t.StateSeq > t.SeqTo
		// Recover open calls and their first positions when a running
		// turn spans a hub restart. Bound the read under the hub lock.
		const maxRestoreItems = 4096
		if t.State == pb.TurnState_TURN_STATE_RUNNING && t.SeqTo-t.SeqFrom < maxRestoreItems {
			items, err := h.store.Items(skey, t.SeqFrom, t.SeqTo, maxRestoreItems)
			if err != nil {
				s.loaded = false
				return err
			}
			if len(items) > 0 && items[0].Seq == t.SeqFrom {
				f := &folder{}
				f.apply(items)
				if f.cur != nil && f.cur.TurnId == t.TurnId {
					f.cur.Rev, f.cur.StateSeq = t.Rev, t.StateSeq
					f.cur.Digest, f.cur.Abandoned = t.Digest, t.Abandoned
					f.cur.FromTeam, f.cur.TeamInterjections = t.FromTeam, t.TeamInterjections
					f.cur.LaunchedWorkers, f.cur.WorkerNotices = t.LaunchedWorkers, t.WorkerNotices
					// Link the persisted recent lines to their calls if
					// they still match the suffix reconstructed here.
					recent := session{sum: &pb.SessionSummary{Cwd: s.sum.Cwd}}
					recent.applyRecent(f.recent)
					restoreRecent(s, recent.recent)
					f.recent, f.todos, f.started = nil, nil, nil
					s.fold = f
				}
			}
		}
	}
	return nil
}

func (h *Hub) envOnlineLocked(machineID, envID string) bool {
	if h.daemons[machineID] == nil {
		return false
	}
	e := h.envs[machineID+"/"+envID]
	return e != nil && e.Status == pb.EnvStatus_ENV_STATUS_ONLINE
}

func (h *Hub) stateLocked(s *pb.SessionSummary) pb.SessionState {
	return state(s, h.envOnlineLocked(s.GetRef().GetMachineId(), s.GetRef().GetEnvId()))
}

// refreshLocked recomputes a session's pending count and state, returning
// the summary if it changed.
func (h *Hub) refreshLocked(skey string) *pb.SessionSummary {
	s := h.sessions[skey]
	if s == nil {
		return nil
	}
	var n uint32
	for _, it := range h.ixs {
		if it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && sessionKey(it.ix.GetSession()) == skey {
			n++
		}
	}
	st := h.stateLocked(&pb.SessionSummary{
		Ref: s.sum.Ref, HostStatus: s.sum.HostStatus, PendingInteractions: n,
		LastTurnEndedAtMs: s.sum.LastTurnEndedAtMs, SeenAtMs: s.sum.SeenAtMs,
	})
	if n == s.sum.PendingInteractions && st == s.sum.State {
		return nil
	}
	s.sum.PendingInteractions, s.sum.State = n, st
	return s.sum
}

// sessionsOfLocked lists the session keys under a machine (and env).
func (h *Hub) sessionsOfLocked(prefix string) []string {
	var out []string
	for k := range h.sessions {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out
}

// watcher is a sink that can say whether it is in front of someone.
type watcher interface {
	inFront() bool
}

// watchedLocked reports whether someone has the session's page open in the
// foreground.
func (s *session) watchedLocked() bool {
	for c := range s.subs {
		if w, ok := c.(watcher); ok && w.inFront() {
			return true
		}
	}
	return false
}

// pushLocked sends an event to the session's subscribers.
func (s *session) pushLocked(ev *pb.Envelope) {
	for c := range s.subs {
		c.push(ev)
	}
}

// markSeen records that a client showed the session.
func (h *Hub) markSeen(ref *pb.SessionRef) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	skey := sessionKey(ref)
	s := h.sessions[skey]
	if s == nil {
		return errNotFound("session")
	}
	h.seenLocked(skey, s, h.now())
	if d := h.daemons[ref.GetMachineId()]; d != nil && d.link != nil {
		// Seen on the chained hub too, for its own apps.
		go d.call(&pb.Envelope{Body: &pb.Envelope_MarkSeen{MarkSeen: &pb.MarkSeen{Session: ref}}})
	}
	return nil
}

func (h *Hub) seenLocked(skey string, s *session, at time.Time) {
	if at.UnixMilli() <= s.sum.SeenAtMs {
		return
	}
	s.sum.SeenAtMs = at.UnixMilli()
	s.sum.State = h.stateLocked(s.sum)
	h.publishLocked([]proto.Message{s.sum}, nil)
}
