package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func (r *runner) loop() {
	defer r.detached()
	for frame := range r.tr.Frames() {
		if frame.Seq <= r.skipSeq {
			continue
		}
		if r.consume(frame) {
			return
		}
	}
}

// consume processes one frame and emits its checkpoint before releasing frameMu,
// so an off-frame checkpoint cannot land in the middle of the frame.
func (r *runner) consume(frame runtime.Frame) bool {
	r.frameMu.Lock()
	defer r.frameMu.Unlock()
	switch frame.Stream {
	case runtime.StreamStderr:
		r.mu.Lock()
		if r.stderr.Len() < 4096 {
			r.stderr.Write(frame.Data)
		}
		r.mu.Unlock()
	case runtime.StreamExit:
		r.onExit(frame.Seq, frame.Data)
		return true
	case runtime.StreamStdout:
		r.mu.Lock()
		r.partial = append(r.partial, frame.Data...)
		r.mu.Unlock()
		r.dispatchLines()
	}
	r.frameDone(frame.Seq)
	return false
}

// frameDone runs only after a frame's bytes have been dispatched or parked in
// the partial-line buffer. LastSeq advances here, then a CheckpointEvent is
// emitted so every event from frames through seq is already on Events().
// The adapter does not Ack; runtimeenv acks a checkpoint after it is durable.
func (r *runner) frameDone(seq uint64) {
	r.mu.Lock()
	if seq > r.lastFrame {
		r.lastFrame = seq
	}
	r.mu.Unlock()
	r.sendCheckpoint()
}

// sendCheckpoint emits a durability snapshot. Caller holds frameMu when the
// checkpoint is paired with a frame or with an off-frame state change.
// Do not call it while waiting on an agent response.
func (r *runner) sendCheckpoint() {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	if r.eventsClosed {
		return
	}
	r.mu.Lock()
	r.eventSeq++
	cpSeq := r.eventSeq
	st := r.snapshotLocked(cpSeq)
	r.mu.Unlock()
	r.events <- runtime.CheckpointEvent{
		EventMeta: runtime.EventMeta{Seq: cpSeq, At: r.host.Now()},
		State:     st,
	}
}

// checkpoint publishes an off-frame snapshot after a successful write.
func (r *runner) checkpoint() {
	r.frameMu.Lock()
	r.sendCheckpoint()
	r.frameMu.Unlock()
}

func (r *runner) dispatchLines() {
	for {
		r.mu.Lock()
		buf := r.partial
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			r.mu.Unlock()
			return
		}
		line := append([]byte(nil), buf[:i]...)
		r.partial = append([]byte(nil), buf[i+1:]...)
		r.mu.Unlock()
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		r.onLine(line)
	}
}

func (r *runner) detached() {
	r.mu.Lock()
	if r.exited || r.holderDetached {
		r.mu.Unlock()
		return
	}
	// Detach is not a process exit. Do not store exited or close_reason;
	// a checkpoint racing this must not make Attach close a live session.
	r.holderDetached = true
	r.signalTurnWaitLocked()
	r.mu.Unlock()
	r.failPending(fmt.Errorf("%w: detached", runtime.ErrSessionClosed))
	r.emit(runtime.SessionClosedEvent{
		EventMeta: r.meta(""),
		Reason:    runtime.CloseDetached,
	})
	r.stop()
}

func (r *runner) onExit(seq uint64, data []byte) {
	var payload runtime.ExitPayload
	_ = json.Unmarshal(data, &payload)
	reason := runtime.CloseNormal
	if payload.ExitCode != 0 || payload.Error != "" {
		reason = runtime.CloseCrashed
	}
	r.mu.Lock()
	if r.exited {
		r.mu.Unlock()
		return
	}
	r.exited = true
	r.closeReason = reason
	r.exitCode = payload.ExitCode
	r.exitErr = payload.Error
	turnID := r.activeTurn
	r.activeTurn = ""
	if turnID != "" {
		r.turnDone[turnID] = struct{}{}
	}
	r.signalTurnWaitLocked()
	tools := make([]string, 0, len(r.openTools))
	for id := range r.openTools {
		tools = append(tools, id)
	}
	ixs := make([]string, 0, len(r.openIxs))
	for id := range r.openIxs {
		ixs = append(ixs, id)
	}
	var lost []runtime.BackgroundTask
	for _, t := range r.bgTasks {
		if t.State == "running" {
			lost = append(lost, t)
		}
	}
	r.mu.Unlock()
	for _, id := range tools {
		r.settleTool(id, "agent exited")
	}
	for _, id := range ixs {
		r.finishIx(id, runtime.IxSessionGone)
	}
	if turnID != "" {
		status := runtime.TurnFailed
		if reason == runtime.CloseKilled {
			status = runtime.TurnInterrupted
		}
		r.emit(runtime.TurnEndedEvent{EventMeta: r.meta(turnID), Status: status})
	}
	r.failPending(fmt.Errorf("%w%s", runtime.ErrSessionClosed, r.stderrSuffix()))
	// Settlements are already on the stream. The exit frame becomes durable
	// before SessionClosed, which is where the final checkpoint will sit.
	r.frameDone(seq)
	r.emit(runtime.SessionClosedEvent{
		EventMeta: r.meta(""),
		Reason:    reason,
		ExitCode:  payload.ExitCode,
		Err:       payload.Error,
		LostTasks: lost,
	})
	r.stop()
}

