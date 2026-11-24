package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// stateVersion is the schema version of sessState inside RunnerState.AdapterState.
const stateVersion = 2

// eventBuffer is the size of Runner.Events() (contract rule 6).
const eventBuffer = 256

// sessState is everything a runner knows about its session. It is serialized whole into
// RunnerState.AdapterState, so a daemon restart can Attach without losing a turn, an
// open card, a queued message, or a background task.
type sessState struct {
	V        int                `json:"v"`
	EventSeq uint64             `json:"event_seq"`
	ReqSeq   uint64             `json:"req_seq"`
	Ref      runtime.SessionRef `json:"ref"`
	Caps     runtime.Caps       `json:"caps"`
	Version  string             `json:"version,omitempty"`

	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	AllowBypass    bool   `json:"allow_bypass,omitempty"`
	Checkpointing  bool   `json:"checkpointing,omitempty"`
	CapsChecked    bool   `json:"caps_checked,omitempty"`

	McpSig      string `json:"mcp_sig,omitempty"`
	CommandsSig string `json:"commands_sig,omitempty"`
	// StaticKey names the file in the state directory that holds the models and
	// commands (staticInfo); they stay out of the checkpoints.
	StaticKey string `json:"static_key,omitempty"`

	// Turn is the Bonfire turn in progress. OpenerPending is a message of ours that should
	// open the next turn but the CLI has not begun reading yet.
	Turn          *turnState            `json:"turn,omitempty"`
	OpenerPending string                `json:"opener_pending,omitempty"`
	NoLifecycle   bool                  `json:"no_lifecycle,omitempty"` // CLI lacks msg_lifecycle_v1
	AutoPending   bool                  `json:"auto_pending,omitempty"`
	AutoSeq       uint64                `json:"auto_seq,omitempty"`
	WakeTaskID    string                `json:"wake_task_id,omitempty"`
	WakeSummary   string                `json:"wake_summary,omitempty"`
	Sent          map[string]*sentMsg   `json:"sent,omitempty"`
	SentOrder     []string              `json:"sent_order,omitempty"`
	Tools         map[string]*openTool  `json:"tools,omitempty"`
	Pending       map[string]*pendingIx `json:"pending,omitempty"`
	Tasks         map[string]*taskState `json:"tasks,omitempty"`
	TaskOrder     []string              `json:"task_order,omitempty"`
	Blocks        map[string]int        `json:"blocks,omitempty"`

	ContextTokens uint64  `json:"context_tokens,omitempty"`
	ContextWindow uint64  `json:"context_window,omitempty"`
	CostTotal     float64 `json:"cost_total,omitempty"`
	Crons         int     `json:"crons,omitempty"`

	PendingForkFile string `json:"pending_fork_file,omitempty"`
	// Closing and Forced record a Close whose ending step went through (forced: the
	// process was killed); until then the intent lives on the runner only.
	Closing bool `json:"closing,omitempty"`
	Forced  bool `json:"forced,omitempty"`
	// Settled lists tool calls this runner reported as ended itself, oldest first; the
	// first SettledPrev of them were ended before the last turn end (settleRotateLocked).
	Settled     []string `json:"settled,omitempty"`
	SettledPrev int      `json:"settled_prev,omitempty"`
	// Exit records how the process ended, so an Attach from the final checkpoint (the
	// exit frame already handled) closes the same way instead of as detached.
	Exit *exitRecord `json:"exit,omitempty"`
	// Tail is the incomplete last stdout line; bytes, so a frame cut inside a UTF-8
	// sequence survives JSON encoding.
	Tail []byte `json:"tail,omitempty"`
}

// staticInfo is what the handshake reported and rarely changes: models and command
// descriptions, most of the state by size. Checkpoints are taken for nearly every frame,
// so it is kept out of them and saved once beside them (saveStatic).
type staticInfo struct {
	// Partial: the session's own lists were lost and a machine cache stands in.
	Partial     bool              `json:"partial,omitempty"`
	Models      []runtime.Model   `json:"models,omitempty"`
	Resolved    []string          `json:"resolved,omitempty"`
	Commands    []runtime.Command `json:"commands,omitempty"`
	CommandDesc map[string]string `json:"command_desc,omitempty"`
}

type exitRecord struct {
	Reason    runtime.CloseReason      `json:"reason"`
	Code      int                      `json:"code"`
	Err       string                   `json:"err,omitempty"`
	LostTasks []runtime.BackgroundTask `json:"lost_tasks,omitempty"`
}

