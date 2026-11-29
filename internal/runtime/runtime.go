// Package runtime defines the headless agent runtime contract implemented by
// built-in agent adapters and consumed by the daemon's runtime environment.
//
// This package depends only on the Go standard library so adapters, holder
// clients, and protocol mappers can share it without circular dependencies.
package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"
)

// Kind identifies a coding agent backend ("claude", "codex", "pi", "grok", "agy", ...).
type Kind string

const (
	KindClaude Kind = "claude"
	KindCodex  Kind = "codex"
	KindPi     Kind = "pi"
	KindGrok   Kind = "grok"
	KindAgy    Kind = "agy"
)

// SessionRef identifies a session within one environment.
// SessionID always formats as "<agent>:<native_id>".
type SessionRef struct {
	Agent    Kind   `json:"agent"`
	NativeID string `json:"native_id"`
}

// SessionID returns "<agent>:<native_id>", or "" when NativeID is unset.
func (r SessionRef) SessionID() string {
	if r.NativeID == "" {
		return ""
	}
	return string(r.Agent) + ":" + r.NativeID
}

// TurnWhen specifies how Runner.Send places a user message relative to a running turn.
//
// After-turn queueing ("after_turn") is NOT an adapter responsibility; it is owned
// exclusively by RuntimeEnv:
//   - RuntimeEnv persists each session's after-turn queue on disk (under ~/.bonfire).
//   - Default mid-turn delivery when a client does not specify one is uniformly
//     "after_turn" ("wait for current turn to end") across all agents.
//   - After TurnEndedEvent settles, RuntimeEnv drains queued messages in order by
//     calling Runner.Send(ctx, TurnInput{When: WhenNowIfIdle, ...}).
//   - If the agent starts an autonomous wakeup turn between turns (background wake,
//     scheduled wake, compaction, continuation), RuntimeEnv waits for that turn to
//     settle before draining the next queued user message.
//   - "Send now" promotes a queued entry by sending it via Runner.Send(WhenSteer);
//     when !Caps.Steer, "send now" is unavailable.
//   - Withdrawing one item or clearing the queue is handled locally in RuntimeEnv
//     without writing to the adapter.
//   - A drain Send that returns ErrTurnBusy (the agent opened a turn of its own, the
//     agent has work of its own queued, a steer's outcome is still open, or an
//     interaction is still open) is not a failure: the entry stays at the head of the queue and RuntimeEnv retries after
//     the next TurnEndedEvent or interaction resolution. RuntimeEnv also tries to
//     drain on a SessionMetaEvent with Idle true: work the agent queued on its own
//     (or a steer it accepted) can end without running, and no TurnEndedEvent
//     follows then.
//     Idle is only a hint to try again, not a statement that the session is idle. A drain Send that fails for any other reason stops
//     draining and surfaces the error on that entry; later entries wait for the user.
//   - A steer the agent never consumed (QueueEvent with State QueueDiscarded or
//     QueueRefused, or DispositionNotThisTurn after the one retry) goes back to the
//     head of the local queue so the user's words are never silently lost. Each
//     steer ends once: taken by the agent, or handed back once. Taken is either a
//     MessageEvent with Interjection and the steer's ClientMsgID (read in the
//     running turn) or, for a steer that came too late for its turn, an
//     agent-initiated TurnStartedEvent with Trigger user and that ClientMsgID (the
//     agent runs it as a turn of its own). When Grok identifies a fallback steer
//     after its turn already ended, QueueCompleted reports that it was taken.
//     Pi may report QueueStarted for a steer it already handed back as cleared
//     (it took the item after all);
//     RuntimeEnv goes by the later word and takes the queued entry back out.
//     QueueCancelled means
//     the user cancelled it: when the user interrupts, steers the agent has not
//     read yet are reported cancelled. They are not handed back and not resent,
//     and an adapter never reports a steer the agent simply did not take as
//     cancelled otherwise. QueueDiscarded is for a turn that ended on its own or a
//     process exit.
//   - Draining only starts once RuntimeEnv has persisted the queue change, so a daemon
//     crash between TurnEndedEvent and the drain Send neither drops nor repeats an entry
//     (on restart the head entry is sent again only if no TurnStartedEvent carried its
//     ClientMsgID).
type TurnWhen string

const (
	// WhenNowIfIdle starts a new turn when idle; returns ErrTurnBusy if a turn is running.
	WhenNowIfIdle TurnWhen = "now_if_idle"
	// WhenSteer injects the message into the running turn at the next tool or model boundary.
	WhenSteer TurnWhen = "steer"
)

// Sentinel errors shared by adapters, RuntimeEnv, and contract tests.
var (
	ErrUnsupported        = errors.New("runtime: operation unsupported")
	ErrSessionClosed      = errors.New("runtime: session closed")
	ErrSessionInUse       = errors.New("runtime: native session is open in another process")
	ErrTurnBusy           = errors.New("runtime: turn already running")
	ErrNoActiveTurn       = errors.New("runtime: no active turn")
	ErrNotFound           = errors.New("runtime: target not found")
	ErrInteractionExpired = errors.New("runtime: interaction expired or already resolved")
	ErrInvalidOption      = errors.New("runtime: invalid option value")
	ErrPinnedOption       = errors.New("runtime: option is pinned by environment")
	ErrVersionTooOld      = errors.New("runtime: agent CLI version below minimum")
	ErrAuthRequired       = errors.New("runtime: agent requires sign-in")
	ErrInvalidAttachment  = errors.New("runtime: attachment rejected by agent constraints")
)

