package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/stall"
)

// Uplink carries reports to the hub; nil while disconnected.
type Uplink = runtimeenv.Uplink

const (
	snapshotEvery = 10 * time.Second
	tailEvery     = 500 * time.Millisecond
	tailBudget    = 1 << 20
	// A temporary identity conflict can disappear and recur between snapshots.
	ambiguityWarnEvery = 5 * time.Minute
	// Text limits for reported items; the full text is fetched on demand.
	maxToolText = 4 << 10
	maxText     = 24 << 10
	// A to-do call's input whole: the hub reads the agent's list from it
	// (docs/protocol.md §5.6).
	maxTodoInput = 32 << 10
	// A done→idle change this soon after we touched the pane is ours.
	seenGrace = 3 * time.Second
)

// Env tracks the agent sessions of one host (one herdr) and reports them.
type Env struct {
	ID           string
	host         Host
	adapters     map[string]agent.Adapter
	log          *slog.Logger
	now          func() time.Time
	stallMinutes *int

	kick     chan struct{}
	requests chan func()
	stopped  chan struct{} // closed when Run returns

	mu                     sync.Mutex
	sessions               map[string]*session // by session id
	byPane                 map[string]*session
	uplink                 Uplink
	hostUp                 bool
	hostStarting           bool
	herdrInstance          string
	lastHerdrInstance      string // last nonempty snapshot identity
	reported               []byte // last SessionsReport, to skip duplicates
	watched                []string
	expected               map[string]string // session id or "pane:<id>" -> launcher, for our launches
	ambiguous              map[string]bool   // sessions with duplicate claims or an unverified footer
	footerUnverified       map[string]bool   // opt-in sessions whose footer did not prove attribution
	ambiguityLog           map[string]time.Time
	defaultCodex           bool // mode in the latest snapshot
	codexSnapshotSeen      bool
	codexAnnounced         bool
	folderConflictAt       map[string]time.Time
	unverifiedCodexFolders []string
	// Working folder of each workspace in the last herdr snapshot.
	workspaceDirs []string
	// Agent session id of each pane we launched an agent in, kept in
	// launchesFile ("" keeps it in memory only) across restarts.
	paneSession  map[string]string
	launchesFile string
	// Keeps transcript images and files sent from phones; nil keeps none.
	files *Files
	// Task emoji for sessions; nil picks none.
	emojis *Emojis
	// The faces of the sessions' repositories; nil looks for none.
	faces *RepoFaces
	// Turn digests for sessions' briefs; nil writes none.
	digests *Digests
	// The latest setup check (doctor.go); native environments only.
	setup *pb.SetupCheck
	// The team places the daemon gave panes (~/.bonfire/team.json); nil:
	// none.
	team teamPlaces
	// Set during terminal relay construction, before Env.Run.
	onReconcile      func()
	terminalBindings atomic.Pointer[terminalBindingSnapshot]
}

// teamPlaces is what the environment asks of the daemon's team record: a
// pane's place, for its session's report, and to forget closed panes. It
// locks on its own, after the environment.
type teamPlaces interface {
	place(paneID string) (pb.SessionRole, string)
	mark() int
	prune(mark int, live func(paneID string) bool)
}

// useTeam has the environment report the team places in t and forget the
// panes herdr closes.
func (e *Env) useTeam(t teamPlaces) {
	e.mu.Lock()
	e.team = t
	e.mu.Unlock()
	e.Kick()
}

type session struct {
	id             string
	input          *sessionInput
	adapter        agent.Adapter
	ident          *agent.Identity
	paneID         string
	pane           herdr.Pane
	status         string
	stall          paneStall
	workspace      string
	tab            string
	title          string
	paneTitle      string
	launcher       string
	launched       bool
	live           bool
	lastPaneProof  time.Time
	claim          paneClaim
	quietEndUntil  time.Time
	restartLost    bool // the old binding ended on a confirmed restart
	approvalRev    string
	teamRole       pb.SessionRole
	teamParentPane string
	updatedAt      int64
	touchedAt      time.Time // last time we wrote to the pane
	remoteAt       time.Time // last time a device acted on it from afar (bonfire warp)
	continued      string
	renamed        string
	tr             agent.Transcript
	synced         bool   // the hub's cursor for this session is known
	prevCursor     string // cursor the hub holds
	answers        int    // assistant texts reported, for LiveTails
	// The seq the hub gives the next item reported; 0: not known (an
	// older hub). Turn digests name their turn by it.
	nextSeq uint64
	// Settings seen on screen before the transcript says them (a
	// permission mode switched), sent with the next report.
	meta *pb.SessionMeta
	// The first message, when the transcript was read from its start; it
	// helps pick the task emoji.
	firstPrompt string
}

// NewEnv creates an environment over a host.
func NewEnv(id string, host Host, adapters []agent.Adapter, log *slog.Logger) *Env {
	m := map[string]agent.Adapter{}
	for _, a := range adapters {
		m[a.Kind()] = a
	}
	if log == nil {
		log = slog.Default()
	}
	return &Env{
		ID: id, host: host, adapters: m, log: log.With("env", id), now: time.Now,
		kick: make(chan struct{}, 1), requests: make(chan func(), 16), stopped: make(chan struct{}),
		sessions: map[string]*session{}, byPane: map[string]*session{}, expected: map[string]string{}, paneSession: map[string]string{},
		ambiguityLog: map[string]time.Time{}, folderConflictAt: map[string]time.Time{},
	}
}

