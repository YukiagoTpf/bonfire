package codex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type pendingCall struct {
	ch     chan rpcResult
	method string
}

type rpcResult struct {
	raw json.RawMessage
	err error
}

type openIx struct {
	id         string
	rpcID      json.RawMessage
	itemID     string
	approvalID string
	kind       runtime.InteractionKind
	detail     string // command | file | permissions | question | form
	turnID     string
	answering  bool
	payload    json.RawMessage
	card       runtime.InteractionOpenedEvent
}

type queuedMsg struct {
	id       string
	clientID string
	text     string
	cut      bool // text is a stored prefix restored by Attach
	textLen  int
	turnID   string
	started  bool
}

// userSend is the Send(WhenNowIfIdle) whose turn/start is in flight. It is
// claimed (turned into the user's TurnStarted) by whichever comes first in the
// read loop: the turn/start result, or turn/started for its turn.
type userSend struct {
	in     runtime.TurnInput
	turnID string // the result's turn id, set when another turn was still running
}

type runner struct {
	host     runtime.Host
	tr       runtime.Transport
	holderID string
	caps     runtime.Caps

	ref       runtime.SessionRef
	historyID string
	cwd       string
	launcher  runtime.LauncherConfig
	options   runtime.SessionOptions

	model  string
	effort string

	mu             sync.Mutex
	nextRPC        int
	eventSeq       uint64
	lastFrame      uint64
	skipSeq        uint64
	activeTurn     string
	send           *userSend
	expectCompact  bool
	holderDetached bool
	closing        bool
	forced         bool
	turnWait       chan struct{}
	planPending    bool
	questionsLive  bool
	explicitCollab string
	settingsRev    uint64
	granular       json.RawMessage
	sandboxes      map[string]json.RawMessage
	profile        string
	forking        int
	forkKids       map[string]struct{}
	partial        []byte
	userMsgs       map[string]int
	clientByText   map[string]string
	pending        map[string]pendingCall
	openIxs        map[string]*openIx
	openTools      map[string]string
	fileNotes      map[string]string
	queued         map[string]queuedMsg
	queuedByClient map[string]string
	turnUsage      map[string]*runtime.TurnUsage
	turnDone       map[string]struct{}
	bgTasks        map[string]runtime.BackgroundTask
	mcpOrder       []string
	mcpStatus      map[string]runtime.McpServerStatus
	stderr         bytes.Buffer
	exited         bool
	closeReason    runtime.CloseReason
	exitCode       int
	exitErr        string

	events       chan runtime.Event
	eventsClosed bool
	// frameMu covers one whole frame plus its checkpoint. Off-frame checkpoints
	// (Respond, Reconfigure) take it too, and never while waiting on the agent.
	// Lock order is frameMu, then emitMu, then mu.
	frameMu sync.Mutex
	emitMu  sync.Mutex
	done    chan struct{}
	once    sync.Once
}

func newRunner(host runtime.Host, tr runtime.Transport, holderID string, req runtime.OpenReq) *runner {
	caps := baseCaps()
	// Questions are only delivered in plan collaboration mode.
	caps.Questions = false
	r := &runner{
		host:           host,
		tr:             tr,
		holderID:       holderID,
		caps:           caps,
		cwd:            req.Cwd,
		launcher:       req.Launcher,
		options:        req.Options,
		effort:         req.Options.Effort,
		explicitCollab: req.Options.CollaborationMode,
		nextRPC:        1,
		sandboxes:      map[string]json.RawMessage{},
		forkKids:       map[string]struct{}{},
		userMsgs:       map[string]int{},
		clientByText:   map[string]string{},
		pending:        map[string]pendingCall{},
		openIxs:        map[string]*openIx{},
		openTools:      map[string]string{},
		fileNotes:      map[string]string{},
		queued:         map[string]queuedMsg{},
		queuedByClient: map[string]string{},
		turnUsage:      map[string]*runtime.TurnUsage{},
		turnDone:       map[string]struct{}{},
		bgTasks:        map[string]runtime.BackgroundTask{},
		mcpStatus:      map[string]runtime.McpServerStatus{},
		events:         make(chan runtime.Event, 512),
		done:           make(chan struct{}),
	}
	if r.explicitCollab == runtime.CollaborationPlan {
		r.questionsLive = true
		r.caps.Questions = true
	}
	r.permCapsLocked()
	return r
}

func (r *runner) Ref() runtime.SessionRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ref
}

func (r *runner) HolderID() string { return r.holderID }

func (r *runner) Caps() runtime.Caps {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.caps
}

func (r *runner) Events() <-chan runtime.Event { return r.events }

func (r *runner) State() runtime.RunnerState {
	r.emitMu.Lock()
	seq := r.eventSeq
	r.emitMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked(seq)
}

const (
	// maxStoredText bounds each text field of a pending card kept across a
	// daemon restart. The live card is never cut; a stored one that is says so.
	maxStoredText = 4 << 10
	// maxStoredQueueText bounds a queued message's text in the checkpoint.
	// The full text went out in its QueueEvent.
	maxStoredQueueText = 256
	maxStoredQueue     = 32
	maxStoredMcp       = 32
	maxStoredIxs       = 64
)

// cutText cuts s to at most n bytes on a rune boundary and says how much is gone.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const markRoom = 40 // "\n[cut: N more bytes]"
	keep := max(n-markRoom, 0)
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep] + fmt.Sprintf("\n[cut: %d more bytes]", len(s)-keep)
}

