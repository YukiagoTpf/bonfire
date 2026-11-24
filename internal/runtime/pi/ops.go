package pi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// encodeBase64 renders attachment bytes for Pi's inline image blocks.
func encodeBase64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// timeAfter is a small seam so tests can reason about Close timeouts.
func timeAfter(d time.Duration) <-chan time.Time { return time.After(d) }

// ---------------------------------------------------------------- Send

// busyLocked reports whether a turn is running or queued to start. Callers hold r.mu.
func (r *Runner) busyLocked() bool {
	return r.runActive || r.awaitingStart || r.turn != nil
}

// busy reports whether Pi is running a turn or has one queued to start.
func (r *Runner) busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busyLocked()
}

// Send delivers one user message. WhenNowIfIdle starts a turn, WhenSteer injects
// into the running turn, WhenAfterTurn queues for the next turn.
func (r *Runner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	when := in.EffectiveWhen()
	if !r.Caps().SupportsWhen(when) {
		return nil, fmt.Errorf("pi: send %q: %w", when, runtime.ErrUnsupported)
	}
	images, err := r.imagesFor(in.Attachments)
	if err != nil {
		return nil, err
	}
	if len(in.Attachments) > len(images) {
		// Pi has no file/resource attachments; only images travel with a prompt.
		return nil, fmt.Errorf("pi: file attachments: %w", runtime.ErrUnsupported)
	}

	// Decide and register under one lock: a turn that settles between the two
	// steps must not let a between-turns message through, and vice versa.
	r.mu.Lock()
	if when == runtime.WhenNowIfIdle && r.busyLocked() {
		r.mu.Unlock()
		return nil, runtime.ErrTurnBusy
	}
	if when != runtime.WhenNowIfIdle && !r.busyLocked() {
		// Between-turns delivery needs a running turn. Pi parks such a message in
		// a queue that only drains once something else starts a turn, so tell the
		// caller to retry as a fresh turn instead of writing anything.
		r.mu.Unlock()
		return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
	}
	r.nextLocalID++
	msgID := fmt.Sprintf("m%d", r.nextLocalID)
	// Registered before the write so the queue_update Pi sends first can claim
	// this id instead of inventing a second one for the same text.
	r.pending = append(r.pending, pendingPrompt{ID: msgID, ClientMsgID: in.ClientMsgID, Text: in.Text, When: when})
	if when == runtime.WhenNowIfIdle {
		r.awaitingStart = true
	}
	r.mu.Unlock()

	args := map[string]any{"message": in.Text}
	if len(images) > 0 {
		args["images"] = images
	}
	switch when {
	case runtime.WhenSteer:
		args["streamingBehavior"] = "steer"
	case runtime.WhenAfterTurn:
		args["streamingBehavior"] = "followUp"
	}
	data, err := r.call(ctx, cmdPrompt, args, callTimeout)
	if err != nil {
		r.mu.Lock()
		r.dropPendingLocked(msgID)
		if when == runtime.WhenNowIfIdle {
			r.awaitingStart = false
		}
		r.mu.Unlock()
		return nil, err
	}
	var out struct {
		Disposition string `json:"disposition"`
	}
	_ = json.Unmarshal(data, &out)

	res := &runtime.SendResult{MessageID: msgID}
	switch {
	case out.Disposition == "handled":
		// An extension command ran to completion without opening a turn: forget
		// the registration so the session is idle again.
		res.Disposition = runtime.DispositionHandled
		r.mu.Lock()
		r.dropPendingLocked(msgID)
		if when == runtime.WhenNowIfIdle {
			r.awaitingStart = false
		}
		r.mu.Unlock()
	case when == runtime.WhenSteer:
		// Pi answers "queued" for a steer; it is injected at the next boundary of
		// the running turn, which is what Steered means.
		res.Disposition = runtime.DispositionSteered
	case out.Disposition == "started":
		res.Disposition = runtime.DispositionStarted
	case out.Disposition == "queued":
		res.Disposition = runtime.DispositionQueued
	default:
		res.Disposition = runtime.DispositionUndecided
	}
	return res, nil
}

