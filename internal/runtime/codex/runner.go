package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type pendingCall struct {
	ch chan rpcResult
}

type rpcResult struct {
	raw json.RawMessage
	err error
}

type openIx struct {
	id     string
	rpcID  json.RawMessage
	itemID string
	kind   runtime.InteractionKind
	turnID string
}

type queuedMsg struct {
	id   string
	text string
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

	mu            sync.Mutex
	nextRPC       int
	eventSeq      uint64
	lastFrame     uint64
	skipSeq       uint64
	activeTurn    string
	expectUser    bool
	expectCompact bool
	planPending   bool
	questionsLive bool
	settingsRev   uint64
	userMsgs      map[string]int
	clientByText  map[string]string
	pending       map[string]pendingCall
	openIxs       map[string]*openIx
	closedIx      map[string]struct{}
	openTools     map[string]struct{}
	lastEditTool  string
	queued        map[string]queuedMsg
	bgTasks       map[string]runtime.BackgroundTask
	stderr        bytes.Buffer
	exited        bool
	closeReason   runtime.CloseReason
	exitCode      int
	exitErr       string

	events       chan runtime.Event
	eventsClosed bool
	emitMu       sync.Mutex
	done         chan struct{}
	once         sync.Once
}

func newRunner(host runtime.Host, tr runtime.Transport, holderID string, req runtime.OpenReq) *runner {
	caps := baseCaps()
	// Questions are only delivered in plan collaboration mode.
	caps.Questions = false
	return &runner{
		host:         host,
		tr:           tr,
		holderID:     holderID,
		caps:         caps,
		cwd:          req.Cwd,
		launcher:     req.Launcher,
		options:      req.Options,
		effort:       req.Options.Effort,
		nextRPC:      1,
		userMsgs:     map[string]int{},
		clientByText: map[string]string{},
		pending:      map[string]pendingCall{},
		openIxs:      map[string]*openIx{},
		closedIx:     map[string]struct{}{},
		openTools:    map[string]struct{}{},
		queued:       map[string]queuedMsg{},
		bgTasks:      map[string]runtime.BackgroundTask{},
		events:       make(chan runtime.Event, 512),
		done:         make(chan struct{}),
	}
}

func (r *runner) Ref() runtime.SessionRef { return r.ref }

func (r *runner) HolderID() string { return r.holderID }

func (r *runner) Caps() runtime.Caps {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.caps
}

func (r *runner) Events() <-chan runtime.Event { return r.events }

func (r *runner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := storedState{
		NextEventSeq:  r.eventSeq,
		NextRPC:       r.nextRPC,
		PlanPending:   r.planPending,
		Model:         r.model,
		Effort:        r.effort,
		QuestionsLive: r.questionsLive,
	}
	for id := range r.closedIx {
		st.ClosedIDs = append(st.ClosedIDs, id)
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
	if _, err := r.call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "bonfire",
			"title":   "Bonfire",
			"version": "0.0.0",
		},
		"capabilities": map[string]any{
			"experimentalApi":    true,
			"requestAttestation": false,
		},
	}); err != nil {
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
	r.historyID = body.Thread.Path
	if body.Model != "" {
		r.model = body.Model
		r.options.Model = body.Model
	}
	if body.ReasoningEffort != "" && r.effort == "" {
		r.effort = body.ReasoningEffort
		r.options.Effort = body.ReasoningEffort
	}
	if mode := asString(body.ApprovalPolicy); mode != "" {
		r.options.PermissionMode = mode
	}
	if mode := asString(body.Sandbox); mode != "" {
		r.options.SandboxMode = mode
	}
	if body.ServiceTier != "" {
		r.options.ServiceTier = body.ServiceTier
	}
	r.mu.Unlock()
	r.emit(runtime.SessionBoundEvent{
		EventMeta: r.meta(""),
		Ref:       r.ref,
		HistoryID: r.historyID,
	})
	r.emit(r.metaEvent(""))
}

