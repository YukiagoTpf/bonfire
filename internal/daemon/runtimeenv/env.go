package runtimeenv

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/daemon/effects"
	"github.com/YukiagoTpf/bonfire/internal/folders"
	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	holderproto "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/stall"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const (
	defaultIdleTimeout       = 30 * time.Minute
	defaultIdleCheckInterval = time.Minute
	defaultLiveTailInterval  = 75 * time.Millisecond
	defaultPersistInterval   = time.Second
	defaultImportTimeout     = 30 * time.Second
	defaultCloseGraceTimeout = 5 * time.Second
	// defaultMaxSendWireBytes leaves headroom below holder's 8 MiB InputQueueBytes
	// so oversized user prompts/images fail fast before writing to the holder.
	defaultMaxSendWireBytes      = 6 << 20
	closedIxKeep                 = 10 * time.Minute
	maxMentionedItems            = 256
	maxAttachAttemptsBeforeFault = 2
	turnIDAmbiguous              = -2
	// whenAfterTurn is the wire delivery that queues a message until the
	// running turn ends. RuntimeEnv owns that queue; adapters never see it.
	whenAfterTurn runtime.TurnWhen = protocol.BusyDefaultAfterTurn
	// stopHolderTimeout bounds one StopHolder: it can take ~11 s on a wedged
	// holder (control connection, waits, SIGTERM/SIGKILL of holder and agent).
	stopHolderTimeout = 15 * time.Second
	// endSessionWait is how long EndSession waits for a holder to stop before
	// answering and finishing in the background (R5 #8).
	endSessionWait = 2 * time.Second

	msgEnvShuttingDown    = "这台电脑上的 bonfire 正在重启，请稍后再试"
	msgEnvStarting        = "这台电脑上的 bonfire 正在启动，请稍后再试"
	msgEnvStartFailed     = "这台电脑上的 bonfire 没能读出会话记录，请在电脑上重启 bonfire 后再试"
	msgSessionNotFound    = "找不到这个会话"
	msgSessionEnding      = "会话正在结束"
	msgEndSessionNoPerm   = "没有权限停止后台进程，请在电脑上以对应账号或管理员权限手动结束进程。"
	msgEndSessionFailed   = "结束会话失败，后台进程仍在运行，请稍后重试。"
	msgSessionFaulted     = "会话出现异常，请结束会话后重新开始"
	msgSessionUnavailable = "会话当前不可用"
	msgSessionReachLater  = "暂时连不上这个会话，请稍后再试或结束会话"
	// msgTurnNotFound and msgTurnNoAnchor take the verb: "回退" or "分叉".
	msgTurnNotFound = "找不到要%s的那一轮对话"
	msgTurnNoAnchor = "这一轮对话没有记下位置，不能%s"
)

// testHookRewindBeforeRewrite runs in rewind between trimming the turns in
// memory and rewriting turns.jsonl (nil in production).
var testHookRewindBeforeRewrite func()

type holderStopper interface {
	StopHolder(ctx context.Context, holderID string, force bool) error
}

type spoolTransport interface {
	isCompletedSpool() (terminated bool)
}

var defaultReconnectBackoff = []time.Duration{
	250 * time.Millisecond,
	1 * time.Second,
	3 * time.Second,
	10 * time.Second,
}

// runtimeEnvCaps lists the EnvInfo.caps advertised for the headless runtime
// environment. Per Decision R5, "terminal" and "focus" are intentionally
// omitted so legacy apps hide terminal and back-to-computer controls.
var runtimeEnvCaps = []string{
	// Clients read this to start a Fire Keeper without a working directory
	// (the daemon uses its memory directory, docs/ledger.md §6).
	protocol.CapLedger,
	protocol.CapFireKeeperSwap,
	protocol.CapHeadlessMove,
	protocol.EnvCapStart,
	protocol.EnvCapSend,
	protocol.EnvCapInterrupt,
	protocol.EnvCapEnd,
	protocol.EnvCapOptions,
	protocol.EnvCapFiles,
	protocol.EnvCapFolders,
	protocol.EnvCapWorktrees,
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
	return folders.PathAllowed(p.AllowedDirs, dir)
}

// Config configures a headless runtime Environment.
type Config struct {
	// EnvID identifies this environment to the hub. Defaults to DefaultEnvID
	// ("runtime") and MUST NOT be "native" (Decision R5).
	EnvID string
	// FilesEnvID is the environment whose filesystem this one shares: the
	// herdr environment it runs beside. Empty: its own filesystem.
	FilesEnvID        string
	Name              string
	HomeDir           string
	SocketPath        string
	StateDir          string
	Holders           HolderManager
	Adapters          []runtime.Adapter
	Launchers         []runtime.LauncherConfig
	Files             FileStore
	Policy            Policy
	Team              TeamLimits
	IdleTimeout       time.Duration
	StallMinutes      *int // nil uses the default; zero disables stall detection
	IdleCheckInterval time.Duration
	LiveTailInterval  time.Duration
	PersistInterval   time.Duration
	ImportTimeout     time.Duration
	CloseGraceTimeout time.Duration
	MaxSendBytes      int64
	ReconnectBackoff  []time.Duration
	ListChanges       func(ctx context.Context, cwd string) (*pb.ChangeList, error)
	ListFiles         func(ctx context.Context, cwd, query string) (*pb.FileList, error)
	ResolveWorkspace  func(ctx context.Context, cwd string) (workspaceName, repo string)
	TeamGuide         func(role pb.SessionRole) string
	PrepareMCP        func(context.Context, pb.SessionRole, string) *runtime.MCPConfig
	Now               func() time.Time
	Environ           func() []string
	LookPath          func(string) (string, error)
	Log               *slog.Logger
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
	worktree       *sessionWorktree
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
	ledgerCursor   string
	createdAt      time.Time
	updatedAt      time.Time
	lastActivityAt time.Time

	hostStatus          pb.HostStatus
	turnActive          bool
	stall               stall.Tracker
	activeTurnID        string
	sleeping            bool
	closed              bool
	removed             bool
	faulted             bool
	faultErr            string
	faultedRetryPending bool
	// ending is set while EndSession stops the holder of a session without
	// a runner in the background (R5 #8).
	ending            bool
	attachAttempts    int
	attachFailed      bool
	reconnecting      bool
	reconnectAttempt  int
	connectedAt       time.Time
	connectSeq        uint64
	attachHadActivity bool
	importing         bool
	releasingIdle     bool
	restarting        bool
	renamedFrom       string
	continuedBy       string
	commands          []runtime.Command

	runner    runtime.Runner
	transport *durableTransport
	holderID  string

	// Item stream state for hub cursor continuity.
	itemCursor     uint64
	hubCursor      uint64
	items          []bufferedItem
	toolItems      toolItemFilter
	mentionedItems []string // in-memory ring for FetchFile path checks after ItemsAck pruning
	bgTasks        map[string]runtime.BackgroundTask
	live           liveTailState

	// Observed turns for TurnID/Anchor -> Prompt+Skip resolution (Rewind/Fork).
	turns    []recordedTurn
	turnByID map[string]int // TurnID -> first index in turns (never overwritten on duplicate)
	// legacyTurns are turns from a SessionRecord written before turns.jsonl
	// existed that could not be moved into it yet (R5 #6). They stay in the
	// record until a full turns.jsonl is written.
	legacyTurns []recordedTurn

	// queue is the after_turn queue RuntimeEnv owns (contract v4, queue.go),
	// persisted in <key>.queue on every change. queueVerifying holds the
	// drain after a restart while a reattached holder replays its frames.
	queue          []queuedMsg
	queueVerifying bool
	// steerInFlight is the queued entry whose steer Send is under way, and
	// steerHandedBack what the agent said about it meanwhile (steerQueued).
	steerInFlight   string
	steerHandedBack runtime.QueueState
	// turnEnds counts the turn ends seen: a send that started a turn says
	// WORKING after it returned only if its turn has not ended meanwhile.
	turnEnds uint64
	// settling holds the entries a send just took out of the queue until
	// the hub is told; a hand-back meanwhile waits there (finishSettled).
	settling map[string]*runtime.QueueEvent
	// After a reload (reloadAfterRewrite): reloadedTurns names the turns
	// it read ("t:" TurnID, "a:" anchor), whose live events, queued behind
	// the reload, are skipped (skipLiveTurns) so a turn is not shown twice.
	reloadedTurns map[string]bool
	skipLiveTurns map[string]bool
	// activeTurnStart is the running turn's start item, kept through a
	// reload that does not list it (Codex leaves out a turn in progress).
	activeTurnStart *pb.Item
	activeTurnRec   recordedTurn
	// echo drops the agent's copy of the prompt. ACP flavours also buffer
	// a user message that arrived before TurnStarted.
	echo echoGate
	// reloadCancel ends a reload under way (an interrupt does not wait for it).
	reloadCancel context.CancelFunc
	// turnsReloads counts reloads of the turns from the agent's transcript.
	turnsReloads uint64
	// sentSteers are the ClientMsgIDs of steers this RuntimeEnv wrote, so a
	// steer the agent hands back is told from the agent's own items.
	sentSteers map[string]sentSteer

	// nativeCursor is where the agent's transcript was read up to when the
	// daemon last stopped writing to it; nativeCursorStale says live turns
	// came after it (history.go).
	nativeHistoryID   string
	nativeCursor      string
	nativeCursorStale bool

	// Checkpoint-driven durability state (B1/B3).
	lastCheckpoint *runtime.RunnerState
	pendingPersist bool
	urgentPersist  bool
	lastPersistAt  time.Time

	// Per-session serialization for SendMessage/reconfigure/wake, turns.jsonl,
	// the queue file, and durable disk writes.
	// Lock ordering: sendMu -> persistMu -> turnsMu -> queueMu -> mu.
	sendMu          sync.Mutex
	persistMu       sync.Mutex
	turnsMu         sync.Mutex
	queueMu         sync.Mutex
	persistedHolder string
	persistedSeq    uint64
	// persistedState is the RunnerState last written (under persistMu): while
	// a hand-back is held, other record writes keep it (persistSessionStateOpts).
	persistedState *runtime.RunnerState
	// Event consumer lifecycle synchronization.
	loopDone chan struct{}
}

// Env implements daemon.Environment (and OwnsInteraction) over headless
// runtime.Adapter implementations and a HolderManager.
type Env struct {
	id                string
	filesEnvID        string
	name              string
	stateDir          string
	holders           HolderManager
	host              *DaemonHost
	files             FileStore
	folders           folders.Browser
	policy            Policy
	team              TeamLimits
	idleTimeout       time.Duration
	stallMinutes      *int
	idleCheckInterval time.Duration
	liveTailInterval  time.Duration
	persistInterval   time.Duration
	importTimeout     time.Duration
	closeGraceTimeout time.Duration
	maxSendBytes      int64
	reconnectBackoff  []time.Duration
	listChanges       func(ctx context.Context, cwd string) (*pb.ChangeList, error)
	listFiles         func(ctx context.Context, cwd, query string) (*pb.FileList, error)
	resolveWorkspace  func(ctx context.Context, cwd string) (string, string)
	teamGuide         func(role pb.SessionRole) string
	prepareMCP        func(context.Context, pb.SessionRole, string) *runtime.MCPConfig
	now               func() time.Time
	log               *slog.Logger

	adapters  map[runtime.Kind]runtime.Adapter
	launchers []runtime.LauncherConfig

	// Lock ordering: notifyMu -> mu (never mu -> notifyMu).
	// notifyMu serializes uplink notifications so Attach delivers EnvUpdate ->
	// replay ItemsReports -> SessionsReport -> InteractionOpened without live
	// interleaving (B15).
	notifyMu sync.Mutex

	// Serializes Git mutations and the ownership transition for ended
	// worktrees. Never hold it when notifying the hub.
	worktreeMu sync.Mutex

	mu           sync.Mutex
	uplink       Uplink
	workerStarts map[string]string // reserved Worker slots by session key, guarded by mu
	// started is set once Start has restored every session (R5 #2). Until
	// then Attach only remembers the hub (pendingUplink, attachCursors) and
	// returns (R6 #2), and requests are refused: SessionsReport is the full
	// list, and the hub takes a session missing from it as gone. startedCh
	// closes when Start is done, reported or failed.
	started          bool
	startFailed      bool
	startedCh        chan struct{}
	startedOnce      sync.Once
	pendingUplink    Uplink
	attachCursors    []*pb.ItemCursor
	reported         []byte
	pendingContinued []*pb.DaemonSession
	sessions         map[string]*rtSession     // by current SessionID
	endedWorktrees   map[string]*SessionRecord // by SessionID, guarded by mu
	recentFolders    map[string]int64          // ended sessions' directories and last activity, guarded by mu
	byKey            map[string]*rtSession     // by SessionKey
	activeNative     map[string]string         // "<agent>:<native_id>" -> sessionKey (Rule 3 mutex)
	tokens           map[string]*rtSession     // session token -> session
	interactions     map[string]*pendingInteraction
	closedIx         map[string]time.Time // recently closed interaction IDs
	receipts         *effects.Journal
	watched          map[string]bool         // sessionID -> WatchLive on
	versions         map[runtime.Kind]string // probed versions for AgentInfo
	setup            *pb.SetupCheck
	shuttingDown     bool
	shutdownCh       chan struct{}
	shutdownOnce     sync.Once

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
	if cfg.PersistInterval <= 0 {
		cfg.PersistInterval = defaultPersistInterval
	}
	if cfg.ImportTimeout <= 0 {
		cfg.ImportTimeout = defaultImportTimeout
	}
	if cfg.CloseGraceTimeout <= 0 {
		cfg.CloseGraceTimeout = defaultCloseGraceTimeout
	}
	if cfg.MaxSendBytes <= 0 {
		cfg.MaxSendBytes = defaultMaxSendWireBytes
	}
	reconnectBackoff := slices.Clone(cfg.ReconnectBackoff)
	if len(reconnectBackoff) == 0 {
		reconnectBackoff = slices.Clone(defaultReconnectBackoff)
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
		filesEnvID:        cfg.FilesEnvID,
		name:              name,
		stateDir:          stateDir,
		holders:           cfg.Holders,
		host:              host,
		files:             cfg.Files,
		policy:            cfg.Policy,
		team:              cfg.Team,
		workerStarts:      map[string]string{},
		idleTimeout:       cfg.IdleTimeout,
		stallMinutes:      cfg.StallMinutes,
		idleCheckInterval: cfg.IdleCheckInterval,
		liveTailInterval:  cfg.LiveTailInterval,
		persistInterval:   cfg.PersistInterval,
		importTimeout:     cfg.ImportTimeout,
		closeGraceTimeout: cfg.CloseGraceTimeout,
		maxSendBytes:      cfg.MaxSendBytes,
		reconnectBackoff:  reconnectBackoff,
		listChanges:       cfg.ListChanges,
		listFiles:         cfg.ListFiles,
		resolveWorkspace:  resolveWS,
		teamGuide:         cfg.TeamGuide,
		prepareMCP:        cfg.PrepareMCP,
		now:               cfg.Now,
		log:               cfg.Log.With("env", id),
		adapters:          adapters,
		launchers:         launchers,
		sessions:          map[string]*rtSession{},
		endedWorktrees:    map[string]*SessionRecord{},
		byKey:             map[string]*rtSession{},
		activeNative:      map[string]string{},
		tokens:            map[string]*rtSession{},
		interactions:      map[string]*pendingInteraction{},
		closedIx:          map[string]time.Time{},
		receipts:          effects.New(stateDir, "messages"),
		watched:           map[string]bool{},
		versions:          map[runtime.Kind]string{},
		shutdownCh:        make(chan struct{}),
		startedCh:         make(chan struct{}),
	}, nil
}

// Host returns the runtime.Host backing this environment.
func (e *Env) Host() *DaemonHost { return e.host }

// ID returns this environment's ID ("runtime" by default, never "native").
func (e *Env) ID() string { return e.id }

// Capabilities returns the DaemonHello capabilities for this environment.
func (e *Env) Capabilities() []string {
	return []string{protocol.CapRuntime, protocol.CapLedger, protocol.CapLedgerSync, protocol.CapAddProject, protocol.CapStall}
}

// Info describes the headless runtime environment for DaemonHello / EnvUpdate.
func (e *Env) Info() *pb.EnvInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.infoLocked()
}

func (e *Env) infoLocked() *pb.EnvInfo {
	info := &pb.EnvInfo{
		EnvId:      e.id,
		FilesEnvId: e.filesEnvID,
		Name:       e.name,
		Os:         goruntime.GOOS,
		Arch:       goruntime.GOARCH,
		Status:     pb.EnvStatus_ENV_STATUS_ONLINE,
		HostKind:   "runtime",
		Caps:       slices.Clone(runtimeEnvCaps),
		Setup:      e.setup,
	}
	if e.team.CountSpawn != nil {
		info.Caps = append(info.Caps, protocol.EnvCapTeamLimits)
	}
	for kind, ad := range e.adapters {
		caps := ad.Caps()
		info.Agents = append(info.Agents, &pb.AgentInfo{
			Kind:    string(kind),
			Version: e.versions[kind],
			Actions: protocol.RuntimeEnvCapsToActions(caps),
			Caps:    protocol.RuntimeEnvCapsToProto(caps),
		})
	}
	slices.SortFunc(info.Agents, func(a, b *pb.AgentInfo) int { return strings.Compare(a.Kind, b.Kind) })
	info.Launchers = e.launcherListLocked().GetLaunchers()
	return info
}

// SetSetup updates EnvInfo.setup and pushes an EnvUpdate if attached.
func (e *Env) SetSetup(ctx context.Context, sc *pb.SetupCheck) {
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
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

// RefreshSetup runs passive Adapter.Probe across configured launchers, updates
// AgentInfo.version, constructs this environment's own SetupCheck (separate
// from herdr's SetupCheck), and reports EnvUpdate when attached (B10).
func (e *Env) RefreshSetup(ctx context.Context) *pb.SetupCheck {
	probes := e.ProbeAgents(ctx)
	sc := BuildSetupCheck(probes, e.now())
	e.SetSetup(ctx, sc)
	return sc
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
// auto-imports completed_unacked spools (H5), cleans up untracked holders (B2),
// restores sleeping sessions, and launches the idle-release reaper (R7).
func (e *Env) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return nil
	}
	e.wg.Add(1)
	e.mu.Unlock()
	defer e.wg.Done()
	defer e.startedOnce.Do(func() { close(e.startedCh) })

	startCtx, startCancel := context.WithCancel(ctx)
	defer startCancel()
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-e.shutdownCh:
			startCancel()
		case <-stopWatch:
		}
	}()

	records, err := loadSessionRecords(e.stateDir, e.log)
	if err != nil {
		// Never report an empty session list for records that are there
		// but unreadable: the hub would take every session as gone.
		e.mu.Lock()
		e.startFailed = true
		e.mu.Unlock()
		return fmt.Errorf("runtimeenv: load sessions: %w", err)
	}
	byHolder := map[string]*SessionRecord{}
	byKey := map[string]*SessionRecord{}
	for _, rec := range records {
		if rec.Closed && rec.Worktree != nil && rec.State.HolderID == "" {
			continue
		}
		if rec.State.HolderID != "" {
			byHolder[rec.State.HolderID] = rec
		}
		if rec.SessionKey != "" {
			byKey[rec.SessionKey] = rec
		}
	}

	surviving, scanErr := e.holders.Scan(startCtx)
	if scanErr != nil {
		// B6b: when Scan fails we do not know which holders are still alive;
		// preserve existing session records instead of deleting them.
		e.log.Warn("holder scan failed; preserving existing session records", "err", scanErr)
	}
	matchedKeys := map[string]bool{}
	scanned := map[string]bool{}
	for _, h := range surviving {
		scanned[h.HolderID] = true
	}
	var untracked []SurvivingHolder

	for _, h := range surviving {
		if startCtx.Err() != nil {
			break
		}
		rec := byHolder[h.HolderID]
		if rec == nil && h.SessionKey != "" {
			rec = byKey[h.SessionKey]
		}
		if rec == nil {
			// B2 / R4 #4: collect untracked holders to clean up concurrently so
			// a wedged untracked holder never stalls Start.
			untracked = append(untracked, h)
			continue
		}
		matchedKeys[rec.SessionKey] = true
		ad := e.adapters[rec.State.Ref.Agent]
		if rec.Faulted || rec.AttachAttempts >= maxAttachAttemptsBeforeFault {
			// Cross-process panic circuit breaker (#4): isolate sessions that
			// previously panicked or crashed twice during Attach before reaching
			// a persisted checkpoint, so launchd/service restarts never crash-loop.
			reason := rec.FaultErr
			if !rec.Faulted {
				rec.Faulted = true
				reason = "repeated crash while attaching session"
				rec.FaultErr = reason
				_ = migrateLegacyTurns(e.stateDir, rec)
				_ = saveSessionRecord(e.stateDir, rec)
			}
			e.registerDegradedSession(ad, rec, h.HolderID, reason, true)
			continue
		}
		if ad == nil {
			e.log.Warn("no adapter for surviving session", "agent", rec.State.Ref.Agent, "session", rec.SessionID)
			if h.Alive {
				e.registerDegradedSession(nil, rec, h.HolderID, "adapter unavailable", false)
			}
			continue
		}
		if h.Alive {
			if err, panicked := e.safeAttachLiveHolder(startCtx, ad, rec, h); err != nil {
				e.log.Warn("attach to surviving holder failed", "holder", h.HolderID, "session", rec.SessionID, "err", err, "panicked", panicked)
				s := e.registerDegradedSession(ad, rec, h.HolderID, err.Error(), panicked)
				if panicked {
					e.persistSessionState(s, rec.State)
				} else {
					e.startReconnect(s, h.HolderID)
				}
			}
		} else if h.CompletedUnacked {
			if err, panicked := e.safeImportCompletedSpool(startCtx, ad, rec, h); err != nil {
				e.log.Warn("import completed_unacked spool failed", "holder", h.HolderID, "session", rec.SessionID, "err", err, "panicked", panicked)
				if panicked {
					s := e.registerDegradedSession(ad, rec, h.HolderID, err.Error(), true)
					e.persistSessionState(s, rec.State)
				}
			}
		} else {
			_ = e.holders.Cleanup(startCtx, h.HolderID)
		}
	}

	// Run untracked holder cleanups concurrently (R4 #4). Wait briefly for
	// responsive holders so normal restarts finish cleanup before Start returns,
	// while any wedged untracked holder continues tearing down in the background.
	if len(untracked) > 0 {
		var cleanWG sync.WaitGroup
		for _, uh := range untracked {
			e.mu.Lock()
			if e.shuttingDown {
				e.mu.Unlock()
				break
			}
			e.wg.Add(1)
			cleanWG.Add(1)
			e.mu.Unlock()
			go func(h SurvivingHolder) {
				defer e.wg.Done()
				defer cleanWG.Done()
				cctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan struct{})
				defer close(done)
				go func() {
					select {
					case <-e.shutdownCh:
						cancel()
					case <-done:
					}
				}()
				_ = e.cleanupUntrackedHolder(cctx, h)
			}(uh)
		}
		cleanDone := make(chan struct{})
		go func() {
			cleanWG.Wait()
			close(cleanDone)
		}()
		waitLimit := min(e.closeGraceTimeout, 1*time.Second)
		if waitLimit <= 0 {
			waitLimit = time.Second
		}
		select {
		case <-cleanDone:
		case <-time.After(waitLimit):
		case <-startCtx.Done():
		}
	}

	// Restore sleeping sessions (R7), faulted sessions, resumable post-reboot
	// sessions, and previously imported completed_unacked sessions waiting for hub Attach (H5).
	for _, rec := range records {
		if matchedKeys[rec.SessionKey] {
			continue
		}
		if rec.Faulted && !rec.Closed {
			ad := e.adapters[rec.State.Ref.Agent]
			e.registerDegradedSession(ad, rec, rec.State.HolderID, rec.FaultErr, true)
		} else if rec.Sleeping && !rec.Closed {
			ad := e.adapters[rec.State.Ref.Agent]
			if ad == nil {
				continue
			}
			s := e.sessionFromRecord(ad, rec)
			s.sleeping = true
			s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
			e.host.bindSessionKey(s.id, s.key)
			e.mu.Lock()
			e.sessions[s.id] = s
			e.byKey[s.key] = s
			if s.token != "" {
				e.tokens[s.token] = s
			}
			e.mu.Unlock()
		} else if rec.Closed && len(rec.BufferedItems) > 0 {
			// B6a: adapter may be nil (e.g. removed from config); sessionFromRecord
			// tolerates a nil adapter so buffered items can still flush to hub.
			ad := e.adapters[rec.State.Ref.Agent]
			s := e.sessionFromRecord(ad, rec)
			s.closed = true
			s.importing = true
			e.mu.Lock()
			e.sessions[s.id] = s
			e.byKey[s.key] = s
			e.mu.Unlock()
		} else if rec.Closed && rec.Worktree != nil {
			e.mu.Lock()
			e.endedWorktrees[rec.SessionID] = rec
			e.mu.Unlock()
		} else if !rec.Closed && scanErr == nil && startCtx.Err() == nil && !scanned[rec.State.HolderID] {
			// Holder vanished (e.g. machine reboot). Not when Start was cut
			// short (R6 #1): the loop above may have stopped before this
			// record's holder, which is then alive, and its record must stay
			// for the next start. If the adapter supports Resume
			// and the session has a real native ID, restore as sleeping instead of
			// discarding the user's session.
			ad := e.adapters[rec.State.Ref.Agent]
			if canResumeRecord(ad, rec) {
				s := e.sessionFromRecord(ad, rec)
				s.sleeping = true
				s.holderID = ""
				s.turnActive = false
				s.activeTurnID = ""
				s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
				e.host.bindSessionKey(s.id, s.key)
				e.mu.Lock()
				e.sessions[s.id] = s
				e.byKey[s.key] = s
				if s.token != "" {
					e.tokens[s.token] = s
				}
				st := e.buildDurableStateLocked(s)
				st.HolderID = ""
				e.mu.Unlock()
				e.persistSessionState(s, st)
			} else if rec.Worktree != nil {
				s := e.sessionFromRecord(ad, rec)
				e.mu.Lock()
				e.rememberEndedWorktreeLocked(s)
				e.mu.Unlock()
				e.removeSessionRecordFor(s)
			} else {
				_ = removeSessionRecord(e.stateDir, rec.SessionKey)
			}
		}
	}

	// The after-turn queues come back with their sessions: settle a head the
	// daemon was sending when it stopped, then send what is due.
	e.mu.Lock()
	var queued []*rtSession
	for _, s := range e.sessions {
		if len(s.queue) > 0 && !s.closed {
			queued = append(queued, s)
		}
	}
	e.mu.Unlock()
	for _, s := range queued {
		e.reconcileQueueOnStart(startCtx, s)
		e.kickDrain(s)
	}

	rctx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		cancel()
		return nil
	}
	e.reaperCancel = cancel
	e.reaperDone = make(chan struct{})
	e.mu.Unlock()
	go e.runIdleReaper(rctx)

	// R5 #2: every session is restored; from now on Attach reports at once
	// and requests are served. If the hub attached while Start ran in the
	// background (daemon R4 #4), report to it now: to the uplink it attached
	// last, with its cursors. notifyMu orders this against Attach and Detach.
	e.notifyMu.Lock()
	e.mu.Lock()
	e.started = true
	up := e.pendingUplink
	cursors := slices.Clone(e.attachCursors)
	e.pendingUplink = nil
	e.mu.Unlock()
	if up != nil {
		if err := e.attachLocked(startCtx, up, cursors); err != nil {
			// The hub link notices and attaches again.
			e.log.Warn("report to hub after start failed", "err", err)
		}
	}
	e.notifyMu.Unlock()
	return nil
}

