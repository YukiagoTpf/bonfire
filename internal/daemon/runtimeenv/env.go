package runtimeenv

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const (
	defaultIdleTimeout       = 30 * time.Minute
	defaultIdleCheckInterval = time.Minute
	defaultLiveTailInterval  = 75 * time.Millisecond
	msgIDTTL                 = 10 * time.Minute
	closedIxKeep             = 10 * time.Minute
)

// runtimeEnvCaps lists the EnvInfo.caps advertised for the headless runtime
// environment. Per Decision R5, "terminal" and "focus" are intentionally
// omitted so legacy apps hide terminal and back-to-computer controls.
var runtimeEnvCaps = []string{
	protocol.EnvCapStart,
	protocol.EnvCapSend,
	protocol.EnvCapInterrupt,
	protocol.EnvCapEnd,
	protocol.EnvCapOptions,
	protocol.EnvCapFiles,
	protocol.EnvCapCommands,
}

// Policy mirrors the daemon's local [policy] restrictions.
type Policy struct {
	DisableStartSession bool
	DisableSend         bool
	AllowedDirs         []string
}

// DirAllowed reports whether dir is permitted for a new session.
func (p Policy) DirAllowed(dir string) bool {
	if len(p.AllowedDirs) == 0 {
		return true
	}
	dir = filepath.Clean(dir)
	for _, a := range p.AllowedDirs {
		a = filepath.Clean(a)
		if dir == a || strings.HasPrefix(dir, a+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// Config configures a headless runtime Environment.
type Config struct {
	// EnvID identifies this environment to the hub. Defaults to DefaultEnvID
	// ("runtime") and MUST NOT be "native" (Decision R5).
	EnvID             string
	Name              string
	HomeDir           string
	SocketPath        string
	StateDir          string
	Holders           HolderManager
	Adapters          []runtime.Adapter
	Launchers         []runtime.LauncherConfig
	Files             FileStore
	Policy            Policy
	IdleTimeout       time.Duration
	IdleCheckInterval time.Duration
	LiveTailInterval  time.Duration
	ListChanges       func(ctx context.Context, cwd string) (*pb.ChangeList, error)
	ListFiles         func(ctx context.Context, cwd, query string) (*pb.FileList, error)
	ResolveWorkspace  func(ctx context.Context, cwd string) (workspaceName, repo string)
	TeamGuide         func(role pb.SessionRole) string
	Now               func() time.Time
	Environ           func() []string
	LookPath          func(string) (string, error)
	Log               *slog.Logger
}

type sentEntry struct {
	result *pb.SendResult
	err    error
	at     time.Time
}

type liveTailState struct {
	turnID     string
	text       string
	thinking   string
	toolUseID  string
	toolOutput string
	suggestion string
	dirty      bool
	hadOutput  bool
	lastSent   time.Time
}

type rtSession struct {
	key            string
	id             string // canonical "<agent>:<native_id>" or provisional "<agent>:pending-<uuid>"
	ref            runtime.SessionRef
	adapter        runtime.Adapter
	launcher       runtime.LauncherConfig
	cwd            string
	workspaceName  string
	repo           string
	title          string
	options        runtime.SessionOptions
	caps           runtime.Caps
	historyID      string
	token          string
	role           pb.SessionRole
	parentSession  string
	pendingPrompt  string
	createdAt      time.Time
	updatedAt      time.Time
	lastActivityAt time.Time

	hostStatus    pb.HostStatus
	turnActive    bool
	activeTurnID  string
	sleeping      bool
	closed        bool
	importing     bool
	releasingIdle bool
	restarting    bool
	renamedFrom   string
	continuedBy   string
	commands      []runtime.Command

	runner    runtime.Runner
	transport *durableTransport
	holderID  string

	// Item stream state for hub cursor continuity.
	itemCursor uint64
	hubCursor  uint64
	items      []bufferedItem
	bgTasks    map[string]runtime.BackgroundTask
	live       liveTailState

	// Per-session serialization for SendMessage/reconfigure/wake and durable disk writes.
	sendMu          sync.Mutex
	persistMu       sync.Mutex
	persistedHolder string
	persistedSeq    uint64
	// Event consumer lifecycle synchronization.
	loopDone chan struct{}
}

// Env implements daemon.Environment (and OwnsInteraction) over headless
// runtime.Adapter implementations and a HolderManager.
type Env struct {
	id                string
	name              string
	stateDir          string
	holders           HolderManager
	host              *DaemonHost
	files             FileStore
	policy            Policy
	idleTimeout       time.Duration
	idleCheckInterval time.Duration
	liveTailInterval  time.Duration
	listChanges       func(ctx context.Context, cwd string) (*pb.ChangeList, error)
	listFiles         func(ctx context.Context, cwd, query string) (*pb.FileList, error)
	resolveWorkspace  func(ctx context.Context, cwd string) (string, string)
	teamGuide         func(role pb.SessionRole) string
	now               func() time.Time
	log               *slog.Logger

	adapters  map[runtime.Kind]runtime.Adapter
	launchers []runtime.LauncherConfig

	mu           sync.Mutex
	uplink       Uplink
	reported     []byte
	sessions     map[string]*rtSession // by current SessionID
	byKey        map[string]*rtSession // by SessionKey
	activeNative map[string]string     // "<agent>:<native_id>" -> sessionKey (Rule 3 mutex)
	tokens       map[string]*rtSession // session token -> session
	interactions map[string]*pendingInteraction
	closedIx     map[string]time.Time    // recently closed interaction IDs
	sent         map[string]sentEntry    // client_msg_id -> cached outcome (Rule 6)
	watched      map[string]bool         // sessionID -> WatchLive on
	versions     map[runtime.Kind]string // probed versions for AgentInfo
	setup        *pb.SetupCheck
	shuttingDown bool

	reaperCancel context.CancelFunc
	reaperDone   chan struct{}
	wg           sync.WaitGroup
}

// New constructs a headless runtime Environment. Call Start to recover
// surviving holders and start the idle-release reaper.
func New(cfg Config) (*Env, error) {
	id := cfg.EnvID
	if id == "" {
		id = DefaultEnvID
	}
	if id == "native" {
		return nil, errors.New(`runtimeenv: env_id must not be "native"`)
	}
	name := cfg.Name
	if name == "" {
		name = "Runtime"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}
	if cfg.IdleCheckInterval <= 0 {
		cfg.IdleCheckInterval = defaultIdleCheckInterval
	}
	if cfg.LiveTailInterval <= 0 {
		cfg.LiveTailInterval = defaultLiveTailInterval
	}
	if cfg.Holders == nil {
		cfg.Holders = StubHolderManager{}
	}
	stateDir := cfg.StateDir
	if stateDir == "" && cfg.HomeDir != "" {
		stateDir = filepath.Join(cfg.HomeDir, "runtime")
	}

	adapters := make(map[runtime.Kind]runtime.Adapter, len(cfg.Adapters))
	for _, ad := range cfg.Adapters {
		if ad != nil {
			adapters[ad.Kind()] = ad
		}
	}
	launchers := cfg.Launchers
	if len(launchers) == 0 {
		launchers = DefaultLaunchers()
	} else {
		cp := make([]runtime.LauncherConfig, len(launchers))
		for i, l := range launchers {
			cp[i] = cloneLauncher(l)
		}
		launchers = cp
	}

	host := NewDaemonHost(HostOptions{
		EnvID:      id,
		HomeDir:    cfg.HomeDir,
		SocketPath: cfg.SocketPath,
		StateDir:   stateDir,
		Holders:    cfg.Holders,
		Files:      cfg.Files,
		Now:        cfg.Now,
		Environ:    cfg.Environ,
		LookPath:   cfg.LookPath,
	})

	resolveWS := cfg.ResolveWorkspace
	if resolveWS == nil {
		resolveWS = defaultResolveWorkspace
	}

	return &Env{
		id:                id,
		name:              name,
		stateDir:          stateDir,
		holders:           cfg.Holders,
		host:              host,
		files:             cfg.Files,
		policy:            cfg.Policy,
		idleTimeout:       cfg.IdleTimeout,
		idleCheckInterval: cfg.IdleCheckInterval,
		liveTailInterval:  cfg.LiveTailInterval,
		listChanges:       cfg.ListChanges,
		listFiles:         cfg.ListFiles,
		resolveWorkspace:  resolveWS,
		teamGuide:         cfg.TeamGuide,
		now:               cfg.Now,
		log:               cfg.Log.With("env", id),
		adapters:          adapters,
		launchers:         launchers,
		sessions:          map[string]*rtSession{},
		byKey:             map[string]*rtSession{},
		activeNative:      map[string]string{},
		tokens:            map[string]*rtSession{},
		interactions:      map[string]*pendingInteraction{},
		closedIx:          map[string]time.Time{},
		sent:              map[string]sentEntry{},
		watched:           map[string]bool{},
		versions:          map[runtime.Kind]string{},
	}, nil
}

// Host returns the runtime.Host backing this environment.
func (e *Env) Host() *DaemonHost { return e.host }

// ID returns this environment's ID ("runtime" by default, never "native").
func (e *Env) ID() string { return e.id }

// Capabilities returns the DaemonHello capabilities for this environment.
func (e *Env) Capabilities() []string { return []string{protocol.CapRuntime} }

// Info describes the headless runtime environment for DaemonHello / EnvUpdate.
func (e *Env) Info() *pb.EnvInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := &pb.EnvInfo{
		EnvId:    e.id,
		Name:     e.name,
		Os:       goruntime.GOOS,
		Arch:     goruntime.GOARCH,
		Status:   pb.EnvStatus_ENV_STATUS_ONLINE,
		HostKind: "runtime",
		Caps:     slices.Clone(runtimeEnvCaps),
		Setup:    e.setup,
	}
	for kind, ad := range e.adapters {
		caps := ad.Caps()
		info.Agents = append(info.Agents, &pb.AgentInfo{
			Kind:    string(kind),
			Version: e.versions[kind],
			Actions: protocol.CapsToActions(caps),
			Caps:    protocol.CapsToProto(caps),
		})
	}
	slices.SortFunc(info.Agents, func(a, b *pb.AgentInfo) int { return strings.Compare(a.Kind, b.Kind) })
	info.Launchers = e.launcherListLocked().GetLaunchers()
	return info
}

// SetSetup updates EnvInfo.setup and pushes an EnvUpdate if attached.
func (e *Env) SetSetup(ctx context.Context, sc *pb.SetupCheck) {
	e.mu.Lock()
	e.setup = sc
	up := e.uplink
	e.mu.Unlock()
	if up != nil {
		_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: e.Info()}}})
	}
}

// ProbeAgents runs passive Adapter.Probe across configured launchers, updates
// cached AgentInfo versions, and returns the summaries.
func (e *Env) ProbeAgents(ctx context.Context) []AgentProbeSummary {
	adapters := make([]runtime.Adapter, 0, len(e.adapters))
	for _, ad := range e.adapters {
		adapters = append(adapters, ad)
	}
	res := ProbeAll(ctx, e.host, adapters, e.launchers)
	e.mu.Lock()
	for _, p := range res {
		if p.Result.Version != "" {
			e.versions[p.Launcher.Agent] = p.Result.Version
		}
	}
	e.mu.Unlock()
	return res
}

// OwnsInteraction reports whether id belongs to a pending or recently closed
// interaction owned by this environment.
func (e *Env) OwnsInteraction(id string) bool {
	if id == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.interactions[id]; ok {
		return true
	}
	if at, ok := e.closedIx[id]; ok && e.now().Sub(at) <= closedIxKeep {
		return true
	}
	return false
}

