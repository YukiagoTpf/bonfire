package runtime

import (
	"encoding/json"
	"time"
)

// MaxRawPayloadBytes bounds RawEvent.Payload to prevent oversized unknown frames
// from flooding the event stream. Full bytes remain fetchable by Source.
const MaxRawPayloadBytes = 16 << 10

// Event is a closed sum type emitted by Runner.Events() in strict causal order.
type Event interface {
	runtimeEvent()
	Meta() EventMeta
}

// EventMeta carries ordering, timing, and subagent attribution common to every Event.
type EventMeta struct {
	Seq uint64 // runner-local monotonic event sequence
	At  time.Time
	// TurnID uniquely identifies one turn within a session, including across processes,
	// resumes, and restart Attach; empty for session-level events. Live TurnIDs are NOT
	// required to match TurnIDs returned by Adapter.ReadHistory.
	TurnID          string
	ParentToolUseID string // non-empty when emitted by a native subagent
	ChildSessionID  string // subagent's own session/thread id when exposed (Grok, Codex)
	Source          string // opaque locator for SourceItemFull / debugging
}

// Meta returns the event's metadata.
func (m EventMeta) Meta() EventMeta { return m }

// --- 1. Session lifecycle & metadata ---

// SessionBoundEvent fires when the native session id is confirmed, renamed, or continued.
type SessionBoundEvent struct {
	EventMeta
	Ref           SessionRef
	RenamedFrom   string // previous provisional session_id (if renamed)
	ContinuedFrom string // previous session_id (if forked/rewound/cleared into a new id)
	// HistoryID is an opaque adapter-chosen identifier for one linear transcript
	// and cursor namespace (e.g. session id, branch id, or native session file path
	// for file-backed agents such as Pi).
	HistoryID string
}

func (SessionBoundEvent) runtimeEvent() {}

// McpServerStatus reports one user-configured MCP server's connection state.
type McpServerStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"` // connected | connecting | failed | needs_auth | disabled
	Error  string `json:"error,omitempty"`
}

// SessionMetaEvent partially updates session settings, title, usage, quotas, MCP status,
// or effective Caps.
//
// Partial-update semantics: empty strings, zero numeric values, nil slices, and nil pointers
// mean "unchanged". A non-nil empty slice (e.g. McpServers: []McpServerStatus{}) explicitly
// clears/replaces the list; agents without MCP support MUST always leave McpServers nil.
type SessionMetaEvent struct {
	EventMeta
	Title             string
	Model             string
	Effort            string
	PermissionMode    string
	SandboxMode       string
	CollaborationMode string // "" = unchanged | CollaborationDefault | CollaborationPlan
	ServiceTier       string
	Efforts           []string
	ContextTokens     uint64
	ContextWindow     uint64
	CostUSDDelta      float64 // delta for this report; RuntimeEnv accumulates if needed
	AccountID         string
	Quotas            []Quota
	McpServers        []McpServerStatus // nil = unchanged (always nil if unsupported); non-nil replaces list
	Compacting        *bool             // non-nil toggles "compacting" indicator
	StatusUncertain   *bool             // non-nil toggles watchdog uncertain state
	Caps              *Caps             // non-nil if effective capabilities changed post-handshake
	// Idle, when non-nil and true, is a hint to retry draining RuntimeEnv's queue
	// (see TurnWhen): work the agent had queued on its own, which made a drain
	// Send return ErrTurnBusy, left its queue without running, and no
	// TurnEndedEvent follows. It does not say the session is idle: a turn may
	// have started since, and the retried Send then gets ErrTurnBusy as usual.
	Idle *bool
}

func (SessionMetaEvent) runtimeEvent() {}

// Quota reports one usage limit window of an agent account.
type Quota struct {
	Agent         string
	WindowMinutes uint32
	UsedPercent   float64
	ResetsAt      time.Time
	Plan          string
	Model         string
}

// CommandsUpdatedEvent replaces the live session's advertised slash commands and skills.
type CommandsUpdatedEvent struct {
	EventMeta
	Commands []Command
}

func (CommandsUpdatedEvent) runtimeEvent() {}