// Run tracks the host until ctx ends.
func (e *Env) Run(ctx context.Context) {
	defer close(e.stopped)
	snap := time.NewTicker(snapshotEvery)
	defer snap.Stop()
	tail := time.NewTicker(tailEvery)
	defer tail.Stop()
	var w watcher
	defer w.stop()

	e.reconcile(ctx)
	for {
		// Keep an event stream open for the panes we know about.
		e.mu.Lock()
		want := e.watchSet()
		changed := !slices.Equal(want, e.watched)
		e.mu.Unlock()
		if changed || w.ended() {
			w.stop()
			wctx, cancel := context.WithCancel(ctx)
			w.cancel, w.done = cancel, e.watch(wctx, want)
		}

		select {
		case <-ctx.Done():
			return
		case <-e.kick:
			e.reconcile(ctx)
		case <-w.done:
			e.reconcile(ctx)
		case <-snap.C:
			e.reconcile(ctx)
		case <-tail.C:
			e.tailAll(ctx)
		case f := <-e.requests:
			f()
		}
	}
}

// watcher is the current event subscription.
type watcher struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (w *watcher) stop() {
	if w.cancel != nil {
		w.cancel()
	}
}

func (w *watcher) ended() bool {
	if w.done == nil {
		return true
	}
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// do runs f on the Env goroutine and waits for it.
func (e *Env) do(ctx context.Context, f func()) error {
	done := make(chan struct{})
	select {
	case e.requests <- func() { f(); close(done) }:
	case <-ctx.Done():
		return ctx.Err()
	case <-e.stopped:
		return errEnvStopped
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-e.stopped:
		return errEnvStopped
	}
}

var errEnvStopped = errors.New("environment stopped")

// Kick asks for a fresh snapshot soon.
func (e *Env) Kick() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

func (e *Env) watchSet() []string {
	var panes []string
	for p := range e.byPane {
		panes = append(panes, p)
	}
	slices.Sort(panes)
	return panes
}

// watch subscribes to lifecycle events and to status changes of known agent
// panes; every event triggers a snapshot. The returned channel closes when
// the stream ends.
func (e *Env) watch(ctx context.Context, panes []string) chan struct{} {
	done := make(chan struct{})
	e.mu.Lock()
	e.watched = panes
	e.mu.Unlock()
	go func() {
		defer close(done)
		subs := make([]herdr.Subscription, 0, len(herdr.LifecycleEvents)+len(panes))
		for _, t := range herdr.LifecycleEvents {
			subs = append(subs, herdr.Subscription{Type: t})
		}
		for _, p := range panes {
			subs = append(subs, herdr.Subscription{Type: "pane.agent_status_changed", PaneID: p})
		}
		events, err := e.host.Watch(ctx, subs)
		if err != nil {
			e.log.Debug("subscribe failed", "err", err)
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
			}
			return
		}
		e.Kick() // subscribed: a snapshot now cannot miss changes
		for range events {
			e.Kick()
		}
	}()
	return done
}

type paneInfo struct {
	pane        herdr.Pane
	agent       *herdr.Agent
	ident       *agent.Identity
	ad          agent.Adapter
	approvalRev string
}