// dropPendingLocked forgets a registered message that never reached Pi.
func (r *Runner) dropPendingLocked(id string) {
	for i, p := range r.pending {
		if p.ID == id {
			r.pending = append(r.pending[:i], r.pending[i+1:]...)
			return
		}
	}
}

// emitQueueEvent publishes one queue lifecycle event.
func (r *Runner) emitQueueEvent(id string, when runtime.TurnWhen, state runtime.QueueState, text string) {
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.QueueEvent{EventMeta: m, MessageID: id, When: when, State: state, Text: text}
	})
}

// queueChanged mirrors Pi's queue snapshot into lifecycle events.
//
// Pi sends queue_update before the command response, so the pending entry
// registered by Send is what gives each item its id: the first snapshot claims
// it instead of inventing one. A steering item disappearing means it was injected
// into the running turn; a follow-up item disappearing means Pi read it in and
// started a new turn.
func (r *Runner) queueChanged(steering, followUp []string) {
	type removal struct {
		item queuedItem
	}
	r.mu.Lock()
	prev := append([]queuedItem(nil), r.queue...)
	var next []queuedItem
	claim := func(when runtime.TurnWhen, text string) string {
		for _, p := range prev {
			if p.When == when && p.Text == text {
				return p.ID
			}
		}
		for i, p := range r.pending {
			if p.When != when || p.Text != text {
				continue
			}
			r.pending = append(r.pending[:i], r.pending[i+1:]...)
			return p.ID
		}
		r.nextLocalID++
		return fmt.Sprintf("q%d", r.nextLocalID)
	}
	for _, text := range steering {
		next = append(next, queuedItem{ID: claim(runtime.WhenSteer, text), When: runtime.WhenSteer, Text: text})
	}
	for _, text := range followUp {
		next = append(next, queuedItem{ID: claim(runtime.WhenAfterTurn, text), When: runtime.WhenAfterTurn, Text: text})
	}
	clearing := r.awaitingClear
	var removed []removal
	for _, p := range prev {
		kept := false
		for _, n := range next {
			if n.ID == p.ID {
				kept = true
				break
			}
		}
		if !kept {
			removed = append(removed, removal{item: p})
		}
	}
	existing := map[string]bool{}
	for _, p := range prev {
		existing[p.ID] = true
	}
	var added []queuedItem
	for _, item := range next {
		if !existing[item.ID] {
			added = append(added, item)
		}
	}
	if clearing && len(next) == 0 {
		r.awaitingClear = false
	}
	r.queue = next
	r.mu.Unlock()

	for _, item := range added {
		r.emitQueueEvent(item.ID, item.When, runtime.QueueQueued, item.Text)
	}
	for _, rm := range removed {
		if clearing {
			r.emitQueueEvent(rm.item.ID, rm.item.When, runtime.QueueCancelled, rm.item.Text)
			continue
		}
		r.emitQueueEvent(rm.item.ID, rm.item.When, runtime.QueueStarted, rm.item.Text)
		switch rm.item.When {
		case runtime.WhenSteer:
			r.mu.Lock()
			r.steerTaken = append(r.steerTaken, pendingPrompt{ID: rm.item.ID, Text: rm.item.Text})
			r.mu.Unlock()
		case runtime.WhenAfterTurn:
			r.boundaryForQueuedFollowUp(rm.item)
		}
	}
}

