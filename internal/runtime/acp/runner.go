package acp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	maxToolOutputBytes        = 4 << 10
	maxDiffBytes              = 24 << 10
	maxTextBytes              = 24 << 10
	eventChannelBuf           = 256
	maxBoundedHistory         = 256
	maxCompletedNativeHistory = 32
	maxCompletedRPCHistory    = 32
	maxRecentlySettledPrompts = 16
)

type openToolState struct {
	ToolUseID string           `json:"tool_use_id"`
	ToolName  string           `json:"tool_name"`
	ToolKind  runtime.ToolKind `json:"tool_kind"`
	Summary   string           `json:"summary"`
	FilePath  string           `json:"file_path,omitempty"`
	Diff      string           `json:"diff,omitempty"`
	Added     uint32           `json:"added,omitempty"`
	Removed   uint32           `json:"removed,omitempty"`
	SessionID string           `json:"session_id,omitempty"`
	TurnID    string           `json:"turn_id,omitempty"`
}

func newOpenTool(u toolCallPayload) openToolState {
	name := u.toolName()
	return openToolState{ToolUseID: u.ToolCallID, ToolName: name, ToolKind: mapToolKind(u.toolKind(), name)}
}

func (s openToolState) withUpdate(u toolCallPayload, subject toolCallSubject, diff string, added, removed uint32, paths editPaths) openToolState {
	if kind := u.toolKind(); kind != "" {
		s.ToolKind = mapToolKind(kind, s.ToolName)
	}
	if s.ToolKind == runtime.ToolEdit {
		subject.path = paths.resolve(subject.path)
	}
	if summary := subject.summary(s.ToolKind); summary != "" {
		s.Summary = summary
	}
	if subject.path != "" {
		s.FilePath = subject.path
	}
	if diff != "" {
		s.Diff, s.Added, s.Removed = boundString(diff, maxDiffBytes), added, removed
	}
	return s
}

func (s openToolState) updateEvent(m runtime.EventMeta) runtime.ToolUpdatedEvent {
	return runtime.ToolUpdatedEvent{
		EventMeta:    m,
		ToolUseID:    s.ToolUseID,
		ToolKind:     s.ToolKind,
		Summary:      s.Summary,
		FilePath:     s.FilePath,
		LinesAdded:   s.Added,
		LinesRemoved: s.Removed,
		Diff:         s.Diff,
	}
}

type pendingInteraction struct {
	ID                  string                         `json:"id"`
	RPCID               json.RawMessage                `json:"rpc_id"`
	Kind                runtime.InteractionKind        `json:"kind"`
	ToolUseID           string                         `json:"tool_use_id,omitempty"`
	NativeKey           string                         `json:"native_key"`
	SessionID           string                         `json:"session_id,omitempty"`
	TurnID              string                         `json:"turn_id,omitempty"`
	SurvivesTurnEnd     bool                           `json:"survives_turn_end,omitempty"`
	OptionIDs           []string                       `json:"option_ids,omitempty"`
	QuestionTexts       map[string]string              `json:"question_texts,omitempty"`
	RequiredQuestionIDs []string                       `json:"required_question_ids,omitempty"`
	Opened              runtime.InteractionOpenedEvent `json:"opened"`
}

// trackedQueueItem is an entry seen in Grok's own prompt queue (agent-generated
// wake prompts waiting behind the running turn). Bonfire never queues prompts in
// the agent: after-turn delivery belongs to RuntimeEnv (runtime contract v4).
type trackedQueueItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// pendingNextTurn is an agent-initiated turn (Grok wake) that started while the
// turn slot was taken; it opens when the slot frees up.
type pendingNextTurn struct {
	Trigger  runtime.TurnTrigger `json:"trigger"`
	PromptID string              `json:"prompt_id"`
	TaskID   string              `json:"task_id,omitempty"`
	Text     string              `json:"text,omitempty"`
	// ClientMsgID is set when the turn is Grok's fallback run of a steer (claimed
	// in beginPendingTurnLocked, see claimSteerFallbackLocked).
	ClientMsgID string `json:"client_msg_id,omitempty"`
}

// pendingUserTurnState tracks a Send(WhenNowIfIdle) reservation (guarded by r.mu).
type pendingUserTurnState uint8

const (
	pendingWriting   pendingUserTurnState = iota // session/prompt Write in flight
	pendingCommitted                             // the turn became the active turn
	pendingDropped                               // rolled back, or the session ended first
)

// pendingUserTurn is a Send(WhenNowIfIdle) whose session/prompt Write is in flight.
//
// State machine (all transitions under r.mu; see Send):
//
//	idle --Send reserves--> writing     (only r.pendingUserTurn is set: inTurn, activeTurnID
//	                                     and checkpoints are untouched, and the slot counts as
//	                                     busy for Send and agent-initiated turns)
//	writing --commit--> committed       (Write succeeded, OR readLoop saw this prompt's RPC
//	                                     reply or the main session's agent output/request:
//	                                     the turn becomes active, TurnStartedEvent is owed)
//	writing --rollback--> dropped       (Write failed before any commit: nothing was
//	                                     emitted; a pendingNext deferred meanwhile is
//	                                     handed off exactly like settleTurn does)
//	writing --exit/detach--> dropped    (no TurnStarted/TurnEnded for it)
//
// The RPC id is never reused, even after a failed Write: the holder may still have
// delivered the request (pitfall 16), and a late reply must not match a newer request.
type pendingUserTurn struct {
	state  pendingUserTurnState
	rpcID  int64
	turnID string // runtime.NewTurnID(), drawn at reservation
	input  runtime.TurnInput
	// Grok queue/changed observations made while the Write is in flight; applied on commit.
	nativePromptID string
	ignoredWakeID  string
	// done is closed when the reservation leaves pendingWriting (committed or dropped);
	// Interrupt and a steer sent meanwhile wait on it.
	done chan struct{}
}

// resolveLocked moves p out of pendingWriting (r.mu held).
func (p *pendingUserTurn) resolveLocked(s pendingUserTurnState) {
	p.state = s
	if p.done != nil {
		select {
		case <-p.done:
		default:
			close(p.done)
		}
	}
}

// waitPendingUserTurn waits until the user Send whose Write is in flight (if any)
// has committed or been dropped. It returns that reservation's final state, or
// ok=false if there was none.
func (r *acpRunner) waitPendingUserTurn(ctx context.Context) (state pendingUserTurnState, ok bool, err error) {
	r.mu.Lock()
	p := r.pendingUserTurn
	r.mu.Unlock()
	if p == nil {
		return 0, false, nil
	}
	select {
	case <-p.done:
	case <-ctx.Done():
		return 0, true, ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return p.state, true, nil
}

type adapterState struct {
	EventSeq                  uint64                            `json:"event_seq"`
	NextRPCID                 int64                             `json:"next_rpc_id"`
	EffectiveCaps             runtime.Caps                      `json:"effective_caps"`
	LineBuf                   []byte                            `json:"line_buf,omitempty"`
	InTurn                    bool                              `json:"in_turn"`
	TurnExpectsRPC            bool                              `json:"turn_expects_rpc,omitempty"`
	ActiveTurnID              string                            `json:"active_turn_id,omitempty"`
	ActivePromptText          string                            `json:"active_prompt_text,omitempty"`
	ActiveNativePromptID      string                            `json:"active_native_prompt_id,omitempty"`
	ActiveSteer               *pendingInterjectSend             `json:"active_steer,omitempty"`
	UnclaimedSteerFallbacks   map[string]int64                  `json:"unclaimed_steer_fallbacks,omitempty"`
	LastSettledNativePromptID string                            `json:"last_settled_native_prompt_id,omitempty"`
	RecentlySettledPrompts    []string                          `json:"recently_settled_prompts,omitempty"`
	IgnoredPreTurnWakeID      string                            `json:"ignored_pre_turn_wake_id,omitempty"`
	CompletedNativePrompts    map[string]runtime.TurnStatus     `json:"completed_native_prompts,omitempty"`
	CompletedNativeOrder      []string                          `json:"completed_native_order,omitempty"`
	ActivePromptRPCID         int64                             `json:"active_prompt_rpc_id,omitempty"`
	SteerPromptRPCIDs         []int64                           `json:"steer_prompt_rpc_ids,omitempty"`
	SupersededRPCIDs          map[int64]bool                    `json:"superseded_rpc_ids,omitempty"`
	IgnoredRPCIDs             map[int64]bool                    `json:"ignored_rpc_ids,omitempty"`
	PendingInterjects         []pendingInterjectSend            `json:"pending_interjects,omitempty"`
	TrackedQueue              map[string]trackedQueueItem       `json:"tracked_queue,omitempty"`
	PendingNext               *pendingNextTurn                  `json:"pending_next,omitempty"`
	HeldForPendingNext        *heldOutput                       `json:"held_for_pending_next,omitempty"`
	OpenTools                 map[string]openToolState          `json:"open_tools,omitempty"`
	ClosedTools               map[string]bool                   `json:"closed_tools,omitempty"`
	ClosedToolOrder           []string                          `json:"closed_tool_order,omitempty"`
	OpenIxs                   map[string]pendingInteraction     `json:"open_ixs,omitempty"`
	ResolvedIxs               map[string]bool                   `json:"resolved_ixs,omitempty"`
	ResolvedIxOrder           []string                          `json:"resolved_ix_order,omitempty"`
	ChildToParentTool         map[string]string                 `json:"child_to_parent_tool,omitempty"`
	BgTasks                   map[string]runtime.BackgroundTask `json:"bg_tasks,omitempty"`
	Schedules                 map[string]scheduleState          `json:"schedules,omitempty"`
	HasUntrackedBg            bool                              `json:"has_untracked_bg,omitempty"`
	PendingText               string                            `json:"pending_text,omitempty"`
	PendingThought            string                            `json:"pending_thought,omitempty"`
	IdlePendingText           string                            `json:"idle_pending_text,omitempty"`
	IdlePendingThought        string                            `json:"idle_pending_thought,omitempty"`
	ChildPendingText          map[string]string                 `json:"child_pending_text,omitempty"`
	ChildPendingThought       map[string]string                 `json:"child_pending_thought,omitempty"`
	CurrentModel              string                            `json:"current_model,omitempty"`
	CurrentEffort             string                            `json:"current_effort,omitempty"`
	CurrentMode               string                            `json:"current_mode,omitempty"`
	ContextWindow             uint64                            `json:"context_window,omitempty"`
	ContextTokens             uint64                            `json:"context_tokens,omitempty"`
	ConfigOptions             []configOption                    `json:"config_options,omitempty"`
	ToolOutSeen               map[string]string                 `json:"tool_out_seen,omitempty"`
	LastSubagentToolID        string                            `json:"last_subagent_tool_id,omitempty"`
	Exited                    bool                              `json:"exited,omitempty"`
	CloseReason               runtime.CloseReason               `json:"close_reason,omitempty"`
	ExitCode                  int                               `json:"exit_code,omitempty"`
	ExitErr                   string                            `json:"exit_err,omitempty"`
}

type runnerInit struct {
	Ref                     runtime.SessionRef
	HolderID                string
	LastSeq                 uint64
	PreStartupLastSeq       uint64
	HasPreStartup           bool
	NextRPCID               int64
	Launcher                runtime.LauncherConfig
	Cwd                     string
	Caps                    runtime.Caps
	InitRes                 initResult
	SessRes                 sessionSetupResult
	StartupFrames           []rpcMessage
	LeftoverBuf             []byte
	IsLoadReplay            bool
	InterruptConfirmTimeout time.Duration
}

type acpRunner struct {
	flavor                  Flavor
	host                    runtime.Host
	tr                      runtime.Transport
	ref                     runtime.SessionRef
	holderID                string
	launcher                runtime.LauncherConfig
	cwd                     string
	editPaths               editPaths
	interruptConfirmTimeout time.Duration

	events chan runtime.Event
	stopCh chan struct{}
	wg     sync.WaitGroup

	// emitMu serializes event sequence assignment, channel writes, and closing
	// r.events so Seq order strictly matches channel order and concurrent
	// emitters can never send on a closed channel.
	// Lock ordering rule: emitMu -> mu (NEVER acquire emitMu while holding mu).
	emitMu       sync.Mutex
	eventsClosed bool
	eventSeq     atomic.Uint64

	mu                        sync.Mutex
	caps                      runtime.Caps
	lastSeq                   uint64
	lineBuf                   []byte
	inFrame                   bool
	committedState            runtime.RunnerState
	rpcIDSeq                  int64
	inTurn                    bool
	turnExpectsRPC            bool
	turnDoneCh                chan struct{}
	activeTurnID              string
	activePromptText          string
	activeNativePromptID      string
	activeSteer               *pendingInterjectSend // the steer the running fallback turn runs (QueueStarted sent)
	unclaimedSteerFallbacks   map[string]int64      // output-first fallback prompt ID to latest RPC ID at its start
	lastSettledNativePromptID string
	recentlySettledPrompts    []string
	ignoredPreTurnWakeID      string
	completedNativePrompts    map[string]runtime.TurnStatus
	completedNativeOrder      []string
	activePromptRPCID         int64
	steerPromptRPCIDs         []int64
	supersededRPCIDs          map[int64]bool
	ignoredRPCIDs             map[int64]bool
	pendingInterjects         []pendingInterjectSend
	trackedQueue              map[string]trackedQueueItem
	sendRefusedForAgentQueue  bool // a Send was ErrTurnBusy only for trackedQueue (see handleQueueChanged)
	sendRefusedForSteer       bool // a Send was ErrTurnBusy for an open steer (see steerSettledIdleLocked)
	steerTimer                *time.Timer
	steerTimerGen             uint64          // the armed steerTimer's generation (see armSteerTimerLocked)
	owedSteerEvents           []runtime.Event // see takeOwedSteerEvents
	owedStarts                []*pendingStart // see finishPendingTurnStart
	loopWake                  chan struct{}
	replayingHeld             bool          // replayAndSettle is replaying held output (readLoop only)
	replayingPS               *pendingStart // the owed start replayAndSettle is in (readLoop only)
	heldForPendingNext        heldOutput    // output of the wake in pendingNext (holdForPendingNext)
	pendingNext               *pendingNextTurn
	rpcWaiters                map[string]chan rpcMessage
	openTools                 map[string]openToolState
	closedTools               map[string]bool
	closedToolOrder           []string
	openIxs                   map[string]pendingInteraction
	answeringIxs              map[string]runtime.InteractionCloseReason
	resolvedIxs               map[string]bool
	resolvedIxOrder           []string
	childToParentTool         map[string]string
	bgTasks                   map[string]runtime.BackgroundTask
	schedules                 map[string]scheduleState
	hasUntrackedBg            bool
	pendingText               string
	pendingThought            string
	idlePendingText           string
	idlePendingThought        string
	childPendingText          map[string]string
	childPendingThought       map[string]string
	currentModel              string
	currentEffort             string
	currentMode               string
	contextWindow             uint64
	contextTokens             uint64
	models                    []runtime.Model
	commands                  []runtime.Command
	configOptions             []configOption
	toolOutSeen               map[string]string
	lastSubagentToolID        string
	closing                   bool
	forceClosing              bool
	closed                    bool
	detached                  bool
	exited                    bool
	closeReason               runtime.CloseReason
	exitCode                  int
	exitErr                   string
	stopClosed                bool
	watchdogCancel            chan struct{}
	catalogMu                 sync.Mutex
	pendingUserTurn           *pendingUserTurn
	// owedTurnStart is the TurnStartedEvent of a user turn committed under r.mu but
	// not yet emitted. Every emitMu holder emits it (flushOwedTurnStartLocked) before
	// any other event or snapshot, so no event tagged with the turn and no checkpoint
	// containing it can precede its TurnStartedEvent.
	owedTurnStart *runtime.TurnStartedEvent

	// mcpServers is the MCP servers' status as Grok last told it (r.mu), for
	// _x.ai/mcp/server_status, which names one server at a time.
	mcpServers []runtime.McpServerStatus

	// schedulerDeletes maps a Grok scheduler_delete tool call to its task_id (r.mu;
	// in memory only: scheduled_task_deleted ends the task anyway).
	schedulerDeletes map[string]string

	// startPendingNextOnAttach is set by newAttachedRunner (read by readLoop only).
	startPendingNextOnAttach bool
}

// slotPromptIDLocked returns the native promptId of whatever holds the turn slot:
// the active turn, or a user Send whose Write is still in flight.
func (r *acpRunner) slotPromptIDLocked() string {
	if p := r.pendingUserTurn; p != nil {
		return p.nativePromptID
	}
	return r.activeNativePromptID
}

// commitPendingUserTurnLocked makes the reserved user turn the active turn and
// leaves its TurnStartedEvent owed (r.mu held). It returns false when the
// reservation was dropped (rolled back, or the session ended first).
func (r *acpRunner) commitPendingUserTurnLocked(p *pendingUserTurn) bool {
	switch p.state {
	case pendingCommitted:
		return true
	case pendingDropped:
		return false
	}
	if r.pendingUserTurn != p || r.closed {
		p.resolveLocked(pendingDropped)
		if r.pendingUserTurn == p {
			r.pendingUserTurn = nil
		}
		return false
	}
	r.pendingUserTurn = nil
	p.resolveLocked(pendingCommitted)
	r.inTurn = true
	r.turnExpectsRPC = true
	r.turnDoneCh = make(chan struct{})
	r.activeTurnID = p.turnID
	r.activePromptText = p.input.Text
	r.activeNativePromptID = p.nativePromptID
	r.ignoredPreTurnWakeID = p.ignoredWakeID
	r.activePromptRPCID = p.rpcID
	r.pendingText = ""
	r.pendingThought = ""
	r.owedTurnStart = &runtime.TurnStartedEvent{
		EventMeta:    runtime.EventMeta{TurnID: p.turnID},
		Trigger:      runtime.TriggerUser,
		ClientMsgID:  p.input.ClientMsgID,
		Prompt:       p.input.Text,
		Attachments:  p.input.Attachments,
		FromTeam:     p.input.FromTeam,
		NativeAnchor: p.nativePromptID,
	}
	return true
}

// commitPendingUserTurn commits p (if still reserved) and emits its TurnStartedEvent.
// Callers MUST NOT hold r.emitMu or r.mu.
func (r *acpRunner) commitPendingUserTurn(p *pendingUserTurn) bool {
	r.mu.Lock()
	ok := r.commitPendingUserTurnLocked(p)
	r.mu.Unlock()
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.emitMu.Unlock()
	if ok {
		r.resetWatchdog()
	}
	return ok
}

// commitPendingForAgentOutput commits an in-flight user Send when readLoop sees
// main-session agent output (with its promptId, if any) or an agent request that
// can only be the agent answering it. Unrelated frames (usage, commands, queue or
// task notifications) never commit; neither does output that belongs elsewhere
// (see outputMayAnswerPendingLocked).
func (r *acpRunner) commitPendingForAgentOutput(promptID string) {
	r.mu.Lock()
	p := r.pendingUserTurn
	commit := p != nil && r.outputMayAnswerPendingLocked(p, promptID)
	r.mu.Unlock()
	if commit {
		r.commitPendingUserTurn(p)
	}
}

// outputMayAnswerPendingLocked reports whether output tagged promptID ("" when
// the frame carries none) can be the agent answering reservation p (r.mu held).
//   - Flavors whose output carries no promptId (Agy): an idle wake's output or
//     card cannot be told from the answer. Agy only wakes on its own for a
//     pending schedule or a daemon command, both tracked: while one exists,
//     nothing commits before the Write succeeds (or the prompt's own reply
//     arrives) and such output is handled as idle output; with none, the output
//     can only be the answer.
//   - Otherwise (Grok): not the output of a known foreign wake, of the queued
//     item waiting in pendingNext, of an agent-generated prompt
//     (task-completed-, subagent-completed-), or of an already settled prompt;
//     and, once p's own promptId is known, only that one. Output without a
//     promptId commits unless a foreign wake is known to be running.
func (r *acpRunner) outputMayAnswerPendingLocked(p *pendingUserTurn, promptID string) bool {
	if !r.flavor.OutputCarriesPromptID() {
		return !r.mayWakeOnItsOwnLocked()
	}
	if promptID == "" {
		return p.ignoredWakeID == ""
	}
	switch {
	case promptID == p.ignoredWakeID:
		return false
	case r.pendingNext != nil && promptID == r.pendingNext.PromptID:
		return false
	case isGrokWakePromptID(promptID):
		return false
	case r.isRecentlySettledNativePromptLocked(promptID):
		return false
	case p.nativePromptID != "" && promptID != p.nativePromptID:
		return false
	}
	if _, settled := r.completedNativePrompts[promptID]; settled {
		return false
	}
	return true
}

// flushOwedTurnStartLocked emits a committed-but-unemitted user TurnStartedEvent.
// Caller holds r.emitMu (and not r.mu).
func (r *acpRunner) flushOwedTurnStartLocked() {
	r.mu.Lock()
	ev := r.owedTurnStart
	r.owedTurnStart = nil
	r.mu.Unlock()
	if ev == nil || r.eventsClosed {
		return
	}
	ev.Seq = r.eventSeq.Add(1)
	ev.At = r.host.Now()
	select {
	case r.events <- *ev:
	case <-r.stopCh:
	}
}

// rollbackPendingUserTurn undoes p after its Write failed. It returns true when
// readLoop had already committed p (the agent replied or produced output for it).
// A pendingNext deferred while p held the slot is handed off as settleTurn would.
func (r *acpRunner) rollbackPendingUserTurn(p *pendingUserTurn) (committed bool) {
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	switch p.state {
	case pendingCommitted:
		r.mu.Unlock()
		r.emitMu.Unlock()
		return true
	case pendingDropped:
		r.mu.Unlock()
		r.emitMu.Unlock()
		return false
	}
	p.resolveLocked(pendingDropped)
	if r.pendingUserTurn == p {
		r.pendingUserTurn = nil
	}
	var ps *pendingStart
	if next := r.pendingNext; next != nil && !r.inTurn && !r.closed {
		r.pendingNext = nil
		ps = r.beginPendingTurnLocked(next)
		r.oweStartLocked(ps)
	}
	r.mu.Unlock()
	if ps != nil {
		r.emitPendingTurnStartLocked(ps)
	}
	r.emitMu.Unlock()
	if ps != nil {
		r.finishPendingTurnStart(ps, false)
		r.emitStateCheckpointIfIdleFrame()
	}
	return false
}

func newRunner(flavor Flavor, host runtime.Host, tr runtime.Transport, init runnerInit) *acpRunner {
	initialLastSeq := init.LastSeq
	startInFrame := false
	if init.HasPreStartup {
		initialLastSeq = init.PreStartupLastSeq
		startInFrame = true
	}
	confirmTimeout := init.InterruptConfirmTimeout
	if confirmTimeout <= 0 {
		confirmTimeout = runtime.DefaultInterruptConfirmTimeout
	}

	r := &acpRunner{
		loopWake:                make(chan struct{}, 1),
		flavor:                  flavor,
		host:                    host,
		tr:                      tr,
		ref:                     init.Ref,
		holderID:                init.HolderID,
		launcher:                init.Launcher,
		cwd:                     init.Cwd,
		editPaths:               newEditPaths(flavor.Kind(), init.Cwd),
		interruptConfirmTimeout: confirmTimeout,
		events:                  make(chan runtime.Event, eventChannelBuf),
		stopCh:                  make(chan struct{}),
		caps:                    init.Caps,
		lastSeq:                 initialLastSeq,
		lineBuf:                 append([]byte(nil), init.LeftoverBuf...),
		inFrame:                 startInFrame,
		rpcIDSeq:                init.NextRPCID - 1,
		completedNativePrompts:  map[string]runtime.TurnStatus{},
		supersededRPCIDs:        map[int64]bool{},
		ignoredRPCIDs:           map[int64]bool{},
		trackedQueue:            map[string]trackedQueueItem{},
		rpcWaiters:              map[string]chan rpcMessage{},
		openTools:               map[string]openToolState{},
		closedTools:             map[string]bool{},
		openIxs:                 map[string]pendingInteraction{},
		answeringIxs:            map[string]runtime.InteractionCloseReason{},
		resolvedIxs:             map[string]bool{},
		childToParentTool:       map[string]string{},
		bgTasks:                 map[string]runtime.BackgroundTask{},
		schedules:               map[string]scheduleState{},
		childPendingText:        map[string]string{},
		childPendingThought:     map[string]string{},
		toolOutSeen:             map[string]string{},
	}

	r.ingestSetupMetadata(init.InitRes, init.SessRes)
	r.persistCatalog()

	// Emit initial SessionBoundEvent and SessionMetaEvent (only 2 events, never fills 256-slot buffer)
	// so they strictly precede any TurnStartedEvent from an immediate Send after Open.
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionBoundEvent{
			EventMeta: m,
			Ref:       r.ref,
			HistoryID: encodeHistoryID(r.ref.NativeID, r.cwd),
		}
	})
	r.emitCurrentMeta(true)

	r.mu.Lock()
	r.committedState = r.snapshotStateLocked(r.eventSeq.Load())
	r.mu.Unlock()

	// Start readLoop BEFORE feeding startup/replay frames so large session/load
	// history replays can never block Open on a full events channel.
	go r.readLoop(init.StartupFrames, init.IsLoadReplay, init.LastSeq, nil, true)
	return r
}