// CheckpointEvent marks a causal durability boundary in Runner.Events().
//
// When to emit:
//  1. Startup: once after Open completes its handshake, covering handshake frames.
//  2. Frame processing: AFTER emitting every event produced by frames up through
//     State.LastSeq (after each frame or after draining a contiguous burst of ready
//     frames, including known-noise and partial-line frames).
//  3. Off-frame state mutations: Send registration, Respond, Reconfigure, Fork, etc.
//     that modify AdapterState outside the frame loop MUST emit a CheckpointEvent
//     AFTER the write to the agent succeeds (NEVER before writing, so a failed write
//     cannot persist a wedged/busy state).
//  4. Exit: on StreamExit, after settling open tools/interactions/active turn, emit a
//     final CheckpointEvent covering StreamExit.Seq (recording exited status + CloseReason
//     in AdapterState) immediately BEFORE emitting SessionClosedEvent.
//
// Locking rule: a CheckpointEvent MUST NEVER cut across the middle of processing a single
// frame. Adapters hold one lock across processing a full frame and emitting its checkpoint,
// and off-frame checkpoint emitters acquire that same lock — without holding it across
// blocking calls that wait for an agent reply.
//
// Payload size: State MUST be a small, immutable snapshot sufficient for Adapter.Attach
// (HolderID, LastSeq, active turn state, pending interactions + native response handles,
// incomplete trailing line []byte, exited status + CloseReason). Do NOT put static catalogs
// such as model lists or command lists in AdapterState.
//
// RuntimeEnv persists checkpoints in-order as they are consumed from Events() and may
// coalesce consecutive disk writes (e.g. throttling mid-turn streaming deltas) as long as
// Transport.Ack(seq) NEVER exceeds the LastSeq durably persisted to disk (H4). RuntimeEnv
// MUST NOT persist Runner.State() out-of-band ahead of Events(), because Events() is
// buffered and reading Runner.State() directly would advance LastSeq past unread events.
type CheckpointEvent struct {
	EventMeta
	State RunnerState
}

func (CheckpointEvent) runtimeEvent() {}

// CloseReason explains why a Runner ended.
type CloseReason string

const (
	CloseNormal       CloseReason = "normal"
	CloseCrashed      CloseReason = "crashed"
	CloseKilled       CloseReason = "killed"
	CloseIdleReleased CloseReason = "idle_released"
	// CloseDetached means Transport.Frames() closed without StreamExit (e.g. daemon
	// shutdown/update called Transport.Detach() or the holder connection dropped).
	// The underlying agent process may still be alive inside its holder; adapters
	// MUST NOT close stdin, kill the agent, or emit synthetic crash/turn-failure
	// settlements before CloseDetached.
	CloseDetached CloseReason = "detached"
)

// SessionClosedEvent is ALWAYS the final event before Runner.Events() closes.
//   - On StreamExit: adapters settle open tools, non-surviving/open interactions,
//     and any active turn, emit a final CheckpointEvent covering StreamExit.Seq
//     (recording exited status + CloseReason in AdapterState), emit SessionClosedEvent
//     (CloseNormal / CloseCrashed / CloseKilled / CloseIdleReleased), and close Events().
//   - On Attach from an already-exited checkpoint (daemon crashed after persisting the
//     final checkpoint and before calling Ack): adapters skip replayed frames <= LastSeq,
//     emit SessionClosedEvent with the exact same CloseReason directly (NO re-settlement
//     and NOT CloseDetached), and close Events().
//   - On Transport.Frames() close without StreamExit (Detach / pipe drop) while live:
//     adapters emit NO synthetic tool/interaction/turn failure settlements, emit
//     SessionClosedEvent{Reason: CloseDetached}, and close Events().
type SessionClosedEvent struct {
	EventMeta
	Reason    CloseReason
	ExitCode  int
	Err       string
	LostTasks []BackgroundTask // background work or scheduled wakes lost on exit
}

func (SessionClosedEvent) runtimeEvent() {}

// --- 2. Turn lifecycle ---

// TurnTrigger identifies what caused a turn to start.
type TurnTrigger string

const (
	TriggerUser           TurnTrigger = "user"            // direct Send(WhenNowIfIdle), including RuntimeEnv draining its local after_turn queue
	TriggerBackgroundWake TurnTrigger = "background_wake" // agent opened turn when background task/subagent finished
	TriggerScheduled      TurnTrigger = "scheduled"       // /loop, /schedule, monitor wakeup
	TriggerCompaction     TurnTrigger = "compaction"      // Codex thread/compact/start turn
	TriggerContinuation   TurnTrigger = "continuation"    // autonomous post-settle continuation
)