// cleanupUntrackedHolder terminates/acknowledges or deletes a holder discovered
// on disk that has no corresponding SessionRecord (B2). Returns nil only when
// the holder has been confirmed exited and cleaned up.
func (e *Env) cleanupUntrackedHolder(ctx context.Context, h SurvivingHolder) error {
	cctx, cancel := context.WithTimeout(ctx, max(e.closeGraceTimeout, stopHolderTimeout))
	defer cancel()

	if stopper, ok := e.holders.(holderStopper); ok {
		if err := stopper.StopHolder(cctx, h.HolderID, true); err != nil {
			e.log.Warn("stop holder failed; preserving holder files", "holder", h.HolderID, "session_key", h.SessionKey, "err", err)
			return err
		}
		return nil
	}

	if h.Alive {
		e.log.Warn("terminating untracked live holder", "holder", h.HolderID, "session_key", h.SessionKey)
		tr, err := e.holders.Connect(cctx, h.HolderID, 0)
		if err != nil {
			e.log.Warn("connect untracked live holder failed; preserving holder files", "holder", h.HolderID, "err", err)
			return err
		}
		_ = tr.Terminate(cctx, true)
		var maxSeq uint64
		drainTimer := time.NewTimer(min(e.closeGraceTimeout, 2*time.Second))
		frames := tr.Frames()
	drainLoop:
		for {
			select {
			case f, ok := <-frames:
				if !ok {
					break drainLoop
				}
				if f.Seq > maxSeq {
					maxSeq = f.Seq
				}
				if f.Stream == runtime.StreamExit {
					break drainLoop
				}
			case <-drainTimer.C:
				break drainLoop
			case <-cctx.Done():
				break drainLoop
			}
		}
		drainTimer.Stop()
		if maxSeq > 0 {
			_ = tr.Ack(maxSeq)
		}
		_ = tr.Detach()
	} else {
		e.log.Warn("cleaning up untracked completed holder spool", "holder", h.HolderID, "session_key", h.SessionKey)
	}
	if err := e.holders.Cleanup(cctx, h.HolderID); err != nil {
		e.log.Warn("cleanup untracked holder failed", "holder", h.HolderID, "err", err)
		return err
	}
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
	hist := rec.HistoryID
	if hist == "" {
		hist = rec.State.HistoryID
	}
	if hist == "" {
		hist = rec.SessionKey
	}
	var caps runtime.Caps
	if ad != nil {
		caps = ad.Caps()
	}
	mentioned := make([]string, 0, min(len(rec.BufferedItems), maxMentionedItems))
	start := 0
	if len(rec.BufferedItems) > maxMentionedItems {
		start = len(rec.BufferedItems) - maxMentionedItems
	}
	for _, bi := range rec.BufferedItems[start:] {
		mentioned = append(mentioned, string(bi.Item))
	}
	turns := loadSessionTurns(e.stateDir, rec.SessionKey, rec.Turns)
	queue, qerr := loadSessionQueue(e.stateDir, rec.SessionKey)
	if qerr != nil {
		e.log.Warn("cannot read the after-turn queue; starting with an empty one", "session_key", rec.SessionKey, "err", qerr)
	}
	s := &rtSession{
		key:            rec.SessionKey,
		stall:          stall.New(e.stallMinutes),
		id:             sid,
		ref:            rec.State.Ref,
		adapter:        ad,
		launcher:       cloneLauncher(rec.State.Launcher),
		cwd:            rec.State.Cwd,
		workspaceName:  wsName,
		repo:           rec.Repo,
		worktree:       rec.Worktree,
		title:          rec.Title,
		options:        rec.State.Options,
		caps:           caps,
		historyID:      hist,
		token:          rec.SessionToken,
		role:           pb.SessionRole(rec.Role),
		ledgerCursor:   rec.LedgerCursor,
		parentSession:  rec.ParentSessionID,
		pendingPrompt:  e.restorePendingPrompt(rec.PendingPrompt, pb.SessionRole(rec.Role)),
		createdAt:      rec.CreatedAt,
		updatedAt:      rec.UpdatedAt,
		lastActivityAt: rec.LastActivityAt,
		hostStatus:     pb.HostStatus_HOST_STATUS_IDLE,
		turnActive:     rec.State.ActiveTurnID != "",
		activeTurnID:   rec.State.ActiveTurnID,
		sleeping:       rec.Sleeping,
		faulted:        rec.Faulted,
		faultErr:       rec.FaultErr,
		attachAttempts: rec.AttachAttempts,
		holderID:       rec.State.HolderID,
		itemCursor:     rec.ItemCursor,
		hubCursor:      rec.HubCursor,
		items:          slices.Clone(rec.BufferedItems),
		mentionedItems: mentioned,
		bgTasks:        map[string]runtime.BackgroundTask{},
		turns:          turns,
		legacyTurns:    slices.Clone(rec.Turns),
		lastCheckpoint: cloneRunnerState(&rec.State),
		persistedState: cloneRunnerState(&rec.State),
		queue:          queue,

		nativeHistoryID:   rec.NativeHistoryID,
		nativeCursor:      rec.NativeCursor,
		nativeCursorStale: rec.NativeCursorStale,
		sentSteers:        maps.Clone(rec.SentSteers),
		echo:              newEchoGate(rec.State.Ref.Agent),
	}
	for id, at := range rec.SentSteerIDs {
		if s.sentSteers == nil {
			s.sentSteers = map[string]sentSteer{}
		}
		if _, ok := s.sentSteers[id]; !ok {
			s.sentSteers[id] = sentSteer{At: at} // kept without its words
		}
	}
	if s.sentSteers != nil {
		capSentSteersLocked(s.sentSteers)
		// A steer whose hand-back reached the queue file before the stop is
		// done with: only the forgetting did not land.
		for _, q := range queue {
			delete(s.sentSteers, q.ClientMsgID)
		}
	}
	rebuildTurnIndexLocked(s)
	return s
}

func canResumeRecord(ad runtime.Adapter, rec *SessionRecord) bool {
	return ad != nil && rec != nil && ad.Caps().Resume &&
		rec.State.Ref.NativeID != "" && !isProvisionalID(rec.State.Ref.NativeID) &&
		!rec.Closed && !rec.Faulted
}

func (e *Env) safeAttachLiveHolder(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) (retErr error, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			retErr = fmt.Errorf("panic attaching holder %s: %v", h.HolderID, r)
			e.log.Error("panic during Start attach; isolating session", "holder", h.HolderID, "session", rec.SessionID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	return e.attachLiveHolder(ctx, ad, rec, h), false
}

func (e *Env) safeImportCompletedSpool(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) (retErr error, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			retErr = fmt.Errorf("panic importing spool %s: %v", h.HolderID, r)
			e.log.Error("panic during Start spool import; isolating session", "holder", h.HolderID, "session", rec.SessionID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	return e.importCompletedSpool(ctx, ad, rec, h), false
}

// registerDegradedSession puts an attach-failed or panicked session into memory
// with HOST_STATUS_UNKNOWN so it remains visible to the UI and can be retried
// or manually ended (without killing a still-running holder on startup).
func (e *Env) registerDegradedSession(ad runtime.Adapter, rec *SessionRecord, holderID, reason string, faulted bool) *rtSession {
	s := e.sessionFromRecord(ad, rec)
	s.runner = nil
	s.transport = nil
	if holderID != "" {
		s.holderID = holderID
	}
	s.sleeping = false
	s.closed = false
	s.turnActive = false
	s.activeTurnID = ""
	s.hostStatus = pb.HostStatus_HOST_STATUS_UNKNOWN
	s.attachFailed = !faulted
	s.faulted = faulted
	s.faultErr = reason
	e.host.bindSessionKey(s.id, s.key)

	now := e.now()
	e.mu.Lock()
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	// Review #7: degraded/faulted sessions whose holder may still be alive MUST
	// reserve activeNative so StartSession(resume) cannot open a second writer
	// on the same native session (Rule 3).
	if s.holderID != "" && s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) {
		e.activeNative[s.ref.SessionID()] = s.key
	}
	if s.token != "" {
		e.tokens[s.token] = s
	}
	for _, ev := range rec.PendingInteractions {
		if ev.ID == "" {
			continue
		}
		if ev.ExpiresAt != nil && !now.Before(*ev.ExpiresAt) {
			continue
		}
		pi := buildPendingInteraction(e.id, s.id, ev, now)
		e.interactions[pi.id] = pi
	}
	e.mu.Unlock()
	return s
}

func (e *Env) attachLiveHolder(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) error {
	// R4 #4: bound Connect and Attach so one wedged live holder never hangs Env.Start.
	connectTimeout := min(e.closeGraceTimeout, 5*time.Second)
	if connectTimeout <= 0 {
		connectTimeout = 5 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	rawTr, err := e.holders.Connect(cctx, h.HolderID, rec.State.LastSeq)
	if err != nil {
		return err
	}
	// R4 #6: migrate legacy embedded turns.jsonl BEFORE clearing rec.Turns.
	_ = migrateLegacyTurns(e.stateDir, rec)
	// Persist incremented AttachAttempts BEFORE invoking ad.Attach so an
	// unrecovered panic inside an adapter's own read goroutine trips the
	// cross-process circuit breaker on restart (#4).
	prevAttempts := rec.AttachAttempts
	rec.AttachAttempts = prevAttempts + 1
	_ = saveSessionRecord(e.stateDir, rec)

	// Wrap with minSeq = rec.State.LastSeq so any replayed frame <= LastSeq is
	// guaranteed discarded before reaching the adapter (H4).
	dt := newDurableTransport(rawTr, rec.State.LastSeq)
	runner, err := ad.Attach(cctx, e.host, dt, rec.State)
	if err != nil {
		_ = dt.Detach()
		// R4 #11: a normal Attach error is not a process crash; restore count.
		rec.AttachAttempts = prevAttempts
		_ = saveSessionRecord(e.stateDir, rec)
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
	s.connectedAt = e.now()
	if s.turnActive {
		s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
		s.stall.TurnStarted(s.connectedAt)
	} else {
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
	}
	s.sleeping = false
	s.connectSeq = rec.State.LastSeq
	s.attachHadActivity = false
	loopDone := make(chan struct{})
	s.loopDone = loopDone
	e.host.bindSessionKey(s.id, s.key)

	now := e.now()
	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		_ = dt.Detach()
		rec.AttachAttempts = prevAttempts
		_ = saveSessionRecord(e.stateDir, rec)
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	}
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	if s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) {
		e.activeNative[s.ref.SessionID()] = s.key
	}
	if s.token != "" {
		e.tokens[s.token] = s
	}
	// B4: re-register persisted pending interactions before event consumption so
	// Attach reports BLOCKED + open cards even before the adapter re-emits them.
	for _, ev := range rec.PendingInteractions {
		if ev.ID == "" {
			continue
		}
		if ev.ExpiresAt != nil && !now.Before(*ev.ExpiresAt) {
			continue
		}
		pi := buildPendingInteraction(e.id, s.id, ev, now)
		e.interactions[pi.id] = pi
	}
	if e.hasOpenInteractionLocked(s.id) {
		s.hostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
	}
	e.wg.Add(1)
	e.mu.Unlock()

	go e.consumeEvents(s, runner, dt, loopDone)
	return nil
}

// importCompletedSpool drains unacknowledged frames from an exited holder's
// spool (H5) with a bounded timeout (B6c) so finished turns are preserved for
// the hub and the completed spool is acknowledged and cleaned up (B2).
func (e *Env) importCompletedSpool(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) error {
	ictx, cancel := context.WithTimeout(ctx, e.importTimeout)
	defer cancel()

	rawTr, err := e.holders.Connect(ictx, h.HolderID, rec.State.LastSeq)
	if err != nil {
		return e.fallbackImportHistory(ictx, ad, rec, h)
	}
	_ = migrateLegacyTurns(e.stateDir, rec)
	prevAttempts := rec.AttachAttempts
	rec.AttachAttempts = prevAttempts + 1
	_ = saveSessionRecord(e.stateDir, rec)

	dt := newDurableTransport(rawTr, rec.State.LastSeq)
	runner, err := ad.Attach(ictx, e.host, dt, rec.State)
	if err != nil {
		_ = dt.Detach()
		rec.AttachAttempts = prevAttempts
		_ = saveSessionRecord(e.stateDir, rec)
		return e.fallbackImportHistory(ictx, ad, rec, h)
	}

	s := e.sessionFromRecord(ad, rec)
	s.runner = runner
	s.transport = dt
	s.holderID = h.HolderID
	s.caps = runner.Caps()
	s.sleeping = false
	s.importing = true
	e.host.bindSessionKey(s.id, s.key)

	e.mu.Lock()
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	e.mu.Unlock()

	// Drain synchronously with a bounded timeout (B6c) so a wedged adapter cannot
	// hang daemon startup (including herdr).
	var lastCP *runtime.RunnerState
	evCh := runner.Events()
	timedOut := false
	for evCh != nil {
		select {
		case ev, ok := <-evCh:
			if !ok {
				evCh = nil
				continue
			}
			if cp, isCP := ev.(runtime.CheckpointEvent); isCP {
				lastCP = cloneRunnerState(&cp.State)
				continue
			}
			e.handleEvent(ictx, s, runner, dt, ev)
		case <-ictx.Done():
			timedOut = true
			e.log.Warn("completed_unacked spool import timed out; detaching", "holder", h.HolderID, "session", s.id)
			_ = dt.Detach()
			// Drain remaining adapter events asynchronously so the adapter's
			// goroutine never blocks forever on a full Events() channel.
			go func(ch <-chan runtime.Event) {
				for range ch {
				}
			}(evCh)
			evCh = nil
		}
	}

	st := rec.State
	if lastCP != nil {
		st = *lastCP
	}
	// On timeout, NEVER advance LastSeq to dt.SeenSeq() ahead of unconsumed events.
	var finalSeq uint64
	if timedOut {
		finalSeq = st.LastSeq
	} else {
		finalSeq = max(st.LastSeq, dt.SeenSeq())
		st.LastSeq = finalSeq
	}

	// Review #11: preserve sleeping sessions whose idle-release exit frame had
	// not yet been Acked before crash (rec.Sleeping == true), as well as
	// post-reboot terminated holders (h.Terminated == true).
	restoreSleeping := !timedOut && (h.Terminated || rec.Sleeping) && canResumeRecord(ad, rec)

	e.mu.Lock()
	s.runner = nil
	s.transport = nil
	// R4 #11: neither a completed import nor an import timeout crashed the process;
	// clear attempts on completion and restore prevAttempts on timeout.
	if !timedOut {
		s.attachAttempts = 0
	} else {
		s.attachAttempts = prevAttempts
	}
	if restoreSleeping {
		// Machine reboot left holder StatusTerminated or idle release crashed
		// before final Ack; restore resumable session as sleeping.
		s.closed = false
		s.importing = false
		s.sleeping = true
		s.holderID = ""
		s.turnActive = false
		s.activeTurnID = ""
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		if s.token != "" {
			e.tokens[s.token] = s
		}
		st.HolderID = ""
	} else {
		s.closed = true
	}
	hasBuffered := len(s.items) > 0
	e.mu.Unlock()

	// H4: persist final LastSeq BEFORE calling CommitAck so Ack(seq) never
	// exceeds disk LastSeq even for completed_unacked spool imports.
	persistErr := e.persistSessionStateErr(s, st)
	if persistErr != nil {
		e.log.Warn("failed to persist completed spool checkpoint", "session", s.id, "seq", finalSeq, "err", persistErr)
	}

	if !timedOut {
		if persistErr == nil && finalSeq > 0 {
			_ = dt.CommitAck(finalSeq)
		}
		_ = dt.Detach()
		_ = e.holders.Cleanup(ctx, h.HolderID)
	}

	if !restoreSleeping && !hasBuffered {
		e.mu.Lock()
		e.removeSessionLocked(s)
		e.mu.Unlock()
		e.host.unbindSessionKey(s.id)
		if !timedOut {
			e.removeSessionRecordFor(s)
		}
	}
	return nil
}

func (e *Env) fallbackImportHistory(ctx context.Context, ad runtime.Adapter, rec *SessionRecord, h SurvivingHolder) error {
	// Review #12: when a post-reboot terminated holder or sleeping idle-release
	// record has an unreadable spool, still restore resumable sessions as sleeping.
	if (h.Terminated || rec.Sleeping) && canResumeRecord(ad, rec) {
		s := e.sessionFromRecord(ad, rec)
		s.sleeping = true
		s.closed = false
		s.importing = false
		s.holderID = ""
		s.turnActive = false
		s.activeTurnID = ""
		s.attachAttempts = 0
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		e.host.bindSessionKey(s.id, s.key)
		e.mu.Lock()
		e.sessions[s.id] = s
		e.byKey[s.key] = s
		if s.token != "" {
			e.tokens[s.token] = s
		}
		st := e.buildDurableStateLocked(s)
		st.HolderID = ""
		e.mu.Unlock()
		e.persistSessionState(s, st)
		_ = e.holders.Cleanup(ctx, h.HolderID)
		return nil
	}
	_ = e.holders.Cleanup(ctx, h.HolderID)

	if ad != nil && ad.Caps().ReadNativeHistory && rec.State.Ref.NativeID != "" {
		batch, err := ad.ReadHistory(ctx, e.storeHost(rec.State.Launcher), rec.State.Ref, rec.State.HistoryID, "")
		if err == nil && batch != nil && len(batch.Events) > 0 {
			s := e.sessionFromRecord(ad, rec)
			s.closed = true
			s.importing = true
			s.attachAttempts = 0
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
		if err != nil {
			e.log.Warn("fallback ReadHistory failed for unreadable spool", "session", rec.SessionID, "err", err)
		}
	}

	// Never drop a session from memory while leaving an orphaned record on disk:
	// keep buffered items in memory until hub Attach + ItemsAck, or delete the
	// stale record immediately when nothing remains to deliver.
	if len(rec.BufferedItems) > 0 {
		s := e.sessionFromRecord(ad, rec)
		s.closed = true
		s.importing = true
		s.attachAttempts = 0
		e.mu.Lock()
		e.sessions[s.id] = s
		e.byKey[s.key] = s
		e.mu.Unlock()
		e.persistSessionState(s, rec.State)
		return nil
	}
	_ = removeSessionRecord(e.stateDir, rec.SessionKey)
	return nil
}

// Shutdown detaches from all live holders cleanly without closing stdin or
// killing any running agent processes (Rule 5 / H4). Per A1/B1, it detaches
// FIRST so adapters stop reading frames, lets consumeEvents drain all buffered
// events up through CloseDetached, and persists each session's final
// CheckpointEvent.
func (e *Env) Shutdown(ctx context.Context) {
	e.mu.Lock()
	e.shuttingDown = true
	e.shutdownOnce.Do(func() { close(e.shutdownCh) })
	cancel := e.reaperCancel
	reaperDone := e.reaperDone
	var transports []*durableTransport
	for _, s := range e.byKey {
		if s.transport != nil {
			transports = append(transports, s.transport)
		}
	}
	e.mu.Unlock()

	if cancel != nil {
		cancel()
		if reaperDone != nil {
			select {
			case <-reaperDone:
			case <-ctx.Done():
			}
		}
	}

	// B1: Detach ONLY and Detach FIRST; never call runner.State() out of band,
	// never CloseStdin or Close on daemon shutdown/update!
	for _, dt := range transports {
		_ = dt.Detach()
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
// from the hub's cursors strictly before exposing the live uplink and reporting
// live/sleeping sessions and open cards (B15). Before Start has restored every
// session it only remembers up and cursors and waits: Start reports to the
// last such uplink when done, and Attach returns then (R5 #2). It returns
// early, reporting nothing, if ctx ends or the environment shuts down; if
// Start fails it returns without reporting.
func (e *Env) Attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) error {
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return e.attachLocked(ctx, up, cursors)
	}
	// Start is still restoring sessions (R5 #2, R6 #2): remember the hub and
	// return at once, so the hub link is never held up by a slow Start.
	// Nothing is reported until Start ends, then the full report goes to the
	// uplink attached last; the hub leaves the sessions alone until then.
	e.uplink = nil
	e.pendingUplink = up
	e.attachCursors = slices.Clone(cursors)
	e.reported = nil
	e.mu.Unlock()
	return nil
}

// attachLocked is Attach once Start is done. Caller holds notifyMu.
func (e *Env) attachLocked(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) error {
	byID := map[string]*pb.ItemCursor{}
	for _, c := range cursors {
		if c.GetEnvId() == e.id || c.GetEnvId() == "" {
			byID[c.GetSessionId()] = c
		}
	}

	type replayTarget struct {
		s      *rtSession
		hubCur uint64
	}
	var targets []replayTarget
	var importedDone []*rtSession

	e.mu.Lock()
	// B15: keep e.uplink == nil until EnvUpdate and replay ItemsReports have
	// been sent so concurrent session updates cannot overtake replayed items.
	e.uplink = nil
	e.attachCursors = slices.Clone(cursors)
	e.reported = nil
	info := e.infoLocked()
	for _, s := range e.sessions {
		var hubCur uint64
		if c := byID[s.id]; c != nil && (c.GetHistory() == "" || c.GetHistory() == s.historyID) {
			hubCur = parseCursor(c.GetCursor())
		}
		s.hubCursor = hubCur
		pruneSessionItemsLocked(s)
		targets = append(targets, replayTarget{s: s, hubCur: hubCur})
		// Only clean up imported closed sessions immediately if hub's initial
		// cursor already covers all buffered items; otherwise wait for ItemsAck.
		if s.closed && s.importing && len(s.items) == 0 {
			importedDone = append(importedDone, s)
		}
	}
	e.mu.Unlock()

	var replayReports []*pb.Envelope
	for _, t := range targets {
		if rep := e.buildReplayReport(ctx, t.s, t.hubCur); rep != nil {
			replayReports = append(replayReports, rep)
		}
	}

	if err := up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: info}}}); err != nil {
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
			e.host.unbindSessionKey(s.id)
			e.removeSessionRecordFor(s)
		}
	}

	// Now expose uplink and snapshot SessionsReport + open interaction cards.
	now := e.now()
	e.mu.Lock()
	e.uplink = up
	sessionsRep, continued := e.sessionsReportLocked()
	var openCards []*pb.Envelope
	for _, ix := range e.interactions {
		if ix.state == ixClosed || ix.proto == nil {
			continue
		}
		if ix.expiresAt != nil && !now.Before(*ix.expiresAt) {
			continue
		}
		openCards = append(openCards, &pb.Envelope{
			Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
				EnvId:       e.id,
				Interaction: proto.Clone(ix.proto).(*pb.Interaction),
			}},
		})
	}
	e.mu.Unlock()

	if err := e.sendSessionsReport(ctx, up, sessionsRep, continued); err != nil {
		return err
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
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.mu.Lock()
	e.uplink = nil
	e.pendingUplink = nil
	e.attachCursors = nil
	e.reported = nil
	clear(e.watched)
	e.mu.Unlock()
}