// ResolveCaller authenticates a per-session BONFIRE_SESSION_TOKEN presented by
// `bonfire team` on the local daemon socket, returning the owning (envID,
// sessionID). Unrecognized tokens always fail; BONFIRE_SESSION_ID alone is
// never trusted without a matching token.
func (e *Env) ResolveCaller(token string) (envID, sessionID string, ok bool) {
	if token == "" {
		return "", "", false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for tok, s := range e.tokens {
		if subtle.ConstantTimeCompare([]byte(tok), []byte(token)) == 1 && !s.closed {
			return e.id, s.id, true
		}
	}
	return "", "", false
}

// Start loads persisted sessions, reattaches surviving live holders,
// auto-imports completed_unacked spools (H5), restores sleeping sessions, and
// launches the idle-release reaper (R7).
func (e *Env) Start(ctx context.Context) error {
	records, err := loadSessionRecords(e.stateDir)
	if err != nil {
		return fmt.Errorf("runtimeenv: load sessions: %w", err)
	}
	byHolder := map[string]*SessionRecord{}
	byKey := map[string]*SessionRecord{}
	for _, rec := range records {
		if rec.State.HolderID != "" {
			byHolder[rec.State.HolderID] = rec
		}
		if rec.SessionKey != "" {
			byKey[rec.SessionKey] = rec
		}
	}

	surviving, err := e.holders.Scan(ctx)
	if err != nil {
		e.log.Warn("holder scan failed", "err", err)
	}
	matchedKeys := map[string]bool{}

	for _, h := range surviving {
		rec := byHolder[h.HolderID]
		if rec == nil && h.SessionKey != "" {
			rec = byKey[h.SessionKey]
		}
		if rec == nil {
			e.log.Warn("found untracked holder; skipping", "holder", h.HolderID, "session_key", h.SessionKey)
			continue
		}
		matchedKeys[rec.SessionKey] = true
		ad := e.adapters[rec.State.Ref.Agent]
		if ad == nil {
			e.log.Warn("no adapter for surviving session", "agent", rec.State.Ref.Agent, "session", rec.SessionID)
			continue
		}
		if h.Alive {
			if err := e.attachLiveHolder(ctx, ad, rec, h); err != nil {
				e.log.Warn("attach to surviving holder failed", "holder", h.HolderID, "session", rec.SessionID, "err", err)
			}
		} else if h.CompletedUnacked {
			if err := e.importCompletedSpool(ctx, ad, rec, h); err != nil {
				e.log.Warn("import completed_unacked spool failed", "holder", h.HolderID, "session", rec.SessionID, "err", err)
			}
		}
	}

	// Restore sleeping sessions (R7) and previously imported completed_unacked
	// sessions whose buffered items are still waiting for hub Attach (H5).
	for _, rec := range records {
		if matchedKeys[rec.SessionKey] {
			continue
		}
		if rec.Sleeping && !rec.Closed {
			ad := e.adapters[rec.State.Ref.Agent]
			if ad == nil {
				continue
			}
			s := e.sessionFromRecord(ad, rec)
			s.sleeping = true
			s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
			e.mu.Lock()
			e.sessions[s.id] = s
			e.byKey[s.key] = s
			if s.token != "" {
				e.tokens[s.token] = s
			}
			e.mu.Unlock()
		} else if rec.Closed && len(rec.BufferedItems) > 0 {
			ad := e.adapters[rec.State.Ref.Agent]
			s := e.sessionFromRecord(ad, rec)
			s.closed = true
			s.importing = true
			e.mu.Lock()
			e.sessions[s.id] = s
			e.byKey[s.key] = s
			e.mu.Unlock()
		} else if !rec.Closed {
			// Holder vanished (e.g. machine reboot); clean up stale record.
			_ = removeSessionRecord(e.stateDir, rec.SessionKey)
		}
	}

	rctx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.reaperCancel = cancel
	e.reaperDone = make(chan struct{})
	e.mu.Unlock()
	go e.runIdleReaper(rctx)
	return nil
}

func (e *Env) sessionFromRecord(ad runtime.Adapter, rec *SessionRecord) *rtSession {
	sid := rec.SessionID
	if sid == "" {
		sid = rec.State.Ref.SessionID()
	}
	wsName := rec.WorkspaceName
	if wsName == "" && rec.State.Cwd != "" {
		wsName = filepath.Base(rec.State.Cwd)
	}
	hist := rec.State.HistoryID
	if hist == "" {
		hist = rec.SessionKey
	}
	return &rtSession{
		key:            rec.SessionKey,
		id:             sid,
		ref:            rec.State.Ref,
		adapter:        ad,
		launcher:       cloneLauncher(rec.State.Launcher),
		cwd:            rec.State.Cwd,
		workspaceName:  wsName,
		repo:           rec.Repo,
		title:          rec.Title,
		options:        rec.State.Options,
		caps:           ad.Caps(),
		historyID:      hist,
		token:          rec.SessionToken,
		role:           pb.SessionRole(rec.Role),
		parentSession:  rec.ParentSessionID,
		pendingPrompt:  rec.PendingPrompt,
		createdAt:      rec.CreatedAt,
		updatedAt:      rec.UpdatedAt,
		lastActivityAt: rec.LastActivityAt,
		hostStatus:     pb.HostStatus_HOST_STATUS_IDLE,
		turnActive:     rec.State.ActiveTurnID != "",
		activeTurnID:   rec.State.ActiveTurnID,
		sleeping:       rec.Sleeping,
		holderID:       rec.State.HolderID,
		itemCursor:     rec.ItemCursor,
		items:          slices.Clone(rec.BufferedItems),
		bgTasks:        map[string]runtime.BackgroundTask{},
	}
}

func (e *Env) attachLiveHolder(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) error {
	rawTr, err := e.holders.Connect(ctx, h.HolderID, rec.State.LastSeq)
	if err != nil {
		return err
	}
	// Wrap with minSeq = rec.State.LastSeq so any replayed frame <= LastSeq is
	// guaranteed discarded before reaching the adapter (H4).
	dt := newDurableTransport(rawTr, rec.State.LastSeq)
	runner, err := ad.Attach(ctx, e.host, dt, rec.State)
	if err != nil {
		_ = dt.Detach()
		return err
	}
	s := e.sessionFromRecord(ad, rec)
	s.runner = runner
	s.transport = dt
	s.holderID = runner.HolderID()
	if s.holderID == "" {
		s.holderID = h.HolderID
	}
	s.caps = runner.Caps()
	if ref := runner.Ref(); ref.NativeID != "" {
		s.ref = ref
		s.id = ref.SessionID()
	}
	if s.turnActive {
		s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
	} else {
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
	}
	s.sleeping = false
	s.loopDone = make(chan struct{})

	e.mu.Lock()
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	if s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) {
		e.activeNative[s.ref.SessionID()] = s.key
	}
	if s.token != "" {
		e.tokens[s.token] = s
	}
	e.mu.Unlock()

	e.wg.Add(1)
	go e.consumeEvents(s, runner, dt)
	return nil
}

// importCompletedSpool drains unacknowledged frames from an exited holder's
// spool (H5) so finished turns are preserved for the hub.
func (e *Env) importCompletedSpool(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) error {
	rawTr, err := e.holders.Connect(ctx, h.HolderID, rec.State.LastSeq)
	if err != nil {
		return e.fallbackImportHistory(ctx, ad, rec)
	}
	dt := newDurableTransport(rawTr, rec.State.LastSeq)
	runner, err := ad.Attach(ctx, e.host, dt, rec.State)
	if err != nil {
		_ = dt.Detach()
		return e.fallbackImportHistory(ctx, ad, rec)
	}

	s := e.sessionFromRecord(ad, rec)
	s.runner = runner
	s.transport = dt
	s.holderID = h.HolderID
	s.caps = runner.Caps()
	s.sleeping = false
	s.importing = true

	e.mu.Lock()
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	e.mu.Unlock()

	// Drain synchronously so all recovered items are buffered before returning.
	for ev := range runner.Events() {
		e.handleEvent(ctx, s, runner, dt, ev)
	}
	st := runner.State()
	lastSeq := max(st.LastSeq, dt.SeenSeq())
	st.LastSeq = lastSeq
	e.mu.Lock()
	s.closed = true
	s.runner = nil
	s.transport = nil
	hasBuffered := len(s.items) > 0
	e.mu.Unlock()
	if hasBuffered {
		e.persistSessionState(s, st)
	} else {
		e.mu.Lock()
		e.removeSessionLocked(s)
		e.mu.Unlock()
		_ = removeSessionRecord(e.stateDir, s.key)
	}
	_ = dt.CommitAck(lastSeq)
	return nil
}

func (e *Env) fallbackImportHistory(ctx context.Context, ad runtime.Adapter, rec *SessionRecord) error {
	if !ad.Caps().ReadNativeHistory || rec.State.Ref.NativeID == "" {
		return nil
	}
	batch, err := ad.ReadHistory(ctx, e.host, rec.State.Ref, rec.State.HistoryID, "")
	if err != nil || batch == nil || len(batch.Events) == 0 {
		return err
	}
	s := e.sessionFromRecord(ad, rec)
	s.closed = true
	s.importing = true
	e.mu.Lock()
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	e.mu.Unlock()
	for _, ev := range batch.Events {
		e.handleEvent(ctx, s, nil, nil, ev)
	}
	e.persistSessionState(s, rec.State)
	return nil
}

// Shutdown detaches from all live holders cleanly without closing stdin or
// killing any running agent processes (Rule 5 / H4). Persists every session's
// RunnerState before detaching.
func (e *Env) Shutdown(ctx context.Context) {
	e.mu.Lock()
	e.shuttingDown = true
	cancel := e.reaperCancel
	reaperDone := e.reaperDone
	type livePair struct {
		s  *rtSession
		r  runtime.Runner
		dt *durableTransport
	}
	var pairs []livePair
	for _, s := range e.byKey {
		if s.runner != nil && s.transport != nil {
			pairs = append(pairs, livePair{s: s, r: s.runner, dt: s.transport})
		}
	}
	e.mu.Unlock()

	if cancel != nil {
		cancel()
		if reaperDone != nil {
			<-reaperDone
		}
	}

	for _, p := range pairs {
		st := p.r.State()
		e.persistSessionState(p.s, st)
		// Detach ONLY: never CloseStdin or Close on daemon shutdown/update!
		_ = p.dt.Detach()
	}

	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Attach connects this environment to the hub uplink, syncing buffered items
// from the hub's cursors before reporting live/sleeping sessions and open cards.
func (e *Env) Attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) error {
	byID := map[string]*pb.ItemCursor{}
	for _, c := range cursors {
		if c.GetEnvId() == e.id || c.GetEnvId() == "" {
			byID[c.GetSessionId()] = c
		}
	}

	e.mu.Lock()
	e.uplink = up
	e.reported = nil
	var replayReports []*pb.Envelope
	var openCards []*pb.Envelope
	var importedDone []*rtSession
	for _, s := range e.sessions {
		var hubCur uint64
		if c := byID[s.id]; c != nil && (c.GetHistory() == "" || c.GetHistory() == s.historyID) {
			hubCur = parseCursor(c.GetCursor())
		}
		s.hubCursor = hubCur
		if rep := e.buildReplayReportLocked(s, hubCur); rep != nil {
			replayReports = append(replayReports, rep)
		}
		if s.closed && s.importing {
			importedDone = append(importedDone, s)
		}
	}
	for _, ix := range e.interactions {
		if ix.state != ixClosed && ix.proto != nil {
			openCards = append(openCards, &pb.Envelope{
				Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
					EnvId:       e.id,
					Interaction: proto.Clone(ix.proto).(*pb.Interaction),
				}},
			})
		}
	}
	sessionsRep := e.sessionsReportLocked()
	e.mu.Unlock()

	if err := up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: e.Info()}}}); err != nil {
		return err
	}
	// Always deliver ItemsReports BEFORE SessionsReport so hub folds turns first.
	for _, rep := range replayReports {
		if err := up.Notify(ctx, rep); err != nil {
			return err
		}
	}
	// Completed_unacked imports have now been delivered to hub; clean them up.
	if len(importedDone) > 0 {
		e.mu.Lock()
		for _, s := range importedDone {
			e.removeSessionLocked(s)
		}
		e.mu.Unlock()
		for _, s := range importedDone {
			_ = removeSessionRecord(e.stateDir, s.key)
		}
	}
	if sessionsRep != nil {
		if err := up.Notify(ctx, sessionsRep); err != nil {
			return err
		}
	}
	for _, card := range openCards {
		if err := up.Notify(ctx, card); err != nil {
			return err
		}
	}
	return nil
}