type turnState struct {
	ID                 string              `json:"id"`
	Opener             string              `json:"opener,omitempty"`
	Trigger            runtime.TurnTrigger `json:"trigger,omitempty"`
	InterruptRequested bool                `json:"interrupt_requested,omitempty"`
}

// sentMsg is a user message the runner wrote to the CLI and has not seen settle yet.
type sentMsg struct {
	UUID        string               `json:"uuid"`
	ClientMsgID string               `json:"client_msg_id,omitempty"`
	When        runtime.TurnWhen     `json:"when"`
	Text        string               `json:"text,omitempty"`
	Attachments []runtime.Attachment `json:"attachments,omitempty"`
	FromTeam    bool                 `json:"from_team,omitempty"`
	Trigger     runtime.TurnTrigger  `json:"trigger,omitempty"`
	State       string               `json:"state"` // sent | queued | started
}

type openTool struct {
	Name   string `json:"name"`
	Parent string `json:"parent,omitempty"`
}

type taskState struct {
	Task     runtime.BackgroundTask `json:"task"`
	TaskType string                 `json:"task_type,omitempty"`
	Shown    bool                   `json:"shown,omitempty"`
	Running  bool                   `json:"running"`
	// Parent is the tool call the task's own call runs under ("" for the main
	// conversation), known (Linked) when the call was seen or its launching task is
	// tracked; see taskPlaceLocked.
	Parent string `json:"parent,omitempty"`
	Linked bool   `json:"linked,omitempty"`
	// KeptPast: a foreground task kept past a turn end for its open card.
	KeptPast bool `json:"kept_past,omitempty"`
}

// runner implements runtime.Runner for one Claude Code process.
type runner struct {
	ad       *Adapter
	host     runtime.Host
	tr       runtime.Transport
	holderID string
	launcher runtime.LauncherConfig
	cwd      string
	options  runtime.SessionOptions

	events chan runtime.Event
	exited chan struct{} // closed when the runner stops reading: process exit or detach
	// quit is closed when Open fails and nobody will read Events, so delivery stops blocking.
	quit     chan struct{}
	quitOnce sync.Once

	// emitMu serializes event production so channel order equals EventMeta.Seq order.
	// Lock order: emitMu, then mu.
	emitMu       sync.Mutex
	eventsClosed bool

	mu     sync.Mutex
	s      sessState
	static staticInfo
	// closing and forced: a Close in progress, saved into s once its ending step went
	// through (a checkpoint taken earlier must not claim it).
	closing, forced bool
	lastSeq         uint64
	waiters         map[string]chan controlResponseBody
	turnEnded       chan struct{} // closed when the current turn settles
	stderr          []byte
	exitInfo        *runtime.ExitPayload
	detached        bool
	// snap is the state at the last checkpoint: every event for frames up to its
	// LastSeq has been sent before it. State() returns it.
	snap runtime.RunnerState
	// sinceCheckpoint counts frames handled since the last checkpoint.
	sinceCheckpoint int
}

func newRunner(ad *Adapter, host runtime.Host, tr runtime.Transport, holderID string, st runtime.RunnerState, s sessState) *runner {
	if s.Sent == nil {
		s.Sent = map[string]*sentMsg{}
	}
	if s.Tools == nil {
		s.Tools = map[string]*openTool{}
	}
	if s.Pending == nil {
		s.Pending = map[string]*pendingIx{}
	}
	if s.Tasks == nil {
		s.Tasks = map[string]*taskState{}
	}
	if s.Blocks == nil {
		s.Blocks = map[string]int{}
	}
	s.V = stateVersion
	r := &runner{
		ad:        ad,
		host:      host,
		tr:        tr,
		holderID:  holderID,
		launcher:  st.Launcher,
		cwd:       st.Cwd,
		options:   st.Options,
		events:    make(chan runtime.Event, eventBuffer),
		exited:    make(chan struct{}),
		quit:      make(chan struct{}),
		s:         s,
		lastSeq:   st.LastSeq,
		waiters:   map[string]chan controlResponseBody{},
		turnEnded: make(chan struct{}),
	}
	r.snap = r.stateLocked()
	return r
}

func (r *runner) start() { go r.readLoop() }

// --- runtime.Runner: identity and state ---

func (r *runner) Ref() runtime.SessionRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.s.Ref
}