// prefixText cuts s to at most n bytes on a rune boundary.
func prefixText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// storeCard is the pending card as the checkpoint keeps it. The command text
// is kept once: Summary repeats Input for commands and file changes, Input
// repeats the payload for permission requests, and an amendment option's
// native data repeats its id. loadCard puts all of it back.
func storeCard(card runtime.InteractionOpenedEvent, payload json.RawMessage) (runtime.InteractionOpenedEvent, storedCardText) {
	card.EventMeta = runtime.EventMeta{TurnID: card.TurnID}
	var text storedCardText
	if card.Permission == nil {
		return card, text
	}
	p := *card.Permission
	if p.Input != "" && p.Input == string(payload) {
		text.InputIsPayload = true
		p.Input = ""
	}
	if p.Summary != "" && p.Summary == card.Permission.Input {
		text.SummaryIsInput = true
		p.Summary = ""
	}
	p.Input = cutText(p.Input, maxStoredText)
	p.Summary = cutText(p.Summary, maxStoredText)
	p.Reason = cutText(p.Reason, maxStoredText)
	if len(p.Options) > 0 {
		opts := make([]runtime.PermissionOption, len(p.Options))
		for i, o := range p.Options {
			if o.ID == string(o.NativeData) {
				o.NativeData = nil
			}
			opts[i] = o
		}
		p.Options = opts
	}
	card.Permission = &p
	return card, text
}

// loadCard undoes storeCard.
func loadCard(card runtime.InteractionOpenedEvent, text storedCardText, payload json.RawMessage) runtime.InteractionOpenedEvent {
	if card.Permission == nil {
		return card
	}
	p := *card.Permission
	if text.InputIsPayload {
		p.Input = string(payload)
	}
	if text.SummaryIsInput {
		p.Summary = p.Input
	}
	if len(p.Options) > 0 {
		opts := make([]runtime.PermissionOption, len(p.Options))
		for i, o := range p.Options {
			stored := bytes.TrimSpace(o.NativeData)
			if (len(stored) == 0 || bytes.Equal(stored, []byte("null"))) && strings.HasPrefix(o.ID, "{") && json.Valid([]byte(o.ID)) {
				o.NativeData = json.RawMessage(o.ID)
			}
			opts[i] = o
		}
		p.Options = opts
	}
	card.Permission = &p
	return card
}

// snapshotLocked copies the checkpoint. Caller holds r.mu.
func (r *runner) snapshotLocked(eventSeq uint64) runtime.RunnerState {
	st := storedState{
		NextEventSeq:   eventSeq,
		NextRPC:        r.nextRPC,
		PlanPending:    r.planPending,
		Model:          r.model,
		Effort:         r.effort,
		QuestionsLive:  r.questionsLive,
		ExplicitCollab: r.explicitCollab,
		Granular:       r.granular,
		Profile:        r.profile,
		Closing:        r.closing,
		Forced:         r.forced,
		PartialB64:     base64.StdEncoding.EncodeToString(r.partial),
		Exited:         r.exited,
		CloseReason:    string(r.closeReason),
		ExitCode:       r.exitCode,
		ExitErr:        r.exitErr,
	}
	if len(r.sandboxes) > 0 {
		st.Sandboxes = make(map[string]json.RawMessage, len(r.sandboxes))
		for mode, obj := range r.sandboxes {
			st.Sandboxes[mode] = obj
		}
	}
	for _, ix := range r.openIxs {
		card, text := storeCard(ix.card, ix.payload)
		st.Interactions = append(st.Interactions, storedIx{
			ID: ix.id, RPCID: string(ix.rpcID), ItemID: ix.itemID, ApprovalID: ix.approvalID,
			Kind: string(ix.kind), Detail: ix.detail, TurnID: ix.turnID,
			Payload: append(json.RawMessage(nil), ix.payload...),
			Card:    card,
			Text:    text,
		})
		if len(st.Interactions) >= maxStoredIxs {
			break
		}
	}
	for _, q := range r.queued {
		textLen := q.textLen
		if !q.cut {
			textLen = len(q.text)
		}
		st.Queued = append(st.Queued, storedQueue{
			ID: q.id, ClientID: q.clientID, Text: prefixText(q.text, maxStoredQueueText), TextLen: textLen,
			TurnID: q.turnID, Started: q.started,
		})
		if len(st.Queued) >= maxStoredQueue {
			break
		}
	}
	for id, turnID := range r.openTools {
		st.Tools = append(st.Tools, storedTool{ID: id, TurnID: turnID})
	}
	nTasks := 0
	for _, t := range r.bgTasks {
		if t.State == "completed" {
			continue
		}
		st.Tasks = append(st.Tasks, t)
		nTasks++
		if nTasks >= 16 {
			break
		}
	}
	for _, name := range r.mcpOrder {
		s := r.mcpStatus[name]
		s.Error = prefixText(s.Error, 256)
		st.Mcp = append(st.Mcp, s)
		if len(st.Mcp) >= maxStoredMcp {
			break
		}
	}
	blob, _ := json.Marshal(st)
	return runtime.RunnerState{
		Version:      1,
		Ref:          r.ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastFrame,
		Launcher:     r.launcher,
		Cwd:          r.cwd,
		Options:      r.options,
		HistoryID:    r.historyID,
		ActiveTurnID: r.activeTurn,
		AdapterState: blob,
	}
}