// Detach stops reporting to the hub.
func (e *Env) Detach(_ context.Context) {
	e.mu.Lock()
	e.uplink = nil
	e.reported = nil
	clear(e.watched)
	e.mu.Unlock()
}

func (e *Env) buildReplayReportLocked(s *rtSession, afterCursor uint64) *pb.Envelope {
	if len(s.items) == 0 || afterCursor >= s.itemCursor {
		return nil
	}
	var items []*pb.Item
	var lastCur uint64
	for _, bi := range s.items {
		if bi.Cursor <= afterCursor {
			continue
		}
		it, err := decodeBufferedItem(bi)
		if err != nil {
			continue
		}
		items = append(items, it)
		lastCur = bi.Cursor
	}
	if len(items) == 0 {
		return nil
	}
	return &pb.Envelope{
		Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId:      e.id,
			SessionId:  s.id,
			History:    s.historyID,
			PrevCursor: formatCursor(afterCursor),
			Cursor:     formatCursor(lastCur),
			Items:      items,
		}},
	}
}

// HandleEvent processes hub -> daemon events (ItemsAck, WatchLive).
func (e *Env) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ev == nil {
		return
	}
	if ack := ev.GetItemsAck(); ack != nil {
		e.handleItemsAck(ctx, ack)
		return
	}
	if w := ev.GetWatchLive(); w != nil {
		sid := w.GetSession().GetSessionId()
		if sid == "" {
			return
		}
		e.mu.Lock()
		if w.GetOn() {
			e.watched[sid] = true
		} else {
			delete(e.watched, sid)
		}
		e.mu.Unlock()
	}
}

func (e *Env) handleItemsAck(ctx context.Context, ack *pb.ItemsAck) {
	sid := ack.GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	up := e.uplink
	if s == nil {
		e.mu.Unlock()
		return
	}
	cur := parseCursor(ack.GetCursor())
	s.hubCursor = cur
	if !ack.GetResync() || up == nil {
		e.mu.Unlock()
		return
	}
	rep := e.buildReplayReportLocked(s, cur)
	e.mu.Unlock()
	if rep != nil {
		_ = up.Notify(ctx, rep)
	}
}

// HandleRequest dispatches hub -> daemon requests for the runtime environment.
func (e *Env) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req == nil {
		return nil, protocol.Errorf(protocol.CodeInvalid, "empty request")
	}
	switch b := req.Body.(type) {
	case *pb.Envelope_StartSession:
		sum, err := e.startSession(ctx, b.StartSession)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: sum}}, err)
	case *pb.Envelope_SendMessage:
		res, err := e.sendMessage(ctx, b.SendMessage)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: res}}, err)
	case *pb.Envelope_ResolveInteraction:
		return nil, e.resolveInteraction(ctx, b.ResolveInteraction)
	case *pb.Envelope_Interrupt:
		return nil, e.interrupt(ctx, b.Interrupt)
	case *pb.Envelope_QueueAction:
		res, err := e.queueAction(ctx, b.QueueAction)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_QueueActionResult{QueueActionResult: res}}, err)
	case *pb.Envelope_SetSessionOptions:
		return nil, e.setSessionOptions(ctx, b.SetSessionOptions)
	case *pb.Envelope_Compact:
		return nil, e.compact(ctx, b.Compact)
	case *pb.Envelope_Rewind:
		res, err := e.rewind(ctx, b.Rewind)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_Rewound{Rewound: res}}, err)
	case *pb.Envelope_StopBackgroundTask:
		return nil, e.stopBackgroundTask(ctx, b.StopBackgroundTask)
	case *pb.Envelope_EndSession:
		return nil, e.endSession(ctx, b.EndSession)
	case *pb.Envelope_ListLaunchers:
		e.mu.Lock()
		ll := e.launcherListLocked()
		e.mu.Unlock()
		return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: ll}}, nil
	case *pb.Envelope_ListModels:
		ml, err := e.listModels(ctx, b.ListModels)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_ModelList{ModelList: ml}}, err)
	case *pb.Envelope_ListCommands:
		cl, err := e.listCommands(ctx, b.ListCommands)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_CommandList{CommandList: cl}}, err)
	case *pb.Envelope_ListChanges:
		cl, err := e.handleListChanges(ctx, b.ListChanges)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_ChangeList{ChangeList: cl}}, err)
	case *pb.Envelope_ListFiles:
		fl, err := e.handleListFiles(ctx, b.ListFiles)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_FileList{FileList: fl}}, err)
	case *pb.Envelope_PutFile:
		if e.files == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "files are not configured")
		}
		have, err := e.files.Put(b.PutFile)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_FileState{FileState: &pb.FileState{Have: have}}}, err)
	case *pb.Envelope_ReadBlob:
		if e.files == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "files are not configured")
		}
		p, err := e.files.Read(b.ReadBlob)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_BlobPart{BlobPart: p}}, err)
	case *pb.Envelope_FetchFile:
		att, err := e.fetchFile(b.FetchFile)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_Attachment{Attachment: att}}, err)
	case *pb.Envelope_SourceItemsRequest:
		page, err := e.sourceItems(ctx, b.SourceItemsRequest)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_SourceItemsPage{SourceItemsPage: page}}, err)
	case *pb.Envelope_SourceItemFull:
		it, err := e.sourceItemFull(b.SourceItemFull)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_Item{Item: it}}, err)

	// 800-range headless runtime requests.
	case *pb.Envelope_ForkSession:
		sum, err := e.forkSession(ctx, b.ForkSession)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: sum}}, err)
	case *pb.Envelope_ListImportableSessions:
		list, err := e.listImportableSessions(ctx, b.ListImportableSessions)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_ImportableSessionList{ImportableSessionList: list}}, err)
	case *pb.Envelope_SideQuestion:
		reply, err := e.sideQuestion(ctx, b.SideQuestion)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_SideQuestionReply{SideQuestionReply: reply}}, err)
	case *pb.Envelope_ReleaseSession:
		if err := e.releaseSession(ctx, b.ReleaseSession); err != nil {
			return nil, err
		}
		return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil

	// Explicitly unsupported terminal/screen operations in headless runtime.
	case *pb.Envelope_TerminalOpen, *pb.Envelope_SendKeys, *pb.Envelope_ReadScreen, *pb.Envelope_FocusSession:
		return nil, protocol.Errorf(protocol.CodeUnsupported, "headless runtime environment has no terminal")
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
}

func wrapEnv(env *pb.Envelope, err error) (*pb.Envelope, error) {
	if err != nil {
		return nil, err
	}
	return env, nil
}

func (e *Env) launcherListLocked() *pb.LauncherList {
	out := &pb.LauncherList{TakesFiles: e.files != nil}
	for _, l := range e.launchers {
		if e.adapters[l.Agent] != nil {
			out.Launchers = append(out.Launchers, &pb.Launcher{
				Name:        l.Name,
				Agent:       string(l.Agent),
				Description: l.Description,
			})
		}
	}
	return out
}

func (e *Env) findLauncher(name string, resumeID string, role pb.SessionRole) (runtime.LauncherConfig, bool) {
	for _, l := range e.launchers {
		if l.Name == name && name != "" {
			return cloneLauncher(l), true
		}
	}
	if name == "" && resumeID != "" {
		if prefix, _, ok := strings.Cut(resumeID, ":"); ok {
			for _, l := range e.launchers {
				if string(l.Agent) == prefix {
					return cloneLauncher(l), true
				}
			}
		}
	}
	if name == "" && role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		for _, l := range e.launchers {
			if l.Agent == runtime.KindClaude && e.adapters[l.Agent] != nil {
				return cloneLauncher(l), true
			}
		}
		for _, l := range e.launchers {
			if e.adapters[l.Agent] != nil {
				return cloneLauncher(l), true
			}
		}
	}
	return runtime.LauncherConfig{}, false
}

// startSession opens a new or resumed runtime session with native_id mutex
// enforcement (Rule 3), attachment adoption, and optional initial prompt.
func (e *Env) startSession(ctx context.Context, m *pb.StartSession) (*pb.SessionSummary, error) {
	if e.policy.DisableStartSession {
		return nil, protocol.Errorf(protocol.CodeForbidden, "starting sessions is disabled on this machine")
	}
	l, ok := e.findLauncher(m.GetLauncher(), m.GetResumeAgentSessionId(), m.GetRole())
	if !ok {
		return nil, protocol.Errorf(protocol.CodeInvalid, "no launcher %q on this machine", m.GetLauncher())
	}
	ad := e.adapters[l.Agent]
	if ad == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "agent %q is not registered", l.Agent)
	}
	cwd := filepath.Clean(m.GetCwd())
	if !filepath.IsAbs(cwd) || !e.policy.DirAllowed(cwd) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "directory %s is not allowed", cwd)
	}
	for _, opt := range []string{m.GetModel(), m.GetEffort(), m.GetPermissionMode(), m.GetSandboxMode()} {
		if !validOptionToken(opt) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "bad option %q", opt)
		}
	}
	for _, at := range m.GetAttachments() {
		if !protocol.ValidBlobID(at.GetBlobId()) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "bad file id")
		}
	}

	resumeNative := m.GetResumeAgentSessionId()
	if prefix, rest, cut := strings.Cut(resumeNative, ":"); cut && prefix == string(l.Agent) {
		resumeNative = rest
	}
	if resumeNative != "" && !ad.Caps().Resume {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "agent %s does not support resume", l.Agent)
	}

	permMode, sandboxMode := splitLegacyPermissionMode(m.GetPermissionMode(), m.GetSandboxMode())
	opts := runtime.SessionOptions{
		Model:          m.GetModel(),
		Effort:         m.GetEffort(),
		PermissionMode: permMode,
		SandboxMode:    sandboxMode,
	}

	// Rule 3: enforce single-writer mutual exclusion on native session ID.
	if resumeNative != "" {
		canonical := runtime.SessionRef{Agent: l.Agent, NativeID: resumeNative}.SessionID()
		e.mu.Lock()
		if existing := e.sessions[canonical]; existing != nil && existing.sleeping {
			// Wake our own sleeping session cleanly.
			e.mu.Unlock()
			existing.sendMu.Lock()
			defer existing.sendMu.Unlock()
			if err := e.wakeSessionLocked(ctx, existing, opts); err != nil {
				return nil, mapRuntimeError(err)
			}
			return e.sessionSummary(existing), nil
		}
		if _, inUse := e.activeNative[canonical]; inUse {
			e.mu.Unlock()
			return nil, mapRuntimeError(runtime.ErrSessionInUse)
		}
		// Reserve the native session ID while Open is in flight to block races.
		key := "s_" + randomHex(12)
		e.activeNative[canonical] = key
		e.mu.Unlock()

		s, err := e.openNewSession(ctx, ad, l, key, cwd, resumeNative, nil, opts, m)
		if err != nil {
			e.mu.Lock()
			if e.activeNative[canonical] == key {
				delete(e.activeNative, canonical)
			}
			e.mu.Unlock()
			return nil, err
		}
		return e.sessionSummary(s), nil
	}

	key := "s_" + randomHex(12)
	s, err := e.openNewSession(ctx, ad, l, key, cwd, "", nil, opts, m)
	if err != nil {
		return nil, err
	}
	return e.sessionSummary(s), nil
}