// pruneSessionItemsLocked discards buffered items already acknowledged by hub (B3).
// Items stay while the session has its provisional id: when the agent names
// its session the history can change without a rewrite, the hub then still
// keeps the stream under the old history, and the rewrite that replaces it
// (handleItemsAck) is built from this buffer, so it must still hold the
// start of the conversation.
func pruneSessionItemsLocked(s *rtSession) {
	if s.hubCursor == 0 || len(s.items) == 0 || isProvisionalID(s.ref.NativeID) {
		return
	}
	keep := 0
	for keep < len(s.items) && s.items[keep].Cursor <= s.hubCursor {
		keep++
	}
	if keep == 0 {
		return
	}
	if keep >= len(s.items) {
		s.items = nil
		return
	}
	rem := make([]bufferedItem, len(s.items)-keep)
	copy(rem, s.items[keep:])
	s.items = rem
}

// buildReplayReport constructs an ItemsReport for items after afterCursor.
// When buffer eviction at maxBufferedItems created a gap between afterCursor
// and the oldest retained item, it falls back to Adapter.ReadHistory or emits
// Rewritten: true with empty PrevCursor so hub never accepts a silent gap (B12).
func (e *Env) buildReplayReport(ctx context.Context, s *rtSession, afterCursor uint64) *pb.Envelope {
	e.mu.Lock()
	if afterCursor > s.itemCursor {
		e.mu.Unlock()
		return nil
	}
	hasGap := afterCursor < s.itemCursor && (len(s.items) == 0 || s.items[0].Cursor > afterCursor+1)
	sid := s.id
	hist := s.historyID
	cur := s.itemCursor
	ad := s.adapter
	ref := s.ref
	launcher := s.launcher
	options := s.options

	var buffered []*pb.Item
	lastCur := afterCursor
	for _, bi := range s.items {
		if bi.Cursor <= afterCursor {
			continue
		}
		it, err := decodeBufferedItem(bi)
		if err != nil {
			continue
		}
		buffered = append(buffered, it)
		lastCur = bi.Cursor
	}
	e.mu.Unlock()

	// Metadata-only reports do not advance the item cursor. Re-send settings
	// even at the same cursor so a lost report cannot hide session controls.
	meta := buildSessionMeta(runtime.SessionMetaEvent{
		Model:          options.Model,
		Effort:         options.Effort,
		PermissionMode: options.PermissionMode,
		SandboxMode:    options.SandboxMode,
	}, time.Time{})
	if !hasGap {
		if len(buffered) == 0 && meta == nil {
			return nil
		}
		return &pb.Envelope{
			Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
				EnvId:      e.id,
				SessionId:  sid,
				History:    hist,
				PrevCursor: formatCursor(afterCursor),
				Cursor:     formatCursor(lastCur),
				Items:      buffered,
				Meta:       meta,
			}},
		}
	}

	// B12: gap detected — try full native history first, otherwise rewrite with
	// surviving buffered items so hub replaces cleanly instead of silently gapping.
	if ad != nil && ad.Caps().ReadNativeHistory && ref.NativeID != "" {
		if batch, err := ad.ReadHistory(ctx, e.storeHost(launcher), ref, hist, ""); err == nil && batch != nil && len(batch.Events) > 0 {
			full, _ := e.translateHistory(ref.Agent, batch.Events)
			if len(full) > 0 {
				origHist := hist
				if batch.HistoryID != "" {
					hist = batch.HistoryID
				}
				newCur := max(cur, uint64(len(full)))
				e.mu.Lock()
				if s.historyID == origHist {
					s.historyID = hist
					if newCur > s.itemCursor {
						s.itemCursor = newCur
					}
				}
				e.mu.Unlock()
				return &pb.Envelope{
					Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
						EnvId:      e.id,
						SessionId:  sid,
						History:    hist,
						PrevCursor: "",
						Cursor:     formatCursor(newCur),
						Rewritten:  true,
						Items:      full,
						Meta:       meta,
					}},
				}
			}
		}
	}
	return &pb.Envelope{
		Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId:      e.id,
			SessionId:  sid,
			History:    hist,
			PrevCursor: "",
			Cursor:     formatCursor(cur),
			Rewritten:  true,
			Items:      buffered,
			Meta:       meta,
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
	cur := parseCursor(ack.GetCursor())
	ackHist := ack.GetHistory()

	e.mu.Lock()
	s := e.sessions[sid]
	if s == nil {
		e.mu.Unlock()
		return
	}
	// Ignore stale ItemsAck from a prior history namespace (e.g. before a full
	// rewrite). A resync from one is not stale: the hub still keeps the
	// stream under a history this session has since left (a report went out
	// before the agent named its session, which renames the history without
	// a rewrite). No report would ever follow it again, so replace it.
	foreign := ackHist != "" && s.historyID != "" && ackHist != s.historyID
	if foreign && !ack.GetResync() {
		e.mu.Unlock()
		return
	}
	// B3: prune buffered items <= acknowledged hub cursor. A foreign
	// stream's cursor says nothing about this history.
	if !foreign && (ack.GetResync() || cur > s.hubCursor) {
		s.hubCursor = cur
		pruneSessionItemsLocked(s)
	}
	resync := ack.GetResync()
	doneImport := s.closed && s.importing && len(s.items) == 0 && !resync
	if doneImport {
		e.removeSessionLocked(s)
	}
	e.mu.Unlock()

	if doneImport {
		e.host.unbindSessionKey(sid)
		e.removeSessionRecordFor(s)
		return
	}
	if !resync {
		return
	}
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.mu.Lock()
	up := e.uplink
	e.mu.Unlock()
	if up == nil {
		return
	}
	if foreign {
		if rep := e.buildReplayReport(ctx, s, 0); rep != nil {
			if ir := rep.GetItemsReport(); ir != nil {
				// A settings-only replay can rebind an empty stream. It
				// cannot replace a history the hub already has items for.
				if !ir.Rewritten && len(ir.Items) == 0 && (cur > 0 || ack.GetNextSeq() > 1) {
					return
				}
				ir.Rewritten, ir.PrevCursor = true, ""
			}
			_ = up.Notify(ctx, rep)
		}
		return
	}
	if rep := e.buildReplayReport(ctx, s, cur); rep != nil {
		_ = up.Notify(ctx, rep)
	}
}

// HandleRequest dispatches hub -> daemon requests for the runtime environment.
func (e *Env) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req == nil {
		return nil, protocol.Errorf(protocol.CodeInvalid, "请求内容为空")
	}
	if err := e.readyErr(); err != nil {
		return nil, err
	}
	switch b := req.Body.(type) {
	case *pb.Envelope_BrowseFolders:
		r, err := e.folders.Browse(ctx, b.BrowseFolders, e.policy.AllowedDirs, e.folderSources)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_FolderList{FolderList: r}}, err)
	case *pb.Envelope_CheckFolder:
		e.mu.Lock()
		machine := folders.MachineID(e.uplink)
		e.mu.Unlock()
		r, err := e.folders.Check(ctx, b.CheckFolder.GetDir(), e.policy.AllowedDirs, machine)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_FolderCheck{FolderCheck: r}}, err)
	case *pb.Envelope_StartSession:
		sum, err := e.startSession(ctx, b.StartSession)
		if b.StartSession.GetValidateFireKeeperSwap() || b.StartSession.GetValidateHeadlessMove() {
			return nil, err
		}
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: sum}}, err)
	case *pb.Envelope_RemoveWorktree:
		result, err := e.removeWorktree(ctx, b.RemoveWorktree)
		if result.GetDone() && err == nil {
			e.reportSessions(ctx)
		}
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_WorktreeResult{WorktreeResult: result}}, err)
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
			return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未配置文件服务")
		}
		// B9: store uploaded attachments under the session's immutable key so
		// provisional -> canonical SessionBound renames keep them inside ExtraReadDirs.
		put := b.PutFile
		if sid := put.GetSession().GetSessionId(); sid != "" {
			e.mu.Lock()
			s := e.sessions[sid]
			e.mu.Unlock()
			if s != nil {
				cloned := proto.Clone(put).(*pb.PutFile)
				cloned.Session.SessionId = s.key
				put = cloned
			}
		}
		have, err := e.files.Put(put)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_FileState{FileState: &pb.FileState{Have: have}}}, mapRuntimeErrorLog(e.log, err))
	case *pb.Envelope_ReadBlob:
		if e.files == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未配置文件服务")
		}
		p, err := e.files.Read(b.ReadBlob)
		return wrapEnv(&pb.Envelope{Body: &pb.Envelope_BlobPart{BlobPart: p}}, mapRuntimeErrorLog(e.log, err))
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
		return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话运行在无终端模式，不支持终端操作")
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "当前环境不支持这个请求")
}

// readyErr refuses requests until Start has restored every session: before
// that the session table is partial (R5 #2).
func (e *Env) readyErr() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.started:
		return nil
	case e.shuttingDown:
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	case e.startFailed:
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvStartFailed)
	default:
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvStarting)
	}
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