func newAttachedRunner(flavor Flavor, host runtime.Host, tr runtime.Transport, state runtime.RunnerState, p adapterState, caps runtime.Caps, nextRPCID int64, confirmTimeout time.Duration) *acpRunner {
	if confirmTimeout <= 0 {
		confirmTimeout = runtime.DefaultInterruptConfirmTimeout
	}
	var turnDoneCh chan struct{}
	if p.InTurn {
		turnDoneCh = make(chan struct{})
	}
	r := &acpRunner{
		loopWake:                  make(chan struct{}, 1),
		flavor:                    flavor,
		host:                      host,
		tr:                        tr,
		ref:                       state.Ref,
		holderID:                  state.HolderID,
		launcher:                  state.Launcher,
		cwd:                       state.Cwd,
		editPaths:                 newEditPaths(flavor.Kind(), state.Cwd),
		interruptConfirmTimeout:   confirmTimeout,
		events:                    make(chan runtime.Event, eventChannelBuf),
		stopCh:                    make(chan struct{}),
		caps:                      caps,
		lastSeq:                   state.LastSeq,
		lineBuf:                   append([]byte(nil), p.LineBuf...),
		committedState:            cloneRunnerState(state),
		rpcIDSeq:                  nextRPCID - 1,
		exited:                    p.Exited,
		closeReason:               p.CloseReason,
		exitCode:                  p.ExitCode,
		exitErr:                   p.ExitErr,
		inTurn:                    p.InTurn,
		turnExpectsRPC:            p.TurnExpectsRPC,
		turnDoneCh:                turnDoneCh,
		activeTurnID:              p.ActiveTurnID,
		activePromptText:          p.ActivePromptText,
		activeNativePromptID:      p.ActiveNativePromptID,
		activeSteer:               p.ActiveSteer,
		unclaimedSteerFallbacks:   p.UnclaimedSteerFallbacks,
		lastSettledNativePromptID: p.LastSettledNativePromptID,
		recentlySettledPrompts:    append([]string(nil), p.RecentlySettledPrompts...),
		ignoredPreTurnWakeID:      p.IgnoredPreTurnWakeID,
		completedNativePrompts:    orEmptyCompletedNativeMap(p.CompletedNativePrompts),
		completedNativeOrder:      append([]string(nil), p.CompletedNativeOrder...),
		activePromptRPCID:         p.ActivePromptRPCID,
		steerPromptRPCIDs:         append([]int64(nil), p.SteerPromptRPCIDs...),
		supersededRPCIDs:          orEmptyInt64Map(p.SupersededRPCIDs),
		ignoredRPCIDs:             orEmptyInt64Map(p.IgnoredRPCIDs),
		pendingInterjects:         append([]pendingInterjectSend(nil), p.PendingInterjects...),
		trackedQueue:              orEmptyTrackedQueueMap(p.TrackedQueue),
		pendingNext:               clonePendingNextTurn(p.PendingNext),
		heldForPendingNext:        p.HeldForPendingNext.clone(),
		rpcWaiters:                map[string]chan rpcMessage{},
		openTools:                 orEmptyToolsMap(p.OpenTools),
		closedTools:               orEmptyStrBoolMap(p.ClosedTools),
		closedToolOrder:           append([]string(nil), p.ClosedToolOrder...),
		openIxs:                   orEmptyIxsMap(p.OpenIxs),
		answeringIxs:              map[string]runtime.InteractionCloseReason{},
		resolvedIxs:               orEmptyStrBoolMap(p.ResolvedIxs),
		resolvedIxOrder:           append([]string(nil), p.ResolvedIxOrder...),
		childToParentTool:         orEmptyStrStrMap(p.ChildToParentTool),
		bgTasks:                   orEmptyBgMap(p.BgTasks),
		schedules:                 orEmptyScheduleMap(p.Schedules),
		hasUntrackedBg:            p.HasUntrackedBg,
		pendingText:               p.PendingText,
		pendingThought:            p.PendingThought,
		idlePendingText:           p.IdlePendingText,
		idlePendingThought:        p.IdlePendingThought,
		childPendingText:          orEmptyStrStrMap(p.ChildPendingText),
		childPendingThought:       orEmptyStrStrMap(p.ChildPendingThought),
		currentModel:              p.CurrentModel,
		currentEffort:             p.CurrentEffort,
		currentMode:               p.CurrentMode,
		contextWindow:             p.ContextWindow,
		contextTokens:             p.ContextTokens,
		configOptions:             append([]configOption(nil), p.ConfigOptions...),
		toolOutSeen:               orEmptyStrStrMap(p.ToolOutSeen),
		lastSubagentToolID:        p.LastSubagentToolID,
	}
	if host != nil && state.HolderID != "" {
		if cat, ok := loadSessionCatalog(host.StateDir(), state.HolderID); ok {
			if len(cat.Models) > 0 {
				r.models = cat.Models
			}
			if len(cat.Commands) > 0 {
				r.commands = cat.Commands
			}
			if len(cat.ConfigOptions) > 0 {
				// Restore full ConfigOptions (with Options list for Efforts) while keeping
				// the checkpoint's latest CurrentValue per option ID.
				latestVals := make(map[string]string, len(p.ConfigOptions))
				for _, opt := range p.ConfigOptions {
					latestVals[opt.ID] = opt.CurrentValue
				}
				merged := make([]configOption, len(cat.ConfigOptions))
				for i, opt := range cat.ConfigOptions {
					if v, ok := latestVals[opt.ID]; ok && v != "" {
						opt.CurrentValue = v
					}
					merged[i] = opt
				}
				r.configOptions = merged
			}
		}
	}
	r.eventSeq.Store(p.EventSeq)
	if r.activeTurnID == "" && state.ActiveTurnID != "" {
		r.activeTurnID = state.ActiveTurnID
	}
	if p.Exited {
		// Process had already exited and settled before daemon crashed (v3 #3):
		// emit ONLY SessionClosedEvent with the recorded CloseReason and close Events().
		go r.emitAlreadyExitedLoop(p.CloseReason, p.ExitCode, p.ExitErr)
		return r
	}
	if r.inTurn && r.caps.WatchdogTimeout > 0 {
		r.resetWatchdog()
	}
	// Collect any still-pending interactions in deterministic order so readLoop
	// re-emits their InteractionOpenedEvent with the same deterministic ID (Pitfall #14).
	var reemitIxs []pendingInteraction
	if len(r.openIxs) > 0 {
		ids := make([]string, 0, len(r.openIxs))
		for id := range r.openIxs {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			ix := r.openIxs[id]
			if ix.Opened.ID != "" {
				reemitIxs = append(reemitIxs, ix)
			}
		}
	}
	// A checkpoint taken while a user Send's Write was in flight can hold a
	// pendingNext with no turn running (the agent started a queued wake meanwhile):
	// nothing else would ever open it, so readLoop opens it first.
	r.startPendingNextOnAttach = !r.inTurn && r.pendingNext != nil
	// A steer left open with no turn running (awaiting its fallback, or its answer)
	// keeps Send busy: the settle timer must run, or a fallback that never comes
	// stalls the drain for good. A running turn arms it when it ends.
	if !r.inTurn && r.pendingUserTurn == nil {
		r.mu.Lock()
		r.armSteerTimerLocked(false)
		r.mu.Unlock()
	}
	go r.readLoop(nil, false, state.LastSeq, reemitIxs, false)
	return r
}

// startOrphanedPendingNext opens a pendingNext left with no turn running (see
// newAttachedRunner). Callers hold no locks.
func (r *acpRunner) startOrphanedPendingNext() {
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	var ps *pendingStart
	if next := r.pendingNext; next != nil && !r.inTurn && r.pendingUserTurn == nil && !r.closed {
		r.pendingNext = nil
		ps = r.beginPendingTurnLocked(next)
	}
	r.mu.Unlock()
	if ps != nil {
		r.emitPendingTurnStartLocked(ps)
	}
	r.emitMu.Unlock()
	if ps != nil {
		r.finishPendingTurnStart(ps, true)
		r.emitStateCheckpointIfIdleFrame()
	}
}

func (r *acpRunner) persistCatalog() {
	if r.host == nil || r.holderID == "" {
		return
	}
	// Serialize catalog disk writes and refuse to write after exit/close so concurrent
	// Reconfigure/readLoop updates cannot clobber each other or recreate deleted files (rev5 #17).
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	r.mu.Lock()
	if r.exited || r.closed {
		r.mu.Unlock()
		return
	}
	cat := sessionCatalog{
		Models:        append([]runtime.Model(nil), r.models...),
		Commands:      append([]runtime.Command(nil), r.commands...),
		ConfigOptions: append([]configOption(nil), r.configOptions...),
	}
	r.mu.Unlock()
	saveSessionCatalog(r.host.StateDir(), r.holderID, cat)
}

func (r *acpRunner) ingestSetupMetadata(initRes initResult, sessRes sessionSetupResult) {
	if len(sessRes.ConfigOptions) > 0 {
		r.configOptions = append([]configOption(nil), sessRes.ConfigOptions...)
		for _, opt := range sessRes.ConfigOptions {
			switch opt.Category {
			case "model":
				r.currentModel = opt.CurrentValue
			case "thought_level":
				r.currentEffort = opt.CurrentValue
			case "mode":
				r.currentMode = opt.CurrentValue
			}
		}
	}
	if r.currentMode == "" && sessRes.Modes != nil && sessRes.Modes.CurrentModeID != "" {
		r.currentMode = sessRes.Modes.CurrentModeID
	}
	ms := sessRes.Models
	if ms == nil && initRes.Meta != nil {
		if rawMS, ok := initRes.Meta["modelState"]; ok {
			if b, err := json.Marshal(rawMS); err == nil {
				var parsed modelState
				if json.Unmarshal(b, &parsed) == nil {
					ms = &parsed
				}
			}
		}
	}
	if ms != nil {
		if r.currentModel == "" {
			r.currentModel = ms.CurrentModelID
		}
		models := make([]runtime.Model, 0, len(ms.AvailableModels))
		for _, m := range ms.AvailableModels {
			rm := runtime.Model{
				ID:            m.ModelID,
				Label:         m.Name,
				Description:   m.Description,
				Current:       m.ModelID == ms.CurrentModelID || m.ModelID == r.currentModel,
				SupportsImage: r.caps.Images,
			}
			if rm.Label == "" {
				rm.Label = m.ModelID
			}
			if m.Meta != nil {
				if cw, ok := m.Meta["totalContextTokens"].(float64); ok && cw > 0 {
					rm.ContextWindow = uint64(cw)
					if rm.Current && r.contextWindow == 0 {
						r.contextWindow = uint64(cw)
					}
				}
				if rawEfforts, ok := m.Meta["reasoningEfforts"].([]any); ok {
					for _, item := range rawEfforts {
						if em, ok := item.(map[string]any); ok {
							if v, ok := em["value"].(string); ok && v != "" {
								rm.Efforts = append(rm.Efforts, v)
							}
						}
					}
				}
				if rm.Current && r.currentEffort == "" {
					if eff, ok := m.Meta["reasoningEffort"].(string); ok {
						r.currentEffort = eff
					}
				}
			}
			models = append(models, rm)
		}
		r.models = models
	}
	r.refreshAgyConfigModelsLocked()
	if initRes.Meta != nil && len(r.commands) == 0 {
		if rawCmds, ok := initRes.Meta["availableCommands"]; ok {
			if b, err := json.Marshal(rawCmds); err == nil {
				var parsed []availableCommand
				if json.Unmarshal(b, &parsed) == nil && len(parsed) > 0 {
					cmds := make([]runtime.Command, 0, len(parsed))
					for _, c := range parsed {
						kind := "builtin"
						if c.Meta != nil {
							if scope, ok := c.Meta["scope"].(string); ok && scope != "" {
								kind = "skill"
							}
						}
						cmds = append(cmds, runtime.Command{
							Name:        strings.TrimPrefix(c.Name, "/"),
							Description: c.Description,
							Kind:        kind,
						})
					}
					r.commands = cmds
				}
			}
		}
	}
}

func (r *acpRunner) emitCurrentMeta(includeCaps bool) {
	r.mu.Lock()
	ev := runtime.SessionMetaEvent{
		Model:          r.currentModel,
		Effort:         r.currentEffort,
		PermissionMode: r.currentMode,
		ContextTokens:  r.contextTokens,
		ContextWindow:  r.contextWindow,
	}
	if effs := r.currentEffortsLocked(); len(effs) > 0 {
		ev.Efforts = effs
	}
	if includeCaps {
		c := r.caps
		ev.Caps = &c
	}
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		ev.EventMeta = m
		return ev
	})
}

func (r *acpRunner) currentEffortsLocked() []string {
	for _, opt := range r.configOptions {
		if opt.Category == "thought_level" && len(opt.Options) > 0 {
			out := make([]string, 0, len(opt.Options))
			for _, o := range opt.Options {
				out = append(out, o.Value)
			}
			return out
		}
	}
	for _, m := range r.models {
		if m.ID == r.currentModel && len(m.Efforts) > 0 {
			return append([]string(nil), m.Efforts...)
		}
	}
	return nil
}