// LaunchSpec describes a process an adapter asks Host to run (either inside a holder or once).
type LaunchSpec struct {
	Argv []string
	Cwd  string
	// Env overlays Host's sanitized base environment, which strips nested-session/terminal
	// variables (HERDR_*, CLAUDECODE, CLAUDE_PID, CLAUDE_EFFORT, CLAUDE_CODE_ENTRYPOINT,
	// CLAUDE_CODE_SESSION_ID, CLAUDE_CODE_CHILD_SESSION, CLAUDE_CODE_MESSAGING_*,
	// CLAUDE_CODE_SESSION_ATTENDED, CLAUDE_CODE_EXECPATH, CLAUDE_CODE_SSE_PORT, PI_SESSION_*)
	// while preserving user configuration variables (e.g. CLAUDE_CODE_USE_BEDROCK,
	// CLAUDE_CODE_GIT_BASH_PATH, CLAUDE_CODE_OAUTH_TOKEN, CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY)
	// and injects BONFIRE_* identity vars.
	Env map[string]string
}

// StreamID identifies the source stream of a holder Frame.
type StreamID string

const (
	StreamStdout StreamID = "stdout"
	StreamStderr StreamID = "stderr"
	StreamExit   StreamID = "exit"
)

// Frame is one sequenced record read from a holder (or replay fixture).
type Frame struct {
	Seq    uint64    // strictly monotonic per holder_id, starts at 1
	Stream StreamID  // stdout | stderr | exit
	At     time.Time // capture timestamp
	Data   []byte    // raw bytes; for StreamExit, JSON ExitPayload
}

// ExitPayload is the JSON payload encoded in Frame.Data when Frame.Stream == StreamExit.
type ExitPayload struct {
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
}

// Transport is the sequenced bidirectional channel between a Runner and a holder
// (or a runtimetest ReplayTransport).
type Transport interface {
	// Write writes raw protocol bytes (typically one JSON line) to the agent's stdin.
	//
	// Each Write is whole messages: one or more complete lines (or whatever
	// unit the agent's protocol reads), never part of one. Adapters never
	// split a message across Writes. The holder takes or refuses a Write as
	// a whole: one it refuses (its input queue is full) leaves no part of
	// it at the agent, and later Writes are taken as usual, so a refused
	// Write can be retried or reported on its own.
	Write(ctx context.Context, p []byte) error
	// CloseStdin signals EOF to the agent's stdin for graceful exit.
	// Detach must NEVER call CloseStdin.
	CloseStdin() error
	// Frames yields sequenced stdout/stderr/exit frames starting after the holder's
	// last acknowledged sequence number. If the daemon crashed after persisting
	// RunnerState.LastSeq and before calling Ack, the holder will replay frames
	// with Seq <= state.LastSeq; Adapter.Attach (or RuntimeEnv) MUST discard those
	// already-processed frames to avoid emitting duplicate events.
	// The channel closes once StreamExit is delivered or the transport is detached.
	Frames() <-chan Frame
	// Ack tells the holder that frames up to seq have been durably processed,
	// allowing it to reclaim buffered output.
	//
	// Ownership (H4): Adapters MUST NEVER call Ack. Ack is called exclusively by
	// RuntimeEnv AFTER consuming a CheckpointEvent from Runner.Events() and
	// atomically persisting CheckpointEvent.State to disk; calling Ack before disk
	// persistence or ahead of Events() would drop frames on crash.
	Ack(seq uint64) error
	// HolderVersion returns the holder protocol/binary version.
	HolderVersion() string
	// Detach disconnects from the holder WITHOUT closing stdin or killing the agent process.
	// Closing Frames() without StreamExit causes the Runner to emit a final
	// SessionClosedEvent{Reason: CloseDetached} (with NO synthetic crash/turn-failure
	// settlement) and close Runner.Events().
	Detach() error
	// Terminate asks the holder to stop the agent process (graceful unless force is true).
	Terminate(ctx context.Context, force bool) error
}

// SpawnResult pairs a live Transport with the holder's random 128-bit identity.
type SpawnResult struct {
	Transport Transport
	HolderID  string // from holder greeting / holder.json; keys LastSeq and scopes interaction IDs
}

