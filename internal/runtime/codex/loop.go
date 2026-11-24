package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func (r *runner) loop() {
	defer r.detached()
	var buf []byte
	for frame := range r.tr.Frames() {
		if frame.Seq <= r.skipSeq {
			continue
		}
		r.mu.Lock()
		if frame.Seq > r.lastFrame {
			r.lastFrame = frame.Seq
		}
		r.mu.Unlock()
		_ = r.tr.Ack(frame.Seq)
		switch frame.Stream {
		case runtime.StreamStderr:
			r.mu.Lock()
			if r.stderr.Len() < 4096 {
				r.stderr.Write(frame.Data)
			}
			r.mu.Unlock()
		case runtime.StreamExit:
			r.onExit(frame.Data)
			return
		case runtime.StreamStdout:
			buf = append(buf, frame.Data...)
			for {
				i := bytes.IndexByte(buf, '\n')
				if i < 0 {
					break
				}
				line := bytes.TrimSpace(buf[:i])
				buf = buf[i+1:]
				if len(line) == 0 {
					continue
				}
				r.onLine(line)
			}
		}
	}
}

func (r *runner) detached() {
	r.mu.Lock()
	exited := r.exited
	r.mu.Unlock()
	if exited {
		return
	}
	// Transport closed without StreamExit: daemon detached. Do not end the session.
}

func (r *runner) onExit(data []byte) {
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
	r.failPending(fmt.Errorf("%w%s", runtime.ErrSessionClosed, r.stderrSuffix()))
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

// emit publishes one canonical event. It is safe to call from the read loop
// and from request goroutines. After stop, further events are dropped.
func (r *runner) emit(ev runtime.Event) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	if r.eventsClosed {
		return
	}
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
	r.pending[key] = pendingCall{ch: ch}
	r.mu.Unlock()
	body, err := marshalLine(struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{id, method, rawParams})
	if err != nil {
		return nil, err
	}
	if err := r.tr.Write(ctx, body); err != nil {
		r.mu.Lock()
		delete(r.pending, key)
		r.mu.Unlock()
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

func (r *runner) onServerRequest(msg rpcMessage) {
	switch msg.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "execCommandApproval", "applyPatchApproval":
		r.openPermission(msg)
	case "item/tool/requestUserInput":
		r.openQuestion(msg)
	default:
		r.emit(r.rawEvent(msg.Method, msg.Params, true))
	}
}

func (r *runner) openPermission(msg rpcMessage) {
	var p approvalParams
	_ = json.Unmarshal(msg.Params, &p)
	opts := permissionOptions(p.AvailableDecisions)
	native := p.ItemID
	if native == "" {
		native = idKey(msg.ID)
	}
	ix := &openIx{
		id:     runtime.InteractionID(r.ref.SessionID(), r.holderID, native),
		rpcID:  append(json.RawMessage(nil), msg.ID...),
		itemID: native,
		kind:   runtime.InteractionPermission,
		turnID: p.TurnID,
	}
	r.trackIx(ix)
	r.emit(runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(p.TurnID),
		ID:              ix.id,
		NativeRequestID: native,
		ToolUseID:       p.ItemID,
		Kind:            runtime.InteractionPermission,
		Title:           "Permission",
		Permission: &runtime.PermissionReq{
			ToolName:           "commandExecution",
			Summary:            p.Command,
			Input:              p.Command,
			Reason:             p.Reason,
			Options:            opts,
			AllowRejectMessage: true,
		},
	})
}

func (r *runner) openQuestion(msg rpcMessage) {
	var p questionParams
	_ = json.Unmarshal(msg.Params, &p)
	native := p.ItemID
	if native == "" {
		native = idKey(msg.ID)
	}
	ix := &openIx{
		id:     runtime.InteractionID(r.ref.SessionID(), r.holderID, native),
		rpcID:  append(json.RawMessage(nil), msg.ID...),
		itemID: native,
		kind:   runtime.InteractionQuestion,
		turnID: p.TurnID,
	}
	r.trackIx(ix)
	r.mu.Lock()
	r.questionsLive = true
	r.caps.Questions = true
	r.mu.Unlock()
	r.emit(runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(p.TurnID),
		ID:              ix.id,
		NativeRequestID: native,
		ToolUseID:       p.ItemID,
		Kind:            runtime.InteractionQuestion,
		Title:           "Question",
		Questions:       questionsFrom(p),
	})
}