func (r *runner) HolderID() string { return r.holderID }

func (r *runner) Caps() runtime.Caps {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.s.Caps
}

func (r *runner) Events() <-chan runtime.Event { return r.events }

// State returns the state at the last checkpoint, never one ahead of the events sent.
func (r *runner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap
}

// stateLocked snapshots the current state. The AdapterState bytes are fresh, so the
// result is immutable. Caller holds mu.
func (r *runner) stateLocked() runtime.RunnerState {
	raw, _ := json.Marshal(r.s)
	opts := r.options
	opts.Model = firstNonEmpty(r.s.Model, opts.Model)
	opts.Effort = firstNonEmpty(r.s.Effort, opts.Effort)
	opts.PermissionMode = firstNonEmpty(r.s.PermissionMode, opts.PermissionMode)
	st := runtime.RunnerState{
		Version:      stateVersion,
		Ref:          r.s.Ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastSeq,
		Launcher:     r.launcher,
		Cwd:          r.cwd,
		Options:      opts,
		HistoryID:    r.s.Ref.NativeID,
		AdapterState: raw,
	}
	if r.s.Turn != nil {
		st.ActiveTurnID = r.s.Turn.ID
	}
	return st
}

// --- event production ---

// meta assigns the next event sequence number. Caller holds mu.
func (r *runner) meta(at time.Time, parent string) runtime.EventMeta {
	r.s.EventSeq++
	m := runtime.EventMeta{Seq: r.s.EventSeq, At: at, ParentToolUseID: parent}
	if r.s.Turn != nil {
		m.TurnID = r.s.Turn.ID
	}
	return m
}

// produce runs fn under both locks, delivers the events it returns in order, and marks
// the result dispatched.
func (r *runner) produce(fn func() []runtime.Event) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	evs := fn()
	r.mu.Unlock()
	r.deliver(evs)
	r.dispatched()
}

// dispatched is the one point where every event for the frames read so far, and for
// any change a caller made, has been sent on Events(). It emits the checkpoint that
// runtimeenv persists and acks. The checkpoint's own Seq is taken first so the saved
// state continues after it. Caller holds emitMu.
func (r *runner) dispatched() {
	r.mu.Lock()
	meta := runtime.EventMeta{At: r.host.Now()}
	r.s.EventSeq++
	meta.Seq = r.s.EventSeq
	r.snap = r.stateLocked()
	r.sinceCheckpoint = 0
	st := r.snap
	r.mu.Unlock()
	r.deliver([]runtime.Event{runtime.CheckpointEvent{EventMeta: meta, State: st}})
}

// deliver sends events in order. Caller holds emitMu. Streaming deltas are dropped when
// the consumer has fallen 256 events behind; every other event waits (contract rule 6).
func (r *runner) deliver(evs []runtime.Event) {
	if r.eventsClosed {
		return
	}
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TextDeltaEvent, runtime.ThinkingDeltaEvent, runtime.ToolOutputDeltaEvent:
			select {
			case r.events <- ev:
			default:
			}
		default:
			select {
			case r.events <- ev:
			case <-r.quit:
				return
			}
		}
	}
}

// abandon stops event delivery for a runner whose Open failed: nobody will read
// Events, and the read loop must still reach the exit frame.
func (r *runner) abandon() { r.quitOnce.Do(func() { close(r.quit) }) }

// goneLocked reports that the session can no longer be driven: the process exited or
// the transport was detached. Caller holds mu.
func (r *runner) goneLocked() bool { return r.exitInfo != nil || r.detached }

func (r *runner) closeEvents() {
	if !r.eventsClosed {
		r.eventsClosed = true
		close(r.events)
	}
}

// --- control requests (adapter -> CLI) ---

var errExited = errors.New("claude: process exited")

// control sends a control_request and waits for its control_response.
func (r *runner) control(ctx context.Context, req map[string]any) (json.RawMessage, error) {
	return r.controlThen(ctx, req, nil)
}