func (e *Env) reconcile(ctx context.Context) {
	e.mu.Lock()
	team := e.team
	e.mu.Unlock()
	mark := 0
	if team != nil {
		mark = team.mark()
	}
	snap, err := e.host.Snapshot(ctx)
	if err != nil {
		e.setHostUp(ctx, false)
		e.log.Debug("snapshot failed", "err", err)
		return
	}
	e.setHostUp(ctx, true)

	agents := map[string]*herdr.Agent{}
	for i := range snap.Agents {
		agents[snap.Agents[i].PaneID] = &snap.Agents[i]
	}
	workspaces := map[string]string{}
	for _, w := range snap.Workspaces {
		workspaces[w.WorkspaceID] = w.Label
	}
	tabs := map[string]string{}
	for _, t := range snap.Tabs {
		tabs[t.TabID] = t.Label
	}

	// The sessions Bonfire started, by pane: known by their ids.
	e.mu.Lock()
	launched := maps.Clone(e.paneSession)
	e.mu.Unlock()

	footerMode := codexFooterConfigured(e.adapters["codex"])
	defaultCodex := e.adapters["codex"] != nil && !footerMode
	// Identify sessions outside the lock: it reads process info and files.
	var found []paneInfo
	for _, p := range snap.Panes {
		ad := e.adapters[p.Agent]
		if ad == nil {
			continue
		}
		info, err := e.host.ProcessInfo(ctx, p.PaneID)
		if err != nil {
			e.log.Debug("process info failed", "pane", p.PaneID, "err", err)
			continue
		}
		var id *agent.Identity
		var approvalRev string
		if p.Agent == "codex" && footerMode {
			id, approvalRev = e.verifiedCodexPane(ctx, ad, &p, info, "", true)
		}
		if id == nil {
			if among, ok := ad.(agent.IdentifyAmong); ok {
				taken := map[string]bool{}
				for pane, sid := range launched {
					if pane != p.PaneID {
						taken[sid] = true
					}
				}
				id, err = among.IdentifyAmong(&p, info, taken)
			} else {
				id, err = ad.Identify(&p, info)
			}
		}
		if err != nil {
			e.log.Debug("identify failed", "pane", p.PaneID, "err", err)
			continue
		}
		found = append(found, paneInfo{pane: p, agent: agents[p.PaneID], ident: id, ad: ad, approvalRev: approvalRev})
	}

	// A verified owner can displace hints. Two verified owners (or
	// multiple hints without an owner) still block writes.
	panesOf := map[string]int{}
	owners := map[string]int{}
	ownerPane := map[string]string{}
	observed := map[string]*agent.Identity{}
	inSnapshot := map[string]herdr.Pane{}
	folders := map[string]int{}
	identified := map[string]int{}
	for _, p := range snap.Panes {
		inSnapshot[p.PaneID] = p
		if dir := codexPaneFolder(p); defaultCodex && dir != "" {
			folders[dir]++
		}
	}
	workspaceDirs := workspaceFolders(snap)
	if team != nil {
		// A closed pane's place goes with it; one whose agent was cleared
		// or resumed in place keeps it.
		team.prune(mark, func(id string) bool { _, ok := inSnapshot[id]; return ok })
	}
	for _, f := range found {
		if f.ident.Provisional && !(footerMode && f.ad.Kind() == "codex") {
			if want := e.launchedSession(f.pane.PaneID); want != "" {
				f.ident.SessionID, f.ident.Provisional = want, false
			}
		}
		sid := f.ad.Kind() + ":" + f.ident.SessionID
		panesOf[sid]++
		if dir := codexPaneFolder(f.pane); defaultCodex && dir != "" {
			identified[dir]++
		}
		observed[f.pane.PaneID] = f.ident
		if f.ident.PaneVerified {
			owners[sid]++
			ownerPane[sid] = f.pane.PaneID
		}
	}

	var events []*pb.Envelope
	var samples []*session
	type transcriptOpen struct {
		session               *session
		path, history, cursor string
	}
	var transcripts []transcriptOpen
	e.mu.Lock()
	e.workspaceDirs = workspaceDirs
	now := e.now()
	sameServer := e.herdrInstance == snap.ServerIdentity
	serverChanged := snap.ServerIdentity != "" && e.lastHerdrInstance != "" && e.lastHerdrInstance != snap.ServerIdentity
	e.herdrInstance = snap.ServerIdentity
	if snap.ServerIdentity != "" {
		e.lastHerdrInstance = snap.ServerIdentity
	}
	live := map[string]bool{}
	ambiguous := map[string]bool{}
	footerUnverified := map[string]bool{}
	duplicate := func(id string) bool {
		return owners[id] > 1 || owners[id] == 0 && panesOf[id] > 1
	}
	// The hub may already know sessions we have never seen. Seed the first
	// local and first connected snapshots before trusting multiple claims.
	startup := defaultCodex && (!e.codexSnapshotSeen || e.uplink != nil && !e.codexAnnounced)
	e.codexSnapshotSeen = e.codexSnapshotSeen || defaultCodex
	folderConflicts := map[string]bool{}
	for folder, count := range folders {
		if count > 1 && identified[folder] < count {
			folderConflicts[folder] = true
		}
	}
	for _, f := range found {
		folder := codexPaneFolder(f.pane)
		if defaultCodex && folder != "" && duplicate("codex:"+f.ident.SessionID) {
			folderConflicts[folder] = true
		}
	}
	for pane, old := range e.byPane {
		p, exists := inSnapshot[pane]
		folder := codexPaneFolder(p)
		seen := observed[pane]
		track := defaultCodex && old.adapter.Kind() == "codex"
		// A new ID in a surviving pane may just be a stale shared-service
		// report when this directory still has other candidate panes.
		if track && sameServer && exists && p.TerminalID == old.pane.TerminalID &&
			folder == old.claim.folder && folders[folder] > 1 && panesOf[old.id] == 0 &&
			old.live && old.ident != nil && !old.ident.Provisional && seen != nil &&
			!seen.Provisional && !seen.PaneVerified {
			folderConflicts[folder] = true
		}
		if owners[old.id] == 1 && ownerPane[old.id] != pane ||
			track && (serverChanged || duplicate(old.id)) {
			delete(e.byPane, pane)
		}
	}
	maps.DeleteFunc(e.folderConflictAt, func(_ string, at time.Time) bool {
		return now.Sub(at) >= paneAmbiguityGrace
	})
	for folder := range folderConflicts {
		e.folderConflictAt[folder] = now
	}
	if startup {
		for folder, count := range folders {
			if count > 1 {
				e.folderConflictAt[folder] = now
			}
		}
	}
	folderUnstable := maps.Clone(folderConflicts)
	for _, f := range found {
		sid := f.ad.Kind() + ":" + f.ident.SessionID
		s := e.sessions[sid]
		footer := footerMode && f.ad.Kind() == "codex"
		track := defaultCodex && f.ad.Kind() == "codex"
		if !f.ident.PaneVerified && owners[sid] > 0 {
			continue
		}
		doubt := duplicate(sid)
		var claim paneClaim
		if track {
			folder := codexPaneFolder(f.pane)
			wasUnverified := e.unboundCodexLocked(sid)
			doubt = doubt || folderConflicts[folder]
			if s != nil {
				claim = s.claim
			}
			if serverChanged {
				claim.candidate = ""
			}
			if startup && folders[folder] > 1 && panesOf[sid] == 1 {
				claim.candidate = ""
				claim.requireStable = true
			} else if panesOf[sid] == 1 && (s == nil || !s.live && !wasUnverified) &&
				!e.folderConflictAt[folder].IsZero() {
				claim.requireStable = true
			}
			doubt = claim.observe(f.pane.PaneID, folder, folders[folder], now, doubt, wasUnverified)
			if doubt && folder != "" {
				folderUnstable[folder] = true
			}
		}
		if doubt || footer && !f.ident.PaneVerified && !f.ident.Provisional {
			if track && s != nil && (s.restartLost || serverChanged && s.live) {
				// A doubtful claim on the new server cannot preserve the
				// old binding. Let its exit reach the restart batch.
				continue
			}
			if track && s == nil && f.ident.Provisional {
				continue
			}
			ambiguous[sid] = true
			if footer {
				footerUnverified[sid] = true
			}
			if s == nil && (track || footer) {
				s = e.newSessionLocked(sid, f.ad)
				s.ident = f.ident
				if track && s.synced && s.ident.Transcript != "" {
					transcripts = append(transcripts, transcriptOpen{s, s.ident.Transcript, "", ""})
				}
			}
			if track {
				s.claim = claim
			}
			continue
		}
		if footer && !f.ident.PaneVerified {
			// A pane-local placeholder can be renamed once its footer
			// appears. It can't authorize terminal input in the meantime.
			footerUnverified[sid] = true
		}
		live[sid] = true
		firstBinding := s == nil || (track || footer) && s.paneID == ""
		if s == nil {
			s = e.newSessionLocked(sid, f.ad)
			e.log.Info("session appeared", "session", sid, "pane", f.pane.PaneID, "hooks", f.ident.HooksAttached)
		}
		if track {
			s.claim = claim
			s.quietEndUntil = time.Time{}
			s.restartLost = false
		}
		if firstBinding {
			for _, key := range []string{sid, paneKey(f.pane.PaneID)} {
				if name, ok := e.expected[key]; ok {
					s.launcher, s.launched = name, true
					delete(e.expected, key)
				}
			}
		}
		prevStatus := s.status
		if !s.live || s.paneID != f.pane.PaneID {
			prevStatus = ""
			s.stall.endTurn()
			s.stall.haveSeq = false
		}
		if old := e.byPane[f.pane.PaneID]; old != nil && old != s {
			codexReplacement := track && old.adapter.Kind() == "codex"
			if old.ident != nil && old.ident.Provisional {
				// The agent named its session: same session, new id.
				delete(e.sessions, old.id)
				s.renamed = old.id
				if old.adapter.Kind() == f.ad.Kind() && old.ident.PID == f.ident.PID {
					s.input = old.input
				}
				s.stall, prevStatus = old.stall, old.status
				if !s.launched {
					s.launcher, s.launched = old.launcher, old.launched
				}
				e.log.Info("session named", "session", sid, "was", old.id)
			} else if !codexReplacement || panesOf[old.id] == 0 && folders[old.claim.folder] <= 1 {
				// The pane switched to a new session (e.g. /clear).
				old.continued = sid
				if !codexReplacement {
					old.live = false
					old.stall.endTurn()
				}
			}
		}
		e.byPane[f.pane.PaneID] = s
		status := f.pane.AgentStatus
		if f.agent != nil && f.agent.AgentStatus != "" {
			status = f.agent.AgentStatus
		}
		if f.approvalRev != "" {
			status = herdr.StatusBlocked
		}
		if s.status == herdr.StatusDone && status == herdr.StatusIdle && now.Sub(s.touchedAt) > seenGrace {
			events = append(events, &pb.Envelope{Body: &pb.Envelope_PaneSeen{PaneSeen: &pb.PaneSeen{
				EnvId: e.ID, SessionId: sid, AtMs: now.UnixMilli(),
			}}})
		}
		if s.status != status {
			s.updatedAt = now.UnixMilli()
		}
		s.stall.observeStatus(prevStatus, status, f.agent, now)
		if status == herdr.StatusWorking && s.stall.sampleDue(now) {
			samples = append(samples, s)
		}
		s.status, s.paneID, s.pane, s.live = status, f.pane.PaneID, f.pane, true
		s.workspace, s.tab = workspaces[f.pane.WorkspaceID], tabs[f.pane.TabID]
		s.paneTitle = f.pane.TerminalTitleStripped
		if f.ident.HooksAttached {
			s.launched = true
		}
		if s.ident != nil && s.tr != nil && f.ident.Transcript != "" && f.ident.Transcript != s.ident.Transcript {
			// The agent writes on elsewhere (Codex after going back): read
			// there; a new history makes the hub read it all again.
			e.log.Info("transcript moved", "session", sid, "path", f.ident.Transcript)
			transcripts = append(transcripts, transcriptOpen{s, f.ident.Transcript, s.tr.History(), s.prevCursor})
		}
		if s.ident == nil || f.ident.Transcript != "" || footer {
			s.ident = f.ident
		}
		s.approvalRev = f.approvalRev
		if f.ident.PaneVerified && f.approvalRev == "" {
			s.lastPaneProof = now
		}
		if s.tr == nil && s.ident.Transcript != "" && s.synced {
			transcripts = append(transcripts, transcriptOpen{s, s.ident.Transcript, "", ""})
		}
	}
	gone := false
	for pane := range e.paneSession {
		if _, ok := inSnapshot[pane]; !ok {
			delete(e.paneSession, pane)
			gone = true
		}
	}
	if gone {
		e.saveLaunchesLocked()
	}
	if footerMode {
		// If the footer disappears, keep the previous conversation
		// visible as unverified while the foreground process remains.
		for id, s := range e.sessions {
			seen := observed[s.paneID]
			if !live[id] && s.ident != nil && s.ident.PaneVerified && seen != nil &&
				!seen.PaneVerified && seen.PID == s.ident.PID {
				ambiguous[id], footerUnverified[id] = true, true
			}
		}
	}
	maps.DeleteFunc(e.ambiguityLog, func(_ string, warnedAt time.Time) bool {
		return now.Sub(warnedAt) >= ambiguityWarnEvery
	})
	for sid := range ambiguous {
		if _, recent := e.ambiguityLog[sid]; !recent && !e.ambiguous[sid] {
			if panesOf[sid] > 1 {
				e.log.Warn("session seen in several panes; not tracking it", "session", sid)
			} else {
				e.log.Debug("session pane ownership could not be confirmed", "session", sid)
			}
			e.ambiguityLog[sid] = now
		}
	}
	for id, s := range e.sessions {
		track := defaultCodex && s.adapter.Kind() == "codex"
		wasUnbound := track && e.unboundCodexLocked(id)
		if track && !live[id] && !ambiguous[id] && (s.live || wasUnbound) && !(serverChanged && s.live) {
			folder := s.claim.folder
			seen := observed[s.paneID]
			p, exists := inSnapshot[s.paneID]
			samePane := sameServer && exists && p.Agent == s.adapter.Kind() && p.TerminalID == s.pane.TerminalID
			replaced := samePane && seen != nil && !seen.Provisional && seen.SessionID != s.ident.SessionID
			conflict := folderConflicts[folder] && (wasUnbound || s.claim.folderPanes > 1 || samePane)
			if s.claim.holdMissing(now, wasUnbound, conflict, folderUnstable[folder]) {
				ambiguous[id] = true
			} else if conflict || replaced && folders[folder] <= 1 {
				// The hard limit expired despite the conflict, or the
				// sole pane switched conversations.
				s.quietEndUntil = now.Add(paneAmbiguityGrace)
			}
		}
		if !live[id] && (s.live || wasUnbound && !ambiguous[id]) {
			// live tracks a usable binding. Keep reporting an ambiguous
			// session until the last claim disappears.
			if track && serverChanged && s.live {
				s.restartLost = true
			}
			s.live = false
			s.approvalRev = ""
			s.stall.endTurn()
			s.updatedAt = now.UnixMilli()
			if (!track || !ambiguous[id]) && !footerUnverified[id] {
				if wasUnbound {
					s.quietEndUntil = now.Add(paneAmbiguityGrace)
				}
				e.log.Info("session ended", "session", id)
			}
		}
	}
	e.defaultCodex = defaultCodex
	e.ambiguous = ambiguous
	e.footerUnverified = footerUnverified
	e.unverifiedCodexFolders = slices.Sorted(maps.Keys(folderUnstable))
	for pane, s := range e.byPane {
		// Keep an ambiguous provisional name for the eventual rename,
		// but leave it unbound until the same pane's claim is usable.
		if p, exists := inSnapshot[pane]; exists && !serverChanged && p.Agent == s.adapter.Kind() &&
			p.TerminalID == s.pane.TerminalID && s.ident.Provisional && e.unboundCodexLocked(s.id) {
			continue
		}
		if !s.live || footerMode && s.ident.PaneVerified && pane != s.paneID {
			delete(e.byPane, pane)
		}
	}
	e.publishTerminalBindingsLocked(observed, footerMode)
	up := e.uplink
	e.mu.Unlock()
	if e.onReconcile != nil {
		e.onReconcile()
	}

	// Transcript readers can scan large rollouts. Publish ownership first
	// so the terminal relay sees it while those readers are opened.
	for _, open := range transcripts {
		tr := open.session.adapter.OpenTranscript(open.path, open.history, open.cursor)
		e.mu.Lock()
		open.session.tr = tr
		e.mu.Unlock()
	}
	for _, s := range samples {
		e.sampleStall(ctx, s)
	}
	if err := e.reportSessions(ctx); err == nil {
		e.send(ctx, up, events...)
	}
}

