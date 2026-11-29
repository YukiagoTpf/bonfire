package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Turn lifecycle. Every path below runs on the read loop except Send, which
// only registers r.send and writes turn/start:
//
//   - Send(WhenNowIfIdle) refuses while a turn is active or another turn/start
//     is in flight, registers r.send, and writes turn/start.
//   - The turn/start result (deliver) claims the turn for r.send: activeTurn is
//     set and the user's TurnStarted is emitted before the result is handed back
//     to Send, so Send returns busy and nothing of that turn can precede it.
//   - turn/started claims the turn instead when it arrives first. It is the
//     user's turn only if its id is the result's, or, with no result yet, no
//     requested compaction can account for it. Anything else is an
//     agent-initiated TurnStarted. A turn already announced is skipped.
//   - turn/completed emits TurnEnded only for the active turn, once.
//   - Process exit settles the active turn, and only that one: activeTurn is
//     set nowhere but next to an emitted TurnStarted (or restored by Attach
//     from a checkpoint taken after it).
//   - A Send whose write fails or whose ctx ends before the result is never
//     claimed; if the request did reach Codex, its turn/started reads as the
//     agent's own turn and is ended by its turn/completed as usual.
//   - RPC ids are only ever incremented, so a late result can never meet a
//     later request; see call.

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
	r.mu.Lock()
	if r.exited {
		r.mu.Unlock()
		return
	}
	reason := runtime.CloseNormal
	switch {
	case r.forced:
		reason = runtime.CloseKilled
	case r.closing:
		reason = runtime.CloseNormal
	case payload.ExitCode != 0 || payload.Error != "":
		reason = runtime.CloseCrashed
	}
	// A turn cut short by a Close the user asked for was interrupted, not failed.
	status := runtime.TurnFailed
	if r.closing || r.forced {
		status = runtime.TurnInterrupted
	}
	r.exited = true
	r.closeReason = reason
	r.exitCode = payload.ExitCode
	r.exitErr = payload.Error
	turnID := r.activeTurn
	r.activeTurn = ""
	r.send = nil
	if turnID != "" {
		r.turnDone[turnID] = struct{}{}
	}
	r.signalTurnWaitLocked()
	tools := r.openToolIDsLocked("")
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
	dropped := r.takeSteersLocked("")
	r.mu.Unlock()
	for _, id := range tools {
		r.settleTool(id, "agent exited")
	}
	for _, id := range ixs {
		r.finishIx(id, runtime.IxSessionGone)
	}
	for _, m := range dropped {
		r.emit(r.steerEvent(m, runtime.QueueDiscarded))
	}
	if turnID != "" {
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

// deliver hands a result to its caller. A turn/start result first claims its
// turn for the in-flight Send, in the same lock that takes the waiter, so
// the user's TurnStarted is on the stream before Send can return.
func (r *runner) deliver(msg rpcMessage) {
	key := idKey(msg.ID)
	r.mu.Lock()
	p, ok := r.pending[key]
	if !ok {
		if s := r.send; s != nil && s.written && s.rpcKey == key {
			// The user's turn/start whose caller stopped waiting, or from
			// before a daemon restart (Attach).
			p, ok = pendingCall{method: "turn/start", send: s}, true
		}
	}
	if !ok {
		// Not a live request: its caller gave up (ctx, failed write). Ids are
		// never reused, so this result cannot belong to a later call.
		r.mu.Unlock()
		return
	}
	delete(r.pending, key)
	var start *runtime.TurnStartedEvent
	var steerEvs []runtime.Event
	if p.send != nil {
		if msg.Error == nil {
			start, steerEvs = r.claimResultLocked(p.send, turnIDOf(msg.Result))
		} else if r.send == p.send {
			// Codex refused it: no turn will come of it. A drain Send that
			// met ErrTurnBusy meanwhile waits for no TurnEnded.
			r.send = nil
			if idle := r.idleEventLocked(); idle != nil {
				steerEvs = append(steerEvs, *idle)
			}
		}
	}
	if p.steer != nil && msg.Error == nil {
		steerEvs = r.acceptSteerLocked(p.steer, msg.Result)
	}
	r.mu.Unlock()
	if start != nil {
		r.emit(*start)
	}
	for _, ev := range steerEvs {
		r.emit(ev)
	}
	res := rpcResult{raw: msg.Result}
	if msg.Error != nil {
		res.err = msg.Error
	}
	if p.ch != nil {
		p.ch <- res
	}
}

// acceptSteerLocked records a steer Codex accepted. Its QueueQueued goes out
// in order with the turn's frames; the turn's user message completes it and
// the turn's end discards it (onItem, onTurnCompleted). Caller holds r.mu.
func (r *runner) acceptSteerLocked(pm *steerMsg, result json.RawMessage) []runtime.Event {
	m := *pm
	var body struct {
		TurnID string `json:"turnId"`
	}
	_ = json.Unmarshal(result, &body)
	if body.TurnID != "" {
		m.turnID = body.TurnID
	}
	return r.trackSteerLocked(m)
}

// trackSteerLocked reports an accepted steer and keeps it until its turn
// reads it or ends. Caller holds r.mu.
func (r *runner) trackSteerLocked(m steerMsg) []runtime.Event {
	evs := []runtime.Event{r.steerEvent(m, runtime.QueueQueued)}
	switch {
	case m.seen:
		// Its user message came before the result: read already.
		return append(evs, r.steerEvent(m, runtime.QueueCompleted))
	case r.activeTurn != m.turnID:
		// The turn is over already: nothing will read it.
		return append(evs, r.steerEvent(m, r.unreadStateLocked(m.turnID)))
	}
	r.steers = append(r.steers, m)
	return evs
}

// unreadStateLocked is how a steer turn turnID ended without reading is
// reported: Cancelled when the user interrupted that turn (it is not handed
// back), Discarded when the turn ended on its own or the process exited
// (RuntimeEnv puts it back at the head of its queue). Caller holds r.mu.
func (r *runner) unreadStateLocked(turnID string) runtime.QueueState {
	if turnID != "" && turnID == r.interruptTurn {
		return runtime.QueueCancelled
	}
	return runtime.QueueDiscarded
}

// steersFull reports whether turn turnID already has maxStoredSteers steers
// accepted or in flight.
func (r *runner) steersFull(turnID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, m := range r.steers {
		if m.turnID == turnID {
			n++
		}
	}
	for _, p := range r.pending {
		if p.steer != nil {
			n++
		}
	}
	return n >= maxStoredSteers
}

// steerEvent is the QueueEvent for steer m. It takes no lock.
func (r *runner) steerEvent(m steerMsg, state runtime.QueueState) runtime.QueueEvent {
	return runtime.QueueEvent{
		EventMeta:   r.meta(m.turnID),
		MessageID:   m.id,
		ClientMsgID: m.clientID,
		When:        runtime.WhenSteer,
		State:       state,
		Text:        m.text,
		Attachments: m.atts,
	}
}

// idleEventLocked is SessionMetaEvent{Idle: true} when nothing runs or is
// about to: no turn, no turn/start out, no compaction asked for. It is sent
// when what made Send busy goes away without a TurnEnded. Caller holds r.mu.
func (r *runner) idleEventLocked() *runtime.SessionMetaEvent {
	if r.activeTurn != "" || r.send != nil || r.expectCompact || r.exited {
		return nil
	}
	idle := true
	return &runtime.SessionMetaEvent{EventMeta: r.meta(""), Idle: &idle}
}

// takeSteersLocked removes the steers waiting in turn turnID ("" is every
// turn). Caller holds r.mu.
func (r *runner) takeSteersLocked(turnID string) []steerMsg {
	var out []steerMsg
	kept := r.steers[:0]
	for _, m := range r.steers {
		if turnID == "" || m.turnID == turnID {
			out = append(out, m)
			if m.text != "" && r.clientByText[m.text] == m.id {
				delete(r.clientByText, m.text)
			}
		} else {
			kept = append(kept, m)
		}
	}
	r.steers = kept
	return out
}

// takeSteerLocked removes the steer sent with id. Caller holds r.mu.
func (r *runner) takeSteerLocked(id string) (steerMsg, bool) {
	if id == "" {
		return steerMsg{}, false
	}
	for i, m := range r.steers {
		if m.id == id {
			r.steers = append(r.steers[:i:i], r.steers[i+1:]...)
			return m, true
		}
	}
	return steerMsg{}, false
}

// pendingSteerLocked finds the steer, or the turn/start, in flight with
// clientUserMessageId id and marks it seen. Caller holds r.mu.
func (r *runner) pendingSteerLocked(id string) *steerMsg {
	if id == "" {
		return nil
	}
	for _, p := range r.pending {
		if p.steer != nil && p.steer.id == id {
			return p.steer
		}
	}
	// The user's turn/start not yet claimed (in flight, or restored by
	// Attach): if Codex merged it into a running turn, it was read.
	if s := r.send; s != nil && s.in.ClientMsgID == id {
		s.seen = true
	}
	return nil
}

// claimResultLocked claims the turn a turn/start result names for r.send.
// Caller holds r.mu.
func (r *runner) claimResultLocked(s *userSend, id string) (*runtime.TurnStartedEvent, []runtime.Event) {
	if s == nil || r.send != s || id == "" {
		// Claimed already, by turn/started for its turn.
		return nil, nil
	}
	if r.seenTurnLocked(id) {
		// A turn already announced as not the user's (a compaction, or the
		// agent's own): Codex merges a turn/start on a running turn into it.
		// The message went in as a steer, and is reported as one.
		r.send = nil
		m := steerMsg{id: s.in.ClientMsgID, clientID: s.in.ClientMsgID, turnID: id, text: s.in.Text, atts: s.in.Attachments, seen: s.seen}
		if m.id == "" {
			m.id = "start_" + strings.TrimPrefix(runtime.NewTurnID(), "t_")
		}
		s.steer = &m
		return nil, r.trackSteerLocked(m)
	}
	if r.activeTurn != "" {
		// Another turn still runs. turn/started for id claims it later.
		s.turnID = id
		return nil, nil
	}
	ev := r.beginUserTurnLocked(id, s)
	return &ev, nil
}

// beginUserTurnLocked makes id the active turn for the user's Send. Caller
// holds r.mu and emits the returned event right after unlocking, still inside
// the read loop's frame.
func (r *runner) beginUserTurnLocked(id string, s *userSend) runtime.TurnStartedEvent {
	r.send = nil
	r.activeTurn = id
	return runtime.TurnStartedEvent{
		EventMeta:    r.meta(id),
		Trigger:      runtime.TriggerUser,
		ClientMsgID:  s.in.ClientMsgID,
		Prompt:       s.in.Text,
		Attachments:  s.in.Attachments,
		FromTeam:     s.in.FromTeam,
		NativeAnchor: id,
	}
}

// seenTurnLocked reports whether id was already announced. Caller holds r.mu.
func (r *runner) seenTurnLocked(id string) bool {
	if id == r.activeTurn {
		return true
	}
	_, done := r.turnDone[id]
	return done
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

// call sends one request and waits for its result.
//
// Ids are never handed out twice. A write can fail after the bytes reached
// Codex (the holder client may report ctx.Err() or an unknown outcome after
// the input went out), and a result for that id may still come. Once the
// session is bound, every write is followed by a checkpoint so the next id
// is durable too and Attach cannot hand an old id out again.
func (r *runner) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return r.callWith(ctx, method, params, nil, nil)
}

// callWith is call for turn/steer (steer) and turn/start (send): the read loop
// takes them in when the result arrives (deliver). A written turn/start stays
// r.send when ctx ends first, so its result still claims the turn.
func (r *runner) callWith(ctx context.Context, method string, params any, steer *steerMsg, send *userSend) (json.RawMessage, error) {
	raw, _, err := r.callOut(ctx, method, params, steer, send)
	return raw, err
}

// callOut is callWith that also says whether the request was written: a
// request that went out may take effect even when its caller gives up first.
func (r *runner) callOut(ctx context.Context, method string, params any, steer *steerMsg, send *userSend) (json.RawMessage, bool, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, false, err
	}
	r.mu.Lock()
	if r.exited || r.holderDetached {
		r.mu.Unlock()
		return nil, false, runtime.ErrSessionClosed
	}
	id := r.nextRPC
	r.nextRPC++
	key := strconv.Itoa(id)
	ch := make(chan rpcResult, 1)
	r.pending[key] = pendingCall{ch: ch, method: method, steer: steer, send: send}
	if send != nil {
		send.rpcKey = key
	}
	bound := r.ref.NativeID != ""
	r.mu.Unlock()
	body, err := marshalLine(struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{id, method, rawParams})
	if err != nil {
		r.dropPending(key)
		return nil, false, err
	}
	werr := r.tr.Write(ctx, body)
	if werr == nil && send != nil {
		r.mu.Lock()
		send.written = true
		r.mu.Unlock()
	}
	if bound {
		r.checkpoint()
	}
	if werr != nil {
		r.dropPending(key)
		return nil, false, werr
	}
	select {
	case res := <-ch:
		return res.raw, true, res.err
	case <-ctx.Done():
		// The result may be in already.
		select {
		case res := <-ch:
			return res.raw, true, res.err
		default:
		}
		// A written turn/start stays r.send: deliver still claims its turn.
		r.dropPending(key)
		return nil, true, ctx.Err()
	case <-r.done:
		return nil, true, runtime.ErrSessionClosed
	}
}