// controlThen is control with a state change made once the request is written: written
// runs under mu right after a successful write, with emitMu held across the write so no
// frame the CLI sends in reply is read before the change. emitMu is not held while
// waiting for the reply.
func (r *runner) controlThen(ctx context.Context, req map[string]any, written func()) (json.RawMessage, error) {
	r.mu.Lock()
	if r.goneLocked() {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	r.s.ReqSeq++
	id := fmt.Sprintf("req-%d", r.s.ReqSeq)
	ch := make(chan controlResponseBody, 1)
	r.waiters[id] = ch
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.waiters, id)
		r.mu.Unlock()
	}()
	if written != nil {
		r.emitMu.Lock()
	}
	err := r.tr.Write(ctx, controlRequestLine(id, req))
	if written != nil {
		if err == nil {
			r.mu.Lock()
			written()
			r.mu.Unlock()
		}
		r.emitMu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	select {
	case resp := <-ch:
		if resp.Subtype == "error" {
			return nil, &controlError{Subtype: fmt.Sprint(req["subtype"]), Message: resp.Error, Code: resp.ErrorCode}
		}
		return resp.Response, nil
	case <-r.exited:
		return nil, errExited
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type controlError struct {
	Subtype string
	Message string
	Code    string
}

func (e *controlError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("claude %s: %s (%s)", e.Subtype, e.Message, e.Code)
	}
	return fmt.Sprintf("claude %s: %s", e.Subtype, e.Message)
}

// --- turn input ---

func (r *runner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	when := in.EffectiveWhen()
	caps := r.Caps()
	if !caps.SupportsWhen(when) {
		return nil, runtime.ErrUnsupported
	}
	if len(in.Attachments) > 0 && when == runtime.WhenSteer && !caps.SteerWithAttachments {
		return nil, runtime.ErrUnsupported
	}
	content, err := r.content(in)
	if err != nil {
		return nil, err
	}
	return r.sendContent(ctx, in, when, content, "")
}

// sendContent registers and writes one user message. trigger overrides the turn trigger
// for runner-originated turns (compaction).
func (r *runner) sendContent(ctx context.Context, in runtime.TurnInput, when runtime.TurnWhen, content any, trigger runtime.TurnTrigger) (*runtime.SendResult, error) {
	// emitMu is held across the write: the CLI's lifecycle lines for this message are read
	// only after it is registered, and the checkpoint is taken only once the CLI has it.
	// A crash before that checkpoint leaves no trace of the message here; the CLI's turn
	// for it then shows up as one it opened itself, never as a session stuck busy.
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	unlock := r.mu.Unlock
	if r.goneLocked() {
		unlock()
		return nil, runtime.ErrSessionClosed
	}
	busy := r.busyLocked()
	slash := strings.HasPrefix(strings.TrimSpace(in.Text), "/") && len(in.Attachments) == 0
	disp := runtime.DispositionStarted
	priority := ""
	switch {
	case when == runtime.WhenNowIfIdle && busy:
		unlock()
		return nil, runtime.ErrTurnBusy
	case when != runtime.WhenNowIfIdle && !busy:
		// Nothing to join or wait for: the caller decides whether to start a turn.
		unlock()
		return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
	case when == runtime.WhenSteer && slash:
		// A string starting with "/" is never read at a tool boundary: the CLI holds it for
		// a turn of its own, so it is honestly a queued message.
		when, disp = runtime.WhenAfterTurn, runtime.DispositionQueued
	case when == runtime.WhenSteer:
		disp = runtime.DispositionSteered // no priority: read at the next tool boundary
	case when == runtime.WhenAfterTurn:
		disp, priority = runtime.DispositionQueued, "later"
	}
	uuid := r.ad.newID()
	m := &sentMsg{
		UUID: uuid, ClientMsgID: in.ClientMsgID, When: when, Text: in.Text,
		Attachments: in.Attachments, FromTeam: in.FromTeam, Trigger: trigger, State: "sent",
	}
	r.s.Sent[uuid] = m
	r.s.SentOrder = append(r.s.SentOrder, uuid)
	r.trimSentLocked()
	if when == runtime.WhenNowIfIdle {
		// The turn starts when the CLI begins reading it (command_lifecycle "started").
		r.s.OpenerPending = uuid
	}
	r.mu.Unlock()

	if err := r.tr.Write(ctx, userLine(uuid, content, priority)); err != nil {
		r.mu.Lock()
		r.forgetSentLocked(uuid)
		if r.s.OpenerPending == uuid {
			r.s.OpenerPending = ""
		}
		r.mu.Unlock()
		return nil, err
	}
	r.dispatched()
	return &runtime.SendResult{MessageID: uuid, Disposition: disp}, nil
}

// maxSent bounds the messages remembered for lifecycle tracking (adapter pitfall 11).
const maxSent = 64

// trimSentLocked forgets the oldest messages the CLI has already begun reading when the
// table is full; their only remaining lifecycle step is "completed".
func (r *runner) trimSentLocked() {
	for i := 0; len(r.s.SentOrder) > maxSent && i < len(r.s.SentOrder); {
		id := r.s.SentOrder[i]
		if m := r.s.Sent[id]; m == nil || m.State == "started" {
			delete(r.s.Sent, id)
			r.s.SentOrder = slices.Delete(r.s.SentOrder, i, i+1)
			continue
		}
		i++
	}
}

// busyLocked reports whether a new turn cannot start right now: a turn runs or is
// opening, the CLI is about to open one for queued input, or an autonomous turn began.
func (r *runner) busyLocked() bool {
	if r.s.Turn != nil || r.s.AutoPending || r.s.OpenerPending != "" {
		return true
	}
	for _, m := range r.s.Sent {
		if m.State == "queued" || m.State == "sent" {
			return true
		}
	}
	return false
}

func (r *runner) QueueAction(ctx context.Context, req runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	caps := r.Caps()
	switch req.Kind {
	case runtime.QueueWithdraw:
		if !caps.WithdrawQueued {
			return nil, runtime.ErrUnsupported
		}
	case runtime.QueueClear:
		if !caps.ClearQueue {
			return nil, runtime.ErrUnsupported
		}
	case runtime.QueueSendNow:
		if !caps.QueueSendNow {
			return nil, runtime.ErrUnsupported
		}
	default:
		return nil, runtime.ErrUnsupported
	}
	r.mu.Lock()
	var target *sentMsg
	if req.MessageID != "" {
		// A named message that is gone has settled; never fall back to another one.
		target = r.s.Sent[req.MessageID]
	} else {
		var queued []*sentMsg
		for _, id := range r.s.SentOrder {
			if m := r.s.Sent[id]; m != nil && m.When != runtime.WhenNowIfIdle && m.State != "started" {
				queued = append(queued, m)
			}
		}
		for i, m := range queued {
			if (req.Text != "" && m.Text == req.Text) || (req.Text == "" && uint32(i) == req.Index) {
				target = m
				break
			}
		}
	}
	if target == nil || target.State == "started" {
		r.mu.Unlock()
		return nil, runtime.ErrNotFound
	}
	uuid, text := target.UUID, target.Text
	r.mu.Unlock()
	raw, err := r.control(ctx, map[string]any{"subtype": "cancel_async_message", "message_uuid": uuid})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Cancelled bool `json:"cancelled"`
	}
	_ = json.Unmarshal(raw, &resp)
	if !resp.Cancelled {
		return nil, fmt.Errorf("claude: message already taken by the agent: %w", runtime.ErrNotFound)
	}
	return &runtime.QueueActionResult{WithdrawnText: text}, nil
}