// TurnStartedEvent fires whenever a Bonfire turn begins, whether user-sent or agent-initiated.
//
// Turn boundary invariant: every TurnStartedEvent pairs 1-to-1 with exactly one
// TurnEndedEvent (no nested turns, no unclosed turns on normal completion, no
// orphan TurnEndedEvent). One Bonfire turn spans one complete user prompt (or
// one autonomous agent wakeup) until the agent reaches its authoritative settled
// state. Internal per-LLM-call sub-turns or tool loops (such as Pi's internal
// turn_start/turn_end) are NOT Bonfire turns and MUST NOT emit TurnStartedEvent
// or TurnEndedEvent.
//
// TurnID & anchor invariant:
//   - EventMeta.TurnID MUST be non-empty and unique within the session, including
//     across process restarts, resumes, and Attach. It is NOT required to match
//     TurnIDs returned by Adapter.ReadHistory.
//   - When the agent has a native anchor at turn start (e.g. Claude user message UUID,
//     Codex turn id), adapters SHOULD use it directly as EventMeta.TurnID and also
//     populate NativeAnchor here.
//   - When no native anchor exists at turn start (e.g. Pi, ACP), adapters MUST assign
//     a 128-bit random EventMeta.TurnID (e.g. NewTurnID()), leave NativeAnchor empty
//     here, and late-bind NativeAnchor on TurnEndedEvent if it becomes known.
type TurnStartedEvent struct {
	EventMeta
	Trigger        TurnTrigger
	AgentInitiated bool   // true when opened by agent without a direct Send(WhenNowIfIdle)
	TriggerTaskID  string // task/subagent/schedule id that triggered this turn
	ClientMsgID    string
	Prompt         string
	Attachments    []Attachment
	FromTeam       bool
	// NativeAnchor is the native turn/message/entry UUID usable by Rewind/Fork when
	// already known at turn start; otherwise leave empty and late-bind on TurnEndedEvent.
	NativeAnchor string
}

func (TurnStartedEvent) runtimeEvent() {}

// TurnStatus is the terminal state of a turn.
type TurnStatus string

const (
	TurnCompleted   TurnStatus = "completed"
	TurnInterrupted TurnStatus = "interrupted"
	TurnFailed      TurnStatus = "failed"
	TurnCancelled   TurnStatus = "cancelled"
)

// TurnUsage uses one uniform accounting convention across all adapters:
//   - InputTokens: non-cached prompt input tokens billed in this turn
//   - CachedInputTokens: cache-read input tokens
//   - CacheWriteTokens: cache-creation input tokens
//   - OutputTokens: total output tokens (including ReasoningTokens when combined)
//   - ReasoningTokens: reasoning subset when reported separately
//   - ContextTokens: context window occupancy as of the turn's final model call
type TurnUsage struct {
	InputTokens       uint64
	CachedInputTokens uint64
	CacheWriteTokens  uint64
	OutputTokens      uint64
	ReasoningTokens   uint64
	ContextTokens     uint64
	ContextWindow     uint64
	CostUSD           float64
	CostFromProvider  bool // true if provider reported spend; false if rate-estimated
}

// TurnEndedEvent settles a Bonfire turn (pairing 1-to-1 with TurnStartedEvent)
// using the agent's authoritative terminal signal:
//   - Claude: `result` (inspect is_error & terminal_reason, NOT subtype)
//   - Pi: `agent_settled` (NOT `agent_end` and NOT internal sub-turn `turn_end`)
//   - Codex: `turn/completed`
//   - ACP: `session/prompt` response (Grok also watches `_x.ai/session/prompt_complete`)
//
// Adapters MUST emit any retained partial items (e.g. Pi aborted thinking) and settle open
// tools and non-retained interactions before emitting TurnEndedEvent.
type TurnEndedEvent struct {
	EventMeta
	Status                 TurnStatus
	Error                  *APIError
	Usage                  *TurnUsage
	PromptDropped          bool
	RetainedInteractionIDs []string // interactions kept open past turn end
	// NativeAnchor optionally late-binds the native turn/message/entry anchor usable by
	// Rewind/Fork when it was not yet available at TurnStartedEvent (e.g. Pi user entry ID
	// resolved via get_entries along parentId after agent_settled, or Grok promptId).
	// Leave empty if unavailable. RuntimeEnv and hub record this anchor onto the turn.
	NativeAnchor string
}