// ExecStream is a short-lived bidirectional stdio handle to a child process
// started by Host.Exec without a holder. It is strictly for passive queries
// (listing sessions, reading history, probing CLI version or models) and MUST
// NOT be used to run agent sessions (use Host.Spawn for sessions).
//
// Implementations MUST kill the entire child process group when ctx is canceled
// or Close is called, hide console windows on Windows, and continuously drain
// stderr internally so child processes cannot block on full stderr pipes.
type ExecStream interface {
	// Write writes raw protocol bytes (typically one JSON-RPC line) to stdin.
	Write(ctx context.Context, p []byte) error
	// CloseStdin closes stdin to signal EOF without forcibly killing the process.
	CloseStdin() error
	// ReadLine reads the next line from stdout (without trailing \r\n), returning
	// io.EOF once stdout ends or ctx.Err() if ctx is canceled first.
	ReadLine(ctx context.Context) ([]byte, error)
	// Stderr returns a snapshot copy of stderr bytes captured so far.
	Stderr() []byte
	// Close kills the child process group, releases pipes, and reaps the process.
	// Safe to call more than once.
	Close() error
}

// Host provides daemon-owned capabilities to adapters so adapters never touch
// ambient process state, os/exec, or global directories directly.
type Host interface {
	// Spawn launches a long-lived agent inside a holder process and returns its Transport and HolderID.
	Spawn(ctx context.Context, sessionKey string, spec LaunchSpec) (SpawnResult, error)
	// RunOnce executes a short-lived auxiliary command without a holder (e.g. --version,
	// passive model/session listing, or one-shot CLI query). Must hide console windows on Windows.
	RunOnce(ctx context.Context, spec LaunchSpec) (stdout, stderr []byte, exitCode int, err error)
	// Exec starts a short-lived interactive child process without a holder for passive
	// bidirectional queries (e.g. JSON-RPC session/list, session/load, thread/list,
	// thread/turns/list, version/model probing). MUST NOT be used to run sessions.
	// Canceling ctx or calling ExecStream.Close kills the entire child process group;
	// console windows MUST be hidden on Windows.
	Exec(ctx context.Context, spec LaunchSpec) (ExecStream, error)
	// LookupBinary resolves a binary name using the launcher's PATH.
	LookupBinary(name string) (string, error)
	// BaseEnv returns the sanitized environment for child processes (read-only copy).
	// Implementations MUST always include HOME (USERPROFILE on Windows); passive
	// discovery methods rely on BaseEnv (and launcher.Env overrides such as
	// CLAUDE_CONFIG_DIR or CODEX_HOME) to locate the agent's native store.
	BaseEnv() map[string]string
	// StateDir returns a writable directory for adapter-private files (outside user's repo).
	StateDir() string
	// InboxDir returns the directory where user-uploaded attachments for this session live.
	InboxDir(sessionID string) string
	// StoreBlob persists image/file bytes and returns its 32-hex SHA-256 blob_id.
	StoreBlob(mime string, data []byte) (blobID string, err error)
	// ReadBlob loads bytes of an uploaded attachment by blob_id (for base64 image blocks).
	ReadBlob(sessionID, blobID string) (mime string, data []byte, err error)
	// Now returns the current clock (injectable for deterministic tests).
	Now() time.Time
}

// LauncherConfig is the user's configured way to invoke an agent (from bonfire config).
type LauncherConfig struct {
	Name        string            `json:"name"`
	Agent       Kind              `json:"agent"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty"`
	Description string            `json:"description,omitempty"`
}

// ProbeScope scopes passive discovery (models/commands/sessions) to a launcher and optional cwd.
type ProbeScope struct {
	Launcher LauncherConfig
	Cwd      string // empty for machine-global discovery
}

// ProbeResult is a passive health/version check (for `bonfire doctor` and SetupCheck).
// Probe MUST NOT call Host.Spawn, start MCP servers, run hooks, or trigger interactive sign-in.
type ProbeResult struct {
	Found      bool
	Version    string
	MinVersion string
	OK         bool
	Notes      []string // actionable English notes when !OK
}