func (e *Env) newSessionLocked(sid string, ad agent.Adapter) *session {
	// While attached, a new session reports from the start.
	s := &session{id: sid, input: &sessionInput{lockID: sid}, adapter: ad, synced: e.uplink != nil, nextSeq: 1}
	s.stall.tracker = stall.New(e.stallMinutes)
	e.sessions[sid] = s
	return s
}

func (e *Env) reportSessions(ctx context.Context) error {
	e.mu.Lock()
	report := e.sessionsReportLocked()
	up := e.uplink
	e.mu.Unlock()
	if up != nil && report != nil {
		if err := e.send(ctx, up, report); err != nil {
			// Sent again next time, not taken for sent.
			e.mu.Lock()
			if e.uplink == up {
				e.reported = nil
			}
			e.mu.Unlock()
			return err
		}
		e.mu.Lock()
		e.codexAnnounced = e.codexAnnounced || e.defaultCodex && e.uplink == up
		e.mu.Unlock()
		// The digests in it reached the hub's link: the sessions' next
		// turns may be digested.
		for _, ds := range report.GetSessionsReport().GetSessions() {
			if ds.TurnDigest != "" {
				e.digests.Reported(ds.SessionId, ds.TurnDigestSeq)
			}
		}
	}
	return nil
}

// sessionsReportLocked returns a SessionsReport if it differs from the last
// one sent.
func (e *Env) sessionsReportLocked() *pb.Envelope {
	r := &pb.SessionsReport{
		EnvId: e.ID, HerdrInstanceId: e.herdrInstance, DefaultCodexPaneAttribution: e.defaultCodex,
		UnverifiedCodexFolders: e.unverifiedCodexFolders,
	}
	now := e.now()
	ids := make([]string, 0, len(e.sessions))
	for id, s := range e.sessions {
		if s.live || e.paneUnverifiedLocked(id) {
			ids = append(ids, id)
		} else if e.defaultCodex && s.quietEndUntil.After(now) {
			r.QuietEndSessionIds = append(r.QuietEndSessionIds, id)
		}
	}
	slices.Sort(ids)
	slices.Sort(r.QuietEndSessionIds)
	for _, id := range ids {
		s := e.sessions[id]
		ds := s.proto()
		unverified := e.paneUnverifiedLocked(id)
		if e.team != nil && !unverified {
			s.teamRole, s.teamParentPane = e.team.place(s.paneID)
		}
		ds.TeamRole, ds.TeamParentPane = s.teamRole, s.teamParentPane
		if unverified {
			ds.HostStatus = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
			ds.PaneId, ds.WorkspaceName, ds.TabName = "", "", ""
			ds.ContinuedBy, ds.RenamedFrom = "", ""
			ds.StalledSinceMs, ds.StallStep = 0, 0
		}
		// Only a title of the agent's own says what the task is; and no
		// hub, no use for a pick.
		if s.title != "" && e.uplink != nil {
			ds.Emoji = e.emojis.For(s.title, s.firstPrompt)
		}
		if e.uplink != nil {
			ds.Repo, ds.RepoAvatar = e.faces.For(ds.Cwd)
			ds.DigestBrief, ds.TurnDigest, ds.TurnDigestSeq = e.digests.For(s.id)
		}
		r.Sessions = append(r.Sessions, ds)
	}
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(r)
	if e.uplink != nil && string(b) == string(e.reported) {
		return nil
	}
	e.reported = b
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: r}}
}