func (e *Env) findLauncher(name, agent, resumeID string, role pb.SessionRole) (runtime.LauncherConfig, bool) {
	for _, l := range e.launchers {
		if l.Name == name && name != "" {
			return cloneLauncher(l), true
		}
	}
	fallbackAgent := agent
	if fallbackAgent == "" && name == "" {
		if prefix, _, ok := strings.Cut(resumeID, ":"); ok {
			fallbackAgent = prefix
		}
	}
	if fallbackAgent != "" {
		for _, l := range e.launchers {
			if string(l.Agent) == fallbackAgent {
				return cloneLauncher(l), true
			}
		}
	}
	if name == "" && agent == "" && role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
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
		return nil, protocol.Errorf(protocol.CodeForbidden, "这台电脑禁止新建会话")
	}
	validateMove := m.GetValidateHeadlessMove()
	if m.GetWorktree() != nil && (m.GetValidateFireKeeperSwap() || validateMove) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "预检不能新建工作树")
	}
	if (m.GetValidateFireKeeperSwap() || validateMove) && e.policy.DisableSend {
		return nil, protocol.Errorf(protocol.CodeForbidden, "这台电脑禁止发送消息")
	}
	l, ok := e.findLauncher(m.GetLauncher(), m.GetAgent(), m.GetResumeAgentSessionId(), m.GetRole())
	if !ok {
		if m.GetLauncher() == "" {
			return nil, protocol.Errorf(protocol.CodeInvalid, "这台电脑上没有可用的启动配置")
		}
		return nil, protocol.Errorf(protocol.CodeInvalid, "这台电脑上没有启动配置 %s", m.GetLauncher())
	}
	ad := e.adapters[l.Agent]
	if ad == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未启用 %s", l.Agent)
	}
	cwd := m.GetCwd()
	useMemoryDir := m.GetRole() == pb.SessionRole_SESSION_ROLE_FIRE_KEEPER && cwd == ""
	if useMemoryDir {
		cwd = filepath.Join(e.host.homeDir, "fire-keeper")
	}
	cwd = filepath.Clean(cwd)
	if !filepath.IsAbs(cwd) || !e.policy.DirAllowed(cwd) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "这台电脑不允许在该目录新建会话")
	}
	for _, opt := range []string{m.GetModel(), m.GetEffort(), m.GetPermissionMode(), m.GetSandboxMode()} {
		if !validOptionToken(opt) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "选项参数无效")
		}
	}
	for _, at := range m.GetAttachments() {
		if !protocol.ValidBlobID(at.GetBlobId()) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "附件编号无效")
		}
	}
	if useMemoryDir && !validateMove {
		if err := ensureFireKeeperMemory(cwd); err != nil {
			e.log.Warn("cannot open Fire Keeper memory directory", "err", err)
			return nil, protocol.Errorf(protocol.CodeForbidden, "无法打开 Fire Keeper 的记忆目录")
		}
	}
	if m.GetValidateFireKeeperSwap() {
		if m.GetRole() != pb.SessionRole_SESSION_ROLE_FIRE_KEEPER || m.GetLauncher() == "" {
			return nil, protocol.Errorf(protocol.CodeInvalid, "请选择 Fire Keeper 的启动配置")
		}
		if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
			return nil, protocol.Errorf(protocol.CodeForbidden, "无法打开 Fire Keeper 的记忆目录")
		}
		return nil, nil
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return nil, protocol.Errorf(protocol.CodeForbidden, "这台电脑无法打开该工作目录")
	}

	resumeNative := m.GetResumeAgentSessionId()
	if prefix, rest, cut := strings.Cut(resumeNative, ":"); cut && prefix == string(l.Agent) {
		resumeNative = rest
	}
	if resumeNative == "" && m.GetResumeAgentSessionId() != "" {
		return nil, protocol.Errorf(protocol.CodeInvalid, "要恢复的会话编号无效")
	}
	if resumeNative != "" && !ad.Caps().Resume {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "%s 不支持恢复历史会话", l.Agent)
	}
	if validateMove {
		if resumeNative == "" {
			return nil, nil
		}
		return nil, e.validateHeadlessResume(ctx, ad, l, cwd, resumeNative)
	}

	if resumeNative != "" && e.team.Disabled && m.GetRole() >= pb.SessionRole_SESSION_ROLE_KEEPER &&
		m.GetRole() <= pb.SessionRole_SESSION_ROLE_WORKER {
		m = proto.CloneOf(m)
		m.Role, m.ParentPaneId = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, ""
	}

	key := "s_" + randomHex(12)
	release, err := e.reserveTeamStart(m, key)
	if err != nil {
		return nil, err
	}
	defer release()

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
		e.worktreeMu.Lock()
		e.mu.Lock()
		if existing := e.sessions[canonical]; existing != nil && existing.sleeping {
			// Wake our own sleeping session cleanly.
			e.mu.Unlock()
			e.worktreeMu.Unlock()
			if m.GetWorktree() != nil {
				return nil, protocol.Errorf(protocol.CodeInvalid, "恢复休眠会话时不能新建工作树")
			}
			existing.sendMu.Lock()
			defer existing.sendMu.Unlock()
			if err := e.wakeSessionLocked(ctx, existing, opts); err != nil {
				return nil, mapRuntimeErrorLog(e.log, err)
			}
			return e.sessionSummary(existing), nil
		}
		if _, inUse := e.activeNative[canonical]; inUse {
			e.mu.Unlock()
			e.worktreeMu.Unlock()
			return nil, mapRuntimeErrorLog(e.log, runtime.ErrSessionInUse)
		}
		// Reserve the native session ID while Open is in flight to block races.
		prior := e.endedWorktrees[canonical]
		if prior != nil {
			key = prior.SessionKey
		}
		e.activeNative[canonical] = key
		e.mu.Unlock()
		e.worktreeMu.Unlock()

		s, err := e.openStartedSession(ctx, ad, l, key, cwd, resumeNative, opts, m, prior)
		if err != nil {
			e.mu.Lock()
			if e.activeNative[canonical] == key {
				delete(e.activeNative, canonical)
			}
			e.mu.Unlock()
			return nil, err
		}
		// B8a: if Open returned a different native SessionID than requested,
		// release the stale reservation on canonical.
		if s.ref.SessionID() != canonical {
			e.mu.Lock()
			if e.activeNative[canonical] == key {
				delete(e.activeNative, canonical)
			}
			e.mu.Unlock()
		}
		return e.sessionSummary(s), nil
	}

	s, err := e.openStartedSession(ctx, ad, l, key, cwd, "", opts, m, nil)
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
	worktree *sessionWorktree,
) (*rtSession, error) {
	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return nil, refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	}
	e.wg.Add(1)
	e.mu.Unlock()
	defer e.wg.Done()

	provisionalID := string(l.Agent) + ":pending-" + randomHex(8)
	initialID := provisionalID
	if resumeNativeID != "" {
		initialID = runtime.SessionRef{Agent: l.Agent, NativeID: resumeNativeID}.SessionID()
	}
	token := randomHex(16)
	guide := shareManual
	role := m.GetRole()
	teamResume := role == pb.SessionRole_SESSION_ROLE_KEEPER || role == pb.SessionRole_SESSION_ROLE_LEADER
	withContext := resumeNativeID == "" || teamResume
	if withContext {
		guide = e.toolManuals(role)
	}
	cursor := ""
	if withContext && forkFrom == nil && role != pb.SessionRole_SESSION_ROLE_FIRE_KEEPER {
		if background := e.projectContext(ctx, cwd, false, ""); background != nil && background.GetBrief() != "" {
			projectGuide := projectBriefHeader + background.GetBrief()
			guide = joinPendingPrompt(guide, projectGuide)
			if role == pb.SessionRole_SESSION_ROLE_KEEPER {
				cursor = background.GetLastId()
			}
		}
	}

	// B9: key the attachment inbox by the immutable sessionKey so ExtraReadDirs
	// stays valid across provisional -> canonical SessionBound renames.
	var extraDirs []string
	if e.files != nil {
		if dir := e.files.InboxDir(sessionKey); dir != "" {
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

	mcp := e.sessionMCP(ctx, ad.Kind(), m.GetRole(), sessionKey)
	registered := false
	defer func() { removeUnregisteredMCP(mcp, registered) }()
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
		MCP:                    mcp,
	}
	runner, err := ad.Open(ctx, e.host, req)
	if err != nil {
		return nil, mapRuntimeErrorLog(e.log, err)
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
	holderID := runner.HolderID()
	if holderID == "" {
		holderID = capturedHolderID
	}
	if !isProvisionalID(ref.NativeID) {
		e.mu.Lock()
		owner, taken := e.activeNative[sid]
		if taken && owner != sessionKey {
			e.mu.Unlock()
			e.abortUnregisteredRunner(ctx, runner, capturedDT, holderID)
			return nil, mapRuntimeErrorLog(e.log, runtime.ErrSessionInUse)
		}
		e.activeNative[sid] = sessionKey
		e.mu.Unlock()
	}

	workspaceDir := cwd
	if worktree != nil {
		workspaceDir = worktree.RepoRoot
	}
	wsName, repo := e.resolveWorkspace(ctx, workspaceDir)
	if m != nil && m.GetWorkspace() != "" {
		wsName = m.GetWorkspace()
	}
	if wsName == "" {
		wsName = filepath.Base(workspaceDir)
	}

	histID := sessionKey
	caps := runner.Caps()
	pendingPrompt := ""
	if !caps.AppendSystemPrompt {
		pendingPrompt = guide
	}
	title := ""
	if m != nil && m.GetTaskTitle() != "" {
		title = m.GetTaskTitle()
	}
	parent := m.GetParentPaneId()

	loopDone := make(chan struct{})
	s := &rtSession{
		key:            sessionKey,
		stall:          stall.New(e.stallMinutes),
		id:             sid,
		ref:            ref,
		adapter:        ad,
		launcher:       l,
		cwd:            cwd,
		workspaceName:  wsName,
		repo:           repo,
		worktree:       worktree,
		title:          title,
		options:        opts,
		caps:           caps,
		historyID:      histID,
		token:          token,
		role:           role,
		parentSession:  parent,
		pendingPrompt:  pendingPrompt,
		ledgerCursor:   cursor,
		createdAt:      now,
		updatedAt:      now,
		lastActivityAt: now,
		hostStatus:     pb.HostStatus_HOST_STATUS_IDLE,
		runner:         runner,
		transport:      capturedDT,
		holderID:       holderID,
		bgTasks:        map[string]runtime.BackgroundTask{},
		turnByID:       map[string]int{},
		loopDone:       loopDone,
		echo:           newEchoGate(ref.Agent),
	}

	// B1: persist initial state at LastSeq 0 without Acking out of band.
	initState := runtime.RunnerState{
		Version:   sessionStateVersion,
		Ref:       ref,
		HolderID:  holderID,
		Launcher:  cloneLauncher(l),
		Cwd:       cwd,
		Options:   opts,
		HistoryID: histID,
	}
	if worktree != nil {
		e.worktreeMu.Lock()
		if err := e.persistSessionStateErr(s, initState); err != nil {
			e.worktreeMu.Unlock()
			e.mu.Lock()
			if e.activeNative[sid] == sessionKey {
				delete(e.activeNative, sid)
			}
			e.mu.Unlock()
			e.abortUnregisteredRunner(ctx, runner, capturedDT, holderID)
			e.log.Warn("failed to persist worktree session", "err", err)
			return nil, protocol.Errorf(protocol.CodeInternal, "无法保存工作树会话")
		}
	}

	e.host.bindSessionKey(s.id, s.key)
	e.mu.Lock()
	if e.shuttingDown {
		if e.activeNative[sid] == sessionKey {
			delete(e.activeNative, sid)
		}
		e.mu.Unlock()
		e.host.unbindSessionKey(s.id)
		if worktree != nil {
			e.undoWorktreeRegistration(initialID, sessionKey)
			e.worktreeMu.Unlock()
			e.abortUnregisteredRunner(ctx, runner, capturedDT, holderID)
		} else if capturedDT != nil {
			_ = capturedDT.Detach()
		}
		return nil, refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	}
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	e.tokens[s.token] = s
	e.wg.Add(1)
	registered = true
	if worktree != nil {
		delete(e.endedWorktrees, initialID)
	}
	e.mu.Unlock()
	if worktree != nil {
		e.worktreeMu.Unlock()
	} else {
		e.persistSessionState(s, initState)
	}

	if resumeNativeID != "" && forkFrom == nil && m != nil {
		// Importing an existing native session: its history first, before
		// any live event (contract v4).
		e.importNativeHistory(ctx, s)
	}

	go e.consumeEvents(s, runner, capturedDT, loopDone)

	e.reportSessions(ctx)

	// Adopt uploads at launch, before the hub can send a deferred Worker prompt.
	if e.files != nil && len(m.GetAttachments()) > 0 {
		e.files.Adopt(s.key, m.GetAttachments())
	}
	if !m.GetDeferFirstMessage() && (strings.TrimSpace(m.GetPrompt()) != "" || len(m.GetAttachments()) > 0) {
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
	if e.shuttingDown {
		e.mu.Unlock()
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	}
	if !s.sleeping && s.runner != nil {
		e.mu.Unlock()
		return nil
	}
	e.wg.Add(1)
	defer e.wg.Done()
	canonical := s.ref.SessionID()
	if owner, inUse := e.activeNative[canonical]; inUse && owner != s.key {
		e.mu.Unlock()
		return runtime.ErrSessionInUse
	}
	e.activeNative[canonical] = s.key
	opts := s.options
	mergeSessionOptions(&opts, overrideOpts)
	ad := s.adapter
	l := s.launcher
	cwd := s.cwd
	key := s.key
	sid := s.id
	tok := s.token
	role := s.role
	if tok == "" {
		tok = randomHex(16)
		s.token = tok
		e.tokens[tok] = s
	}
	e.mu.Unlock()

	var extraDirs []string
	if e.files != nil {
		if dir := e.files.InboxDir(key); dir != "" {
			extraDirs = append(extraDirs, dir)
		}
	}

	// Someone may have continued the session in a terminal while it slept.
	e.catchUpNativeHistory(ctx, s)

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

	mcp := e.sessionMCP(ctx, ad.Kind(), role, key)
	registered := false
	defer func() { removeUnregisteredMCP(mcp, registered) }()
	runner, err := ad.Open(ctx, e.host, runtime.OpenReq{
		SessionKey:             key,
		Launcher:               l,
		Cwd:                    cwd,
		ResumeNativeID:         s.ref.NativeID,
		Options:                opts,
		AppendSystemPrompt:     e.toolManuals(role),
		ExtraReadDirs:          extraDirs,
		AllowBypassPermissions: opts.PermissionMode == "bypassPermissions",
		MCP:                    mcp,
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
	now := e.now()
	loopDone := make(chan struct{})

	e.mu.Lock()
	if e.shuttingDown {
		if e.activeNative[canonical] == key {
			delete(e.activeNative, canonical)
		}
		e.mu.Unlock()
		if capturedDT != nil {
			_ = capturedDT.Detach()
		}
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	}
	s.runner = runner
	registered = true
	s.transport = capturedDT
	s.holderID = holderID
	s.caps = runner.Caps()
	s.options = opts
	s.sleeping = false
	s.attachFailed = false
	s.faulted = false
	s.faultErr = ""
	s.faultedRetryPending = false
	s.releasingIdle = false
	s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
	s.updatedAt = now
	s.lastActivityAt = now
	s.loopDone = loopDone
	s.lastCheckpoint = nil
	s.pendingPersist = false
	s.urgentPersist = false
	s.lastPersistAt = time.Time{}
	initState := runtime.RunnerState{
		Version:   sessionStateVersion,
		Ref:       s.ref,
		HolderID:  holderID,
		Launcher:  cloneLauncher(l),
		Cwd:       cwd,
		Options:   opts,
		HistoryID: s.historyID,
		LastSeq:   0,
	}
	e.wg.Add(1)
	e.mu.Unlock()

	e.host.bindSessionKey(s.id, s.key)
	// Reset persisted holder tracking for the fresh holder sequence space.
	s.persistMu.Lock()
	s.persistedHolder = ""
	s.persistedSeq = 0
	s.persistedState = nil
	s.persistMu.Unlock()
	e.persistSessionState(s, initState)

	go e.consumeEvents(s, runner, capturedDT, loopDone)
	e.reportSessions(ctx)
	return nil
}

// sendMessage sends a user prompt to a live or sleeping session, honoring
// Rule 2 (Caps honesty), Rule 6 (durable client_msg_id receipts, never caching
// unwritten refusals), A3 (one-shot retry on DispositionNotThisTurn), and
// R7 (transparent auto-resume from sleeping).
func (e *Env) sendMessage(ctx context.Context, m *pb.SendMessage) (*pb.SendResult, error) {
	return e.receipts.Send(ctx, m.GetSession().GetSessionId(), m.GetClientMsgId(), func() (*pb.SendResult, error) { return e.sendOnce(ctx, m) })
}

func (e *Env) sendOnce(ctx context.Context, m *pb.SendMessage) (*pb.SendResult, error) {
	if e.policy.DisableSend {
		return nil, protocol.Errorf(protocol.CodeForbidden, "这台电脑禁止发送消息")
	}
	if strings.TrimSpace(m.GetText()) == "" && len(m.GetAttachments()) == 0 {
		return nil, protocol.Errorf(protocol.CodeInvalid, "消息不能为空")
	}
	if len(m.GetImages()) > 0 {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "请以附件形式发送图片")
	}

	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "找不到这个会话")
	}

	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	msgID := m.GetClientMsgId()

	// R7 / #4: transparently wake sleeping session or retry degraded/faulted attach before sending.
	e.mu.Lock()
	isSleeping := s.sleeping
	isClosed := s.closed
	isEnding := s.ending
	// R5 #3: a faulted session is refused only while nothing is attached:
	// once a retry attached a runner, sends go through even though the
	// breaker stays armed on disk until the first checkpoint.
	hasRunner := s.runner != nil
	isFaulted := s.faulted && !hasRunner
	retryAttach := !isSleeping && !isClosed && !hasRunner && s.holderID != "" && s.adapter != nil
	e.mu.Unlock()
	if isClosed {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话已结束")
	}
	if isEnding {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionEnding)
	}
	if isSleeping {
		if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
			return nil, mapRuntimeErrorLog(e.log, err)
		}
	} else if retryAttach {
		if err := e.reattachSessionLocked(ctx, s, isFaulted); err != nil {
			e.log.Warn("sendMessage reattach failed", "session", sid, "faulted", isFaulted, "err", err)
			if errors.Is(err, runtime.ErrSessionClosed) {
				return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话已结束")
			}
			var pe *protocol.Error
			if errors.As(err, &pe) {
				return nil, err
			}
			return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionReachLater)
		}
		// If reattach discovered the holder had died and transitioned the
		// resumable session to sleeping, wake it cleanly right away.
		e.mu.Lock()
		nowSleeping := s.sleeping
		nowClosed := s.closed
		e.mu.Unlock()
		if nowClosed {
			return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话已结束")
		}
		if nowSleeping {
			if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
				return nil, mapRuntimeErrorLog(e.log, err)
			}
		}
	} else if isFaulted {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionFaulted)
	}

	e.mu.Lock()
	runner := s.runner
	caps := s.caps
	busy := s.turnActive
	// Queued messages go first, and a card still open holds the next turn:
	// both make an after_turn message wait in the local queue.
	mustWait := busy || len(s.queue) > 0 || e.hasOpenInteractionLocked(s.id)
	fireKeeper := s.role == pb.SessionRole_SESSION_ROLE_FIRE_KEEPER
	pendingPrompt := pendingPromptFor(s.pendingPrompt, m.GetText())
	sessionKey := s.key
	e.mu.Unlock()
	if runner == nil {
		return nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话未在运行")
	}

	// Resolve delivery mode and enforce Rule 2 (Caps honesty). A client that
	// leaves it empty gets after_turn for every agent (contract v4): the
	// message waits in RuntimeEnv's queue while the agent works and is sent
	// at once otherwise. after_turn never reaches the adapter.
	when := runtime.TurnWhen(m.GetDelivery())
	if when == "" {
		when = whenAfterTurn
	}
	queueIt := false
	afterTurn := when == whenAfterTurn
	if fireKeeper && mustWait && when == runtime.WhenNowIfIdle {
		return nil, refused(pb.Refusal_REFUSAL_BUSY, "会话正在工作或等待回复")
	}
	switch when {
	case whenAfterTurn:
		queueIt = mustWait
		if !queueIt {
			when = runtime.WhenNowIfIdle
		}
	default:
		if !caps.SupportsWhen(when) {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持这种发送方式")
		}
	}

	atts, err := e.resolveAttachments(sessionKey, m.GetAttachments())
	if err != nil {
		return nil, err
	}
	if len(atts) > 0 && when == runtime.WhenSteer && !caps.SteerWithAttachments {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持在工作时带附件插话，请等这一轮做完再发")
	}

	text := m.GetText()
	if pendingPrompt != "" {
		text = joinPendingPrompt(pendingPrompt, text)
	}
	ledgerCursor := ""
	if !queueIt && when == runtime.WhenNowIfIdle {
		text, ledgerCursor = e.ledgerTurn(ctx, s, m.GetText(), text, atts)
	}

	// Review #16 / R3 #5: reject messages whose estimated encoded wire size exceeds
	// maxSendBytes (default 6 MiB, below holder's 8 MiB InputQueueBytes) BEFORE
	// writing so oversized prompts/images fail fast with a clear Chinese message.
	if est := e.estimateSendWireBytes(sessionKey, text, atts); est > e.maxSendBytes {
		e.log.Warn("rejected oversized message before write", "session", sid, "estimated_bytes", est, "limit_bytes", e.maxSendBytes)
		if hasImageAttachment(atts) {
			return nil, protocol.Errorf(protocol.CodeInvalid, "这条消息太大，发不出去。图片少放几张或压缩一下再发。")
		}
		return nil, protocol.Errorf(protocol.CodeInvalid, "这条消息太长，发不出去，请缩短内容或分几条发。")
	}

	if queueIt {
		// The queue keeps the user's own text; the drain adds a pending
		// system prompt to whichever message goes first.
		return e.queueMessage(ctx, s, queuedMsg{ClientMsgID: msgID, Text: m.GetText(), Attachments: atts}, false, "")
	}

	input := runtime.TurnInput{
		ClientMsgID: msgID,
		When:        when,
		Text:        text,
		Attachments: atts,
	}
	if when == runtime.WhenSteer {
		// Every steer carries an id, so one the agent hands back is known
		// to be the user's (requeueUntakenSteer).
		if input.ClientMsgID == "" {
			input.ClientMsgID = "s-" + randomHex(12)
		}
		e.noteSteerSent(s, input.ClientMsgID, m.GetText(), atts)
	}
	var sendRes *runtime.SendResult
	var sendErr error
	if when == runtime.WhenSteer {
		sendRes, sendErr = runner.Send(ctx, input)
	} else {
		// A turn-starting message the agent takes into a running turn
		// (Steered) is a steer from then on: it carries an id too.
		if input.ClientMsgID == "" {
			input.ClientMsgID = "m-" + randomHex(12)
		}
		sendRes, sendErr = e.sendNoting(ctx, s, runner, input, m.GetText(), atts)
	}
	if sendErr != nil && when == runtime.WhenSteer {
		e.forgetSteer(s, input.ClientMsgID)
	}
	if sendErr == nil && sendRes != nil && sendRes.Disposition == runtime.DispositionNotThisTurn && when != runtime.WhenNowIfIdle {
		// A3: the turn ended before the steer landed; retry once as a fresh
		// idle turn. If the agent is busy again by then, the message waits
		// at the head of the queue instead (contract v4).
		input.When = runtime.WhenNowIfIdle
		input.Text, ledgerCursor = e.ledgerTurn(ctx, s, m.GetText(), text, atts)
		sendRes, sendErr = runner.Send(ctx, input)
		if errors.Is(sendErr, runtime.ErrTurnBusy) {
			return e.queueMessage(ctx, s, queuedMsg{ClientMsgID: msgID, Text: m.GetText(), Attachments: atts}, true, msgQueueSteerMissed)
		}
	}
	if sendErr != nil && afterTurn && errors.Is(sendErr, runtime.ErrTurnBusy) {
		// The agent opened a turn of its own just now: wait for it.
		return e.queueMessage(ctx, s, queuedMsg{ClientMsgID: msgID, Text: m.GetText(), Attachments: atts}, false, "")
	}
	if sendErr != nil && when == runtime.WhenSteer && errors.Is(sendErr, runtime.ErrTurnBusy) {
		// The adapter refused the steer unwritten (e.g. a slash command it
		// only runs between turns): it waits for the turn end at the head
		// of the queue, as the user meant it for now.
		return e.queueMessage(ctx, s, queuedMsg{ClientMsgID: msgID, Text: m.GetText(), Attachments: atts}, true, steerRefusedText(m.GetText()))
	}
	if sendErr != nil {
		if isInputQueueOverflow(sendErr) {
			// The holder refuses only the overflowing Write and keeps accepting
			// subsequent Writes cleanly. Do NOT retire the holder or cache in
			// the receipt journal; tell the user this message was not sent and the session
			// remains usable.
			e.log.Warn("holder rejected input due to queue overflow; session remains usable", "session", sid, "err", sendErr)
			return nil, protocol.Errorf(protocol.CodeInvalid, "agent 暂时收不下新消息，这条没发出去，请稍后再发。")
		}
		if isAnswerBehindOutput(sendErr) {
			// Delivery outcome is unknown: the holder may have accepted the input
			// before 64 MiB of unread output prevented reading input_result.
			// Do NOT auto-retry or retire the holder; return DELIVERY_UNKNOWN +
			// InFlight and cache under client_msg_id so retries never duplicate it.
			e.log.Warn("holder write confirmation blocked behind output backlog; delivery unknown", "session", sid, "err", sendErr)
			mapped := deliveryUnknownError("这条消息可能没发出去，先看看对话里有没有收到再决定要不要重发。")
			return nil, mapped
		}
		mapped := mapRuntimeErrorLog(e.log, sendErr)
		return nil, mapped
	}

	e.mu.Lock()
	s.lastActivityAt = e.now()
	if pendingPrompt != "" {
		s.pendingPrompt = ""
	}
	e.mu.Unlock()
	e.keepLedgerCursor(s, ledgerCursor, sendRes)

	res := &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}
	return res, nil
}

// queueMessage puts a SendMessage in the session's after-turn queue (at the
// head when atHead), says why when notice is set, and answers it as
// delivered: the message is in the daemon's hands. Caller holds sendMu.
func (e *Env) queueMessage(ctx context.Context, s *rtSession, q queuedMsg, atHead bool, notice string) (*pb.SendResult, error) {
	added, err := e.enqueue(ctx, s, q, atHead)
	if err != nil {
		return nil, err
	}
	if added && notice != "" {
		e.notifyQueue(ctx, s, notice, false)
	}
	res := &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}
	e.kickDrain(s)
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
				return nil, mapRuntimeErrorLog(e.log, err)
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

func hasImageAttachment(atts []runtime.Attachment) bool {
	for _, att := range atts {
		if isImageAttachment(att) {
			return true
		}
	}
	return false
}

func isImageAttachment(att runtime.Attachment) bool {
	mime := strings.ToLower(strings.TrimSpace(att.Mime))
	if mime != "" {
		return strings.HasPrefix(mime, "image/")
	}
	switch strings.ToLower(filepath.Ext(att.Name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".heic", ".heif", ".avif":
		return true
	}
	return false
}

// jsonEscapedBytes returns the encoded UTF-8 byte length of s inside a JSON
// string (matching encoding/json HTML/control/line-separator escaping).
func jsonEscapedBytes(s string) int64 {
	var n int64
	for _, r := range s {
		switch r {
		case '<', '>', '&', '\u2028', '\u2029':
			n += 6
		case '"', '\\', '\n', '\r', '\t', '\b', '\f':
			n += 2
		default:
			if r < 0x20 {
				n += 6
			} else {
				n += int64(utf8.RuneLen(r))
			}
		}
	}
	return n
}

// estimateSendWireBytes estimates the serialized JSONL payload size an adapter
// will write to holder stdin for text + attachments. Only images are inlined as
// base64 (using actual on-disk Inbox stat / blob length rather than trusting
// client-declared Size); non-image files are passed by path only.
func (e *Env) estimateSendWireBytes(sessionKey, text string, atts []runtime.Attachment) int64 {
	const jsonFramingOverhead = 4096
	est := jsonEscapedBytes(text) + jsonFramingOverhead
	for _, att := range atts {
		if !isImageAttachment(att) {
			pathRef := att.Path
			if pathRef == "" {
				pathRef = att.Name
			}
			est += jsonEscapedBytes(pathRef) + 256
			continue
		}
		var raw int64
		if att.Path != "" {
			if info, err := os.Stat(att.Path); err == nil {
				raw = info.Size()
			}
		}
		if raw <= 0 && att.BlobID != "" && e.host != nil {
			if _, data, err := e.host.ReadBlob(sessionKey, att.BlobID); err == nil {
				raw = int64(len(data))
			}
		}
		if raw <= 0 {
			raw = int64(att.Size)
		}
		if raw > 0 {
			// Base64 expands 3 bytes -> 4 bytes, plus per-attachment JSON fields.
			est += ((raw + 2) / 3) * 4
		}
		est += 512
	}
	return est
}

func isInputQueueOverflow(err error) bool {
	if err == nil {
		return false
	}
	var we *holderclient.WriteError
	if errors.As(err, &we) && we.Kind == holderproto.ErrorInputQueueOverflow {
		return true
	}
	return strings.Contains(err.Error(), holderproto.ErrorInputQueueOverflow)
}

func isAnswerBehindOutput(err error) bool {
	return err != nil && errors.Is(err, holderclient.ErrAnswerBehindOutput)
}

// resolveInteraction executes the Rule 4 pending -> resolving -> closed state
// machine, enforces ExpiresAt (A3), cleans up expired/closed entries and
// notifies hub on expiry (B13), and rejects HandBack with CodeUnsupported.
func (e *Env) resolveInteraction(ctx context.Context, req *pb.ResolveInteraction) error {
	id := req.GetInteractionId()
	if req.GetResolution().GetHandBack() != nil {
		return protocol.Errorf(protocol.CodeUnsupported, "当前会话没有终端，无法交回终端处理")
	}

	now := e.now()
	e.mu.Lock()
	e.pruneClosedIxLocked(now)
	ix := e.interactions[id]
	if ix == nil {
		_, wasClosed := e.closedIx[id]
		e.mu.Unlock()
		if wasClosed {
			return protocol.Errorf(protocol.CodeExpired, "这个请求已经处理过了")
		}
		return protocol.Errorf(protocol.CodeExpired, "找不到这个请求，可能已过期")
	}
	if ix.expiresAt != nil && !now.Before(*ix.expiresAt) {
		e.closeInteractionLocked(e.sessions[ix.sessionID], id, now)
		e.mu.Unlock()
		e.notifyEnvelope(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId:         e.id,
			InteractionId: id,
			Reason:        pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED,
		}}})
		e.reportSessions(ctx)
		return protocol.Errorf(protocol.CodeExpired, "这个请求已过期")
	}
	switch ix.state {
	case ixResolving:
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeAlreadyResolved, "这个请求正在处理中，请稍候")
	case ixClosed:
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeExpired, "这个请求已经处理过了")
	}
	res, err := ix.toRuntimeResolution(req.GetResolution())
	if err != nil {
		e.mu.Unlock()
		return err
	}
	s := e.sessions[ix.sessionID]
	if s == nil || s.runner == nil {
		e.mu.Unlock()
		return protocol.Errorf(protocol.CodeExpired, "会话已结束，无法处理这个请求")
	}
	ix.state = ixResolving
	runner := s.runner
	e.mu.Unlock()

	err = runner.Respond(ctx, id, res)

	notifyExpired := false
	now = e.now()
	e.mu.Lock()
	if err == nil {
		e.closeInteractionLocked(s, id, now)
		e.pruneClosedIxLocked(now)
		s.lastActivityAt = now
	} else if errors.Is(err, runtime.ErrInteractionExpired) {
		e.closeInteractionLocked(s, id, now)
		e.pruneClosedIxLocked(now)
		notifyExpired = true
	} else if ix.state == ixResolving {
		ix.state = ixPending
	}
	e.mu.Unlock()

	if notifyExpired {
		e.notifyEnvelope(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId:         e.id,
			InteractionId: id,
			Reason:        pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED,
		}}})
		e.reportSessions(ctx)
	}
	if err == nil {
		e.kickDrain(s)
	}
	if res.Cancel {
		return cancelRefusal(e.log, res.Kind, err)
	}
	return mapRuntimeErrorLog(e.log, err)
}

const (
	msgCancelUnsupported = "这个 agent 不能直接关掉提问，请选一个回答"
	msgCancelNotAllowed  = "这类卡片不能关掉，请允许或拒绝"
	msgCancelUseButtons  = "这类卡片不能直接关掉，请用卡片上的按钮回复"
	msgCancelWithAnswer  = "关掉卡片时不能同时回答"
)

// cancelRefusal words an adapter's answer to Resolution.Cancel: an agent
// without a native cancel, a permission card that needs an option, and a
// form or plan that has its own cancel each get their own reason.
func cancelRefusal(log *slog.Logger, kind runtime.InteractionKind, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, runtime.ErrUnsupported):
		return protocol.Errorf(protocol.CodeUnsupported, msgCancelUnsupported)
	case errors.Is(err, runtime.ErrInvalidOption):
		if kind == runtime.InteractionForm || kind == runtime.InteractionPlan {
			return protocol.Errorf(protocol.CodeInvalid, msgCancelUseButtons)
		}
		return protocol.Errorf(protocol.CodeInvalid, msgCancelNotAllowed)
	}
	return mapRuntimeErrorLog(log, err)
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
		return protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持中断")
	}
	// A transcript reload under way ends once the interrupt went through
	// (the user stopped work: the reload does not hold up its events), or
	// after interruptReloadGrace if the answer is slow; refused quickly
	// (no turn to stop, say), the reload goes on.
	type answer struct {
		res *runtime.InterruptResult
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				answered <- answer{err: fmt.Errorf("interrupt panicked: %v", r)}
			}
		}()
		res, err := runner.Interrupt(ctx)
		answered <- answer{res, err}
	}()
	var a answer
	grace := time.NewTimer(interruptReloadGrace)
	select {
	case a = <-answered:
		grace.Stop()
		if a.err == nil {
			e.cancelReload(s)
		}
	case <-grace.C:
		e.cancelReload(s)
		a = <-answered
	}
	res, err := a.res, a.err
	if err != nil {
		return mapRuntimeErrorLog(e.log, err)
	}
	if res != nil && res.Unconfirmed {
		e.log.Warn("interrupt unconfirmed; recycling session process", "session", s.id)
		go e.recycleSession(context.WithoutCancel(ctx), s)
	}
	return nil
}