// imagesFor reads image attachments and renders Pi's inline image blocks.
func (r *Runner) imagesFor(items []runtime.Attachment) ([]map[string]any, error) {
	var out []map[string]any
	for _, att := range items {
		mime := att.Mime
		if !strings.HasPrefix(mime, "image/") {
			continue
		}
		r.mu.Lock()
		model := r.model
		r.mu.Unlock()
		if model != nil && !model.supportsImage() {
			return nil, fmt.Errorf("pi: model %s does not accept images: %w", model.qualID(), runtime.ErrInvalidAttachment)
		}
		m, data, err := r.host.ReadBlob(r.Ref().SessionID(), att.BlobID)
		if err != nil {
			return nil, fmt.Errorf("pi: read attachment %s: %w", att.Name, err)
		}
		if m != "" {
			mime = m
		}
		out = append(out, map[string]any{
			"type":     "image",
			"data":     encodeBase64(data),
			"mimeType": mime,
		})
	}
	return out, nil
}

// ---------------------------------------------------------------- queue

// QueueAction implements clear-all for Pi. Single withdrawal and promotion are
// not available (Caps.WithdrawQueued / QueueSendNow are false).
func (r *Runner) QueueAction(ctx context.Context, req runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	switch req.Kind {
	case runtime.QueueClear:
		if !r.Caps().ClearQueue {
			return nil, fmt.Errorf("pi: queue clear: %w", runtime.ErrUnsupported)
		}
	case runtime.QueueWithdraw:
		return nil, fmt.Errorf("pi: queue withdraw: %w", runtime.ErrUnsupported)
	case runtime.QueueSendNow:
		return nil, fmt.Errorf("pi: queue send_now: %w", runtime.ErrUnsupported)
	default:
		return nil, fmt.Errorf("pi: queue action %q: %w", req.Kind, runtime.ErrInvalidOption)
	}

	r.mu.Lock()
	r.awaitingClear = true
	r.mu.Unlock()
	data, err := r.call(ctx, cmdClearQueue, nil, callTimeout)
	if err != nil {
		r.mu.Lock()
		r.awaitingClear = false
		r.mu.Unlock()
		return nil, err
	}
	var out struct {
		Steering []string `json:"steering"`
		FollowUp []string `json:"followUp"`
	}
	_ = json.Unmarshal(data, &out)
	texts := append(append([]string(nil), out.Steering...), out.FollowUp...)

	r.mu.Lock()
	r.queue = nil
	stillPending := r.awaitingClear
	r.awaitingClear = false
	r.mu.Unlock()
	if stillPending && len(texts) > 0 {
		for _, text := range texts {
			t := text
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.QueueEvent{EventMeta: m, State: runtime.QueueCancelled, Text: t}
			})
		}
	}
	return &runtime.QueueActionResult{WithdrawnTexts: texts}, nil
}

// ---------------------------------------------------------------- interrupt

// Interrupt aborts the running turn.
//
// Pi's abort does not touch the steering/follow-up queues: leftover messages
// would be fed into the next run and keep the session non-releasable. The
// terminal's Esc sends clear_queue before abort for the same reason, so this does
// too and reports each dropped message as QueueCancelled. InterruptResult's
// StillQueued stays empty: those messages are gone, not waiting.
func (r *Runner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	if !r.Caps().Interrupt {
		return nil, fmt.Errorf("pi: interrupt: %w", runtime.ErrUnsupported)
	}
	if !r.busy() {
		return nil, runtime.ErrNoActiveTurn
	}
	r.clearQueueBeforeAbort(ctx)
	if _, err := r.call(ctx, cmdAbort, nil, abortTimeout); err != nil {
		if strings.Contains(err.Error(), "timed out") {
			return &runtime.InterruptResult{Unconfirmed: true}, nil
		}
		return nil, err
	}
	return &runtime.InterruptResult{}, nil
}