func (r *runner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	switch in.EffectiveWhen() {
	case runtime.WhenSteer:
		if !r.caps.Steer {
			return nil, runtime.ErrUnsupported
		}
		return r.steer(ctx, in)
	case runtime.WhenAfterTurn:
		if !r.caps.QueueAfterTurn {
			return nil, runtime.ErrUnsupported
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
	params := map[string]any{
		"threadId": threadID,
		"input":    r.userInput(ctx, in),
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
	if r.planPending && r.model != "" {
		params["collaborationMode"] = map[string]any{
			"mode": "default",
			"settings": map[string]any{
				"model":                  r.model,
				"reasoning_effort":       emptyAsNil(r.effort),
				"developer_instructions": nil,
			},
		}
		r.planPending = false
		r.questionsLive = false
		r.caps.Questions = false
	}
	if in.ClientMsgID != "" {
		r.clientByText[in.Text] = in.ClientMsgID
	}
	r.expectUser = true
	r.mu.Unlock()
	raw, err := r.call(ctx, "turn/start", params)
	if err != nil {
		r.mu.Lock()
		r.expectUser = false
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
	if body.Turn.ID != "" && (body.Turn.Status == "" || body.Turn.Status == "inProgress") {
		r.mu.Lock()
		if r.activeTurn == "" {
			r.activeTurn = body.Turn.ID
		}
		r.mu.Unlock()
	}
	return &runtime.SendResult{MessageID: body.Turn.ID, Disposition: runtime.DispositionStarted}, nil
}

func (r *runner) steer(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	r.mu.Lock()
	turnID := r.activeTurn
	threadID := r.ref.NativeID
	r.mu.Unlock()
	if turnID == "" {
		return nil, runtime.ErrNoActiveTurn
	}
	params := map[string]any{
		"threadId":       threadID,
		"expectedTurnId": turnID,
		"input":          r.userInput(ctx, in),
	}
	if in.ClientMsgID != "" {
		params["clientUserMessageId"] = in.ClientMsgID
		r.mu.Lock()
		r.clientByText[in.Text] = in.ClientMsgID
		r.mu.Unlock()
	}
	raw, err := r.call(ctx, "turn/steer", params)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "turn") {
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
	raw, err := r.call(ctx, "thread/queue/add", map[string]any{
		"threadId":            threadID,
		"clientUserMessageId": clientID,
		"input":               r.userInput(ctx, in),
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
	r.queued[id] = queuedMsg{id: id, text: in.Text}
	r.mu.Unlock()
	r.emit(runtime.QueueEvent{
		EventMeta:   r.meta(""),
		MessageID:   id,
		ClientMsgID: clientID,
		State:       runtime.QueueQueued,
		Text:        in.Text,
	})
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
		if _, err := r.call(ctx, "thread/queue/delete", map[string]any{
			"threadId":           r.ref.NativeID,
			"queuedSubmissionId": id,
		}); err != nil {
			return nil, err
		}
		r.mu.Lock()
		delete(r.queued, id)
		r.mu.Unlock()
		r.emit(runtime.QueueEvent{
			EventMeta: r.meta(""),
			MessageID: id,
			State:     runtime.QueueCancelled,
			Text:      text,
		})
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
	if _, err := r.call(ctx, "turn/interrupt", map[string]any{
		"threadId": threadID,
		"turnId":   turnID,
	}); err != nil {
		return nil, err
	}
	return &runtime.InterruptResult{}, nil
}

func (r *runner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	if res.Kind != runtime.InteractionPermission && res.Kind != runtime.InteractionQuestion && res.Kind != "" {
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	if _, done := r.closedIx[interactionID]; done {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	ix := r.openIxs[interactionID]
	r.mu.Unlock()
	if ix == nil {
		return runtime.ErrInteractionExpired
	}
	var result any
	switch ix.kind {
	case runtime.InteractionPermission:
		if res.Permission == nil || res.Permission.OptionID == "" {
			return runtime.ErrInvalidOption
		}
		result = map[string]any{"decision": decisionValue(res.Permission.OptionID)}
	case runtime.InteractionQuestion:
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
		return runtime.ErrUnsupported
	}
	if err := r.reply(ctx, ix.rpcID, result); err != nil {
		return err
	}
	r.finishIx(interactionID, runtime.IxResolved)
	return nil
}

func (r *runner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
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
	if len(params) == 1 {
		return &runtime.ReconfigureResult{Applied: r.options}, nil
	}
	// thread/settings/update returns {}. The notification is the applied state.
	// If it arrives before we record the request, do not overwrite it.
	r.mu.Lock()
	seen := r.settingsRev
	r.mu.Unlock()
	if _, err := r.call(ctx, "thread/settings/update", params); err != nil {
		return nil, err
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
	}
	applied := r.options
	r.mu.Unlock()
	r.emit(r.metaEvent(""))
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
		cur := m.IsDefault || m.ID == r.model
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
		return nil, err
	}
	r.emit(runtime.HistoryRewrittenEvent{EventMeta: r.meta(""), FullRewrite: true})
	return &runtime.RewindResult{Rewritten: true}, nil
}

func (r *runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	if at.TurnID != "" || at.Anchor != "" {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if !r.caps.Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	raw, err := r.call(ctx, "thread/fork", map[string]any{
		"threadId":     r.ref.NativeID,
		"excludeTurns": true,
	})
	if err != nil {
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

func (r *runner) userInput(ctx context.Context, in runtime.TurnInput) []any {
	items := []any{map[string]any{"type": "text", "text": in.Text, "text_elements": []any{}}}
	for _, a := range in.Attachments {
		path := a.Path
		if path == "" && a.BlobID != "" {
			mime, data, err := r.host.ReadBlob(r.ref.SessionID(), a.BlobID)
			if err != nil {
				continue
			}
			if path == "" {
				name := a.Name
				if name == "" {
					name = a.BlobID
				}
				path = r.host.InboxDir(r.ref.SessionID()) + "/" + name
				_ = writeFile(path, data)
			}
			_ = mime
		}
		if path == "" {
			continue
		}
		if strings.HasPrefix(a.Mime, "image/") || a.Mime == "" {
			items = append(items, map[string]any{"type": "localImage", "path": path})
		}
	}
	_ = ctx
	return items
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
