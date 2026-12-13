package hub

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/folders"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// handshakeTimeout is how long a new connection may take to say hello.
const handshakeTimeout = 15 * time.Second

// codeCloser is a transport that can close with a Bonfire close code.
type codeCloser interface {
	CloseWith(code websocketCode, reason string) error
}

type websocketCode = websocket.StatusCode

// daemonConn is one machine's connection (docs/protocol.md §11).
type daemonConn struct {
	hub     *Hub
	dev     *Device
	t       protocol.Transport
	conn    *protocol.Conn
	log     *slog.Logger
	hello   atomic.Bool
	helloMu sync.Mutex
	secure  bool
	// Set under hub.mu at hello.
	gen   uint64
	since time.Time
	caps  []string
	// Loaded during hello or on first use, under hub.mu.
	herdrBatches map[string]interruptBatch
	// Per herdr environment after its first report. Entries are session IDs
	// held while the new connection cannot account for their pane.
	herdrDiscovery map[string]map[string]bool
	// A machine of a chained hub: the link it comes over, and its id
	// there (hublink.go). Nil for the hub's own machines.
	link   *uplink
	remote string
}

// ServeDaemon runs a machine's connection until it ends.
func (h *Hub) ServeDaemon(ctx context.Context, t protocol.Transport, dev *Device) error {
	return h.serveDaemon(ctx, t, dev, false)
}

func (h *Hub) serveDaemon(ctx context.Context, t protocol.Transport, dev *Device, secure bool) error {
	h.serving.Add(1)
	defer h.serving.Done()
	d := &daemonConn{hub: h, dev: dev, t: t, secure: secure, log: h.log.With("machine", dev.ID)}
	d.conn = protocol.NewConn(t, d, d.log)
	go func() {
		select {
		case <-time.After(handshakeTimeout):
			if !d.hello.Load() {
				d.close(protocol.CloseAuth, "no hello")
			}
		case <-d.conn.Done():
		}
	}()
	err := d.conn.Run(ctx)
	h.daemonGone(d)
	h.closeTunnels(nil, d)
	return err
}

func (d *daemonConn) close(code websocketCode, reason string) {
	if cc, ok := d.t.(codeCloser); ok {
		cc.CloseWith(code, reason)
	}
	d.conn.Close(reason)
}

func (d *daemonConn) notify(ev *pb.Envelope) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if d.link != nil {
		ev = d.toRemote(ev)
	}
	if err := d.conn.Notify(ctx, ev); err != nil {
		d.log.Debug("notify failed", "err", err)
	}
}

// call sends a request to the machine. It does not depend on the caller's
// connection: an answer is delivered even if the client goes away.
func (d *daemonConn) call(req *pb.Envelope) (*pb.Envelope, error) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return d.callCtx(ctx, req)
}

// callCtx sends a request to the machine; over a hub link, with the
// remote hub's machine ids.
func (d *daemonConn) callCtx(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if d.link == nil {
		return d.conn.Call(ctx, req)
	}
	reply, err := d.conn.Call(ctx, d.toRemote(req))
	if err != nil {
		return nil, err
	}
	return d.fromRemote(reply), nil
}

func (d *daemonConn) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if r := req.GetRequestLocalPairing(); r != nil {
		ticket, err := d.requestLocalPairing(r)
		return wrap(&pb.Envelope{Body: &pb.Envelope_LocalPairingTicket{LocalPairingTicket: ticket}}, err)
	}
	if call := req.GetHubPluginAgentCall(); call != nil {
		if !d.hello.Load() {
			return nil, protocol.Errorf(protocol.CodeUnauthenticated, "say hello first")
		}
		return d.hub.invokeHubPlugin(ctx, d, call)
	}
	if req.GetProjectContextRequest() != nil || req.GetReportGitCommits() != nil {
		return d.ledgerSync(req)
	}
	if tr := req.GetTeamRequest(); tr != nil {
		if !d.hello.Load() {
			return nil, protocol.Errorf(protocol.CodeUnauthenticated, "say hello first")
		}
		r, err := d.hub.teamRequest(ctx, d, tr)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TeamReply{TeamReply: r}}, err)
	}
	if r := req.GetRestoreDraft(); r != nil {
		if !d.hello.Load() {
			return nil, protocol.Errorf(protocol.CodeUnauthenticated, "say hello first")
		}
		if d.link != nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "draft restore is unavailable over a hub link")
		}
		taken, err := d.hub.restoreDraft(d.dev.ID, r)
		return wrap(&pb.Envelope{Body: &pb.Envelope_RestoreDraftResult{RestoreDraftResult: &pb.RestoreDraftResult{Taken: taken}}}, err)
	}
	hello := req.GetDaemonHello()
	if hello == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
	}
	if hello.ProtocolVersion != protocol.Version {
		go func() {
			time.Sleep(100 * time.Millisecond) // let the error reply go out
			d.close(protocol.CloseVersion, "protocol version")
		}()
		return nil, protocol.Errorf(protocol.CodeUnsupported, "protocol version %d is not supported", hello.ProtocolVersion)
	}
	d.helloMu.Lock()
	defer d.helloMu.Unlock()
	if d.hello.Load() {
		return nil, protocol.Errorf(protocol.CodeInvalid, "already said hello")
	}
	w, err := d.hub.daemonHello(d, hello)
	if err != nil {
		return nil, err
	}
	d.hello.Store(true)
	return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: w}}, nil
}