// Adapter integrates one coding agent family (or one ACP flavor).
// Implementations must be safe for concurrent use across sessions.
type Adapter interface {
	Kind() Kind
	// MinVersion returns the oldest supported CLI version, or "" if none is enforced.
	MinVersion() string
	// Caps returns static baseline capabilities known before opening a session.
	Caps() Caps

	// Probe passively checks installation and version (Host.RunOnce / Host.Exec allowed; Host.Spawn forbidden).
	// For protocols that never report version on the wire (Pi), Probe is the version gate.
	// Probe does not open a session and therefore cannot reliably verify sign-in status;
	// authentication failures surface as ErrAuthRequired from Adapter.Open.
	Probe(ctx context.Context, host Host, launcher LauncherConfig) (ProbeResult, error)
	// Models returns models selectable for a new session (passive/cached read; Host.RunOnce / Host.Exec allowed; no Host.Spawn).
	// When no live Runner is open, adapters may return cached models saved under Host.StateDir()
	// from a prior handshake (not necessarily real-time). Runner.Models is authoritative for a live session.
	Models(ctx context.Context, host Host, scope ProbeScope) ([]Model, error)
	// Commands returns best-effort statically discoverable or cached slash commands/skills for scope
	// before a session is opened (Host.RunOnce / Host.Exec allowed; no Host.Spawn).
	// When no live Runner is open, adapters may return cached commands saved under Host.StateDir()
	// from a prior handshake. Runner.Commands (plus CommandsUpdatedEvent) is the authoritative list
	// for a live session; UI should expect pre-session and live command lists to differ.
	Commands(ctx context.Context, host Host, scope ProbeScope) ([]Command, error)

	// ListSessions lists existing sessions from the agent's native store for import
	// (Host.RunOnce / Host.Exec allowed; no Host.Spawn).
	// Adapters whose server ignores filter.Cwd (Agy) MUST filter by Cwd themselves.
	// Note: newly forked or rewound SessionRefs (e.g. Claude, Pi) may not be written to disk
	// until RuntimeEnv calls Open and sends a message, so ListSessions may not include them yet.
	// Returns ErrUnsupported when Caps().Import is false.
	ListSessions(ctx context.Context, host Host, filter SessionFilter) ([]NativeSession, error)
	// ReadHistory reads normalized events from the agent's native store for import or catch-up
	// after external terminal resume (Host.RunOnce / Host.Exec allowed; no Host.Spawn).
	// Cursor scope is strictly one HistoryID (opaque adapter-chosen transcript identifier,
	// e.g. session id or native session file path for file-backed agents like Pi). If the file
	// does not exist yet (lazy-created fork in Pi), returns an empty HistoryBatch with nil error.
	//
	// Historical TurnIDs are NOT required to match live TurnStartedEvent.TurnID values:
	//   - When native per-turn anchors exist, derive each historical TurnID deterministically
	//     from its anchor (e.g. "h:<anchor>") and populate NativeAnchor; external terminal
	//     continuation catch-up appends by anchor or cursor.
	//   - When the agent's transcript provides no stable per-turn anchors (e.g. Agy), derive
	//     historical TurnIDs by position, set HistoryBatch.UnstableAnchors = true, and reload
	//     the full transcript on external continuation (HistoryBatch.Reset = true /
	//     HistoryRewrittenEvent{FullRewrite: true}).
	//
	// Returns ErrUnsupported when Caps().ReadNativeHistory is false.
	ReadHistory(ctx context.Context, host Host, ref SessionRef, historyID, afterCursor string) (*HistoryBatch, error)

	// Open starts a new session or resumes an existing one inside a new holder.
	// MUST complete the protocol handshake before returning (Pi synthesizes it with get_state)
	// so Runner.Caps() and (when provided by handshake) Runner.Ref() are populated.
	// Returns ErrAuthRequired when the agent requires sign-in, or an error containing stderr
	// if the process exits before the first valid handshake reply.
	// Once started, Runner.Events() MUST emit an initial CheckpointEvent covering handshake frames.
	Open(ctx context.Context, host Host, req OpenReq) (Runner, error)

	// Attach reconnects to a surviving holder after daemon restart/update using the
	// last persisted CheckpointEvent.State.
	//
	// Planned-restart idle gate (RuntimeEnv / daemon obligation):
	// Before executing an automatic update or planned daemon restart, the daemon MUST wait
	// until NO managed session has an active turn or pending interaction card (background
	// tasks keep running inside their holders and do NOT block updates or restarts), subject
	// to a bounded maximum wait (recommended: DefaultUpdateIdleWaitMax = 30m), after which
	// the update/restart proceeds normally.
	//
	// Crash-recovery semantics:
	// Because planned updates and restarts wait for all sessions to be idle, mid-turn Attach
	// is primarily the crash-recovery path (or bounded-wait timeout fallback). Adapters still
	// discard frames with Seq <= state.LastSeq, buffer partial lines losslessly as []byte,
	// preserve already-exited CloseReason, and restore pending interactions; however, for
	// genuinely ambiguous mid-turn state after a crash, adapters MAY handle it leniently by
	// marking the turn uncertain (SessionMetaEvent{StatusUncertain: ptr(true)}, optionally
	// paired with NoticeEvent{NoticeKind: "stalled_uncertain"}) and letting the user decide,
	// rather than guessing lost in-flight writes or fabricating exact completion.
	//
	// state carries HolderID, LastSeq, and AdapterState (including any incomplete
	// trailing partial line bytes buffered losslessly as []byte from a chunked frame,
	// any pending interactions with the native request handles needed for Runner.Respond,
	// and exited status + CloseReason once StreamExit has been processed).
	// Because Ack is called exclusively by RuntimeEnv after persisting
	// CheckpointEvent.State (never by adapters), tr may replay frames with
	// Seq <= state.LastSeq if the daemon crashed between persisting the checkpoint
	// and calling Ack; Attach MUST discard frames with Seq <= state.LastSeq without
	// emitting duplicates.
	//
	// Already-exited checkpoint: if the daemon crashed after persisting the final
	// CheckpointEvent covering StreamExit and before calling Ack, the replayed
	// StreamExit frame will be skipped as <= state.LastSeq. Attach MUST recognize
	// the exited state recorded in state.AdapterState, emit SessionClosedEvent with
	// the exact same CloseReason (NOT CloseDetached, and WITHOUT re-running tool /
	// interaction / turn crash settlement), and close Runner.Events().
	//
	// Pending interactions surviving restart: Attach MUST restore pending interactions
	// from state.AdapterState and re-emit their InteractionOpenedEvent (with the exact
	// same deterministic ID) on Runner.Events() so clients can answer them via Respond.
	Attach(ctx context.Context, host Host, tr Transport, state RunnerState) (Runner, error)
}