func (TurnEndedEvent) runtimeEvent() {}

// --- 3. Ephemeral streaming deltas (never persisted as Items) ---

// TextDeltaEvent carries an incremental chunk of assistant text.
type TextDeltaEvent struct {
	EventMeta
	ItemID string
	Delta  string
	Reset  bool // true if Delta replaces buffered text instead of appending
}

func (TextDeltaEvent) runtimeEvent() {}

// ThinkingDeltaEvent carries an incremental chunk of reasoning/thinking text.
type ThinkingDeltaEvent struct {
	EventMeta
	ItemID string
	Delta  string
}

func (ThinkingDeltaEvent) runtimeEvent() {}

// ToolOutputDeltaEvent carries an incremental chunk of running command/tool output.
type ToolOutputDeltaEvent struct {
	EventMeta
	ToolUseID string
	Stream    StreamID // stdout | stderr
	Delta     string
	Reset     bool // replace the previous output snapshot
}

func (ToolOutputDeltaEvent) runtimeEvent() {}

// PromptSuggestionEvent carries a predicted next user prompt while idle; empty clears it.
type PromptSuggestionEvent struct {
	EventMeta
	Text string
}

func (PromptSuggestionEvent) runtimeEvent() {}

// --- 4. Persisted canonical items ---

// Role identifies the speaker of a MessageEvent or ImageEvent.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
)

// MessageEvent is a finalized text block (user prompt/interjection or assistant message).
// Adapters MUST NOT emit internal system prompt snapshots (e.g. Pi role=system) as MessageEvent.
type MessageEvent struct {
	EventMeta
	ItemID       string
	Role         Role
	Text         string
	Attachments  []Attachment
	ClientMsgID  string
	Interjection bool   // true when user message was injected mid-turn into the running turn
	Phase        string // "" | "commentary" | "plan" | "final"
}

func (MessageEvent) runtimeEvent() {}

// ThinkingEvent is a finalized reasoning/thinking block.
type ThinkingEvent struct {
	EventMeta
	ItemID string
	Text   string
}

func (ThinkingEvent) runtimeEvent() {}

// ImageEvent is an image produced or read during the conversation.
type ImageEvent struct {
	EventMeta
	Role      Role
	ToolUseID string
	Mime      string
	BlobID    string // stored via Host.StoreBlob
	Width     uint32
	Height    uint32
	Size      uint64
}

func (ImageEvent) runtimeEvent() {}

// ToolKind categorizes a tool call for grouping and summaries.
type ToolKind string

const (
	ToolRead   ToolKind = "read"
	ToolEdit   ToolKind = "edit"
	ToolRun    ToolKind = "run"
	ToolSearch ToolKind = "search"
	ToolWeb    ToolKind = "web"
	ToolAgent  ToolKind = "agent"
	ToolTasks  ToolKind = "tasks"
	ToolOther  ToolKind = "other"
)

// ToolStartedEvent starts a tool call. Diff/LinesAdded/LinesRemoved may remain empty
// for agents that do not report diffs; clients still render the tool entry.
type ToolStartedEvent struct {
	EventMeta
	ToolUseID    string
	ToolName     string
	ToolKind     ToolKind
	Summary      string
	InputJSON    string
	FilePath     string
	LinesAdded   uint32
	LinesRemoved uint32
	Diff         string
}

func (ToolStartedEvent) runtimeEvent() {}

// ToolUpdatedEvent enriches an in-flight tool call (e.g. ACP tool_call_update, Pi partialResult).
type ToolUpdatedEvent struct {
	EventMeta
	ToolUseID    string
	ToolKind     ToolKind
	Summary      string
	FilePath     string
	LinesAdded   uint32
	LinesRemoved uint32
	Diff         string
}

func (ToolUpdatedEvent) runtimeEvent() {}