// --- runtime.Runner interface ---

func (r *acpRunner) Ref() runtime.SessionRef      { return r.ref }
func (r *acpRunner) HolderID() string             { return r.holderID }
func (r *acpRunner) Events() <-chan runtime.Event { return r.events }

func (r *acpRunner) Caps() runtime.Caps {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.caps
}

func (r *acpRunner) nativeSessionID() string { return r.ref.NativeID }

func (r *acpRunner) currentOptions() runtime.SessionOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return runtime.SessionOptions{
		Model:          r.currentModel,
		Effort:         r.currentEffort,
		PermissionMode: r.currentMode,
	}
}

func (r *acpRunner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inFrame || r.owedTurnStart != nil {
		// Mid-frame, or a committed user turn whose TurnStartedEvent is not out yet:
		// report the last boundary snapshot instead of state ahead of Events().
		return cloneRunnerState(r.committedState)
	}
	return r.snapshotStateLocked(r.eventSeq.Load())
}

func (r *acpRunner) snapshotStateLocked(eventSeq uint64) runtime.RunnerState {
	// Persist only compact config option routing metadata (ID + Category + CurrentValue),
	// never static model/command catalogs, so AdapterState stays well below 8 KiB (v3).
	var compactCfg []configOption
	if len(r.configOptions) > 0 {
		compactCfg = make([]configOption, len(r.configOptions))
		for i, opt := range r.configOptions {
			compactCfg[i] = configOption{
				ID:           opt.ID,
				Category:     opt.Category,
				CurrentValue: opt.CurrentValue,
			}
		}
	}
	p := adapterState{
		EventSeq:                  eventSeq,
		NextRPCID:                 r.rpcIDSeq + 1,
		EffectiveCaps:             r.caps,
		LineBuf:                   append([]byte(nil), r.lineBuf...),
		InTurn:                    r.inTurn,
		TurnExpectsRPC:            r.turnExpectsRPC,
		ActiveTurnID:              r.activeTurnID,
		ActivePromptText:          r.activePromptText,
		ActiveNativePromptID:      r.activeNativePromptID,
		ActiveSteer:               r.activeSteer,
		UnclaimedSteerFallbacks:   maps.Clone(r.unclaimedSteerFallbacks),
		LastSettledNativePromptID: r.lastSettledNativePromptID,
		RecentlySettledPrompts:    append([]string(nil), r.recentlySettledPrompts...),
		IgnoredPreTurnWakeID:      r.ignoredPreTurnWakeID,
		CompletedNativePrompts:    maps.Clone(r.completedNativePrompts),
		CompletedNativeOrder:      append([]string(nil), r.completedNativeOrder...),
		ActivePromptRPCID:         r.activePromptRPCID,
		SteerPromptRPCIDs:         append([]int64(nil), r.steerPromptRPCIDs...),
		SupersededRPCIDs:          maps.Clone(r.supersededRPCIDs),
		IgnoredRPCIDs:             maps.Clone(r.ignoredRPCIDs),
		PendingInterjects:         append([]pendingInterjectSend(nil), r.pendingInterjects...),
		TrackedQueue:              maps.Clone(r.trackedQueue),
		PendingNext:               clonePendingNextTurn(r.pendingNext),
		HeldForPendingNext:        r.heldForPendingNext.cloneOrNil(),
		OpenTools:                 maps.Clone(r.openTools),
		ClosedTools:               maps.Clone(r.closedTools),
		ClosedToolOrder:           append([]string(nil), r.closedToolOrder...),
		OpenIxs:                   maps.Clone(r.openIxs),
		ResolvedIxs:               maps.Clone(r.resolvedIxs),
		ResolvedIxOrder:           append([]string(nil), r.resolvedIxOrder...),
		ChildToParentTool:         maps.Clone(r.childToParentTool),
		BgTasks:                   maps.Clone(r.bgTasks),
		Schedules:                 maps.Clone(r.schedules),
		HasUntrackedBg:            r.hasUntrackedBg,
		PendingText:               r.pendingText,
		PendingThought:            r.pendingThought,
		IdlePendingText:           r.idlePendingText,
		IdlePendingThought:        r.idlePendingThought,
		ChildPendingText:          maps.Clone(r.childPendingText),
		ChildPendingThought:       maps.Clone(r.childPendingThought),
		CurrentModel:              r.currentModel,
		CurrentEffort:             r.currentEffort,
		CurrentMode:               r.currentMode,
		ContextWindow:             r.contextWindow,
		ContextTokens:             r.contextTokens,
		ConfigOptions:             compactCfg,
		ToolOutSeen:               maps.Clone(r.toolOutSeen),
		LastSubagentToolID:        r.lastSubagentToolID,
		Exited:                    r.exited,
		CloseReason:               r.closeReason,
		ExitCode:                  r.exitCode,
		ExitErr:                   r.exitErr,
	}
	blob, _ := json.Marshal(p)
	return runtime.RunnerState{
		Version:      1,
		Ref:          r.ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastSeq,
		Launcher:     r.launcher,
		Cwd:          r.cwd,
		Options:      runtime.SessionOptions{Model: r.currentModel, Effort: r.currentEffort, PermissionMode: r.currentMode},
		HistoryID:    encodeHistoryID(r.ref.NativeID, r.cwd),
		ActiveTurnID: r.activeTurnID,
		AdapterState: blob,
	}
}

func cloneRunnerState(st runtime.RunnerState) runtime.RunnerState {
	cp := st
	if len(st.AdapterState) > 0 {
		cp.AdapterState = append([]byte(nil), st.AdapterState...)
	}
	return cp
}

func (r *acpRunner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	when := in.EffectiveWhen()
	r.mu.Lock()
	caps := r.caps
	closed := r.closed
	r.mu.Unlock()

	if closed {
		return nil, runtime.ErrSessionClosed
	}
	if !caps.SupportsWhen(when) {
		return nil, runtime.ErrUnsupported
	}
	if when == runtime.WhenSteer && len(in.Attachments) > 0 && !caps.SteerWithAttachments {
		return nil, runtime.ErrUnsupported
	}

	if err := r.flavor.ValidateTurnInput(in, r.host, r.ref.SessionID()); err != nil {
		return nil, err
	}

	blocks, err := r.buildPromptBlocks(in)
	if err != nil {
		return nil, err
	}

	if when == runtime.WhenSteer {
		// A steer sent while a user Send's Write is still in flight belongs to that
		// turn: wait until it commits, then steer it. If it was rolled back there is
		// no turn to steer, and SendSteer answers DispositionNotThisTurn.
		if _, _, err := r.waitPendingUserTurn(ctx); err != nil {
			return nil, err
		}
		return r.flavor.SendSteer(r, ctx, in, blocks)
	}

	// Flush any buffered idle wake output before opening a new user turn.
	r.flushIdleOutput()

	// Reserve the slot: only r.pendingUserTurn is set, so snapshots (checkpoints)
	// and events never see the turn before it is committed (see pendingUserTurn).
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	if r.inTurn || r.pendingUserTurn != nil || len(r.trackedQueue) > 0 || r.hasOpenSteersLocked() {
		// A wake waiting in Grok's own queue (trackedQueue) runs before any new
		// prompt: a user prompt sent now would be queued behind it and could not be
		// told from it. Busy until the wake has run (RuntimeEnv retries after its
		// TurnEnded) or has left the queue without running (Idle SessionMetaEvent).
		// The same for a steer whose outcome is open with no turn running: Grok
		// runs it as a fallback turn before the prompt (recordings 30, 33).
		if !r.inTurn && r.pendingUserTurn == nil {
			if len(r.trackedQueue) > 0 {
				r.sendRefusedForAgentQueue = true
			} else {
				r.sendRefusedForSteer = true
			}
		}
		r.mu.Unlock()
		return nil, runtime.ErrTurnBusy
	}
	r.rpcIDSeq++
	rpcID := r.rpcIDSeq
	raw, err := marshalRequest(rpcID, "session/prompt", map[string]any{
		"sessionId": r.nativeSessionID(),
		"prompt":    blocks,
	})
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	p := &pendingUserTurn{
		rpcID:  rpcID,
		turnID: runtime.NewTurnID(),
		input:  in,
		done:   make(chan struct{}),
	}
	r.pendingUserTurn = p
	r.mu.Unlock()

	if err := r.tr.Write(ctx, raw); err != nil {
		if r.rollbackPendingUserTurn(p) {
			// readLoop already committed the turn: the agent replied to or answered
			// this prompt, so it was delivered even though the Write could not be
			// confirmed. It runs like any other turn; reporting an error would make
			// the caller send the message twice.
			r.emitStateCheckpointIfIdleFrame()
			return &runtime.SendResult{
				MessageID:   in.ClientMsgID,
				Disposition: runtime.DispositionStarted,
			}, nil
		}
		return nil, err
	}
	if !r.commitPendingUserTurn(p) {
		// The process exited or the transport detached while the prompt was in flight.
		return nil, runtime.ErrSessionClosed
	}
	r.emitStateCheckpointIfIdleFrame()
	return &runtime.SendResult{
		MessageID:   in.ClientMsgID,
		Disposition: runtime.DispositionStarted,
	}, nil
}

// steerIsCommandLocked reports a steer the agent cannot take mid-turn: a slash
// command, with no attachments. A slash command is not read at a tool or model
// boundary: written as a steer the agent would run it as a later turn of its own
// (a queued turn in disguise), so SendSteer refuses it unwritten with ErrTurnBusy
// and RuntimeEnv queues it after the turn. r.mu held.
//
// The first word (split at any whitespace) is a command when it is "/" plus the
// name of a command the agent advertised (r.commands). Before the agent has
// advertised any, a first word of "/" and a letter with no further "/" counts as
// one (refusing an ordinary steer only delays it; writing a command would run
// it later as a turn). A first word with another "/" ("/home/me is wrong") is an
// ordinary steer.
func (r *acpRunner) steerIsCommandLocked(in runtime.TurnInput) bool {
	if len(in.Attachments) > 0 {
		return false
	}
	words := strings.FieldsFunc(in.Text, unicode.IsSpace)
	if len(words) == 0 {
		return false
	}
	name, ok := strings.CutPrefix(words[0], "/")
	if !ok || name == "" {
		return false
	}
	if len(r.commands) == 0 {
		first, _ := utf8.DecodeRuneInString(name)
		return unicode.IsLetter(first) && !strings.Contains(name, "/")
	}
	for _, c := range r.commands {
		if c.Name == name {
			return true
		}
	}
	return false
}

func (r *acpRunner) removeSteerRPCID(rpcID int64) {
	r.mu.Lock()
	r.steerPromptRPCIDs = slices.DeleteFunc(r.steerPromptRPCIDs, func(id int64) bool { return id == rpcID })
	r.mu.Unlock()
}

func (r *acpRunner) rollbackPendingInterject(rpcID int64) {
	r.mu.Lock()
	delete(r.ignoredRPCIDs, rpcID)
	r.pendingInterjects = slices.DeleteFunc(r.pendingInterjects, func(pi pendingInterjectSend) bool {
		return pi.RPCID == rpcID
	})
	r.mu.Unlock()
	r.emitStateCheckpointIfIdleFrame()
}

func (r *acpRunner) buildPromptBlocks(in runtime.TurnInput) ([]any, error) {
	var blocks []any
	for _, att := range in.Attachments {
		if strings.HasPrefix(strings.ToLower(att.Mime), "image/") {
			if !r.Caps().Images {
				return nil, runtime.ErrUnsupported
			}
			if r.host == nil || att.BlobID == "" {
				return nil, runtime.ErrInvalidAttachment
			}
			mime, data, err := r.host.ReadBlob(r.ref.SessionID(), att.BlobID)
			if err != nil {
				return nil, err
			}
			if mime == "" {
				mime = att.Mime
			}
			blocks = append(blocks, map[string]any{
				"type":     "image",
				"mimeType": mime,
				"data":     base64.StdEncoding.EncodeToString(data),
			})
		} else if att.Path != "" {
			if !r.Caps().Files {
				return nil, runtime.ErrUnsupported
			}
			blocks = append(blocks, map[string]any{
				"type": "resource_link",
				"uri":  "file://" + att.Path,
				"name": att.Name,
			})
		}
	}
	if in.Text != "" || len(blocks) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": in.Text,
		})
	}
	return blocks, nil
}