// Runner controls one live agent session bound to one holder Transport.
// Methods corresponding to a false capability in Caps() MUST return ErrUnsupported
// without writing anything to Transport.
type Runner interface {
	Ref() SessionRef
	// HolderID returns the random 128-bit identity of the holder currently backing this Runner.
	HolderID() string
	// Caps returns the live session's effective capabilities after handshake.
	Caps() Caps
	// State returns a diagnostic/initial RunnerState snapshot.
	// Durability rule (H4): RuntimeEnv MUST NOT persist Runner.State() out-of-band
	// for checkpointing or Ack; durable persistence and Ack are driven strictly by
	// CheckpointEvent consumed in-order from Events().
	State() RunnerState
	// Events returns the single ordered canonical event stream.
	// It ALWAYS emits SessionClosedEvent as its final event before closing
	// (CloseDetached when Frames() closed without StreamExit; CloseNormal/CloseCrashed/
	// CloseKilled/CloseIdleReleased on StreamExit).
	Events() <-chan Event

	// Turn execution and mid-turn steer delivery.
	// Send accepts only WhenNowIfIdle (or empty) and WhenSteer; any other TurnWhen
	// (including after-turn queueing, which is handled locally by RuntimeEnv) MUST
	// return ErrUnsupported without writing to Transport.
	// Off-frame state mutations (e.g. registering a sent turn/message in AdapterState)
	// MUST take effect and emit a CheckpointEvent only AFTER writing to Transport succeeds;
	// a failed write MUST NOT leave the runner stuck busy or mutate durable state.
	Send(ctx context.Context, in TurnInput) (*SendResult, error)
	// Interrupt asks the agent to stop the active turn. Adapters should wait up to
	// DefaultInterruptConfirmTimeout (10s, unless ctx expires sooner) for authoritative
	// turn-end confirmation before returning InterruptResult{Unconfirmed: true}.
	Interrupt(ctx context.Context) (*InterruptResult, error)

	// Human-in-the-loop interactions.
	// After writing the resolution to Transport succeeds, adapters MUST remove the
	// pending interaction from AdapterState and emit a CheckpointEvent (synchronized
	// with frame processing so checkpoints never cut mid-frame) so Attach never re-opens it.
	Respond(ctx context.Context, interactionID string, res Resolution) error

	// Session settings and live discovery.
	// Reconfigure validates opts.Model against the agent's advertised model list and
	// known aliases, returning ErrInvalidOption without writing to Transport for unknown
	// model names. If Reconfigure mutates AdapterState off-frame, emit a CheckpointEvent
	// after the write succeeds.
	Reconfigure(ctx context.Context, opts SessionOptions) (*ReconfigureResult, error)
	Models(ctx context.Context) ([]Model, error)
	// Commands returns the authoritative live command/skill list for this open session.
	Commands(ctx context.Context) ([]Command, error)

	// Context and history operations.
	Compact(ctx context.Context, instructions string) error
	// Rewind rewinds the conversation (and files when req.RestoreCode is true) to
	// strictly BEFORE req.Target's user prompt (exclusive of the target turn).
	// Targets are resolved strictly by native anchor (Anchor, or TurnID when the adapter's
	// TurnID itself is a native anchor). If the adapter cannot locate the anchor
	// unambiguously, Rewind MUST return ErrNotFound without guessing.
	Rewind(ctx context.Context, req RewindReq) (*RewindResult, error)
	// Fork creates a new session without altering the running session or its process/holder,
	// returning the new SessionRef for RuntimeEnv to open separately:
	//   - Fork(at) with non-empty at: new session contains history through the END of turn at (inclusive).
	//   - Fork(TurnRef{}) (latest): full copy of the current session.
	// Targets are resolved strictly by native anchor (Anchor, or TurnID when the adapter's
	// TurnID itself is a native anchor). If the adapter cannot locate the anchor
	// unambiguously, Fork MUST return ErrNotFound without guessing. The returned SessionRef
	// may not be persisted on disk until RuntimeEnv opens it and sends a message (e.g. Claude, Pi),
	// so ListSessions may not show it yet.
	// If Fork mutates AdapterState off-frame, emit a CheckpointEvent after the write succeeds.
	Fork(ctx context.Context, at TurnRef) (SessionRef, error)
	SideQuestion(ctx context.Context, req SideQuestionReq) (*SideQuestionResult, error)

	// Background work and idle lifecycle.
	BackgroundTasks(ctx context.Context) ([]BackgroundTask, error)
	StopTask(ctx context.Context, req StopTaskReq) error
	// CanIdleRelease reports whether the underlying process can be shut down while idle
	// without losing active turns, pending interactions, background work, or scheduled wakes.
	// Adapters that cannot reliably tell whether the agent still has pending scheduled wakes
	// or background tasks MUST declare Caps.IdleRelease = false (e.g. Grok, Agy) and return
	// (false, reason) here.
	CanIdleRelease() (ok bool, reason string)

	// Close ends the session and its holder. When force is false, asks the agent to exit cleanly
	// (for Pi, aborts any running turn and waits for agent_settled before closing stdin).
	// Does NOT detach; daemon shutdown/update calls Transport.Detach().
	Close(ctx context.Context, force bool) error
}