// ToolCompletedEvent finalizes a tool call with its result.
type ToolCompletedEvent struct {
	EventMeta
	ToolUseID               string
	Output                  string
	IsError                 bool
	ExitCode                *int
	Attachments             []Attachment // e.g. files shared via `bonfire share`
	FilePath                string       // populated if path/diff only arrived on completion
	LinesAdded              uint32
	LinesRemoved            uint32
	Diff                    string
	StartedBackgroundTaskID string
	SubagentReport          bool // use the report wire limit
}

func (ToolCompletedEvent) runtimeEvent() {}

// TodoStatus is one item's state in the agent's to-do/plan list.
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoDone       TodoStatus = "done"
)

// TodoItem is one entry in TodoUpdatedEvent.
type TodoItem struct {
	ID     string
	Text   string
	Status TodoStatus
}

// TodoUpdatedEvent reports the agent's full current to-do/plan checklist.
type TodoUpdatedEvent struct {
	EventMeta
	Items []TodoItem
}

func (TodoUpdatedEvent) runtimeEvent() {}

// Compaction describes a context compaction event.
type Compaction struct {
	Manual       bool
	TokensBefore uint64
	TokensAfter  uint64
	DurationMs   int64
	Error        string // non-empty when compaction failed
}

// APIError is a classified model API or transport error.
type APIError struct {
	Kind      string // auth|billing|rate_limit|overloaded|server|network|context|request|other
	Status    uint32
	Temporary bool
	GaveUp    bool
	ResetAt   *time.Time
	Message   string
}

// NoticeEvent carries a system notice rendered in the conversation timeline.
type NoticeEvent struct {
	EventMeta
	// NoticeKind: interrupted|compacted|api_error|local_command|unchanged|away_summary|
	// wakeup|branch|extension|task_notification|warning|stalled_uncertain
	NoticeKind string
	Text       string
	IsError    bool
	Compaction *Compaction
	APIError   *APIError
	ToolUseID  string // set for task_notification
}

func (NoticeEvent) runtimeEvent() {}

// HistoryRewrittenEvent signals either a branch abandon or a full transcript reload
// (e.g. in-place Codex revert, or external continuation catch-up on an adapter whose
// HistoryBatch sets UnstableAnchors = true).
//
// FullRewrite carries no replay: RuntimeEnv drops the session's items and turns and
// reloads them from Adapter.ReadHistory(historyID, "") across all pages (NewHistory,
// when set, is the historyID to read). Adapters MUST NOT re-emit the rewritten history
// on the live stream; live events after it are new turns only.
type HistoryRewrittenEvent struct {
	EventMeta
	FullRewrite bool // true -> ItemsReport.Rewritten = true (revert or unanchored reload); false -> branch cut marker
	NewHistory  string
	FromSource  string // for branch cut
	AtSource    string // for branch cut
}

func (HistoryRewrittenEvent) runtimeEvent() {}

// --- 5. Mid-turn steer lifecycle ---

// QueueState tracks a mid-turn steer message's lifecycle on the agent side.
// After-turn queueing is owned by RuntimeEnv (not adapters), so adapters emit
// QueueEvent strictly for WhenSteer delivery transitions.
type QueueState string

const (
	QueueQueued    QueueState = "queued"    // steer accepted by agent, waiting for next tool/model boundary
	QueueStarted   QueueState = "started"   // agent started processing the steer injection
	QueueCompleted QueueState = "completed" // steer injection completed
	QueueCancelled QueueState = "cancelled" // the user interrupted before the agent read the steer; not handed back
	QueueDiscarded QueueState = "discarded" // steer dropped by agent (e.g. turn ended first)
	QueueRefused   QueueState = "refused"   // steer refused by agent
)

// QueueEvent reports a lifecycle change for a mid-turn WhenSteer message
// (accepted, started, cancelled, etc.). After-turn queue entries are managed and
// reported locally by RuntimeEnv.
type QueueEvent struct {
	EventMeta
	MessageID   string
	ClientMsgID string
	When        TurnWhen // WhenSteer
	State       QueueState
	Text        string
	Attachments []Attachment
	Reason      string
}

func (QueueEvent) runtimeEvent() {}

// --- 6. Interactions ---

// InteractionKind identifies the payload shape of an interaction request/resolution.
type InteractionKind string