func (r *acpRunner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	// A user Send whose Write is in flight is not a turn yet: a session/cancel written
	// now could reach the agent before the prompt and cancel nothing. Wait until it
	// has committed (then cancel that turn as usual) or been rolled back.
	if _, _, err := r.waitPendingUserTurn(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	canInt := r.caps.Interrupt
	closed := r.closed
	if !canInt {
		r.mu.Unlock()
		return nil, runtime.ErrUnsupported
	}
	if closed {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}

	// Cancel any pending interactions according to protocol before sending session/cancel.
	var toCancel []pendingInteraction
	for id, ix := range r.openIxs {
		if _, busy := r.answeringIxs[id]; busy {
			continue
		}
		if _, ok := r.flavor.CancelInteraction(ix); ok {
			r.answeringIxs[id] = runtime.IxCancelled
			toCancel = append(toCancel, ix)
		}
	}
	r.mu.Unlock()
	slices.SortFunc(toCancel, func(a, b pendingInteraction) int { return strings.Compare(a.ID, b.ID) })

	for _, ix := range toCancel {
		wireBytes, ok := r.flavor.CancelInteraction(ix)
		if !ok {
			r.mu.Lock()
			delete(r.answeringIxs, ix.ID)
			r.mu.Unlock()
			continue
		}
		if err := r.tr.Write(ctx, wireBytes); err != nil {
			r.mu.Lock()
			delete(r.answeringIxs, ix.ID)
			r.mu.Unlock()
			continue
		}
		r.closeInteractionIfOpen(ix.ID, runtime.IxCancelled)
	}

	// Capture the active turn identity & completion channel before sending session/cancel
	// so we can wait for authoritative turn-end confirmation without TOCTOU (rev4 #1, #6).
	r.mu.Lock()
	// Steers whose outcome is open, taken before the turn ends (settling cancels
	// the ones of this turn). With no turn running nothing is cancelled: a cancel
	// does not drop fallback turns still to run (recordings 34, 35); the one it
	// ends, if it just started, still claimed its steer.
	stillQueued := r.collectQueuedIDsLocked()
	hadTurn := r.inTurn
	targetTurnID := r.activeTurnID
	targetNoRPC := r.inTurn && !r.turnExpectsRPC && r.activePromptRPCID == 0
	doneCh := r.turnDoneCh
	r.mu.Unlock()

	params := map[string]any{
		"sessionId": r.nativeSessionID(),
	}
	if meta := r.flavor.CancelMeta(); meta != nil {
		params["_meta"] = meta
	}
	// JSON-RPC notification strictly WITHOUT "id" (A-ACP-3).
	raw, err := marshalNotification("session/cancel", params)
	if err != nil {
		r.emitStateCheckpointIfIdleFrame()
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		// Persist any interaction cancellations that already succeeded above (rev4 #11).
		r.emitStateCheckpointIfIdleFrame()
		return nil, err
	}

	confirmed := !hadTurn || doneCh == nil
	if hadTurn && doneCh != nil {
		waitDur := r.interruptConfirmTimeout
		if waitDur <= 0 {
			waitDur = runtime.DefaultInterruptConfirmTimeout
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-doneCh:
			// Detach closes turnDoneCh without agent confirmation; only mark confirmed
			// when the turn actually settled or exited (rev5 #6 / R11).
			r.mu.Lock()
			confirmed = !r.detached
			r.mu.Unlock()
		case <-timer.C:
		case <-ctx.Done():
		case <-r.stopCh:
			r.mu.Lock()
			confirmed = !r.detached
			r.mu.Unlock()
		}
		timer.Stop()
	}

	if !confirmed && targetNoRPC && targetTurnID != "" {
		// Only locally settle if the EXACT same RPC-less turn is still active (no TOCTOU).
		r.settleTurnIfID(targetTurnID, runtime.TurnCancelled, nil, nil)
	}

	r.emitStateCheckpointIfIdleFrame()
	return &runtime.InterruptResult{
		Unconfirmed: !confirmed,
		StillQueued: stillQueued,
	}, nil
}

// collectQueuedIDsLocked lists steers written to the agent whose outcome is still
// open, by ClientMsgID.
func (r *acpRunner) collectQueuedIDsLocked() []string {
	var out []string
	for _, pi := range r.pendingInterjects {
		if pi.ClientMsgID != "" && !pi.Closed {
			out = append(out, pi.ClientMsgID)
		}
	}
	return out
}

func (r *acpRunner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	// Cancel with an answer or decision is refused before anything else: nothing
	// is written and the card stays open (contract: Resolution.CheckCancel).
	if err := res.CheckCancel(); err != nil {
		return err
	}
	switch res.Kind {
	case runtime.InteractionPermission,
		runtime.InteractionQuestion,
		runtime.InteractionForm,
		runtime.InteractionPlan,
		runtime.InteractionDialog:
	default:
		// E.g. "hand_back" must return ErrUnsupported (Rule 4).
		return runtime.ErrUnsupported
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return runtime.ErrSessionClosed
	}
	ix, exists := r.openIxs[interactionID]
	_, answering := r.answeringIxs[interactionID]
	if !exists || r.resolvedIxs[interactionID] || answering {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	if ix.Kind != res.Kind {
		r.mu.Unlock()
		return runtime.ErrUnsupported
	}
	// Mark in-flight ("answering") so concurrent callers cannot double-reply and
	// turn-end settlement racing with Write keeps the user's close reason.
	// Keep ix in openIxs until Write succeeds so failures can roll back.
	closeReason := runtime.IxResolved
	if res.Cancel {
		closeReason = runtime.IxCancelled
	}
	r.answeringIxs[interactionID] = closeReason
	r.mu.Unlock()

	rollback := func() {
		r.mu.Lock()
		delete(r.answeringIxs, interactionID)
		r.mu.Unlock()
	}

	var (
		wireBytes []byte
		err       error
	)
	if res.Cancel {
		// The user dismissed the card: answer with the agent's native cancel
		// (contract: runtime.Resolution.Cancel; CheckCancel passed above, and
		// res.Kind is ix.Kind here). Forms and plans carry their own cancel action.
		b, ok := r.flavor.CancelInteraction(ix)
		if !ok {
			rollback()
			if ix.Kind == runtime.InteractionQuestion || ix.Kind == runtime.InteractionDialog {
				return runtime.ErrUnsupported
			}
			return runtime.ErrInvalidOption
		}
		if err := r.tr.Write(ctx, b); err != nil {
			rollback()
			return err
		}
		r.closeInteractionIfOpen(interactionID, runtime.IxCancelled)
		r.emitStateCheckpointIfIdleFrame()
		return nil
	}
	handled, b, herr := r.flavor.RespondInteraction(r, ctx, ix, res)
	if handled {
		wireBytes, err = b, herr
	} else {
		switch ix.Kind {
		case runtime.InteractionPermission:
			if res.Permission == nil || res.Permission.OptionID == "" {
				rollback()
				return runtime.ErrInvalidOption
			}
			var outcome map[string]any
			if res.Permission.OptionID == "cancelled" && !slices.Contains(ix.OptionIDs, "cancelled") {
				outcome = map[string]any{"outcome": "cancelled"}
			} else {
				outcome = map[string]any{
					"outcome":  "selected",
					"optionId": res.Permission.OptionID,
				}
			}
			wireBytes, err = marshalResponse(ix.RPCID, map[string]any{"outcome": outcome}, nil)

		case runtime.InteractionForm:
			if res.Form == nil {
				rollback()
				return runtime.ErrInvalidOption
			}
			payload := map[string]any{
				"action": string(res.Form.Action),
			}
			if res.Form.Action == runtime.FormAccept && res.Form.Content != nil {
				payload["content"] = res.Form.Content
			}
			wireBytes, err = marshalResponse(ix.RPCID, payload, nil)

		default:
			rollback()
			return runtime.ErrUnsupported
		}
	}
	if err != nil {
		rollback()
		return err
	}

	if err := r.tr.Write(ctx, wireBytes); err != nil {
		rollback()
		return err
	}

	r.closeInteractionIfOpen(interactionID, runtime.IxResolved)
	r.emitStateCheckpointIfIdleFrame()
	return nil
}

// closeInteractionIfOpen atomically checks whether id is still open under emitMu -> mu
// and emits InteractionClosedEvent ONLY if it was not already expired/closed by readLoop (M4).
func (r *acpRunner) closeInteractionIfOpen(id string, reason runtime.InteractionCloseReason) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.flushOwedTurnStartLocked()

	r.mu.Lock()
	delete(r.answeringIxs, id)
	_, stillOpen := r.openIxs[id]
	if stillOpen {
		delete(r.openIxs, id)
		r.markIxResolvedLocked(id)
	}
	turnID := r.activeTurnID
	r.mu.Unlock()

	if !stillOpen || r.eventsClosed {
		return
	}
	seq := r.eventSeq.Add(1)
	ev := runtime.InteractionClosedEvent{
		EventMeta: runtime.EventMeta{
			Seq:    seq,
			At:     r.host.Now(),
			TurnID: turnID,
		},
		ID:     id,
		Reason: reason,
	}
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

func (r *acpRunner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	if opts.CollaborationMode != "" {
		return nil, runtime.ErrUnsupported
	}
	if handled, res, err := r.flavor.Reconfigure(r, ctx, opts); handled {
		return res, err
	}
	caps := r.Caps()
	if opts.PermissionMode != "" && !caps.LivePermissionSwitch {
		return &runtime.ReconfigureResult{Applied: r.currentOptions(), RequiresRestart: true}, nil
	}
	if opts.Model != "" && !caps.LiveModelSwitch {
		return &runtime.ReconfigureResult{Applied: r.currentOptions(), RequiresRestart: true}, nil
	}
	if opts.Effort != "" && !caps.LiveEffortSwitch {
		return &runtime.ReconfigureResult{Applied: r.currentOptions(), RequiresRestart: true}, nil
	}

	if opts.PermissionMode != "" {
		if cfgID := r.findConfigOptionID("mode"); cfgID != "" {
			if err := r.callConfigOption(ctx, cfgID, opts.PermissionMode); err != nil {
				return nil, err
			}
		} else {
			if _, err := r.callRPC(ctx, "session/set_mode", map[string]any{
				"sessionId": r.nativeSessionID(),
				"modeId":    opts.PermissionMode,
			}); err != nil {
				return nil, err
			}
		}
		r.mu.Lock()
		r.currentMode = opts.PermissionMode
		r.mu.Unlock()
	}

	if opts.Model != "" {
		if cfgID := r.findConfigOptionID("model"); cfgID != "" {
			if err := r.callConfigOption(ctx, cfgID, opts.Model); err != nil {
				return nil, err
			}
		} else {
			params := map[string]any{
				"sessionId": r.nativeSessionID(),
				"modelId":   opts.Model,
			}
			if opts.Effort != "" {
				params["_meta"] = map[string]any{"reasoningEffort": opts.Effort}
			}
			if _, err := r.callRPC(ctx, "session/set_model", params); err != nil {
				return nil, err
			}
		}
		r.mu.Lock()
		r.currentModel = opts.Model
		r.mu.Unlock()
	}

	if opts.Effort != "" {
		if cfgID := r.findConfigOptionID("thought_level"); cfgID != "" {
			if err := r.callConfigOption(ctx, cfgID, opts.Effort); err != nil {
				return nil, err
			}
			r.mu.Lock()
			r.currentEffort = opts.Effort
			r.mu.Unlock()
		} else if opts.Model == "" {
			// Effort-only change on v1 model API: re-send currentModel with reasoningEffort.
			curModel := r.currentOptions().Model
			if curModel != "" {
				if _, err := r.callRPC(ctx, "session/set_model", map[string]any{
					"sessionId": r.nativeSessionID(),
					"modelId":   curModel,
					"_meta":     map[string]any{"reasoningEffort": opts.Effort},
				}); err != nil {
					return nil, err
				}
				r.mu.Lock()
				r.currentEffort = opts.Effort
				r.mu.Unlock()
			}
		}
	}

	return &runtime.ReconfigureResult{
		Applied: r.currentOptions(),
	}, nil
}

func (r *acpRunner) findConfigOptionID(category string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, opt := range r.configOptions {
		if opt.Category == category {
			return opt.ID
		}
	}
	return ""
}

func (r *acpRunner) callConfigOption(ctx context.Context, configID, value string) error {
	raw, err := r.callRPC(ctx, "session/set_config_option", map[string]any{
		"sessionId": r.nativeSessionID(),
		"configId":  configID,
		"value":     value,
	})
	if err != nil {
		return err
	}
	var resp configOptionResponse
	if len(raw) > 0 && json.Unmarshal(raw, &resp) == nil && len(resp.ConfigOptions) > 0 {
		r.applyConfigOptions(resp.ConfigOptions)
		r.persistCatalog()
	}
	return nil
}

func (r *acpRunner) Models(_ context.Context) ([]runtime.Model, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	models := slices.Clone(r.models)
	if r.flavor.Kind() == runtime.KindAgy {
		for i := range models {
			models[i].Current = models[i].ID == r.currentModel
		}
	}
	return models, nil
}

func (r *acpRunner) Commands(_ context.Context) ([]runtime.Command, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runtime.Command(nil), r.commands...), nil
}

func (r *acpRunner) Compact(ctx context.Context, instructions string) error {
	if !r.Caps().Compact {
		return runtime.ErrUnsupported
	}
	text := "/compact"
	if strings.TrimSpace(instructions) != "" {
		text += " " + strings.TrimSpace(instructions)
	}
	_, err := r.Send(ctx, runtime.TurnInput{
		When: runtime.WhenNowIfIdle,
		Text: text,
	})
	return err
}

// Rewind: no ACP flavor declares RewindConversation or RewindFiles. A target is
// resolved by native anchor only (live TurnIDs are random): one without an
// anchor is ErrNotFound.
func (r *acpRunner) Rewind(_ context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode && !r.Caps().RewindFiles {
		return nil, runtime.ErrUnsupported
	}
	if !req.RestoreCode && !r.Caps().RewindConversation {
		return nil, runtime.ErrUnsupported
	}
	if req.Target.Anchor == "" {
		return nil, runtime.ErrNotFound
	}
	return nil, runtime.ErrUnsupported
}

// Fork: no ACP flavor declares Fork or ForkFromTurn. A target turn is resolved
// by native anchor only: one without an anchor is ErrNotFound.
func (r *acpRunner) Fork(_ context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	hasTurn := !at.IsEmpty()
	if hasTurn && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if !hasTurn && !r.Caps().Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if hasTurn && at.Anchor == "" {
		return runtime.SessionRef{}, runtime.ErrNotFound
	}
	return runtime.SessionRef{}, runtime.ErrUnsupported
}

func (r *acpRunner) SideQuestion(_ context.Context, _ runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	if !r.Caps().SideQuestion {
		return nil, runtime.ErrUnsupported
	}
	return nil, runtime.ErrUnsupported
}

func (r *acpRunner) BackgroundTasks(_ context.Context) ([]runtime.BackgroundTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]runtime.BackgroundTask, 0, len(r.bgTasks))
	for _, t := range r.bgTasks {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b runtime.BackgroundTask) int { return strings.Compare(a.TaskID, b.TaskID) })
	return out, nil
}

func (r *acpRunner) StopTask(_ context.Context, req runtime.StopTaskReq) error {
	if req.All && !r.Caps().StopAllTasks {
		return runtime.ErrUnsupported
	}
	if !req.All && !r.Caps().StopSingleTask {
		return runtime.ErrUnsupported
	}
	return runtime.ErrUnsupported
}

// CanIdleRelease: every ACP flavor declares Caps.IdleRelease=false (contract v4):
// schedules and background commands live in the agent process and the wire does not
// reliably say when the last one is gone (a generic agent says nothing at all), so
// the process is never released while idle. The tracked work (pendingWork) is still
// kept, for display.
func (r *acpRunner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	idleRelease := r.caps.IdleRelease
	r.mu.Unlock()
	if !idleRelease {
		return false, "idle release unsupported: the agent's scheduled and background work cannot be tracked reliably"
	}
	return r.pendingWork()
}

// pendingWork reports whether the runner is idle with no tracked work: no turn,
// card, schedule, open tool, or background task. ok=false names the first blocker.
func (r *acpRunner) pendingWork() (ok bool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inTurn || r.pendingUserTurn != nil {
		return false, "active turn"
	}
	if len(r.openIxs) > 0 {
		return false, "pending interaction"
	}
	if n := r.pendingSchedulesLocked(); n > 0 {
		// Schedules fire only in a live agent process: Agy loses them on release,
		// Grok keeps them but they stop firing until the session is reopened. (Checked
		// before open tools: an Agy schedule's own tool call stays open with it.)
		return false, fmt.Sprintf("scheduled task pending (%d)", n)
	}
	if len(r.openTools) > 0 {
		return false, "open tool"
	}
	for _, t := range r.bgTasks {
		if t.State == "running" {
			return false, "running background task"
		}
	}
	if r.hasUntrackedBg {
		return false, "untracked background or scheduled task"
	}
	return true, ""
}

func (r *acpRunner) Close(ctx context.Context, force bool) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closing = true
	if force {
		r.forceClosing = true
	}
	idle := !r.inTurn && r.pendingUserTurn == nil
	r.mu.Unlock()

	if !force && idle {
		// Best-effort graceful session/close before closing stdin.
		if raw, err := marshalRequest(r.nextRPCID(), "session/close", map[string]any{"sessionId": r.nativeSessionID()}); err == nil {
			_ = r.tr.Write(ctx, raw)
		}
		_ = r.tr.CloseStdin()
	}
	return r.tr.Terminate(ctx, force)
}

// --- Internal RPC & event loop ---

func (r *acpRunner) nextRPCID() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rpcIDSeq++
	return r.rpcIDSeq
}

func (r *acpRunner) callRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := r.nextRPCID()
	idKey := fmt.Sprintf("%d", id)
	ch := make(chan rpcMessage, 1)

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	r.rpcWaiters[idKey] = ch
	r.mu.Unlock()

	raw, err := marshalRequest(id, method, params)
	if err != nil {
		r.rollbackRPCWaiter(id, idKey)
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		r.rollbackRPCWaiter(id, idKey)
		return nil, err
	}
	r.emitStateCheckpointIfIdleFrame()

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, classifyRPCError(resp.Error)
		}
		return resp.Result, nil
	case <-r.stopCh:
		return nil, runtime.ErrSessionClosed
	case <-ctx.Done():
		r.deleteWaiter(idKey)
		return nil, ctx.Err()
	}
}

func (r *acpRunner) deleteWaiter(idKey string) {
	r.mu.Lock()
	delete(r.rpcWaiters, idKey)
	r.mu.Unlock()
}

func (r *acpRunner) rollbackRPCWaiter(id int64, idKey string) {
	r.mu.Lock()
	delete(r.rpcWaiters, idKey)
	r.mu.Unlock()
	r.emitStateCheckpointIfIdleFrame()
}

// emit allocates EventMeta.Seq and writes the event to r.events atomically under
// emitMu while guarding against a closed channel.
func (r *acpRunner) emit(build func(runtime.EventMeta) runtime.Event) {
	r.emitForSession("", build)
}

func (r *acpRunner) emitForSession(sessionID string, build func(runtime.EventMeta) runtime.Event) {
	r.mu.Lock()
	turnID := r.activeTurnID
	var parentTool, childSID string
	if sessionID != "" && sessionID != r.ref.NativeID {
		childSID = sessionID
		parentTool = r.childToParentTool[sessionID]
	}
	r.mu.Unlock()

	r.emitLocked(turnID, parentTool, childSID, build)
}

func (r *acpRunner) emitWithTurnID(turnID, sessionID string, build func(runtime.EventMeta) runtime.Event) {
	var parentTool, childSID string
	if sessionID != "" && sessionID != r.ref.NativeID {
		r.mu.Lock()
		childSID = sessionID
		parentTool = r.childToParentTool[sessionID]
		r.mu.Unlock()
	}
	r.emitLocked(turnID, parentTool, childSID, build)
}

func (r *acpRunner) emitLocked(turnID, parentTool, childSID string, build func(runtime.EventMeta) runtime.Event) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.flushOwedTurnStartLocked()
	r.sendEventLocked(turnID, parentTool, childSID, build)
}

// sendEventLocked publishes an event with emitMu held and mu released.
func (r *acpRunner) sendEventLocked(turnID, parentTool, childSID string, build func(runtime.EventMeta) runtime.Event) {
	if r.eventsClosed {
		return
	}
	seq := r.eventSeq.Add(1)
	ev := build(runtime.EventMeta{
		Seq:             seq,
		At:              r.host.Now(),
		TurnID:          turnID,
		ParentToolUseID: parentTool,
		ChildSessionID:  childSID,
	})
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

// lockMuNoOwedStartLocked takes r.mu with no TurnStarted owed (caller holds
// r.emitMu, which keeps any other event out meanwhile). A user Send commits its
// turn under r.mu alone (commitPendingUserTurnLocked): a checkpoint snapshot taken
// after an earlier flush could carry the new ActiveTurnID ahead of that turn's
// TurnStarted. Checking under r.mu closes that gap.
func (r *acpRunner) lockMuNoOwedStartLocked(site string) {
	for {
		if h := testHookBeforeSnapshotLock.Load(); h != nil {
			(*h)()
		}
		if h := testHookSnapshotSite.Load(); h != nil {
			(*h)(site)
		}
		r.mu.Lock()
		if r.owedTurnStart == nil {
			return
		}
		r.mu.Unlock()
		r.flushOwedTurnStartLocked()
	}
}

// testHookBeforeSnapshotLock, when set by a test, runs right before
// lockMuNoOwedStartLocked takes r.mu: where a racing commit would land.
// testHookSnapshotSite is the same with the caller named ("beginFrame",
// "finishFrame", "checkpoint"). testHookReplayHeld runs as replayAndSettle
// starts; testHookLoopTop as readLoop goes to wait for its next frame.
var (
	testHookBeforeSnapshotLock atomic.Pointer[func()]
	testHookSnapshotSite       atomic.Pointer[func(site string)]
	testHookReplayHeld         atomic.Pointer[func()]
	testHookLoopTop            atomic.Pointer[func()] // readLoop, before it waits for a frame
)

// beginFrame captures the current idle/post-Send state as committedState and marks
// readLoop as mid-frame so concurrent State() calls never observe partial frame mutations (M5).
func (r *acpRunner) beginFrame() {
	r.emitMu.Lock()
	r.lockMuNoOwedStartLocked("beginFrame")
	r.committedState = r.snapshotStateLocked(r.eventSeq.Load())
	r.inFrame = true
	r.mu.Unlock()
	r.emitMu.Unlock()
}

// emitStateCheckpointIfIdleFrame emits a CheckpointEvent (keeping LastSeq unchanged)
// after an out-of-frame state mutation (Send, SendSteer, Respond,
// Interrupt, callRPC) once the write to the agent has succeeded. If readLoop is
// currently mid-frame, it skips emitting so finishFrame publishes the boundary snapshot.
// Lock order: emitMu -> mu.
func (r *acpRunner) emitStateCheckpointIfIdleFrame() {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.flushOwedTurnStartLocked()
	if r.eventsClosed {
		return
	}
	r.lockMuNoOwedStartLocked("checkpoint")
	if r.inFrame {
		r.mu.Unlock()
		return
	}
	evSeq := r.eventSeq.Add(1)
	st := r.snapshotStateLocked(evSeq)
	r.committedState = st
	r.mu.Unlock()

	ev := runtime.CheckpointEvent{
		EventMeta: runtime.EventMeta{
			Seq:    evSeq,
			At:     r.host.Now(),
			TurnID: st.ActiveTurnID,
		},
		State: st,
	}
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

func (r *acpRunner) recordCompletedNativePromptLocked(promptID string, status runtime.TurnStatus) {
	if promptID == "" {
		return
	}
	if r.completedNativePrompts == nil {
		r.completedNativePrompts = map[string]runtime.TurnStatus{}
	}
	if _, exists := r.completedNativePrompts[promptID]; exists {
		r.completedNativePrompts[promptID] = status
		return
	}
	r.completedNativePrompts[promptID] = status
	r.completedNativeOrder = append(r.completedNativeOrder, promptID)
	for len(r.completedNativeOrder) > maxCompletedNativeHistory {
		oldest := r.completedNativeOrder[0]
		r.completedNativeOrder = r.completedNativeOrder[1:]
		delete(r.completedNativePrompts, oldest)
	}
}

func (r *acpRunner) recordRecentlySettledNativePromptLocked(promptID string) {
	if promptID == "" {
		return
	}
	r.lastSettledNativePromptID = promptID
	if !slices.Contains(r.recentlySettledPrompts, promptID) {
		r.recentlySettledPrompts = append(r.recentlySettledPrompts, promptID)
		for len(r.recentlySettledPrompts) > maxRecentlySettledPrompts {
			delete(r.unclaimedSteerFallbacks, r.recentlySettledPrompts[0])
			r.recentlySettledPrompts = r.recentlySettledPrompts[1:]
		}
	}
}

func (r *acpRunner) isRecentlySettledNativePromptLocked(promptID string) bool {
	if promptID == "" {
		return false
	}
	if r.lastSettledNativePromptID == promptID {
		return true
	}
	return slices.Contains(r.recentlySettledPrompts, promptID)
}

func (r *acpRunner) registerInteraction(ix pendingInteraction) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.openIxs[ix.ID]; exists {
		return false
	}
	if r.inTurn && ix.TurnID == "" {
		ix.TurnID = r.activeTurnID
	}
	r.openIxs[ix.ID] = ix
	return true
}

func (r *acpRunner) markIxResolvedLocked(id string) {
	if r.resolvedIxs == nil {
		r.resolvedIxs = map[string]bool{}
	}
	if !r.resolvedIxs[id] {
		r.resolvedIxs[id] = true
		r.resolvedIxOrder = append(r.resolvedIxOrder, id)
		for len(r.resolvedIxOrder) > maxBoundedHistory {
			oldest := r.resolvedIxOrder[0]
			r.resolvedIxOrder = r.resolvedIxOrder[1:]
			delete(r.resolvedIxs, oldest)
		}
	}
}

func (r *acpRunner) markToolClosedLocked(id string) {
	if r.closedTools == nil {
		r.closedTools = map[string]bool{}
	}
	if !r.closedTools[id] {
		r.closedTools[id] = true
		r.closedToolOrder = append(r.closedToolOrder, id)
		for len(r.closedToolOrder) > maxBoundedHistory {
			oldest := r.closedToolOrder[0]
			r.closedToolOrder = r.closedToolOrder[1:]
			delete(r.closedTools, oldest)
		}
	}
}

func (r *acpRunner) lastOpenSubagentToolID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastSubagentToolID != "" {
		return r.lastSubagentToolID
	}
	best := ""
	for id, t := range r.openTools {
		if t.ToolKind == runtime.ToolAgent && (best == "" || id < best) {
			best = id
		}
	}
	return best
}