func (r *runner) handshake(ctx context.Context, req runtime.OpenReq) error {
	go r.loop()
	if _, err := r.call(ctx, "initialize", initializeParams()); err != nil {
		return fmt.Errorf("codex initialize: %w%s", err, r.stderrSuffix())
	}
	if err := r.notify(ctx, "initialized", nil); err != nil {
		return err
	}
	params := map[string]any{}
	method := "thread/start"
	if req.ResumeNativeID != "" {
		method = "thread/resume"
		params["threadId"] = req.ResumeNativeID
		params["excludeTurns"] = true
	} else {
		params["ephemeral"] = false
		var roots []string
		if req.Cwd != "" {
			roots = append(roots, req.Cwd)
		}
		roots = append(roots, req.ExtraReadDirs...)
		if len(req.ExtraReadDirs) > 0 {
			params["runtimeWorkspaceRoots"] = roots
		}
	}
	if req.Cwd != "" {
		params["cwd"] = req.Cwd
	}
	if req.Options.Model != "" {
		params["model"] = req.Options.Model
	}
	r.mu.Lock()
	approval := r.openApprovalLocked(req.Options.PermissionMode)
	r.mu.Unlock()
	if approval != nil {
		params["approvalPolicy"] = approval
	}
	if key, val := openSandbox(req.Options.SandboxMode); key != "" {
		params[key] = val
	}
	if req.Options.ServiceTier != "" {
		params["serviceTier"] = req.Options.ServiceTier
	}
	raw, err := r.call(ctx, method, params)
	if err != nil {
		return fmt.Errorf("codex %s: %w%s", method, err, r.stderrSuffix())
	}
	r.applyThread(raw, req.ResumeNativeID)
	if r.ref.NativeID == "" {
		return fmt.Errorf("codex %s: response missing thread id", method)
	}
	return nil
}

