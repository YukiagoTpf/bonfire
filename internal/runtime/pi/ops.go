package pi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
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
	r.frameMu.Lock()
	r.mu.Lock()
	if when == runtime.WhenNowIfIdle && r.busyLocked() {
		r.mu.Unlock()
		r.frameMu.Unlock()
		return nil, runtime.ErrTurnBusy
	}
	if when != runtime.WhenNowIfIdle && !r.busyLocked() {
		// Between-turns delivery needs a running turn. Pi parks such a message in
		// a queue that only drains once something else starts a turn, so tell the
		// caller to retry as a fresh turn instead of writing anything.
		r.mu.Unlock()
		r.frameMu.Unlock()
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
	// The registration is state the next checkpoint must cover; emit it before
	// waiting on Pi so a crash right after the write is recoverable.
	r.emitCheckpoint()
	r.frameMu.Unlock()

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
		r.frameMu.Lock()
		r.mu.Lock()
		r.dropPendingLocked(msgID)
		if when == runtime.WhenNowIfIdle {
			r.awaitingStart = false
		}
		r.mu.Unlock()
		r.emitCheckpoint()
		r.frameMu.Unlock()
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

// emitQueueEvent publishes one queue lifecycle event, keeping the client_msg_id
// that Send supplied so the optimistic bubble can be matched.
func (r *Runner) emitQueueEvent(item queuedItem, state runtime.QueueState) {
	r.emit(func(m runtime.EventMeta) runtime.Event {
		if t := r.currentTurn(); t != nil {
			m.TurnID = t.ID
		}
		return runtime.QueueEvent{
			EventMeta:   m,
			MessageID:   item.ID,
			ClientMsgID: item.ClientMsgID,
			When:        item.When,
			State:       state,
			Text:        item.Text,
		}
	})
}

// queueChanged mirrors Pi's queue snapshot into lifecycle events.
//
// Pi sends queue_update before the command response, so the pending entry
// registered by Send supplies the id and client_msg_id of each item: matching is
// one-to-one and in order, so two messages with the same text keep their own
// identities. A steering item disappearing means it was injected into the running
// turn; a follow-up item disappearing means Pi read it in and started a new turn,
// so the current turn closes (QueueStarted then comes after its TurnEnded) and the
// next one opens on that item.
func (r *Runner) queueChanged(steering, followUp []string) {
	r.mu.Lock()
	prev := append([]queuedItem(nil), r.queue...)
	used := make([]bool, len(prev))
	claim := func(when runtime.TurnWhen, text string) queuedItem {
		for i, p := range prev {
			if used[i] || p.When != when || p.Text != text {
				continue
			}
			used[i] = true
			return p
		}
		for i, p := range r.pending {
			if p.When != when || p.Text != text {
				continue
			}
			r.pending = append(r.pending[:i], r.pending[i+1:]...)
			return queuedItem{ID: p.ID, When: when, Text: text, ClientMsgID: p.ClientMsgID}
		}
		r.nextLocalID++
		return queuedItem{ID: fmt.Sprintf("q%d", r.nextLocalID), When: when, Text: text}
	}
	var next []queuedItem
	for _, text := range steering {
		next = append(next, claim(runtime.WhenSteer, text))
	}
	for _, text := range followUp {
		next = append(next, claim(runtime.WhenAfterTurn, text))
	}
	clearing := r.awaitingClear
	var removed []queuedItem
	for i, p := range prev {
		if !used[i] {
			removed = append(removed, p)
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

	// Close the running turn before announcing that its follow-up was taken.
	if !clearing {
		for _, item := range removed {
			if item.When == runtime.WhenAfterTurn {
				r.settleCurrentTurn()
				break
			}
		}
	}

	for _, item := range added {
		r.emitQueueEvent(item, runtime.QueueQueued)
	}
	for _, item := range removed {
		if clearing {
			r.emitQueueEvent(item, runtime.QueueCancelled)
			continue
		}
		r.emitQueueEvent(item, runtime.QueueStarted)
		if item.When == runtime.WhenSteer {
			r.mu.Lock()
			r.steerTaken = append(r.steerTaken, pendingPrompt{ID: item.ID, ClientMsgID: item.ClientMsgID, Text: item.Text})
			r.mu.Unlock()
		}
	}
	if clearing {
		return
	}
	for _, item := range removed {
		if item.When == runtime.WhenAfterTurn {
			r.openTurnForQueued(item)
		}
	}
}

// settleCurrentTurn ends the open turn using its recorded stop reason.
func (r *Runner) settleCurrentTurn() {
	r.mu.Lock()
	t := r.turn
	r.mu.Unlock()
	if t == nil {
		return
	}
	status := runtime.TurnCompleted
	var apiErr *runtime.APIError
	switch t.StopReason {
	case "aborted":
		status = runtime.TurnInterrupted
	case "error":
		status = runtime.TurnFailed
		apiErr = classifyAPIError(t.ErrMessage)
	}
	r.settleTurn(t, status, apiErr)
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
		r.emitQueueEvent(item, runtime.QueueCancelled)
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
	r.checkpoint()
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
	// Rewind(to) means "back to just before turn to", so the cut is that turn's own
	// prompt entry. The running process moves onto the new session (the
	// conversation continues there and runtimeenv rebinds via ContinuedFrom).
	index, err := r.resolveTurnIndex(ctx, req.Target)
	if err != nil {
		return nil, err
	}
	entries, err := r.branchUserEntries()
	if err != nil {
		return nil, err
	}
	if index >= len(entries) {
		return nil, fmt.Errorf("pi: no user message for that turn: %w", runtime.ErrNotFound)
	}
	ref, err := r.forkInProcess(ctx, entries[index])
	if err != nil {
		return nil, err
	}
	r.checkpoint()
	return &runtime.RewindResult{NewRef: &ref}, nil
}

// Fork creates a copy of this session without disturbing the running process.
//
// Shared semantics: Fork(at) is a new session holding the history up to and
// including turn at; Fork(zero TurnRef) copies the whole session. Pi's own fork
// cuts *before* a user message, so the target is the next turn's prompt entry, and
// when at is the last turn the answer is a plain clone. A throwaway
// `pi --mode rpc` on the same session file does the work and reports the new
// session; runtimeenv opens it separately, so this process stays on this session.
func (r *Runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at == (runtime.TurnRef{})
	if latest && !r.Caps().Fork {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork: %w", runtime.ErrUnsupported)
	}
	if !latest && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork from turn: %w", runtime.ErrUnsupported)
	}

	clone := latest
	entryID := ""
	if !latest {
		index, err := r.resolveTurnIndex(ctx, at)
		if err != nil {
			return runtime.SessionRef{}, err
		}
		entries, err := r.branchUserEntries()
		if err != nil {
			return runtime.SessionRef{}, err
		}
		if next, ok := r.nextTurnPromptIndex(index); ok {
			if next >= len(entries) {
				return runtime.SessionRef{}, fmt.Errorf("pi: no user message for the next turn: %w", runtime.ErrNotFound)
			}
			entryID = entries[next]
		} else {
			// at is the last turn: including it means copying the whole session.
			clone = true
		}
	}
	ref, err := r.forkOutOfProcess(ctx, entryID, clone)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	// Nothing changed in this session, but publishing a checkpoint keeps the
	// persisted cursor aligned with the work done off to the side.
	r.checkpoint()
	return ref, nil
}

// resolveTurnIndex maps a TurnRef onto the index of the user message that opened
// that turn on the active branch.
//
// Pi never exposes entry ids during a turn, so the mapping goes through the turn
// records kept in AdapterState (TurnID), an explicit Anchor, or - as a last resort
// for callers without either - the prompt text as Pi stored it (expanded, so a
// template invocation still matches). Nothing is clamped: an unknown turn is
// ErrNotFound, never "the latest turn".
func (r *Runner) resolveTurnIndex(ctx context.Context, at runtime.TurnRef) (int, error) {
	entries, err := r.branchUserEntries()
	if err != nil {
		return 0, err
	}
	if at.Anchor != "" {
		for i, id := range entries {
			if id == at.Anchor {
				return i, nil
			}
		}
		return 0, fmt.Errorf("pi: entry %q is not on the active branch: %w", at.Anchor, runtime.ErrNotFound)
	}
	if at.TurnID != "" {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, rec := range r.turns {
			if rec.ID == at.TurnID {
				return rec.PromptUserIndex, nil
			}
		}
		return 0, fmt.Errorf("pi: turn %q is unknown: %w", at.TurnID, runtime.ErrNotFound)
	}
	if strings.TrimSpace(at.Prompt) != "" {
		texts, err := r.branchUserTexts()
		if err != nil {
			return 0, err
		}
		want := strings.TrimSpace(at.Prompt)
		var matches []int
		for i, text := range texts {
			if strings.TrimSpace(text) == want {
				matches = append(matches, i)
			}
		}
		if len(matches) == 0 {
			return 0, fmt.Errorf("pi: no turn matching that prompt: %w", runtime.ErrNotFound)
		}
		idx := len(matches) - 1 - int(at.Skip)
		if idx < 0 {
			return 0, fmt.Errorf("pi: skip %d is past the oldest matching turn: %w", at.Skip, runtime.ErrNotFound)
		}
		return matches[idx], nil
	}
	return 0, fmt.Errorf("pi: fork target needs a turn id, an anchor or a prompt: %w", runtime.ErrNotFound)
}

// nextTurnPromptIndex returns the prompt index of the turn after the one at index.
func (r *Runner) nextTurnPromptIndex(index int) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	best := -1
	for _, rec := range r.turns {
		if rec.PromptUserIndex > index && (best < 0 || rec.PromptUserIndex < best) {
			best = rec.PromptUserIndex
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

// branchUserEntries returns the entry ids of the user messages on the active branch.
func (r *Runner) branchUserEntries() ([]string, error) {
	entries, err := r.branchUserMessages()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out, nil
}

// branchUserTexts returns the prompt text of each user message on the branch.
func (r *Runner) branchUserTexts() ([]string, error) {
	entries, err := r.branchUserMessages()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		var msg piMessage
		if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
			out = append(out, "")
			continue
		}
		out = append(out, msg.text())
	}
	return out, nil
}

// branchUserMessages reads the session file and returns its user messages in
// branch order. Pi stores the expanded prompt, so template invocations match here
// even though TurnStartedEvent.Prompt keeps the raw text.
func (r *Runner) branchUserMessages() ([]sessionEntry, error) {
	file := r.historyFile()
	if file == "" {
		return nil, fmt.Errorf("pi: session has no file yet: %w", runtime.ErrUnsupported)
	}
	entries, err := readSessionEntries(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("pi: session file is not written yet: %w", runtime.ErrNotFound)
		}
		return nil, fmt.Errorf("pi: read session: %w", err)
	}
	var out []sessionEntry
	for _, e := range activeBranch(entries) {
		if e.Type != "message" {
			continue
		}
		var msg piMessage
		if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
			continue
		}
		if msg.Role == "user" {
			out = append(out, e)
		}
	}
	return out, nil
}