func (r *acpRunner) upsertBackgroundTask(task runtime.BackgroundTask, notify bool) {
	r.mu.Lock()
	if prev, ok := r.bgTasks[task.TaskID]; ok {
		if task.ToolUseID == "" {
			task.ToolUseID = prev.ToolUseID
		}
		if task.Description == "" {
			task.Description = prev.Description
		}
		if task.Summary == "" {
			task.Summary = prev.Summary
		}
		if task.StartedAt.IsZero() {
			task.StartedAt = prev.StartedAt
		}
	}
	r.bgTasks[task.TaskID] = task
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.BackgroundTaskEvent{
			EventMeta:            m,
			Task:                 task,
			NotifyInConversation: notify,
		}
	})
}

// pendingStart is a queued/agent-initiated turn whose state transition happened
// under r.mu (beginPendingTurnLocked) and whose events are still to be emitted.
type pendingStart struct {
	next         *pendingNextTurn
	turnID       string
	nativeAnchor string
	preDone      bool
	status       runtime.TurnStatus
	usage        *runtime.TurnUsage
	apiErr       *runtime.APIError
	held         heldOutput // output that arrived while the turn waited in pendingNext
	unclaimed    bool       // a steer fallback turn no open steer claims (logged)
}

// heldOutput is the output of the wake waiting in pendingNext, kept back until
// that wake's turn opens (holdForPendingNext). It is part of the checkpoint: the
// frames it holds are acknowledged and would not be delivered again.
type heldOutput struct {
	Updates      []json.RawMessage `json:"updates,omitempty"` // session/update params, in order
	Bytes        int               `json:"bytes,omitempty"`
	DroppedBytes int               `json:"dropped_bytes,omitempty"` // over the limits, not kept
	ToolIDs      map[string]bool   `json:"tool_ids,omitempty"`      // tools started in held output
}

func (h heldOutput) empty() bool { return len(h.Updates) == 0 && h.DroppedBytes == 0 }

func (h *heldOutput) clone() heldOutput {
	if h == nil {
		return heldOutput{}
	}
	return heldOutput{Updates: slices.Clone(h.Updates), Bytes: h.Bytes, DroppedBytes: h.DroppedBytes, ToolIDs: maps.Clone(h.ToolIDs)}
}

func (h heldOutput) cloneOrNil() *heldOutput {
	if h.empty() {
		return nil
	}
	c := h.clone()
	return &c
}

// Limits of heldOutput. Output past them is dropped, and the wake's turn opens
// with a notice saying how much: it never lands in the turn still running.
const (
	maxHeldForPendingNext      = 1024
	maxHeldForPendingNextBytes = 256 << 10
)

// holdForPendingNext keeps a session/update of the wake waiting in pendingNext
// until that wake's turn opens. Grok can run a wake while the user's prompt is
// still the active turn here (both entered its queue within milliseconds), and
// the wake's output carries the wake's promptId. Grok writes some tool updates
// without a promptId (recording 26): those of a tool started in held output are
// held with it. While the turn is owed, output without a promptId is held too
// (Agy, generic), so it is not ordered before the replay.
func (r *acpRunner) holdForPendingNext(env sessionUpdateEnvelope, kind string, params json.RawMessage) bool {
	promptID := extractEnvelopePromptID(env)
	var toolID string
	if kind == "tool_call" || kind == "tool_call_update" {
		var u struct {
			ToolCallID string `json:"toolCallId"`
		}
		_ = json.Unmarshal(env.Update, &u)
		toolID = u.ToolCallID
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.replayingHeld {
		// The updates being replayed (or newer output on readLoop once replay
		// has started): process them, do not put them back on the hold.
		return false
	}
	if ps := r.owedStartForActiveLocked(); ps != nil {
		// The turn is open, but its held output is still to be replayed on
		// readLoop: its newer output goes after it (round 12 L-1), including
		// unprompted chunks (Agy, generic) that cannot be matched by promptId.
		hold := promptID == "" || promptID == ps.nativeAnchor ||
			(kind == "tool_call_update" && toolID != "" && ps.held.ToolIDs[toolID])
		if hold {
			ps.held.add(kind, toolID, params)
			return true
		}
	}
	next := r.pendingNext
	if next == nil {
		return false
	}
	h := &r.heldForPendingNext
	switch {
	case promptID == "" && kind == "tool_call_update" && toolID != "" && h.ToolIDs[toolID]:
	case promptID == "" || promptID != next.PromptID:
		return false
	case r.inTurn && promptID == r.activeNativePromptID:
		return false
	}
	h.add(kind, toolID, params)
	return true
}

// add keeps one session/update, or counts it as dropped past the limits.
func (h *heldOutput) add(kind, toolID string, params json.RawMessage) {
	if len(h.Updates) >= maxHeldForPendingNext || h.Bytes+len(params) > maxHeldForPendingNextBytes {
		h.DroppedBytes += len(params)
		return
	}
	h.Updates = append(h.Updates, slices.Clone(params))
	h.Bytes += len(params)
	if kind == "tool_call" && toolID != "" {
		if h.ToolIDs == nil {
			h.ToolIDs = map[string]bool{}
		}
		h.ToolIDs[toolID] = true
	}
}

// owedStartForActiveLocked returns the start of the active turn when it was handed
// off to readLoop and its held output is not replayed yet (r.mu held).
// runOwedStarts copies owedStarts and nils the slice before replay; replayingPS
// keeps the turn visible so a local Interrupt settle sets preDone instead of
// opening a turn that never ends (held output landing after the slot is free).
func (r *acpRunner) owedStartForActiveLocked() *pendingStart {
	if !r.inTurn {
		return nil
	}
	if r.replayingPS != nil && r.replayingPS.turnID == r.activeTurnID {
		return r.replayingPS
	}
	for _, ps := range r.owedStarts {
		if ps.turnID == r.activeTurnID {
			return ps
		}
	}
	return nil
}

// startPendingTurn opens next now, or, when the slot was taken meanwhile (a turn
// or an in-flight user Send), keeps it as pendingNext so it opens when the slot
// frees up instead of being dropped.
func (r *acpRunner) startPendingTurn(next *pendingNextTurn) {
	if next == nil {
		return
	}
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	var ps *pendingStart
	if r.inTurn || r.pendingUserTurn != nil {
		r.deferNextLocked(next)
	} else {
		ps = r.beginPendingTurnLocked(next)
	}
	r.mu.Unlock()
	if ps != nil {
		r.emitPendingTurnStartLocked(ps)
	}
	r.emitMu.Unlock()
	if ps != nil {
		r.finishPendingTurnStart(ps, true)
	}
	r.emitSteerOutcomes(r.takeOwedSteerEvents())
}

// deferNextLocked keeps next as pendingNext (r.mu held), superseding a different
// wake already waiting there (the agent moved on to the newer prompt).
func (r *acpRunner) deferNextLocked(next *pendingNextTurn) {
	prev := r.pendingNext
	if prev != nil && prev.PromptID == next.PromptID {
		return
	}
	if prev != nil && prev.PromptID != "" {
		// Grok runs one prompt at a time: a newer one running means prev finished.
		// It never gets a turn here; late output tagged with it is a trailing chunk.
		delete(r.completedNativePrompts, prev.PromptID)
		r.recordRecentlySettledNativePromptLocked(prev.PromptID)
	}
	if prev != nil && prev.ClientMsgID != "" {
		// A claimed steer fallback superseded before its turn opened here: Grok ran
		// it, and its output is held for the newer turn. Report the steer taken.
		r.owedSteerEvents = append(r.owedSteerEvents, steerTaken(pendingInterjectSend{ClientMsgID: prev.ClientMsgID, Text: prev.Text}))
	}
	r.pendingNext = next
}

// takeOwedSteerEvents returns steer outcomes decided under r.mu by code that
// cannot emit there (deferNextLocked).
func (r *acpRunner) takeOwedSteerEvents() []runtime.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	evs := r.owedSteerEvents
	r.owedSteerEvents = nil
	return evs
}

// beginPendingTurnLocked makes next the active turn (r.mu held; the caller holds
// r.emitMu and keeps the slot from being observed free in between).
func (r *acpRunner) beginPendingTurnLocked(next *pendingNextTurn) *pendingStart {
	ps := &pendingStart{next: next, turnID: runtime.NewTurnID(), nativeAnchor: next.PromptID}
	// A fallback turn claimed its steer when it was seen running
	// (handleQueueChanged); one that did not runs as an agent turn, logged.
	r.activeSteer = nil
	if next.ClientMsgID != "" {
		r.activeSteer = &pendingInterjectSend{ClientMsgID: next.ClientMsgID, Text: next.Text}
	} else if isGrokSteerFallback(next.PromptID) {
		ps.unclaimed = true
	}
	r.inTurn = true
	r.turnExpectsRPC = false
	r.turnDoneCh = make(chan struct{})
	r.activeTurnID = ps.turnID
	r.activePromptText = next.Text
	r.activeNativePromptID = next.PromptID
	r.activePromptRPCID = 0
	r.pendingText = ""
	r.pendingThought = ""
	// Output held while the turn waited (a superseded wake's too: it never gets a
	// turn of its own, and the newer wake is what Grok ran next).
	ps.held = r.heldForPendingNext
	r.heldForPendingNext = heldOutput{}

	// The turn's terminal signal may have arrived before the previous turn settled
	// (X1/X7): settle it right after its TurnStarted.
	if next.PromptID != "" {
		if st, ok := r.completedNativePrompts[next.PromptID]; ok {
			delete(r.completedNativePrompts, next.PromptID)
			ps.preDone, ps.status = true, st
		}
	}
	return ps
}

// emitPendingTurnStartLocked emits the TurnStarted of an agent-initiated turn.
// Caller holds r.emitMu and not r.mu.
func (r *acpRunner) emitPendingTurnStartLocked(ps *pendingStart) {
	if r.eventsClosed {
		return
	}
	next := ps.next
	r.emitSteerStartedLocked(next.ClientMsgID, next.Text)
	tev := runtime.TurnStartedEvent{
		EventMeta: runtime.EventMeta{
			Seq:    r.eventSeq.Add(1),
			At:     r.host.Now(),
			TurnID: ps.turnID,
		},
		Trigger:        next.Trigger,
		AgentInitiated: true,
		TriggerTaskID:  next.TaskID,
		ClientMsgID:    next.ClientMsgID,
		Prompt:         next.Text,
		NativeAnchor:   ps.nativeAnchor,
	}
	select {
	case r.events <- tev:
	case <-r.stopCh:
	}
	if ps.unclaimed {
		r.emitUnclaimedFallbackLocked(ps.turnID, next)
	}
}

// finishPendingTurnStart arms the watchdog, replays the output held for the turn
// and settles it if its end already arrived. Callers hold no locks. Off readLoop
// (onLoop false) the replay and settle are left to readLoop (runOwedStarts):
// handleSessionUpdate is not safe beside readLoop's own frames. The caller has
// registered ps in owedStarts (oweStartLocked) under the r.mu that opened the turn,
// so no frame of readLoop sees the turn open without its replay owed.
func (r *acpRunner) finishPendingTurnStart(ps *pendingStart, onLoop bool) {
	r.resetWatchdog()
	if !onLoop {
		select {
		case r.loopWake <- struct{}{}:
		default:
		}
		return
	}
	r.replayAndSettle(ps)
}

// oweStartLocked leaves ps's replay and settle to readLoop (r.mu held, in the same
// critical section that opened ps's turn).
func (r *acpRunner) oweStartLocked(ps *pendingStart) {
	r.owedStarts = append(r.owedStarts, ps)
}

// runOwedStarts finishes, on readLoop, the turn starts handed off elsewhere.
// When already inside a stdout frame, the replay is part of that frame and
// the caller's finishFrame checkpoints it, so a crash after LastSeq advances
// cannot skip the owed turn's output.
func (r *acpRunner) runOwedStarts() {
	r.mu.Lock()
	owed := r.owedStarts
	r.owedStarts = nil
	seq := r.lastSeq
	inFrame := r.inFrame
	r.mu.Unlock()
	if len(owed) == 0 {
		return
	}
	if !inFrame {
		r.beginFrame()
	}
	for _, ps := range owed {
		r.replayAndSettle(ps)
	}
	if !inFrame {
		r.finishFrame(seq, nil, false)
	}
}

// replayAndSettle replays ps's held output and settles a turn already done.
func (r *acpRunner) replayAndSettle(ps *pendingStart) {
	// Mark the turn owed for the whole replay, including the test hook, so an
	// Interrupt that times out while emit is blocked still sees it.
	r.mu.Lock()
	r.replayingHeld = true
	r.replayingPS = ps
	r.mu.Unlock()
	if h := testHookReplayHeld.Load(); h != nil {
		(*h)()
	}
	// Held output belongs to this turn even when tagged with a superseded wake's
	// promptId, which is settled by now (deferNextLocked).
	for _, u := range ps.held.Updates {
		r.handleSessionUpdate(u, nil)
	}
	r.mu.Lock()
	r.replayingHeld = false
	r.replayingPS = nil
	r.mu.Unlock()
	if n := ps.held.DroppedBytes; n > 0 {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.NoticeEvent{
				EventMeta:  m,
				NoticeKind: "warning",
				IsError:    true,
				Text:       fmt.Sprintf("%d bytes of this turn's output were dropped: the agent ran it while the previous turn was still open, and it went past the hold limit", n),
			}
		})
	}
	if ps.preDone {
		r.settleTurn(ps.status, ps.usage, ps.apiErr)
	}
}

// openAgentInitiatedTurn opens a turn the agent started on its own. Its TurnID is
// random like every live TurnID; msgID (a Grok promptId) is its native anchor.
func (r *acpRunner) openAgentInitiatedTurn(trigger runtime.TurnTrigger, msgID, taskID, prompt string) {
	// Acquire emitMu before mu so mutating inTurn=true and emitting TurnStartedEvent
	// are atomic with respect to concurrent Send, settleTurn, and CheckpointEvent.
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	if r.inTurn || r.pendingUserTurn != nil {
		r.mu.Unlock()
		r.emitMu.Unlock()
		return
	}
	turnID := runtime.NewTurnID()
	var clientMsgID string
	unclaimed := false
	r.activeSteer = nil
	if isGrokSteerFallback(msgID) {
		claim := grokWakeTurn(msgID, prompt)
		unclaimed = !r.claimSteerFallbackLocked(claim)
		trigger, clientMsgID, prompt = claim.Trigger, claim.ClientMsgID, claim.Text
		if clientMsgID != "" {
			r.activeSteer = &pendingInterjectSend{ClientMsgID: clientMsgID, Text: prompt}
		} else if r.hasOpenSteersLocked() {
			// Output identifies the fallback before queue/changed supplies its text.
			// Only steers already written could have started this turn.
			if r.unclaimedSteerFallbacks == nil {
				r.unclaimedSteerFallbacks = make(map[string]int64)
			}
			r.unclaimedSteerFallbacks[msgID] = r.rpcIDSeq
		}
	}
	r.inTurn = true
	r.turnExpectsRPC = false
	r.turnDoneCh = make(chan struct{})
	r.activeTurnID = turnID
	r.activePromptText = prompt
	r.activeNativePromptID = msgID
	r.activePromptRPCID = 0
	r.pendingText = ""
	r.pendingThought = ""
	r.mu.Unlock()

	if !r.eventsClosed {
		r.emitSteerStartedLocked(clientMsgID, prompt)
		seq := r.eventSeq.Add(1)
		ev := runtime.TurnStartedEvent{
			EventMeta: runtime.EventMeta{
				Seq:    seq,
				At:     r.host.Now(),
				TurnID: turnID,
			},
			Trigger:        trigger,
			AgentInitiated: true,
			TriggerTaskID:  taskID,
			ClientMsgID:    clientMsgID,
			Prompt:         prompt,
			NativeAnchor:   msgID,
		}
		select {
		case r.events <- ev:
		case <-r.stopCh:
		}
		if unclaimed {
			r.emitUnclaimedFallbackLocked(turnID, &pendingNextTurn{PromptID: msgID, Text: prompt})
		}
	}
	r.emitMu.Unlock()
	r.resetWatchdog()
}