func (r *runner) dropPending(key string) {
	r.mu.Lock()
	delete(r.pending, key)
	r.mu.Unlock()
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
	summary := p.Command.Text
	input := p.Command.Text
	// Judged here on the whole command: a card kept across a restart keeps
	// only its start. A vector is judged as one, not re-split from the
	// text shown.
	judged := p.Command.Text
	if p.Command.Argv != nil {
		b, _ := json.Marshal(p.Command.Argv)
		judged = string(b)
	}
	verdict := danger.Check(toolName, "", judged, p.Command.Text)
	switch detail {
	case "file":
		toolName = "fileChange"
		opts = fileChangeOptions()
		summary = fileChangeSummary(p, r.noteFor(p.ItemID))
		input = summary
		verdict = danger.Verdict{}
		if path := r.deletedBy(p.ItemID); path != "" {
			verdict = danger.FileDelete(path)
		}
	case "permissions":
		toolName = "permissions"
		opts = []runtime.PermissionOption{
			{ID: "turn", Label: "Allow for this turn", Kind: runtime.PermAllowOnce},
			{ID: "session", Label: "Allow for this session", Kind: runtime.PermAllowSession},
			{ID: "decline", Label: "Decline", Kind: runtime.PermDenyOnce},
		}
		summary = strings.TrimSpace(p.Reason + " " + p.Cwd)
		input = string(p.Permissions)
		verdict = danger.Verdict{}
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
			Destructive:        verdict.Destructive,
			DestructiveReason:  verdict.Line(),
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

// deletedBy is a file the change being approved deletes; "" if none.
func (r *runner) deletedBy(itemID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fileDeletes[itemID]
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

// cancelOpen answers pending interactions for turnID with Codex's own cancel
// (cancelReply) so an interrupt does not leave the server waiting. A question
// has no cancel answer; it gets a JSON-RPC error, and the interrupt ends it.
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
		if result, ok := cancelReply(ix); ok {
			err = r.reply(ctx, ix.rpcID, result)
		} else {
			err = r.replyError(ctx, ix.rpcID, -32000, "cancelled")
		}
		if err != nil {
			r.mu.Lock()
			if cur := r.openIxs[ix.id]; cur != nil {
				cur.answering = false
			}
			r.mu.Unlock()
			continue
		}
		r.settleIx(ix.id, runtime.IxCancelled)
	}
}

func (r *runner) onNotify(method string, params json.RawMessage) {
	if _, noise := noiseMethods[method]; noise {
		r.emit(r.rawEvent(method, params, false))
		return
	}
	if !r.acceptThread(params) {
		// A fork announces itself in this process (MCP startup) before
		// thread/fork returns and before it is unsubscribed: not this session's.
		r.emit(r.rawEvent(method, params, !r.forkNoise(threadIDOf(params))))
		return
	}
	switch method {
	case "thread/started":
		return
	case "turn/started":
		r.onTurnStarted(method, params)
	case "turn/completed":
		r.onTurnCompleted(method, params)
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
		// The turn's aggregated diff so far, resent after every edit. The
		// contract has no event for a turn's overall change yet, and each
		// copy repeats the whole diff, so it is not put on the timeline.
		// Per-edit diffs still arrive on the fileChange tool events.
		return
	case "thread/settings/updated":
		r.onSettings(params)
	case "thread/tokenUsage/updated":
		r.onUsage(params)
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

// forkNoise reports whether a notification for threadID belongs to a fork this
// runner made: one in flight (its id is not known yet), or a known fork.
func (r *runner) forkNoise(threadID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.forking > 0 {
		return true
	}
	_, ok := r.forkKids[threadID]
	return ok
}

// signalTurnWaitLocked wakes Interrupt. Caller holds r.mu.
func (r *runner) signalTurnWaitLocked() {
	if r.turnWait == nil {
		return
	}
	close(r.turnWait)
	r.turnWait = nil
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

func (r *runner) onTurnStarted(method string, params json.RawMessage) {
	// TurnID is the app-server turn id. It is unique for the life of the thread,
	// including across resume and daemon restart. This adapter never mints a
	// local counter that would collide with an earlier turn.
	id := turnIDOf(params)
	if id == "" {
		r.emit(r.rawEvent(method, params, true))
		return
	}
	r.mu.Lock()
	if r.seenTurnLocked(id) {
		r.mu.Unlock()
		return
	}
	var ev runtime.TurnStartedEvent
	if s := r.send; s != nil && r.ownsTurnLocked(s, id) {
		ev = r.beginUserTurnLocked(id, s)
	} else {
		trigger := runtime.TriggerContinuation
		if r.expectCompact {
			r.expectCompact = false
			trigger = runtime.TriggerCompaction
			// Codex refuses turn/steer for a manual compaction turn.
			r.noSteerTurn = id
		}
		r.activeTurn = id
		ev = runtime.TurnStartedEvent{
			EventMeta:      r.meta(id),
			Trigger:        trigger,
			AgentInitiated: true,
			NativeAnchor:   id,
		}
	}
	r.mu.Unlock()
	r.emit(ev)
}

// ownsTurnLocked reports whether turn id is the in-flight Send's turn. With
// the turn/start result in, only its id matches. Before it, a requested
// compaction accounts for a new turn as well, so the turn is not claimed then.
// Caller holds r.mu.
func (r *runner) ownsTurnLocked(s *userSend, id string) bool {
	if s.turnID != "" {
		return s.turnID == id
	}
	return !r.expectCompact
}

func (r *runner) onTurnCompleted(method string, params json.RawMessage) {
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
	id := body.Turn.ID
	if id == "" {
		r.emit(r.rawEvent(method, params, true))
		return
	}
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
	// Remembered so a late turn/start result or turn/started cannot reopen it.
	r.turnDone[id] = struct{}{}
	if len(r.turnDone) > 256 {
		r.turnDone = map[string]struct{}{id: {}}
	}
	// Only the announced turn ends, once: no TurnEnded without its TurnStarted,
	// and a repeated turn/completed finds it no longer active.
	announced := r.activeTurn == id
	if announced {
		r.activeTurn = ""
	}
	if r.noSteerTurn == id {
		r.noSteerTurn = ""
	}
	if s := r.send; s != nil && s.turnID == id {
		r.send = nil
	}
	r.signalTurnWaitLocked()
	delete(r.userMsgs, id)
	toolIDs := r.openToolIDsLocked(id)
	var retained []string
	for ixID, ix := range r.openIxs {
		if ix.turnID == id {
			retained = append(retained, ixID)
		}
	}
	// A steer still waiting when its turn ends was never read.
	dropped := r.takeSteersLocked(id)
	unread := r.unreadStateLocked(id)
	usage := r.turnUsage[id]
	delete(r.turnUsage, id)
	r.mu.Unlock()
	for _, toolID := range toolIDs {
		r.settleTool(toolID, "turn ended")
	}
	for _, ixID := range retained {
		r.finishIx(ixID, runtime.IxExpired)
	}
	for _, m := range dropped {
		r.emit(r.steerEvent(m, unread))
	}
	if !announced {
		return
	}
	r.emit(runtime.TurnEndedEvent{
		EventMeta: r.meta(id),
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
		if clientID != "" && r.clientByText[text] == clientID {
			delete(r.clientByText, text)
		}
		steer, steered := r.takeSteerLocked(clientID)
		msgClient := clientID
		interjection := n > 0 || steered
		if steered {
			// A generated steer id is not the caller's.
			msgClient = steer.clientID
		} else if m := r.pendingSteerLocked(clientID); m != nil {
			// A steer whose result is still on its way: it was read, and is
			// completed when the result comes (trackSteerLocked).
			m.seen = true
			msgClient, interjection = m.clientID, true
		}
		r.mu.Unlock()
		r.emit(runtime.MessageEvent{
			EventMeta:    r.meta(turnID),
			ItemID:       item.ID,
			Role:         runtime.RoleUser,
			Text:         text,
			ClientMsgID:  msgClient,
			Interjection: interjection,
		})
		if steered {
			if steer.text == "" {
				steer.text = text
			}
			r.emit(r.steerEvent(steer, runtime.QueueCompleted))
		}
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
	added, removed := diffStats(diff)
	if item.Type == "fileChange" {
		r.mu.Lock()
		r.fileNotes[item.ID] = strings.TrimSpace(path + " " + item.Command)
		for _, c := range item.Changes {
			if c.deletes() {
				r.fileDeletes[item.ID] = c.Path
				break
			}
		}
		r.mu.Unlock()
	}
	if !done {
		r.mu.Lock()
		r.addOpenToolLocked(item.ID, turnID)
		r.mu.Unlock()
		r.emit(runtime.ToolStartedEvent{
			EventMeta:    r.meta(turnID),
			ToolUseID:    item.ID,
			ToolName:     name,
			ToolKind:     kind,
			Summary:      toolSummary(item, path),
			InputJSON:    toolInput(item),
			FilePath:     path,
			LinesAdded:   added,
			LinesRemoved: removed,
			Diff:         diff,
		})
		return
	}
	r.mu.Lock()
	delete(r.openTools, item.ID)
	delete(r.fileNotes, item.ID)
	delete(r.fileDeletes, item.ID)
	settled := r.takeSettledLocked(item.ID)
	r.mu.Unlock()
	if settled {
		// Already completed when its turn ended; one completion per tool.
		return
	}
	isErr := item.Status == "failed" || item.Status == "declined"
	if item.ExitCode != nil && *item.ExitCode != 0 {
		isErr = true
	}
	r.emit(runtime.ToolCompletedEvent{
		EventMeta:    r.meta(turnID),
		ToolUseID:    item.ID,
		Output:       toolOutput(item),
		IsError:      isErr,
		ExitCode:     item.ExitCode,
		FilePath:     path,
		LinesAdded:   added,
		LinesRemoved: removed,
		Diff:         diff,
	})
}

// takeSettledLocked removes tool id from the settled list and reports
// whether it was there. Caller holds r.mu.
func (r *runner) takeSettledLocked(id string) bool {
	for i, s := range r.settledTools {
		if s == id {
			r.settledTools = append(r.settledTools[:i:i], r.settledTools[i+1:]...)
			return true
		}
	}
	return false
}

func (r *runner) settleTool(id, output string) {
	r.mu.Lock()
	tool, ok := r.openTools[id]
	turnID := tool.turnID
	if ok {
		delete(r.openTools, id)
		// Codex may still report the tool's own completion after the turn
		// ended (an interrupted command): that one is dropped (onTool).
		if len(r.settledTools) >= maxSettledTools {
			r.settledTools = r.settledTools[1:]
		}
		r.settledTools = append(r.settledTools, id)
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	r.emit(runtime.ToolCompletedEvent{
		EventMeta: r.meta(turnID),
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

// noteMCP merges one server's status into the session's table and reports the
// whole table. The table is in the checkpoint, so Attach keeps the servers
// that reported before the restart.
func (r *runner) noteMCP(st runtime.McpServerStatus) {
	r.mu.Lock()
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
			Profile     json.RawMessage `json:"activePermissionProfile"`
			ServiceTier string          `json:"serviceTier"`
		} `json:"threadSettings"`
	}
	_ = json.Unmarshal(params, &body)
	s := body.ThreadSettings
	r.mu.Lock()
	r.settingsRev++
	if s.Model != "" {
		r.model = s.Model
		r.options.Model = s.Model
	}
	if s.Effort != "" {
		r.effort = s.Effort
		r.options.Effort = s.Effort
	}
	r.noteApprovalLocked(s.Approval)
	if len(bytes.TrimSpace(s.Sandbox)) > 0 {
		r.noteSandboxLocked(s.Sandbox, s.Profile)
	}
	if s.ServiceTier != "" {
		r.options.ServiceTier = s.ServiceTier
	}
	changed := r.permCapsLocked()
	caps := r.caps
	r.mu.Unlock()
	meta := r.metaEvent("")
	if changed {
		meta.Caps = &caps
	}
	r.emit(meta)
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
	if body.TurnID != "" && !r.isDoneLocked(body.TurnID) {
		// Resume reports the last turn's usage for a turn that never ends here.
		if len(r.turnUsage) >= 64 {
			r.turnUsage = map[string]*runtime.TurnUsage{}
			r.usageOrder = nil
		}
		r.turnUsage[body.TurnID] = usage
		r.noteUsageLocked(body.TurnID)
	}
	r.mu.Unlock()
	r.emit(runtime.SessionMetaEvent{
		EventMeta:     r.meta(body.TurnID),
		ContextTokens: body.Usage.Last.TotalTokens,
		ContextWindow: body.Usage.ModelContextWindow,
	})
}

// isDoneLocked reports whether turn id already ended. Caller holds r.mu.
func (r *runner) isDoneLocked(id string) bool {
	_, done := r.turnDone[id]
	return done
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