// OpenReq configures Adapter.Open.
type OpenReq struct {
	SessionKey     string // daemon-assigned unique key for session metadata dir
	Launcher       LauncherConfig
	Cwd            string
	ResumeNativeID string // empty for a new session
	ForkFrom       *TurnRef
	Options        SessionOptions
	// AppendSystemPrompt is appended to the agent's own system prompt (team role, project brief,
	// share hint). Adapters NEVER replace the agent's system prompt. After Open returns, if
	// !runner.Caps().AppendSystemPrompt, RuntimeEnv prepends it to the first user Send.
	// Note for Codex: verify whether thread/start's developerInstructions or baseInstructions
	// appends rather than replaces (see exported app-server types); use it and declare
	// AppendSystemPrompt=true if append-only, otherwise leave false for first-message fallback.
	AppendSystemPrompt string
	// ExtraReadDirs lists directories outside Cwd the agent may read without extra friction (e.g. inbox).
	ExtraReadDirs []string
	// AllowBypassPermissions opts into bypass-permission launch flags (Claude
	// --allow-dangerously-skip-permissions). Only set when the user explicitly chose bypass.
	AllowBypassPermissions bool
	// ProjectTrusted enables project-level extensions/prompts for agents that gate them (Pi --approve).
	ProjectTrusted bool
	// EnableFileCheckpointing enables native file rewind tracking from process start
	// (Claude CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true).
	EnableFileCheckpointing bool
	// MCP holds machine-approved stdio launchers for this session. It is
	// transient and contains no credentials.
	MCP *MCPConfig
}

type MCPConfig struct {
	Dir     string
	Servers []MCPServer
}

type MCPServer struct {
	Name    string
	Command string
	Args    []string
}

// Canonical values for SessionOptions.CollaborationMode and SessionMetaEvent.CollaborationMode.
const (
	CollaborationDefault = "default" // normal execution mode
	CollaborationPlan    = "plan"    // planning / read-only collaboration mode
)

// SessionOptions names per-session settings in the agent's own vocabulary.
type SessionOptions struct {
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	// SandboxMode is the second permission axis for agents that separate approval policy from
	// filesystem/network sandbox (Codex: "read-only", "workspace-write", "danger-full-access").
	SandboxMode string `json:"sandbox_mode,omitempty"`
	// CollaborationMode selects planning vs execution mode for agents whose plan mode is
	// orthogonal to permission/sandbox settings (e.g. Codex: CollaborationPlan / CollaborationDefault).
	// Empty means unchanged/agent default. Switching from CollaborationPlan to CollaborationDefault
	// (followed by Send) is the explicit signal to execute a plan under Caps.PlanFollowUp.
	// Adapters that do not support a separate collaboration mode return ErrUnsupported when non-empty.
	CollaborationMode string `json:"collaboration_mode,omitempty"`
	// ServiceTier is an optional provider tier override (Codex). Empty preserves user config.
	ServiceTier string `json:"service_tier,omitempty"`
}

// ReconfigureResult describes the outcome of Runner.Reconfigure.
type ReconfigureResult struct {
	Applied SessionOptions
	// RequiresRestart is true when the agent cannot switch one of the requested fields live.
	// RuntimeEnv handles closing and resuming the session with the new options.
	RequiresRestart bool
	// EffectiveNextTurn is true when the live switch takes effect on the next turn rather than mid-turn.
	EffectiveNextTurn bool
	PinnedBy          string // non-empty with ErrPinnedOption, e.g. "CLAUDE_CODE_EFFORT_LEVEL=high"
}

// RunnerState is the serializable checkpoint emitted in CheckpointEvent and persisted
// by RuntimeEnv before calling Transport.Ack(LastSeq).
//
// Holder frames are arbitrary byte chunks (up to 32 KiB) and may split in the
// middle of a JSON line (or even mid-UTF-8 rune). Adapters MUST persist:
//   - any incomplete trailing line bytes losslessly as []byte (base64 in JSON; NEVER string,
//     which corrupts split UTF-8 sequences into U+FFFD),
//   - all currently pending interactions (with the native handles needed by Respond), and
//   - exited status + CloseReason (plus exit code/error) once StreamExit has been processed,
//
// inside AdapterState. LastSeq MUST advance only after all complete lines from that frame
// have been dispatched and emitted to Events().
//
// Keep AdapterState small (soft limit ~8 KiB): NEVER store static/cacheable catalogs
// (such as model lists or slash command lists) in AdapterState; cache those separately
// under Host.StateDir() and reload on Attach.
type RunnerState struct {
	Version      int            `json:"version"`
	Ref          SessionRef     `json:"ref"`
	HolderID     string         `json:"holder_id"` // keys LastSeq and scopes interaction IDs
	LastSeq      uint64         `json:"last_seq"`  // advanced only after full frame dispatch
	Launcher     LauncherConfig `json:"launcher"`
	Cwd          string         `json:"cwd"`
	Options      SessionOptions `json:"options"`
	HistoryID    string         `json:"history_id"` // opaque cursor namespace (e.g. session file path for Pi)
	ActiveTurnID string         `json:"active_turn_id,omitempty"`
	// AdapterState holds small adapter-private JSON state needed across Attach
	// (incomplete trailing line []byte, pending interactions + native response handles,
	// open tool/subagent maps, exited status + CloseReason). Do NOT embed static
	// model or command lists here.
	AdapterState json.RawMessage `json:"adapter_state,omitempty"`
}