func (r *acpRunner) readLoop(startupFrames []rpcMessage, isLoadReplay bool, startupTargetSeq uint64, reemitIxs []pendingInteraction, emitInitialCheckpoint bool) {
	defer func() {
		r.mu.Lock()
		r.closed = true
		r.stopWatchdogLocked()
		if !r.stopClosed {
			r.stopClosed = true
			close(r.stopCh)
		}
		r.mu.Unlock()

		r.wg.Wait()
		r.failAllWaiters()

		r.emitMu.Lock()
		r.eventsClosed = true
		close(r.events)
		r.emitMu.Unlock()
	}()

	// Re-emit still-pending interactions after Attach with the same deterministic ID.
	for _, ix := range reemitIxs {
		opened := ix.Opened
		sessID := ix.SessionID
		r.emitForSession(sessID, func(m runtime.EventMeta) runtime.Event {
			opened.EventMeta = m
			return opened
		})
	}
	if r.startPendingNextOnAttach {
		r.startOrphanedPendingNext()
	}

	// Process any notifications buffered during initialize / session setup.
	if len(startupFrames) > 0 {
		if isLoadReplay {
			r.processLoadReplayFrames(startupFrames)
		} else {
			for _, msg := range startupFrames {
				r.dispatchMessage(msg, nil)
			}
		}
	}

	r.mu.Lock()
	lineBuf := append([]byte(nil), r.lineBuf...)
	r.mu.Unlock()

	processLines := func() {
		for {
			idx := bytes.IndexByte(lineBuf, '\n')
			if idx < 0 {
				return
			}
			line := bytes.TrimSpace(lineBuf[:idx])
			lineBuf = lineBuf[idx+1:]
			if len(line) == 0 {
				continue
			}
			var msg rpcMessage
			if err := json.Unmarshal(line, &msg); err != nil {
				cp := append([]byte(nil), line...)
				r.emit(func(m runtime.EventMeta) runtime.Event {
					return runtime.NewRawEvent(m, "acp:unparsed", "malformed JSON frame", cp)
				})
				continue
			}
			r.dispatchMessage(msg, line)
		}
	}
	if len(lineBuf) > 0 {
		processLines()
	}

	// Emit startup CheckpointEvent covering handshake & startupFrames AFTER they have
	// been fully emitted onto r.events, atomically advancing LastSeq and clearing inFrame.
	if emitInitialCheckpoint {
		r.finishFrame(startupTargetSeq, lineBuf, true)
	} else if len(lineBuf) > 0 {
		r.mu.Lock()
		r.lineBuf = append([]byte(nil), lineBuf...)
		r.mu.Unlock()
	}

	sawExit := false
	frames := r.tr.Frames()
	for {
		// Turn starts handed off outside readLoop replay their held output here,
		// in order, before any newer frame (finishPendingTurnStart).
		r.runOwedStarts()
		if h := testHookLoopTop.Load(); h != nil {
			(*h)()
		}
		var f runtime.Frame
		var ok bool
		select {
		case f, ok = <-frames:
		case <-r.loopWake:
			continue
		}
		// A start handed off while this frame was on its way (or before Frames
		// closed) goes first; the frame's own output for it is held for it anyway
		// (owedStartForActiveLocked).
		r.runOwedStarts()
		if !ok {
			break
		}
		r.mu.Lock()
		if f.Seq <= r.lastSeq {
			r.mu.Unlock()
			continue
		}
		inTurn := r.inTurn
		r.mu.Unlock()

		switch f.Stream {
		case runtime.StreamExit:
			sawExit = true
			var ep runtime.ExitPayload
			_ = json.Unmarshal(f.Data, &ep)
			// Mark in-frame before handleExit so concurrent goroutines cannot emit an
			// out-of-frame checkpoint capturing half-settled exit state (rev4 #11).
			r.beginFrame()
			r.handleExit(ep, f.Seq)
			return

		case runtime.StreamStderr:
			// Stderr is diagnostic only; never surface as visible RawEvent.
			r.finishFrame(f.Seq, nil, false)

		case runtime.StreamStdout:
			if inTurn {
				r.resetWatchdog()
			}
			r.beginFrame()
			lineBuf = append(lineBuf, f.Data...)
			processLines()
			// Interrupt (or another hand-off) may have owed a start while this
			// frame was decoded. Replay it before LastSeq advances.
			r.runOwedStarts()
			r.finishFrame(f.Seq, lineBuf, true)
		}
	}

	// Transport.Frames() closed WITHOUT StreamExit (e.g. daemon shutdown called Detach
	// or holder socket dropped): emit ONLY SessionClosedEvent{Reason: CloseDetached}
	// with NO synthetic turn/tool/interaction failure settlement.
	if !sawExit {
		r.handleDetach()
	}
}

// finishFrame advances LastSeq, persists any incomplete line buffer, clears inFrame,
// captures an immutable frame-boundary RunnerState snapshot under emitMu -> mu, and
// emits CheckpointEvent strictly AFTER all events produced by the frame (M5, H4).
// Never calls tr.Ack.
func (r *acpRunner) finishFrame(seq uint64, lineBuf []byte, updateLineBuf bool) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.lockMuNoOwedStartLocked("finishFrame")
	if updateLineBuf {
		r.lineBuf = append([]byte(nil), lineBuf...)
	}
	if seq > r.lastSeq {
		r.lastSeq = seq
	}
	r.inFrame = false
	var evSeq uint64
	if !r.eventsClosed {
		evSeq = r.eventSeq.Add(1)
	} else {
		evSeq = r.eventSeq.Load()
	}
	st := r.snapshotStateLocked(evSeq)
	r.committedState = st
	r.mu.Unlock()

	if r.eventsClosed {
		return
	}
	ev := runtime.CheckpointEvent{
		EventMeta: runtime.EventMeta{
			Seq:    evSeq,
			At:     r.host.Now(),
			TurnID: st.ActiveTurnID,
		},
		State: st,
	}
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

// processLoadReplayFrames handles frames buffered during session/load resume.
// Replayed conversation content (chunks, tool calls, anything flagged
// _meta.isReplay) is history: it belongs to ReadHistory, so it is not
// re-emitted. Everything else is live
// session state the agent sent while loading (commands, usage, config, Grok
// background_tasks / model_changed, ...) and is dispatched as usual; agent
// requests are answered as usual. (Open drops replay content as it arrives, so
// normally none is left here.)
func (r *acpRunner) processLoadReplayFrames(frames []rpcMessage) {
	for _, msg := range frames {
		if isReplayTranscriptFrame(msg, r.flavor.ReplayMarksFrames()) {
			continue
		}
		r.dispatchMessage(msg, nil)
	}
}

func (r *acpRunner) dispatchMessage(msg rpcMessage, rawLine []byte) {
	hasID := msg.hasID()
	hasMethod := msg.Method != ""

	switch {
	case hasID && !hasMethod:
		r.handleRPCResponse(msg)
	case hasID && hasMethod:
		r.handleIncomingRequest(msg, rawLine)
	case !hasID && hasMethod:
		r.handleIncomingNotification(msg, rawLine)
	}
}

func (r *acpRunner) handleRPCResponse(msg rpcMessage) {
	idKey := msg.idKey()
	var numID int64
	_, _ = fmt.Sscanf(idKey, "%d", &numID)

	r.mu.Lock()
	ch, hasWaiter := r.rpcWaiters[idKey]
	if hasWaiter {
		delete(r.rpcWaiters, idKey)
		r.mu.Unlock()
		ch <- msg
		return
	}

	// The reply to a Send whose Write has not returned yet proves the prompt reached
	// the agent: commit the turn (TurnStarted) before settling it below.
	if p := r.pendingUserTurn; p != nil && p.rpcID == numID {
		r.mu.Unlock()
		r.commitPendingUserTurn(p)
		r.mu.Lock()
	}

	if r.ignoredRPCIDs[numID] {
		delete(r.ignoredRPCIDs, numID)
		// The answer to a steer (see pendingInterjectSend): an error hands it back
		// as refused, a success means Grok accepted it.
		var errMsg *string
		if msg.Error != nil {
			errMsg = &msg.Error.Message
		}
		outcomes := r.steerAnsweredLocked(numID, errMsg)
		r.mu.Unlock()
		r.emitSteerOutcomes(outcomes)
		r.emitIdleIfSteersSettled()
		if msg.Error != nil {
			errMsg := msg.Error.Message
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NoticeEvent{
					EventMeta:  m,
					NoticeKind: "api_error",
					IsError:    true,
					Text:       errMsg,
					APIError:   &runtime.APIError{Kind: "request", Message: errMsg},
				}
			})
		}
		return
	}

	if r.supersededRPCIDs[numID] {
		delete(r.supersededRPCIDs, numID)
		r.mu.Unlock()
		if msg.Error != nil {
			errMsg := msg.Error.Message
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NoticeEvent{
					EventMeta:  m,
					NoticeKind: "api_error",
					IsError:    true,
					Text:       errMsg,
					APIError:   &runtime.APIError{Kind: classifyAPIErrorKind(msg.Error), Message: errMsg},
				}
			})
		}
		return
	}

	// Check if this is a pending Agy steer prompt response (NOT the active prompt ID).
	steerIdx := slices.Index(r.steerPromptRPCIDs, numID)
	if steerIdx >= 0 && numID != r.activePromptRPCID {
		r.steerPromptRPCIDs = slices.Delete(r.steerPromptRPCIDs, steerIdx, steerIdx+1)
		r.mu.Unlock()
		// A failed steer request MUST NOT fail the still-running main turn.
		if msg.Error != nil {
			errMsg := msg.Error.Message
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NoticeEvent{
					EventMeta:  m,
					NoticeKind: "api_error",
					IsError:    true,
					Text:       errMsg,
					APIError:   &runtime.APIError{Kind: classifyAPIErrorKind(msg.Error), Message: errMsg},
				}
			})
		}
		return
	}

	// Active prompt response: on Agy, issuing a steer prompt causes Agy to immediately
	// reply end_turn to the superseded primary prompt while execution continues under
	// the latest steer prompt ID. Transfer ownership instead of settling prematurely.
	if numID == r.activePromptRPCID && r.activePromptRPCID != 0 && len(r.steerPromptRPCIDs) > 0 {
		latest := r.steerPromptRPCIDs[len(r.steerPromptRPCIDs)-1]
		for _, earlier := range r.steerPromptRPCIDs[:len(r.steerPromptRPCIDs)-1] {
			r.supersededRPCIDs[earlier] = true
		}
		r.steerPromptRPCIDs = nil
		r.activePromptRPCID = latest
		r.mu.Unlock()
		// Surface primary prompt errors as a visible notice instead of swallowing them (L6).
		if msg.Error != nil {
			errMsg := msg.Error.Message
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NoticeEvent{
					EventMeta:  m,
					NoticeKind: "api_error",
					IsError:    true,
					Text:       errMsg,
					APIError:   &runtime.APIError{Kind: classifyAPIErrorKind(msg.Error), Message: errMsg},
				}
			})
		}
		return
	}

	// ONLY the active prompt's exact RPC id may settle the running turn (H2b).
	isActive := numID == r.activePromptRPCID && r.activePromptRPCID != 0
	r.mu.Unlock()

	if isActive {
		if msg.Error != nil {
			apiErr := &runtime.APIError{Kind: classifyAPIErrorKind(msg.Error), Message: msg.Error.Message}
			r.settleTurn(runtime.TurnFailed, nil, apiErr)
			return
		}
		var pr promptResult
		_ = json.Unmarshal(msg.Result, &pr)
		usage := r.flavor.ExtractPromptUsage(r, pr)
		r.settleTurn(mapStopReason(pr.StopReason), usage, unfinishedPromptError(pr.StopReason))
		return
	}

	// Unrecognized RPC replies (e.g. late errors from timed-out Reconfigure or
	// pre-Attach control RPCs) must NEVER settle an active turn; surface errors as notices.
	if msg.Error != nil {
		errMsg := msg.Error.Message
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.NoticeEvent{
				EventMeta:  m,
				NoticeKind: "api_error",
				IsError:    true,
				Text:       errMsg,
				APIError:   &runtime.APIError{Kind: classifyAPIErrorKind(msg.Error), Message: errMsg},
			}
		})
	}
}

func (r *acpRunner) handleIncomingRequest(msg rpcMessage, rawLine []byte) {
	// Flush any buffered idle wake text before emitting a permission/form/question card
	// so the agent's explanatory text always precedes the card (rev5 #9 / R13).
	r.flushIdleOutput()
	// A main-session agent request (permission, question, form, ...) while a user
	// Send is in flight means the agent is working on that prompt.
	var target struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(msg.Params, &target)
	if target.SessionID == "" || target.SessionID == r.ref.NativeID {
		r.commitPendingForAgentOutput("")
	}
	if r.flavor.HandleExtRequest(r, msg.ID, msg.Method, msg.Params) {
		return
	}

	switch msg.Method {
	case "session/request_permission":
		var p requestPermissionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			cp := append([]byte(nil), rawLine...)
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NewRawEvent(m, "acp:session/request_permission", "invalid payload", cp)
			})
			return
		}
		nativeKey := p.ToolCall.ToolCallID
		if nativeKey == "" {
			nativeKey = "perm:rpc:" + msg.idKey()
		} else {
			nativeKey = "perm:" + nativeKey
		}
		ixID := runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey)
		opts := make([]runtime.PermissionOption, len(p.Options))
		optIDs := make([]string, len(p.Options))
		for i, o := range p.Options {
			scopeNote := ""
			destructive := false
			if o.Meta != nil {
				if w, ok := o.Meta["agy.security.warning"].(map[string]any); ok {
					if m, ok := w["message"].(string); ok {
						scopeNote = m
					}
					destructive = true
				}
			}
			opts[i] = runtime.PermissionOption{
				ID:          o.OptionID,
				Label:       o.Name,
				Kind:        mapPermissionOptionKind(o.Kind),
				ScopeNote:   scopeNote,
				Destructive: destructive,
			}
			optIDs[i] = o.OptionID
		}
		toolName := p.ToolCall.toolName()
		toolKind := p.ToolCall.toolKind()
		inputStr := string(p.ToolCall.input())
		summary := p.ToolCall.subject().summary(mapToolKind(toolKind, toolName))
		reason := p.ToolCall.Title
		if strings.TrimSpace(reason) == strings.TrimSpace(summary) {
			reason = ""
		}
		// Judged on the whole input: the card keeps only its start.
		verdict := danger.Check(toolName, toolKind, inputStr, p.ToolCall.Title)
		opened := runtime.InteractionOpenedEvent{
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCall.ToolCallID,
			Kind:            runtime.InteractionPermission,
			Title:           p.ToolCall.Title,
			Permission: &runtime.PermissionReq{
				ToolName:           toolName,
				ToolKind:           toolKind,
				Summary:            summary,
				Reason:             reason,
				Input:              boundString(inputStr, maxToolOutputBytes),
				Options:            opts,
				AllowRejectMessage: false,
				Destructive:        verdict.Destructive,
				DestructiveReason:  verdict.Line(),
			},
		}
		if r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(msg.ID)),
			Kind:      runtime.InteractionPermission,
			ToolUseID: p.ToolCall.ToolCallID,
			NativeKey: nativeKey,
			SessionID: p.SessionID,
			OptionIDs: optIDs,
			Opened:    opened,
		}) {
			r.emitForSession(p.SessionID, func(m runtime.EventMeta) runtime.Event {
				ev := opened
				ev.EventMeta = m
				return ev
			})
		}

	case "elicitation/create", "session/elicitation", "_session/elicitation":
		var p elicitationCreateParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			cp := append([]byte(nil), rawLine...)
			rawType := "acp:" + msg.Method
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NewRawEvent(m, rawType, "invalid elicitation payload", cp)
			})
			return
		}
		nativeKey := p.ToolCallID
		if nativeKey == "" {
			nativeKey = "form:rpc:" + msg.idKey()
		} else {
			nativeKey = "form:" + nativeKey
		}
		ixID := runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey)
		title := p.Message
		if title == "" {
			title = "Form input required"
		}
		opened := runtime.InteractionOpenedEvent{
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCallID,
			Kind:            runtime.InteractionForm,
			Title:           title,
			Form: &runtime.FormReq{
				Title:           title,
				Message:         p.Message,
				RequestedSchema: p.RequestedSchema,
			},
		}
		if r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(msg.ID)),
			Kind:      runtime.InteractionForm,
			ToolUseID: p.ToolCallID,
			NativeKey: nativeKey,
			SessionID: p.SessionID,
			Opened:    opened,
		}) {
			r.emitForSession(p.SessionID, func(m runtime.EventMeta) runtime.Event {
				ev := opened
				ev.EventMeta = m
				return ev
			})
		}

	default:
		// Reply -32601 to any unsupported client request (e.g. fs/*, terminal/*) and emit RawEvent.
		if raw, err := marshalResponse(msg.ID, nil, &rpcError{Code: -32601, Message: "client does not implement " + msg.Method}); err == nil {
			_ = r.tr.Write(context.Background(), raw)
		}
		cp := append([]byte(nil), rawLine...)
		rawType := "acp:" + msg.Method
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.NewRawEvent(m, rawType, "unhandled client request", cp)
		})
	}
}

func (r *acpRunner) handleIncomingNotification(msg rpcMessage, rawLine []byte) {
	if msg.Method == "session/update" {
		r.handleSessionUpdate(msg.Params, rawLine)
		return
	}
	if r.flavor.HandleExtNotification(r, msg.Method, msg.Params) {
		return
	}
	rawType := "acp:" + msg.Method
	if r.flavor.IsKnownNoise(rawType) {
		return
	}
	payload := rawLine
	if len(payload) == 0 {
		payload = msg.Params
	}
	cp := append([]byte(nil), payload...)
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.NewRawEvent(m, rawType, rawSummary(msg.Method, "notification"), cp)
	})
}