func (r *runner) stop() {
	r.once.Do(func() {
		r.emitMu.Lock()
		r.eventsClosed = true
		close(r.done)
		close(r.events)
		r.emitMu.Unlock()
	})
}

// emit publishes one canonical event. Seq is assigned under the same lock as
// the send, so the channel order matches EventMeta.Seq. After stop, further
// events are dropped instead of sending on a closed channel.
func (r *runner) emit(ev runtime.Event) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	if r.eventsClosed {
		return
	}
	r.eventSeq++
	ev = stampSeq(ev, r.eventSeq)
	r.events <- ev
}

func (r *runner) onLine(line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		r.emit(runtime.NewRawEvent(r.meta(""), "codex:nonjson", "unparsed stdout", line))
		return
	}
	if msg.isResponse() {
		r.deliver(msg)
		return
	}
	if msg.isRequest() {
		r.onServerRequest(msg)
		return
	}
	if msg.Method != "" {
		r.onNotify(msg.Method, msg.Params)
	}
}

func (r *runner) deliver(msg rpcMessage) {
	key := idKey(msg.ID)
	r.mu.Lock()
	p, ok := r.pending[key]
	if ok {
		delete(r.pending, key)
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	if p.method == "turn/start" && msg.Error == nil {
		var body struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(msg.Result, &body)
		if body.Turn.ID != "" {
			r.mu.Lock()
			if r.userStartID == "" || r.userStartID == body.Turn.ID {
				r.userStartID = body.Turn.ID
			}
			r.mu.Unlock()
		}
	}
	res := rpcResult{raw: msg.Result}
	if msg.Error != nil {
		res.err = msg.Error
	}
	p.ch <- res
}

func (r *runner) failPending(err error) {
	r.mu.Lock()
	pending := r.pending
	r.pending = map[string]pendingCall{}
	r.mu.Unlock()
	for _, p := range pending {
		p.ch <- rpcResult{err: err}
	}
}

func (r *runner) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.exited {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	id := r.nextRPC
	r.nextRPC++
	key := fmt.Sprintf("%d", id)
	ch := make(chan rpcResult, 1)
	r.pending[key] = pendingCall{ch: ch, method: method}
	r.mu.Unlock()
	body, err := marshalLine(struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{id, method, rawParams})
	if err != nil {
		r.abandonCall(id, key, false)
		return nil, err
	}
	if err := r.tr.Write(ctx, body); err != nil {
		// A definite rejection never reached the agent, so the id can be reused.
		// ErrAnswerBehindOutput means the holder may already have accepted it.
		r.abandonCall(id, key, writeMayHaveLanded(err))
		return nil, err
	}
	select {
	case res := <-ch:
		return res.raw, res.err
	case <-ctx.Done():
		r.mu.Lock()
		delete(r.pending, key)
		r.mu.Unlock()
		return nil, ctx.Err()
	case <-r.done:
		return nil, runtime.ErrSessionClosed
	}
}

// abandonCall drops a waiter. keepID is set when the holder may already have
// accepted the bytes: the next call must not reuse that id.
func (r *runner) abandonCall(id int, key string, keepID bool) {
	r.mu.Lock()
	delete(r.pending, key)
	if !keepID && r.nextRPC == id+1 {
		r.nextRPC = id
	}
	r.mu.Unlock()
}

func writeMayHaveLanded(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "answer behind output") {
		return true
	}
	return strings.Contains(msg, "no answer to the write within") && strings.Contains(msg, "may have been accepted")
}

func (r *runner) notify(ctx context.Context, method string, params any) error {
	var body []byte
	var err error
	if params == nil {
		body, err = marshalLine(struct {
			Method string `json:"method"`
		}{method})
	} else {
		raw, mErr := json.Marshal(params)
		if mErr != nil {
			return mErr
		}
		body, err = marshalLine(struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}{method, raw})
	}
	if err != nil {
		return err
	}
	return r.tr.Write(ctx, body)
}

func (r *runner) reply(ctx context.Context, id json.RawMessage, result any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	body, err := marshalLine(struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
	}{id, raw})
	if err != nil {
		return err
	}
	return r.tr.Write(ctx, body)
}

func (r *runner) replyError(ctx context.Context, id json.RawMessage, code int, message string) error {
	body, err := marshalLine(struct {
		ID    json.RawMessage `json:"id"`
		Error rpcError        `json:"error"`
	}{id, rpcError{Code: code, Message: message}})
	if err != nil {
		return err
	}
	return r.tr.Write(ctx, body)
}

func (r *runner) onServerRequest(msg rpcMessage) {
	switch msg.Method {
	case "item/commandExecution/requestApproval", "execCommandApproval", "applyPatchApproval":
		r.openPermission(msg, "command")
	case "item/fileChange/requestApproval":
		r.openPermission(msg, "file")
	case "item/permissions/requestApproval":
		r.openPermission(msg, "permissions")
	case "item/tool/requestUserInput":
		r.openQuestion(msg)
	case "mcpServer/elicitation/request":
		r.openElicitation(msg)
	default:
		r.emit(r.rawEvent(msg.Method, msg.Params, true))
		_ = r.replyError(context.Background(), msg.ID, -32601, "method not found")
	}
}