const (
	InteractionPermission InteractionKind = "permission"
	InteractionQuestion   InteractionKind = "question"
	InteractionForm       InteractionKind = "form"   // JSON Schema form (Agy elicitation/create, MCP elicitation)
	InteractionPlan       InteractionKind = "plan"   // native plan approval gate (Claude, Grok)
	InteractionDialog     InteractionKind = "dialog" // Pi extension_ui_request (select/confirm/input/editor)
)

// PermissionOptionKind categorizes a dynamic agent-supplied permission choice.
type PermissionOptionKind string

const (
	PermAllowOnce    PermissionOptionKind = "allow_once"
	PermAllowSession PermissionOptionKind = "allow_session"
	PermAllowAlways  PermissionOptionKind = "allow_always"
	PermDenyOnce     PermissionOptionKind = "deny_once"
	PermDenyAlways   PermissionOptionKind = "deny_always"
	PermCancel       PermissionOptionKind = "cancel"
)

// PermissionOption is one choice offered verbatim by the agent.
type PermissionOption struct {
	ID          string               // opaque native id echoed back in PermissionDecision.OptionID
	Label       string               // human-readable option label
	Kind        PermissionOptionKind // semantic hint for UI styling and legacy proto mapping
	ScopeNote   string               // human-readable scope explanation
	Destructive bool
	NativeData  json.RawMessage // adapter-private payload preserved across Attach if needed
}

// PermissionReq asks the user to approve or deny a tool action.
type PermissionReq struct {
	ToolName string
	// The agent's kind for the tool when it gives one (ACP: "execute",
	// "edit", "delete"); it helps judge whether allowing is destructive.
	ToolKind           string
	Summary            string
	Input              string // JSON or command text
	Reason             string
	Options            []PermissionOption
	AllowRejectMessage bool // true for Claude/Codex; false for ACP
	// The adapter's own verdict that allowing cannot be undone, when it
	// knows more than the card shows (the full input, a patch's deletes);
	// the daemon judges the card itself as well (docs/protocol.md §7.1).
	Destructive       bool
	DestructiveReason string
}

// QuestionOption is one selectable option in a structured Question.
type QuestionOption struct {
	Value       string // stable value returned in QuestionAnswer.Selected (defaults to Label if empty)
	Label       string
	Description string
	Preview     string // monospace ASCII/code preview
}

// Question is one prompt in an InteractionQuestion card.
type Question struct {
	ID          string
	Header      string
	Question    string
	MultiSelect bool
	AllowCustom bool
	IsSecret    bool
	Options     []QuestionOption
}

// FormReq carries a JSON Schema form request (Agy elicitation/create, MCP elicitation).
type FormReq struct {
	Title           string
	Message         string
	RequestedSchema json.RawMessage // JSON Schema object
}

// PlanReview presents a proposed plan for approval.
type PlanReview struct {
	Markdown        string
	PlanFilePath    string
	AllowModeSwitch bool     // true for Claude; false for Grok
	AllowedModes    []string // modes selectable on approval when AllowModeSwitch is true
}

// DialogOption is one option in a custom extension dialog.
type DialogOption struct {
	Key    string
	Label  string
	Detail string
	Kind   string // "" | "type_something"
}

// DialogReq carries a Pi extension_ui_request dialog (select/confirm/input/editor).
type DialogReq struct {
	DialogKind  string // "select" | "confirm" | "input" | "editor"
	Header      string
	Question    string
	Detail      string
	Prefill     string
	Placeholder string
	Options     []DialogOption
	Rev         string
	Secret      bool
}

// InteractionOpenedEvent opens an interactive card awaiting human decision.
type InteractionOpenedEvent struct {
	EventMeta
	// ID must be deterministic and scoped by HolderID via InteractionID(sessionID, holderID, nativeKey).
	ID              string
	NativeRequestID string // stable per-request id (Codex uses itemId, NOT JSON-RPC int id)
	ToolUseID       string
	Kind            InteractionKind
	Title           string
	// ExpiresAt is set ONLY when the agent explicitly advertises a deadline/timeout
	// on the wire (e.g. Pi extension_ui_request.timeout); otherwise nil.
	// When the agent enforces the timeout internally without emitting a close event,
	// RuntimeEnv and clients dismiss the card at ExpiresAt. Adapters MUST NOT run
	// wall-clock timers to fabricate InteractionClosedEvent{Reason: IxExpired}.
	ExpiresAt       *time.Time
	SurvivesTurnEnd bool // true for turn-independent interactions (e.g. Pi extension dialogs)
	Permission      *PermissionReq
	Questions       []Question
	Form            *FormReq
	Plan            *PlanReview
	Dialog          *DialogReq
}