func (e *Env) openNewSession(
	ctx context.Context,
	ad runtime.Adapter,
	l runtime.LauncherConfig,
	sessionKey string,
	cwd string,
	resumeNativeID string,
	forkFrom *runtime.TurnRef,
	opts runtime.SessionOptions,
	m *pb.StartSession,
) (*rtSession, error) {
	provisionalID := string(l.Agent) + ":pending-" + randomHex(8)
	initialID := provisionalID
	if resumeNativeID != "" {
		initialID = runtime.SessionRef{Agent: l.Agent, NativeID: resumeNativeID}.SessionID()
	}
	token := randomHex(16)
	guide := ""
	if e.teamGuide != nil && m != nil && m.GetRole() != pb.SessionRole_SESSION_ROLE_UNSPECIFIED && resumeNativeID == "" {
		guide = e.teamGuide(m.GetRole())
	}

	var extraDirs []string
	if e.files != nil {
		if dir := e.files.InboxDir(initialID); dir != "" {
			extraDirs = append(extraDirs, dir)
		}
	}

	var capturedDT *durableTransport
	var capturedHolderID string
	e.host.setSpawnContext(sessionKey, spawnSessionContext{
		sessionID: initialID,
		token:     token,
		onSpawned: func(res runtime.SpawnResult, dt *durableTransport) {
			capturedDT = dt
			capturedHolderID = res.HolderID
		},
	})
	defer e.host.clearSpawnContext(sessionKey)

	req := runtime.OpenReq{
		SessionKey:             sessionKey,
		Launcher:               l,
		Cwd:                    cwd,
		ResumeNativeID:         resumeNativeID,
		ForkFrom:               forkFrom,
		Options:                opts,
		AppendSystemPrompt:     guide,
		ExtraReadDirs:          extraDirs,
		AllowBypassPermissions: opts.PermissionMode == "bypassPermissions",
	}
	runner, err := ad.Open(ctx, e.host, req)
	if err != nil {
		return nil, mapRuntimeError(err)
	}

	now := e.now()
	ref := runner.Ref()
	if ref.Agent == "" {
		ref.Agent = l.Agent
	}
	sid := ref.SessionID()
	if sid == "" {
		sid = initialID
		ref.NativeID = strings.TrimPrefix(sid, string(l.Agent)+":")
	}

	// Rule 3: double-check returned native ID isn't colliding with another active session.
	if !isProvisionalID(ref.NativeID) {
		e.mu.Lock()
		owner, taken := e.activeNative[sid]
		if taken && owner != sessionKey {
			e.mu.Unlock()
			_ = runner.Close(ctx, true)
			return nil, mapRuntimeError(runtime.ErrSessionInUse)
		}
		e.activeNative[sid] = sessionKey
		e.mu.Unlock()
	}

	wsName, repo := e.resolveWorkspace(ctx, cwd)
	if m != nil && m.GetWorkspace() != "" {
		wsName = m.GetWorkspace()
	}
	if wsName == "" {
		wsName = filepath.Base(cwd)
	}

	holderID := runner.HolderID()
	if holderID == "" {
		holderID = capturedHolderID
	}
	st := runner.State()
	histID := st.HistoryID
	if histID == "" {
		histID = sessionKey
	}
	caps := runner.Caps()
	pendingPrompt := ""
	if guide != "" && !caps.AppendSystemPrompt {
		pendingPrompt = guide
	}
	title := ""
	if m != nil && m.GetTaskTitle() != "" {
		title = m.GetTaskTitle()
	}
	role := pb.SessionRole_SESSION_ROLE_UNSPECIFIED
	parent := ""
	if m != nil {
		role = m.GetRole()
		parent = m.GetParentPaneId()
	}

	s := &rtSession{
		key:            sessionKey,
		id:             sid,
		ref:            ref,
		adapter:        ad,
		launcher:       l,
		cwd:            cwd,
		workspaceName:  wsName,
		repo:           repo,
		title:          title,
		options:        opts,
		caps:           caps,
		historyID:      histID,
		token:          token,
		role:           role,
		parentSession:  parent,
		pendingPrompt:  pendingPrompt,
		createdAt:      now,
		updatedAt:      now,
		lastActivityAt: now,
		hostStatus:     pb.HostStatus_HOST_STATUS_IDLE,
		runner:         runner,
		transport:      capturedDT,
		holderID:       holderID,
		bgTasks:        map[string]runtime.BackgroundTask{},
		loopDone:       make(chan struct{}),
	}

	e.mu.Lock()
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	e.tokens[s.token] = s
	e.mu.Unlock()

	// H4: persist initial RunnerState atomically BEFORE acknowledging handshake frames.
	if st.HolderID == "" {
		st.HolderID = holderID
	}
	if st.Ref.NativeID == "" {
		st.Ref = ref
	}
	if st.Cwd == "" {
		st.Cwd = cwd
	}
	if st.HistoryID == "" {
		st.HistoryID = histID
	}
	if st.Launcher.Name == "" {
		st.Launcher = l
	}
	e.persistSessionState(s, st)
	if capturedDT != nil && st.LastSeq > 0 {
		_ = capturedDT.CommitAck(st.LastSeq)
	}

	e.wg.Add(1)
	go e.consumeEvents(s, runner, capturedDT)

	e.reportSessions(ctx)

	// Send optional initial prompt + adopted attachments.
	if m != nil && (strings.TrimSpace(m.GetPrompt()) != "" || len(m.GetAttachments()) > 0) {
		if e.files != nil && len(m.GetAttachments()) > 0 {
			e.files.Adopt(s.id, m.GetAttachments())
		}
		_, err := e.sendMessage(ctx, &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: e.id, SessionId: s.id},
			Text:        m.GetPrompt(),
			Attachments: m.GetAttachments(),
			ClientMsgId: "first-" + s.id,
		})
		if err != nil {
			e.log.Warn("initial prompt failed", "session", s.id, "err", err)
		}
	}
	return s, nil
}

// wakeSessionLocked resumes a sleeping session transparently (R7).
// Caller must hold s.sendMu.
func (e *Env) wakeSessionLocked(ctx context.Context, s *rtSession, overrideOpts runtime.SessionOptions) error {
	e.mu.Lock()
	if !s.sleeping && s.runner != nil {
		e.mu.Unlock()
		return nil
	}
	canonical := s.ref.SessionID()
	if owner, inUse := e.activeNative[canonical]; inUse && owner != s.key {
		e.mu.Unlock()
		return runtime.ErrSessionInUse
	}
	e.activeNative[canonical] = s.key
	opts := s.options
	if overrideOpts.Model != "" {
		opts.Model = overrideOpts.Model
	}
	if overrideOpts.Effort != "" {
		opts.Effort = overrideOpts.Effort
	}
	if overrideOpts.PermissionMode != "" {
		opts.PermissionMode = overrideOpts.PermissionMode
	}
	if overrideOpts.SandboxMode != "" {
		opts.SandboxMode = overrideOpts.SandboxMode
	}
	if overrideOpts.ServiceTier != "" {
		opts.ServiceTier = overrideOpts.ServiceTier
	}
	ad := s.adapter
	l := s.launcher
	cwd := s.cwd
	key := s.key
	sid := s.id
	tok := s.token
	if tok == "" {
		tok = randomHex(16)
		s.token = tok
		e.tokens[tok] = s
	}
	e.mu.Unlock()

	var extraDirs []string
	if e.files != nil {
		if dir := e.files.InboxDir(sid); dir != "" {
			extraDirs = append(extraDirs, dir)
		}
	}

	var capturedDT *durableTransport
	var capturedHolderID string
	e.host.setSpawnContext(key, spawnSessionContext{
		sessionID: sid,
		token:     tok,
		onSpawned: func(res runtime.SpawnResult, dt *durableTransport) {
			capturedDT = dt
			capturedHolderID = res.HolderID
		},
	})
	defer e.host.clearSpawnContext(key)

	runner, err := ad.Open(ctx, e.host, runtime.OpenReq{
		SessionKey:             key,
		Launcher:               l,
		Cwd:                    cwd,
		ResumeNativeID:         s.ref.NativeID,
		Options:                opts,
		ExtraReadDirs:          extraDirs,
		AllowBypassPermissions: opts.PermissionMode == "bypassPermissions",
	})
	if err != nil {
		e.mu.Lock()
		if e.activeNative[canonical] == key {
			delete(e.activeNative, canonical)
		}
		e.mu.Unlock()
		return err
	}

	holderID := runner.HolderID()
	if holderID == "" {
		holderID = capturedHolderID
	}
	st := runner.State()
	now := e.now()

	e.mu.Lock()
	s.runner = runner
	s.transport = capturedDT
	s.holderID = holderID
	s.caps = runner.Caps()
	s.options = opts
	s.sleeping = false
	s.releasingIdle = false
	s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
	s.updatedAt = now
	s.lastActivityAt = now
	s.loopDone = make(chan struct{})
	e.mu.Unlock()

	e.persistSessionState(s, st)
	if capturedDT != nil && st.LastSeq > 0 {
		_ = capturedDT.CommitAck(st.LastSeq)
	}

	e.wg.Add(1)
	go e.consumeEvents(s, runner, capturedDT)
	e.reportSessions(ctx)
	return nil
}

// sendMessage sends a user prompt to a live or sleeping session, honoring
// Rule 2 (Caps honesty), Rule 6 (10m client_msg_id idempotency, never caching
// unwritten refusals), and R7 (transparent auto-resume from sleeping).
func (e *Env) sendMessage(ctx context.Context, m *pb.SendMessage) (*pb.SendResult, error) {
	if e.policy.DisableSend {
		return nil, protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	if strings.TrimSpace(m.GetText()) == "" && len(m.GetAttachments()) == 0 {
		return nil, protocol.Errorf(protocol.CodeInvalid, "empty message")
	}
	if len(m.GetImages()) > 0 {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "send images as attachments")
	}

	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}

	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	// Rule 6: check 10-minute idempotency table.
	msgID := m.GetClientMsgId()
	if msgID != "" {
		if prev, ok := e.lookupSent(msgID); ok {
			return prev.result, prev.err
		}
	}

	// R7: transparently wake sleeping session before sending.
	e.mu.Lock()
	isSleeping := s.sleeping
	isClosed := s.closed
	e.mu.Unlock()
	if isClosed {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "session is closed")
	}
	if isSleeping {
		if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
			return nil, mapRuntimeError(err)
		}
	}

	e.mu.Lock()
	runner := s.runner
	caps := s.caps
	busy := s.turnActive
	pendingPrompt := s.pendingPrompt
	e.mu.Unlock()
	if runner == nil {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "session is not running")
	}

	// Resolve delivery mode and enforce Rule 2 (Caps honesty).
	when := runtime.TurnWhen(m.GetDelivery())
	if when == "" {
		if busy && caps.BusyDefault != "" {
			when = caps.BusyDefault
		} else {
			when = runtime.WhenNowIfIdle
		}
	}
	if !caps.SupportsWhen(when) {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "delivery %q is not supported by this session", when)
	}

	atts, err := e.resolveAttachments(sid, m.GetAttachments())
	if err != nil {
		return nil, err
	}
	if len(atts) > 0 && when == runtime.WhenSteer && !caps.SteerWithAttachments {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "mid-turn steer with attachments is not supported")
	}

	text := m.GetText()
	if pendingPrompt != "" {
		if text == "" {
			text = pendingPrompt
		} else {
			text = pendingPrompt + "\n\n---\n\n" + text
		}
	}

	_, sendErr := runner.Send(ctx, runtime.TurnInput{
		ClientMsgID: msgID,
		When:        when,
		Text:        text,
		Attachments: atts,
	})
	if sendErr != nil {
		mapped := mapRuntimeError(sendErr)
		// Rule 6: NEVER cache refusals that never wrote to transport.
		if msgID != "" && !isUnwrittenRefusal(mapped) {
			e.rememberSent(msgID, nil, mapped)
		}
		return nil, mapped
	}

	e.mu.Lock()
	s.lastActivityAt = e.now()
	if pendingPrompt != "" {
		s.pendingPrompt = ""
	}
	e.mu.Unlock()

	res := &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}
	if msgID != "" {
		e.rememberSent(msgID, res, nil)
	}
	return res, nil
}

func (e *Env) resolveAttachments(sessionID string, pbAtts []*pb.Attachment) ([]runtime.Attachment, error) {
	if len(pbAtts) == 0 {
		return nil, nil
	}
	out := make([]runtime.Attachment, 0, len(pbAtts))
	for _, a := range pbAtts {
		var p string
		if e.files != nil {
			var err error
			p, err = e.files.Inbox(sessionID, a)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, runtime.Attachment{
			BlobID: a.GetBlobId(),
			Name:   a.GetName(),
			Mime:   a.GetMime(),
			Path:   p,
			Size:   a.GetSize(),
			Width:  a.GetWidth(),
			Height: a.GetHeight(),
		})
	}
	return out, nil
}