func (r *runner) openPermission(msg rpcMessage, detail string) {
	var p approvalParams
	_ = json.Unmarshal(msg.Params, &p)
	native := approvalNativeKey(p.ItemID, p.ApprovalID, idKey(msg.ID))
	opts := permissionOptions(p.AvailableDecisions)
	toolName := "commandExecution"
	summary := p.Command
	input := p.Command
	switch detail {
	case "file":
		toolName = "fileChange"
		opts = fileChangeOptions()
		summary = fileChangeSummary(p, r.noteFor(p.ItemID))
		input = summary
	case "permissions":
		toolName = "permissions"
		opts = []runtime.PermissionOption{
			{ID: "turn", Label: "Allow for this turn", Kind: runtime.PermAllowOnce},
			{ID: "session", Label: "Allow for this session", Kind: runtime.PermAllowSession},
			{ID: "decline", Label: "Decline", Kind: runtime.PermDenyOnce},
		}
		summary = strings.TrimSpace(p.Reason + " " + p.Cwd)
		input = string(p.Permissions)
	}
	if len(opts) == 0 && detail == "command" {
		// Do not invent decisions the server did not offer.
		opts = nil
	}
	ix := &openIx{
		id:         runtime.InteractionID(r.sessionID(), r.holderID, native),
		rpcID:      append(json.RawMessage(nil), msg.ID...),
		itemID:     p.ItemID,
		approvalID: p.ApprovalID,
		kind:       runtime.InteractionPermission,
		detail:     detail,
		turnID:     p.TurnID,
		payload:    append(json.RawMessage(nil), p.Permissions...),
	}
	r.trackIx(ix)
	card := runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(p.TurnID),
		ID:              ix.id,
		NativeRequestID: native,
		ToolUseID:       p.ItemID,
		Kind:            runtime.InteractionPermission,
		Title:           "Permission",
		Permission: &runtime.PermissionReq{
			ToolName:           toolName,
			Summary:            summary,
			Input:              input,
			Reason:             p.Reason,
			Options:            opts,
			AllowRejectMessage: false,
		},
	}
	r.rememberCard(ix.id, card)
	r.emit(card)
}