// Attachment describes a file or image sent with a user turn or shared by a tool.
type Attachment struct {
	BlobID string
	Name   string
	Mime   string
	Path   string // resolved path in session inbox (outside user repo)
	Size   uint64
	Width  uint32
	Height uint32
}

// TurnInput is one user message passed to Runner.Send.
type TurnInput struct {
	ClientMsgID string   // idempotency key from SendMessage; passed end-to-end
	When        TurnWhen // now_if_idle | steer; empty defaults to WhenNowIfIdle
	Text        string
	Attachments []Attachment
	FromTeam    bool
}

// EffectiveWhen normalizes an empty When to WhenNowIfIdle.
func (in TurnInput) EffectiveWhen() TurnWhen {
	if in.When == "" {
		return WhenNowIfIdle
	}
	return in.When
}

// SendDisposition reports how the agent accepted a Runner.Send call.
type SendDisposition string

const (
	DispositionStarted     SendDisposition = "started"       // opened a new turn immediately
	DispositionSteered     SendDisposition = "steered"       // accepted for mid-turn injection (WhenSteer)
	DispositionHandled     SendDisposition = "handled"       // handled locally (e.g. extension command), no model turn
	DispositionNotThisTurn SendDisposition = "not_this_turn" // no active turn when WhenSteer arrived (0 bytes written); RuntimeEnv retries once as WhenNowIfIdle
	DispositionUndecided   SendDisposition = "undecided"     // outcome deferred to event stream
)

// SendResult is returned by Runner.Send.
type SendResult struct {
	MessageID   string // native message or steer item UUID when assigned by agent
	Disposition SendDisposition
}

// DefaultInterruptConfirmTimeout is the recommended duration Runner.Interrupt
// waits for the agent's authoritative turn-end confirmation before returning
// InterruptResult{Unconfirmed: true} (unless ctx expires sooner).
const DefaultInterruptConfirmTimeout = 10 * time.Second

// DefaultUpdateIdleWaitMax is the recommended upper bound that daemon automatic
// updates and planned restarts wait for all sessions to have no active turn and
// no pending interaction card before proceeding anyway.
const DefaultUpdateIdleWaitMax = 30 * time.Minute

// InterruptResult is returned by Runner.Interrupt.
type InterruptResult struct {
	// Unconfirmed is true when the agent did not confirm turn end within the adapter's
	// timeout (recommended: DefaultInterruptConfirmTimeout = 10s).
	// RuntimeEnv marks the runner stale and recycles the process before the next turn.
	Unconfirmed bool
	// StillQueued lists agent-side message IDs still pending after the interrupt
	// (e.g. steers not consumed yet). It is advisory only: whether an entry goes
	// back to RuntimeEnv's queue follows the QueueEvents the adapter emits for it.
	StillQueued []string
}

// TurnRef names a turn for Rewind or Fork strictly by native anchor (no prompt/skip matching).
//   - Fork(at): new session includes everything through the END of turn at (inclusive);
//     empty TurnRef forks the latest state.
//   - Rewind(to): rewinds to strictly BEFORE turn to's prompt (exclusive).
//
// Resolution contract:
//   - Adapters resolve targets strictly by Anchor (or TurnID when the adapter's TurnID
//     itself is a native anchor, e.g. Claude user message UUID or Codex turn id).
//   - Legacy client requests carrying prompt+skip are translated by RuntimeEnv using its
//     recorded TurnID -> NativeAnchor table (populated from TurnStartedEvent.NativeAnchor
//     and late-bound TurnEndedEvent.NativeAnchor). When no anchor is known, RuntimeEnv
//     returns not_found before calling the adapter.
//   - If an adapter cannot locate the target anchor unambiguously, it MUST return
//     ErrNotFound without guessing.
type TurnRef struct {
	TurnID string // turn id (accepted as anchor only when the adapter's TurnID itself is a native anchor)
	Anchor string // native message/turn/entry anchor (Claude uuid, Codex turn id, Pi entryId, Grok promptId)
}

// IsEmpty reports whether neither TurnID nor Anchor is specified.
func (r TurnRef) IsEmpty() bool {
	return r.TurnID == "" && r.Anchor == ""
}

// RewindReq configures Runner.Rewind.
type RewindReq struct {
	Target      TurnRef
	RestoreCode bool
	// DryRun previews file changes without modifying disk (e.g. Claude rewind_files dry_run).
	// Optional per adapter (no separate Caps flag): adapters that do not support dry-run preview
	// MUST return ErrUnsupported without modifying disk or writing to Transport.
	DryRun bool
}