func (s *session) proto() *pb.DaemonSession {
	title := s.title
	if title == "" {
		title = s.paneTitle
	}
	if title == "" && s.ident != nil {
		title = filepath.Base(s.ident.Cwd)
	}
	d := &pb.DaemonSession{
		SessionId:         s.id,
		Agent:             s.adapter.Kind(),
		Title:             title,
		Launcher:          s.launcher,
		WorkspaceName:     s.workspace,
		TabName:           s.tab,
		PaneId:            s.paneID,
		HostStatus:        hostStatus(s.status),
		LaunchedByBonfire: s.launched,
		RenamedFrom:       s.renamed,
		ContinuedBy:       s.continued,
		UpdatedAtMs:       s.updatedAt,
	}
	d.StalledSinceMs, d.StallStep = s.stall.tracker.State()
	if s.ident != nil {
		d.AgentSessionId = s.ident.SessionID
		d.Cwd = s.ident.Cwd
		d.HooksAttached = s.ident.HooksAttached
	}
	if s.tr != nil {
		d.History = s.tr.History()
	}
	return d
}

func hostStatus(s string) pb.HostStatus {
	switch s {
	case herdr.StatusIdle:
		return pb.HostStatus_HOST_STATUS_IDLE
	case herdr.StatusWorking:
		return pb.HostStatus_HOST_STATUS_WORKING
	case herdr.StatusBlocked:
		return pb.HostStatus_HOST_STATUS_BLOCKED
	case herdr.StatusDone:
		return pb.HostStatus_HOST_STATUS_DONE
	}
	return pb.HostStatus_HOST_STATUS_UNKNOWN
}