func (d *daemonConn) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if !d.hello.Load() {
		return
	}
	h := d.hub
	switch b := ev.Body.(type) {
	case *pb.Envelope_EnvUpdate:
		h.envUpdate(d, b.EnvUpdate.GetEnv())
	case *pb.Envelope_SessionsReport:
		h.sessionsReport(d, b.SessionsReport)
	case *pb.Envelope_ItemsReport:
		if ack := h.itemsReport(d, b.ItemsReport); ack != nil {
			d.notify(&pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: ack}})
		}
	case *pb.Envelope_InteractionOpened:
		h.interactionOpened(d, b.InteractionOpened)
	case *pb.Envelope_InteractionClosed:
		h.interactionClosed(d, b.InteractionClosed)
	case *pb.Envelope_PaneSeen:
		h.paneSeen(d, b.PaneSeen)
	case *pb.Envelope_LiveTail:
		h.liveTail(d, b.LiveTail)
	case *pb.Envelope_UsageReport:
		h.usageReport(d, b.UsageReport)
	case *pb.Envelope_TerminalFrame:
		h.terminalFrame(d, b.TerminalFrame)
	case *pb.Envelope_TerminalState:
		h.terminalStateReport(d, b.TerminalState)
	case *pb.Envelope_PluginState:
		h.pluginReport(d, b.PluginState)
	case *pb.Envelope_TunnelData, *pb.Envelope_TunnelClose:
		h.tunnelFromDaemon(d, ev)
	default:
		d.log.Debug("ignoring event", "body", fmt.Sprintf("%T", ev.Body))
	}
}