// interruptReloadGrace is how long an interrupt's answer may take before a
// transcript reload under way ends anyway.
var interruptReloadGrace = 200 * time.Millisecond

// cancelReload ends a transcript reload under way (readReload).
func (e *Env) cancelReload(s *rtSession) {
	e.mu.Lock()
	cancel := s.reloadCancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// recycleSession kills an unresponsive runner after an unconfirmed interrupt,
// waits for its event consumer (loopDone) to exit (B5), and resumes the session
// cleanly. If wake fails, the session transitions to sleeping + IDLE.
func (e *Env) recycleSession(ctx context.Context, s *rtSession) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	e.mu.Lock()
	if s.closed || s.sleeping || s.runner == nil || !s.caps.Resume {
		e.mu.Unlock()
		return
	}
	runner := s.runner
	dt := s.transport
	loopDone := s.loopDone
	s.restarting = true
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		s.restarting = false
		e.mu.Unlock()
	}()

	closeCtx, cancel := context.WithTimeout(ctx, e.closeGraceTimeout)
	_ = runner.Close(closeCtx, true)
	cancel()

	if loopDone != nil {
		timer := time.NewTimer(e.closeGraceTimeout)
		select {
		case <-loopDone:
			timer.Stop()
		case <-timer.C:
			e.log.Warn("recycle close timed out waiting for event loop; detaching transport", "session", s.id)
			if dt != nil {
				_ = dt.Detach()
			}
			select {
			case <-loopDone:
			case <-time.After(time.Second):
			}
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}

	e.mu.Lock()
	if s.runner == runner {
		s.runner = nil
		s.transport = nil
	}
	s.sleeping = true
	s.turnActive = false
	s.activeTurnID = ""
	e.mu.Unlock()

	if err := e.wakeSessionLocked(ctx, s, runtime.SessionOptions{}); err != nil {
		e.log.Warn("recycle resume failed; leaving session sleeping", "session", s.id, "err", err)
		e.mu.Lock()
		s.sleeping = true
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		s.updatedAt = e.now()
		st := e.buildDurableStateLocked(s)
		e.mu.Unlock()
		e.persistSessionState(s, st)
		e.reportSessions(ctx)
	}
}

func (e *Env) setSessionOptions(ctx context.Context, m *pb.SetSessionOptions) error {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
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
		st := e.buildDurableStateLocked(s)
		e.mu.Unlock()
		e.persistSessionState(s, st)
		return nil
	}

	res, err := runner.Reconfigure(ctx, reqOpts)
	if err != nil {
		return mapRuntimeErrorLog(e.log, err)
	}
	if res != nil && res.RequiresRestart {
		e.mu.Lock()
		canResume := s.caps.Resume
		dt := s.transport
		loopDone := s.loopDone
		if !canResume {
			e.mu.Unlock()
			return protocol.Errorf(protocol.CodeUnsupported, "修改这项设置需要重启会话，当前会话不支持恢复")
		}
		s.restarting = true
		e.mu.Unlock()

		defer func() {
			e.mu.Lock()
			s.restarting = false
			e.mu.Unlock()
		}()

		// Once Close(false) is initiated, detach from the inbound request ctx so a
		// hub disconnect cannot prematurely clear s.restarting while the runner is
		// still exiting (which would misclassify CloseNormal and delete the session).
		opCtx := context.WithoutCancel(ctx)
		graceCtx, gcancel := context.WithTimeout(opCtx, e.closeGraceTimeout)
		_ = runner.Close(graceCtx, false)
		gcancel()

		if loopDone != nil {
			timer := time.NewTimer(e.closeGraceTimeout)
			select {
			case <-loopDone:
				timer.Stop()
			case <-timer.C:
				fctx, fcancel := context.WithTimeout(opCtx, e.closeGraceTimeout)
				_ = runner.Close(fctx, true)
				fcancel()
				if dt != nil {
					_ = dt.Detach()
				}
				select {
				case <-loopDone:
				case <-time.After(time.Second):
				}
			}
		}

		e.mu.Lock()
		if s.runner == runner {
			s.runner = nil
			s.transport = nil
		}
		s.sleeping = true
		s.turnActive = false
		s.activeTurnID = ""
		e.mu.Unlock()

		if err := e.wakeSessionLocked(opCtx, s, reqOpts); err != nil {
			e.mu.Lock()
			s.sleeping = true
			s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
			s.updatedAt = e.now()
			mergeSessionOptions(&s.options, reqOpts)
			st := e.buildDurableStateLocked(s)
			e.mu.Unlock()
			e.persistSessionState(s, st)
			e.reportSessions(opCtx)
			return mapRuntimeErrorLog(e.log, err)
		}
		return nil
	}

	e.mu.Lock()
	if res != nil {
		mergeSessionOptions(&s.options, res.Applied)
	} else {
		mergeSessionOptions(&s.options, reqOpts)
	}
	s.urgentPersist = true
	// B1: persist updated options atop the last CheckpointEvent (never out-of-band runner.State()).
	st := e.buildDurableStateLocked(s)
	e.mu.Unlock()
	e.persistSessionState(s, st)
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
	if src.CollaborationMode != "" {
		dst.CollaborationMode = src.CollaborationMode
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
		return protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持压缩上下文")
	}
	return mapRuntimeErrorLog(e.log, runner.Compact(ctx, m.GetInstructions()))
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
		return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持回退对话")
	}
	if m.GetRestoreCode() && !caps.RewindFiles {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持回退文件改动")
	}
	target := runtime.TurnRef{TurnID: m.GetTurnId(), Anchor: m.GetAnchor()}
	e.mu.Lock()
	resolved, matchedIdx, resolveErr := e.resolveTurnRefLocked(s, target, m.GetPrompt(), m.GetSkip(), "回退")
	reloads := s.turnsReloads
	e.mu.Unlock()
	if resolveErr != nil {
		return nil, resolveErr
	}
	res, err := runner.Rewind(ctx, runtime.RewindReq{
		Target:      resolved,
		RestoreCode: m.GetRestoreCode(),
		DryRun:      m.GetDryRun(),
	})
	if err != nil {
		return nil, mapRuntimeErrorLog(e.log, err)
	}
	if !m.GetDryRun() && res != nil && res.Rewritten && res.NewRef == nil && matchedIdx >= 0 {
		// R4 #10: serialize turns.jsonl rewrites against concurrent TurnStartedEvent appends.
		s.turnsMu.Lock()
		var trimmed []recordedTurn
		var skey string
		e.mu.Lock()
		// A FullRewrite reload (history.go) already replaced the turns from
		// the agent's transcript: the index no longer names the same turn.
		if s.turnsReloads == reloads && matchedIdx <= len(s.turns) {
			s.turns = slices.Clone(s.turns[:matchedIdx])
			rebuildTurnIndexLocked(s)
			trimmed = slices.Clone(s.turns)
			skey = s.key
			s.urgentPersist = true
		}
		e.mu.Unlock()
		if hook := testHookRewindBeforeRewrite; hook != nil {
			hook()
		}
		if skey != "" {
			if rerr := rewriteSessionTurns(e.stateDir, skey, trimmed); rerr != nil {
				e.log.Warn("failed to rewrite trimmed session turns", "session", s.id, "err", rerr)
			} else {
				e.mu.Lock()
				s.legacyTurns = nil
				e.mu.Unlock()
			}
		}
		s.turnsMu.Unlock()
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
			return protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持停止全部后台任务")
		}
	} else {
		if !caps.StopSingleTask {
			return protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持停止单个后台任务")
		}
	}
	return mapRuntimeErrorLog(e.log, runner.StopTask(ctx, runtime.StopTaskReq{
		TaskID:    m.GetToolUseId(),
		ToolUseID: m.GetToolUseId(),
		All:       m.GetAll(),
	}))
}

func (e *Env) endSession(ctx context.Context, m *pb.EndSession) error {
	sid := m.GetSession().GetSessionId()
	e.mu.Lock()
	s := e.sessions[sid]
	e.mu.Unlock()
	if s == nil {
		return protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
	}
	// A reconnect attaches under sendMu: deciding how to end the session
	// under it too means it sees either no runner and s.ending, or the
	// runner the reconnect attached (R6 low 6).
	s.sendMu.Lock()
	unlockSend := sync.OnceFunc(s.sendMu.Unlock)
	defer unlockSend()
	e.mu.Lock()
	if s.ending {
		// Already being ended in the background (R5 #8).
		e.mu.Unlock()
		return nil
	}
	if m.OnlyIfIdle && (s.turnActive || len(s.queue) > 0 || e.hasOpenInteractionLocked(s.id)) {
		e.mu.Unlock()
		return refused(pb.Refusal_REFUSAL_BUSY, "会话正在工作或等待回复")
	}
	if s.sleeping || s.runner == nil {
		holderID := s.holderID
		if !s.sleeping && holderID != "" {
			// Manually ending a faulted or attach-failed session: terminate and
			// confirm the surviving holder has exited BEFORE removing the session
			// record or directory (review R3 #2).
			if e.shuttingDown {
				e.mu.Unlock()
				return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
			}
			s.ending = true
			e.wg.Add(1)
			e.mu.Unlock()
			unlockSend()
			return e.endHolderSession(ctx, s, sid, holderID)
		}
		e.mu.Unlock()
		unlockSend()
		e.finishEndedSession(ctx, s, sid)
		return nil
	}
	runner := s.runner
	e.mu.Unlock()
	unlockSend()
	// What was queued will not be sent: say which before the agent goes.
	e.cancelQueue(ctx, s)
	return mapRuntimeErrorLog(e.log, runner.Close(ctx, m.GetForce()))
}

// finishEndedSession removes an ended session and its record and reports it gone.
func (e *Env) finishEndedSession(ctx context.Context, s *rtSession, sid string) {
	e.cancelQueue(ctx, s)
	e.mu.Lock()
	e.removeSessionLocked(s)
	e.mu.Unlock()
	e.host.unbindSessionKey(sid)
	e.removeSessionRecordFor(s)
	e.reportSessions(ctx)
}

// endHolderSession stops the holder a session without a runner still points
// at and removes the session only once holder and agent are confirmed gone.
// Stopping a wedged holder takes ~11 s, so EndSession answers after
// endSessionWait at most and the rest goes on in the background (R5 #8): the
// session then leaves SessionsReport, or, if it could not be ended, gets a
// notice saying why and stays. The caller set s.ending and did e.wg.Add(1).
func (e *Env) endHolderSession(ctx context.Context, s *rtSession, sid, holderID string) error {
	result := make(chan error)
	abandoned := make(chan struct{})
	go func() {
		defer e.wg.Done()
		cctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-e.shutdownCh:
				cancel()
			case <-cctx.Done():
			}
		}()
		var userErr error
		if err := e.cleanupHolderByID(cctx, holderID); err != nil {
			e.log.Warn("end session: holder not confirmed stopped; keeping session", "session", sid, "holder", holderID, "err", err)
			userErr = endSessionError(err)
			e.mu.Lock()
			s.ending = false
			e.mu.Unlock()
		} else {
			e.finishEndedSession(context.Background(), s, sid)
		}
		select {
		case result <- userErr:
		case <-abandoned:
			if userErr != nil {
				e.noticeEndFailed(s, userErr)
			}
		}
	}()
	wait := time.NewTimer(endSessionWait)
	defer wait.Stop()
	select {
	case err := <-result:
		return err
	case <-wait.C:
	case <-ctx.Done():
	}
	close(abandoned)
	return nil
}

// endSessionError is what the App is told when a holder could not be
// confirmed stopped.
func endSessionError(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return protocol.Errorf(protocol.CodeForbidden, msgEndSessionNoPerm)
	}
	return protocol.Errorf(protocol.CodeInternal, msgEndSessionFailed)
}

// noticeEndFailed tells the conversation that an EndSession answered before
// the holder stopped did not end the session after all.
func (e *Env) noticeEndFailed(s *rtSession, userErr error) {
	e.mu.Lock()
	gone := e.shuttingDown || s.removed || s.closed
	e.mu.Unlock()
	if gone {
		return
	}
	msg := msgEndSessionFailed
	var pe *protocol.Error
	if errors.As(userErr, &pe) {
		msg = pe.Msg.GetMessage()
	}
	ctx := context.Background()
	notice := &pb.Item{
		Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
		Role:       pb.Role_ROLE_SYSTEM,
		NoticeKind: "error",
		Text:       msg,
		IsError:    true,
		TsMs:       e.now().UnixMilli(),
	}
	e.emitItems(ctx, s, []*pb.Item{notice}, nil, nil, false, false)
	e.reportSessions(ctx)
}

func (e *Env) listModels(ctx context.Context, m *pb.ListModels) (*pb.ModelList, error) {
	if sid := m.GetSession().GetSessionId(); sid != "" {
		e.mu.Lock()
		s := e.sessions[sid]
		e.mu.Unlock()
		if s == nil {
			return nil, protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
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
			return nil, mapRuntimeErrorLog(e.log, err)
		}
		out := &pb.ModelList{}
		for _, md := range models {
			out.Models = append(out.Models, toProtoModelOption(md))
		}
		return out, nil
	}

	l, ok := e.findLauncher(m.GetLauncher(), "", "", pb.SessionRole_SESSION_ROLE_UNSPECIFIED)
	if !ok {
		if m.GetLauncher() == "" {
			return nil, protocol.Errorf(protocol.CodeInvalid, "这台电脑上没有可用的启动配置")
		}
		return nil, protocol.Errorf(protocol.CodeInvalid, "这台电脑上没有启动配置 %s", m.GetLauncher())
	}
	ad := e.adapters[l.Agent]
	if ad == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未启用 %s", l.Agent)
	}
	models, err := ad.Models(ctx, e.host, runtime.ProbeScope{Launcher: l})
	if err != nil {
		return nil, mapRuntimeErrorLog(e.log, err)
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
		return nil, protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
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
		return nil, mapRuntimeErrorLog(e.log, err)
	}
	out := &pb.CommandList{}
	for _, c := range cmds {
		out.Commands = append(out.Commands, toProtoCommandOption(c))
	}
	return out, nil
}

func (e *Env) handleListChanges(ctx context.Context, m *pb.ListChanges) (*pb.ChangeList, error) {
	if e.listChanges == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未开启代码改动查看")
	}
	cwd, err := e.sessionCwd(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	res, err := e.listChanges(ctx, cwd)
	if err != nil {
		return nil, mapRuntimeErrorLog(e.log, err)
	}
	return res, nil
}

func (e *Env) handleListFiles(ctx context.Context, m *pb.ListFiles) (*pb.FileList, error) {
	if e.listFiles == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未开启文件列表功能")
	}
	cwd, err := e.sessionCwd(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	res, err := e.listFiles(ctx, cwd, m.GetQuery())
	if err != nil {
		return nil, mapRuntimeErrorLog(e.log, err)
	}
	return res, nil
}