func (r *runner) applyThread(raw json.RawMessage, resumeID string) {
	var body struct {
		Thread struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"thread"`
		Model           string          `json:"model"`
		ReasoningEffort string          `json:"reasoningEffort"`
		ApprovalPolicy  json.RawMessage `json:"approvalPolicy"`
		Sandbox         json.RawMessage `json:"sandbox"`
		Profile         json.RawMessage `json:"activePermissionProfile"`
		ServiceTier     string          `json:"serviceTier"`
	}
	_ = json.Unmarshal(raw, &body)
	id := body.Thread.ID
	if id == "" {
		id = resumeID
	}
	r.mu.Lock()
	r.ref = runtime.SessionRef{Agent: runtime.KindCodex, NativeID: id}
	if body.Model != "" {
		r.model = body.Model
		r.options.Model = body.Model
	}
	if body.ReasoningEffort != "" && r.effort == "" {
		r.effort = body.ReasoningEffort
		r.options.Effort = body.ReasoningEffort
	}
	r.noteApprovalLocked(body.ApprovalPolicy)
	r.noteSandboxLocked(body.Sandbox, body.Profile)
	if body.ServiceTier != "" {
		r.options.ServiceTier = body.ServiceTier
	}
	r.historyID = id
	r.permCapsLocked()
	r.mu.Unlock()
	r.emit(runtime.SessionBoundEvent{
		EventMeta: r.meta(""),
		Ref:       r.ref,
		HistoryID: r.historyID,
	})
	r.emit(r.metaEvent(""))
	r.checkpoint()
}

func (r *runner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	switch in.EffectiveWhen() {
	case runtime.WhenSteer:
		if !r.caps.Steer {
			return nil, runtime.ErrUnsupported
		}
		r.mu.Lock()
		busy := r.activeTurn != ""
		r.mu.Unlock()
		if !busy {
			return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
		}
		return r.steer(ctx, in)
	case runtime.WhenAfterTurn:
		if !r.caps.QueueAfterTurn {
			return nil, runtime.ErrUnsupported
		}
		r.mu.Lock()
		busy := r.activeTurn != ""
		r.mu.Unlock()
		if !busy {
			return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
		}
		return r.enqueue(ctx, in)
	default:
		r.mu.Lock()
		if r.activeTurn != "" || r.send != nil {
			r.mu.Unlock()
			return nil, runtime.ErrTurnBusy
		}
		s := &userSend{in: in}
		r.send = s
		r.mu.Unlock()
		res, err := r.startTurn(ctx, in)
		if err != nil {
			r.mu.Lock()
			// Not claimed: nothing announced this turn, so nothing ends it.
			// If the request did land, its turn/started reads as the agent's own turn.
			if r.send == s {
				r.send = nil
			}
			r.mu.Unlock()
		}
		return res, err
	}
}

// startTurn writes turn/start for the in-flight r.send. The read loop claims
// the turn when the result (or turn/started) arrives, before the result is
// handed back here, so the runner is busy by the time Send returns.
func (r *runner) startTurn(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	threadID := r.Ref().NativeID
	if threadID == "" {
		return nil, runtime.ErrSessionClosed
	}
	input, err := r.userInput(ctx, in)
	if err != nil {
		return nil, err
	}
	params := map[string]any{
		"threadId": threadID,
		"input":    input,
	}
	if in.ClientMsgID != "" {
		params["clientUserMessageId"] = in.ClientMsgID
	}
	r.mu.Lock()
	if r.effort != "" {
		params["effort"] = r.effort
	}
	if r.options.ServiceTier != "" {
		params["serviceTier"] = r.options.ServiceTier
	}
	// A finished plan does not switch mode. Only an explicit signal does.
	if mode := r.explicitCollab; mode == "plan" || mode == "default" {
		params["collaborationMode"] = map[string]any{
			"mode": mode,
			"settings": map[string]any{
				"model":                  emptyAsNil(r.model),
				"reasoning_effort":       emptyAsNil(r.effort),
				"developer_instructions": nil,
			},
		}
	}
	clientText := ""
	if in.ClientMsgID != "" {
		clientText = in.Text
		r.clientByText[in.Text] = in.ClientMsgID
	}
	r.mu.Unlock()
	raw, err := r.call(ctx, "turn/start", params)
	if err != nil {
		if clientText != "" {
			r.mu.Lock()
			if r.clientByText[clientText] == in.ClientMsgID {
				delete(r.clientByText, clientText)
			}
			r.mu.Unlock()
		}
		return nil, err
	}
	r.mu.Lock()
	if mode := r.explicitCollab; mode == runtime.CollaborationDefault {
		r.planPending = false
		r.questionsLive = false
		r.caps.Questions = false
	} else if mode == runtime.CollaborationPlan {
		r.questionsLive = true
		r.caps.Questions = true
	}
	r.mu.Unlock()
	return &runtime.SendResult{MessageID: turnIDOf(raw), Disposition: runtime.DispositionStarted}, nil
}

// turnIDOf reads turn.id from a turn/start result or a turn notification.
func turnIDOf(raw json.RawMessage) string {
	var body struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(raw, &body)
	return body.Turn.ID
}

func (r *runner) steer(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	r.mu.Lock()
	turnID := r.activeTurn
	threadID := r.ref.NativeID
	r.mu.Unlock()
	if turnID == "" {
		return nil, runtime.ErrNoActiveTurn
	}
	input, err := r.userInput(ctx, in)
	if err != nil {
		return nil, err
	}
	params := map[string]any{
		"threadId":       threadID,
		"expectedTurnId": turnID,
		"input":          input,
	}
	if in.ClientMsgID != "" {
		params["clientUserMessageId"] = in.ClientMsgID
		r.mu.Lock()
		r.clientByText[in.Text] = in.ClientMsgID
		r.mu.Unlock()
	}
	raw, err := r.call(ctx, "turn/steer", params)
	if err != nil {
		r.mu.Lock()
		if in.ClientMsgID != "" && r.clientByText[in.Text] == in.ClientMsgID {
			delete(r.clientByText, in.Text)
		}
		gone := r.activeTurn != turnID
		r.mu.Unlock()
		if gone {
			return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
		}
		return nil, err
	}
	var body struct {
		TurnID string `json:"turnId"`
	}
	_ = json.Unmarshal(raw, &body)
	id := body.TurnID
	if id == "" {
		id = turnID
	}
	return &runtime.SendResult{MessageID: id, Disposition: runtime.DispositionSteered}, nil
}

func (r *runner) enqueue(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	threadID := r.Ref().NativeID
	clientID := in.ClientMsgID
	if clientID == "" {
		clientID = fmt.Sprintf("q-%d", r.peekRPC())
	}
	input, err := r.userInput(ctx, in)
	if err != nil {
		return nil, err
	}
	raw, err := r.call(ctx, "thread/queue/add", map[string]any{
		"threadId":            threadID,
		"clientUserMessageId": clientID,
		"input":               input,
	})
	if err != nil {
		return nil, err
	}
	var body struct {
		QueuedSubmission struct {
			ID string `json:"id"`
		} `json:"queuedSubmission"`
	}
	_ = json.Unmarshal(raw, &body)
	id := body.QueuedSubmission.ID
	r.mu.Lock()
	r.queued[id] = queuedMsg{id: id, clientID: clientID, text: in.Text}
	if clientID != "" {
		r.queuedByClient[clientID] = id
	}
	r.mu.Unlock()
	r.emit(runtime.QueueEvent{
		EventMeta:   r.meta(""),
		MessageID:   id,
		ClientMsgID: clientID,
		State:       runtime.QueueQueued,
		Text:        in.Text,
	})
	r.checkpoint()
	return &runtime.SendResult{MessageID: id, Disposition: runtime.DispositionQueued}, nil
}

// withdrawnText is the text handed back for a withdrawn message. After Attach
// only a prefix is stored; the client's own copy wins when it fits that prefix.
func withdrawnText(q queuedMsg, clientText string) string {
	if !q.cut {
		if q.text != "" {
			return q.text
		}
		return clientText
	}
	if strings.HasPrefix(clientText, q.text) && len(clientText) == q.textLen {
		return clientText
	}
	return q.text
}

func (r *runner) QueueAction(ctx context.Context, req runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	switch req.Kind {
	case runtime.QueueWithdraw:
		if !r.caps.WithdrawQueued {
			return nil, runtime.ErrUnsupported
		}
		id := req.MessageID
		if id == "" {
			return nil, runtime.ErrNotFound
		}
		r.mu.Lock()
		q := r.queued[id]
		r.mu.Unlock()
		text := withdrawnText(q, req.Text)
		raw, err := r.call(ctx, "thread/queue/delete", map[string]any{
			"threadId":           r.Ref().NativeID,
			"queuedSubmissionId": id,
		})
		if err != nil {
			return nil, err
		}
		var body struct {
			Deleted bool `json:"deleted"`
		}
		_ = json.Unmarshal(raw, &body)
		if !body.Deleted {
			return nil, fmt.Errorf("codex thread/queue/delete: not deleted")
		}
		r.mu.Lock()
		delete(r.queued, id)
		if q.clientID != "" {
			delete(r.queuedByClient, q.clientID)
		}
		r.mu.Unlock()
		r.emit(runtime.QueueEvent{
			EventMeta: r.meta(""),
			MessageID: id,
			State:     runtime.QueueCancelled,
			Text:      text,
		})
		r.checkpoint()
		return &runtime.QueueActionResult{WithdrawnText: text}, nil
	case runtime.QueueClear:
		return nil, runtime.ErrUnsupported
	case runtime.QueueSendNow:
		return nil, runtime.ErrUnsupported
	default:
		return nil, runtime.ErrUnsupported
	}
}

func (r *runner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	if !r.caps.Interrupt {
		return nil, runtime.ErrUnsupported
	}
	r.mu.Lock()
	turnID := r.activeTurn
	threadID := r.ref.NativeID
	r.mu.Unlock()
	if turnID == "" {
		return nil, runtime.ErrNoActiveTurn
	}
	r.cancelOpen(ctx, turnID)
	if _, err := r.call(ctx, "turn/interrupt", map[string]any{
		"threadId": threadID,
		"turnId":   turnID,
	}); err != nil {
		return nil, err
	}
	if !r.waitTurnEnd(ctx, turnID) {
		return &runtime.InterruptResult{Unconfirmed: true}, nil
	}
	return &runtime.InterruptResult{}, nil
}

// waitTurnEnd waits for turn/completed (or the process exit that settles the
// turn). A detached holder will not report either, so it stops waiting at once.
func (r *runner) waitTurnEnd(ctx context.Context, turnID string) bool {
	timer := time.NewTimer(runtime.DefaultInterruptConfirmTimeout)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if r.activeTurn != turnID || r.exited {
			r.mu.Unlock()
			return true
		}
		if r.holderDetached {
			r.mu.Unlock()
			return false
		}
		ch := r.turnWait
		if ch == nil {
			ch = make(chan struct{})
			r.turnWait = ch
		}
		r.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// cancelReply is Codex's own "the user did not answer" for a pending request.
// Command and file approvals have a cancel decision, a permissions request is
// answered with an empty grant, a form with the cancel action. A question has
// no cancel in ToolRequestUserInputResponse, so ok is false.
//
// When the contract's Resolution.Cancel reaches this branch, Respond maps it
// here; ok == false becomes ErrUnsupported (questions) and forms keep their
// own FormCancel action.
func cancelReply(ix *openIx) (result any, ok bool) {
	switch ix.detail {
	case "form":
		return map[string]any{"action": "cancel", "content": nil, "_meta": nil}, true
	case "permissions":
		return map[string]any{"permissions": map[string]any{}, "scope": "turn"}, true
	case "question":
		return nil, false
	default:
		return map[string]any{"decision": "cancel"}, true
	}
}

func (r *runner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	if res.Kind != runtime.InteractionPermission && res.Kind != runtime.InteractionQuestion && res.Kind != runtime.InteractionForm && res.Kind != "" {
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	ix := r.openIxs[interactionID]
	if ix == nil || ix.answering {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	ix.answering = true
	r.mu.Unlock()
	rollback := func() {
		r.mu.Lock()
		if cur := r.openIxs[interactionID]; cur != nil {
			cur.answering = false
		}
		r.mu.Unlock()
	}
	var result any
	switch ix.detail {
	case "permissions":
		if res.Permission == nil || res.Permission.OptionID == "" {
			rollback()
			return runtime.ErrInvalidOption
		}
		if res.Permission.OptionID == "decline" {
			result, _ = cancelReply(ix)
			break
		}
		scope := "turn"
		if res.Permission.OptionID == "session" {
			scope = "session"
		}
		result = map[string]any{"permissions": json.RawMessage(ix.payload), "scope": scope}
	case "form":
		action := "cancel"
		var content any
		if res.Form != nil && res.Form.Action != "" {
			action = string(res.Form.Action)
			content = res.Form.Content
		}
		result = map[string]any{"action": action, "content": content, "_meta": nil}
	case "question":
		answers := map[string]any{}
		for _, a := range res.Answers {
			sel := a.Selected
			if len(sel) == 0 && a.Text != "" {
				sel = []string{a.Text}
			}
			answers[a.QuestionID] = map[string]any{"answers": sel}
		}
		result = map[string]any{"answers": answers}
	default:
		if res.Permission == nil || res.Permission.OptionID == "" {
			rollback()
			return runtime.ErrInvalidOption
		}
		result = map[string]any{"decision": decisionValue(res.Permission.OptionID)}
	}
	if err := r.reply(ctx, ix.rpcID, result); err != nil {
		rollback()
		return err
	}
	r.settleIx(interactionID, runtime.IxResolved)
	return nil
}

// knownModel resolves a model id or display name to the id Codex takes.
func (r *runner) knownModel(ctx context.Context, name string) (string, error) {
	r.mu.Lock()
	current := r.model
	r.mu.Unlock()
	if name == current {
		return name, nil
	}
	models, err := r.Models(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range models {
		if m.ID == name {
			return m.ID, nil
		}
	}
	for _, m := range models {
		if m.Label == name {
			return m.ID, nil
		}
	}
	return "", fmt.Errorf("%w: model %q", runtime.ErrInvalidOption, name)
}

func canonicalCollab(mode string) (string, error) {
	switch mode {
	case "", runtime.CollaborationDefault, runtime.CollaborationPlan:
		return mode, nil
	default:
		return "", fmt.Errorf("%w: collaboration mode %q", runtime.ErrUnsupported, mode)
	}
}

func (r *runner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	mode := opts.CollaborationMode
	if mode != "" {
		var err error
		mode, err = canonicalCollab(mode)
		if err != nil {
			return nil, err
		}
	}
	if opts.PermissionMode != "" || opts.SandboxMode != "" {
		if !r.caps.LivePermissionSwitch {
			return nil, runtime.ErrUnsupported
		}
	}
	params := map[string]any{"threadId": r.Ref().NativeID}
	model := opts.Model
	if model != "" {
		id, err := r.knownModel(ctx, model)
		if err != nil {
			return nil, err
		}
		model = id
		params["model"] = model
	}
	if opts.Effort != "" {
		params["effort"] = opts.Effort
	}
	if opts.ServiceTier != "" {
		params["serviceTier"] = opts.ServiceTier
	}
	r.mu.Lock()
	if opts.PermissionMode != "" {
		policy, err := r.approvalUpdateLocked(opts.PermissionMode)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		params["approvalPolicy"] = policy
	}
	if opts.SandboxMode != "" {
		key, val, err := r.sandboxUpdateLocked(opts.SandboxMode)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		params[key] = val
	}
	r.mu.Unlock()
	if len(params) == 1 {
		if mode != "" {
			r.mu.Lock()
			r.applyCollabLocked(mode)
			r.mu.Unlock()
			meta := r.metaEvent("")
			caps := r.Caps()
			meta.Caps = &caps
			r.emit(meta)
			r.checkpoint()
		}
		r.mu.Lock()
		applied := r.options
		r.mu.Unlock()
		return &runtime.ReconfigureResult{Applied: applied, EffectiveNextTurn: mode != ""}, nil
	}
	// thread/settings/update returns {}. The notification is the applied state.
	// If it arrives before we record the request, do not overwrite it.
	r.mu.Lock()
	seen := r.settingsRev
	r.mu.Unlock()
	if _, err := r.call(ctx, "thread/settings/update", params); err != nil {
		return nil, err
	}
	if mode != "" {
		r.mu.Lock()
		r.applyCollabLocked(mode)
		r.mu.Unlock()
	}
	r.mu.Lock()
	if r.settingsRev == seen {
		if model != "" {
			r.model = model
			r.options.Model = model
		}
		if opts.Effort != "" {
			r.effort = opts.Effort
			r.options.Effort = opts.Effort
		}
		if opts.ServiceTier != "" {
			r.options.ServiceTier = opts.ServiceTier
		}
		if opts.PermissionMode != "" {
			r.options.PermissionMode = opts.PermissionMode
		}
		if opts.SandboxMode != "" {
			r.options.SandboxMode = opts.SandboxMode
		}
	}
	applied := r.options
	caps := r.caps
	r.mu.Unlock()
	meta := r.metaEvent("")
	if mode != "" {
		meta.Caps = &caps
	}
	r.emit(meta)
	r.checkpoint()
	return &runtime.ReconfigureResult{Applied: applied, EffectiveNextTurn: true}, nil
}

// maxListPages bounds paging through a list the server returns in pages.
const maxListPages = 50

func (r *runner) Models(ctx context.Context) ([]runtime.Model, error) {
	type modelRow struct {
		ID          string   `json:"id"`
		DisplayName string   `json:"displayName"`
		Description string   `json:"description"`
		IsDefault   bool     `json:"isDefault"`
		Modalities  []string `json:"inputModalities"`
		Efforts     []struct {
			ReasoningEffort string `json:"reasoningEffort"`
		} `json:"supportedReasoningEfforts"`
	}
	var rows []modelRow
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := r.call(ctx, "model/list", params)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data       []modelRow `json:"data"`
			NextCursor *string    `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}
		rows = append(rows, body.Data...)
		if body.NextCursor == nil || *body.NextCursor == "" || *body.NextCursor == cursor {
			break
		}
		cursor = *body.NextCursor
	}
	r.mu.Lock()
	currentID := r.model
	r.mu.Unlock()
	out := make([]runtime.Model, 0, len(rows))
	for _, m := range rows {
		eff := make([]string, 0, len(m.Efforts))
		for _, e := range m.Efforts {
			if e.ReasoningEffort != "" {
				eff = append(eff, e.ReasoningEffort)
			}
		}
		img := false
		for _, mod := range m.Modalities {
			if mod == "image" {
				img = true
			}
		}
		cur := m.ID == currentID
		if currentID == "" {
			cur = m.IsDefault
		}
		out = append(out, runtime.Model{
			ID:            m.ID,
			Label:         m.DisplayName,
			Description:   m.Description,
			Current:       cur,
			Efforts:       eff,
			SupportsImage: img,
		})
	}
	return out, nil
}