func (InteractionOpenedEvent) runtimeEvent() {}

// InteractionCloseReason explains why an open interaction closed.
type InteractionCloseReason string

const (
	IxResolved        InteractionCloseReason = "resolved"
	IxAnsweredLocally InteractionCloseReason = "answered_locally"
	IxExpired         InteractionCloseReason = "expired"
	IxCancelled       InteractionCloseReason = "cancelled"
	IxSessionGone     InteractionCloseReason = "session_gone"
)

// InteractionClosedEvent notifies that an interaction is no longer pending.
type InteractionClosedEvent struct {
	EventMeta
	ID     string
	Reason InteractionCloseReason
}

func (InteractionClosedEvent) runtimeEvent() {}

// Resolution is the user's answer passed to Runner.Respond.
type Resolution struct {
	Kind       InteractionKind
	Permission *PermissionDecision
	Answers    []QuestionAnswer
	Form       *FormDecision
	Plan       *PlanDecision
	Dialog     *DialogDecision
	// Cancel means the user closed the card without answering. Empty Answers never
	// mean cancel, and Cancel carries no answer: Cancel together with Answers or any
	// decision is ErrInvalidOption, with nothing written to the agent and the card
	// left open (Runner.Respond checks CheckCancel first).
	//   - Questions and dialogs: adapters map it to the agent's native cancel; an
	//     agent with no native cancel returns ErrUnsupported instead of sending an
	//     empty answer.
	//   - Permissions: an agent with a native "cancelled" outcome (ACP) gets it; an
	//     agent without one returns ErrInvalidOption (the card needs an option).
	//   - Forms and plans carry their own action (FormCancel, PlanAbandon): Cancel on
	//     them returns ErrInvalidOption.
	// Every refusal writes nothing and leaves the card open. A card closed by a native
	// cancel closes with InteractionClosedEvent{Reason: IxCancelled}, never IxResolved.
	Cancel bool
}

// CheckCancel rejects a Resolution that misuses Cancel: Cancel together with an
// answer or decision, or Cancel on a form or plan (they have their own cancel
// actions). It returns nil for every Resolution without Cancel, and for Cancel on
// a question, dialog or permission (the adapter then maps or refuses it).
func (res Resolution) CheckCancel() error {
	if !res.Cancel {
		return nil
	}
	if res.Kind == InteractionForm || res.Kind == InteractionPlan {
		return ErrInvalidOption
	}
	if len(res.Answers) > 0 || res.Permission != nil || res.Form != nil || res.Plan != nil || res.Dialog != nil {
		return ErrInvalidOption
	}
	return nil
}

// PermissionDecision selects one of PermissionReq.Options by ID.
type PermissionDecision struct {
	OptionID string
	Message  string // optional note when PermissionReq.AllowRejectMessage is true
}

// QuestionAnswer answers one Question.
type QuestionAnswer struct {
	QuestionID string
	Question   string   // original question text (Claude keys answers by this)
	Selected   []string // selected QuestionOption.Value (or Label when Value is empty)
	Text       string
}

// FormAction is the disposition of a JSON Schema form interaction.
type FormAction string

const (
	FormAccept  FormAction = "accept"
	FormDecline FormAction = "decline"
	FormCancel  FormAction = "cancel"
)

// FormDecision answers a FormReq.
type FormDecision struct {
	Action  FormAction
	Content map[string]any // field name -> value when Action == FormAccept
}

// PlanAction is the three-state disposition of a PlanReview interaction.
type PlanAction string

const (
	PlanApprove PlanAction = "approve" // approve and proceed
	PlanRevise  PlanAction = "revise"  // reject with feedback for revision
	PlanAbandon PlanAction = "abandon" // abandon plan gate
)

// PlanDecision answers a PlanReview.
type PlanDecision struct {
	Action   PlanAction
	Mode     string // optional permission mode when PlanReview.AllowModeSwitch is true
	Feedback string
}

// DialogDecision answers a DialogReq.
type DialogDecision struct {
	OptionKey string
	Confirmed *bool // for DialogKind == "confirm"
	Text      string
	Cancelled bool
	Rev       string
}