// clearQueueBeforeAbort drops queued messages and reports them as cancelled.
func (r *Runner) clearQueueBeforeAbort(ctx context.Context) {
	r.mu.Lock()
	hasQueue := len(r.queue) > 0
	r.awaitingClear = hasQueue
	r.mu.Unlock()
	if !hasQueue {
		return
	}
	if _, err := r.call(ctx, cmdClearQueue, nil, callTimeout); err != nil {
		r.mu.Lock()
		r.awaitingClear = false
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	pending := append([]queuedItem(nil), r.queue...)
	r.queue = nil
	r.steerTaken = nil
	r.awaitingClear = false
	r.mu.Unlock()
	for _, item := range pending {
		r.emitQueueEvent(item.ID, item.When, runtime.QueueCancelled, item.Text)
	}
}

// Reconfigure switches model and thinking level. Pi applies both from the next
// turn; there is no permission mode to switch.
func (r *Runner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	if opts.PermissionMode != "" || opts.SandboxMode != "" || opts.ServiceTier != "" || opts.CollaborationMode != "" {
		return nil, fmt.Errorf("pi: permission/sandbox/tier/collaboration options: %w", runtime.ErrUnsupported)
	}
	res := &runtime.ReconfigureResult{EffectiveNextTurn: true}
	if opts.Model != "" {
		provider, id := splitModelID(opts.Model)
		if provider == "" {
			// Accept the bare model id when it is unambiguous.
			models, err := r.Models(ctx)
			if err != nil {
				return nil, err
			}
			for _, m := range models {
				if m.ID == opts.Model || strings.HasSuffix(m.ID, "/"+opts.Model) {
					provider, id = splitModelID(m.ID)
					break
				}
			}
			if provider == "" {
				return nil, fmt.Errorf("pi: model %q: %w", opts.Model, runtime.ErrInvalidOption)
			}
		}
		data, err := r.call(ctx, cmdSetModel, map[string]any{"provider": provider, "modelId": id}, callTimeout)
		if err != nil {
			return nil, err
		}
		var m modelInfo
		if err := json.Unmarshal(data, &m); err == nil && m.ID != "" {
			r.mu.Lock()
			r.model = &m
			if m.ContextWindow > 0 {
				r.contextWindow = m.ContextWindow
			}
			r.mu.Unlock()
			r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) {
				ev.Model = m.qualID()
				ev.Efforts = m.efforts()
				ev.ContextWindow = m.ContextWindow
			})
		}
		res.Applied.Model = opts.Model
	}
	if opts.Effort != "" {
		if err := r.validateEffort(ctx, opts.Effort); err != nil {
			return nil, err
		}
		if _, err := r.call(ctx, cmdSetThinkingLevel, map[string]any{"level": opts.Effort}, callTimeout); err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.effort = opts.Effort
		r.mu.Unlock()
		res.Applied.Effort = opts.Effort
	}
	return res, nil
}

// validateEffort rejects levels the current model does not expose. Pi itself
// accepts any string and silently falls back to "off".
func (r *Runner) validateEffort(ctx context.Context, level string) error {
	data, err := r.call(ctx, cmdGetThinkingLevels, nil, callTimeout)
	if err != nil {
		return err
	}
	var out struct {
		Levels []string `json:"levels"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return fmt.Errorf("pi: decode thinking levels: %w", err)
	}
	for _, l := range out.Levels {
		if l == level {
			return nil
		}
	}
	return fmt.Errorf("pi: effort %q is not offered by this model (available: %s): %w",
		level, strings.Join(out.Levels, ", "), runtime.ErrInvalidOption)
}

// Models lists the models of the live session.
func (r *Runner) Models(ctx context.Context) ([]runtime.Model, error) {
	data, err := r.call(ctx, cmdGetModels, nil, callTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Models []modelInfo `json:"models"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("pi: decode models: %w", err)
	}
	r.mu.Lock()
	current := ""
	if r.model != nil {
		current = r.model.qualID()
	}
	r.mu.Unlock()
	models := make([]runtime.Model, 0, len(out.Models))
	for i := range out.Models {
		m := &out.Models[i]
		id := m.qualID()
		models = append(models, runtime.Model{
			ID:            id,
			Label:         m.Name,
			Description:   m.Provider,
			Current:       id == current,
			Efforts:       m.efforts(),
			ContextWindow: m.ContextWindow,
			SupportsImage: m.supportsImage(),
		})
	}
	return models, nil
}