func (e *Env) lookupSent(id string) (sentEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	for k, v := range e.sent {
		if now.Sub(v.at) > msgIDTTL {
			delete(e.sent, k)
		}
	}
	ent, ok := e.sent[id]
	return ent, ok
}

func (e *Env) rememberSent(id string, res *pb.SendResult, err error) {
	e.mu.Lock()
	e.sent[id] = sentEntry{result: res, err: err, at: e.now()}
	e.mu.Unlock()
}

// resolveInteraction executes the Rule 4 pending -> resolving -> closed state
// machine and rejects HandBack with CodeUnsupported.
func (e *Env) resolveInteraction(ctx context.Context, req *pb.ResolveInteraction) error {
	id := req.GetInteractionId()
	if req.GetResolution().GetHandBack() != nil {
		return protocol.Errorf(protocol.CodeUnsupported, "headless runtime interactions cannot be handed back to a terminal")
	}

	e.mu.Lock()
	ix := e.interactions[id]
	if ix == nil {
		_, wasClosed := e.closedIx[id]
		e.mu.Unlock()
		if wasClosed {
			return protocol.Errorf(protocol.CodeExpired, "interaction %s is already closed", id)
		}
		return protocol.Errorf(protocol.CodeExpired, "interaction %s not found", id)
	}
	switch ix.state {
	case ixResolving:
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeAlreadyResolved, "interaction %s is already being resolved", id)
	case ixClosed:
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeExpired, "interaction %s is already closed", id)
	}
	res, err := ix.toRuntimeResolution(req.GetResolution())
	if err != nil {
		e.mu.Unlock()
		return err
	}
	s := e.sessions[ix.sessionID]
	if s == nil || s.runner == nil {
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeExpired, "session for interaction %s is gone", id)
	}
	ix.state = ixResolving
	runner := s.runner
	e.mu.Unlock()

	err = runner.Respond(ctx, id, res)

	e.mu.Lock()
	if err == nil {
		ix.state = ixClosed
		s.lastActivityAt = e.now()
	} else if errors.Is(err, runtime.ErrInteractionExpired) {
		ix.state = ixClosed
	} else if ix.state == ixResolving {
		ix.state = ixPending
	}
	e.mu.Unlock()

	return mapRuntimeError(err)
}

func (e *Env) interrupt(ctx context.Context, m *pb.Interrupt) error {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return err
	}
	e.mu.Lock()
	caps := s.caps
	e.mu.Unlock()
	if !caps.Interrupt {
		return protocol.Errorf(protocol.CodeUnsupported, "interrupt is not supported")
	}
	res, err := runner.Interrupt(ctx)
	if err != nil {
		return mapRuntimeError(err)
	}
	if res != nil && res.Unconfirmed {
		e.log.Warn("interrupt unconfirmed; recycling session process", "session", s.id)
		go e.recycleSession(context.WithoutCancel(ctx), s)
	}
	return nil
}

func (e *Env) recycleSession(ctx context.Context, s *rtSession) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	e.mu.Lock()
	runner := s.runner
	canResume := s.caps.Resume
	e.mu.Unlock()
	if runner == nil {
		return
	}
	if canResume {
		e.mu.Lock()
		s.restarting = true
		e.mu.Unlock()
		_ = runner.Close(ctx, true)
		if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
			e.log.Warn("recycle resume failed", "session", s.id, "err", err)
		}
		e.mu.Lock()
		s.restarting = false
		e.mu.Unlock()
	}
}

func (e *Env) queueAction(ctx context.Context, m *pb.QueueAction) (*pb.QueueActionResult, error) {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	caps := s.caps
	e.mu.Unlock()

	var kind runtime.QueueActionKind
	switch m.GetAction() {
	case pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW:
		if !caps.QueueSendNow {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "queue send_now is not supported")
		}
		kind = runtime.QueueSendNow
	case pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW:
		if !caps.WithdrawQueued {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "queue withdraw is not supported")
		}
		kind = runtime.QueueWithdraw
	case pb.QueueActionKind_QUEUE_ACTION_KIND_CLEAR:
		if !caps.ClearQueue {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "queue clear is not supported")
		}
		kind = runtime.QueueClear
	default:
		return nil, protocol.Errorf(protocol.CodeInvalid, "unknown queue action")
	}

	res, err := runner.QueueAction(ctx, runtime.QueueActionReq{
		Kind:      kind,
		MessageID: m.GetMessageId(),
		Index:     m.GetIndex(),
		Text:      m.GetText(),
	})
	if err != nil {
		return nil, mapRuntimeError(err)
	}
	out := &pb.QueueActionResult{}
	if res != nil {
		out.Text = res.WithdrawnText
		out.Texts = append([]string(nil), res.WithdrawnTexts...)
	}
	return out, nil
}

func (e *Env) setSessionOptions(ctx context.Context, m *pb.SetSessionOptions) error {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}

	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	perm, sandbox := splitLegacyPermissionMode(m.GetPermissionMode(), m.GetSandboxMode())
	reqOpts := runtime.SessionOptions{
		Model:          m.GetModel(),
		Effort:         m.GetEffort(),
		PermissionMode: perm,
		SandboxMode:    sandbox,
	}

	e.mu.Lock()
	sleeping := s.sleeping
	runner := s.runner
	e.mu.Unlock()

	// If sleeping, simply update stored options; they apply when next resumed.
	if sleeping || runner == nil {
		e.mu.Lock()
		mergeSessionOptions(&s.options, reqOpts)
		e.mu.Unlock()
		e.persistSessionState(s, e.buildSnapshotState(s))
		return nil
	}

	res, err := runner.Reconfigure(ctx, reqOpts)
	if err != nil {
		return mapRuntimeError(err)
	}
	if res != nil && res.RequiresRestart {
		e.mu.Lock()
		canResume := s.caps.Resume
		e.mu.Unlock()
		if !canResume {
			return protocol.Errorf(protocol.CodeUnsupported, "reconfiguring this option requires restart, which this session cannot resume from")
		}
		e.mu.Lock()
		s.restarting = true
		loopDone := s.loopDone
		e.mu.Unlock()

		_ = runner.Close(ctx, false)
		if loopDone != nil {
			select {
			case <-loopDone:
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		err := e.wakeSessionLocked(ctx, s, reqOpts)
		e.mu.Lock()
		s.restarting = false
		e.mu.Unlock()
		return mapRuntimeError(err)
	}

	e.mu.Lock()
	if res != nil {
		mergeSessionOptions(&s.options, res.Applied)
	} else {
		mergeSessionOptions(&s.options, reqOpts)
	}
	e.mu.Unlock()
	e.persistSessionState(s, runner.State())
	return nil
}

func mergeSessionOptions(dst *runtime.SessionOptions, src runtime.SessionOptions) {
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Effort != "" {
		dst.Effort = src.Effort
	}
	if src.PermissionMode != "" {
		dst.PermissionMode = src.PermissionMode
	}
	if src.SandboxMode != "" {
		dst.SandboxMode = src.SandboxMode
	}
	if src.ServiceTier != "" {
		dst.ServiceTier = src.ServiceTier
	}
}

func (e *Env) compact(ctx context.Context, m *pb.Compact) error {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return err
	}
	e.mu.Lock()
	caps := s.caps
	e.mu.Unlock()
	if !caps.Compact {
		return protocol.Errorf(protocol.CodeUnsupported, "compact is not supported")
	}
	return mapRuntimeError(runner.Compact(ctx, m.GetInstructions()))
}

func (e *Env) rewind(ctx context.Context, m *pb.Rewind) (*pb.Rewound, error) {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	caps := s.caps
	e.mu.Unlock()
	if !caps.RewindConversation && !(m.GetRestoreCode() && caps.RewindFiles) {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "rewind is not supported")
	}
	if m.GetRestoreCode() && !caps.RewindFiles {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "file rewind is not supported")
	}
	res, err := runner.Rewind(ctx, runtime.RewindReq{
		Target: runtime.TurnRef{
			TurnID: m.GetTurnId(),
			Anchor: m.GetAnchor(),
			Prompt: m.GetPrompt(),
			Skip:   m.GetSkip(),
		},
		RestoreCode: m.GetRestoreCode(),
		DryRun:      m.GetDryRun(),
	})
	if err != nil {
		return nil, mapRuntimeError(err)
	}
	out := &pb.Rewound{}
	if res != nil {
		out.CodeRestored = res.CodeRestored
		if res.NewRef != nil {
			out.ContinuedBy = res.NewRef.SessionID()
		}
		out.FilesChanged = append([]string(nil), res.FilesChanged...)
		out.Insertions = res.Insertions
		out.Deletions = res.Deletions
	}
	return out, nil
}

func (e *Env) stopBackgroundTask(ctx context.Context, m *pb.StopBackgroundTask) error {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return err
	}
	e.mu.Lock()
	caps := s.caps
	e.mu.Unlock()
	if m.GetAll() {
		if !caps.StopAllTasks {
			return protocol.Errorf(protocol.CodeUnsupported, "stopping all background tasks is not supported")
		}
	} else {
		if !caps.StopSingleTask {
			return protocol.Errorf(protocol.CodeUnsupported, "stopping a single background task is not supported")
		}
	}
	return mapRuntimeError(runner.StopTask(ctx, runtime.StopTaskReq{
		TaskID:    m.GetToolUseId(),
		ToolUseID: m.GetToolUseId(),
		All:       m.GetAll(),
	}))
}

func (e *Env) endSession(ctx context.Context, m *pb.EndSession) error {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	if s == nil {
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}
	if s.sleeping || s.runner == nil {
		e.removeSessionLocked(s)
		e.mu.Unlock()
		_ = removeSessionRecord(e.stateDir, s.key)
		e.reportSessions(ctx)
		return nil
	}
	runner := s.runner
	e.mu.Unlock()
	return mapRuntimeError(runner.Close(ctx, m.GetForce()))
}

func (e *Env) listModels(ctx context.Context, m *pb.ListModels) (*pb.ModelList, error) {
	if sid := m.GetSession().GetSessionId(); sid != "" {
		e.mu.Lock()
		s := e.sessions[sid]
		e.mu.Unlock()
		if s == nil {
			return nil, protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
		}
		e.mu.Lock()
		runner := s.runner
		ad := s.adapter
		l := s.launcher
		cwd := s.cwd
		e.mu.Unlock()
		var models []runtime.Model
		var err error
		if runner != nil {
			models, err = runner.Models(ctx)
		} else {
			models, err = ad.Models(ctx, e.host, runtime.ProbeScope{Launcher: l, Cwd: cwd})
		}
		if err != nil {
			return nil, mapRuntimeError(err)
		}
		out := &pb.ModelList{}
		for _, md := range models {
			out.Models = append(out.Models, toProtoModelOption(md))
		}
		return out, nil
	}

	l, ok := e.findLauncher(m.GetLauncher(), "", pb.SessionRole_SESSION_ROLE_UNSPECIFIED)
	if !ok {
		return nil, protocol.Errorf(protocol.CodeInvalid, "no launcher %q", m.GetLauncher())
	}
	ad := e.adapters[l.Agent]
	if ad == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "agent %q is not registered", l.Agent)
	}
	models, err := ad.Models(ctx, e.host, runtime.ProbeScope{Launcher: l})
	if err != nil {
		return nil, mapRuntimeError(err)
	}
	out := &pb.ModelList{}
	for _, md := range models {
		out.Models = append(out.Models, toProtoModelOption(md))
	}
	return out, nil
}

func (e *Env) listCommands(ctx context.Context, m *pb.ListCommands) (*pb.CommandList, error) {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	if s == nil {
		e.mu.Unlock()
		return nil, protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}
	cached := slices.Clone(s.commands)
	runner := s.runner
	ad := s.adapter
	l := s.launcher
	cwd := s.cwd
	e.mu.Unlock()

	var cmds []runtime.Command
	var err error
	if len(cached) > 0 {
		cmds = cached
	} else if runner != nil {
		cmds, err = runner.Commands(ctx)
	} else {
		cmds, err = ad.Commands(ctx, e.host, runtime.ProbeScope{Launcher: l, Cwd: cwd})
	}
	if err != nil && !errors.Is(err, runtime.ErrUnsupported) {
		return nil, mapRuntimeError(err)
	}
	out := &pb.CommandList{}
	for _, c := range cmds {
		out.Commands = append(out.Commands, toProtoCommandOption(c))
	}
	return out, nil
}