// --- 7. Background tasks, subagents, workflows, schedules ---

// BackgroundKind categorizes work that outlives or runs alongside a turn.
type BackgroundKind string

const (
	BgShell    BackgroundKind = "shell"
	BgAgent    BackgroundKind = "agent"
	BgWorkflow BackgroundKind = "workflow"
	BgMonitor  BackgroundKind = "monitor"
	BgSchedule BackgroundKind = "schedule"
)

// WorkflowStep is one stage/agent entry inside a native workflow's progress.
type WorkflowStep struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // pending|running|completed|failed|skipped
	Detail string `json:"detail,omitempty"`
}

// BackgroundTask describes one background command, subagent, workflow, monitor, or schedule.
type BackgroundTask struct {
	TaskID           string
	ToolUseID        string
	ParentTaskID     string
	Kind             BackgroundKind
	State            string // running|completed|failed|stopped
	Description      string
	Summary          string
	IsError          bool
	StartedAt        time.Time
	EndedAt          *time.Time
	ChildSessionID   string
	WorkflowProgress []WorkflowStep
	AgentType        string
	AgentName        string
	AgentPath        string
	Progress         string
	ToolUses         uint32
	TotalTokens      uint64
	Report           string // preview; the report text is a ToolCompletedEvent
	Foreground       bool
	NativeState      string
}

// BackgroundTaskEvent reports a lifecycle or progress update on a BackgroundTask.
type BackgroundTaskEvent struct {
	EventMeta
	Task                 BackgroundTask
	NotifyInConversation bool // true -> visible ITEM_KIND_NOTICE; false -> ITEM_KIND_MARKER
}

func (BackgroundTaskEvent) runtimeEvent() {}

// --- 8. Unrecognized / passthrough event ---

// RawEvent carries any unrecognized agent event, item, or extension update verbatim.
// Visible defaults to true; only entries on the adapter's explicit known-noise table
// may set Visible = false.
type RawEvent struct {
	EventMeta
	RawType  string          // e.g. "claude:system/rate_limit_event", "codex:account/updated", "acp:x_custom"
	Summary  string          // optional short one-line description
	Payload  json.RawMessage // bounded to MaxRawPayloadBytes; full bytes fetchable via Source
	FullSize uint64          // >0 when Payload was truncated
	Visible  bool            // default true; false only for explicit known-noise entries
}

func (RawEvent) runtimeEvent() {}

// NewRawEvent constructs a visible RawEvent, guaranteeing that the final JSON
// Payload does not exceed MaxRawPayloadBytes (including any JSON escaping) and
// recording FullSize whenever the original payload was truncated.
func NewRawEvent(meta EventMeta, rawType, summary string, payload []byte) RawEvent {
	ev := RawEvent{
		EventMeta: meta,
		RawType:   rawType,
		Summary:   summary,
		Visible:   true,
	}
	if len(payload) == 0 {
		return ev
	}
	if len(payload) <= MaxRawPayloadBytes && json.Valid(payload) {
		cp := make([]byte, len(payload))
		copy(cp, payload)
		ev.Payload = cp
		return ev
	}
	wrapped, cut := marshalTruncatedJSONString(payload, MaxRawPayloadBytes)
	ev.Payload = wrapped
	if cut < len(payload) {
		ev.FullSize = uint64(len(payload))
	}
	return ev
}

// marshalTruncatedJSONString marshals the longest valid UTF-8 prefix of raw whose
// JSON string encoding fits within maxBytes.
func marshalTruncatedJSONString(raw []byte, maxBytes int) ([]byte, int) {
	hi := min(len(raw), maxBytes)
	lo := 0
	var best []byte
	bestCut := 0
	for lo <= hi {
		mid := (lo + hi) / 2
		cut := alignUTF8Prefix(raw, mid)
		b, _ := json.Marshal(string(raw[:cut]))
		if len(b) <= maxBytes {
			best = b
			bestCut = cut
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best == nil {
		return []byte(`""`), 0
	}
	return best, bestCut
}

func alignUTF8Prefix(b []byte, n int) int {
	if n >= len(b) {
		return len(b)
	}
	for n > 0 && b[n]&0xC0 == 0x80 {
		n--
	}
	return n
}