func (r *runner) Commands(ctx context.Context) ([]runtime.Command, error) {
	raw, err := r.call(ctx, "skills/list", map[string]any{
		"cwds":        []string{r.cwd},
		"forceReload": false,
	})
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []struct {
			Skills []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"skills"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	var out []runtime.Command
	seen := map[string]struct{}{}
	for _, row := range body.Data {
		for _, sk := range row.Skills {
			if sk.Name == "" {
				continue
			}
			if _, ok := seen[sk.Name]; ok {
				continue
			}
			seen[sk.Name] = struct{}{}
			out = append(out, runtime.Command{Name: sk.Name, Description: sk.Description, Kind: "skill"})
		}
	}
	r.emit(runtime.CommandsUpdatedEvent{EventMeta: r.meta(""), Commands: out})
	return out, nil
}

func (r *runner) Compact(ctx context.Context, _ string) error {
	if !r.caps.Compact {
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	r.expectCompact = true
	r.mu.Unlock()
	_, err := r.call(ctx, "thread/compact/start", map[string]any{"threadId": r.Ref().NativeID})
	if err != nil {
		r.mu.Lock()
		r.expectCompact = false
		r.mu.Unlock()
	}
	return err
}

func (r *runner) Rewind(ctx context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode || req.DryRun {
		return nil, runtime.ErrUnsupported
	}
	if !r.caps.RewindConversation {
		return nil, runtime.ErrUnsupported
	}
	turnID, err := r.resolveTurn(ctx, req.Target)
	if err != nil {
		return nil, err
	}
	if turnID == "" {
		return nil, runtime.ErrNotFound
	}
	if _, err := r.call(ctx, "thread/revert", map[string]any{
		"threadId":     r.Ref().NativeID,
		"beforeTurnId": turnID,
	}); err != nil {
		if serverMissing(err) {
			return nil, fmt.Errorf("%w: %v", runtime.ErrNotFound, err)
		}
		return nil, err
	}
	r.emit(runtime.HistoryRewrittenEvent{EventMeta: r.meta(""), FullRewrite: true})
	if err := r.replayTurns(ctx); err != nil {
		return nil, err
	}
	return &runtime.RewindResult{Rewritten: true}, nil
}

// resolveTurn finds the Codex turn id a TurnRef names. Codex's NativeAnchor is
// the turn id, so Anchor and TurnID are used as they are. A ref with only a
// prompt is matched against the thread's turns: the Skip-th newest turn whose
// first user message is that prompt. An empty ref is "" (the latest state).
func (r *runner) resolveTurn(ctx context.Context, at runtime.TurnRef) (string, error) {
	if at.Anchor != "" {
		return at.Anchor, nil
	}
	if at.TurnID != "" {
		return at.TurnID, nil
	}
	want := strings.TrimSpace(at.Prompt)
	if want == "" {
		if at.Skip != 0 {
			return "", fmt.Errorf("%w: turn ref has a skip count but no prompt", runtime.ErrNotFound)
		}
		return "", nil
	}
	var matches []string
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		params := map[string]any{
			"threadId":      r.Ref().NativeID,
			"itemsView":     "summary",
			"sortDirection": "asc",
			"limit":         50,
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := r.call(ctx, "thread/turns/list", params)
		if err != nil {
			return "", err
		}
		var body struct {
			Data []struct {
				ID    string            `json:"id"`
				Items []json.RawMessage `json:"items"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return "", err
		}
		for _, turn := range body.Data {
			if prompt, ok := firstPrompt(turn.Items); ok && strings.TrimSpace(prompt) == want {
				matches = append(matches, turn.ID)
			}
		}
		if body.NextCursor == nil || *body.NextCursor == "" || *body.NextCursor == cursor {
			break
		}
		cursor = *body.NextCursor
	}
	idx := len(matches) - 1 - int(at.Skip)
	if idx < 0 {
		return "", fmt.Errorf("%w: no turn with that prompt (skip %d)", runtime.ErrNotFound, at.Skip)
	}
	return matches[idx], nil
}

// firstPrompt is the text of a turn's first user message.
func firstPrompt(items []json.RawMessage) (string, bool) {
	for _, raw := range items {
		item, ok := parseItem(raw)
		if ok && item.Type == "userMessage" {
			return userText(item.Content), true
		}
	}
	return "", false
}

func (r *runner) replayTurns(ctx context.Context) error {
	var cursor string
	for page := 0; page < maxListPages; page++ {
		params := map[string]any{
			"threadId":      r.Ref().NativeID,
			"itemsView":     "full",
			"sortDirection": "asc",
			"limit":         50,
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := r.call(ctx, "thread/turns/list", params)
		if err != nil {
			return err
		}
		var body struct {
			Data []struct {
				ID    string            `json:"id"`
				Items []json.RawMessage `json:"items"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return err
		}
		for _, turn := range body.Data {
			for _, ev := range historyEvents(turn.ID, turn.Items, r.host.Now()) {
				r.emit(ev)
			}
		}
		if body.NextCursor == nil || *body.NextCursor == "" {
			return nil
		}
		cursor = *body.NextCursor
	}
	return nil
}

// applyCollabLocked stores an explicit plan or default mode. Empty is rejected
// by the caller. A finished plan item does not call this; ordinary Send leaves
// the mode alone. SessionOptions.CollaborationMode is the contract switch.
func (r *runner) applyCollabLocked(mode string) {
	r.explicitCollab = mode
	r.options.CollaborationMode = mode
	switch mode {
	case runtime.CollaborationPlan:
		r.questionsLive = true
		r.caps.Questions = true
	case runtime.CollaborationDefault:
		r.planPending = false
		r.questionsLive = false
		r.caps.Questions = false
	}
}

// maxForkKids bounds the forks whose stray notifications are kept off the
// parent's timeline.
const maxForkKids = 16

func (r *runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at == (runtime.TurnRef{})
	if latest && !r.caps.Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if !latest && !r.caps.ForkFromTurn {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	params := map[string]any{
		"threadId": r.Ref().NativeID,
		// The new thread is opened separately; its turns are not needed here.
		"excludeTurns": true,
		// A goal carried into the fork must not start a turn in this process.
		"deferGoalContinuation": true,
	}
	if !latest {
		turnID, err := r.resolveTurn(ctx, at)
		if err != nil {
			return runtime.SessionRef{}, err
		}
		// lastTurnId forks through that turn, inclusive.
		params["lastTurnId"] = turnID
	}
	// The fork is loaded into this app-server and announces itself (MCP
	// startup) before thread/fork returns. Those notifications are not ours.
	r.mu.Lock()
	r.forking++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.forking--
		r.mu.Unlock()
	}()
	raw, err := r.call(ctx, "thread/fork", params)
	if err != nil {
		if serverMissing(err) {
			return runtime.SessionRef{}, fmt.Errorf("%w: %v", runtime.ErrNotFound, err)
		}
		return runtime.SessionRef{}, err
	}
	var body struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(raw, &body)
	child := body.Thread.ID
	if child == "" {
		return runtime.SessionRef{}, fmt.Errorf("codex thread/fork: missing thread id")
	}
	r.mu.Lock()
	if len(r.forkKids) >= maxForkKids {
		r.forkKids = map[string]struct{}{}
	}
	r.forkKids[child] = struct{}{}
	r.mu.Unlock()
	ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: child}
	// Drop the fork from this process so its events stay out of the parent.
	// The fork exists either way; its id must reach the caller.
	if _, err := r.call(ctx, "thread/unsubscribe", map[string]any{"threadId": child}); err != nil {
		r.emit(runtime.NoticeEvent{
			EventMeta:  r.meta(""),
			NoticeKind: "warning",
			Text:       fmt.Sprintf("fork %s stays loaded in this Codex process: thread/unsubscribe failed: %v", child, err),
		})
	}
	return ref, nil
}

func (r *runner) SideQuestion(context.Context, runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return nil, runtime.ErrUnsupported
}

func (r *runner) BackgroundTasks(context.Context) ([]runtime.BackgroundTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]runtime.BackgroundTask, 0, len(r.bgTasks))
	for _, t := range r.bgTasks {
		out = append(out, t)
	}
	return out, nil
}