func (e *Env) setHostUp(ctx context.Context, up bool) {
	status := pb.EnvStatus_ENV_STATUS_HOST_DOWN
	if up {
		status = pb.EnvStatus_ENV_STATUS_ONLINE
	}
	e.setHostStatus(ctx, status, false)
}

func (e *Env) setStarterStatus(ctx context.Context, status pb.EnvStatus) {
	e.setHostStatus(ctx, status, true)
}

func (e *Env) setHostStatus(ctx context.Context, status pb.EnvStatus, fromStarter bool) {
	e.mu.Lock()
	if e.hostStarting && !fromStarter {
		e.mu.Unlock()
		return
	}
	changed := e.hostStatusLocked() != status
	e.hostUp = status == pb.EnvStatus_ENV_STATUS_ONLINE
	e.hostStarting = status == pb.EnvStatus_ENV_STATUS_HOST_STARTING
	link := e.uplink
	e.mu.Unlock()
	if changed && link != nil {
		e.send(ctx, link, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: e.Info()}}})
	}
	if changed && fromStarter && status == pb.EnvStatus_ENV_STATUS_ONLINE {
		e.Kick()
	}
}

func (e *Env) hostStatusLocked() pb.EnvStatus {
	switch {
	case e.hostStarting:
		return pb.EnvStatus_ENV_STATUS_HOST_STARTING
	case e.hostUp:
		return pb.EnvStatus_ENV_STATUS_ONLINE
	default:
		return pb.EnvStatus_ENV_STATUS_HOST_DOWN
	}
}

// Idle reports that herdr is not running and no session is known.
func (e *Env) Idle() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.hostUp && !e.hostStarting && len(e.sessions) == 0
}

// Info describes the environment for DaemonHello and EnvUpdate.
func (e *Env) Info() *pb.EnvInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := &pb.EnvInfo{EnvId: e.ID, Name: e.ID, Os: runtime.GOOS, Arch: runtime.GOARCH, HostKind: "herdr", Status: e.hostStatusLocked()}
	info.Caps = []string{protocol.EnvCapFolders}
	for kind, ad := range e.adapters {
		a := &pb.AgentInfo{Kind: kind, Actions: agent.Actions(ad)}
		if kind == "agy" {
			a.Caps = &pb.AgentCaps{
				Resume: true, ReadNativeHistory: true, Interrupt: true,
				Files: true, CustomDialog: true,
			}
		}
		info.Agents = append(info.Agents, a)
	}
	slices.SortFunc(info.Agents, func(a, b *pb.AgentInfo) int { return strings.Compare(a.Kind, b.Kind) })
	info.Setup = e.setup
	return info
}

// tailAll reads new transcript lines of every live session and reports them.
func (e *Env) tailAll(ctx context.Context) {
	e.mu.Lock()
	up := e.uplink
	// The first attached Codex report must come from a fresh snapshot.
	reportReady := !e.defaultCodex || e.codexAnnounced
	var todo []*session
	for _, s := range e.sessions {
		if s.tr != nil && s.synced && (s.live || s.status != "" || e.unboundCodexLocked(s.id)) {
			todo = append(todo, s)
		}
	}
	e.mu.Unlock()
	if up == nil {
		return
	}
	cleared := false
	for _, s := range todo {
		if e.tail(ctx, up, s) {
			cleared = true
		}
	}
	if cleared && reportReady {
		e.reportSessions(ctx)
	}
}