// interruptWait bounds how long Interrupt waits for the turn's result after the CLI
// acknowledges the interrupt.
var interruptWait = runtime.DefaultInterruptConfirmTimeout

func (r *runner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	res, _, err := r.interrupt(ctx)
	return res, err
}

// interrupt is Interrupt, also reporting whether the request that stops the turn
// reached the CLI (written), whatever came of waiting for its answer.
func (r *runner) interrupt(ctx context.Context) (res *runtime.InterruptResult, written bool, err error) {
	if !r.Caps().Interrupt {
		return nil, false, runtime.ErrUnsupported
	}
	r.mu.Lock()
	if r.goneLocked() {
		r.mu.Unlock()
		return nil, false, runtime.ErrSessionClosed
	}
	turn, opener := r.s.Turn, r.s.OpenerPending
	if turn == nil && opener == "" && !r.s.AutoPending {
		r.mu.Unlock()
		return nil, false, runtime.ErrNoActiveTurn
	}
	ended := r.turnEnded
	r.mu.Unlock()

	// A message the CLI has not begun reading is withdrawn instead: a plain interrupt
	// would leave it queued and it would run afterwards.
	if turn == nil && opener != "" {
		raw, err := r.controlThen(ctx, map[string]any{"subtype": "cancel_async_message", "message_uuid": opener}, func() { written = true })
		if err != nil {
			return nil, written, err
		}
		var c struct {
			Cancelled bool `json:"cancelled"`
		}
		_ = json.Unmarshal(raw, &c)
		if c.Cancelled {
			return &runtime.InterruptResult{Unconfirmed: !r.waitTurnEnd(ctx, ended, interruptWait)}, true, nil
		}
		// The CLI took it in the meantime: stop the turn it started.
		written = false
	}
	// The turn is marked as stopped by the user only once the CLI has the request, so a
	// failed write cannot turn a later API error into "interrupted". The CLI's reply
	// frame brings the checkpoint.
	mark := func() {
		written = true
		if r.s.Turn != nil {
			r.s.Turn.InterruptRequested = true
		}
	}
	raw, err := r.controlThen(ctx, map[string]any{"subtype": "interrupt"}, mark)
	if err != nil {
		return nil, written, err
	}
	var resp struct {
		StillQueued []string `json:"still_queued"`
	}
	_ = json.Unmarshal(raw, &resp)
	res = &runtime.InterruptResult{StillQueued: resp.StillQueued}
	res.Unconfirmed = !r.waitTurnEnd(ctx, ended, interruptWait)
	return res, true, nil
}