func (e *Env) fetchFile(m *pb.FetchFile) (*pb.Attachment, error) {
	if e.files == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "这台电脑未配置文件服务")
	}
	cwd, err := e.sessionCwd(m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	p := strings.TrimSpace(m.GetPath())
	if p == "" {
		return nil, protocol.Errorf(protocol.CodeInvalid, "缺少文件路径")
	}
	full := p
	switch {
	case strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`):
		home, err := os.UserHomeDir()
		if err != nil {
			e.log.Warn("resolve user home dir failed", "err", err)
			return nil, protocol.Errorf(protocol.CodeInternal, "无法读取电脑上的用户目录")
		}
		full = filepath.Join(home, p[2:])
	case !filepath.IsAbs(p):
		full = filepath.Join(cwd, p)
	}
	if !e.files.Fetchable(full) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "只支持查看图片、视频和 PDF 文件")
	}
	// Verify the conversation actually referenced the requested path.
	if !e.sessionMentionsPath(m.GetSession().GetSessionId(), p) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "只能查看对话里提到的文件")
	}
	att, err := e.files.Share(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, protocol.Errorf(protocol.CodeNotFound, "电脑上找不到这个文件")
	}
	if err != nil {
		e.log.Warn("share fetched file failed", "err", err)
		return nil, protocol.Errorf(protocol.CodeInvalid, "无法读取这个文件")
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
	mentioned := slices.Clone(s.mentionedItems)
	e.mu.Unlock()
	for _, bi := range items {
		if strings.Contains(string(bi.Item), p) {
			return true
		}
	}
	for _, raw := range mentioned {
		if strings.Contains(raw, p) {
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
		return nil, protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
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
	launcher := s.launcher
	e.mu.Unlock()

	if len(page.Items) == 0 && after == 0 && ad != nil && ad.Caps().ReadNativeHistory {
		batch, err := ad.ReadHistory(ctx, e.storeHost(launcher), ref, m.GetHistory(), m.GetAfterCursor())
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
		return nil, protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
	}
	items := slices.Clone(s.items)
	e.mu.Unlock()
	for i := len(items) - 1; i >= 0; i-- {
		if it, err := decodeBufferedItem(items[i]); err == nil && it.Source == src {
			return it, nil
		}
	}
	return nil, protocol.Errorf(protocol.CodeNotFound, "找不到这条消息记录")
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
			return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持从指定轮次分叉")
		}
	} else if !caps.Fork {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持分叉会话")
	}

	var inheritedTurns []recordedTurn
	e.mu.Lock()
	if at.TurnID != "" || at.Anchor != "" {
		var matchedIdx int
		var resolveErr error
		at, matchedIdx, resolveErr = e.resolveTurnRefLocked(s, at, "", 0, "分叉")
		if resolveErr != nil {
			e.mu.Unlock()
			return nil, resolveErr
		}
		if matchedIdx >= 0 && matchedIdx < len(s.turns) {
			// Fork(at) includes up through turn `at` completion.
			inheritedTurns = slices.Clone(s.turns[:matchedIdx+1])
		}
	} else {
		inheritedTurns = slices.Clone(s.turns)
	}
	e.mu.Unlock()

	newRef, err := runner.Fork(ctx, at)
	if err != nil {
		return nil, mapRuntimeErrorLog(e.log, err)
	}
	if newRef.Agent == "" {
		newRef.Agent = ad.Kind()
	}
	key := "s_" + randomHex(12)
	forked, err := e.openNewSession(ctx, ad, l, key, cwd, newRef.NativeID, nil, opts, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(inheritedTurns) > 0 {
		forked.turnsMu.Lock()
		e.mu.Lock()
		forked.turns = append(inheritedTurns, forked.turns...)
		rebuildTurnIndexLocked(forked)
		allTurns := slices.Clone(forked.turns)
		forkedKey := forked.key
		e.mu.Unlock()
		if rerr := rewriteSessionTurns(e.stateDir, forkedKey, allTurns); rerr != nil {
			e.log.Warn("failed to persist forked session turns", "session", forked.id, "err", rerr)
		}
		forked.turnsMu.Unlock()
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
				return nil, protocol.Errorf(protocol.CodeUnsupported, "%s 不支持导入历史会话", kind)
			}
			continue
		}
		list, err := ad.ListSessions(ctx, e.host, filter)
		if err != nil {
			if wantAgent != "" {
				return nil, mapRuntimeErrorLog(e.log, err)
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
		return nil, protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持旁路提问")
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
		return nil, mapRuntimeErrorLog(e.log, err)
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
		return protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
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

// CheckIdleOnce checks running turns for stalls, expires any past-due
// interactions (A3/B13), and evaluates live sessions against the idle-release gate
// (idle >= IdleTimeout && Caps.IdleRelease && Runner.CanIdleRelease()).
func (e *Env) CheckIdleOnce(ctx context.Context) {
	now := e.now()
	var expiredEnvs []*pb.Envelope
	var candidates []*rtSession
	stallChanged := false

	e.mu.Lock()
	retryReport := e.uplink != nil && e.reported == nil
	e.pruneClosedIxLocked(now)
	// A pending send can make a session look WORKING while a card is open.
	waiting := make(map[string]bool)
	for id, ix := range e.interactions {
		if ix.state == ixClosed {
			continue
		}
		if ix.expiresAt == nil || now.Before(*ix.expiresAt) {
			waiting[ix.sessionID] = true
			continue
		}
		e.closeInteractionLocked(e.sessions[ix.sessionID], id, now)
		expiredEnvs = append(expiredEnvs, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId:         e.id,
			InteractionId: id,
			Reason:        pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED,
		}}})
	}
	for _, s := range e.sessions {
		if s.monitoredTurn() && !waiting[s.id] {
			if _, _, changed := s.stall.Check(now); changed {
				stallChanged = true
			}
		}
		if s.runner == nil || s.sleeping || s.closed || s.turnActive || s.releasingIdle || s.restarting {
			continue
		}
		if len(s.queue) > 0 {
			// A session with queued messages is never released.
			continue
		}
		if !s.caps.IdleRelease {
			continue
		}
		if now.Sub(s.lastActivityAt) < e.idleTimeout {
			continue
		}
		if waiting[s.id] {
			continue
		}
		candidates = append(candidates, s)
	}
	e.mu.Unlock()

	for _, ce := range expiredEnvs {
		e.notifyEnvelope(ctx, ce)
	}
	if len(expiredEnvs) > 0 || stallChanged || retryReport {
		e.reportSessions(ctx)
	}
	if len(expiredEnvs) > 0 {
		e.mu.Lock()
		all := make([]*rtSession, 0, len(e.sessions))
		for _, s := range e.sessions {
			all = append(all, s)
		}
		e.mu.Unlock()
		for _, s := range all {
			e.kickDrain(s)
		}
	}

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
	dt := s.transport
	caps := s.caps
	busy := s.turnActive
	hasIx := e.hasOpenInteractionLocked(s.id)
	hasQueue := len(s.queue) > 0
	e.mu.Unlock()

	if runner == nil {
		return nil
	}
	if hasQueue {
		if explicit {
			return refused(pb.Refusal_REFUSAL_BUSY, msgQueueNoRelease)
		}
		return nil
	}
	if !caps.IdleRelease {
		if explicit {
			return protocol.Errorf(protocol.CodeUnsupported, "当前会话不支持休眠释放")
		}
		return nil
	}
	if busy || hasIx {
		if explicit {
			return refused(pb.Refusal_REFUSAL_BUSY, "会话正在工作或等待回复，暂时不能休眠")
		}
		return nil
	}
	ok, reason := runner.CanIdleRelease()
	if !ok {
		if explicit {
			e.log.Info("session refused idle release", "session", s.id, "reason", reason)
			return refused(pb.Refusal_REFUSAL_BUSY, "会话当前无法休眠，请稍后再试")
		}
		return nil
	}

	e.mu.Lock()
	s.releasingIdle = true
	loopDone := s.loopDone
	e.mu.Unlock()

	// B7 / review #3: once Close(false) is initiated, detach from the inbound
	// request ctx so a hub disconnect cannot prematurely clear s.releasingIdle
	// while the process is exiting (which would delete the session on CloseNormal).
	opCtx := context.WithoutCancel(ctx)
	graceCtx, gcancel := context.WithTimeout(opCtx, e.closeGraceTimeout)
	err := runner.Close(graceCtx, false)
	gcancel()
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		e.mu.Lock()
		s.releasingIdle = false
		e.mu.Unlock()
		return mapRuntimeErrorLog(e.log, err)
	}

	if loopDone != nil {
		timer := time.NewTimer(e.closeGraceTimeout)
		select {
		case <-loopDone:
			timer.Stop()
			e.afterIdleRelease(opCtx, s)
			return nil
		case <-timer.C:
			e.log.Warn("idle release grace period expired; force-closing runner", "session", s.id)
		}

		// Force-close fallback.
		forceCtx, fcancel := context.WithTimeout(opCtx, e.closeGraceTimeout)
		_ = runner.Close(forceCtx, true)
		fcancel()

		ftimer := time.NewTimer(e.closeGraceTimeout)
		select {
		case <-loopDone:
			ftimer.Stop()
		case <-ftimer.C:
			e.log.Warn("force-close timed out during idle release; detaching transport", "session", s.id)
			if dt != nil {
				_ = dt.Detach()
			}
			select {
			case <-loopDone:
			case <-time.After(time.Second):
			}
		}
	}

	e.mu.Lock()
	if !s.sleeping && !s.closed {
		if canonical := s.ref.SessionID(); e.activeNative[canonical] == s.key {
			delete(e.activeNative, canonical)
		}
		if s.runner == runner {
			s.runner = nil
			s.transport = nil
		}
		s.sleeping = true
		s.releasingIdle = false
		s.turnActive = false
		s.activeTurnID = ""
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		s.updatedAt = e.now()
		e.mu.Unlock()
		e.syncNativeCursor(opCtx, s)
		e.mu.Lock()
		st := e.buildDurableStateLocked(s)
		e.mu.Unlock()
		e.persistSessionState(s, st)
		e.reportSessions(opCtx)
	} else {
		s.releasingIdle = false
		e.mu.Unlock()
		e.afterIdleRelease(opCtx, s)
	}
	return nil
}

// afterIdleRelease reads the transcript to its end once the agent exited
// for an idle release (history.go), and saves where it got to.
func (e *Env) afterIdleRelease(ctx context.Context, s *rtSession) {
	e.mu.Lock()
	asleep := s.sleeping && !s.closed && !s.removed
	e.mu.Unlock()
	if !asleep {
		return
	}
	e.syncNativeCursor(ctx, s)
	e.mu.Lock()
	st := e.buildDurableStateLocked(s)
	e.mu.Unlock()
	e.persistSessionState(s, st)
}

// --- Event consumption loop & CheckpointEvent durability (A1 / B1 / B3 / B5) ---

func (e *Env) consumeEvents(s *rtSession, runner runtime.Runner, dt *durableTransport, loopDone chan struct{}) {
	defer e.wg.Done()
	defer func() {
		// B5: close the goroutine's own loopDone parameter, never s.loopDone.
		if loopDone != nil {
			close(loopDone)
		}
	}()
	defer func() {
		// Isolate adapter/translate panics so a poison frame never crashes the
		// daemon into a restart loop: log, Detach (without Ack), mark faulted.
		if r := recover(); r != nil {
			e.handleConsumePanic(s, runner, dt, r)
		}
	}()

	tailTick := time.NewTicker(e.liveTailInterval)
	defer tailTick.Stop()
	persistTick := time.NewTicker(e.persistInterval)
	defer persistTick.Stop()

	evCh := runner.Events()
	// A reload after a rewrite keeps reading evCh into backlog while it
	// reads the transcript (readReload), so the adapter never blocks on a
	// full channel; backlog is handled first, in order.
	var backlog []runtime.Event
	ctx := withReloadBacklog(context.Background(), evCh, &backlog)
	handle := func(ev runtime.Event) {
		closed, isClosed := ev.(runtime.SessionClosedEvent)
		cp, isCP := ev.(runtime.CheckpointEvent)
		e.mu.Lock()
		current := s.runner == runner
		cleared := current && s.observeRunnerEvent(ev, e.now())
		if current && !isCP && (!isClosed || closed.Reason != runtime.CloseDetached) {
			s.attachHadActivity = true
			s.reconnectAttempt = 0
		}
		e.mu.Unlock()
		if !isClosed && !current {
			// Ignore non-terminal events from a stale/replaced runner.
			return
		}
		if isCP {
			e.handleCheckpoint(s, dt, cp)
		} else {
			e.handleEvent(ctx, s, runner, dt, ev)
		}
		if cleared {
			e.reportSessions(ctx)
		}
	}

	for {
		if len(backlog) > 0 {
			ev := backlog[0]
			backlog[0] = nil
			backlog = backlog[1:]
			handle(ev)
			continue
		}
		select {
		case ev, ok := <-evCh:
			if !ok {
				if e.isCurrentRunner(s, runner) {
					e.flushLiveTail(ctx, s, true)
					// Only flush if still pending so Shutdown never fsyncs twice
					// after CloseDetached already flushed the final checkpoint.
					e.flushPendingCheckpoint(s, nil, false)
				}
				return
			}
			handle(ev)

		case <-persistTick.C:
			if e.isCurrentRunner(s, runner) {
				e.flushPendingCheckpoint(s, dt, false)
			}

		case <-tailTick.C:
			if e.isCurrentRunner(s, runner) {
				e.flushLiveTail(ctx, s, false)
			}
		}
	}
}

// handleCheckpoint records the latest in-stream CheckpointEvent and persists +
// Acks immediately at boundaries (first checkpoint, urgent transitions, or
// once PersistInterval has elapsed), avoiding per-delta fsync storms (B1/B3).
func (e *Env) handleCheckpoint(s *rtSession, dt *durableTransport, cp runtime.CheckpointEvent) {
	st := cloneRunnerState(&cp.State)
	e.mu.Lock()
	if st.HistoryID != "" && s.itemCursor == 0 && s.historyID == s.key {
		s.historyID = st.HistoryID
	}
	if st.LastSeq > s.connectSeq {
		s.attachHadActivity = true
		s.reconnectAttempt = 0
		if s.faultedRetryPending {
			// R4 #2: disarm the faulted circuit breaker as soon as the first
			// post-attach checkpoint persists cleanly.
			s.urgentPersist = true
		}
	}
	s.lastCheckpoint = st
	s.pendingPersist = true
	closed := s.closed
	shuttingDown := e.shuttingDown
	urgent := s.urgentPersist
	first := s.lastPersistAt.IsZero()
	due := !first && e.now().Sub(s.lastPersistAt) >= e.persistInterval
	e.mu.Unlock()

	if closed || shuttingDown {
		// During Shutdown, wait for CloseDetached / evCh close so we do one
		// clean final flush covering the very last CheckpointEvent.
		return
	}
	if urgent || first || due {
		e.flushPendingCheckpoint(s, dt, true)
	}
}

func (e *Env) flushPendingCheckpoint(s *rtSession, dt *durableTransport, force bool) {
	e.mu.Lock()
	shuttingDown := e.shuttingDown
	closed := s.closed
	if closed && !shuttingDown {
		e.mu.Unlock()
		return
	}
	if heldHandBackLocked(s) {
		// A hand-back waits for its entry's send to settle (finishSettled):
		// no checkpoint past it is saved or acked until it is queued, so a
		// crash meanwhile replays it. It stays pending for the next flush.
		e.mu.Unlock()
		return
	}
	cp := cloneRunnerState(s.lastCheckpoint)
	pending := s.pendingPersist || s.urgentPersist
	// R4 #1 & #2: NEVER clear s.attachAttempts or s.faulted in memory before
	// disk persistence succeeds.
	// - While retrying a Faulted session, only disarm after a checkpoint with
	//   cp.LastSeq > s.connectSeq persists cleanly.
	// - For a normal live session with attachAttempts > 0, treat prevAttempts > 0
	//   as pending so idle sessions write AttachAttempts=0 to disk on tick or
	//   clean shutdown rather than false-tripping the breaker across restarts.
	clearAttempts := false
	clearFaulted := false
	if s.faultedRetryPending {
		if cp != nil && cp.LastSeq > s.connectSeq {
			clearAttempts = true
			clearFaulted = true
			pending = true
		}
	} else if !s.faulted && s.attachAttempts > 0 {
		clearAttempts = true
		pending = true
	}
	if cp == nil && clearAttempts {
		st := e.buildDurableStateLocked(s)
		cp = &st
	}
	e.mu.Unlock()

	if cp == nil {
		return
	}
	if !force && !pending {
		return
	}
	if err := e.persistSessionStateOpts(s, *cp, clearAttempts, clearFaulted); err != nil {
		if !errors.Is(err, errHeldBack) { // held since the look above: it stays pending
			e.log.Warn("failed to persist checkpoint state", "session", s.id, "seq", cp.LastSeq, "err", err)
		}
		return
	}
	now := e.now()
	e.mu.Lock()
	if s.lastCheckpoint == nil || s.lastCheckpoint.LastSeq <= cp.LastSeq {
		s.pendingPersist = false
		s.urgentPersist = false
	}
	s.lastPersistAt = now
	shuttingDownNow := e.shuttingDown
	e.mu.Unlock()

	// H4 / B1: ONLY Ack after atomic disk persistence succeeds, and ONLY up to
	// the persisted CheckpointEvent.State.LastSeq.
	if dt != nil && !shuttingDownNow && cp.LastSeq > 0 {
		_ = dt.CommitAck(cp.LastSeq)
	}
	if clearFaulted {
		e.reportSessions(context.Background())
	}
}

func (e *Env) handleEvent(ctx context.Context, s *rtSession, runner runtime.Runner, dt *durableTransport, ev runtime.Event) {
	now := e.now()
	switch ev := ev.(type) {
	case runtime.TurnStartedEvent:
		// The agent read it: it will not come back.
		e.takeLateSteer(ctx, s, ev.ClientMsgID)
		e.forgetSteer(s, ev.ClientMsgID)
	case runtime.MessageEvent:
		if ev.Interjection {
			e.takeLateSteer(ctx, s, ev.ClientMsgID)
			e.forgetSteer(s, ev.ClientMsgID)
		}
	}
	if e.skipReloadedEvent(s, ev) {
		// A turn the reload already showed: no items again, but its start
		// and end still move the session (status, the queue's drain).
		switch ev := ev.(type) {
		case runtime.TurnStartedEvent:
			e.reloadedTurnStarted(ctx, s, ev, now)
		case runtime.TurnEndedEvent:
			e.handleTurnEndedItems(ctx, s, ev, now, false)
		}
		return
	}
	switch ev := ev.(type) {
	case runtime.SessionBoundEvent:
		e.handleSessionBound(ctx, s, runner, ev, now)

	case runtime.SessionMetaEvent:
		e.handleSessionMeta(ctx, s, ev, now)

	case runtime.CommandsUpdatedEvent:
		e.mu.Lock()
		s.commands = slices.Clone(ev.Commands)
		e.mu.Unlock()

	case runtime.TurnStartedEvent:
		it := translateTurnStarted(ev, e.files, now)
		// R4 #10: hold turnsMu around recording and appending turns.jsonl so
		// concurrent Rewind rewrites cannot race with TurnStarted appends.
		s.turnsMu.Lock()
		e.mu.Lock()
		s.activeTurnStart = proto.Clone(it).(*pb.Item)
		early := s.echo.start(ev)
		s.lastActivityAt = now
		s.updatedAt = now
		s.turnActive = true
		s.stall.TurnStarted(now)
		s.activeTurnID = ev.TurnID
		s.live = liveTailState{turnID: ev.TurnID}
		if s.runner != nil {
			s.nativeCursorStale = true
		}
		dupTurnID, existingPromptLen, recTurn := e.recordTurnLocked(s, ev)
		s.activeTurnRec = recTurn
		sid := s.id
		skey := s.key
		var allTurns []recordedTurn
		if s.legacyTurns != nil {
			allTurns = slices.Clone(s.turns)
		}
		s.urgentPersist = true
		e.mu.Unlock()
		if allTurns != nil {
			// R5 #6: legacy turns are not in turns.jsonl yet; write them with
			// this one, never a log that starts without them.
			if err := rewriteSessionTurns(e.stateDir, skey, allTurns); err != nil {
				e.log.Warn("failed to write turn log with legacy turns", "session", sid, "err", err)
			} else {
				e.mu.Lock()
				s.legacyTurns = nil
				e.mu.Unlock()
			}
		} else if err := appendSessionTurn(e.stateDir, skey, recTurn); err != nil {
			e.log.Warn("failed to append turn log", "session", sid, "err", err)
		}
		s.turnsMu.Unlock()
		if dupTurnID {
			e.log.Warn("duplicate turn_id in session; marking turn_id ambiguous",
				"session", sid,
				"turn_id", ev.TurnID,
				"existing_prompt_len", existingPromptLen,
				"new_prompt_len", len(ev.Prompt))
		}
		// A queued message the agent took leaves the queue before its turn shows.
		e.dequeue(ctx, s, ev.ClientMsgID)
		// Emit ItemsReport before transitioning SessionsReport to WORKING.
		startItems := []*pb.Item{it}
		if early != nil {
			if lit := translateCanonicalItem(*early, e.files, now); lit != nil {
				startItems = []*pb.Item{lit, it}
			}
		}
		e.emitItems(ctx, s, startItems, nil, nil, false, false)
		e.mu.Lock()
		if !e.hasOpenInteractionLocked(s.id) {
			s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
		}
		e.mu.Unlock()
		e.reportSessions(ctx)

	case runtime.TurnEndedEvent:
		e.mu.Lock()
		earlyEnd := s.echo.end()
		e.mu.Unlock()
		if earlyEnd != nil {
			if lit := translateCanonicalItem(*earlyEnd, e.files, now); lit != nil {
				e.emitItems(ctx, s, []*pb.Item{lit}, nil, nil, false, false)
			}
		}
		e.handleTurnEnded(ctx, s, ev, now)

	case runtime.TextDeltaEvent:
		e.flushEarlyEcho(ctx, s, now)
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
		e.flushEarlyEcho(ctx, s, now)
		e.mu.Lock()
		s.live.thinking = truncateTailUTF8(s.live.thinking+ev.Delta, maxLiveTail)
		if ev.TurnID != "" {
			s.live.turnID = ev.TurnID
		}
		s.live.dirty = true
		e.mu.Unlock()

	case runtime.ToolOutputDeltaEvent:
		e.flushEarlyEcho(ctx, s, now)
		e.mu.Lock()
		if s.live.toolUseID != ev.ToolUseID || ev.Reset {
			s.live.toolUseID = ev.ToolUseID
			s.live.toolOutput = truncateTailUTF8(ev.Delta, maxLiveTail)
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
		watched := e.watched[s.id]
		sid := s.id
		e.mu.Unlock()
		if watched {
			e.notifyEnvelope(ctx, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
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
			e.reloadAfterRewrite(ctx, s, ev.NewHistory)
		} else {
			it := &pb.Item{
				Kind:       pb.ItemKind_ITEM_KIND_MARKER,
				NoticeKind: "branch",
				Text:       strings.TrimSpace(ev.FromSource + " " + ev.AtSource),
			}
			applyEventMeta(it, ev.EventMeta, now)
			e.mu.Lock()
			s.urgentPersist = true
			e.mu.Unlock()
			e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		}

	case runtime.InteractionOpenedEvent:
		e.flushEarlyEcho(ctx, s, now)
		e.handleInteractionOpened(ctx, s, ev, now)

	case runtime.InteractionClosedEvent:
		e.handleInteractionClosed(ctx, s, ev)

	case runtime.BackgroundTaskEvent:
		e.flushEarlyEcho(ctx, s, now)
		e.mu.Lock()
		id := ev.Task.TaskID
		if id == "" {
			id = ev.Task.ToolUseID
		} else if ev.Task.ToolUseID != "" && ev.Task.ToolUseID != id {
			delete(s.bgTasks, ev.Task.ToolUseID) // replace a provisional tool-only entry
		}
		if ev.Task.State == "running" && !ev.Task.Foreground {
			s.bgTasks[id] = ev.Task
		} else {
			delete(s.bgTasks, id)
		}
		s.urgentPersist = true
		e.mu.Unlock()
		if it := translateCanonicalItem(ev, e.files, now); it != nil {
			e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		}
		e.reportSessions(ctx)

	case runtime.SessionClosedEvent:
		e.flushEarlyEcho(ctx, s, now)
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
		if msg, ok := ev.(runtime.MessageEvent); ok {
			e.mu.Lock()
			echoed, leftover := s.echo.message(msg)
			e.mu.Unlock()
			if leftover != nil {
				if lit := translateCanonicalItem(*leftover, e.files, now); lit != nil {
					e.emitItems(ctx, s, []*pb.Item{lit}, nil, nil, false, false)
				}
			}
			if echoed {
				return
			}
		} else {
			// ACP can emit the user message before TurnStarted; a later tool
			// start or notice must not pass that line in the item stream.
			e.flushEarlyEcho(ctx, s, now)
		}
		if it := translateCanonicalItem(ev, e.files, now); it != nil {
			e.mu.Lock()
			s.lastActivityAt = now
			e.mu.Unlock()
			e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
		}
		if qe, ok := ev.(runtime.QueueEvent); ok {
			// A steer the agent did not take goes back to the local queue.
			e.requeueUntakenSteer(ctx, s, qe)
		}
	}
}

func (e *Env) flushEarlyEcho(ctx context.Context, s *rtSession, now time.Time) {
	e.mu.Lock()
	m := s.echo.takeEarly()
	e.mu.Unlock()
	if m == nil {
		return
	}
	if it := translateCanonicalItem(*m, e.files, now); it != nil {
		e.emitItems(ctx, s, []*pb.Item{it}, nil, nil, false, false)
	}
}

func (e *Env) handleSessionBound(ctx context.Context, s *rtSession, runner runtime.Runner, ev runtime.SessionBoundEvent, now time.Time) {
	newRef := ev.Ref
	if newRef.Agent == "" && s.adapter != nil {
		newRef.Agent = s.adapter.Kind()
	}
	newID := newRef.SessionID()
	if newID == "" {
		return
	}
	e.mu.Lock()
	oldID := s.id
	if oldID != newID {
		// B8b / Rule 3: never allow two concurrent writers on the same native
		// session ID. Reject binding and forcibly close the colliding runner.
		if !isProvisionalID(newRef.NativeID) {
			if owner, taken := e.activeNative[newID]; taken && owner != s.key {
				e.mu.Unlock()
				e.log.Warn("closing runner whose session_bound targets native session owned by another session",
					"session", oldID, "target", newID, "owner", owner)
				if runner != nil {
					go func(r runtime.Runner) {
						cctx, cancel := context.WithTimeout(context.Background(), e.closeGraceTimeout)
						defer cancel()
						_ = r.Close(cctx, true)
					}(runner)
				}
				return
			}
		}

		// B8c: handle ContinuedFrom (e.g. /clear or rewind creating a successor
		// session) by reporting a one-shot NOT_RUNNING entry with ContinuedBy
		// for the previous session so hub links old -> new instead of dropping old.
		if ev.ContinuedFrom != "" {
			prevID := ev.ContinuedFrom
			if !strings.Contains(prevID, ":") && newRef.Agent != "" {
				prevID = string(newRef.Agent) + ":" + prevID
			}
			oldDS := e.daemonSessionLocked(s)
			oldDS.SessionId = prevID
			_, prevNative, _ := strings.Cut(prevID, ":")
			oldDS.AgentSessionId = prevNative
			oldDS.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
			oldDS.StalledSinceMs, oldDS.StallStep = 0, 0
			oldDS.RenamedFrom = ""
			oldDS.ContinuedBy = newID
			oldDS.Sleeping = false
			oldDS.Waiting = false
			oldDS.UpdatedAtMs = now.UnixMilli()
			e.pendingContinued = append(e.pendingContinued, oldDS)
		}

		delete(e.sessions, oldID)
		if owner := e.activeNative[oldID]; owner == s.key {
			delete(e.activeNative, oldID)
		}
		if e.watched[oldID] {
			delete(e.watched, oldID)
			e.watched[newID] = true
		}
		s.id = newID
		s.ref = newRef
		if ev.ContinuedFrom != "" {
			// Continuation starts a new hub session stream, not a provisional rename.
			s.renamedFrom = ""
			s.itemCursor = 0
			s.hubCursor = 0
			s.items = nil
			s.turns = nil
			s.legacyTurns = nil
			clear(s.turnByID)
		} else if ev.RenamedFrom != "" {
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
	s.urgentPersist = true
	e.mu.Unlock()

	if ev.ContinuedFrom != "" {
		s.turnsMu.Lock()
		e.mu.Lock()
		skey := s.key
		e.mu.Unlock()
		_ = rewriteSessionTurns(e.stateDir, skey, nil)
		s.turnsMu.Unlock()
	}

	e.host.bindSessionKey(newID, s.key)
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
	if ev.CollaborationMode != "" {
		s.options.CollaborationMode = ev.CollaborationMode
	}
	if ev.Caps != nil {
		s.caps = *ev.Caps
		capsChanged = true
	}
	sid := s.id
	e.mu.Unlock()

	if meta := buildSessionMeta(ev, now); meta != nil {
		e.emitItems(ctx, s, nil, meta, nil, false, false)
	}
	// An agent that refused a drain with ErrTurnBusy for work of its own says
	// with Idle when that work left without a turn: try the queue again.
	if ev.Idle != nil && *ev.Idle {
		defer e.kickDrain(s)
	}
	if ev.AccountID != "" {
		e.notifyEnvelope(ctx, &pb.Envelope{Body: &pb.Envelope_UsageReport{UsageReport: &pb.UsageReport{
			EnvId:           e.id,
			SessionAccounts: map[string]string{sid: ev.AccountID},
		}}})
	}
	if titleChanged || capsChanged {
		e.reportSessions(ctx)
	}
}

func (e *Env) handleTurnEnded(ctx context.Context, s *rtSession, ev runtime.TurnEndedEvent, now time.Time) {
	e.handleTurnEndedItems(ctx, s, ev, now, true)
}

// reloadedTurnStarted is the live start of a turn a reload already read from
// the transcript (skipReloadedEvent): the session works and a queued message
// the turn took leaves the queue, but the turn is neither recorded nor shown
// again.
func (e *Env) reloadedTurnStarted(ctx context.Context, s *rtSession, ev runtime.TurnStartedEvent, now time.Time) {
	e.mu.Lock()
	s.activeTurnStart = nil
	s.activeTurnRec = recordedTurn{TurnID: ev.TurnID, Anchor: ev.NativeAnchor}
	s.lastActivityAt = now
	s.updatedAt = now
	s.turnActive = true
	s.stall.TurnStarted(now)
	s.activeTurnID = ev.TurnID
	s.live = liveTailState{turnID: ev.TurnID}
	if !e.hasOpenInteractionLocked(s.id) {
		s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
	}
	e.mu.Unlock()
	e.dequeue(ctx, s, ev.ClientMsgID)
	e.reportSessions(ctx)
}

// handleTurnEndedItems is handleTurnEnded; without items (a turn a reload
// already showed) it reports no turn-end item and binds no anchor, and
// moves the session on as usual.
func (e *Env) handleTurnEndedItems(ctx context.Context, s *rtSession, ev runtime.TurnEndedEvent, now time.Time, items bool) {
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
	if len(closeEnvs) > 0 {
		s.stall.Progress(now)
	}
	e.pruneClosedIxLocked(now)
	e.mu.Unlock()
	for _, ce := range closeEnvs {
		e.notifyEnvelope(ctx, ce)
	}

	if items {
		// 3. A native anchor known only now is bound to the turn (contract v4).
		e.bindLateAnchor(s, ev)

		// 4. Emit ItemsReport (turn-end item + usage meta) STRICTLY BEFORE SessionsReport!
		it := translateTurnEnded(ev, now)
		meta := buildUsageMeta(ev.Usage)
		e.emitItems(ctx, s, []*pb.Item{it}, meta, nil, false, false)
	} else if meta := buildUsageMeta(ev.Usage); meta != nil {
		e.emitItems(ctx, s, nil, meta, nil, false, false) // its usage still counts
	}

	// 5. Transition HostStatus and send SessionsReport AFTER ItemsReport.
	e.mu.Lock()
	s.turnEnds++
	s.turnActive = false
	s.stall.TurnEnded()
	s.activeTurnID = ""
	s.lastActivityAt = now
	s.updatedAt = now
	s.urgentPersist = true
	dropSteerWordsLocked(s)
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

	// 6. The agent is free: the next queued message goes.
	e.kickDrain(s)
}

// bindLateAnchor records the native anchor a turn reported only when it
// ended (TurnEndedEvent.NativeAnchor) in memory and in turns.jsonl, under
// turnsMu like every turns.jsonl write, so it survives restarts and Rewind
// and Fork can use it.
func (e *Env) bindLateAnchor(s *rtSession, ev runtime.TurnEndedEvent) {
	if ev.NativeAnchor == "" {
		return
	}
	s.turnsMu.Lock()
	defer s.turnsMu.Unlock()
	e.mu.Lock()
	turnID := ev.TurnID
	if turnID == "" {
		turnID = s.activeTurnID
	}
	bound := bindTurnAnchor(s.turns, turnID, ev.NativeAnchor)
	key := s.key
	legacy := s.legacyTurns != nil
	all := slices.Clone(s.turns)
	e.mu.Unlock()
	if !bound {
		return
	}
	var err error
	if legacy {
		err = rewriteSessionTurns(e.stateDir, key, all)
	} else {
		err = appendSessionTurnAnchor(e.stateDir, key, turnID, ev.NativeAnchor)
	}
	if err != nil {
		e.log.Warn("cannot record a turn's late anchor", "session", s.id, "turn_id", turnID, "err", err)
	}
}

func (e *Env) handleInteractionOpened(ctx context.Context, s *rtSession, ev runtime.InteractionOpenedEvent, now time.Time) {
	e.mu.Lock()
	// B13d: never register zombie cards from an exited spool import.
	if s.importing || s.closed {
		e.mu.Unlock()
		return
	}
	if ev.ExpiresAt != nil && !now.Before(*ev.ExpiresAt) {
		e.mu.Unlock()
		return
	}
	pi := buildPendingInteraction(e.id, s.id, ev, now)
	// B4: deduplicate adapter re-emission after Attach without clobbering ixResolving.
	if existing, exists := e.interactions[pi.id]; exists && existing.sessionID == s.id {
		pi.state = existing.state
		e.interactions[pi.id] = pi
		s.urgentPersist = true
		e.mu.Unlock()
		return
	}
	e.interactions[pi.id] = pi
	s.stall.Progress(now)
	s.hostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
	s.updatedAt = now
	s.lastActivityAt = now
	s.urgentPersist = true
	card := proto.Clone(pi.proto).(*pb.Interaction)
	e.mu.Unlock()

	e.notifyEnvelope(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId:       e.id,
		Interaction: card,
	}}})
	e.reportSessions(ctx)
}

func (e *Env) handleInteractionClosed(ctx context.Context, s *rtSession, ev runtime.InteractionClosedEvent) {
	now := e.now()
	e.mu.Lock()
	e.closeInteractionLocked(s, ev.ID, now)
	e.pruneClosedIxLocked(now)
	e.mu.Unlock()

	e.notifyEnvelope(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId:         e.id,
		InteractionId: ev.ID,
		Reason:        toProtoCloseReason(ev.Reason),
	}}})
	e.reportSessions(ctx)
	e.kickDrain(s)
}

func (e *Env) handleSessionClosed(ctx context.Context, s *rtSession, runner runtime.Runner, dt *durableTransport, ev runtime.SessionClosedEvent, now time.Time) {
	e.mu.Lock()
	// Review #3: never let a stale/replaced runner (e.g. from timed-out recycle,
	// restart, or idle release) mutate or delete an active/sleeping session.
	if runner != nil && s.runner != runner {
		var staleSeq uint64
		if dt != nil {
			staleSeq = dt.SeenSeq()
		}
		e.mu.Unlock()
		if dt != nil {
			if ev.Reason != runtime.CloseDetached && !dt.WasDetached() && staleSeq > 0 {
				_ = dt.CommitAck(staleSeq)
			}
			_ = dt.Detach()
		}
		return
	}
	idleRelease := ev.Reason == runtime.CloseIdleReleased || s.releasingIdle
	restarting := s.restarting
	importing := s.importing
	if e.shuttingDown {
		// B1 / review #12 / R3 #4 / R4 #1: Daemon is shutting down cleanly and
		// detaching from surviving holders. Mark pendingPersist when
		// attachAttempts > 0 (and not faulted / faultedRetryPending) so
		// flushPendingCheckpoint writes AttachAttempts=0 to disk BEFORE
		// clearing it in memory, flushing ONCE and preserving SessionRecord.
		if s.attachAttempts > 0 && !s.faulted && !s.faultedRetryPending {
			s.pendingPersist = true
		}
		e.mu.Unlock()
		e.flushPendingCheckpoint(s, nil, false)
		return
	}
	if ev.Reason == runtime.CloseDetached && !restarting && !idleRelease && !importing {
		// Review #1 / R3 #1 / R4 #9: Holder transport detached without StreamExit
		// while daemon is running. Persist the last checkpoint, NEVER Ack, NEVER
		// delete the SessionRecord. If repeated reconnects all ended immediately
		// in an empty CloseDetached and exhausted the backoff budget, confirm
		// the holder has actually exited (StopHolder / cleanupHolderByID == nil)
		// BEFORE transitioning to sleeping or clearing holderID / activeNative.
		unexpected := dt == nil || !dt.WasDetached()
		immediateEmptyDetach := !s.attachHadActivity && s.reconnectAttempt > 0
		if s.runner == runner {
			s.runner = nil
			s.transport = nil
		}
		holderID := s.holderID
		exhausted := s.reconnectAttempt >= len(e.reconnectBackoff)
		canResume := s.caps.Resume && s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) && !s.faulted
		if unexpected && exhausted && immediateEmptyDetach {
			e.mu.Unlock()
			var stopErr error
			if holderID != "" {
				stopErr = e.cleanupHolderByID(ctx, holderID)
			}
			e.mu.Lock()
			if s.closed || s.removed || s.runner != nil {
				e.mu.Unlock()
				return
			}
			s.turnActive = false
			s.activeTurnID = ""
			s.updatedAt = now
			confirmedDead := stopErr == nil
			if confirmedDead && canResume {
				if canonical := s.ref.SessionID(); e.activeNative[canonical] == s.key {
					delete(e.activeNative, canonical)
				}
				s.sleeping = true
				s.attachFailed = false
				s.holderID = ""
				s.reconnectAttempt = 0
				s.attachAttempts = 0
				s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
			} else {
				// Holder could not be confirmed dead (or session cannot resume):
				// mark faulted and keep holderID + activeNative reserved so a
				// second writer can never be opened on the same native session.
				s.sleeping = false
				s.attachFailed = false
				s.faulted = true
				if stopErr != nil {
					s.faultErr = "holder could not be confirmed exited after reconnect exhaustion"
				} else {
					s.faultErr = "holder exited unexpectedly"
				}
				s.hostStatus = pb.HostStatus_HOST_STATUS_UNKNOWN
				if s.holderID != "" && s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) {
					e.activeNative[s.ref.SessionID()] = s.key
				}
			}
			st := e.buildDurableStateLocked(s)
			if confirmedDead && canResume {
				st.HolderID = ""
			}
			e.mu.Unlock()
			e.persistSessionState(s, st)
			e.reportSessions(ctx)
			// No TurnEnded comes for the turn the holder died in: a queued
			// message goes now (waking the session), or the queue stops
			// holding WORKING for a session that cannot take it.
			e.kickDrain(s)
			return
		}
		s.hostStatus = pb.HostStatus_HOST_STATUS_UNKNOWN
		s.attachFailed = true
		s.updatedAt = now
		e.mu.Unlock()

		e.flushPendingCheckpoint(s, nil, true)
		e.reportSessions(ctx)
		if unexpected && holderID != "" {
			e.startReconnect(s, holderID)
		}
		return
	}
	var lastCPSeq uint64
	if s.lastCheckpoint != nil {
		lastCPSeq = s.lastCheckpoint.LastSeq
	}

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

	var finalSeq uint64
	if dt != nil {
		finalSeq = max(lastCPSeq, dt.SeenSeq())
	} else {
		finalSeq = lastCPSeq
	}

	if restarting {
		// Reconfigure or recycle restart in progress; persist finalSeq before
		// Acking old holder so Ack never exceeds persisted LastSeq.
		st := e.buildDurableStateLocked(s)
		if finalSeq > st.LastSeq {
			st.LastSeq = finalSeq
		}
		e.mu.Unlock()
		persistErr := e.persistSessionStateErr(s, st)
		if dt != nil {
			if persistErr == nil && finalSeq > 0 {
				_ = dt.CommitAck(finalSeq)
			}
			_ = dt.Detach()
		}
		return
	}

	if importing {
		// H5 completed_unacked import: importCompletedSpool persists, acks, and cleans up.
		s.closed = true
		e.mu.Unlock()
		return
	}

	if idleRelease {
		s.sleeping = true
		s.releasingIdle = false
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		st := e.buildDurableStateLocked(s)
		if finalSeq > st.LastSeq {
			st.LastSeq = finalSeq
		}
		e.mu.Unlock()

		persistErr := e.persistSessionStateErr(s, st)
		if persistErr != nil {
			e.log.Warn("failed to persist idle-release final checkpoint", "session", s.id, "seq", finalSeq, "err", persistErr)
		}
		if dt != nil {
			if persistErr == nil && finalSeq > 0 {
				_ = dt.CommitAck(finalSeq)
			}
			_ = dt.Detach()
		}
		e.reportSessions(ctx)
		return
	}

	// Non-idle close (EndSession, crash, agent exit): close remaining cards
	// with SESSION_GONE.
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
	e.pruneClosedIxLocked(now)
	sid := s.id
	e.mu.Unlock()

	for _, ce := range closeEnvs {
		e.notifyEnvelope(ctx, ce)
	}

	// Report lost background tasks/schedules clearly before removing session (Rule 5).
	if len(ev.LostTasks) > 0 {
		names := make([]string, 0, len(ev.LostTasks))
		for _, lt := range ev.LostTasks {
			names = append(names, lostTaskLabel(lt))
		}
		notice := &pb.Item{
			Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
			Role:       pb.Role_ROLE_SYSTEM,
			NoticeKind: "warning",
			Text:       "会话已结束，未完成的后台任务已停止：" + strings.Join(names, "、"),
			IsError:    ev.Reason == runtime.CloseCrashed,
		}
		applyEventMeta(notice, ev.EventMeta, now)
		e.emitItems(ctx, s, []*pb.Item{notice}, nil, nil, false, false)
	}

	// Queued messages will not be sent: say which.
	e.cancelQueue(ctx, s)

	// H4 / B2 / v3: Always persist the final checkpoint covering finalSeq BEFORE
	// calling CommitAck so Ack(seq) never exceeds disk LastSeq even under
	// coalesced delta checkpoints. If hub uplink is currently offline and
	// buffered items remain (e.g. already-exited Attach during daemon Start),
	// keep the closed record until Attach replays un-acked items and cleans up.
	e.mu.Lock()
	st := e.buildDurableStateLocked(s)
	if finalSeq > st.LastSeq {
		st.LastSeq = finalSeq
	}
	offlineWithBuffered := e.uplink == nil && len(s.items) > 0
	if s.worktree != nil {
		s.closed = true
	}
	if offlineWithBuffered {
		s.closed = true
		s.importing = true
		s.sleeping = false
		if s.token != "" {
			delete(e.tokens, s.token)
		}
	}
	e.mu.Unlock()

	persistErr := e.persistSessionStateErr(s, st)
	if persistErr != nil {
		e.log.Warn("failed to persist final session checkpoint", "session", s.id, "seq", finalSeq, "err", persistErr)
	}

	if dt != nil {
		if persistErr == nil && finalSeq > 0 {
			_ = dt.CommitAck(finalSeq)
		}
		_ = dt.Detach()
	}

	if offlineWithBuffered {
		return
	}

	e.mu.Lock()
	e.removeSessionLocked(s)
	e.mu.Unlock()
	e.host.unbindSessionKey(sid)
	e.removeSessionRecordFor(s)
	e.reportSessions(ctx)
}

// lostTaskLabel names a background task lost on exit for the App: the
// agent's own description with the kind in Chinese, never the raw kind or
// task id.
func lostTaskLabel(t runtime.BackgroundTask) string {
	kind := "后台任务"
	switch t.Kind {
	case runtime.BgShell:
		kind = "后台命令"
	case runtime.BgAgent:
		kind = "子 agent"
	case runtime.BgWorkflow:
		kind = "工作流"
	case runtime.BgMonitor:
		kind = "监视任务"
	case runtime.BgSchedule:
		kind = "定时唤醒"
	}
	if desc := strings.TrimSpace(t.Description); desc != "" {
		return desc + "（" + kind + "）"
	}
	return kind
}

func (e *Env) removeSessionLocked(s *rtSession) {
	e.rememberFolderLocked(s)
	e.rememberEndedWorktreeLocked(s)
	s.closed = true
	s.removed = true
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

func (e *Env) removeSessionRecordFor(s *rtSession) {
	if s.worktree != nil {
		e.worktreeMu.Lock()
		defer e.worktreeMu.Unlock()
	}
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	s.turnsMu.Lock()
	defer s.turnsMu.Unlock()
	if s.worktree != nil {
		e.saveEndedWorktree(s)
		return
	}
	_ = removeSessionRecord(e.stateDir, s.key)
}

func (e *Env) notifyEnvelope(ctx context.Context, env *pb.Envelope) {
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.mu.Lock()
	up := e.uplink
	e.mu.Unlock()
	if up != nil {
		_ = up.Notify(ctx, env)
	}
}

func (e *Env) flushLiveTail(ctx context.Context, s *rtSession, force bool) {
	now := e.now()
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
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
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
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
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()
	e.emitItemsNotifyLocked(ctx, s, items, meta, todos, todosSet, rewritten)
}

// emitItemsNotifyLocked is emitItems for a caller that holds notifyMu.
func (e *Env) emitItemsNotifyLocked(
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
	if rewritten {
		s.toolItems = nil
	}
	items = s.toolItems.filter(items)
	for _, it := range items {
		s.itemCursor++
		if bi, err := encodeBufferedItem(s.itemCursor, it); err == nil {
			s.items = append(s.items, bi)
			if len(s.items) > maxBufferedItems {
				s.items = s.items[len(s.items)-maxBufferedItems:]
			}
			s.mentionedItems = append(s.mentionedItems, string(bi.Item))
			if len(s.mentionedItems) > maxMentionedItems {
				s.mentionedItems = s.mentionedItems[len(s.mentionedItems)-maxMentionedItems:]
			}
		}
	}
	newCur := s.itemCursor
	hist := s.historyID
	sid := s.id
	up := e.uplink
	e.mu.Unlock()

	if up == nil || (len(items) == 0 && meta == nil && !todosSet && !rewritten) {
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
	e.notifyMu.Lock()
	defer e.notifyMu.Unlock()

	e.mu.Lock()
	up := e.uplink
	if up == nil {
		e.mu.Unlock()
		return
	}
	rep, continued := e.sessionsReportLocked()
	e.mu.Unlock()
	e.sendSessionsReport(ctx, up, rep, continued)
}

// The caller holds notifyMu. A failed write must leave the full list and
// any one-shot continuations eligible for the next report.
func (e *Env) sendSessionsReport(ctx context.Context, up Uplink, rep *pb.Envelope, continued []*pb.DaemonSession) error {
	if rep == nil {
		return nil
	}
	if err := up.Notify(ctx, rep); err != nil {
		e.mu.Lock()
		e.reported = nil
		e.pendingContinued = append(continued, e.pendingContinued...)
		e.mu.Unlock()
		return err
	}
	return nil
}

func (e *Env) sessionsReportLocked() (*pb.Envelope, []*pb.DaemonSession) {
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
	for _, id := range slices.Sorted(maps.Keys(e.endedWorktrees)) {
		if e.sessions[id] == nil {
			r.Sessions = append(r.Sessions, endedWorktreeReport(e.endedWorktrees[id]))
		}
	}
	// B8c: include one-shot NOT_RUNNING + ContinuedBy entries for sessions that
	// transitioned via ContinuedFrom, then clear them once included in a report.
	continued := e.pendingContinued
	if len(continued) > 0 {
		for _, oldDS := range continued {
			r.Sessions = append(r.Sessions, proto.Clone(oldDS).(*pb.DaemonSession))
		}
		e.pendingContinued = nil
	}
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(r)
	if string(b) == string(e.reported) {
		return nil, nil
	}
	e.reported = b
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: r}}, continued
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
	parent := s.parentSession
	if leader := e.byKey[parent]; leader != nil {
		parent = leader.id
	}
	ds := &pb.DaemonSession{
		ParentSessionId:   parent,
		SessionId:         s.id,
		Agent:             string(s.ref.Agent),
		AgentSessionId:    s.ref.NativeID,
		Title:             title,
		Cwd:               s.cwd,
		Launcher:          s.launcher.Name,
		WorkspaceName:     wsName,
		HostStatus:        reportedStatusLocked(s),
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
		BusyDefault:       protocol.BusyDefaultAfterTurn,
		Worktree:          s.worktree.report(),
	}
	if s.monitoredTurn() {
		ds.StalledSinceMs, ds.StallStep = s.stall.State()
	}
	return ds
}

func (s *rtSession) monitoredTurn() bool {
	return s.turnActive && s.runner != nil && !s.importing && !s.sleeping && !s.closed && s.hostStatus != pb.HostStatus_HOST_STATUS_BLOCKED
}

// Turn boundaries and interactions update the tracker with their state changes.
// Other events, including deltas and checkpoints, clear a stall even without items.
func (s *rtSession) observeRunnerEvent(ev runtime.Event, now time.Time) bool {
	if !s.monitoredTurn() {
		return false
	}
	switch ev.(type) {
	case runtime.TurnStartedEvent, runtime.TurnEndedEvent, runtime.InteractionOpenedEvent, runtime.InteractionClosedEvent:
		return false
	}
	s.stall.Progress(now)
	_, _, changed := s.stall.Check(now)
	return changed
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
		Worktree:          ds.Worktree,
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

func (e *Env) pendingInteractionsForLocked(sessionID string) []runtime.InteractionOpenedEvent {
	var out []runtime.InteractionOpenedEvent
	for _, ix := range e.interactions {
		if ix.sessionID == sessionID && ix.state != ixClosed && ix.sourceEvent.ID != "" {
			out = append(out, ix.sourceEvent)
		}
	}
	slices.SortFunc(out, func(a, b runtime.InteractionOpenedEvent) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (e *Env) pruneClosedIxLocked(now time.Time) {
	for id, at := range e.closedIx {
		if now.Sub(at) > closedIxKeep {
			delete(e.closedIx, id)
		}
	}
}

func (e *Env) closeInteractionLocked(s *rtSession, id string, now time.Time) {
	ix := e.interactions[id]
	if ix != nil {
		ix.state = ixClosed
		delete(e.interactions, id)
	}
	e.closedIx[id] = now
	if s == nil {
		return
	}
	if !s.sleeping && !s.closed && !e.hasOpenInteractionLocked(s.id) {
		if s.turnActive {
			// Respond and the runner's close event can both close the same card.
			if ix != nil || s.hostStatus == pb.HostStatus_HOST_STATUS_BLOCKED {
				s.stall.Progress(now)
			}
			s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
		} else {
			s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		}
	}
	s.updatedAt = now
	s.urgentPersist = true
}

func (e *Env) liveRunner(sessionID string) (*rtSession, runtime.Runner, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil {
		return nil, nil, protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
	}
	if s.runner == nil || s.closed {
		return nil, nil, refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话未在运行")
	}
	return s, s.runner, nil
}

func (e *Env) sessionCwd(sessionID string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[sessionID]
	if s == nil || s.cwd == "" {
		return "", protocol.Errorf(protocol.CodeNotFound, msgSessionNotFound)
	}
	return s.cwd, nil
}

func (e *Env) buildDurableStateLocked(s *rtSession) runtime.RunnerState {
	if s.lastCheckpoint != nil {
		st := *cloneRunnerState(s.lastCheckpoint)
		if st.Version == 0 {
			st.Version = sessionStateVersion
		}
		if s.ref.NativeID != "" {
			st.Ref = s.ref
		}
		if s.holderID != "" {
			st.HolderID = s.holderID
		}
		if s.cwd != "" {
			st.Cwd = s.cwd
		}
		st.Options = s.options
		if s.historyID != "" {
			st.HistoryID = s.historyID
		}
		st.ActiveTurnID = s.activeTurnID
		return st
	}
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

func cloneRunnerState(st *runtime.RunnerState) *runtime.RunnerState {
	if st == nil {
		return nil
	}
	cp := *st
	cp.Launcher = cloneLauncher(st.Launcher)
	cp.AdapterState = slices.Clone(st.AdapterState)
	return &cp
}

func (e *Env) persistSessionState(s *rtSession, st runtime.RunnerState) {
	if err := e.persistSessionStateErr(s, st); err != nil && !errors.Is(err, errHeldBack) {
		e.log.Warn("failed to persist runtime session state", "session", s.id, "err", err)
	}
}

func (e *Env) persistSessionStateErr(s *rtSession, st runtime.RunnerState) error {
	return e.persistSessionStateOpts(s, st, false, false)
}

// errHeldBack: a hand-back is held, so the record kept an older checkpoint
// than the one asked for, or the write waits for the next flush. Nothing
// past what is on disk may be acked.
var errHeldBack = errors.New("a held hand-back keeps the checkpoint on disk")

func (e *Env) persistSessionStateOpts(s *rtSession, st runtime.RunnerState, clearAttempts, clearFaulted bool) error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	e.mu.Lock()
	if s.removed {
		e.mu.Unlock()
		return nil
	}
	if st.HolderID == "" {
		st.HolderID = s.holderID
	}
	// Review #6: never patch a higher LastSeq onto a stale AdapterState. Under
	// persistMu, adopt the complete fresher s.lastCheckpoint snapshot when
	// available for the same holder; if st is still strictly older than disk,
	// skip this out-of-band write altogether.
	if st.HolderID != "" && s.lastCheckpoint != nil && s.lastCheckpoint.HolderID == st.HolderID && s.lastCheckpoint.LastSeq > st.LastSeq {
		fresher := *cloneRunnerState(s.lastCheckpoint)
		fresher.Options = s.options
		st = fresher
	}
	if st.HolderID != "" && st.HolderID == s.persistedHolder && st.LastSeq < s.persistedSeq {
		e.mu.Unlock()
		return nil
	}
	heldBack := false
	if heldHandBackLocked(s) && st.HolderID != "" && st.LastSeq > 0 {
		// A hand-back waits for its entry's send to settle (finishSettled):
		// no checkpoint past it reaches disk, so a crash meanwhile replays
		// it. The record keeps the checkpoint last written; with none for
		// this holder, the write waits for the next flush.
		if p := s.persistedState; p != nil && p.HolderID == st.HolderID {
			heldBack = p.LastSeq < st.LastSeq
			keep := *cloneRunnerState(p)
			keep.Options = s.options
			st = keep
		} else {
			s.pendingPersist = true
			e.mu.Unlock()
			return errHeldBack
		}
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
	// R5 #3: after a faulted retry attached, the breaker stays armed on disk
	// until the first post-attach checkpoint clears it (clearFaulted), as
	// long as the session still runs on that holder.
	faulted := s.faulted || (s.faultedRetryPending && !s.sleeping && !s.closed)
	faultErr := s.faultErr
	attachAttempts := s.attachAttempts
	if clearFaulted {
		faulted = false
		faultErr = ""
	}
	if clearAttempts {
		attachAttempts = 0
	}
	rec := &SessionRecord{
		SessionKey:          s.key,
		SessionID:           s.id,
		HistoryID:           s.historyID,
		State:               st,
		Title:               s.title,
		WorkspaceName:       s.workspaceName,
		Repo:                s.repo,
		Worktree:            s.worktree,
		Sleeping:            s.sleeping,
		Closed:              s.closed,
		Faulted:             faulted,
		FaultErr:            faultErr,
		AttachAttempts:      attachAttempts,
		PendingPrompt:       s.pendingPrompt,
		LedgerCursor:        s.ledgerCursor,
		SessionToken:        s.token,
		ItemCursor:          s.itemCursor,
		HubCursor:           s.hubCursor,
		CreatedAt:           s.createdAt,
		UpdatedAt:           s.updatedAt,
		LastActivityAt:      s.lastActivityAt,
		BufferedItems:       slices.Clone(s.items),
		PendingInteractions: e.pendingInteractionsForLocked(s.id),
		Turns:               slices.Clone(s.legacyTurns),
		Role:                int32(s.role),
		ParentSessionID:     s.parentSession,
		NativeHistoryID:     s.nativeHistoryID,
		NativeCursor:        s.nativeCursor,
		NativeCursorStale:   s.nativeCursorStale,
	}
	rec.SentSteers, rec.SentSteerIDs = splitSentSteers(s.sentSteers)
	e.mu.Unlock()
	if err := saveSessionRecord(e.stateDir, rec); err != nil {
		return err
	}
	if clearAttempts || clearFaulted {
		// R4 #1 & #2: apply in-memory breaker reset ONLY after disk save succeeds.
		e.mu.Lock()
		if clearAttempts {
			s.attachAttempts = 0
		}
		if clearFaulted {
			s.faulted = false
			s.faultErr = ""
			s.faultedRetryPending = false
		}
		e.mu.Unlock()
	}
	if st.HolderID != "" {
		s.persistedHolder = st.HolderID
		s.persistedSeq = st.LastSeq
		s.persistedState = cloneRunnerState(&st)
	}
	if heldBack {
		return errHeldBack
	}
	return nil
}

// --- Session recovery, panic isolation, and cleanup helpers ---

func (e *Env) isCurrentRunner(s *rtSession, runner runtime.Runner) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return s.runner == runner
}

// handleConsumePanic isolates a panic inside consumeEvents (e.g. an adapter or
// translator panic on a poison frame): logs the stack, detaches without Ack,
// persists Faulted=true so daemon restarts do not replay into a crash loop, and
// reports the session as HOST_STATUS_UNKNOWN so the user can end it manually.
func (e *Env) handleConsumePanic(s *rtSession, runner runtime.Runner, dt *durableTransport, recovered any) {
	msg := fmt.Sprintf("runtime panic: %v", recovered)
	e.log.Error("panic in runtime session event loop; isolating session",
		"session", s.id, "panic", recovered, "stack", string(debug.Stack()))
	if dt != nil {
		_ = dt.Detach()
	}
	// Review #4: drain remaining runner events asynchronously after detach so
	// the adapter's readLoop goroutine never blocks forever on a full Events().
	if runner != nil {
		go func(ch <-chan runtime.Event) {
			for range ch {
			}
		}(runner.Events())
	}
	now := e.now()
	e.mu.Lock()
	if s.runner == runner || s.runner == nil {
		s.runner = nil
		s.transport = nil
	}
	s.faulted = true
	s.faultErr = msg
	s.attachFailed = false
	s.turnActive = false
	s.activeTurnID = ""
	s.hostStatus = pb.HostStatus_HOST_STATUS_UNKNOWN
	s.updatedAt = now
	st := e.buildDurableStateLocked(s)
	e.mu.Unlock()

	e.persistSessionState(s, st)
	ctx := context.Background()
	notice := &pb.Item{
		Kind:       pb.ItemKind_ITEM_KIND_NOTICE,
		Role:       pb.Role_ROLE_SYSTEM,
		NoticeKind: "error",
		Text:       "会话出现异常，已暂停同步。重新发一条消息可尝试恢复，或结束会话清理。",
		IsError:    true,
		TsMs:       now.UnixMilli(),
	}
	e.emitItems(ctx, s, []*pb.Item{notice}, nil, nil, false, false)
	e.reportSessions(ctx)
}

// abortUnregisteredRunner terminates, drains, Acks, detaches, and cleans up a
// newly opened runner that was rejected (e.g. Rule 3 collision) before any
// event consumer was started for it. Close runs in a separate goroutine while
// this goroutine drains Events() concurrently so adapters whose Close acquires
// their event-emission lock cannot deadlock on a full Events() buffer (review #14).
func (e *Env) abortUnregisteredRunner(ctx context.Context, runner runtime.Runner, dt *durableTransport, holderID string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), min(e.closeGraceTimeout, 2*time.Second))
	defer cancel()
	if runner != nil {
		closeDone := make(chan struct{})
		go func(r runtime.Runner) {
			defer close(closeDone)
			_ = r.Close(cctx, true)
		}(runner)

		evCh := runner.Events()
		var maxCP uint64
		timedOut := false
	drainLoop:
		for {
			select {
			case ev, ok := <-evCh:
				if !ok {
					break drainLoop
				}
				if cp, isCP := ev.(runtime.CheckpointEvent); isCP && cp.State.LastSeq > maxCP {
					maxCP = cp.State.LastSeq
				}
			case <-cctx.Done():
				timedOut = true
				break drainLoop
			}
		}
		if timedOut {
			if dt != nil {
				_ = dt.Detach()
			}
			go func(ch <-chan runtime.Event) {
				for range ch {
				}
			}(evCh)
		}
		select {
		case <-closeDone:
		case <-cctx.Done():
		}
		if dt != nil {
			finalSeq := max(maxCP, dt.SeenSeq())
			if !timedOut && finalSeq > 0 {
				_ = dt.CommitAck(finalSeq)
			}
			_ = dt.Detach()
		}
	} else if dt != nil {
		_ = dt.Detach()
	}
	if holderID != "" {
		_ = e.holders.Cleanup(cctx, holderID)
	}
}

// cleanupHolderByID terminates/acks and removes a surviving holder referenced by
// a faulted or attach-failed session when the user manually calls EndSession.
func (e *Env) cleanupHolderByID(ctx context.Context, holderID string) error {
	if holderID == "" {
		return nil
	}
	return e.cleanupUntrackedHolder(ctx, SurvivingHolder{HolderID: holderID, Alive: true})
}

// startReconnect spawns a single tracked backoff reconnect loop for a session
// whose holder connection dropped unexpectedly or failed initial Start Attach.
func (e *Env) startReconnect(s *rtSession, holderID string) {
	if holderID == "" {
		return
	}
	e.mu.Lock()
	if e.shuttingDown || s.closed || s.removed || s.ending || s.sleeping || s.faulted || s.reconnecting || s.runner != nil || s.adapter == nil {
		e.mu.Unlock()
		return
	}
	if s.reconnectAttempt >= len(e.reconnectBackoff) {
		e.mu.Unlock()
		return
	}
	s.reconnecting = true
	e.wg.Add(1)
	e.mu.Unlock()

	go e.reconnectHolder(s, holderID)
}

func (e *Env) reconnectHolder(s *rtSession, holderID string) {
	defer e.wg.Done()
	defer func() {
		e.mu.Lock()
		s.reconnecting = false
		e.mu.Unlock()
	}()

	for {
		e.mu.Lock()
		if e.shuttingDown || s.closed || s.removed || s.ending || s.sleeping || s.faulted || s.runner != nil || s.adapter == nil {
			e.mu.Unlock()
			return
		}
		attemptIdx := s.reconnectAttempt
		if attemptIdx >= len(e.reconnectBackoff) {
			e.mu.Unlock()
			return
		}
		delay := e.reconnectBackoff[attemptIdx]
		s.reconnectAttempt = attemptIdx + 1
		e.mu.Unlock()

		timer := time.NewTimer(delay)
		select {
		case <-e.shutdownCh:
			timer.Stop()
			return
		case <-timer.C:
		}

		e.mu.Lock()
		if e.shuttingDown || s.closed || s.removed || s.ending || s.sleeping || s.faulted || s.runner != nil || s.adapter == nil {
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()

		s.sendMu.Lock()
		err := e.reattachSessionLocked(context.Background(), s, false)
		s.sendMu.Unlock()
		if err == nil {
			e.log.Info("reconnected to surviving holder", "session", s.id, "holder", holderID, "attempt", attemptIdx+1)
			e.verifyQueueAfterReattach(context.Background(), s)
			return
		}
		e.log.Warn("holder reconnect attempt failed", "session", s.id, "holder", holderID, "attempt", attemptIdx+1, "err", err)
	}
}

// finishDeadHolderSpoolLocked drains any remaining spooled frames from a dead or
// completed holder encountered during reconnect/reattach and transitions a
// resumable session to sleeping (or closes a non-resumable session).
// Caller must hold s.sendMu.
func (e *Env) finishDeadHolderSpoolLocked(ctx context.Context, s *rtSession, holderID string, rawTr runtime.Transport, terminated bool) (resumedSleeping bool) {
	e.mu.Lock()
	ad := s.adapter
	st := e.buildDurableStateLocked(s)
	canResume := s.caps.Resume && s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) && !s.faulted
	e.mu.Unlock()

	var finalSeq uint64 = st.LastSeq
	timedOut := false
	var dt *durableTransport

	if rawTr != nil && ad != nil {
		ictx, cancel := context.WithTimeout(ctx, e.importTimeout)
		dt = newDurableTransport(rawTr, st.LastSeq)
		runner, err := ad.Attach(ictx, e.host, dt, st)
		if err == nil {
			e.mu.Lock()
			s.importing = true
			e.mu.Unlock()
			var lastCP *runtime.RunnerState
			evCh := runner.Events()
			for evCh != nil {
				select {
				case ev, ok := <-evCh:
					if !ok {
						evCh = nil
						continue
					}
					if cp, isCP := ev.(runtime.CheckpointEvent); isCP {
						lastCP = cloneRunnerState(&cp.State)
						continue
					}
					e.handleEvent(ictx, s, runner, dt, ev)
				case <-ictx.Done():
					timedOut = true
					_ = dt.Detach()
					go func(ch <-chan runtime.Event) {
						for range ch {
						}
					}(evCh)
					evCh = nil
				}
			}
			if lastCP != nil {
				st = *lastCP
			}
			if timedOut {
				finalSeq = st.LastSeq
			} else {
				finalSeq = max(st.LastSeq, dt.SeenSeq())
				st.LastSeq = finalSeq
			}
		} else {
			_ = dt.Detach()
			dt = nil
		}
		cancel()
	}

	restoreSleeping := !timedOut && canResume && (terminated || rawTr == nil)
	// Also treat a completed spool whose holder died without StreamExit as resumable.
	if !timedOut && canResume {
		restoreSleeping = true
	}

	e.mu.Lock()
	if canonical := s.ref.SessionID(); e.activeNative[canonical] == s.key {
		delete(e.activeNative, canonical)
	}
	s.runner = nil
	s.transport = nil
	s.importing = false
	s.turnActive = false
	s.activeTurnID = ""
	s.updatedAt = e.now()
	if !timedOut {
		s.attachAttempts = 0
	}
	if restoreSleeping {
		s.closed = false
		s.sleeping = true
		s.attachFailed = false
		s.faulted = false
		s.faultErr = ""
		s.holderID = ""
		s.reconnectAttempt = 0
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
		st.HolderID = ""
	} else {
		s.closed = true
		s.sleeping = false
		s.attachFailed = false
	}
	hasBuffered := len(s.items) > 0
	sid := s.id
	e.mu.Unlock()

	persistErr := e.persistSessionStateErr(s, st)
	if dt != nil && !timedOut {
		if persistErr == nil && finalSeq > 0 {
			_ = dt.CommitAck(finalSeq)
		}
		_ = dt.Detach()
	}
	if !timedOut && holderID != "" {
		_ = e.holders.Cleanup(ctx, holderID)
	}
	if !restoreSleeping && !hasBuffered {
		e.mu.Lock()
		e.removeSessionLocked(s)
		e.mu.Unlock()
		e.host.unbindSessionKey(sid)
		if !timedOut {
			e.removeSessionRecordFor(s)
		}
	}
	e.reportSessions(ctx)
	if restoreSleeping {
		// The dead holder's turn is over: a queued message goes now.
		e.kickDrain(s)
	}
	return restoreSleeping
}

// reattachSessionLocked reconnects to s.holderID using the session's durable
// checkpoint state. When allowFaulted is true (explicit user SendMessage retry),
// a previously faulted session is given one Attach attempt and cleared on success.
// Caller must hold s.sendMu.
func (e *Env) reattachSessionLocked(ctx context.Context, s *rtSession, allowFaulted bool) (retErr error) {
	e.mu.Lock()
	if e.shuttingDown {
		e.mu.Unlock()
		return refused(pb.Refusal_REFUSAL_ENV_OFFLINE, msgEnvShuttingDown)
	}
	if s.runner != nil {
		e.mu.Unlock()
		return nil
	}
	if s.ending {
		e.mu.Unlock()
		return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionEnding)
	}
	if s.closed || s.removed || (s.faulted && !allowFaulted) {
		e.mu.Unlock()
		return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionUnavailable)
	}
	ad := s.adapter
	holderID := s.holderID
	wasFaulted := s.faulted
	st := e.buildDurableStateLocked(s)
	e.mu.Unlock()

	if ad == nil || holderID == "" {
		return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionUnavailable)
	}

	cctx, cancel := context.WithTimeout(ctx, min(e.closeGraceTimeout, 5*time.Second))
	defer cancel()
	rawTr, err := e.holders.Connect(cctx, holderID, st.LastSeq)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			if e.finishDeadHolderSpoolLocked(ctx, s, holderID, nil, true) {
				return nil
			}
			return runtime.ErrSessionClosed
		}
		return err
	}
	if sp, isSpool := rawTr.(spoolTransport); isSpool {
		if e.finishDeadHolderSpoolLocked(ctx, s, holderID, rawTr, sp.isCompletedSpool()) {
			return nil
		}
		return runtime.ErrSessionClosed
	}

	// Persist incremented AttachAttempts BEFORE invoking ad.Attach (#4) for
	// non-faulted sessions. For Faulted retries, keep Faulted=true armed on
	// disk until the first post-attach checkpoint persists (R4 #2).
	var prevAttempts int
	if !wasFaulted {
		e.mu.Lock()
		prevAttempts = s.attachAttempts
		s.attachAttempts = prevAttempts + 1
		e.mu.Unlock()
		e.persistSessionState(s, st)
	}

	dt := newDurableTransport(rawTr, st.LastSeq)

	var runner runtime.Runner
	var panicked bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				err = fmt.Errorf("panic reattaching holder %s: %v", holderID, r)
				e.log.Error("panic during holder reattach; isolating session", "session", s.id, "holder", holderID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		runner, err = ad.Attach(cctx, e.host, dt, st)
	}()
	if err != nil {
		_ = dt.Detach()
		if panicked {
			e.mu.Lock()
			s.faulted = true
			s.faultErr = err.Error()
			s.faultedRetryPending = false
			s.attachFailed = false
			s.hostStatus = pb.HostStatus_HOST_STATUS_UNKNOWN
			e.mu.Unlock()
			e.persistSessionState(s, st)
			e.reportSessions(ctx)
		} else if !wasFaulted {
			// R4 #11: a non-crash Attach error (e.g. reconnect backoff) must not
			// accumulate the crash circuit-breaker counter.
			e.mu.Lock()
			s.attachAttempts = prevAttempts
			e.mu.Unlock()
			e.persistSessionState(s, st)
		}
		return err
	}

	loopDone := make(chan struct{})
	e.mu.Lock()
	// s.ending: EndSession began stopping this holder while Attach ran
	// (R6 low 6); leave it to that, with no runner on the holder.
	if e.shuttingDown || s.closed || s.removed || s.ending || s.runner != nil {
		ending := s.ending
		e.mu.Unlock()
		_ = dt.Detach()
		if ending {
			return refused(pb.Refusal_REFUSAL_SESSION_OFFLINE, msgSessionEnding)
		}
		if !wasFaulted {
			e.mu.Lock()
			s.attachAttempts = prevAttempts
			e.mu.Unlock()
			e.persistSessionState(s, st)
		}
		return nil
	}
	s.runner = runner
	s.transport = dt
	s.caps = runner.Caps()
	s.attachFailed = false
	// R5 #3: with a runner attached the session takes messages again
	// (s.faulted only means "isolated, nothing attached"). After a faulted
	// retry the breaker stays armed on disk (faultedRetryPending:
	// Faulted and AttachAttempts) until the first post-attach checkpoint
	// (LastSeq > s.connectSeq) persists (R4 #2); a reconnect keeps it armed.
	s.faulted = false
	if wasFaulted {
		s.faultedRetryPending = true
	} else if !s.faultedRetryPending {
		s.faultErr = ""
	}
	s.connectedAt = e.now()
	s.connectSeq = st.LastSeq
	if s.turnActive {
		s.stall.Progress(s.connectedAt)
	}
	s.attachHadActivity = false
	s.loopDone = loopDone
	// Review #7: ensure Rule 3 activeNative ownership is held on reattach.
	if s.ref.NativeID != "" && !isProvisionalID(s.ref.NativeID) {
		e.activeNative[s.ref.SessionID()] = s.key
	}
	if e.hasOpenInteractionLocked(s.id) {
		s.hostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
	} else if s.turnActive {
		s.hostStatus = pb.HostStatus_HOST_STATUS_WORKING
	} else {
		s.hostStatus = pb.HostStatus_HOST_STATUS_IDLE
	}
	s.updatedAt = e.now()
	e.wg.Add(1)
	e.mu.Unlock()

	go e.consumeEvents(s, runner, dt, loopDone)
	e.reportSessions(ctx)
	return nil
}

// --- Turn history tracking & TurnRef resolution ---

// recordTurnLocked appends one observed TurnStartedEvent to the session's turn
// log. Prompts are TrimSpace-normalized and capped at 4 KiB (+ len + SHA-256).
// If TurnID collides with an earlier turn in the same session, the TurnID is
// marked ambiguous (turnIDAmbiguous) so resolution refuses to guess and returns
// CodeNotFound (review R3 #3/#9).
func (e *Env) recordTurnLocked(s *rtSession, ev runtime.TurnStartedEvent) (duplicate bool, existingPromptLen int, recTurn recordedTurn) {
	if s.turnByID == nil {
		s.turnByID = map[string]int{}
	}
	recTurn = makeRecordedTurn(ev.TurnID, ev.NativeAnchor, ev.Prompt)
	recTurn.ClientMsgID = ev.ClientMsgID
	idx := len(s.turns)
	s.turns = append(s.turns, recTurn)
	if ev.TurnID != "" {
		if prevIdx, exists := s.turnByID[ev.TurnID]; exists {
			s.turnByID[ev.TurnID] = turnIDAmbiguous
			if prevIdx >= 0 && prevIdx < len(s.turns) {
				if s.turns[prevIdx].PromptLen > 0 {
					return true, s.turns[prevIdx].PromptLen, recTurn
				}
				return true, len(s.turns[prevIdx].Prompt), recTurn
			}
			return true, 0, recTurn
		}
		s.turnByID[ev.TurnID] = idx
	}
	return false, 0, recTurn
}

func rebuildTurnIndexLocked(s *rtSession) {
	s.turnByID = make(map[string]int, len(s.turns))
	for i, t := range s.turns {
		if t.TurnID != "" {
			if _, exists := s.turnByID[t.TurnID]; exists {
				s.turnByID[t.TurnID] = turnIDAmbiguous
			} else {
				s.turnByID[t.TurnID] = i
			}
		}
	}
}

// resolveTurnRefLocked resolves a client-supplied target against the
// session's recorded turns and returns the TurnRef{TurnID, Anchor} handed to
// the adapter (contract v4: adapters never see prompts). A legacy client
// names the turn by prompt and skip, the number of LATER turns with the same
// TrimSpace-normalized prompt (docs/protocol.md); that is translated to the
// turn's native anchor, comparing prompts over 4 KiB by the full-text hash.
// Returns CodeNotFound, never guessing, when the turn is unknown or
// ambiguous, or when a legacy target has no anchor. verb names the operation
// in that error: "回退" for Rewind, "分叉" for Fork (R5 #7).
func (e *Env) resolveTurnRefLocked(s *rtSession, ref runtime.TurnRef, prompt string, skip uint32, verb string) (runtime.TurnRef, int, error) {
	if ref.IsEmpty() {
		if strings.TrimSpace(prompt) == "" {
			return runtime.TurnRef{}, -1, nil
		}
		probe := makeRecordedTurn("", "", prompt)
		var seen uint32
		for i := len(s.turns) - 1; i >= 0; i-- {
			if !s.turns[i].matchesPrompt(probe) {
				continue
			}
			if seen < skip {
				seen++
				continue
			}
			t := s.turns[i]
			if t.Anchor == "" {
				return runtime.TurnRef{}, -1, protocol.Errorf(protocol.CodeNotFound, msgTurnNoAnchor, verb)
			}
			return runtime.TurnRef{TurnID: t.TurnID, Anchor: t.Anchor}, i, nil
		}
		return runtime.TurnRef{}, -1, protocol.Errorf(protocol.CodeNotFound, msgTurnNotFound, verb)
	}
	idx := -1
	if ref.TurnID != "" {
		i, ok := s.turnByID[ref.TurnID]
		if !ok || i == turnIDAmbiguous || i < 0 || i >= len(s.turns) {
			return runtime.TurnRef{}, -1, protocol.Errorf(protocol.CodeNotFound, msgTurnNotFound, verb)
		}
		if ref.Anchor != "" && s.turns[i].Anchor != "" && s.turns[i].Anchor != ref.Anchor {
			return runtime.TurnRef{}, -1, protocol.Errorf(protocol.CodeNotFound, "要%s的轮次与锚点不匹配", verb)
		}
		idx = i
	} else {
		matches := 0
		for i, t := range s.turns {
			if t.Anchor == ref.Anchor {
				idx = i
				matches++
			}
		}
		if matches != 1 {
			return runtime.TurnRef{}, -1, protocol.Errorf(protocol.CodeNotFound, "找不到要%s的对话位置", verb)
		}
	}

	t := s.turns[idx]
	out := runtime.TurnRef{TurnID: t.TurnID, Anchor: t.Anchor}
	if out.TurnID == "" {
		out.TurnID = ref.TurnID
	}
	if out.Anchor == "" {
		out.Anchor = ref.Anchor
	}
	return out, idx, nil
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