func (e *Env) tail(ctx context.Context, up Uplink, s *session) (cleared bool) {
	for i := 0; i < 8; i++ { // bounded catch-up per tick
		b, err := s.tr.Read(tailBudget)
		if err != nil {
			e.log.Debug("read transcript failed", "session", s.id, "err", err)
			return
		}
		base := s.nextSeq
		if b.Reset {
			base = 1
		}
		e.mu.Lock()
		if (len(b.Items) > 0 || b.Reset) && s.stall.observeItems(s.tr.History(), b, base, e.now()) {
			cleared = true
		}
		seen := s.meta
		s.meta = nil
		e.mu.Unlock()
		if seen != nil {
			// The screen is newer than any line just read.
			if b.Meta == nil {
				b.Meta = &pb.SessionMeta{}
			}
			proto.Merge(b.Meta, seen)
		}
		if b.Title != "" {
			e.mu.Lock()
			if s.title != b.Title {
				s.title = b.Title
				e.Kick()
			}
			e.mu.Unlock()
		}
		if s.prevCursor == "" || b.Reset {
			if p := firstPrompt(b.Items); p != "" {
				e.mu.Lock()
				s.firstPrompt = p
				e.mu.Unlock()
			}
		}
		if len(b.Items) == 0 && !b.Reset && b.Cursor == s.prevCursor && b.Meta == nil {
			if !s.live && !e.unboundCodexLocked(s.id) {
				s.status = "" // fully drained after the session ended
			}
			return
		}
		e.files.Keep(b.Blobs)
		s.input.annotate(s.ident.Transcript, b.Items)
		e.files.Annotate(b.Items)
		rep := &pb.ItemsReport{
			EnvId: e.ID, SessionId: s.id, History: s.tr.History(),
			PrevCursor: s.prevCursor, Cursor: b.Cursor, Items: truncate(b.Items), Rewritten: b.Reset, Meta: b.Meta,
		}
		if b.Reset {
			rep.PrevCursor = ""
		}
		if err := up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: rep}}); err != nil {
			// Re-read the same lines next time.
			s.tr = s.adapter.OpenTranscript(s.ident.Transcript, rep.History, s.prevCursor)
			if seen != nil {
				e.noteMeta(s.id, seen)
			}
			return
		}
		s.prevCursor = b.Cursor
		if base > 0 {
			s.nextSeq = base + uint64(len(b.Items))
		}
		e.digests.Observe(s.id, base, b.Items, b.Reset)
		if n := countAnswers(b.Items); n > 0 {
			e.mu.Lock()
			s.answers += n
			e.mu.Unlock()
		}
	}
	return
}

// firstPrompt is the first thing the user said in items read from the
// start of a transcript.
func firstPrompt(items []*pb.Item) string {
	for _, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && strings.TrimSpace(it.Text) != "" {
			return clipChars(oneLine(it.Text), emojiPromptChars)
		}
	}
	return ""
}

func countAnswers(items []*pb.Item) int {
	n := 0
	for _, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_ASSISTANT {
			n++
		}
	}
	return n
}

// truncate shortens long texts; clients fetch the full text by source.
func truncate(items []*pb.Item) []*pb.Item {
	out := make([]*pb.Item, len(items))
	for i, it := range items {
		limit, inputLimit := maxText, maxToolText
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT || it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
			limit = maxToolText
		}
		if it.ToolKind == pb.ToolKind_TOOL_KIND_TASKS {
			inputLimit = maxTodoInput
		}
		if len(it.Text) <= limit && len(it.ToolInput) <= inputLimit {
			out[i] = it
			continue
		}
		c := proto.Clone(it).(*pb.Item)
		if len(c.Text) > limit {
			c.FullSize = uint64(len(c.Text))
			c.Text = cutUTF8(c.Text, limit)
		}
		if len(c.ToolInput) > inputLimit {
			c.FullSize = max(c.FullSize, uint64(len(c.ToolInput)))
			c.ToolInput = cutUTF8(c.ToolInput, inputLimit)
		}
		out[i] = c
	}
	return out
}

func cutUTF8(s string, n int) string {
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// Attach starts reporting to the hub. cursors say where the hub's copy of
// each session ends.
func (e *Env) Attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) error {
	return e.do(ctx, func() {
		e.mu.Lock()
		e.uplink, e.reported = up, nil
		byID := map[string]*pb.ItemCursor{}
		for _, c := range cursors {
			if c.GetEnvId() == e.ID {
				byID[c.GetSessionId()] = c
			}
		}
		for id, s := range e.sessions {
			c := byID[id]
			s.synced, s.prevCursor = true, c.GetCursor()
			s.nextSeq = startSeq(c.GetCursor(), c.GetNextSeq())
			e.digests.Forget(id)
			if s.ident != nil && s.ident.Transcript != "" {
				s.tr = s.adapter.OpenTranscript(s.ident.Transcript, c.GetHistory(), c.GetCursor())
			}
		}
		e.mu.Unlock()
		// The hello may predate the first herdr snapshot; report where the
		// host stands now.
		e.send(ctx, up, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: e.Info()}}})
		e.Kick()
	})
}

// Detach stops reporting; the next Attach resumes from the hub's cursors.
func (e *Env) Detach(ctx context.Context) error {
	return e.do(ctx, func() {
		e.mu.Lock()
		e.uplink = nil
		for _, s := range e.sessions {
			s.synced = false
		}
		e.mu.Unlock()
	})
}

// HandleItemsAck applies the hub's acknowledgement; on resync, reporting
// restarts from the hub's cursor.
func (e *Env) HandleItemsAck(ctx context.Context, ack *pb.ItemsAck) error {
	if !ack.GetResync() {
		return nil
	}
	return e.do(ctx, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		s := e.sessions[ack.GetSessionId()]
		if s == nil || s.ident == nil || s.ident.Transcript == "" {
			return
		}
		s.prevCursor = ack.GetCursor()
		s.nextSeq = startSeq(ack.GetCursor(), ack.GetNextSeq())
		e.digests.Forget(s.id)
		s.tr = s.adapter.OpenTranscript(s.ident.Transcript, ack.GetHistory(), ack.GetCursor())
	})
}

// startSeq is the seq of the next item after the hub's cursor: 1 from
// the start, else what the hub said (0 from an older hub: not known).
func startSeq(cursor string, next uint64) uint64 {
	if cursor == "" {
		return 1
	}
	return next
}

