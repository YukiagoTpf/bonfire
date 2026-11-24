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
	turnID   string
	started  bool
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
	announcedUser  bool
	userStartID    string
	expectCompact  bool
	holderDetached bool
	turnWait       chan struct{}
	planPending    bool
	questionsLive  bool
	explicitCollab string
	settingsRev    uint64
	partial        []byte
	userMsgs       map[string]int
	clientByText   map[string]string
	pending        map[string]pendingCall
	openIxs        map[string]*openIx
	openTools      map[string]string
	lastEditTool   string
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

// slimCard keeps the handles Respond and Attach need, not the command text.
func slimCard(card runtime.InteractionOpenedEvent) runtime.InteractionOpenedEvent {
	card.EventMeta = runtime.EventMeta{TurnID: card.TurnID}
	if card.Permission != nil {
		p := *card.Permission
		p.Input = ""
		p.Summary = ""
		p.Reason = ""
		card.Permission = &p
	}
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
		PartialB64:     base64.StdEncoding.EncodeToString(r.partial),
		Exited:         r.exited,
		CloseReason:    string(r.closeReason),
		ExitCode:       r.exitCode,
		ExitErr:        r.exitErr,
	}
	for _, ix := range r.openIxs {
		st.Interactions = append(st.Interactions, storedIx{
			ID: ix.id, RPCID: string(ix.rpcID), ItemID: ix.itemID, ApprovalID: ix.approvalID,
			Kind: string(ix.kind), Detail: ix.detail, TurnID: ix.turnID,
			Payload: append(json.RawMessage(nil), ix.payload...),
			Card:    slimCard(ix.card),
		})
	}
	for _, q := range r.queued {
		st.Queued = append(st.Queued, storedQueue{
			ID: q.id, ClientID: q.clientID, Text: q.text, TurnID: q.turnID, Started: q.started,
		})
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
	if len(st.Interactions) > 64 {
		st.Interactions = st.Interactions[:64]
	}
	if len(st.Queued) > 100 {
		st.Queued = st.Queued[:100]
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
	if _, err := canonicalCollab(req.Options.CollaborationMode); err != nil {
		return err
	}
	go r.loop()
	if _, err := r.call(ctx, "initialize", initializeParams()); err != nil {
		return fmt.Errorf("codex initialize: %w%s", err, r.stderrSuffix())
	}
	if err := r.notify(ctx, "initialized", nil); err != nil {
		return err
	}
	params := map[string]any{
		"cwd":       req.Cwd,
		"ephemeral": false,
	}
	if req.Options.Model != "" {
		params["model"] = req.Options.Model
	}
	if req.Options.PermissionMode != "" {
		params["approvalPolicy"] = req.Options.PermissionMode
	}
	if req.Options.SandboxMode != "" {
		params["sandbox"] = req.Options.SandboxMode
	}
	if req.Options.ServiceTier != "" {
		params["serviceTier"] = req.Options.ServiceTier
	}
	var roots []string
	if req.Cwd != "" {
		roots = append(roots, req.Cwd)
	}
	roots = append(roots, req.ExtraReadDirs...)
	if len(roots) > 1 || (len(req.ExtraReadDirs) > 0) {
		params["runtimeWorkspaceRoots"] = roots
	}
	method := "thread/start"
	if req.ResumeNativeID != "" {
		method = "thread/resume"
		params = map[string]any{
			"threadId":     req.ResumeNativeID,
			"excludeTurns": true,
		}
		if req.Cwd != "" {
			params["cwd"] = req.Cwd
		}
		if req.Options.Model != "" {
			params["model"] = req.Options.Model
		}
		if req.Options.PermissionMode != "" {
			params["approvalPolicy"] = req.Options.PermissionMode
		}
		if req.Options.SandboxMode != "" {
			params["sandbox"] = req.Options.SandboxMode
		}
		if req.Options.ServiceTier != "" {
			params["serviceTier"] = req.Options.ServiceTier
		}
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
	if mode := approvalModeName(body.ApprovalPolicy); mode != "" {
		r.options.PermissionMode = mode
	}
	if mode := asString(body.Sandbox); mode != "" {
		r.options.SandboxMode = mode
	}
	if body.ServiceTier != "" {
		r.options.ServiceTier = body.ServiceTier
	}
	r.historyID = id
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
		busy := r.activeTurn != ""
		r.mu.Unlock()
		if busy {
			return nil, runtime.ErrTurnBusy
		}
		return r.startTurn(ctx, in)
	}
}

func (r *runner) startTurn(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	threadID := r.ref.NativeID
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
	r.announcedUser = true
	r.mu.Unlock()
	raw, err := r.call(ctx, "turn/start", params)
	if err != nil {
		r.mu.Lock()
		// The write landed if the read loop already claimed turn/started.
		// Only that notification, and the later turn/completed, may end the turn.
		if r.announcedUser {
			r.announcedUser = false
			r.userStartID = ""
		}
		if clientText != "" {
			delete(r.clientByText, clientText)
		}
		r.mu.Unlock()
		return nil, err
	}
	var body struct {
		Turn struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(raw, &body)
	r.mu.Lock()
	if body.Turn.ID != "" && (r.userStartID == "" || r.userStartID == body.Turn.ID) {
		r.userStartID = body.Turn.ID
	}
	// turn/started may still be queued behind this result. Steer and
	// WhenAfterTurn run as soon as Send returns, so the turn is busy now.
	// noteActiveTurn does nothing if this id already completed.
	r.noteActiveTurn(body.Turn.ID)
	if mode := r.explicitCollab; mode == runtime.CollaborationDefault {
		r.planPending = false
		r.questionsLive = false
		r.caps.Questions = false
	} else if mode == runtime.CollaborationPlan {
		r.questionsLive = true
		r.caps.Questions = true
	}
	r.mu.Unlock()
	return &runtime.SendResult{MessageID: body.Turn.ID, Disposition: runtime.DispositionStarted}, nil
}

// claimUserTurn marks the in-flight Send as the user's turn. The id is the
// app-server turn id. A queued or compaction turn is not claimed. Caller does
// not hold r.mu.
func (r *runner) claimUserTurn(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.announcedUser || id == "" || r.expectCompact {
		return false
	}
	if r.userStartID != "" && r.userStartID != id {
		return false
	}
	if r.userStartID == "" && len(r.queued) > 0 {
		return false
	}
	r.announcedUser = false
	r.userStartID = id
	r.noteActiveTurn(id)
	return true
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
	threadID := r.ref.NativeID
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

func (r *runner) QueueAction(ctx context.Context, req runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	switch req.Kind {
	case runtime.QueueWithdraw:
		if !r.caps.WithdrawQueued {
			return nil, runtime.ErrUnsupported
		}
		id := req.MessageID
		r.mu.Lock()
		q, ok := r.queued[id]
		r.mu.Unlock()
		text := q.text
		if text == "" {
			text = req.Text
		}
		if id == "" {
			return nil, runtime.ErrNotFound
		}
		raw, err := r.call(ctx, "thread/queue/delete", map[string]any{
			"threadId":           r.ref.NativeID,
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
		_ = ok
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

func (r *runner) waitTurnEnd(ctx context.Context, turnID string) bool {
	timer := time.NewTimer(runtime.DefaultInterruptConfirmTimeout)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if r.activeTurn != turnID || r.exited {
			r.mu.Unlock()
			return true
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
			result = map[string]any{"permissions": map[string]any{}, "scope": "turn"}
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

func approvalValue(mode string) (any, error) {
	switch mode {
	case "untrusted", "on-request", "never":
		return mode, nil
	case "granular":
		return map[string]any{"granular": map[string]any{
			"sandbox_approval":    false,
			"rules":               false,
			"skill_approval":      false,
			"request_permissions": false,
			"mcp_elicitations":    false,
		}}, nil
	default:
		return nil, fmt.Errorf("%w: approval policy %q", runtime.ErrInvalidOption, mode)
	}
}

func sandboxPolicyValue(mode string) (any, error) {
	switch mode {
	case "read-only":
		return map[string]any{"type": "readOnly", "networkAccess": false}, nil
	case "workspace-write":
		return map[string]any{
			"type": "workspaceWrite", "writableRoots": []any{},
			"networkAccess": false, "excludeTmpdirEnvVar": false, "excludeSlashTmp": false,
		}, nil
	case "danger-full-access":
		return map[string]any{"type": "dangerFullAccess"}, nil
	default:
		return nil, fmt.Errorf("%w: sandbox %q", runtime.ErrInvalidOption, mode)
	}
}

func (r *runner) knownModel(ctx context.Context, id string) error {
	models, err := r.Models(ctx)
	if err != nil {
		return err
	}
	r.mu.Lock()
	current := r.model
	r.mu.Unlock()
	if id == current {
		return nil
	}
	for _, m := range models {
		if m.ID == id || m.Label == id {
			return nil
		}
	}
	return fmt.Errorf("%w: model %q", runtime.ErrInvalidOption, id)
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
	params := map[string]any{"threadId": r.ref.NativeID}
	if opts.Model != "" {
		params["model"] = opts.Model
	}
	if opts.Effort != "" {
		params["effort"] = opts.Effort
	}
	if opts.ServiceTier != "" {
		params["serviceTier"] = opts.ServiceTier
	}
	if opts.Model != "" {
		if err := r.knownModel(ctx, opts.Model); err != nil {
			return nil, err
		}
	}
	if opts.PermissionMode != "" {
		policy, err := approvalValue(opts.PermissionMode)
		if err != nil {
			return nil, err
		}
		params["approvalPolicy"] = policy
	}
	if opts.SandboxMode != "" {
		policy, err := sandboxPolicyValue(opts.SandboxMode)
		if err != nil {
			return nil, err
		}
		params["sandboxPolicy"] = policy
	}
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
		if opts.Model != "" {
			r.model = opts.Model
			r.options.Model = opts.Model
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
	r.mu.Unlock()
	r.emit(r.metaEvent(""))
	r.checkpoint()
	return &runtime.ReconfigureResult{Applied: applied, EffectiveNextTurn: true}, nil
}

func (r *runner) Models(ctx context.Context) ([]runtime.Model, error) {
	raw, err := r.call(ctx, "model/list", map[string]any{"limit": 50})
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []struct {
			ID          string   `json:"id"`
			DisplayName string   `json:"displayName"`
			Description string   `json:"description"`
			IsDefault   bool     `json:"isDefault"`
			Modalities  []string `json:"inputModalities"`
			Efforts     []struct {
				ReasoningEffort string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	out := make([]runtime.Model, 0, len(body.Data))
	for _, m := range body.Data {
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
		r.mu.Lock()
		currentID := r.model
		r.mu.Unlock()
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
	_, err := r.call(ctx, "thread/compact/start", map[string]any{"threadId": r.ref.NativeID})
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
	if req.Target.TurnID == "" {
		return nil, runtime.ErrNotFound
	}
	if _, err := r.call(ctx, "thread/revert", map[string]any{
		"threadId":     r.ref.NativeID,
		"beforeTurnId": req.Target.TurnID,
	}); err != nil {
		if rewindMissing(err) {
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

func (r *runner) replayTurns(ctx context.Context) error {
	var cursor string
	for page := 0; page < 20; page++ {
		params := map[string]any{
			"threadId":      r.ref.NativeID,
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

func rewindMissing(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "unknown turn")
}

func (r *runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	if at.Anchor != "" && at.TurnID == "" {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if at.TurnID != "" && !r.caps.ForkFromTurn {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if at.TurnID == "" && !r.caps.Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	params := map[string]any{"threadId": r.ref.NativeID}
	if at.TurnID != "" {
		// lastTurnId forks through that turn, inclusive.
		params["lastTurnId"] = at.TurnID
	}
	raw, err := r.call(ctx, "thread/fork", params)
	if err != nil {
		if rewindMissing(err) {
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
	if body.Thread.ID == "" {
		return runtime.SessionRef{}, fmt.Errorf("codex thread/fork: missing thread id")
	}
	// Drop the child from this process so its events stay out of the parent.
	if _, err := r.call(ctx, "thread/unsubscribe", map[string]any{"threadId": body.Thread.ID}); err != nil {
		return runtime.SessionRef{}, err
	}
	return runtime.SessionRef{Agent: runtime.KindCodex, NativeID: body.Thread.ID}, nil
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
	if r.activeTurn != "" {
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

func (r *runner) Close(ctx context.Context, force bool) error {
	if force {
		return r.tr.Terminate(ctx, true)
	}
	_ = r.tr.CloseStdin()
	return r.tr.Terminate(ctx, false)
}

func (r *runner) userInput(ctx context.Context, in runtime.TurnInput) ([]any, error) {
	items := []any{map[string]any{"type": "text", "text": in.Text, "text_elements": []any{}}}
	for _, a := range in.Attachments {
		path, err := materializeImage(r.host, r.ref.SessionID(), a)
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