// waitTurnEnd waits for the turn to settle, giving up when the session goes away.
func (r *runner) waitTurnEnd(ctx context.Context, ended <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ended:
		return true
	case <-r.exited:
		return false
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func waitClosed(ctx context.Context, ch <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

// --- settings ---

var claudeAliases = []string{"default", "best", "sonnet", "opus", "haiku", "fable", "opusplan", "sonnet[1m]", "opus[1m]", "haiku[1m]", "fable[1m]"}

func (r *runner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	caps := r.Caps()
	// Claude's plan mode is a permission mode; there is no separate collaboration axis.
	if opts.SandboxMode != "" || opts.ServiceTier != "" || opts.CollaborationMode != "" {
		return nil, runtime.ErrUnsupported
	}
	if (opts.Model != "" && !caps.LiveModelSwitch) || (opts.Effort != "" && !caps.LiveEffortSwitch) || (opts.PermissionMode != "" && !caps.LivePermissionSwitch) {
		return nil, runtime.ErrUnsupported
	}
	r.mu.Lock()
	models, resolved, current, partial := r.static.Models, r.static.Resolved, r.s.Model, r.static.Partial
	allowBypass := r.s.AllowBypass
	r.mu.Unlock()
	// The CLI accepts any string for set_model (2.1.325), so the name is checked here,
	// unless the session's own list was lost: then nothing that might be valid is refused.
	if opts.Model != "" && !partial && !knownModel(models, resolved, opts.Model) {
		return nil, fmt.Errorf("claude: unknown model %q: %w", opts.Model, runtime.ErrInvalidOption)
	}
	if opts.Effort != "" && !slices.Contains(effortsFor(models, opts.Model, current), opts.Effort) {
		return nil, fmt.Errorf("claude: unknown effort %q: %w", opts.Effort, runtime.ErrInvalidOption)
	}
	if opts.PermissionMode != "" && !slices.Contains(caps.PermissionModes, opts.PermissionMode) {
		return nil, fmt.Errorf("claude: unknown permission mode %q: %w", opts.PermissionMode, runtime.ErrInvalidOption)
	}
	res := &runtime.ReconfigureResult{}
	if opts.PermissionMode == "bypassPermissions" && !allowBypass {
		// bypassPermissions is refused unless the process was launched allowing it.
		res.RequiresRestart = true
		res.Applied.PermissionMode = opts.PermissionMode
		opts.PermissionMode = ""
	}
	if opts.Model != "" {
		raw, err := r.control(ctx, map[string]any{"subtype": "set_model", "model": opts.Model})
		if err != nil {
			return nil, err
		}
		var resp struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(raw, &resp)
		res.Applied.Model = firstNonEmpty(resp.Model, opts.Model)
	}
	if opts.Effort != "" {
		if _, err := r.control(ctx, map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": opts.Effort}}); err != nil {
			return nil, err
		}
		res.Applied.Effort = opts.Effort
	}
	if opts.PermissionMode != "" {
		_, err := r.control(ctx, map[string]any{"subtype": "set_permission_mode", "mode": opts.PermissionMode})
		var ce *controlError
		switch {
		case errors.As(err, &ce) && ce.Code == "bypass_not_launched":
			res.RequiresRestart = true
			res.Applied.PermissionMode = opts.PermissionMode
		case err != nil:
			return nil, err
		default:
			res.Applied.PermissionMode = opts.PermissionMode
		}
	}
	r.produce(func() []runtime.Event {
		ev := runtime.SessionMetaEvent{}
		changed := false
		if res.Applied.Model != "" && res.Applied.Model != r.s.Model {
			r.s.Model, ev.Model, changed = res.Applied.Model, res.Applied.Model, true
		}
		if res.Applied.Effort != "" && res.Applied.Effort != r.s.Effort {
			r.s.Effort, ev.Effort, changed = res.Applied.Effort, res.Applied.Effort, true
		}
		if !res.RequiresRestart && res.Applied.PermissionMode != "" && res.Applied.PermissionMode != r.s.PermissionMode {
			r.s.PermissionMode, ev.PermissionMode, changed = res.Applied.PermissionMode, res.Applied.PermissionMode, true
		}
		if !changed {
			return nil
		}
		ev.EventMeta = r.meta(r.host.Now(), "")
		return []runtime.Event{ev}
	})
	return res, nil
}

func knownModel(models []runtime.Model, resolved []string, name string) bool {
	if slices.Contains(claudeAliases, strings.ToLower(name)) {
		return true
	}
	trim := func(s string) string { return strings.ToLower(strings.TrimSuffix(s, "[1m]")) }
	for _, m := range models {
		if trim(m.ID) == trim(name) {
			return true
		}
	}
	for _, rn := range resolved {
		if trim(rn) == trim(name) {
			return true
		}
	}
	return false
}

// effortsFor lists the effort levels of the named model (or the current one).
func effortsFor(models []runtime.Model, name, current string) []string {
	want := strings.ToLower(firstNonEmpty(name, current))
	for _, m := range models {
		if strings.ToLower(m.ID) == want && len(m.Efforts) > 0 {
			return m.Efforts
		}
	}
	for _, m := range models {
		if m.ID == "default" && len(m.Efforts) > 0 {
			return m.Efforts
		}
	}
	return []string{"low", "medium", "high", "xhigh", "max"}
}

func (r *runner) Models(context.Context) ([]runtime.Model, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.static.Models)
	for i := range out {
		out[i].Current = r.s.Model != "" && strings.EqualFold(out[i].ID, r.s.Model)
	}
	return out, nil
}

func (r *runner) Commands(context.Context) ([]runtime.Command, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.static.Commands), nil
}