// forkInProcess forks the running Pi onto a new session, used by Rewind where the
// conversation continues in the new one.
func (r *Runner) forkInProcess(ctx context.Context, entryID string) (runtime.SessionRef, error) {
	data, err := r.call(ctx, cmdFork, map[string]any{"entryId": entryID}, callTimeout)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	var forkResp struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := json.Unmarshal(data, &forkResp); err == nil && forkResp.Cancelled {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork was cancelled by an extension: %w", runtime.ErrUnsupported)
	}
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

// forkOutOfProcess runs fork/clone in a throwaway `pi --mode rpc` against the same
// session file, so the running process keeps its session. Naming the new session
// is what flushes the copied branch to disk (Pi writes session files lazily).
func (r *Runner) forkOutOfProcess(ctx context.Context, entryID string, clone bool) (runtime.SessionRef, error) {
	file := r.historyFile()
	if file == "" {
		return runtime.SessionRef{}, fmt.Errorf("pi: session has no file to fork: %w", runtime.ErrUnsupported)
	}
	bin, extra, err := launcherArgv(r.launcher)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	path, err := r.host.LookupBinary(bin)
	if err != nil {
		return runtime.SessionRef{}, fmt.Errorf("pi: lookup %q: %w", bin, err)
	}
	argv := append([]string{path}, extra...)
	argv = append(argv, "--mode", "rpc", "--session", file)
	stream, err := r.host.Exec(ctx, runtime.LaunchSpec{Argv: argv, Cwd: r.cwd, Env: r.launcher.Env})
	if err != nil {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork helper: %w", err)
	}
	defer func() { _ = stream.Close() }()

	call := func(id, typ string, args map[string]any) (json.RawMessage, error) {
		payload, err := command(id, typ, args)
		if err != nil {
			return nil, err
		}
		if err := stream.Write(ctx, payload); err != nil {
			return nil, err
		}
		return readExecResponse(ctx, stream, id, typ)
	}

	if clone {
		if _, err := call("fork-1", cmdClone, nil); err != nil {
			return runtime.SessionRef{}, err
		}
	} else {
		raw, err := call("fork-1", cmdFork, map[string]any{"entryId": entryID})
		if err != nil {
			return runtime.SessionRef{}, err
		}
		var forkResp struct {
			Cancelled bool `json:"cancelled"`
		}
		_ = json.Unmarshal(raw, &forkResp)
		if forkResp.Cancelled {
			return runtime.SessionRef{}, fmt.Errorf("pi: fork was cancelled by an extension: %w", runtime.ErrUnsupported)
		}
	}
	rawState, err := call("fork-2", cmdGetState, nil)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	var st stateData
	if err := json.Unmarshal(rawState, &st); err != nil {
		return runtime.SessionRef{}, fmt.Errorf("pi: decode fork state: %w", err)
	}
	if st.SessionID == "" || st.SessionID == r.Ref().NativeID {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork did not create a new session")
	}
	if _, err := call("fork-3", cmdSetSessionName, map[string]any{"name": r.forkName()}); err != nil {
		return runtime.SessionRef{}, err
	}
	_ = stream.CloseStdin()
	if st.SessionFile != "" {
		if _, err := os.Stat(st.SessionFile); err != nil {
			return runtime.SessionRef{}, fmt.Errorf("pi: forked session file %q was not written: %w", st.SessionFile, err)
		}
	}
	return runtime.SessionRef{Agent: runtime.KindPi, NativeID: st.SessionID}, nil
}

func (r *Runner) forkName() string {
	r.mu.Lock()
	name := r.title
	r.mu.Unlock()
	if name == "" {
		name = "forked session"
	}
	return name
}

// historyFile returns the session file backing this runner, if any.
func (r *Runner) historyFile() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.historyID
}

// readExecResponse reads lines from a fork helper until the response for id arrives.
func readExecResponse(ctx context.Context, stream runtime.ExecStream, id, typ string) (json.RawMessage, error) {
	for {
		line, err := stream.ReadLine(ctx)
		if err != nil {
			if stderr := strings.TrimSpace(string(stream.Stderr())); stderr != "" {
				return nil, fmt.Errorf("pi: fork helper %s: %w (%s)", typ, err, stderr)
			}
			return nil, fmt.Errorf("pi: fork helper %s: %w", typ, err)
		}
		rec, err := decodeLine(line)
		if err != nil || rec.typ() != "response" || rec.str("id") != id {
			continue
		}
		if !rec.boolean("success") {
			return nil, fmt.Errorf("pi: fork helper %s: %s", typ, rec.str("error"))
		}
		raw, _ := json.Marshal(rec["data"])
		return raw, nil
	}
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