func (h *Hub) daemonHello(d *daemonConn, hello *pb.DaemonHello) (*pb.DaemonWelcome, error) {
	m := d.dev.ID
	cursors, err := h.store.Streams(m + "/")
	if err != nil {
		return nil, err
	}
	if err := h.store.TouchDevice(m); err != nil {
		d.log.Warn("touching device failed", "err", err)
	}

	build := hello.DaemonBuild
	var platform string
	for _, info := range hello.Envs {
		if info.Os != "" {
			platform = "bonfire-" + info.Os + "-" + info.Arch
			break
		}
	}
	if build == 0 && h.releases != nil {
		// Daemons before build numbers in the hello: find it by version.
		build = h.releases.BuildOf(platform, hello.DaemonVersion)
	}
	latest := h.latestBuilds()

	h.mu.Lock()
	if old := h.daemons[m]; old != nil && old != d {
		go old.close(protocol.CloseReplaced, "replaced by a new connection")
	}
	now := h.now()
	h.gen++
	d.gen, d.since, d.caps = h.gen, now, hello.Capabilities
	h.daemons[m] = d
	if h.pluginStates[m] != nil {
		h.invalidatePluginsLocked(m, true, d.supportsPlugins())
	}
	delete(h.offline, m)

	mach := h.machines[m]
	if mach == nil {
		mach = &pb.Machine{MachineId: m}
		h.machines[m] = mach
	}
	mach.Name = d.dev.Name
	if mach.Name == "" {
		mach.Name = hello.Hostname
	}
	mach.Online, mach.LastSeenMs, mach.DaemonVersion = true, now.UnixMilli(), hello.DaemonVersion
	mach.DaemonBuild, mach.UpdatesItself = build, protocol.HasCap(hello.Capabilities, protocol.CapUpdate)
	changed := []proto.Message{mach}
	seen := map[string]bool{}
	moved := false
	for _, info := range hello.Envs {
		if !validID(info.EnvId) {
			continue
		}
		seen[info.EnvId] = true
		if mach.Os == "" {
			mach.Os, mach.Arch = info.Os, info.Arch
		}
		e, envMoved := h.putEnvLocked(m, info)
		if e.HostKind == herdrHostKind {
			key := m + "/" + e.EnvId
			if batch, ok := h.loadHerdrBatchLocked(key); ok {
				d.keepHerdrBatch(key, batch)
			}
		}
		changed = append(changed, e)
		moved = moved || envMoved
	}
	setLatest(mach, latest)
	for _, e := range h.envs {
		if e.MachineId == m && !seen[e.EnvId] && e.Status != pb.EnvStatus_ENV_STATUS_OFFLINE {
			e.Status = pb.EnvStatus_ENV_STATUS_OFFLINE
			changed = append(changed, e)
		}
	}
	if moved {
		changed = append(changed, h.reindexProjectsLocked(m)...)
	}
	for _, skey := range h.sessionsOfLocked(m + "/") {
		s := h.sessions[skey]
		if h.refreshSessionEnvironmentLocked(s) {
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
	h.mu.Unlock()
	h.renewLiveWatches(m)

	w := &pb.DaemonWelcome{HubId: h.ID, MachineId: m, ServerVersion: version.Version, Capabilities: []string{protocol.CapTeams, protocol.CapRuntime, protocol.CapLedger, protocol.CapLedgerSync, protocol.CapPairRequests, protocol.CapRestoreDraft}}
	if protocol.HasCap(d.caps, protocol.CapAddProject) {
		w.Capabilities = append(w.Capabilities, protocol.CapAddProject)
	}
	if d.supportsPlugins() {
		w.Capabilities = append(w.Capabilities, protocol.CapPlugins)
	}
	if h.hubPlugins.host != nil && protocol.HasCap(d.caps, protocol.CapHubPlugins) {
		w.Capabilities = append(w.Capabilities, protocol.CapHubPlugins)
	}
	for skey, st := range cursors {
		ref := splitKey(skey)
		w.Cursors = append(w.Cursors, &pb.ItemCursor{EnvId: ref.EnvId, SessionId: ref.SessionId, History: st.History, Cursor: st.Cursor, NextSeq: max(st.NextSeq, 1)})
	}
	d.log.Info("machine connected", "name", mach.GetName(), "version", hello.DaemonVersion)
	return w, nil
}

// putEnvLocked copies an environment report into the fleet. It also
// reports whether this may have moved projects on filesystems: the
// environment is new (a machine's "runtime" is paired with "native" once
// both are known), or it names another filesystem than before.
func (h *Hub) putEnvLocked(m string, info *pb.EnvInfo) (*pb.Env, bool) {
	key := m + "/" + info.EnvId
	e := h.envs[key]
	fresh := e == nil
	if fresh {
		e = &pb.Env{MachineId: m, EnvId: info.EnvId}
		h.envs[key] = e
	}
	e.Name, e.Status, e.Error = info.Name, info.Status, info.Error
	e.Os, e.Arch, e.HostKind, e.HostVersion, e.Agents = info.Os, info.Arch, info.HostKind, info.HostVersion, info.Agents
	e.Caps = info.Caps
	moved := fresh
	if info.FilesEnvId != "" {
		// Unset: keep the last one, as with the setup check.
		moved = moved || e.FilesEnvId != info.FilesEnvId
		e.FilesEnvId = info.FilesEnvId
	}
	if info.Setup != nil {
		e.Setup = info.Setup // unset: keep the last check
	}
	e.Board = info.Board
	if e.Status == pb.EnvStatus_ENV_STATUS_UNSPECIFIED {
		e.Status = pb.EnvStatus_ENV_STATUS_ONLINE
	}
	return e, moved
}

// reindexProjectsLocked rebuilds where projects sit on filesystems, and
// returns the sessions of a machine whose project changed with it.
func (h *Hub) reindexProjectsLocked(machine string) []proto.Message {
	for _, l := range []*projectIndex{&h.ledger.projectIndex, &h.ledger.archived} {
		dirs := projectDirs{}
		for _, p := range l.projects {
			for _, loc := range p.Locations {
				dirs[h.placeLocked(loc)] = p.Id
			}
		}
		l.dirs = dirs
	}
	if d := h.daemons[machine]; d != nil && d.link != nil {
		return nil // a chained machine's sessions belong to its own hub
	}
	var changed []proto.Message
	for _, skey := range h.sessionsOfLocked(machine + "/") {
		s := h.sessions[skey]
		if s == nil || s.sum.Role == fireKeeperRole || s.reportedFire {
			continue
		}
		if id := h.deepestLocked(s.sum.Ref.MachineId, s.sum.Ref.EnvId, projectDirForSession(s.sum)); id != s.sum.ProjectId {
			s.sum = proto.CloneOf(s.sum)
			s.sum.ProjectId = id
			changed = append(changed, s.sum)
		}
	}
	return changed
}

func (h *Hub) daemonGone(d *daemonConn) {
	m := d.dev.ID
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.daemons[m] != d {
		return // never said hello, or replaced
	}
	delete(h.daemons, m)
	if d.supportsPlugins() {
		h.invalidatePluginsLocked(m, false, false)
	}
	now := h.now()
	h.offline[m] = now
	var changed []proto.Message
	if mach := h.machines[m]; mach != nil {
		mach.Online, mach.LastSeenMs = false, now.UnixMilli()
		changed = append(changed, mach)
	}
	for _, e := range h.envs {
		if e.MachineId == m && e.Status != pb.EnvStatus_ENV_STATUS_OFFLINE {
			e.Status = pb.EnvStatus_ENV_STATUS_OFFLINE
			changed = append(changed, e)
		}
	}
	for _, skey := range h.sessionsOfLocked(m + "/") {
		s := h.sessions[skey]
		h.clearLiveLocked(s)
		if h.refreshSessionEnvironmentLocked(s) {
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
	d.log.Info("machine disconnected")
	go h.terminalsGone(m)
}

func (h *Hub) envUpdate(d *daemonConn, info *pb.EnvInfo) {
	if !validID(info.GetEnvId()) {
		return
	}
	m := d.dev.ID
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.conn != nil && h.daemons[m] != d {
		return
	}
	e, moved := h.putEnvLocked(m, info)
	changed := []proto.Message{e}
	if moved {
		changed = append(changed, h.reindexProjectsLocked(m)...)
	}
	for _, skey := range h.sessionsOfLocked(m + "/") {
		s := h.sessions[skey]
		if h.refreshSessionEnvironmentLocked(s) {
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
}

// sessionsReport applies an environment's full list of running sessions.
func (h *Hub) sessionsReport(d *daemonConn, r *pb.SessionsReport) {
	if !validID(r.EnvId) {
		return
	}
	m := d.dev.ID
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.conn != nil && h.daemons[m] != d {
		return
	}
	var changed []proto.Message
	var dels []*pb.Deleted
	present := map[string]bool{}
	byPane := map[string]*pb.DaemonSession{}
	at := h.now()
	envKey := m + "/" + r.EnvId
	var batch interruptBatch
	var writeBatch bool
	var interrupted []string
	quietEnd := map[string]bool{}
	env := h.envs[envKey]
	isHerdr := d.link == nil && env.GetHostKind() == herdrHostKind
	defaultCodex := isHerdr && r.DefaultCodexPaneAttribution
	windows := env.GetOs() == "windows"
	prevDiscovery := d.herdrDiscovery[r.EnvId]
	var discovery map[string]bool
	if isHerdr {
		discovery = make(map[string]bool)
		batch, writeBatch, interrupted = h.herdrBatchLocked(d, envKey, r.HerdrInstanceId, at)
		for _, id := range r.QuietEndSessionIds {
			if validID(id) {
				quietEnd[id] = true
			}
		}
	}
	// After a restart, a pane ID in the new server may name another pane.
	restarted := writeBatch && batch.ID != ""
	unverifiedFolders := map[string]bool{}
	if isHerdr && !restarted {
		for _, dir := range r.UnverifiedCodexFolders {
			if dir = folders.ComparisonPath(dir, windows); dir != "" {
				unverifiedFolders[dir] = true
			}
		}
	}
	for _, ds := range r.Sessions {
		if !validID(ds.SessionId) {
			continue
		}
		if ds.PaneId != "" && ds.HostStatus != pb.HostStatus_HOST_STATUS_NOT_RUNNING {
			byPane[ds.PaneId] = ds
		}
	}
	// Cards can reach the hub before their first session report.
	pending := make(map[string]uint32)
	for _, it := range h.ixs {
		ref := it.ix.GetSession()
		if it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && ref.GetMachineId() == m && ref.GetEnvId() == r.EnvId {
			pending[ref.SessionId]++
		}
	}
	for _, ds := range r.Sessions {
		if !validID(ds.SessionId) {
			continue
		}
		ref := &pb.SessionRef{MachineId: m, EnvId: r.EnvId, SessionId: ds.SessionId}
		skey := sessionKey(ref)
		present[skey] = true
		var previous *session
		if old := ds.RenamedFrom; validID(old) && old != ds.SessionId {
			okey := sessionKey(&pb.SessionRef{MachineId: m, EnvId: r.EnvId, SessionId: old})
			if o, ok := h.sessions[okey]; ok {
				previous = o
				if keepHeadlessMoveSession(o.sum) {
					o.sum.ContinuedBy = ds.SessionId
					changed = append(changed, o.sum)
				} else {
					delete(h.sessions, okey)
					dels = append(dels, &pb.Deleted{Kind: kindSession, Key: okey})
				}
			}
		}
		s := h.sessionLocked(ref)
		firstReport := s.awaitingReport
		s.awaitingReport = false
		s.agentSessionID = ds.AgentSessionId
		if validID(ds.RenamedFrom) && ds.RenamedFrom != ds.SessionId {
			s.reportRenamedFrom = ds.RenamedFrom
		}
		if d.link == nil {
			s.reportedFire = ds.TeamRole == fireKeeperRole && s.sum.Role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED
			if ds.ParentSessionId != "" && s.sum.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED && s.sum.Parent.GetSessionId() != ds.ParentSessionId {
				h.log.Warn("runtime reported a different parent", "session", ds.SessionId, "reported", ds.ParentSessionId, "expected", s.sum.Parent.GetSessionId())
			}
		}
		before := proto.Clone(s.sum)
		sum := s.sum
		sum.PendingInteractions = pending[ds.SessionId]
		if previous != nil && sum.Emoji == "" {
			// The same session under its new id keeps its emoji.
			sum.Emoji, sum.EmojiByUser, sum.AgentEmoji = previous.sum.Emoji, previous.sum.EmojiByUser, previous.sum.AgentEmoji
		}
		if previous != nil && previous.sum.TitleByUser && !sum.TitleByUser {
			// And the name the user gave it.
			sum.Title, sum.TitleByUser = previous.sum.Title, true
		}
		if previous != nil {
			renamed := previous.sum
			// And its place in its team.
			changed = append(changed, h.teamRenamedLocked(renamed, sum)...)
			changed = append(changed, h.relinkHeadlessMoveLocked(renamed, sum)...)
			sum.RepoKey, sum.ProjectId = renamed.RepoKey, renamed.ProjectId
			if sum.Worktree == nil {
				sum.Worktree = proto.CloneOf(renamed.Worktree)
			}
			sum.FireKeeperReplaces, sum.FireKeeperReplacedAgent = renamed.FireKeeperReplaces, renamed.FireKeeperReplacedAgent
			sum.Trouble, s.trouble = renamed.Trouble, previous.trouble
			h.moveTaskLocked(sessionKey(renamed.Ref), skey)
		} else {
			previous = s
		}
		if d.link == nil && ds.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
			quietExit := ds.Agent == "codex" && quietEnd[ds.SessionId]
			if !quietExit && h.interruptedLocked(previous, &batch, at) {
				s.markInterrupted(at)
				interrupted = append(interrupted, skey)
			}
		} else if d.link != nil {
			// Only the source hub decides what went wrong and who handles it.
			sum.Trouble = proto.CloneOf(ds.Trouble)
			// The Keeper handles its own first stall. Its role is sufficient
			// to mirror that decision without importing a remote team tree.
			if ds.TeamRole == pb.SessionRole_SESSION_ROLE_KEEPER || sum.Role == pb.SessionRole_SESSION_ROLE_KEEPER {
				sum.Role = ds.TeamRole
			}
		}
		prevAt, prevStatus := sum.UpdatedAtMs, sum.HostStatus
		sum.Agent, sum.Cwd, sum.Launcher = ds.Agent, ds.Cwd, ds.Launcher
		applyReportedTitle(sum, ds, d.link != nil)
		sum.WorkspaceName, sum.TabName, sum.PaneId = ds.WorkspaceName, ds.TabName, ds.PaneId
		sum.HostStatus, sum.LaunchedByBonfire, sum.HooksAttached = ds.HostStatus, ds.LaunchedByBonfire, ds.HooksAttached
		if prevStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING && running(sum) && sum.FinishedAtMs != 0 {
			clearFinish(sum)
			if task := h.ledger.tasks[sum.TaskId]; task != nil && taskFinished(task.State) {
				if err := h.setTaskStateLocked(task, pb.TaskState_TASK_STATE_WORKING, "继续"); err != nil {
					h.log.Error("resuming finished task", "err", err)
				}
			}
		}
		s.defaultCodexPaneAttribution = defaultCodex && ds.Agent == "codex"
		s.discoverySince = time.Time{}
		if ds.HostStatus != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED || !batch.includesCandidate(ds.SessionId, at) {
			s.preDiscoveryStatus = pb.HostStatus_HOST_STATUS_UNSPECIFIED
		}
		applyWorktreeReport(sum, ds.Worktree)
		if swap := h.ledger.fireSwap; d.link == nil && s.reportedFire &&
			h.swapEnvironmentLocked(m, r.EnvId) && matchesFireKeeperSwap(sum, swap) {
			sum.Role = fireKeeperRole
			sum.FireKeeperReplaces = cloneRef(swap.Request.Previous)
			sum.FireKeeperReplacedAgent = swap.PreviousAgent
		}
		sum.Waiting = ds.Waiting
		sum.Repo, sum.RepoAvatar, sum.Group, sum.Subgroup = ds.Repo, ds.RepoAvatar, ds.Group, ds.Subgroup
		sum.BoardColumn = ds.BoardColumn
		if m := ds.Settings; m != nil {
			// A remote hub's word on what a daemon tells otherwise (hub
			// links, docs/protocol.md §11.7).
			sum.Model, sum.Effort, sum.PermissionMode, sum.Efforts = m.Model, m.Effort, m.PermissionMode, m.Efforts
			if m.SandboxMode != "" {
				sum.SandboxMode = m.SandboxMode
			}
			if m.HasCompacting {
				sum.Compacting = m.Compacting
			}
			sum.ContextTokens, sum.ContextWindow, sum.CostUsd = m.ContextTokens, m.ContextWindow, m.CostUsd
			sum.AccountId = ds.AccountId
		}
		sum.SeenAtMs = max(sum.SeenAtMs, ds.SeenAtMs)
		applyReportedEmoji(sum, ds, d.link != nil)
		applyReportedBrief(sum, ds, d.link != nil)
		if d.link == nil {
			if ds.RepoKey != nil {
				if _, err := projectRemote(m, ds.GetRepoKey()); err == nil {
					sum.RepoKey = ds.GetRepoKey()
				} else {
					h.log.Warn("repository identity rejected", "session", skey, "err", err)
				}
			}
			sum.ProjectId = h.deepestLocked(m, r.EnvId, projectDirForSession(sum))
			if sum.Role == fireKeeperRole || s.reportedFire {
				sum.RepoKey, sum.ProjectId = "", ""
			}
			h.applyTurnDigestLocked(skey, s, ds)
		}
		// A restarted daemon meets every session anew and reports it as
		// changed now; keep the time of the last real change.
		if ds.UpdatedAtMs != 0 && (prevAt == 0 || prevStatus != ds.HostStatus) {
			sum.UpdatedAtMs = ds.UpdatedAtMs
		}
		if ds.ContinuedBy != "" {
			sum.ContinuedBy = ds.ContinuedBy
		}
		if sum.HostStatus == pb.HostStatus_HOST_STATUS_UNSPECIFIED {
			sum.HostStatus = pb.HostStatus_HOST_STATUS_UNKNOWN
		}
		s.noteStoppedLocked(prevStatus, h.now())
		switch sum.HostStatus {
		case pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED:
			h.clearLiveLocked(s)
		case pb.HostStatus_HOST_STATUS_NOT_RUNNING:
			h.closeGoneTurnLocked(skey, s, prevStatus, at)
			sum.Queued, sum.TeamQueued = nil, nil // the queue went with the agent
			sum.ActivityKind, sum.Activity, sum.ActivitySinceMs, sum.TurnStartedAtMs = pb.ToolKind_TOOL_KIND_UNSPECIFIED, "", 0, 0
		case pb.HostStatus_HOST_STATUS_IDLE, pb.HostStatus_HOST_STATUS_DONE:
			// An agent that stopped working has taken all it queued; what
			// the transcript did not say it took is stale (F15).
			if prevStatus != sum.HostStatus {
				sum.Queued, sum.TeamQueued = nil, nil
			}
		}
		sum.State = h.stateLocked(sum)
		if firstReport || !proto.Equal(before, sum) {
			changed = append(changed, sum)
		}
	}
	forget := map[string]bool{}
	for _, id := range r.Forget {
		if validID(id) {
			forget[sessionKey(&pb.SessionRef{MachineId: m, EnvId: r.EnvId, SessionId: id})] = true
		}
	}
	now := at.UnixMilli()
	keys := h.sessionsOfLocked(envKey + "/")
	for _, skey := range keys {
		s := h.sessions[skey]
		if present[skey] {
			continue
		}
		if s.awaitingReport && !forget[skey] {
			continue
		}
		id := s.sum.Ref.SessionId
		isCodex := s.sum.Agent == "codex"
		quietExit := isCodex && quietEnd[id]
		if (prevDiscovery == nil || prevDiscovery[id]) && isCodex && !forget[skey] && !quietExit &&
			running(s.sum) && !s.discoveryExpired(at) && unverifiedFolders[folders.ComparisonPath(s.sum.Cwd, windows)] {
			discovery[id] = true
			s.defaultCodexPaneAttribution = true
			if s.discoverySince.IsZero() {
				s.discoverySince = at
			}
			if prev := s.sum.HostStatus; prev != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED {
				s.preDiscoveryStatus = prev
				s.sum.HostStatus = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
				s.sum.PaneId, s.sum.WorkspaceName, s.sum.TabName = "", "", ""
				s.sum.Trouble = nil
				s.sum.UpdatedAtMs = now
				s.noteStoppedLocked(prev, at)
				h.clearLiveLocked(s)
				s.sum.State = h.stateLocked(s.sum)
				changed = append(changed, s.sum)
			}
			continue
		}
		var continuedBy string
		if next := byPane[s.sum.PaneId]; next != nil && !(restarted && defaultCodex && isCodex) {
			continuedBy = next.SessionId
		}
		if d.link == nil && !quietExit && h.interruptedLocked(s, &batch, at) {
			s.markInterrupted(at)
			interrupted = append(interrupted, skey)
		} else if s.sum.Trouble != nil && (s.sum.Trouble.Kind == stalledTrouble || d.link != nil) {
			s.sum.Trouble = nil
			if !running(s.sum) {
				changed = append(changed, s.sum)
			}
		}
		// Gone for good: settle the task before dropping the row and stream.
		if forget[skey] && !keepHeadlessMoveSession(s.sum) {
			if err := h.finishTaskLocked(s.sum); err != nil {
				h.log.Error("settling forgotten session's task failed", "err", err)
				continue
			}
			dels = append(dels, h.forgetLocked(skey)...)
			continue
		}
		updated, deleted := h.endMissingSessionLocked(skey, s, at, continuedBy)
		if deleted != nil {
			dels = append(dels, deleted)
		} else if updated {
			changed = append(changed, s.sum)
		}
	}
	// The predecessor and successor need not arrive in the same report.
	for _, key := range keys {
		old := h.sessions[key]
		if old == nil || !validID(old.sum.ContinuedBy) {
			continue
		}
		next := h.sessions[envKey+"/"+old.sum.ContinuedBy]
		if next == nil || old == next || !running(next.sum) {
			continue
		}
		changed = append(changed, h.teamContinuedLocked(key, next.sum.Ref)...)
		if next.sum.Role == pb.SessionRole_SESSION_ROLE_LEADER {
			h.moveTaskLocked(key, sessionKey(next.sum.Ref))
		}
		if d.link == nil && old.sum.Trouble != nil {
			old.sum.Trouble = nil
			changed = append(changed, old.sum)
		}
	}
	if d.link == nil {
		// A known Worker can now reach a previously unavailable Leader.
		for _, key := range keys {
			if s := h.sessions[key]; s != nil && s.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && running(s.sum) {
				changed = h.routeUnassignedWorkerCardsLocked(changed, key)
			}
		}
		for _, key := range keys {
			if s := h.sessions[key]; s != nil && h.refreshHeadlessOfferLocked(s) {
				changed = append(changed, s.sum)
			}
		}
		for _, ds := range r.Sessions {
			if s := h.sessions[envKey+"/"+ds.SessionId]; s != nil && h.reportStallLocked(s, ds, at) {
				changed = append(changed, s.sum)
			}
		}
		batchChanges := h.batchInterruptionsLocked(&batch, keys, interrupted, at)
		writeBatch = writeBatch || len(batchChanges) != 0
		changed = append(changed, batchChanges...)
		h.tellTroubledChildrenLocked(keys)
	}
	var write func(*sql.Tx) error
	if writeBatch {
		write = func(tx *sql.Tx) error { return batch.save(tx, envKey) }
	}
	if err := h.publishWithLocked(changed, dels, write); err != nil {
		h.log.Error("writing session report failed", "err", err)
		return
	}
	if writeBatch {
		d.keepHerdrBatch(envKey, batch)
	}
	if isHerdr {
		if d.herdrDiscovery == nil {
			d.herdrDiscovery = make(map[string]map[string]bool)
		}
		d.herdrDiscovery[r.EnvId] = discovery
	}
	h.reconcileFireKeeperSwapLocked()
	if d.link == nil {
		h.reconcileHeadlessMovesLocked(m, r.EnvId)
		for _, key := range keys {
			if s := h.sessions[key]; s != nil {
				h.taskAfterReportLocked(s.sum)
			}
		}
	}
}

// Use the same ceiling as the daemon's paneAmbiguityMaxHold.
const discoveryHoldMax = 6 * time.Minute

func (s *session) discoveryExpired(at time.Time) bool {
	return !s.discoverySince.IsZero() && at.Sub(s.discoverySince) >= discoveryHoldMax
}

func keepHeadlessMoveSession(sum *pb.SessionSummary) bool {
	return moveInProgress(sum.HeadlessMove) || sum.GetHeadlessMove().GetPhase() == moveSucceeded
}

// End a missing session after the caller has decided whether to raise trouble.
func (h *Hub) endMissingSessionLocked(skey string, s *session, at time.Time, continuedBy string) (bool, *pb.Deleted) {
	s.discoverySince = time.Time{}
	s.preDiscoveryStatus = pb.HostStatus_HOST_STATUS_UNSPECIFIED
	sum := s.sum
	prevStatus := sum.HostStatus
	sum.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
	worktreeChanged := applyWorktreeReport(sum, nil)
	closedTurn := h.closeGoneTurnLocked(skey, s, prevStatus, at)
	// Keep team members and cold streams, even when they have no items.
	if !keepHeadlessMoveSession(sum) && sum.Role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED && sum.Trouble == nil && sum.Worktree == nil &&
		(prevStatus != pb.HostStatus_HOST_STATUS_NOT_RUNNING || s.loaded) && h.emptyLocked(skey, s) {
		delete(h.sessions, skey)
		return false, &pb.Deleted{Kind: kindSession, Key: skey}
	}
	if prevStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		return closedTurn || worktreeChanged, nil
	}
	sum.UpdatedAtMs = at.UnixMilli()
	sum.Queued, sum.TeamQueued = nil, nil
	h.clearLiveLocked(s)
	sum.ActivityKind, sum.Activity, sum.ActivitySinceMs, sum.TurnStartedAtMs = pb.ToolKind_TOOL_KIND_UNSPECIFIED, "", 0, 0
	if continuedBy != "" {
		sum.ContinuedBy = continuedBy
	}
	sum.State = h.stateLocked(sum)
	return true, nil
}

// emptyLocked reports whether the hub holds no items for a session.
func (h *Hub) emptyLocked(skey string, s *session) bool {
	if err := h.streamLocked(skey, s); err != nil {
		return false
	}
	return s.stream.NextSeq <= 1
}

// itemsReport appends a batch of transcript items if it continues where the
// hub's copy ends, and returns the acknowledgement to send.
func (h *Hub) itemsReport(d *daemonConn, r *pb.ItemsReport) *pb.ItemsAck {
	if !validID(r.EnvId) || !validID(r.SessionId) {
		return nil
	}
	ref := &pb.SessionRef{MachineId: d.dev.ID, EnvId: r.EnvId, SessionId: r.SessionId}
	skey := sessionKey(ref)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessionLocked(ref)
	if err := h.streamLocked(skey, s); err != nil {
		h.log.Error("loading stream failed", "session", skey, "err", err)
		return nil
	}
	st := s.stream
	historyStarted := st.History == "" && r.History != ""
	follows := r.PrevCursor == st.Cursor && (st.History == "" || st.History == r.History)
	if !r.Rewritten && !follows {
		return &pb.ItemsAck{EnvId: r.EnvId, SessionId: r.SessionId, History: st.History, Cursor: st.Cursor, Resync: true, NextSeq: max(st.NextSeq, 1)}
	}
	fold := s.fold.clone() // s.fold stays as it was until the items are stored
	if r.Rewritten {
		st, fold = Stream{NextSeq: 1}, &folder{}
		h.keepTeamWordsLocked(skey)
	}
	fold.team = func(text string, prompt bool) bool { return h.takeSaidLocked(skey, text, prompt) }
	items := r.Items
	from := st.NextSeq
	for _, it := range items {
		it.Seq = st.NextSeq
		st.NextSeq++
	}
	turns, ended := fold.apply(items)
	fold.team = nil
	if cuts := branchCuts(items); len(cuts) > 0 {
		gone, err := h.abandonLocked(skey, turns, cuts, !r.Rewritten)
		if err != nil {
			h.log.Warn("marking turns left behind failed", "session", skey, "err", err)
		}
		turns = append(gone, turns...)
	}
	st.History, st.Cursor = r.History, r.Cursor
	if err := h.store.appendItems(skey, r.Rewritten, items, turns, st, func(tx *sql.Tx) error { return h.workerTurns(tx, s.sum, st, from, items, turns, r.Rewritten) }); err != nil {
		h.log.Error("storing items failed", "session", skey, "err", err)
		return nil // the next report will not follow, and the daemon resyncs
	}
	s.stream, s.fold, s.itemsAt, s.handedBack = st, fold, h.now(), false
	h.kickLinksLocked(skey)

	sum := s.sum
	before := proto.Clone(sum)
	if r.Rewritten {
		sum.LastText = ""
		sum.Queued, sum.TeamQueued = nil, nil
		sum.Background = nil
		sum.Compactions, sum.CostUsd = 0, 0
		sum.Todos, sum.Recent, s.todoCalls = nil, nil, nil
		s.recent = nil
	}
	sum.Queued = applyQueue(sum.Queued, items)
	sum.TeamQueued = h.teamQueuedLocked(skey, sum.Queued)
	sum.Background = applyBackground(sum.Background, fold.started, fold.stopped, items)
	if r.GetTodosSet() {
		sum.Todos = reportedTodos(r.GetTodos())
	} else if len(fold.todos) > 0 {
		if s.todoCalls == nil {
			s.todoCalls = map[string]todoCall{}
		}
		isRuntime := h.envs[ref.MachineId+"/"+ref.EnvId].GetHostKind() == runtimeHostKind
		sum.Todos = applyTodos(sum.Todos, s.todoCalls, fold.todos, isRuntime)
	}
	s.applyRecent(fold.recent)
	h.tallyEditsLocked(skey, s, turns, r.Rewritten)
	h.noteTurnsLocked(skey, turns, r.Rewritten)
	if !r.Rewritten {
		unarchiveOnTurn(sum, items)
	}
	applyMeta(sum, r.Meta, items)
	var changed []proto.Message
	if m := h.machines[d.dev.ID]; m != nil && mergeQuotas(m, r.Meta.GetQuotas()) {
		changed = append(changed, m)
	}
	for _, t := range turns {
		if d.link == nil {
			if err := h.recordTurnLedgerLocked(sum, t); err != nil {
				h.log.Error("writing finished turn to ledger failed", "err", err)
				h.attnLocked(skey).digestSeq = 0
			}
		}
		if t.Answer != "" && !t.Abandoned {
			sum.LastText = lastText(t.Answer)
		}
	}
	// What the agent is doing, from its latest turn.
	if n := len(turns); n > 0 {
		if t := turns[n-1]; t.State == pb.TurnState_TURN_STATE_RUNNING {
			sum.ActivityKind, sum.Activity, sum.ActivitySinceMs, sum.TurnStartedAtMs = t.ActivityKind, t.Activity, t.ActivitySinceMs, t.StartedAtMs
		} else {
			sum.ActivityKind, sum.Activity, sum.ActivitySinceMs, sum.TurnStartedAtMs = pb.ToolKind_TOOL_KIND_UNSPECIFIED, "", 0, 0
		}
	}
	if ended {
		prevEnd := sum.LastTurnEndedAtMs
		sum.LastTurnEndedAtMs = h.now().UnixMilli()
		// Seen as it finishes on a page in front of someone
		// (docs/architecture.md §6.4). Left to the app, the mark could land
		// before the turn's end is known here. A turn the team put in is
		// no news: seen if what came before was.
		quiet := quietTurns(sum, turns)
		if s.watchedLocked() || quiet && sum.SeenAtMs >= prevEnd {
			sum.SeenAtMs = sum.LastTurnEndedAtMs
		}
		s.queueTurnPush = !quiet && sum.LastTurnEndedAtMs > prevEnd && sum.SeenAtMs < sum.LastTurnEndedAtMs
		for _, t := range turns {
			if t.State != pb.TurnState_TURN_STATE_RUNNING {
				sum.LastTurnDurationMs = t.GetStats().GetDurationMs()
				if !r.Rewritten && !t.Abandoned {
					h.queuePluginTurnLocked(ref, t)
				}
			}
		}
	}
	sum.State = h.stateLocked(sum)
	if !proto.Equal(before, sum) {
		changed = append(changed, sum)
	}
	h.publishLocked(changed, nil)

	if len(s.subs) > 0 {
		if r.Rewritten {
			snap, err := h.snapshotLocked(skey, s, true)
			if err == nil {
				s.pushLocked(snap)
			}
		} else if historyStarted {
			// Subscribers who opened before the first report need the
			// history identity for reconnect, without replaying turns.
			s.pushLocked(&pb.Envelope{Body: &pb.Envelope_SessionSnapshot{SessionSnapshot: &pb.SessionSnapshot{
				Session: ref, History: st.History, ToSeq: from - 1,
			}}})
		}
		if len(items) > 0 {
			s.pushLocked(&pb.Envelope{Body: &pb.Envelope_SessionItems{SessionItems: &pb.SessionItems{
				Session: ref, History: st.History, FromSeq: from, ToSeq: st.NextSeq - 1, Items: cloneItems(items),
			}}})
		}
		if len(turns) > 0 && !r.Rewritten {
			s.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{Session: ref, Turns: cloneTurns(turns)}}})
		}
		// The words written live are in the transcript now, after the
		// items that hold them.
		if r.Rewritten || ended || hasAnswer(items) {
			h.clearLiveLocked(s)
		} else if historyStarted && s.live != nil {
			// Clients clear live output when they receive a snapshot.
			s.pushLocked(&pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: s.live}})
		}
	}
	return &pb.ItemsAck{EnvId: r.EnvId, SessionId: r.SessionId, History: st.History, Cursor: st.Cursor, NextSeq: st.NextSeq}
}