// --- context and history ---

func (r *runner) Compact(ctx context.Context, instructions string) error {
	if !r.Caps().Compact {
		return runtime.ErrUnsupported
	}
	text := strings.TrimSpace("/compact " + instructions)
	_, err := r.sendContent(ctx, runtime.TurnInput{Text: text}, runtime.WhenNowIfIdle, text, runtime.TriggerCompaction)
	return err
}

func (r *runner) SideQuestion(ctx context.Context, req runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	if !r.Caps().SideQuestion {
		return nil, runtime.ErrUnsupported
	}
	body := map[string]any{"subtype": "side_question", "question": req.Question}
	if len(req.History) > 0 {
		h := make([]map[string]string, 0, len(req.History))
		for _, qa := range req.History {
			h = append(h, map[string]string{"question": qa.Question, "response": qa.Response})
		}
		body["history"] = h
	}
	raw, err := r.control(ctx, body)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Response  string `json:"response"`
		Synthetic bool   `json:"synthetic"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("claude side_question: %w", err)
	}
	return &runtime.SideQuestionResult{Answer: resp.Response, Synthetic: resp.Synthetic}, nil
}

// --- background work ---

func (r *runner) BackgroundTasks(context.Context) ([]runtime.BackgroundTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []runtime.BackgroundTask
	for _, id := range r.s.TaskOrder {
		if t := r.s.Tasks[id]; t != nil && t.Running && t.Shown {
			out = append(out, t.Task)
		}
	}
	return out, nil
}

func (r *runner) StopTask(ctx context.Context, req runtime.StopTaskReq) error {
	caps := r.Caps()
	if req.All {
		if !caps.StopAllTasks {
			return runtime.ErrUnsupported
		}
	} else if !caps.StopSingleTask {
		return runtime.ErrUnsupported
	}
	id := req.TaskID
	if id == "" && req.ToolUseID != "" {
		r.mu.Lock()
		for tid, t := range r.s.Tasks {
			if t.Task.ToolUseID == req.ToolUseID {
				id = tid
			}
		}
		r.mu.Unlock()
	}
	if id == "" {
		return runtime.ErrNotFound
	}
	_, err := r.control(ctx, map[string]any{"subtype": "stop_task", "task_id": id})
	return err
}

func (r *runner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.goneLocked():
		return true, ""
	case r.s.Turn != nil || r.s.AutoPending || r.s.OpenerPending != "":
		return false, "active turn"
	case len(r.s.Pending) > 0:
		return false, "pending interaction"
	case r.s.Crons > 0:
		return false, "scheduled wake-up"
	}
	for _, m := range r.s.Sent {
		if m.State != "started" {
			return false, "queued message"
		}
	}
	for _, t := range r.s.Tasks {
		// A foreground command is part of its turn; only background work keeps the process.
		if t.Running && t.Shown {
			return false, "background task running"
		}
	}
	return true, ""
}

// closeWait bounds each step of a graceful Close.
var closeWait = 10 * time.Second

// Close ends the process: a graceful Close stops the turn, closes the input and, if the
// CLI does not exit, terminates it. A ctx already ended does nothing. Otherwise ctx
// bounds the waits: once it ends, Close returns its error after closing the input
// (when the turn was stopped), without escalating.
func (r *runner) Close(ctx context.Context, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.goneLocked() {
		// Exited, or detached: a detached runner no longer owns the process.
		r.mu.Unlock()
		return nil
	}
	// The intent is part of the state, so an exit seen after a daemon restart is still
	// reported as asked for (killed, turn interrupted). It is saved once the step that
	// ends the process went through, and undone when that step failed.
	prevClosing, prevForced := r.closing, r.forced
	r.closing = true
	r.forced = r.forced || force
	running := r.s.Turn != nil || r.s.OpenerPending != "" || r.s.AutoPending
	r.mu.Unlock()
	undo := func() {
		r.mu.Lock()
		r.closing, r.forced = prevClosing, prevForced
		r.mu.Unlock()
	}
	save := func() {
		r.produce(func() []runtime.Event {
			r.s.Closing, r.s.Forced = r.closing || r.s.Closing, r.forced || r.s.Forced
			return nil
		})
	}
	if force {
		if err := r.tr.Terminate(ctx, true); err != nil {
			undo()
			return err
		}
		save()
		waitClosed(ctx, r.exited, closeWait)
		return nil
	}
	if running {
		// The CLI exits on end of input only once idle; stop the turn first. Its input is
		// closed only once the CLI has the interrupt: a turn left running with no input
		// would go on to its end, its permission requests refused.
		_, written, err := r.interrupt(ctx)
		if !written && !errors.Is(err, runtime.ErrNoActiveTurn) && !r.gone() {
			undo()
			return err
		}
	}
	// The input is closed even when ctx ended meanwhile (ctx only bounds the waits;
	// left open, the CLI would idle on after its turn), but never by a runner that is
	// gone: a detached runner no longer owns the process.
	if r.gone() {
		undo()
		return nil
	}
	if err := r.tr.CloseStdin(); err != nil {
		undo()
		return err
	}
	save()
	if r.waitExit(ctx, closeWait) {
		return nil
	}
	if stop, err := r.closeStopped(ctx); stop {
		return err
	}
	_ = r.tr.Terminate(ctx, false)
	if r.waitExit(ctx, closeWait) {
		return nil
	}
	if stop, err := r.closeStopped(ctx); stop {
		return err
	}
	r.mu.Lock()
	r.forced = true
	r.mu.Unlock()
	if r.tr.Terminate(ctx, true) == nil {
		save()
	}
	r.waitExit(ctx, closeWait)
	return nil
}

// closeStopped reports that a graceful Close must not escalate: the runner exited or
// was detached (nil error), or the caller's context ended (its error).
func (r *runner) closeStopped(ctx context.Context) (bool, error) {
	if r.gone() {
		return true, nil
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	return false, nil
}

func (r *runner) gone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.goneLocked()
}

// waitExit waits for the runner to stop reading (exit or detach), checking that first.
func (r *runner) waitExit(ctx context.Context, d time.Duration) bool {
	select {
	case <-r.exited:
		return true
	default:
	}
	return waitClosed(ctx, r.exited, d)
}

// closingLocked and forcedLocked combine a Close in progress with one saved before a
// restart. Caller holds mu.
func (r *runner) closingLocked() bool { return r.closing || r.s.Closing }
func (r *runner) forcedLocked() bool  { return r.forced || r.s.Forced }

// version is the CLI version the handshake reported.
func (r *runner) version() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.s.Version
}