func (r *runner) trackIx(ix *openIx) {
	r.mu.Lock()
	r.openIxs[ix.id] = ix
	r.mu.Unlock()
}

func (r *runner) finishIx(id string, reason runtime.InteractionCloseReason) {
	r.mu.Lock()
	ix := r.openIxs[id]
	if ix == nil {
		if _, ok := r.closedIx[id]; ok {
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		return
	}
	delete(r.openIxs, id)
	r.closedIx[id] = struct{}{}
	turnID := ix.turnID
	r.mu.Unlock()
	r.emit(runtime.InteractionClosedEvent{EventMeta: r.meta(turnID), ID: id, Reason: reason})
}

func (r *runner) onNotify(method string, params json.RawMessage) {
	if _, noise := noiseMethods[method]; noise {
		r.emit(r.rawEvent(method, params, false))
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
			r.emit(runtime.SessionMetaEvent{EventMeta: r.meta(""), McpServers: []runtime.McpServerStatus{st}})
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

func (r *runner) onTurnStarted(params json.RawMessage) {
	var body struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(params, &body)
	r.mu.Lock()
	user := r.expectUser
	compact := r.expectCompact
	if user {
		r.expectUser = false
	}
	if compact {
		r.expectCompact = false
	}
	queued := len(r.queued) > 0
	if body.Turn.ID != "" {
		r.activeTurn = body.Turn.ID
	}
	r.mu.Unlock()
	trigger := runtime.TriggerUser
	agent := false
	switch {
	case compact:
		agent = true
		trigger = runtime.TriggerCompaction
	case user:
		trigger = runtime.TriggerUser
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
	if r.activeTurn == body.Turn.ID {
		r.activeTurn = ""
	}
	delete(r.userMsgs, body.Turn.ID)
	var retained []string
	for id, ix := range r.openIxs {
		if ix.turnID == body.Turn.ID {
			retained = append(retained, id)
		}
	}
	r.mu.Unlock()
	for _, id := range retained {
		r.finishIx(id, runtime.IxExpired)
	}
	r.emit(runtime.TurnEndedEvent{
		EventMeta: r.meta(body.Turn.ID),
		Status:    status,
		Error:     apiErr,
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
		clientID := r.clientByText[text]
		r.mu.Unlock()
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
		r.mu.Unlock()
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
		r.bgTasks[task.TaskID] = task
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
	if !done {
		r.mu.Lock()
		r.openTools[item.ID] = struct{}{}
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
	r.emit(runtime.ToolCompletedEvent{
		EventMeta:    r.meta(turnID),
		ToolUseID:    item.ID,
		Output:       item.AggregatedOutput,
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
	r.mu.Lock()
	id := r.lastEditTool
	r.mu.Unlock()
	if id == "" || env.Diff == "" {
		return
	}
	added, removed := diffStats(env.Diff)
	r.emit(runtime.ToolUpdatedEvent{
		EventMeta:    r.meta(env.TurnID),
		ToolUseID:    id,
		ToolKind:     runtime.ToolEdit,
		Diff:         env.Diff,
		LinesAdded:   added,
		LinesRemoved: removed,
	})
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
	if mode := asString(body.ThreadSettings.Approval); mode != "" {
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
	r.mu.Lock()
	defer r.mu.Unlock()
	r.eventSeq++
	at := r.host.Now()
	return runtime.EventMeta{Seq: r.eventSeq, At: at, TurnID: turnID}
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
	r.mu.Unlock()
	return runtime.SessionMetaEvent{
		EventMeta:      r.meta(turnID),
		Model:          model,
		Effort:         effort,
		PermissionMode: perm,
		SandboxMode:    sandbox,
		ServiceTier:    tier,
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

func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}