func (r *runner) openElicitation(msg rpcMessage) {
	var p struct {
		ThreadID        string          `json:"threadId"`
		TurnID          string          `json:"turnId"`
		ServerName      string          `json:"serverName"`
		Mode            string          `json:"mode"`
		Message         string          `json:"message"`
		Title           string          `json:"title"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	switch p.Mode {
	case "form", "openai/form", "openaiForm":
	default:
		r.emit(r.rawEvent(msg.Method, msg.Params, true))
		_ = r.reply(context.Background(), msg.ID, map[string]any{"action": "cancel", "content": nil, "_meta": nil})
		return
	}
	native := idKey(msg.ID)
	ix := &openIx{
		id:     runtime.InteractionID(r.sessionID(), r.holderID, "form/"+native),
		rpcID:  append(json.RawMessage(nil), msg.ID...),
		kind:   runtime.InteractionForm,
		detail: "form",
		turnID: p.TurnID,
	}
	r.trackIx(ix)
	r.mu.Lock()
	caps := r.caps
	r.mu.Unlock()
	ev := r.metaEvent("")
	ev.Caps = &caps
	r.emit(ev)
	title := p.Title
	if title == "" {
		title = p.ServerName
	}
	card := runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(p.TurnID),
		ID:              ix.id,
		NativeRequestID: native,
		Kind:            runtime.InteractionForm,
		Title:           title,
		Form: &runtime.FormReq{
			Title:           title,
			Message:         p.Message,
			RequestedSchema: p.RequestedSchema,
		},
	}
	r.rememberCard(ix.id, card)
	r.emit(card)
}

func approvalNativeKey(itemID, approvalID, rpc string) string {
	if itemID == "" {
		return rpc
	}
	if approvalID != "" {
		return itemID + "/" + approvalID
	}
	return itemID
}

func (r *runner) noteFor(itemID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fileNotes[itemID]
}

func fileChangeSummary(p approvalParams, changes string) string {
	var parts []string
	if p.Reason != "" {
		parts = append(parts, p.Reason)
	}
	if p.GrantRoot != "" {
		parts = append(parts, "grant "+p.GrantRoot)
	}
	if changes != "" {
		parts = append(parts, changes)
	}
	return strings.Join(parts, "; ")
}

func (r *runner) openQuestion(msg rpcMessage) {
	var p questionParams
	_ = json.Unmarshal(msg.Params, &p)
	native := p.ItemID
	if native == "" {
		native = idKey(msg.ID)
	}
	ix := &openIx{
		id:     runtime.InteractionID(r.sessionID(), r.holderID, native),
		rpcID:  append(json.RawMessage(nil), msg.ID...),
		itemID: p.ItemID,
		kind:   runtime.InteractionQuestion,
		detail: "question",
		turnID: p.TurnID,
	}
	r.trackIx(ix)
	r.mu.Lock()
	r.questionsLive = true
	r.caps.Questions = true
	caps := r.caps
	r.mu.Unlock()
	meta := r.metaEvent("")
	meta.Caps = &caps
	r.emit(meta)
	card := runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(p.TurnID),
		ID:              ix.id,
		NativeRequestID: native,
		ToolUseID:       p.ItemID,
		Kind:            runtime.InteractionQuestion,
		Title:           "Question",
		Questions:       questionsFrom(p),
	}
	r.rememberCard(ix.id, card)
	r.emit(card)
}

func (r *runner) trackIx(ix *openIx) {
	r.mu.Lock()
	r.openIxs[ix.id] = ix
	r.mu.Unlock()
}

func (r *runner) rememberCard(id string, card runtime.InteractionOpenedEvent) {
	r.mu.Lock()
	if ix := r.openIxs[id]; ix != nil {
		ix.card = card
	}
	r.mu.Unlock()
}

func (r *runner) finishIx(id string, reason runtime.InteractionCloseReason) {
	r.mu.Lock()
	ix := r.openIxs[id]
	if ix == nil {
		r.mu.Unlock()
		return
	}
	delete(r.openIxs, id)
	turnID := ix.turnID
	r.mu.Unlock()
	r.emit(runtime.InteractionClosedEvent{EventMeta: r.meta(turnID), ID: id, Reason: reason})
}

// settleIx drops a card after its reply has been written and checkpoints so a
// later Attach does not open it again. Caller must not hold frameMu.
func (r *runner) settleIx(id string, reason runtime.InteractionCloseReason) {
	r.frameMu.Lock()
	r.finishIx(id, reason)
	r.sendCheckpoint()
	r.frameMu.Unlock()
}

// cancelOpen answers pending interactions for turnID with a protocol cancel
// so an interrupt does not leave the server waiting.
func (r *runner) cancelOpen(ctx context.Context, turnID string) {
	r.mu.Lock()
	var ixs []*openIx
	for _, ix := range r.openIxs {
		if ix.turnID != turnID || ix.answering {
			continue
		}
		ix.answering = true
		ixs = append(ixs, ix)
	}
	r.mu.Unlock()
	for _, ix := range ixs {
		var err error
		switch ix.detail {
		case "form":
			err = r.reply(ctx, ix.rpcID, map[string]any{"action": "cancel", "content": nil, "_meta": nil})
		case "permissions", "question":
			err = r.replyError(ctx, ix.rpcID, -32000, "cancelled")
		default:
			err = r.reply(ctx, ix.rpcID, map[string]any{"decision": "cancel"})
		}
		if err != nil {
			r.mu.Lock()
			if cur := r.openIxs[ix.id]; cur != nil {
				cur.answering = false
			}
			r.mu.Unlock()
			continue
		}
		r.finishIx(ix.id, runtime.IxCancelled)
	}
}

func (r *runner) onNotify(method string, params json.RawMessage) {
	if _, noise := noiseMethods[method]; noise {
		r.emit(r.rawEvent(method, params, false))
		return
	}
	if !r.acceptThread(params) {
		r.emit(r.rawEvent(method, params, true))
		return
	}
	switch method {
	case "thread/started":
		return
	case "turn/started":
		r.onTurnStarted(params)
	case "turn/completed":
		r.onTurnCompleted(params)
	case "item/started":
		r.onItem(params, false)
	case "item/completed":
		r.onItem(params, true)
	case "item/agentMessage/delta":
		r.onTextDelta(params)
	case "item/plan/delta":
		r.onPlanDelta(params)
	case "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		r.onThinkingDelta(params)
	case "item/commandExecution/outputDelta":
		r.onToolDelta(params)
	case "turn/diff/updated":
		r.onDiff(params)
	case "thread/settings/updated":
		r.onSettings(params)
	case "thread/tokenUsage/updated":
		r.onUsage(params)
	case "thread/queue/changed":
		r.emit(r.rawEvent(method, params, true))
	case "serverRequest/resolved":
		r.onResolved(params)
	case "error":
		r.onError(params)
	case "warning":
		var body struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(params, &body)
		r.emit(runtime.NoticeEvent{EventMeta: r.meta(""), NoticeKind: "warning", Text: body.Message})
	case "mcpServer/startupStatus/updated":
		if st, ok := mcpFrom(params); ok {
			r.noteMCP(st)
			return
		}
		r.emit(r.rawEvent(method, params, true))
	case "account/rateLimits/updated":
		if qs := quotaFrom(params); len(qs) > 0 {
			r.emit(runtime.SessionMetaEvent{EventMeta: r.meta(""), Quotas: qs})
			return
		}
		r.emit(r.rawEvent(method, params, true))
	case "thread/compacted":
		r.emit(runtime.NoticeEvent{EventMeta: r.meta(""), NoticeKind: "compacted", Text: "compacted"})
	default:
		r.emit(r.rawEvent(method, params, true))
	}
}

// signalTurnWaitLocked wakes Interrupt. Caller holds r.mu.
func (r *runner) signalTurnWaitLocked() {
	if r.turnWait == nil {
		return
	}
	close(r.turnWait)
	r.turnWait = nil
}

// noteActiveTurn records the live turn. Caller holds r.mu.
func (r *runner) noteActiveTurn(id string) {
	if id == "" {
		return
	}
	if _, done := r.turnDone[id]; done {
		return
	}
	r.activeTurn = id
}

func (r *runner) sessionID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ref.SessionID()
}

func (r *runner) acceptThread(params json.RawMessage) bool {
	id := threadIDOf(params)
	r.mu.Lock()
	mine := r.ref.NativeID
	r.mu.Unlock()
	return mine == "" || id == "" || id == mine
}

func threadIDOf(params json.RawMessage) string {
	var body struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(params, &body)
	return body.ThreadID
}

func (r *runner) onTurnStarted(params json.RawMessage) {
	var body struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(params, &body)
	// TurnID is the app-server turn id. It is unique for the life of the thread,
	// including across resume and daemon restart. This adapter never mints a
	// local counter that would collide with an earlier turn.
	if r.claimUserTurn(body.Turn.ID) {
		r.emit(runtime.TurnStartedEvent{
			EventMeta:    r.meta(body.Turn.ID),
			Trigger:      runtime.TriggerUser,
			NativeAnchor: body.Turn.ID,
		})
		return
	}
	r.mu.Lock()
	if body.Turn.ID != "" && body.Turn.ID == r.activeTurn {
		r.mu.Unlock()
		return
	}
	compact := r.expectCompact
	if compact {
		r.expectCompact = false
	}
	queued := len(r.queued) > 0
	r.noteActiveTurn(body.Turn.ID)
	r.mu.Unlock()
	trigger := runtime.TriggerUser
	agent := false
	switch {
	case compact:
		agent = true
		trigger = runtime.TriggerCompaction
	default:
		agent = true
		trigger = runtime.TriggerContinuation
		if queued {
			trigger = runtime.TriggerQueuedMessage
		}
	}
	r.emit(runtime.TurnStartedEvent{
		EventMeta:      r.meta(body.Turn.ID),
		Trigger:        trigger,
		AgentInitiated: agent,
		NativeAnchor:   body.Turn.ID,
	})
}

func (r *runner) onTurnCompleted(params json.RawMessage) {
	var body struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string          `json:"message"`
				Info    json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(params, &body)
	status := runtime.TurnCompleted
	switch body.Turn.Status {
	case "interrupted":
		status = runtime.TurnInterrupted
	case "failed":
		status = runtime.TurnFailed
	case "cancelled":
		status = runtime.TurnCancelled
	}
	var apiErr *runtime.APIError
	if body.Turn.Error != nil && body.Turn.Error.Message != "" {
		apiErr = classifyAPIError(body.Turn.Error.Message, httpStatus(body.Turn.Error.Info))
		if status == runtime.TurnFailed {
			apiErr.GaveUp = true
		}
	}
	r.mu.Lock()
	if body.Turn.ID != "" {
		if _, done := r.turnDone[body.Turn.ID]; done {
			r.mu.Unlock()
			return
		}
		r.turnDone[body.Turn.ID] = struct{}{}
		if len(r.turnDone) > 256 {
			r.turnDone = map[string]struct{}{body.Turn.ID: {}}
		}
	}
	if body.Turn.ID != "" && r.activeTurn == body.Turn.ID {
		r.activeTurn = ""
		if r.userStartID == body.Turn.ID {
			r.userStartID = ""
		}
	}
	r.signalTurnWaitLocked()
	delete(r.userMsgs, body.Turn.ID)
	var toolIDs []string
	for id, turnID := range r.openTools {
		if turnID == body.Turn.ID {
			toolIDs = append(toolIDs, id)
		}
	}
	var retained []string
	for id, ix := range r.openIxs {
		if ix.turnID == body.Turn.ID {
			retained = append(retained, id)
		}
	}
	var doneQ []queuedMsg
	for id, q := range r.queued {
		if q.started && q.turnID == body.Turn.ID {
			doneQ = append(doneQ, q)
			delete(r.queued, id)
			if q.clientID != "" {
				delete(r.queuedByClient, q.clientID)
			}
		}
	}
	usage := r.turnUsage[body.Turn.ID]
	r.mu.Unlock()
	for _, id := range toolIDs {
		r.settleTool(id, "turn ended")
	}
	for _, id := range retained {
		r.finishIx(id, runtime.IxExpired)
	}
	for _, q := range doneQ {
		r.emit(runtime.QueueEvent{
			EventMeta:   r.meta(body.Turn.ID),
			MessageID:   q.id,
			ClientMsgID: q.clientID,
			State:       runtime.QueueCompleted,
			Text:        q.text,
		})
	}
	r.emit(runtime.TurnEndedEvent{
		EventMeta: r.meta(body.Turn.ID),
		Status:    status,
		Error:     apiErr,
		Usage:     usage,
	})
}

func (r *runner) onItem(params json.RawMessage, done bool) {
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	item, ok := parseItem(env.Item)
	if !ok {
		r.emit(r.rawEvent("item", params, true))
		return
	}
	turnID := env.TurnID
	switch item.Type {
	case "userMessage":
		if !done {
			return
		}
		text := userText(item.Content)
		r.mu.Lock()
		n := r.userMsgs[turnID]
		r.userMsgs[turnID] = n + 1
		clientID := item.ClientID
		if clientID == "" {
			clientID = r.clientByText[text]
		}
		var started *queuedMsg
		if clientID != "" {
			if qid, ok := r.queuedByClient[clientID]; ok {
				q := r.queued[qid]
				if !q.started {
					q.started = true
					q.turnID = turnID
					r.queued[qid] = q
					started = &q
				}
			}
		}
		r.mu.Unlock()
		if started != nil {
			r.emit(runtime.QueueEvent{
				EventMeta:   r.meta(turnID),
				MessageID:   started.id,
				ClientMsgID: started.clientID,
				State:       runtime.QueueStarted,
				Text:        started.text,
			})
		}
		r.emit(runtime.MessageEvent{
			EventMeta:    r.meta(turnID),
			ItemID:       item.ID,
			Role:         runtime.RoleUser,
			Text:         text,
			ClientMsgID:  clientID,
			Interjection: n > 0,
		})
	case "agentMessage":
		if !done {
			return
		}
		r.emit(runtime.MessageEvent{
			EventMeta: r.meta(turnID),
			ItemID:    item.ID,
			Role:      runtime.RoleAssistant,
			Text:      item.Text,
			Phase:     phaseOf(item.Phase),
		})
	case "plan":
		if !done {
			return
		}
		r.mu.Lock()
		r.planPending = true
		r.questionsLive = true
		r.caps.Questions = true
		caps := r.caps
		r.mu.Unlock()
		meta := r.metaEvent("")
		meta.Caps = &caps
		r.emit(meta)
		r.emit(runtime.MessageEvent{
			EventMeta: r.meta(turnID),
			ItemID:    item.ID,
			Role:      runtime.RoleAssistant,
			Text:      item.Text,
			Phase:     "plan",
		})
	case "reasoning":
		if !done {
			return
		}
		text := thinkingText(item.Summary)
		if text == "" {
			return
		}
		r.emit(runtime.ThinkingEvent{EventMeta: r.meta(turnID), ItemID: item.ID, Text: text})
	case "subAgentActivity":
		state := "running"
		if done && item.Kind != "started" {
			state = "completed"
		}
		if done && (item.Kind == "started" || item.Kind == "") {
			// The completed item often still says kind=started once the child returns.
			state = "completed"
		}
		if !done {
			state = "running"
		}
		task := runtime.BackgroundTask{
			TaskID:         item.AgentThreadID,
			ToolUseID:      item.ID,
			Kind:           runtime.BgAgent,
			State:          state,
			Description:    item.AgentPath,
			ChildSessionID: item.AgentThreadID,
		}
		if task.TaskID == "" {
			task.TaskID = item.ID
		}
		r.mu.Lock()
		if state == "completed" {
			delete(r.bgTasks, task.TaskID)
		} else {
			r.bgTasks[task.TaskID] = task
		}
		r.mu.Unlock()
		r.emit(runtime.BackgroundTaskEvent{
			EventMeta:            r.metaChild(turnID, item.ID, item.AgentThreadID),
			Task:                 task,
			NotifyInConversation: done,
		})
	case "contextCompaction":
		if done {
			r.emit(runtime.NoticeEvent{EventMeta: r.meta(turnID), NoticeKind: "compacted", Text: "context compacted"})
		}
	default:
		kind, name := toolKindOf(item.Type)
		if item.Type == "commandExecution" || item.Type == "fileChange" || item.Type == "webSearch" || item.Type == "mcpToolCall" || item.Type == "collabAgentToolCall" {
			r.onTool(turnID, item, kind, name, done)
			return
		}
		r.emit(r.rawEvent("item/"+item.Type, params, true))
	}
}

func (r *runner) onTool(turnID string, item threadItem, kind runtime.ToolKind, name string, done bool) {
	path, diff := firstChange(item.Changes)
	if item.Command != "" && path == "" {
		path = ""
	}
	added, removed := diffStats(diff)
	if item.Type == "fileChange" {
		r.mu.Lock()
		r.fileNotes[item.ID] = strings.TrimSpace(path + " " + item.Command)
		r.mu.Unlock()
	}
	if !done {
		r.mu.Lock()
		r.openTools[item.ID] = turnID
		if kind == runtime.ToolEdit {
			r.lastEditTool = item.ID
		}
		r.mu.Unlock()
		r.emit(runtime.ToolStartedEvent{
			EventMeta:    r.meta(turnID),
			ToolUseID:    item.ID,
			ToolName:     name,
			ToolKind:     kind,
			Summary:      firstNonEmpty(item.Command, item.Query, path),
			InputJSON:    item.Command,
			FilePath:     path,
			LinesAdded:   added,
			LinesRemoved: removed,
			Diff:         diff,
		})
		return
	}
	r.mu.Lock()
	delete(r.openTools, item.ID)
	r.mu.Unlock()
	isErr := item.Status == "failed" || item.Status == "declined"
	if item.ExitCode != nil && *item.ExitCode != 0 {
		isErr = true
	}
	output := item.AggregatedOutput
	if output == "" {
		output = mcpResultText(item.Result)
	}
	r.emit(runtime.ToolCompletedEvent{
		EventMeta:    r.meta(turnID),
		ToolUseID:    item.ID,
		Output:       output,
		IsError:      isErr,
		ExitCode:     item.ExitCode,
		FilePath:     path,
		LinesAdded:   added,
		LinesRemoved: removed,
		Diff:         diff,
	})
}

func (r *runner) settleTool(id, output string) {
	r.mu.Lock()
	_, ok := r.openTools[id]
	if ok {
		delete(r.openTools, id)
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	r.emit(runtime.ToolCompletedEvent{
		EventMeta: r.meta(""),
		ToolUseID: id,
		Output:    output,
		IsError:   true,
	})
}

func (r *runner) onTextDelta(params json.RawMessage) {
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	if env.Delta == "" {
		return
	}
	r.emit(runtime.TextDeltaEvent{EventMeta: r.meta(env.TurnID), ItemID: env.ItemID, Delta: env.Delta})
}

func (r *runner) onPlanDelta(params json.RawMessage) {
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	if env.Delta == "" {
		return
	}
	r.emit(runtime.TextDeltaEvent{EventMeta: r.meta(env.TurnID), ItemID: env.ItemID, Delta: env.Delta})
}

func (r *runner) onThinkingDelta(params json.RawMessage) {
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	if env.Delta == "" {
		return
	}
	r.emit(runtime.ThinkingDeltaEvent{EventMeta: r.meta(env.TurnID), ItemID: env.ItemID, Delta: env.Delta})
}

func (r *runner) onToolDelta(params json.RawMessage) {
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	if env.Delta == "" {
		return
	}
	r.emit(runtime.ToolOutputDeltaEvent{EventMeta: r.meta(env.TurnID), ToolUseID: env.ItemID, Stream: runtime.StreamStdout, Delta: env.Delta})
}

func (r *runner) onDiff(params json.RawMessage) {
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	if env.Diff == "" {
		return
	}
	// turn/diff/updated is the whole turn, not the last edit tool.
	r.emit(runtime.NoticeEvent{
		EventMeta:  r.meta(env.TurnID),
		NoticeKind: "turn_diff",
		Text:       env.Diff,
	})
}

func (r *runner) noteMCP(st runtime.McpServerStatus) {
	r.mu.Lock()
	if r.mcpStatus == nil {
		r.mcpStatus = map[string]runtime.McpServerStatus{}
	}
	if _, ok := r.mcpStatus[st.Name]; !ok {
		r.mcpOrder = append(r.mcpOrder, st.Name)
	}
	r.mcpStatus[st.Name] = st
	list := make([]runtime.McpServerStatus, 0, len(r.mcpOrder))
	for _, name := range r.mcpOrder {
		list = append(list, r.mcpStatus[name])
	}
	r.mu.Unlock()
	r.emit(runtime.SessionMetaEvent{EventMeta: r.meta(""), McpServers: list})
}

func (r *runner) onSettings(params json.RawMessage) {
	var body struct {
		ThreadSettings struct {
			Model       string          `json:"model"`
			Effort      string          `json:"effort"`
			Approval    json.RawMessage `json:"approvalPolicy"`
			Sandbox     json.RawMessage `json:"sandboxPolicy"`
			ServiceTier string          `json:"serviceTier"`
		} `json:"threadSettings"`
	}
	_ = json.Unmarshal(params, &body)
	r.mu.Lock()
	r.settingsRev++
	if body.ThreadSettings.Model != "" {
		r.model = body.ThreadSettings.Model
		r.options.Model = body.ThreadSettings.Model
	}
	if body.ThreadSettings.Effort != "" {
		r.effort = body.ThreadSettings.Effort
		r.options.Effort = body.ThreadSettings.Effort
	}
	if mode := approvalModeName(body.ThreadSettings.Approval); mode != "" {
		r.options.PermissionMode = mode
	}
	if mode := asString(body.ThreadSettings.Sandbox); mode != "" {
		r.options.SandboxMode = mode
	}
	if body.ThreadSettings.ServiceTier != "" {
		r.options.ServiceTier = body.ThreadSettings.ServiceTier
	}
	r.mu.Unlock()
	r.emit(r.metaEvent(""))
}

func (r *runner) onUsage(params json.RawMessage) {
	var body struct {
		TurnID string `json:"turnId"`
		Usage  struct {
			Last struct {
				InputTokens           uint64 `json:"inputTokens"`
				CachedInputTokens     uint64 `json:"cachedInputTokens"`
				CacheWriteInputTokens uint64 `json:"cacheWriteInputTokens"`
				OutputTokens          uint64 `json:"outputTokens"`
				ReasoningOutputTokens uint64 `json:"reasoningOutputTokens"`
				TotalTokens           uint64 `json:"totalTokens"`
			} `json:"last"`
			ModelContextWindow uint64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if err := json.Unmarshal(params, &body); err != nil {
		return
	}
	usage := &runtime.TurnUsage{
		InputTokens:       body.Usage.Last.InputTokens,
		CachedInputTokens: body.Usage.Last.CachedInputTokens,
		CacheWriteTokens:  body.Usage.Last.CacheWriteInputTokens,
		OutputTokens:      body.Usage.Last.OutputTokens,
		ReasoningTokens:   body.Usage.Last.ReasoningOutputTokens,
		ContextTokens:     body.Usage.Last.TotalTokens,
		ContextWindow:     body.Usage.ModelContextWindow,
	}
	r.mu.Lock()
	if body.TurnID != "" {
		r.turnUsage[body.TurnID] = usage
	}
	r.mu.Unlock()
	r.emit(runtime.SessionMetaEvent{
		EventMeta:     r.meta(body.TurnID),
		ContextTokens: body.Usage.Last.TotalTokens,
		ContextWindow: body.Usage.ModelContextWindow,
	})
}

func (r *runner) onResolved(params json.RawMessage) {
	var body struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	_ = json.Unmarshal(params, &body)
	key := idKey(body.RequestID)
	r.mu.Lock()
	var match string
	for id, ix := range r.openIxs {
		if idKey(ix.rpcID) == key {
			match = id
			break
		}
	}
	r.mu.Unlock()
	if match != "" {
		r.finishIx(match, runtime.IxResolved)
	}
}

func (r *runner) onError(params json.RawMessage) {
	var body struct {
		Error struct {
			Message        string          `json:"message"`
			CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
		} `json:"error"`
		WillRetry bool   `json:"willRetry"`
		TurnID    string `json:"turnId"`
	}
	_ = json.Unmarshal(params, &body)
	api := classifyAPIError(body.Error.Message, httpStatus(params))
	api.Temporary = body.WillRetry
	if !body.WillRetry {
		api.GaveUp = true
	}
	r.emit(runtime.NoticeEvent{
		EventMeta:  r.meta(body.TurnID),
		NoticeKind: "api_error",
		Text:       body.Error.Message,
		IsError:    true,
		APIError:   api,
	})
}

func (r *runner) rawEvent(method string, params json.RawMessage, visible bool) runtime.RawEvent {
	ev := runtime.NewRawEvent(r.meta(""), "codex:"+method, method, params)
	ev.Visible = visible
	return ev
}

func (r *runner) meta(turnID string) runtime.EventMeta {
	return runtime.EventMeta{At: r.host.Now(), TurnID: turnID}
}

func (r *runner) metaChild(turnID, toolID, child string) runtime.EventMeta {
	m := r.meta(turnID)
	m.ParentToolUseID = toolID
	m.ChildSessionID = child
	return m
}

func (r *runner) metaEvent(turnID string) runtime.SessionMetaEvent {
	r.mu.Lock()
	model, effort := r.model, r.effort
	perm, sandbox, tier := r.options.PermissionMode, r.options.SandboxMode, r.options.ServiceTier
	collab := r.explicitCollab
	r.mu.Unlock()
	return runtime.SessionMetaEvent{
		EventMeta:         r.meta(turnID),
		Model:             model,
		Effort:            effort,
		PermissionMode:    perm,
		SandboxMode:       sandbox,
		CollaborationMode: collab,
		ServiceTier:       tier,
	}
}

func (r *runner) stderrSuffix() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := strings.TrimSpace(r.stderr.String())
	if s == "" {
		return ""
	}
	if len(s) > 400 {
		s = s[len(s)-400:]
	}
	return ": " + s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func stampSeq(ev runtime.Event, seq uint64) runtime.Event {
	switch e := ev.(type) {
	case runtime.SessionBoundEvent:
		e.Seq = seq
		return e
	case runtime.SessionMetaEvent:
		e.Seq = seq
		return e
	case runtime.CommandsUpdatedEvent:
		e.Seq = seq
		return e
	case runtime.SessionClosedEvent:
		e.Seq = seq
		return e
	case runtime.TurnStartedEvent:
		e.Seq = seq
		return e
	case runtime.TurnEndedEvent:
		e.Seq = seq
		return e
	case runtime.TextDeltaEvent:
		e.Seq = seq
		return e
	case runtime.ThinkingDeltaEvent:
		e.Seq = seq
		return e
	case runtime.ToolOutputDeltaEvent:
		e.Seq = seq
		return e
	case runtime.MessageEvent:
		e.Seq = seq
		return e
	case runtime.ThinkingEvent:
		e.Seq = seq
		return e
	case runtime.ToolStartedEvent:
		e.Seq = seq
		return e
	case runtime.ToolUpdatedEvent:
		e.Seq = seq
		return e
	case runtime.ToolCompletedEvent:
		e.Seq = seq
		return e
	case runtime.NoticeEvent:
		e.Seq = seq
		return e
	case runtime.HistoryRewrittenEvent:
		e.Seq = seq
		return e
	case runtime.QueueEvent:
		e.Seq = seq
		return e
	case runtime.CheckpointEvent:
		e.Seq = seq
		return e
	case runtime.InteractionOpenedEvent:
		e.Seq = seq
		return e
	case runtime.InteractionClosedEvent:
		e.Seq = seq
		return e
	case runtime.BackgroundTaskEvent:
		e.Seq = seq
		return e
	case runtime.RawEvent:
		e.Seq = seq
		return e
	default:
		return ev
	}
}