func (e *Env) send(ctx context.Context, up Uplink, evs ...*pb.Envelope) error {
	if up == nil {
		return nil
	}
	for _, ev := range evs {
		if err := up.Notify(ctx, ev); err != nil {
			e.log.Debug("report failed", "err", err)
			return err
		}
	}
	return nil
}

// refresh looks at the host now, rather than at the next tick, and waits
// for it.
func (e *Env) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	e.do(ctx, func() { e.reconcile(ctx) })
}

const refreshTimeout = 5 * time.Second

// ambiguousSession reports whether a session's pane attribution is uncertain.
func (e *Env) ambiguousSession(sessionID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ambiguous[sessionID]
}

// lookup returns a copy of what actions need to know about a session.
func (e *Env) lookup(sessionID string) (paneID string, ad agent.Adapter, ident *agent.Identity, live bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil {
		return "", nil, nil, false
	}
	return s.paneID, s.adapter, s.ident, s.live
}

// liveState tells LiveTails where a session runs and whether its agent is
// at work; ok is false for a session not running.
func (e *Env) liveState(sessionID string) (paneID string, ad agent.Adapter, working, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil || !s.live {
		return "", nil, false, false
	}
	return s.paneID, s.adapter, s.status == herdr.StatusWorking, true
}

// answers counts the assistant texts reported for a session.
func (e *Env) answers(sessionID string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[sessionID]; s != nil {
		return s.answers
	}
	return 0
}

// expectPane remembers a launch whose session id is not known yet (Codex):
// the session that shows up in the pane was started by us.
func (e *Env) expectPane(paneID, launcher string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.byPane[paneID]; s != nil {
		s.launcher, s.launched = launcher, true
		return
	}
	e.expected[paneKey(paneID)] = launcher
}

func paneKey(paneID string) string { return "pane:" + paneID }

func (e *Env) launchedSession(paneID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paneSession[paneID]
}

// sessionInPane returns the id of the session running in a pane, or "".
func (e *Env) sessionInPane(paneID string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.byPane[paneID]; s != nil && s.live {
		return s.id
	}
	return ""
}

// KeepLaunches keeps the panes Bonfire started agents in, with their
// session ids, in path, and reads what a previous run kept: after a
// restart, a session started beside another in the same directory is
// still told from it (agent.IdentifyAmong).
func (e *Env) KeepLaunches(path string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.launchesFile = path
	if b, err := os.ReadFile(path); err == nil {
		var kept map[string]json.RawMessage
		if json.Unmarshal(b, &kept) == nil {
			// Ignore experimental tagged launch records from rev2,
			// while keeping other valid string entries.
			for pane, raw := range kept {
				var id string
				if json.Unmarshal(raw, &id) == nil && id != "" {
					e.paneSession[pane] = id
				}
			}
		}
	}
}

func (e *Env) saveLaunchesLocked() {
	if e.launchesFile == "" {
		return
	}
	b, _ := json.Marshal(e.paneSession)
	if err := os.WriteFile(e.launchesFile, b, 0o600); err != nil {
		e.log.Debug("launches not kept", "err", err)
	}
}

// expectLaunch remembers which launcher started a session we launched, and
// in which pane: an agent that writes nothing before its first message (Pi)
// is known by that id until its file appears.
func (e *Env) expectLaunch(sessionID, launcher, paneID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if paneID != "" {
		if _, agentID, ok := strings.Cut(sessionID, ":"); ok {
			e.paneSession[paneID] = agentID
			e.saveLaunchesLocked()
		}
	}
	if s := e.sessions[sessionID]; s != nil {
		s.launcher, s.launched = launcher, true
		return
	}
	e.expected[sessionID] = launcher
}

// paneOf returns the last snapshot of a session's pane.
func (e *Env) paneOf(sessionID string) herdr.Pane {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[sessionID]; s != nil {
		return s.pane
	}
	return herdr.Pane{}
}

// dialogCandidate is a live session whose screen or transcript may ask for input.
type dialogCandidate struct {
	id, paneID, transcript string
	adapter                agent.Adapter
	forms                  agent.QuestionForms
	blocked, scanScreen    bool
}

// Claude can show a form while the host still reports working, idle or done.
// Poll its transcript independently of the usual reasons to read a screen.
func (e *Env) dialogCandidates() []dialogCandidate {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []dialogCandidate
	for id, s := range e.sessions {
		if !s.live {
			continue
		}
		blocked := s.status == herdr.StatusBlocked
		anyState := false
		if a, ok := s.adapter.(agent.DialogsWhileIdle); ok {
			anyState = a.DialogsWhileIdle()
		}
		forms, _ := s.adapter.(agent.QuestionForms)
		if blocked || anyState || forms != nil {
			c := dialogCandidate{id: id, paneID: s.paneID, adapter: s.adapter, forms: forms, blocked: blocked, scanScreen: blocked || anyState}
			if forms != nil && s.ident != nil {
				c.transcript = s.ident.Transcript
			}
			out = append(out, c)
		}
	}
	return out
}

// touch records that we just wrote to a session's pane.
// noteMeta keeps settings seen on screen for the session's next report.
func (e *Env) noteMeta(sessionID string, m *pb.SessionMeta) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil {
		return
	}
	if s.meta == nil {
		s.meta = &pb.SessionMeta{}
	}
	proto.Merge(s.meta, m)
}

func (e *Env) touch(sessionID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[sessionID]; s != nil {
		s.touchedAt = e.now()
		s.remoteAt = s.touchedAt
	}
}

// noteRemote records that a device acted on a session without writing to
// its pane.
func (e *Env) noteRemote(sessionID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[sessionID]; s != nil {
		s.remoteAt = e.now()
	}
}