func (e *Env) handleListChanges(ctx context.Context, m *pb.ListChanges) (*pb.ChangeList, error) {
	if e.listChanges == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "change listing is not configured")
	}
	cwd, err := e.sessionCwd(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	return e.listChanges(ctx, cwd)
}

func (e *Env) handleListFiles(ctx context.Context, m *pb.ListFiles) (*pb.FileList, error) {
	if e.listFiles == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "file listing is not configured")
	}
	cwd, err := e.sessionCwd(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	return e.listFiles(ctx, cwd, m.GetQuery())
}

func (e *Env) fetchFile(m *pb.FetchFile) (*pb.Attachment, error) {
	if e.files == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "files are not configured")
	}
	cwd, err := e.sessionCwd(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	p := strings.TrimSpace(m.GetPath())
	if p == "" {
		return nil, protocol.Errorf(protocol.CodeInvalid, "no path")
	}
	full := p
	switch {
	case strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`):
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		full = filepath.Join(home, p[2:])
	case !filepath.IsAbs(p):
		full = filepath.Join(cwd, p)
	}
	if !e.files.Fetchable(full) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "only images, videos and PDFs")
	}
	// Verify the conversation actually referenced the requested path.
	if !e.sessionMentionsPath(m.GetSession().GetSessionId(), p) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "only files the conversation names")
	}
	att, err := e.files.Share(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, protocol.Errorf(protocol.CodeNotFound, "%s is not there", p)
	}
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInvalid, "%v", err)
	}
	return att, nil
}

func (e *Env) sessionMentionsPath(sessionID, p string) bool {
	e.mu.Lock()
	s := e.sessions[sessionID]
	if s == nil {
		e.mu.Unlock()
		return false
	}
	items := slices.Clone(s.items)
	e.mu.Unlock()
	for _, bi := range items {
		if strings.Contains(string(bi.Item), p) {
			return true
		}
	}
	return false
}

func (e *Env) sourceItems(ctx context.Context, m *pb.SourceItemsRequest) (*pb.SourceItemsPage, error) {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}
	limit := int(m.GetLimit())
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	after := parseCursor(m.GetAfterCursor())

	e.mu.Lock()
	page := &pb.SourceItemsPage{History: s.historyID}
	for _, bi := range s.items {
		if bi.Cursor <= after {
			continue
		}
		if len(page.Items) >= limit {
			page.More = true
			break
		}
		if it, err := decodeBufferedItem(bi); err == nil {
			page.Items = append(page.Items, it)
			page.Cursor = formatCursor(bi.Cursor)
		}
	}
	ad := s.adapter
	ref := s.ref
	e.mu.Unlock()

	if len(page.Items) == 0 && after == 0 && ad != nil && ad.Caps().ReadNativeHistory {
		batch, err := ad.ReadHistory(ctx, e.host, ref, m.GetHistory(), m.GetAfterCursor())
		if err == nil && batch != nil {
			page.History = batch.HistoryID
			page.Cursor = batch.Cursor
			now := e.now()
			for _, ev := range batch.Events {
				if it := translateCanonicalItem(ev, e.files, now); it != nil {
					page.Items = append(page.Items, it)
				}
			}
		}
	}
	return page, nil
}

func (e *Env) sourceItemFull(m *pb.SourceItemFull) (*pb.Item, error) {
	sid := m.GetSession().GetSessionId()
	src := m.GetSource()
	e.mu.Lock()
	s := e.sessions[sid]
	if s == nil {
		e.mu.Unlock()
		return nil, protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}
	items := slices.Clone(s.items)
	e.mu.Unlock()
	for i := len(items) - 1; i >= 0; i-- {
		if it, err := decodeBufferedItem(items[i]); err == nil && it.Source == src {
			return it, nil
		}
	}
	return nil, protocol.Errorf(protocol.CodeNotFound, "item %q not found", src)
}

// --- 800-range headless runtime requests ---

func (e *Env) forkSession(ctx context.Context, m *pb.ForkSession) (*pb.SessionSummary, error) {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	caps := s.caps
	ad := s.adapter
	l := s.launcher
	cwd := s.cwd
	opts := s.options
	e.mu.Unlock()

	at := runtime.TurnRef{TurnID: m.GetTurnId(), Anchor: m.GetAnchor()}
	if at.TurnID != "" || at.Anchor != "" {
		if !caps.ForkFromTurn {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "fork from turn is not supported")
		}
	} else if !caps.Fork {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "fork is not supported")
	}

	newRef, err := runner.Fork(ctx, at)
	if err != nil {
		return nil, mapRuntimeError(err)
	}
	if newRef.Agent == "" {
		newRef.Agent = ad.Kind()
	}
	key := "s_" + randomHex(12)
	forked, err := e.openNewSession(ctx, ad, l, key, cwd, newRef.NativeID, nil, opts, nil)
	if err != nil {
		return nil, err
	}
	return e.sessionSummary(forked), nil
}

func (e *Env) listImportableSessions(ctx context.Context, m *pb.ListImportableSessions) (*pb.ImportableSessionList, error) {
	filter := runtime.SessionFilter{
		Cwd:   m.GetCwd(),
		Limit: int(m.GetLimit()),
	}
	wantAgent := runtime.Kind(m.GetAgent())
	out := &pb.ImportableSessionList{}
	for kind, ad := range e.adapters {
		if wantAgent != "" && kind != wantAgent {
			continue
		}
		if !ad.Caps().Import {
			if wantAgent != "" {
				return nil, protocol.Errorf(protocol.CodeUnsupported, "agent %s does not support session import", kind)
			}
			continue
		}
		list, err := ad.ListSessions(ctx, e.host, filter)
		if err != nil {
			if wantAgent != "" {
				return nil, mapRuntimeError(err)
			}
			continue
		}
		for _, ns := range list {
			out.Sessions = append(out.Sessions, toProtoImportableSession(ns))
		}
	}
	return out, nil
}

func (e *Env) sideQuestion(ctx context.Context, m *pb.SideQuestion) (*pb.SideQuestionReply, error) {
	s, runner, err := e.liveRunner(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	caps := s.caps
	e.mu.Unlock()
	if !caps.SideQuestion {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "side question is not supported")
	}
	hist := make([]runtime.SideQA, 0, len(m.GetHistory()))
	for _, h := range m.GetHistory() {
		hist = append(hist, runtime.SideQA{Question: h.GetQuestion(), Response: h.GetResponse()})
	}
	res, err := runner.SideQuestion(ctx, runtime.SideQuestionReq{
		Question: m.GetQuestion(),
		History:  hist,
	})
	if err != nil {
		return nil, mapRuntimeError(err)
	}
	return &pb.SideQuestionReply{
		Answer:    res.Answer,
		Synthetic: res.Synthetic,
	}, nil
}

func (e *Env) releaseSession(ctx context.Context, m *pb.ReleaseSession) error {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}
	return e.releaseSessionIdle(ctx, s, true)
}

// --- Idle release reaper (Decision R7) ---

func (e *Env) runIdleReaper(ctx context.Context) {
	defer close(e.reaperDone)
	t := time.NewTicker(e.idleCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.CheckIdleOnce(ctx)
		}
	}
}

// CheckIdleOnce evaluates every live session against the R7 idle-release gate
// (idle >= IdleTimeout && Caps.IdleRelease && Runner.CanIdleRelease()) and
// gracefully releases eligible sessions while keeping them reported as IDLE +
// sleeping: true.
func (e *Env) CheckIdleOnce(ctx context.Context) {
	now := e.now()
	e.mu.Lock()
	var candidates []*rtSession
	for _, s := range e.sessions {
		if s.runner == nil || s.sleeping || s.closed || s.turnActive || s.releasingIdle || s.restarting {
			continue
		}
		if !s.caps.IdleRelease {
			continue
		}
		if now.Sub(s.lastActivityAt) < e.idleTimeout {
			continue
		}
		if e.hasOpenInteractionLocked(s.id) {
			continue
		}
		candidates = append(candidates, s)
	}
	e.mu.Unlock()

	for _, s := range candidates {
		_ = e.releaseSessionIdle(ctx, s, false)
	}
}

func (e *Env) releaseSessionIdle(ctx context.Context, s *rtSession, explicit bool) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	e.mu.Lock()
	if s.sleeping {
		e.mu.Unlock()
		return nil
	}
	runner := s.runner
	caps := s.caps
	busy := s.turnActive
	hasIx := e.hasOpenInteractionLocked(s.id)
	e.mu.Unlock()

	if runner == nil {
		return nil
	}
	if !caps.IdleRelease {
		if explicit {
			return protocol.Errorf(protocol.CodeUnsupported, "idle release is not supported by this session")
		}
		return nil
	}
	if busy || hasIx {
		if explicit {
			return refused(pb.Refusal_REFUSAL_BUSY, "session is active or waiting on an interaction")
		}
		return nil
	}
	ok, reason := runner.CanIdleRelease()
	if !ok {
		if explicit {
			return refused(pb.Refusal_REFUSAL_BUSY, "session cannot be released now: "+reason)
		}
		return nil
	}

	e.mu.Lock()
	s.releasingIdle = true
	loopDone := s.loopDone
	e.mu.Unlock()

	err := runner.Close(ctx, false)
	if err != nil {
		e.mu.Lock()
		s.releasingIdle = false
		e.mu.Unlock()
		return mapRuntimeError(err)
	}
	if loopDone != nil {
		select {
		case <-loopDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// --- Event consumption loop & H4 durability ---

func (e *Env) consumeEvents(s *rtSession, runner runtime.Runner, dt *durableTransport) {
	defer e.wg.Done()
	defer func() {
		if s.loopDone != nil {
			close(s.loopDone)
		}
	}()

	var ackCh <-chan struct{}
	if dt != nil {
		ackCh = dt.AckRequested()
	}
	tailTick := time.NewTicker(e.liveTailInterval)
	defer tailTick.Stop()

	evCh := runner.Events()
	ctx := context.Background()

	for {
		select {
		case ev, ok := <-evCh:
			if !ok {
				e.flushLiveTail(ctx, s, true)
				return
			}
			e.handleEvent(ctx, s, runner, dt, ev)
			// H4: atomically persist RunnerState + LastSeq BEFORE committing Ack.
			if dt != nil {
				e.mu.Lock()
				closed := s.closed
				shuttingDown := e.shuttingDown
				e.mu.Unlock()
				if !closed && !shuttingDown {
					st := runner.State()
					if st.LastSeq > 0 {
						if err := e.persistSessionStateErr(s, st); err == nil {
							_ = dt.CommitAck(st.LastSeq)
						}
					}
				}
			}

		case <-ackCh:
			// Adapter called Transport.Ack for a frame (possibly silent noise):
			// persist RunnerState atomically FIRST, then commit Ack to holder (H4).
			if dt != nil {
				e.mu.Lock()
				closed := s.closed
				shuttingDown := e.shuttingDown
				e.mu.Unlock()
				if !closed && !shuttingDown {
					st := runner.State()
					if st.LastSeq > 0 {
						if err := e.persistSessionStateErr(s, st); err == nil {
							_ = dt.CommitAck(st.LastSeq)
						}
					}
				}
			}

		case <-tailTick.C:
			e.flushLiveTail(ctx, s, false)
		}
	}
}

func (e *Env) handleEvent(ctx context.Context, s *rtSession, runner runtime.Runner, dt *durableTransport, ev runtime.Event) {
	now := e.now()
	switch ev := ev.(type) {
	case runtime.SessionBoundEvent:
		e.handleSessionBound(ctx, s, ev, now)

	case runtime.SessionMetaEvent:
		e.handleSessionMeta(ctx, s, ev, now)

	case runtime.CommandsUpdatedEvent:
		e.mu.Lock()
		s.commands = slices.Clone(ev.Commands)
		e.mu.Unlock()

	case runtime.TurnStartedEvent:
		it := translateTurnStarted(ev, now)
		e.mu.Lock()
		s.lastActivityAt = now
		s.updatedAt = now
		s.turnActive = true
		s.activeTurnID = ev.TurnID
		s.live = liveTailState{turnID: ev.TurnID}
		e.mu.Unlock()
		// Emit ItemsReport before transitioning SessionsReport to WORKING.
		e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		e.mu.Lock()
		if !e.hasOpenInteractionLocked(s.id) {
			s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
		}
		e.mu.Unlock()
		e.reportSessions(ctx)

	case runtime.TurnEndedEvent:
		e.handleTurnEnded(ctx, s, ev, now)

	case runtime.TextDeltaEvent:
		e.mu.Lock()
		if ev.Reset {
			s.live.text = ev.Delta
		} else {
			s.live.text = truncateTailUTF8(s.live.text+ev.Delta, maxLiveTail)
		}
		if ev.TurnID != "" {
			s.live.turnID = ev.TurnID
		}
		s.live.dirty = true
		e.mu.Unlock()

	case runtime.ThinkingDeltaEvent:
		e.mu.Lock()
		s.live.thinking = truncateTailUTF8(s.live.thinking+ev.Delta, maxLiveTail)
		if ev.TurnID != "" {
			s.live.turnID = ev.TurnID
		}
		s.live.dirty = true
		e.mu.Unlock()

	case runtime.ToolOutputDeltaEvent:
		e.mu.Lock()
		if s.live.toolUseID != ev.ToolUseID {
			s.live.toolUseID = ev.ToolUseID
			s.live.toolOutput = ev.Delta
		} else {
			s.live.toolOutput = truncateTailUTF8(s.live.toolOutput+ev.Delta, maxLiveTail)
		}
		if ev.TurnID != "" {
			s.live.turnID = ev.TurnID
		}
		s.live.dirty = true
		e.mu.Unlock()

	case runtime.PromptSuggestionEvent:
		e.mu.Lock()
		s.live.suggestion = ev.Text
		up := e.uplink
		watched := e.watched[s.id]
		sid := s.id
		e.mu.Unlock()
		if up != nil && watched {
			_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
				Session:    &pb.SessionRef{EnvId: e.id, SessionId: sid},
				Suggestion: ev.Text,
				TsMs:       tsMillis(ev.At, now),
			}}})
		}

	case runtime.TodoUpdatedEvent:
		todos := toProtoTodos(ev.Items)
		e.emitItems(ctx, s, nil, nil, todos, true, false)

	case runtime.HistoryRewrittenEvent:
		if ev.FullRewrite {
			e.mu.Lock()
			if ev.NewHistory != "" {
				s.historyID = ev.NewHistory
			}
			s.itemCursor = 0
			s.hubCursor = 0
			s.items = nil
			e.mu.Unlock()
			e.emitItems(ctx, s, nil, nil, nil, false, true)
		} else {
			it := &pb.Item{
				Kind:       pb.ItemKind_ITEM_KIND_MARKER,
				NoticeKind: "branch",
				Text:       strings.TrimSpace(ev.FromSource + " " + ev.AtSource),
			}
			applyEventMeta(it, ev.EventMeta, now)
			e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		}

	case runtime.InteractionOpenedEvent:
		e.handleInteractionOpened(ctx, s, ev, now)

	case runtime.InteractionClosedEvent:
		e.handleInteractionClosed(ctx, s, ev)

	case runtime.BackgroundTaskEvent:
		e.mu.Lock()
		id := ev.Task.ToolUseID
		if id == "" {
			id = ev.Task.TaskID
		}
		if ev.Task.State == "running" {
			s.bgTasks[id] = ev.Task
		} else {
			delete(s.bgTasks, id)
		}
		e.mu.Unlock()
		if it := translateCanonicalItem(ev, e.files, now); it != nil {
			e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		}
		e.reportSessions(ctx)

	case runtime.SessionClosedEvent:
		e.handleSessionClosed(ctx, s, runner, dt, ev, now)

	default:
		// Persisted canonical items: Message, Thinking, Image, Tool*, Notice, Queue, Raw.
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Role == runtime.RoleAssistant {
			e.clearLiveTail(ctx, s, now)
		}
		if raw, ok := ev.(runtime.RawEvent); ok && !raw.Visible {
			e.log.Debug("suppressed known-noise raw event", "session", s.id, "raw_type", raw.RawType)
			return
		}
		if it := translateCanonicalItem(ev, e.files, now); it != nil {
			e.mu.Lock()
			s.lastActivityAt = now
			e.mu.Unlock()
			e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		}
	}
}

func (e *Env) handleSessionBound(ctx context.Context, s *rtSession, ev runtime.SessionBoundEvent, now time.Time) {
	newRef := ev.Ref
	if newRef.Agent == "" {
		newRef.Agent = s.adapter.Kind()
	}
	newID := newRef.SessionID()
	if newID == "" {
		return
	}
	e.mu.Lock()
	oldID := s.id
	if oldID != newID {
		delete(e.sessions, oldID)
		if owner := e.activeNative[oldID]; owner == s.key {
			delete(e.activeNative, oldID)
		}
		s.id = newID
		s.ref = newRef
		if ev.RenamedFrom != "" {
			s.renamedFrom = ev.RenamedFrom
		} else if isProvisionalID(strings.TrimPrefix(oldID, string(newRef.Agent)+":")) {
			s.renamedFrom = oldID
		}
		e.sessions[newID] = s
		if !isProvisionalID(newRef.NativeID) {
			e.activeNative[newID] = s.key
		}
		for _, ix := range e.interactions {
			if ix.sessionID == oldID {
				ix.sessionID = newID
				if ix.proto != nil && ix.proto.Session != nil {
					ix.proto.Session.SessionId = newID
				}
			}
		}
	}
	if ev.HistoryID != "" {
		s.historyID = ev.HistoryID
	}
	s.updatedAt = now
	e.mu.Unlock()
	e.reportSessions(ctx)
}

func (e *Env) handleSessionMeta(ctx context.Context, s *rtSession, ev runtime.SessionMetaEvent, now time.Time) {
	titleChanged := false
	capsChanged := false
	e.mu.Lock()
	if ev.Title != "" && ev.Title != s.title {
		s.title = ev.Title
		titleChanged = true
	}
	if ev.Model != "" {
		s.options.Model = ev.Model
	}
	if ev.Effort != "" {
		s.options.Effort = ev.Effort
	}
	if ev.PermissionMode != "" {
		s.options.PermissionMode = ev.PermissionMode
	}
	if ev.SandboxMode != "" {
		s.options.SandboxMode = ev.SandboxMode
	}
	if ev.ServiceTier != "" {
		s.options.ServiceTier = ev.ServiceTier
	}
	if ev.Caps != nil {
		s.caps = *ev.Caps
		capsChanged = true
	}
	up := e.uplink
	sid := s.id
	e.mu.Unlock()

	if meta := buildSessionMeta(ev, now); meta != nil {
		e.emitItems(ctx, s, nil, meta, nil, false, false)
	}
	if ev.AccountID != "" && up != nil {
		_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_UsageReport{UsageReport: &pb.UsageReport{
			EnvId:           e.id,
			SessionAccounts: map[string]string{sid: ev.AccountID},
		}}})
	}
	if titleChanged || capsChanged {
		e.reportSessions(ctx)
	}
}

func (e *Env) handleTurnEnded(ctx context.Context, s *rtSession, ev runtime.TurnEndedEvent, now time.Time) {
	// 1. Clear LiveTail before ending turn.
	e.clearLiveTail(ctx, s, now)

	// 2. Close any non-retained interactions that should not survive turn end (Rule 4).
	retained := make(map[string]bool, len(ev.RetainedInteractionIDs))
	for _, id := range ev.RetainedInteractionIDs {
		retained[id] = true
	}
	var closeEnvs []*pb.Envelope
	e.mu.Lock()
	for id, ix := range e.interactions {
		if ix.sessionID != s.id || ix.survivesTurnEnd || retained[id] {
			continue
		}
		ix.state = ixClosed
		delete(e.interactions, id)
		e.closedIx[id] = now
		closeEnvs = append(closeEnvs, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId:         e.id,
			InteractionId: id,
			Reason:        pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED,
		}}})
	}
	up := e.uplink
	e.mu.Unlock()
	for _, ce := range closeEnvs {
		if up != nil {
			_ = up.Notify(ctx, ce)
		}
	}

	// 3. Emit ItemsReport (turn-end item + usage meta) STRICTLY BEFORE SessionsReport!
	it := translateTurnEnded(ev, now)
	meta := buildUsageMeta(ev.Usage)
	e.emitItems(ctx, s, []*pb.Item{it}, meta, nil, false, false)

	// 4. Transition HostStatus and send SessionsReport AFTER ItemsReport.
	e.mu.Lock()
	s.turnActive = false
	s.activeTurnID = ""
	s.lastActivityAt = now
	s.updatedAt = now
	switch {
	case e.hasOpenInteractionLocked(s.id):
		s.hostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
	case ev.PromptDropped:
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
	default:
		s.hostStatus = pb.HostStatus_HOST_STATUS_DONE
	}
	e.mu.Unlock()
	e.reportSessions(ctx)
}

func (e *Env) handleInteractionOpened(ctx context.Context, s *rtSession, ev runtime.InteractionOpenedEvent, now time.Time) {
	e.mu.Lock()
	pi := buildPendingInteraction(e.id, s.id, ev, now)
	e.interactions[pi.id] = pi
	s.hostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
	s.updatedAt = now
	s.lastActivityAt = now
	up := e.uplink
	card := proto.Clone(pi.proto).(*pb.Interaction)
	e.mu.Unlock()

	if up != nil {
		_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId:       e.id,
			Interaction: card,
		}}})
	}
	e.reportSessions(ctx)
}

func (e *Env) handleInteractionClosed(ctx context.Context, s *rtSession, ev runtime.InteractionClosedEvent) {
	now := e.now()
	e.mu.Lock()
	if ix, ok := e.interactions[ev.ID]; ok {
		ix.state = ixClosed
		delete(e.interactions, ev.ID)
	}
	e.closedIx[ev.ID] = now
	if !e.hasOpenInteractionLocked(s.id) && !s.sleeping && !s.closed {
		if s.turnActive {
			s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
		} else {
			s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		}
	}
	s.updatedAt = now
	up := e.uplink
	e.mu.Unlock()

	if up != nil {
		_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId:         e.id,
			InteractionId: ev.ID,
			Reason:        toProtoCloseReason(ev.Reason),
		}}})
	}
	e.reportSessions(ctx)
}

func (e *Env) handleSessionClosed(ctx context.Context, s *rtSession, runner runtime.Runner, dt *durableTransport, ev runtime.SessionClosedEvent, now time.Time) {
	e.mu.Lock()
	if e.shuttingDown {
		// Daemon is shutting down and detaching from surviving holders:
		// preserve the persisted SessionRecord on disk for next Attach!
		e.mu.Unlock()
		return
	}
	idleRelease := ev.Reason == runtime.CloseIdleReleased || s.releasingIdle
	restarting := s.restarting
	importing := s.importing
	up := e.uplink

	// Release active native-session writer lock for this process.
	if canonical := s.ref.SessionID(); e.activeNative[canonical] == s.key {
		delete(e.activeNative, canonical)
	}
	if s.runner == runner {
		s.runner = nil
		s.transport = nil
	}
	s.turnActive = false
	s.activeTurnID = ""
	s.updatedAt = now

	if restarting {
		// Reconfigure restart in progress; do not drop session or report NOT_RUNNING.
		e.mu.Unlock()
		return
	}

	if importing {
		// H5 completed_unacked import: keep buffered items so Attach delivers them.
		s.closed = true
		e.mu.Unlock()
		return
	}

	if idleRelease {
		s.sleeping = true
		s.releasingIdle = false
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		var st runtime.RunnerState
		if runner != nil {
			st = runner.State()
		} else {
			st = e.buildSnapshotStateLocked(s)
		}
		e.mu.Unlock()

		e.persistSessionState(s, st)
		if dt != nil && st.LastSeq > 0 {
			_ = dt.CommitAck(st.LastSeq)
		}
		e.reportSessions(ctx)
		return
	}

	// Non-idle close: close any remaining interactions with SESSION_GONE.
	var closeEnvs []*pb.Envelope
	for id, ix := range e.interactions {
		if ix.sessionID != s.id {
			continue
		}
		ix.state = ixClosed
		delete(e.interactions, id)
		e.closedIx[id] = now
		closeEnvs = append(closeEnvs, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId:         e.id,
			InteractionId: id,
			Reason:        pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE,
		}}})
	}
	e.mu.Unlock()

	for _, ce := range closeEnvs {
		if up != nil {
			_ = up.Notify(ctx, ce)
		}
	}

	// Report lost background tasks/schedules clearly before removing session (Rule 5).
	if len(ev.LostTasks) > 0 {
		names := make([]string, 0, len(ev.LostTasks))
		for _, lt := range ev.LostTasks {
			desc := lt.Description
			if desc == "" {
				desc = lt.TaskID
			}
			names = append(names, fmt.Sprintf("%s (%s)", desc, lt.Kind))
		}
		notice := &pb.Item{
			Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
			Role:       pb.Role_ROLE_SYSTEM,
			NoticeKind: "warning",
			Text:       "Session exited; lost background work: " + strings.Join(names, ", "),
			IsError:    ev.Reason == runtime.CloseCrashed,
		}
		applyEventMeta(notice, ev.EventMeta, now)
		e.emitItems(ctx, s, []*pb.Item{notice}, nil, nil, false, false)
	}

	e.mu.Lock()
	e.removeSessionLocked(s)
	e.mu.Unlock()
	_ = removeSessionRecord(e.stateDir, s.key)
	e.reportSessions(ctx)
}

func (e *Env) removeSessionLocked(s *rtSession) {
	s.closed = true
	s.sleeping = false
	if canonical := s.ref.SessionID(); e.activeNative[canonical] == s.key {
		delete(e.activeNative, canonical)
	}
	if s.token != "" {
		delete(e.tokens, s.token)
	}
	delete(e.sessions, s.id)
	delete(e.byKey, s.key)
	delete(e.watched, s.id)
}

func (e *Env) flushLiveTail(ctx context.Context, s *rtSession, force bool) {
	now := e.now()
	e.mu.Lock()
	if !s.live.dirty || (!force && now.Sub(s.live.lastSent) < e.liveTailInterval) {
		e.mu.Unlock()
		return
	}
	up := e.uplink
	watched := e.watched[s.id]
	if up == nil || !watched {
		s.live.dirty = false
		e.mu.Unlock()
		return
	}
	lt := &pb.LiveTail{
		Session:    &pb.SessionRef{EnvId: e.id, SessionId: s.id},
		TurnId:     s.live.turnID,
		Text:       s.live.text,
		Thinking:   s.live.thinking,
		ToolUseId:  s.live.toolUseID,
		ToolOutput: s.live.toolOutput,
		TsMs:       now.UnixMilli(),
	}
	s.live.dirty = false
	s.live.hadOutput = lt.Text != "" || lt.Thinking != "" || lt.ToolOutput != ""
	s.live.lastSent = now
	e.mu.Unlock()

	_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: lt}})
}

func (e *Env) clearLiveTail(ctx context.Context, s *rtSession, now time.Time) {
	e.mu.Lock()
	had := s.live.hadOutput || s.live.dirty
	up := e.uplink
	watched := e.watched[s.id]
	sid := s.id
	turnID := s.live.turnID
	s.live = liveTailState{}
	e.mu.Unlock()

	if had && up != nil && watched {
		_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
			Session: &pb.SessionRef{EnvId: e.id, SessionId: sid},
			TurnId:  turnID,
			TsMs:    now.UnixMilli(),
		}}})
	}
}

func (e *Env) emitItems(
	ctx context.Context,
	s *rtSession,
	items []*pb.Item,
	meta *pb.SessionMeta,
	todos []*pb.TodoItem,
	todosSet bool,
	rewritten bool,
) {
	if len(items) == 0 && meta == nil && !todosSet && !rewritten {
		return
	}
	e.mu.Lock()
	prevCur := s.itemCursor
	for _, it := range items {
		s.itemCursor++
		if bi, err := encodeBufferedItem(s.itemCursor, it); err == nil {
			s.items = append(s.items, bi)
			if len(s.items) > maxBufferedItems {
				s.items = s.items[len(s.items)-maxBufferedItems:]
			}
		}
	}
	newCur := s.itemCursor
	hist := s.historyID
	sid := s.id
	up := e.uplink
	e.mu.Unlock()

	if up == nil {
		return
	}
	rep := &pb.ItemsReport{
		EnvId:      e.id,
		SessionId:  sid,
		History:    hist,
		PrevCursor: formatCursor(prevCur),
		Cursor:     formatCursor(newCur),
		Items:      items,
		Rewritten:  rewritten,
		Meta:       meta,
		Todos:      todos,
		TodosSet:   todosSet,
	}
	if rewritten {
		rep.PrevCursor = ""
	}
	_ = up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: rep}})
}

func (e *Env) reportSessions(ctx context.Context) {
	e.mu.Lock()
	up := e.uplink
	if up == nil {
		e.mu.Unlock()
		return
	}
	rep := e.sessionsReportLocked()
	e.mu.Unlock()
	if rep != nil {
		_ = up.Notify(ctx, rep)
	}
}

func (e *Env) sessionsReportLocked() *pb.Envelope {
	r := &pb.SessionsReport{EnvId: e.id}
	ids := make([]string, 0, len(e.sessions))
	for id, s := range e.sessions {
		if !s.closed {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		s := e.sessions[id]
		r.Sessions = append(r.Sessions, e.daemonSessionLocked(s))
	}
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(r)
	if string(b) == string(e.reported) {
		return nil
	}
	e.reported = b
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: r}}
}

func (e *Env) daemonSessionLocked(s *rtSession) *pb.DaemonSession {
	title := s.title
	if title == "" && s.cwd != "" {
		title = filepath.Base(s.cwd)
	}
	wsName := s.workspaceName
	if wsName == "" && s.cwd != "" {
		wsName = filepath.Base(s.cwd)
	}
	ds := &pb.DaemonSession{
		SessionId:         s.id,
		Agent:             string(s.ref.Agent),
		AgentSessionId:    s.ref.NativeID,
		Title:             title,
		Cwd:               s.cwd,
		Launcher:          s.launcher.Name,
		WorkspaceName:     wsName,
		HostStatus:        s.hostStatus,
		LaunchedByBonfire: true,
		HooksAttached:     true,
		Waiting:           len(s.bgTasks) > 0,
		RenamedFrom:       s.renamedFrom,
		ContinuedBy:       s.continuedBy,
		UpdatedAtMs:       s.updatedAt.UnixMilli(),
		History:           s.historyID,
		Repo:              s.repo,
		TeamRole:          s.role,
		Sleeping:          s.sleeping,
		BusyDefault:       string(s.caps.BusyDefault),
	}
	return ds
}

func (e *Env) sessionSummary(s *rtSession) *pb.SessionSummary {
	e.mu.Lock()
	defer e.mu.Unlock()
	ds := e.daemonSessionLocked(s)
	return &pb.SessionSummary{
		Ref:               &pb.SessionRef{EnvId: e.id, SessionId: s.id},
		Agent:             ds.Agent,
		Title:             ds.Title,
		Cwd:               ds.Cwd,
		Launcher:          ds.Launcher,
		WorkspaceName:     ds.WorkspaceName,
		HostStatus:        ds.HostStatus,
		LaunchedByBonfire: true,
		HooksAttached:     true,
		Waiting:           ds.Waiting,
		UpdatedAtMs:       ds.UpdatedAtMs,
		Repo:              ds.Repo,
		Role:              ds.TeamRole,
		Sleeping:          ds.Sleeping,
		BusyDefault:       ds.BusyDefault,
	}
}

func (e *Env) hasOpenInteractionLocked(sessionID string) bool {
	for _, ix := range e.interactions {
		if ix.sessionID == sessionID && ix.state != ixClosed {
			return true
		}
	}
	return false
}

func (e *Env) liveRunner(sessionID string) (*rtSession, runtime.Runner, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil {
		return nil, nil, protocol.Errorf(protocol.CodeNotFound, "no session %s", sessionID)
	}
	if s.runner == nil || s.closed {
		return nil, nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "session is not running")
	}
	return s, s.runner, nil
}

func (e *Env) sessionCwd(sessionID string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil || s.cwd == "" {
		return "", protocol.Errorf(protocol.CodeNotFound, "no session %s", sessionID)
	}
	return s.cwd, nil
}

func (e *Env) buildSnapshotState(s *rtSession) runtime.RunnerState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.buildSnapshotStateLocked(s)
}

func (e *Env) buildSnapshotStateLocked(s *rtSession) runtime.RunnerState {
	return runtime.RunnerState{
		Version:      sessionStateVersion,
		Ref:          s.ref,
		HolderID:     s.holderID,
		Launcher:     cloneLauncher(s.launcher),
		Cwd:          s.cwd,
		Options:      s.options,
		HistoryID:    s.historyID,
		ActiveTurnID: s.activeTurnID,
	}
}

func (e *Env) persistSessionState(s *rtSession, st runtime.RunnerState) {
	if err := e.persistSessionStateErr(s, st); err != nil {
		e.log.Warn("failed to persist runtime session state", "session", s.id, "err", err)
	}
}

func (e *Env) persistSessionStateErr(s *rtSession, st runtime.RunnerState) error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	e.mu.Lock()
	if st.HolderID == "" {
		st.HolderID = s.holderID
	}
	if st.Ref.NativeID == "" {
		st.Ref = s.ref
	}
	if st.Cwd == "" {
		st.Cwd = s.cwd
	}
	if st.HistoryID == "" {
		st.HistoryID = s.historyID
	}
	if st.Launcher.Name == "" {
		st.Launcher = cloneLauncher(s.launcher)
	}
	// Never regress LastSeq for the same holder if two checkpoints race.
	if st.HolderID != "" && st.HolderID == s.persistedHolder && st.LastSeq < s.persistedSeq {
		st.LastSeq = s.persistedSeq
	}
	rec := &SessionRecord{
		SessionKey:      s.key,
		SessionID:       s.id,
		State:           st,
		Title:           s.title,
		WorkspaceName:   s.workspaceName,
		Repo:            s.repo,
		Sleeping:        s.sleeping,
		Closed:          s.closed,
		PendingPrompt:   s.pendingPrompt,
		SessionToken:    s.token,
		ItemCursor:      s.itemCursor,
		CreatedAt:       s.createdAt,
		UpdatedAt:       s.updatedAt,
		LastActivityAt:  s.lastActivityAt,
		BufferedItems:   slices.Clone(s.items),
		Role:            int32(s.role),
		ParentSessionID: s.parentSession,
	}
	e.mu.Unlock()
	if err := saveSessionRecord(e.stateDir, rec); err != nil {
		return err
	}
	if st.HolderID != "" {
		s.persistedHolder = st.HolderID
		s.persistedSeq = st.LastSeq
	}
	return nil
}

// --- Helpers ---

func defaultResolveWorkspace(ctx context.Context, cwd string) (workspaceName, repo string) {
	if cwd == "" {
		return "", ""
	}
	base := filepath.Base(filepath.Clean(cwd))
	gctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(gctx, "git", "-C", cwd, "rev-parse", "--show-toplevel")
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return base, ""
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return base, ""
	}
	return filepath.Base(filepath.Clean(top)), ""
}

func splitLegacyPermissionMode(permMode, sandboxMode string) (string, string) {
	if sandboxMode == "" && strings.Contains(permMode, ":") {
		a, s, _ := strings.Cut(permMode, ":")
		return a, s
	}
	return permMode, sandboxMode
}

func validOptionToken(s string) bool {
	return len(s) <= 120 && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

func isProvisionalID(nativeID string) bool {
	return nativeID == "" || strings.HasPrefix(nativeID, "pending-")
}

func parseCursor(c string) uint64 {
	n, _ := strconv.ParseUint(c, 10, 64)
	return n
}

func formatCursor(n uint64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