// Commands lists the live session's commands (extension commands, prompt
// templates and skills) as advertised by Pi.
func (r *Runner) Commands(ctx context.Context) ([]runtime.Command, error) {
	data, err := r.call(ctx, cmdGetCommands, nil, callTimeout)
	if err != nil {
		return nil, err
	}
	var out struct {
		Commands []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Source      string `json:"source"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("pi: decode commands: %w", err)
	}
	commands := make([]runtime.Command, 0, len(out.Commands))
	for _, c := range out.Commands {
		kind := "custom"
		switch c.Source {
		case "skill":
			kind = "skill"
			c.Name = strings.TrimPrefix(c.Name, "skill:")
		case "extension":
			kind = "custom"
		}
		commands = append(commands, runtime.Command{Name: c.Name, Description: c.Description, Kind: kind})
	}
	return commands, nil
}

// ---------------------------------------------------------------- context

// Compact asks Pi to summarize the conversation.
func (r *Runner) Compact(ctx context.Context, instructions string) error {
	if !r.Caps().Compact {
		return fmt.Errorf("pi: compact: %w", runtime.ErrUnsupported)
	}
	args := map[string]any{}
	if instructions != "" {
		args["customInstructions"] = instructions
	}
	_, err := r.call(ctx, cmdCompact, args, 5*callTimeout)
	return err
}

// Rewind forks the conversation at the requested anchor. Pi cannot restore files.
func (r *Runner) Rewind(ctx context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode {
		return nil, fmt.Errorf("pi: file rewind: %w", runtime.ErrUnsupported)
	}
	if !r.Caps().RewindConversation {
		return nil, fmt.Errorf("pi: conversation rewind: %w", runtime.ErrUnsupported)
	}
	if req.DryRun {
		return nil, fmt.Errorf("pi: rewind preview: %w", runtime.ErrUnsupported)
	}
	ref, err := r.Fork(ctx, req.Target)
	if err != nil {
		return nil, err
	}
	return &runtime.RewindResult{NewRef: &ref}, nil
}

// Fork creates a new session branched at a user message.
//
// Pi forking needs one of its own entry ids. The wire never exposes them during a
// turn (an assistant/user message carries no entry id), so TurnStartedEvent.
// NativeAnchor stays empty rather than inventing a local counter, and the anchor
// is resolved here: a caller that already has an entry id passes it in Anchor,
// everyone else is matched by Prompt/Skip against get_fork_messages.
func (r *Runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at == (runtime.TurnRef{})
	if latest && !r.Caps().Fork {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork: %w", runtime.ErrUnsupported)
	}
	if !latest && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork from turn: %w", runtime.ErrUnsupported)
	}
	entryID, err := r.resolveEntryID(ctx, at)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	data, err := r.call(ctx, cmdFork, map[string]any{"entryId": entryID}, callTimeout)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	var forkResp struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := json.Unmarshal(data, &forkResp); err == nil && forkResp.Cancelled {
		// An extension vetoed the fork; the active session is unchanged.
		return runtime.SessionRef{}, fmt.Errorf("pi: fork was cancelled by an extension: %w", runtime.ErrUnsupported)
	}

	// Pi switches the running process to the forked session.
	rawState, err := r.call(ctx, cmdGetState, nil, callTimeout)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	var st stateData
	if err := json.Unmarshal(rawState, &st); err != nil {
		return runtime.SessionRef{}, fmt.Errorf("pi: decode get_state: %w", err)
	}
	prev := r.Ref().SessionID()
	r.applyState(st)
	r.mu.Lock()
	// A fresh fork file only appears on the next append; until then a restart
	// could not resume it, so idle release stays closed.
	r.forkFileLate = true
	r.mu.Unlock()
	ref := r.Ref()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionBoundEvent{EventMeta: m, Ref: ref, ContinuedFrom: prev, HistoryID: r.historyID}
	})
	return ref, nil
}

// resolveEntryID finds the Pi entry id to fork at. Empty TurnRef means "latest
// user message"; an explicit Anchor is used as-is; otherwise Prompt (and Skip)
// pick among the recorded user messages.
func (r *Runner) resolveEntryID(ctx context.Context, at runtime.TurnRef) (string, error) {
	if at.Anchor != "" && at.Prompt == "" {
		return at.Anchor, nil
	}
	data, err := r.call(ctx, cmdGetForkMessages, nil, callTimeout)
	if err != nil {
		return "", err
	}
	var out struct {
		Messages []struct {
			EntryID string `json:"entryId"`
			Text    string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("pi: decode fork messages: %w", err)
	}
	if len(out.Messages) == 0 {
		return "", fmt.Errorf("pi: no user message to fork from: %w", runtime.ErrNotFound)
	}
	if at.Anchor == "" && at.Prompt == "" {
		return out.Messages[len(out.Messages)-1].EntryID, nil
	}
	if at.Anchor != "" {
		for _, m := range out.Messages {
			if m.EntryID == at.Anchor {
				return at.Anchor, nil
			}
		}
	}
	want := strings.TrimSpace(at.Prompt)
	matches := make([]string, 0, 2)
	for _, m := range out.Messages {
		if want != "" && strings.TrimSpace(m.Text) == want {
			matches = append(matches, m.EntryID)
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("pi: no forked message matching the turn prompt: %w", runtime.ErrNotFound)
	}
	// Skip counts back from the most recent match.
	idx := len(matches) - 1 - int(at.Skip)
	if idx < 0 {
		idx = 0
	}
	return matches[idx], nil
}
func (r *Runner) BackgroundTasks(ctx context.Context) ([]runtime.BackgroundTask, error) {
	return nil, nil
}

// StopTask is unsupported: Pi has no background tasks to stop.
func (r *Runner) StopTask(ctx context.Context, req runtime.StopTaskReq) error {
	return fmt.Errorf("pi: stop task: %w", runtime.ErrUnsupported)
}

// SideQuestion is unsupported: Pi has no /btw equivalent.
func (r *Runner) SideQuestion(ctx context.Context, req runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return nil, fmt.Errorf("pi: side question: %w", runtime.ErrUnsupported)
}

// CanIdleRelease reports whether the process can be stopped without losing work.
func (r *Runner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false, "session already closed"
	}
	if r.turn != nil || r.awaitingStart || r.runActive {
		return false, "a turn is running"
	}
	if len(r.interactions) > 0 {
		return false, "an extension dialog is waiting for an answer"
	}
	if len(r.queue) > 0 || len(r.pending) > 0 {
		return false, "messages are still queued"
	}
	if r.forkFileLate {
		// The forked session file only exists after the next append; releasing
		// now would resume into an empty session.
		return false, "the forked session file has not been written yet"
	}
	return true, ""
}

// Close ends the session. Unless forced, a running turn is aborted first:
// closing stdin mid-turn would discard it without a settlement.
func (r *Runner) Close(ctx context.Context, force bool) error {
	if force {
		r.mu.Lock()
		r.exitForced = true
		r.mu.Unlock()
		r.closeInteractions(runtime.IxSessionGone)
		if err := r.tr.Terminate(ctx, true); err != nil && !r.isClosed() {
			return err
		}
		select {
		case <-r.readDone:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}

	if r.busy() {
		// `abort` answers only once Pi is idle again, so the reply itself is the
		// "turn settled" signal we need before closing stdin.
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		_, _ = r.call(abortCtx, cmdAbort, nil, closeTimeout)
		cancel()
	}
	if err := r.tr.CloseStdin(); err != nil {
		return err
	}
	// Pi exits within milliseconds of stdin EOF. Give it a short grace period,
	// then let the holder stop it: Close must not block the daemon.
	select {
	case <-r.readDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timeAfter(closeGrace):
	}
	if err := r.tr.Terminate(ctx, false); err != nil && !r.isClosed() {
		return err
	}
	select {
	case <-r.readDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timeAfter(closeTimeout):
		return nil
	}
}