// quietTurns tells whether the turns that ended in an items report were
// all the team's and news to nobody (quietTurn).
func quietTurns(sum *pb.SessionSummary, turns []*pb.Turn) bool {
	n := 0
	for _, t := range turns {
		if t.State == pb.TurnState_TURN_STATE_RUNNING || t.Abandoned {
			continue
		}
		if !quietTurn(sum, t) {
			return false
		}
		n++
	}
	return n > 0
}

// snapshotLocked builds the start of a session subscription: the latest
// turns and where the items end.
func (h *Hub) snapshotLocked(skey string, s *session, rewritten bool) (*pb.Envelope, error) {
	turns, err := h.store.Turns(skey, 0, snapshotTurns)
	if err != nil {
		return nil, err
	}
	return &pb.Envelope{Body: &pb.Envelope_SessionSnapshot{SessionSnapshot: &pb.SessionSnapshot{
		Session: splitKey(skey), History: s.stream.History, Rewritten: rewritten, Turns: turns, ToSeq: s.stream.NextSeq - 1,
	}}}, nil
}

// snapshotTurns is how many turns a session subscription starts with.
const snapshotTurns = 20

func (h *Hub) paneSeen(d *daemonConn, r *pb.PaneSeen) {
	skey := sessionKey(&pb.SessionRef{MachineId: d.dev.ID, EnvId: r.EnvId, SessionId: r.SessionId})
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.sessions[skey]; s != nil {
		// The hub's clock, so it compares with turn ends.
		h.seenLocked(skey, s, h.now())
	}
}

func cloneItems(in []*pb.Item) []*pb.Item {
	out := make([]*pb.Item, len(in))
	for i, it := range in {
		out[i] = proto.Clone(it).(*pb.Item)
	}
	return out
}

func cloneTurns(in []*pb.Turn) []*pb.Turn {
	out := make([]*pb.Turn, len(in))
	for i, t := range in {
		out[i] = proto.Clone(t).(*pb.Turn)
	}
	return out
}

// forgetLocked drops a session, its cards and its stored transcript, and
// returns what the apps are to delete.
func (h *Hub) forgetLocked(skey string) []*pb.Deleted {
	delete(h.sessions, skey)
	delete(h.sendLocks, skey)
	dels := []*pb.Deleted{{Kind: kindSession, Key: skey}}
	for id, it := range h.ixs {
		if sessionKey(it.ix.GetSession()) == skey {
			delete(h.ixs, id)
			dels = append(dels, &pb.Deleted{Kind: kindInteraction, Key: id})
		}
	}
	if err := h.store.DeleteStream(skey); err != nil {
		h.log.Warn("dropping a transcript failed", "session", skey, "err", err)
	}
	return dels
}