func (r *runner) StopTask(context.Context, runtime.StopTaskReq) error {
	return runtime.ErrUnsupported
}

func (r *runner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exited {
		return false, "process exited"
	}
	if r.activeTurn != "" || r.send != nil {
		return false, "turn in progress"
	}
	if len(r.openIxs) > 0 {
		return false, "interaction pending"
	}
	for _, t := range r.bgTasks {
		if t.State == "running" {
			return false, "background task running"
		}
	}
	return true, ""
}

// Close stops the app-server. The exit that follows is reported as asked for:
// CloseKilled after a forced close, CloseNormal after a graceful one, and a
// turn still running reads as interrupted, not failed. The intent is in the
// checkpoint, so an exit read after a daemon restart is classified the same way.
func (r *runner) Close(ctx context.Context, force bool) error {
	r.mu.Lock()
	prevClosing, prevForced := r.closing, r.forced
	r.closing = true
	if force {
		r.forced = true
	}
	r.mu.Unlock()
	var err error
	if force {
		err = r.tr.Terminate(ctx, true)
	} else {
		_ = r.tr.CloseStdin()
		err = r.tr.Terminate(ctx, false)
	}
	if err != nil {
		r.mu.Lock()
		r.closing, r.forced = prevClosing, prevForced
		r.mu.Unlock()
		return err
	}
	r.checkpoint()
	return nil
}

func (r *runner) userInput(ctx context.Context, in runtime.TurnInput) ([]any, error) {
	items := []any{map[string]any{"type": "text", "text": in.Text, "text_elements": []any{}}}
	for _, a := range in.Attachments {
		path, err := materializeImage(r.host, r.Ref().SessionID(), a)
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"type": "localImage", "path": path})
	}
	_ = ctx
	return items, nil
}

func materializeImage(host runtime.Host, sessionID string, a runtime.Attachment) (string, error) {
	if !strings.HasPrefix(a.Mime, "image/") {
		return "", runtime.ErrInvalidAttachment
	}
	if a.Path != "" {
		return a.Path, nil
	}
	if a.BlobID == "" {
		return "", runtime.ErrInvalidAttachment
	}
	_, data, err := host.ReadBlob(sessionID, a.BlobID)
	if err != nil {
		return "", err
	}
	name := filepath.Base(a.Name)
	if name == "." || name == ".." || name == string(filepath.Separator) || name == "" {
		name = a.BlobID
	}
	dir := host.InboxDir(sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func emptyAsNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (r *runner) peekRPC() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nextRPC
}