func (r *acpRunner) handleSessionUpdate(params json.RawMessage, rawLine []byte) {
	var env sessionUpdateEnvelope
	if err := json.Unmarshal(params, &env); err != nil {
		cp := append([]byte(nil), rawLine...)
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.NewRawEvent(m, "acp:session/update", "invalid envelope", cp)
		})
		return
	}
	var hdr sessionUpdateHeader
	if err := json.Unmarshal(env.Update, &hdr); err != nil || hdr.SessionUpdate == "" {
		cp := append([]byte(nil), env.Update...)
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.NewRawEvent(m, "acp:session/update", "missing sessionUpdate", cp)
		})
		return
	}

	isChild := env.SessionID != "" && env.SessionID != r.ref.NativeID
	if !isChild && r.holdForPendingNext(env, hdr.SessionUpdate, params) {
		return
	}

	switch hdr.SessionUpdate {
	case "agent_thought_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) != nil || u.Content.Text == "" {
			return
		}
		if !isChild {
			if r.idleWithoutWakeSignal() {
				// Coalesce idle thinking into ThinkingEvent (NOT visible NoticeEvent),
				// flushed on the next non-thought update (rev4 #4).
				r.flushIdleText()
				r.mu.Lock()
				r.idlePendingThought += u.Content.Text
				r.mu.Unlock()
				return
			}
			pid := extractEnvelopePromptID(env)
			if r.shouldIgnoreTrailingChunk(pid) {
				return
			}
			r.ensureTurnForAgentOutput(pid)
			r.noteSteersRead()
			r.mu.Lock()
			r.pendingThought += u.Content.Text
			r.mu.Unlock()
		} else {
			r.mu.Lock()
			r.childPendingThought[env.SessionID] += u.Content.Text
			r.mu.Unlock()
		}
		r.emitForSession(env.SessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.ThinkingDeltaEvent{
				EventMeta: m,
				Delta:     u.Content.Text,
			}
		})

	case "agent_message_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) != nil || u.Content.Text == "" {
			return
		}
		if !isChild {
			if r.idleWithoutWakeSignal() {
				// Flavors without an out-of-band turn-end signal (e.g. Agy 1.5.16
				// cron/daemon wakes) coalesce idle text verbatim (preserving whitespace
				// and markdown fences) and emit one NoticeEvent{NoticeKind:"wakeup"} on
				// the next non-chunk update without opening an unclosable turn (rev4 #4).
				r.flushIdleThought()
				r.mu.Lock()
				r.idlePendingText += u.Content.Text
				r.mu.Unlock()
				return
			}
			pid := extractEnvelopePromptID(env)
			if r.shouldIgnoreTrailingChunk(pid) {
				return
			}
			r.ensureTurnForAgentOutput(pid)
			r.noteSteersRead()
			r.flushThinking("")
			r.mu.Lock()
			r.pendingText += u.Content.Text
			r.mu.Unlock()
		} else {
			r.flushThinking(env.SessionID)
			r.mu.Lock()
			r.childPendingText[env.SessionID] += u.Content.Text
			r.mu.Unlock()
		}
		r.emitForSession(env.SessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.TextDeltaEvent{
				EventMeta: m,
				Delta:     u.Content.Text,
			}
		})

	case "user_message_chunk":
		if !isChild {
			r.flushIdleOutput()
		}
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
			txt := boundString(u.Content.Text, maxTextBytes)
			r.emitForSession(env.SessionID, func(m runtime.EventMeta) runtime.Event {
				return runtime.MessageEvent{
					EventMeta: m,
					Role:      runtime.RoleUser,
					Text:      txt,
				}
			})
		}

	case "tool_call":
		var u toolCallPayload
		if json.Unmarshal(env.Update, &u) != nil {
			return
		}
		if !isChild {
			if r.idleWithoutWakeSignal() {
				// Flush any buffered idle wake text/thinking, then emit normal
				// ToolStartedEvent with empty TurnID so file diffs and tool metadata
				// are preserved without opening an unclosable turn (rev4 #4).
				r.flushIdleOutput()
				r.handleToolCallStart(env.SessionID, u)
				return
			}
			pid := extractEnvelopePromptID(env)
			if r.shouldIgnoreTrailingChunk(pid) {
				return
			}
			r.ensureTurnForAgentOutput(pid)
			r.noteSteersRead()
			r.flushThinking("")
			r.flushText("")
		} else {
			r.flushThinking(env.SessionID)
			r.flushText(env.SessionID)
		}
		r.handleToolCallStart(env.SessionID, u)

	case "tool_call_update":
		if !isChild {
			if r.shouldIgnoreTrailingChunk(extractEnvelopePromptID(env)) {
				return
			}
			r.flushIdleOutput()
		}
		var u toolCallPayload
		if json.Unmarshal(env.Update, &u) != nil {
			return
		}
		if !isChild && !r.toolKnown(u.ToolCallID) {
			// A tool this runner has not seen is new agent output.
			r.commitPendingForAgentOutput(extractEnvelopePromptID(env))
		}
		r.handleToolCallUpdate(env.SessionID, u)

	case "available_commands_update":
		if !isChild {
			r.flushIdleOutput()
		}
		var u availableCommandsUpdate
		if json.Unmarshal(env.Update, &u) == nil {
			cmds := make([]runtime.Command, 0, len(u.AvailableCommands))
			for _, c := range u.AvailableCommands {
				kind := "builtin"
				if c.Meta != nil {
					if scope, ok := c.Meta["scope"].(string); ok && scope != "" {
						kind = "skill"
					}
				}
				cmds = append(cmds, runtime.Command{
					Name:        strings.TrimPrefix(c.Name, "/"),
					Description: c.Description,
					Kind:        kind,
				})
			}
			r.mu.Lock()
			r.commands = cmds
			r.mu.Unlock()
			r.persistCatalog()
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.CommandsUpdatedEvent{
					EventMeta: m,
					Commands:  cmds,
				}
			})
		}

	case "usage_update":
		if !isChild {
			r.flushIdleOutput()
		}
		// Report context occupancy only; NEVER guess turn end from usage_update (Rule 2).
		var u usageUpdate
		if json.Unmarshal(env.Update, &u) == nil {
			r.mu.Lock()
			r.contextTokens = u.Used
			if u.Size > 0 {
				r.contextWindow = u.Size
			}
			r.mu.Unlock()
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.SessionMetaEvent{
					EventMeta:     m,
					ContextTokens: u.Used,
					ContextWindow: u.Size,
				}
			})
		}

	case "session_info_update":
		if !isChild {
			r.flushIdleOutput()
		}
		var u sessionInfoUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.Title != "" {
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.SessionMetaEvent{
					EventMeta: m,
					Title:     u.Title,
				}
			})
		}

	case "current_mode_update":
		if !isChild {
			r.flushIdleOutput()
		}
		var u currentModeUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.CurrentModeID != "" {
			r.mu.Lock()
			r.currentMode = u.CurrentModeID
			r.mu.Unlock()
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.SessionMetaEvent{
					EventMeta:      m,
					PermissionMode: u.CurrentModeID,
				}
			})
		}

	case "config_option_update":
		if !isChild {
			r.flushIdleOutput()
		}
		var u configOptionUpdate
		if json.Unmarshal(env.Update, &u) == nil && len(u.ConfigOptions) > 0 {
			r.applyConfigOptions(u.ConfigOptions)
			r.persistCatalog()
			r.emitCurrentMeta(false)
		}

	case "plan":
		if !isChild {
			r.flushIdleOutput()
		}
		var u planUpdate
		if json.Unmarshal(env.Update, &u) == nil {
			items := make([]runtime.TodoItem, len(u.Entries))
			for i, e := range u.Entries {
				items[i] = runtime.TodoItem{
					ID:     fmt.Sprintf("plan-%d", i+1),
					Text:   e.Content,
					Status: mapTodoStatus(e.Status),
				}
			}
			r.emitForSession(env.SessionID, func(m runtime.EventMeta) runtime.Event {
				return runtime.TodoUpdatedEvent{
					EventMeta: m,
					Items:     items,
				}
			})
		}

	default:
		if !isChild {
			r.flushIdleOutput()
		}
		rawType := "acp:session/update/" + hdr.SessionUpdate
		if r.flavor.IsKnownNoise(rawType) {
			return
		}
		cp := append([]byte(nil), env.Update...)
		r.emitForSession(env.SessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.NewRawEvent(m, rawType, rawSummary(hdr.SessionUpdate, "session/update"), cp)
		})
	}
}

func (r *acpRunner) applyConfigOptions(opts []configOption) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.configOptions = append([]configOption(nil), opts...)
	for _, opt := range opts {
		switch opt.Category {
		case "model":
			r.currentModel = opt.CurrentValue
		case "thought_level":
			r.currentEffort = opt.CurrentValue
		case "mode":
			r.currentMode = opt.CurrentValue
		}
	}
	r.refreshAgyConfigModelsLocked()
}

func (r *acpRunner) refreshAgyConfigModelsLocked() {
	if r.flavor.Kind() != runtime.KindAgy {
		return
	}
	for _, cfg := range r.configOptions {
		if cfg.Category != "model" || len(cfg.Options) == 0 {
			continue
		}
		models := make([]runtime.Model, 0, len(cfg.Options))
		for _, option := range cfg.Options {
			if option.Value != "" {
				models = append(models, runtime.Model{
					ID:            option.Value,
					Label:         firstToolValue(option.Name, option.Value),
					Description:   option.Description,
					SupportsImage: r.caps.Images,
				})
			}
		}
		if len(models) > 0 {
			r.models = models
		}
		return
	}
}

func (r *acpRunner) idleWithoutWakeSignal() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inTurn || r.caps.ScheduledWake {
		return false
	}
	// A user Send whose Write is in flight is not a turn yet: output that may be an
	// idle wake's is handled as one (see outputMayAnswerPendingLocked).
	p := r.pendingUserTurn
	return p == nil || !r.outputMayAnswerPendingLocked(p, "")
}

// mayWakeOnItsOwnLocked reports whether the agent can produce output with no
// prompt of ours running: a tracked schedule, a daemon command, or a running
// background task (r.mu held).
func (r *acpRunner) mayWakeOnItsOwnLocked() bool {
	if len(r.schedules) > 0 || r.hasUntrackedBg {
		return true
	}
	for _, t := range r.bgTasks {
		if t.State == "running" {
			return true
		}
	}
	return false
}

// shouldIgnoreTrailingChunk filters late chunks / tool updates belonging to a promptId
// that was already settled (whether we are currently idle OR already in a newer turn,
// rev5 #5 / R9, R10).
func (r *acpRunner) shouldIgnoreTrailingChunk(promptID string) bool {
	if promptID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.replayingHeld {
		return false
	}
	if r.inTurn && promptID == r.activeNativePromptID {
		return false
	}
	return r.isRecentlySettledNativePromptLocked(promptID)
}

func (r *acpRunner) toolKnown(toolCallID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, open := r.openTools[toolCallID]
	return open || r.closedTools[toolCallID]
}

func (r *acpRunner) ensureTurnForAgentOutput(promptID string) {
	r.commitPendingForAgentOutput(promptID)
	r.mu.Lock()
	inTurn := r.inTurn
	r.mu.Unlock()
	if !inTurn {
		r.openAgentInitiatedTurn(runtime.TriggerContinuation, promptID, "", "")
	}
}

func (r *acpRunner) handleToolCallStart(sessionID string, u toolCallPayload) {
	if u.ToolCallID == "" {
		return
	}
	if u.Status == "completed" || u.Status == "failed" {
		// Some ACP agents report a finished call in a single tool_call frame.
		r.handleToolCallUpdate(sessionID, u)
		return
	}
	subject := u.subject()
	fp, added, removed, diff := extractDiff(u.Content)
	subject.path = firstToolValue(fp, subject.path)
	st := newOpenTool(u).withUpdate(u, subject, diff, added, removed, r.editPaths)
	st.SessionID = sessionID
	r.mu.Lock()
	if r.inTurn {
		st.TurnID = r.activeTurnID
	}
	delete(r.closedTools, u.ToolCallID)
	r.openTools[u.ToolCallID] = st
	if st.ToolKind == runtime.ToolAgent {
		r.lastSubagentToolID = u.ToolCallID
	}
	r.mu.Unlock()

	r.emitForSession(sessionID, func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolStartedEvent{
			EventMeta:    m,
			ToolUseID:    u.ToolCallID,
			ToolName:     st.ToolName,
			ToolKind:     st.ToolKind,
			Summary:      st.Summary,
			InputJSON:    boundString(string(u.input()), maxToolOutputBytes),
			FilePath:     st.FilePath,
			LinesAdded:   added,
			LinesRemoved: removed,
			Diff:         st.Diff,
		}
	})

	r.observeScheduleTool(sessionID, u)
	// Allow flavor hook (e.g. Agy update_steps / daemon command detection).
	r.flavor.HandleToolUpdate(r, sessionID, u)
}

func (r *acpRunner) handleToolCallUpdate(sessionID string, u toolCallPayload) {
	if u.ToolCallID == "" {
		return
	}
	// A schedule's status keeps changing after its tool closed with the turn that
	// created it (Agy marks it completed when the last run starts).
	r.observeScheduleTool(sessionID, u)

	// Never re-open a tool that already completed (e.g. Grok's late background-command
	// tool_call_update carrying final output without a status field). Route trailing
	// output to the matching BackgroundTask if present, otherwise ignore.
	r.mu.Lock()
	_, currentlyOpen := r.openTools[u.ToolCallID]
	alreadyClosed := !currentlyOpen && r.closedTools[u.ToolCallID]
	var matchingTask *runtime.BackgroundTask
	if alreadyClosed {
		for _, bt := range r.bgTasks {
			if bt.ToolUseID == u.ToolCallID {
				cp := bt
				matchingTask = &cp
				break
			}
		}
	}
	r.mu.Unlock()
	if alreadyClosed {
		if matchingTask != nil {
			if out, _ := extractToolOutput(u); out != "" {
				matchingTask.Summary = boundString(out, maxToolOutputBytes)
				r.upsertBackgroundTask(*matchingTask, false)
			}
		}
		return
	}

	subject := u.subject()
	fp, added, removed, diff := extractDiff(u.Content)
	subject.path = firstToolValue(fp, subject.path)
	// A flavor may handle streaming output. The same frame can also
	// amend the call's metadata.
	if r.flavor.HandleToolUpdate(r, sessionID, u) && u.toolKind() == "" && subject == (toolCallSubject{}) && diff == "" {
		return
	}

	r.mu.Lock()
	prev, exists := r.openTools[u.ToolCallID]
	if !exists {
		prev = newOpenTool(u)
		prev.SessionID = sessionID
		if r.inTurn {
			prev.TurnID = r.activeTurnID
		}
	}
	before := prev
	prev = prev.withUpdate(u, subject, diff, added, removed, r.editPaths)
	r.openTools[u.ToolCallID] = prev
	r.mu.Unlock()

	if !exists {
		r.emitWithTurnID(prev.TurnID, sessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolStartedEvent{
				EventMeta:    m,
				ToolUseID:    prev.ToolUseID,
				ToolName:     prev.ToolName,
				ToolKind:     prev.ToolKind,
				Summary:      prev.Summary,
				InputJSON:    boundString(string(u.input()), maxToolOutputBytes),
				FilePath:     prev.FilePath,
				LinesAdded:   prev.Added,
				LinesRemoved: prev.Removed,
				Diff:         prev.Diff,
			}
		})
	} else if prev != before {
		r.emitWithTurnID(prev.TurnID, sessionID, func(m runtime.EventMeta) runtime.Event {
			return prev.updateEvent(m)
		})
	}

	switch u.Status {
	case "completed", "failed":
		r.mu.Lock()
		delete(r.openTools, u.ToolCallID)
		delete(r.toolOutSeen, u.ToolCallID)
		r.markToolClosedLocked(u.ToolCallID)
		r.mu.Unlock()

		// If this tool was a subagent tool, flush any trailing child messages first.
		if prev.ToolKind == runtime.ToolAgent {
			r.flushSubagentMessages(u.ToolCallID)
		}

		out, exitCode := extractToolOutput(u)
		bgTaskID := extractStartedBackgroundTaskID(u.RawOutput)
		isErr := u.Status == "failed" || (exitCode != nil && *exitCode != 0)
		// Attribute completion to the tool's own recorded TurnID (e.g. "" for idle tools)
		// rather than whichever user turn happens to be active now (rev5 #8 / R7).
		r.emitWithTurnID(prev.TurnID, sessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolCompletedEvent{
				EventMeta:               m,
				ToolUseID:               u.ToolCallID,
				Output:                  boundString(out, maxToolOutputBytes),
				IsError:                 isErr,
				ExitCode:                exitCode,
				FilePath:                prev.FilePath,
				LinesAdded:              prev.Added,
				LinesRemoved:            prev.Removed,
				Diff:                    prev.Diff,
				StartedBackgroundTaskID: bgTaskID,
			}
		})

	}
}

func extractStartedBackgroundTaskID(rawOutput json.RawMessage) string {
	if len(rawOutput) == 0 {
		return ""
	}
	var ro struct {
		Type   string `json:"type"`
		TaskID string `json:"task_id"`
	}
	if json.Unmarshal(rawOutput, &ro) == nil && ro.Type == "BackgroundTaskStarted" {
		return ro.TaskID
	}
	return ""
}

func (r *acpRunner) flushSubagentMessages(parentToolID string) {
	r.mu.Lock()
	var childIDs []string
	for cid, ptid := range r.childToParentTool {
		if ptid == parentToolID {
			childIDs = append(childIDs, cid)
		}
	}
	r.mu.Unlock()
	slices.Sort(childIDs)
	for _, cid := range childIDs {
		r.flushThinking(cid)
		r.flushText(cid)
	}
}

func extractToolOutput(u toolCallPayload) (string, *int) {
	var exitCode *int
	var out string
	if len(u.RawOutput) > 0 {
		var obj map[string]any
		if json.Unmarshal(u.RawOutput, &obj) == nil {
			ec, hasExitCode := obj["exit_code"].(float64)
			if !hasExitCode {
				ec, hasExitCode = obj["exitCode"].(float64)
			}
			if hasExitCode {
				v := int(ec)
				exitCode = &v
			}
			if s, ok := obj["output"].(string); ok && s != "" {
				out = s
			} else if arr, ok := obj["output"].([]any); ok && len(arr) > 0 {
				bs := make([]byte, 0, len(arr))
				for _, elem := range arr {
					if n, ok := elem.(float64); ok {
						bs = append(bs, byte(n))
					}
				}
				out = string(bs)
			} else if s, ok := obj["output_for_prompt"].(string); ok && s != "" {
				out = s
			} else if s, ok := obj["output"].(string); ok {
				out = s
			}
			if out == "" {
				combined, _ := obj["combinedOutput"].(string)
				combinedSnake, _ := obj["combined_output"].(string)
				out = firstToolValue(combined, combinedSnake)
			}
		} else {
			var s string
			if json.Unmarshal(u.RawOutput, &s) == nil {
				out = s
			}
		}
	}
	if out == "" {
		out = extractContentText(u.Content)
	}
	return out, exitCode
}

func (r *acpRunner) flushThinking(childSessionID string) {
	r.mu.Lock()
	var txt string
	if childSessionID == "" {
		txt = r.pendingThought
		r.pendingThought = ""
	} else {
		txt = r.childPendingThought[childSessionID]
		delete(r.childPendingThought, childSessionID)
	}
	r.mu.Unlock()
	if txt != "" {
		bounded := boundString(txt, maxTextBytes)
		r.emitForSession(childSessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.ThinkingEvent{
				EventMeta: m,
				Text:      bounded,
			}
		})
	}
}

func (r *acpRunner) flushText(childSessionID string) {
	r.mu.Lock()
	var txt string
	if childSessionID == "" {
		txt = r.pendingText
		r.pendingText = ""
	} else {
		txt = r.childPendingText[childSessionID]
		delete(r.childPendingText, childSessionID)
	}
	r.mu.Unlock()
	if txt != "" {
		bounded := boundString(txt, maxTextBytes)
		r.emitForSession(childSessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.MessageEvent{
				EventMeta: m,
				Role:      runtime.RoleAssistant,
				Text:      bounded,
			}
		})
	}
}

func (r *acpRunner) flushIdleThought() {
	r.mu.Lock()
	txt := r.idlePendingThought
	r.idlePendingThought = ""
	r.mu.Unlock()
	if txt != "" {
		bounded := boundString(txt, maxTextBytes)
		r.emitWithTurnID("", "", func(m runtime.EventMeta) runtime.Event {
			return runtime.ThinkingEvent{
				EventMeta: m,
				Text:      bounded,
			}
		})
	}
}

func (r *acpRunner) flushIdleText() {
	r.mu.Lock()
	txt := r.idlePendingText
	r.idlePendingText = ""
	r.mu.Unlock()
	if txt != "" {
		bounded := boundString(txt, maxTextBytes)
		r.emitWithTurnID("", "", func(m runtime.EventMeta) runtime.Event {
			return runtime.NoticeEvent{
				EventMeta:  m,
				NoticeKind: "wakeup",
				Text:       bounded,
			}
		})
		r.noteIdleWake()
	}
}

func (r *acpRunner) flushIdleOutput() {
	r.flushIdleThought()
	r.flushIdleText()
}

// settleTurnIfID settles an RPC-less turn ONLY if wantTurnID is still the active turn
// inside r.mu.Lock(), eliminating TOCTOU races between Interrupt timeout and turn transitions.
func (r *acpRunner) settleTurnIfID(wantTurnID string, status runtime.TurnStatus, usage *runtime.TurnUsage, apiErr *runtime.APIError) {
	r.settleTurnInternal(wantTurnID, true, status, usage, apiErr, false)
}

func (r *acpRunner) settleTurn(status runtime.TurnStatus, usage *runtime.TurnUsage, apiErr *runtime.APIError) {
	r.settleTurnInternal("", false, status, usage, apiErr, true)
}