// RewindResult is returned by Runner.Rewind.
type RewindResult struct {
	CodeRestored bool
	// NewRef is set when conversation rewind forked into a new native session id (Claude, Pi).
	// Nil when rewind keeps the same session id (Codex thread/revert).
	// Note: NewRef may remain pending/unwritten on disk until RuntimeEnv calls Open and sends
	// a message, so ListSessions may not include it beforehand.
	NewRef *SessionRef
	// Rewritten is true when the existing session's transcript was rewritten in place (Codex).
	Rewritten    bool
	FilesChanged []string
	Insertions   uint32
	Deletions    uint32
}

// SideQA is one prior Q&A pair carried in SideQuestionReq.History.
type SideQA struct {
	Question string
	Response string
}

// SideQuestionReq is the input to Runner.SideQuestion (/btw).
type SideQuestionReq struct {
	Question string
	History  []SideQA
}

// SideQuestionResult is returned by Runner.SideQuestion.
type SideQuestionResult struct {
	Answer    string
	Synthetic bool
}

// StopTaskReq configures Runner.StopTask.
type StopTaskReq struct {
	TaskID    string // preferred: native task id
	ToolUseID string // fallback for older clients naming background task by tool_use_id
	All       bool   // stop all background tasks when Caps.StopAllTasks && !Caps.StopSingleTask
}

// Model describes one selectable model reported by an agent.
type Model struct {
	ID            string // unique id; Pi uses "<provider>/<id>"
	Label         string
	Description   string
	Current       bool
	Efforts       []string
	ContextWindow uint64
	SupportsImage bool
	Relaunch      bool // selecting requires restart/relaunch
}

// Command describes one slash command, skill, or plugin command advertised by an agent.
type Command struct {
	Name        string // without leading "/"
	Description string
	Kind        string // "builtin" | "custom" | "skill" | "plugin"
}

// SessionFilter filters Adapter.ListSessions.
type SessionFilter struct {
	Cwd   string
	Limit int
}

// NativeSession summarizes one session found in an agent's native store for import.
type NativeSession struct {
	Ref       SessionRef
	Title     string
	Cwd       string
	UpdatedAt time.Time
	Model     string
}

// HistoryBatch holds normalized historical events read from an agent's native store.
type HistoryBatch struct {
	// HistoryID is an opaque adapter-chosen identifier for one linear transcript
	// and cursor namespace (e.g. session id, branch id, or native session file path
	// for file-backed agents such as Pi).
	HistoryID string
	Cursor    string
	Reset     bool
	// UnstableAnchors is true when the agent's native transcript does not provide
	// stable per-turn anchors (e.g. Agy). In this mode historical TurnIDs are derived
	// by position, catch-up after external terminal continuation MUST reload the whole
	// transcript (Reset = true / HistoryRewrittenEvent{FullRewrite: true}), and
	// historical turns without anchors cannot serve as Rewind/Fork cut points.
	// When false (default), historical TurnIDs are deterministically derived from their
	// native anchors (e.g. "h:<anchor>") and catch-up appends by anchor/cursor.
	UnstableAnchors bool
	Events          []Event
}

// NewTurnID generates a random 128-bit TurnID ("t_" + 32 hex chars) for adapters
// whose protocol does not assign a native anchor at turn start (e.g. Pi, ACP).
// Using random 128-bit IDs guarantees uniqueness across processes, resumes, and
// restart Attach without maintaining per-session counter files.
func NewTurnID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "t_" + hex.EncodeToString(b[:])
}

// InteractionID computes a deterministic interaction card ID scoped by session and holder_id
// so re-announced cards deduplicate while new processes after resume cannot collide on reset IDs.
func InteractionID(sessionID, holderID, nativeKey string) string {
	sum := sha256.Sum256([]byte(sessionID + "|" + holderID + "|" + nativeKey))
	return "ix_" + hex.EncodeToString(sum[:12])
}

// SanitizeEnv copies base, strips ambient terminal/nested-agent variables that would
// pollute headless child processes, and merges overlay on top.
func SanitizeEnv(base, overlay map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overlay))
	for k, v := range base {
		if strippedEnvVar(k) {
			continue
		}
		out[k] = v
	}
	maps.Copy(out, overlay)
	return out
}

func strippedEnvVar(k string) bool {
	if strings.HasPrefix(k, "HERDR_") || strings.HasPrefix(k, "CLAUDE_CODE_MESSAGING_") || strings.HasPrefix(k, "PI_SESSION_") {
		return true
	}
	switch k {
	case "CLAUDECODE",
		"CLAUDE_PID",
		"CLAUDE_EFFORT",
		"CLAUDE_CODE_ENTRYPOINT",
		"CLAUDE_CODE_SESSION_ID",
		"CLAUDE_CODE_CHILD_SESSION",
		"CLAUDE_CODE_SESSION_ATTENDED",
		"CLAUDE_CODE_EXECPATH",
		"CLAUDE_CODE_SSE_PORT":
		return true
	}
	return false
}