// onLoop is false when called outside readLoop (Interrupt's local settle): a turn
// handed off to then replays its held output on readLoop.
func (r *acpRunner) settleTurnInternal(wantTurnID string, requireNoRPC bool, status runtime.TurnStatus, usage *runtime.TurnUsage, apiErr *runtime.APIError, onLoop bool) {
	// Pre-check turn identity BEFORE stopping watchdog or flushing thinking/text so a
	// stale settleTurnIfID call can never disrupt a newer turn (rev5 #13).
	r.mu.Lock()
	if !r.inTurn || (wantTurnID != "" && r.activeTurnID != wantTurnID) || (requireNoRPC && (r.turnExpectsRPC || r.activePromptRPCID != 0)) {
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()

	r.stopWatchdog()
	r.flushThinking("")
	r.flushText("")

	// Hold emitMu before mu across clearing inTurn, emitting TurnEndedEvent, AND handing
	// off to pendingNext (rev5 #14) so a concurrent Send(WhenNowIfIdle) can never interleave
	// or steal the slot before the queued/next turn opens.
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	if !r.inTurn {
		r.mu.Unlock()
		r.emitMu.Unlock()
		return
	}
	if wantTurnID != "" && r.activeTurnID != wantTurnID {
		r.mu.Unlock()
		r.emitMu.Unlock()
		return
	}
	if requireNoRPC && (r.turnExpectsRPC || r.activePromptRPCID != 0) {
		r.mu.Unlock()
		r.emitMu.Unlock()
		return
	}
	if ps := r.owedStartForActiveLocked(); ps != nil {
		// Its held output is still to be replayed on readLoop: settling now would
		// put that output in a turn of its own that never ends (round 12 M-3).
		// The replay settles it.
		ps.preDone, ps.status, ps.usage, ps.apiErr = true, status, usage, apiErr
		r.mu.Unlock()
		r.emitMu.Unlock()
		return
	}
	turnID := r.activeTurnID
	// Grok names a user prompt (promptId) only after it started; it is bound late
	// on TurnEnded so Rewind/Fork and RuntimeEnv can anchor the turn.
	endAnchor := r.activeNativePromptID
	nextTurn := r.pendingNext
	r.pendingNext = nil

	// When handing off to nextTurn, keep r.inTurn = true across emitting TurnEndedEvent so a
	// concurrent Send(WhenNowIfIdle) can never observe an idle window and steal the slot (rev5 #14).
	if nextTurn == nil {
		r.inTurn = false
	}
	r.turnExpectsRPC = false
	r.activePromptRPCID = 0
	r.activePromptText = ""
	if r.turnDoneCh != nil {
		close(r.turnDoneCh)
		r.turnDoneCh = nil
	}
	if r.activeNativePromptID != "" {
		r.recordRecentlySettledNativePromptLocked(r.activeNativePromptID)
	}
	r.activeNativePromptID = ""
	r.ignoredPreTurnWakeID = ""
	r.steerPromptRPCIDs = nil
	// Steers settle with the turn (see pendingInterjectSend).
	unconsumedSteers := append(r.steersAtTurnEndLocked(status, turnID, isGrokSteerFallback(endAnchor)), r.takeActiveSteerLocked()...)
	if !r.hasOpenSteersLocked() {
		r.sendRefusedForSteer = false // this TurnEnded is the retry signal
	}

	// Settle ONLY unclosed tools belonging to THIS turn; out-of-turn idle tools
	// (TurnID == "") survive unrelated turns (rev4 #4, #5).
	type settledTool struct {
		tool       openToolState
		parentTool string
		childSID   string
	}
	var tools []settledTool
	for id, t := range r.openTools {
		if t.TurnID == turnID {
			if _, sched := r.schedules[id]; sched {
				// A schedule's tool call lives as long as the schedule (Agy reports it
				// completed when the last run starts, maybe days later): keep it open,
				// detached from this turn, instead of failing it as interrupted.
				t.TurnID = ""
				r.openTools[id] = t
				continue
			}
			var parentTool, childSID string
			if t.SessionID != "" && t.SessionID != r.ref.NativeID {
				childSID = t.SessionID
				parentTool = r.childToParentTool[t.SessionID]
			}
			tools = append(tools, settledTool{tool: t, parentTool: parentTool, childSID: childSID})
			delete(r.openTools, id)
			r.markToolClosedLocked(t.ToolUseID)
		}
	}
	slices.SortFunc(tools, func(a, b settledTool) int { return strings.Compare(a.tool.ToolUseID, b.tool.ToolUseID) })

	// Expire ONLY interactions opened inside THIS turn (unless SurvivesTurnEnd).
	// Interactions opened out-of-turn (e.g. Agy idle /schedule wake permission cards,
	// TurnID == "") are retained across unrelated user turns (rev4 #5, Y7).
	type closedIx struct {
		id     string
		reason runtime.InteractionCloseReason
	}
	var closingIxs []closedIx
	var retainedIxs []string
	for id, ix := range r.openIxs {
		if ix.SurvivesTurnEnd || ix.TurnID == "" || ix.TurnID != turnID {
			retainedIxs = append(retainedIxs, id)
		} else {
			reason := runtime.IxExpired
			if inFlightReason, answering := r.answeringIxs[id]; answering {
				reason = inFlightReason
			}
			closingIxs = append(closingIxs, closedIx{id: id, reason: reason})
			delete(r.openIxs, id)
			delete(r.answeringIxs, id)
			r.markIxResolvedLocked(id)
		}
	}
	slices.Sort(retainedIxs)
	slices.SortFunc(closingIxs, func(a, b closedIx) int { return strings.Compare(a.id, b.id) })
	r.activeTurnID = ""
	// Hand off in this same critical section (rev5 #14: r.inTurn stays true): off
	// readLoop (Interrupt) readLoop's frames go on while the events below are
	// emitted, and must never see the slot between the two turns, neither
	// pendingNext nor its turn (round 12 M-3). Their events wait on emitMu, so
	// they still follow this turn's TurnEnded and the next one's TurnStarted.
	var ps *pendingStart
	if nextTurn != nil {
		ps = r.beginPendingTurnLocked(nextTurn)
		if !onLoop {
			r.oweStartLocked(ps)
		}
	}
	r.mu.Unlock()

	emitNow := func(tid, parentTool, childSID string, build func(runtime.EventMeta) runtime.Event) {
		if r.eventsClosed {
			return
		}
		seq := r.eventSeq.Add(1)
		ev := build(runtime.EventMeta{
			Seq:             seq,
			At:              r.host.Now(),
			TurnID:          tid,
			ParentToolUseID: parentTool,
			ChildSessionID:  childSID,
		})
		select {
		case r.events <- ev:
		case <-r.stopCh:
		}
	}

	for _, st := range tools {
		tool := st.tool
		emitNow(turnID, st.parentTool, st.childSID, func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolCompletedEvent{
				EventMeta: m,
				ToolUseID: tool.ToolUseID,
				IsError:   true,
				Output:    "tool interrupted before completion",
			}
		})
	}
	for _, cix := range closingIxs {
		ixID := cix.id
		ixReason := cix.reason
		emitNow(turnID, "", "", func(m runtime.EventMeta) runtime.Event {
			return runtime.InteractionClosedEvent{
				EventMeta: m,
				ID:        ixID,
				Reason:    ixReason,
			}
		})
	}
	// Unconsumed steers go out before TurnEnded, so RuntimeEnv has them back in its
	// queue before it drains the next entry.
	for _, ev := range unconsumedSteers {
		emitNow(turnID, "", "", func(m runtime.EventMeta) runtime.Event { return withEventMeta(ev, m) })
	}
	emitNow(turnID, "", "", func(m runtime.EventMeta) runtime.Event {
		return runtime.TurnEndedEvent{
			EventMeta:              m,
			Status:                 status,
			Error:                  apiErr,
			Usage:                  usage,
			RetainedInteractionIDs: retainedIxs,
			NativeAnchor:           endAnchor,
		}
	})
	if ps != nil {
		r.emitPendingTurnStartLocked(ps)
	}
	r.emitMu.Unlock()

	r.finishSchedulesEndedInTurn(turnID)
	if ps != nil {
		r.finishPendingTurnStart(ps, onLoop)
	}
}

func (r *acpRunner) handleDetach() {
	r.stopWatchdog()
	r.mu.Lock()
	r.closed = true
	r.detached = true
	if p := r.pendingUserTurn; p != nil {
		p.resolveLocked(pendingDropped)
		r.pendingUserTurn = nil
	}
	if r.turnDoneCh != nil {
		close(r.turnDoneCh)
		r.turnDoneCh = nil
	}
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionClosedEvent{
			EventMeta: m,
			Reason:    runtime.CloseDetached,
		}
	})
}

func (r *acpRunner) emitAlreadyExitedLoop(reason runtime.CloseReason, exitCode int, exitErr string) {
	defer func() {
		r.mu.Lock()
		r.closed = true
		if !r.stopClosed {
			r.stopClosed = true
			close(r.stopCh)
		}
		r.mu.Unlock()

		r.emitMu.Lock()
		r.eventsClosed = true
		close(r.events)
		r.emitMu.Unlock()
	}()
	if reason == "" {
		reason = runtime.CloseCrashed
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionClosedEvent{
			EventMeta: m,
			Reason:    reason,
			ExitCode:  exitCode,
			Err:       exitErr,
		}
	})
}

func (r *acpRunner) handleExit(ep runtime.ExitPayload, exitSeq uint64) {
	r.stopWatchdog()
	r.flushThinking("")
	r.flushText("")
	r.flushIdleOutput()

	r.catalogMu.Lock()
	r.mu.Lock()
	r.closed = true
	r.exited = true
	wasInTurn := r.inTurn
	if p := r.pendingUserTurn; p != nil {
		// Process exited while Send's Write was still in flight: the turn never
		// started, so it gets neither TurnStarted nor TurnEnded and Send reports
		// ErrSessionClosed.
		p.resolveLocked(pendingDropped)
		r.pendingUserTurn = nil
	}
	turnID := r.activeTurnID
	endAnchor := r.activeNativePromptID
	r.inTurn = false
	r.turnExpectsRPC = false
	r.activeTurnID = ""
	r.activePromptText = ""
	if r.turnDoneCh != nil {
		close(r.turnDoneCh)
		r.turnDoneCh = nil
	}
	closing := r.closing
	forceClosing := r.forceClosing
	r.mu.Unlock()
	if r.host != nil && r.holderID != "" {
		removeSessionCatalog(r.host.StateDir(), r.holderID)
	}
	r.catalogMu.Unlock()

	r.mu.Lock()

	tools := make([]openToolState, 0, len(r.openTools))
	for _, t := range r.openTools {
		tools = append(tools, t)
	}
	slices.SortFunc(tools, func(a, b openToolState) int { return strings.Compare(a.ToolUseID, b.ToolUseID) })
	clear(r.openTools)

	ixs := make([]string, 0, len(r.openIxs))
	for id := range r.openIxs {
		ixs = append(ixs, id)
	}
	slices.Sort(ixs)
	for _, id := range ixs {
		r.markIxResolvedLocked(id)
	}
	clear(r.openIxs)
	clear(r.answeringIxs)

	var lostTasks []runtime.BackgroundTask
	for _, bt := range r.bgTasks {
		if bt.State == "running" {
			lostTasks = append(lostTasks, bt)
		}
	}
	slices.SortFunc(lostTasks, func(a, b runtime.BackgroundTask) int { return strings.Compare(a.TaskID, b.TaskID) })

	// Agent-side queue entries and a deferred wake die with the process; steers it
	// never consumed are handed back.
	next := r.pendingNext
	r.pendingNext = nil
	r.heldForPendingNext = heldOutput{}
	clear(r.trackedQueue)
	unconsumedSteers := append(r.steersAtExitLocked(), r.takeActiveSteerLocked()...)
	if next != nil && next.ClientMsgID != "" {
		// Claimed, but its turn never opened here.
		unconsumedSteers = append(unconsumedSteers, steerHandback(pendingInterjectSend{ClientMsgID: next.ClientMsgID, Text: next.Text},
			runtime.QueueDiscarded, "the agent exited before it ran the steer"))
	}
	r.mu.Unlock()

	for _, t := range tools {
		tool := t
		r.emitWithTurnID(turnID, tool.SessionID, func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolCompletedEvent{
				EventMeta: m,
				ToolUseID: tool.ToolUseID,
				IsError:   true,
				Output:    "session exited",
			}
		})
	}
	for _, id := range ixs {
		ixID := id
		r.emitWithTurnID(turnID, "", func(m runtime.EventMeta) runtime.Event {
			return runtime.InteractionClosedEvent{
				EventMeta: m,
				ID:        ixID,
				Reason:    runtime.IxSessionGone,
			}
		})
	}
	for _, ev := range unconsumedSteers {
		r.emitWithTurnID(turnID, "", func(m runtime.EventMeta) runtime.Event { return withEventMeta(ev, m) })
	}
	if wasInTurn {
		r.emitWithTurnID(turnID, "", func(m runtime.EventMeta) runtime.Event {
			return runtime.TurnEndedEvent{
				EventMeta:    m,
				Status:       runtime.TurnFailed,
				NativeAnchor: endAnchor,
			}
		})
	}

	reason := runtime.CloseCrashed
	switch {
	case forceClosing:
		reason = runtime.CloseKilled
	case closing && ep.ExitCode == 0 && ep.Error == "":
		reason = runtime.CloseNormal
	}

	// Record exited status + CloseReason in AdapterState BEFORE emitting the final
	// CheckpointEvent so an Attach after a crash between Checkpoint and SessionClosed
	// reports the true CloseReason instead of CloseDetached (v3 #3).
	r.mu.Lock()
	r.exited = true
	r.closeReason = reason
	r.exitCode = ep.ExitCode
	r.exitErr = ep.Error
	r.mu.Unlock()

	// Emit the final CheckpointEvent covering the exit frame's Seq AFTER terminal
	// settlement and IMMEDIATELY BEFORE SessionClosedEvent so RuntimeEnv can Ack
	// the final frame to release the holder.
	r.finishFrame(exitSeq, nil, false)

	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionClosedEvent{
			EventMeta: m,
			Reason:    reason,
			ExitCode:  ep.ExitCode,
			Err:       ep.Error,
			LostTasks: lostTasks,
		}
	})
}

func (r *acpRunner) failAllWaiters() {
	r.mu.Lock()
	waiters := r.rpcWaiters
	r.rpcWaiters = map[string]chan rpcMessage{}
	r.mu.Unlock()
	for _, ch := range waiters {
		ch <- rpcMessage{Error: &rpcError{Code: -32099, Message: "session closed"}}
	}
}

// --- Watchdog (silent-turn uncertain marker, NEVER emits TurnEndedEvent) ---

func (r *acpRunner) resetWatchdog() {
	r.mu.Lock()
	d := r.caps.WatchdogTimeout
	if d <= 0 || r.closed || !r.inTurn {
		r.mu.Unlock()
		return
	}
	if r.watchdogCancel != nil {
		close(r.watchdogCancel)
	}
	cancelCh := make(chan struct{})
	r.watchdogCancel = cancelCh
	// wg.Add MUST happen while holding r.mu and after checking !r.closed so it
	// can never race with readLoop's defer (which sets r.closed=true under r.mu
	// before calling r.wg.Wait()).
	r.wg.Add(1)
	r.mu.Unlock()

	go func(timeout time.Duration, cancel <-chan struct{}) {
		defer r.wg.Done()
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			r.mu.Lock()
			stillInTurn := r.inTurn && !r.closed
			r.mu.Unlock()
			if stillInTurn {
				uncertain := true
				r.emit(func(m runtime.EventMeta) runtime.Event {
					return runtime.SessionMetaEvent{
						EventMeta:       m,
						StatusUncertain: &uncertain,
					}
				})
				r.emit(func(m runtime.EventMeta) runtime.Event {
					return runtime.NoticeEvent{
						EventMeta:  m,
						NoticeKind: "stalled_uncertain",
						Text:       fmt.Sprintf("no agent output for %s; turn status uncertain", timeout),
					}
				})
			}
		case <-cancel:
		case <-r.stopCh:
		}
	}(d, cancelCh)
}

func (r *acpRunner) stopWatchdog() {
	r.mu.Lock()
	r.stopWatchdogLocked()
	r.mu.Unlock()
}

func (r *acpRunner) stopWatchdogLocked() {
	if r.watchdogCancel != nil {
		close(r.watchdogCancel)
		r.watchdogCancel = nil
	}
}

func mapStopReason(stopReason string) runtime.TurnStatus {
	switch strings.ToLower(stopReason) {
	case "cancelled", "canceled":
		return runtime.TurnCancelled
	case "interrupted":
		return runtime.TurnInterrupted
	case "error", "failed", "rate_limit", "refusal", "max_tokens", "max_turn_requests":
		return runtime.TurnFailed
	default:
		return runtime.TurnCompleted
	}
}

func unfinishedPromptError(stopReason string) *runtime.APIError {
	switch strings.ToLower(stopReason) {
	case "refusal":
		return &runtime.APIError{Kind: "other", Message: "The agent refused the request."}
	case "max_tokens":
		return &runtime.APIError{Kind: "other", Message: "The agent reached its output token limit."}
	case "max_turn_requests":
		return &runtime.APIError{Kind: "other", Message: "The agent reached its request limit for the turn."}
	default:
		return nil
	}
}

func classifyAPIErrorKind(e *rpcError) string {
	lower := strings.ToLower(e.Message)
	switch {
	case e.Code == -32000 || strings.Contains(lower, "auth"):
		return "auth"
	case e.Code == -32003 || strings.Contains(lower, "rate") || strings.Contains(lower, "quota") || strings.Contains(lower, "429"):
		return "rate_limit"
	default:
		return "other"
	}
}

// Helper map/pointer initializers for Attach restoration.
func orEmptyInt64Map(m map[int64]bool) map[int64]bool {
	if m == nil {
		return map[int64]bool{}
	}
	return maps.Clone(m)
}

func orEmptyToolsMap(m map[string]openToolState) map[string]openToolState {
	if m == nil {
		return map[string]openToolState{}
	}
	return maps.Clone(m)
}

func orEmptyIxsMap(m map[string]pendingInteraction) map[string]pendingInteraction {
	if m == nil {
		return map[string]pendingInteraction{}
	}
	return maps.Clone(m)
}

func orEmptyStrBoolMap(m map[string]bool) map[string]bool {
	if m == nil {
		return map[string]bool{}
	}
	return maps.Clone(m)
}

func orEmptyStrStrMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return maps.Clone(m)
}

func orEmptyBgMap(m map[string]runtime.BackgroundTask) map[string]runtime.BackgroundTask {
	if m == nil {
		return map[string]runtime.BackgroundTask{}
	}
	return maps.Clone(m)
}

func orEmptyScheduleMap(m map[string]scheduleState) map[string]scheduleState {
	if m == nil {
		return map[string]scheduleState{}
	}
	return maps.Clone(m)
}

func orEmptyTrackedQueueMap(m map[string]trackedQueueItem) map[string]trackedQueueItem {
	if m == nil {
		return map[string]trackedQueueItem{}
	}
	return maps.Clone(m)
}

func clonePendingNextTurn(in *pendingNextTurn) *pendingNextTurn {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func orEmptyCompletedNativeMap(m map[string]runtime.TurnStatus) map[string]runtime.TurnStatus {
	if m == nil {
		return map[string]runtime.TurnStatus{}
	}
	return maps.Clone(m)
}
