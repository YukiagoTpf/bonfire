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

	// The registration and the disposition are both settled now; publish one
	// checkpoint so a restart recovers the real state (contract v3: no checkpoint
	// for a write that never landed).
	r.checkpoint()

	res := &runtime.SendResult{MessageID: msgID}
	switch {
	case out.Disposition == "started" && when == runtime.WhenSteer:
		// Pi had already settled the run, so it ran the steer as a new turn. Only the
		// reported disposition changes: openTurn claims the pending entry whenever
		// agent_start arrives, and Send must not set awaitingStart afterwards (a fast
		// run would have cleared it already, leaving the session busy forever).
		res.Disposition = runtime.DispositionStarted
	case out.Disposition == "handled":
		// An extension command ran to completion without opening a turn: forget the
		// registration so the session is idle again, and checkpoint that (otherwise
		// the persisted state keeps a pending prompt and every later Send is busy).
		res.Disposition = runtime.DispositionHandled
		r.frameMu.Lock()
		r.mu.Lock()
		r.dropPendingLocked(msgID)
		if when == runtime.WhenNowIfIdle {
			r.awaitingStart = false
		}
		r.mu.Unlock()
		r.emitCheckpoint()
		r.frameMu.Unlock()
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

	// Pi takes from the queue head, so when the snapshot got shorter the first
	// len(prev)-len(next) items of that kind are the ones that left.
	ofKind := func(when runtime.TurnWhen) []queuedItem {
		var out []queuedItem
		for _, p := range prev {
			if p.When == when {
				out = append(out, p)
			}
		}
		return out
	}
	claim := func(when runtime.TurnWhen, text string, taken int, pos int) (queuedItem, bool) {
		list := ofKind(when)
		if pos+taken < len(list) {
			item := list[pos+taken]
			item.Text = text
			return item, false
		}
		for i, p := range r.pending {
			if p.When != when || p.Text != text {
				continue
			}
			r.pending = append(r.pending[:i], r.pending[i+1:]...)
			return queuedItem{ID: p.ID, When: when, Text: text, ClientMsgID: p.ClientMsgID}, true
		}
		r.nextLocalID++
		return queuedItem{ID: fmt.Sprintf("q%d", r.nextLocalID), When: when, Text: text}, true
	}

	var next, added, removed []queuedItem
	for _, when := range []runtime.TurnWhen{runtime.WhenSteer, runtime.WhenAfterTurn} {
		texts := steering
		if when == runtime.WhenAfterTurn {
			texts = followUp
		}
		taken := len(ofKind(when)) - len(texts)
		if taken < 0 {
			taken = 0
		}
		for pos, text := range texts {
			item, isNew := claim(when, text, taken, pos)
			next = append(next, item)
			if isNew {
				added = append(added, item)
			}
		}
		// The ones Pi consumed are the head of the previous list.
		list := ofKind(when)
		for i := 0; i < taken && i < len(list); i++ {
			removed = append(removed, list[i])
		}
	}
	clearing := r.awaitingClear
	r.queue = next
	if clearing && len(next) == 0 {
		r.awaitingClear = false
	}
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
	// Rewind(to) cuts before turn to, and the conversation continues in the new
	// session: Pi's own fork switches this process, which is what runtimeenv adopts
	// via ContinuedFrom.
	ref, err := r.forkInProcess(ctx, entries[index], index)
	if err != nil {
		return nil, err
	}
	return &runtime.RewindResult{NewRef: &ref}, nil
}

// Fork copies the session up to and including the given turn, without touching the
// running process: runtimeenv opens the copy on its own. Fork(zero TurnRef) copies
// the whole session.
//
// Trade-off: because the copy is written here instead of running Pi, extensions do
// not get `session_before_fork` for a Fork (they cannot veto it, and get no
// notification). Running a second Pi was rejected: it can append to the parent
// session file (thinking-level changes, extension hooks, a trailing newline fix)
// and move the parent's leaf. Rewind still goes through Pi, so extensions do see
// `session_before_fork` there.
//
// Known edge case: if an extension called `navigateTree` without generating a
// summary, Pi's in-memory leaf can differ from the file's. Fork(latest) copies the
// file's active branch, which may then be a branch Pi had already left.
//
// Shared semantics: Fork(at) contains turn at and everything before it. Pi's files
// cut a branch before a user message, so the target is the *next* turn's prompt
// entry; when at is the last turn the whole branch is the answer. A running turn
// cannot be copied (it would be half a turn): Fork(at=running) is ErrTurnBusy and
// Fork(latest) cuts before the running turn.
func (r *Runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at == (runtime.TurnRef{})
	if latest && !r.Caps().Fork {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork: %w", runtime.ErrUnsupported)
	}
	if !latest && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, fmt.Errorf("pi: fork from turn: %w", runtime.ErrUnsupported)
	}
	branch, err := r.branch()
	if err != nil {
		return runtime.SessionRef{}, err
	}
	turns := branchTurns(branch)

	r.mu.Lock()
	running := ""
	if r.turn != nil {
		running = r.turn.ID
	}
	r.mu.Unlock()

	cutIndex := -1 // index among all user messages
	cutBeforePrompt := false
	if latest {
		if running != "" {
			// Copy everything the branch holds before the running turn: cutting at
			// the next turn start would include the half turn being written.
			idx, ok := r.turnPromptIndex(running)
			if !ok {
				// The prompt is not in the file yet: nothing of this turn exists.
				idx = len(userMessagesOf(branch))
			}
			cutIndex = idx
			cutBeforePrompt = true
		}
	} else {
		if running != "" && at.TurnID == running {
			return runtime.SessionRef{}, fmt.Errorf("pi: turn %q is still running: %w", at.TurnID, runtime.ErrTurnBusy)
		}
		idx, err := r.resolveTurnIndexWithBranch(ctx, at, branch)
		if err != nil {
			return runtime.SessionRef{}, err
		}
		cutIndex = idx
	}

	endIndex, hasEnd := r.turnEndIndex(at.TurnID, cutIndex)
	cutEntry := ""
	clone := cutIndex < 0
	if cutBeforePrompt {
		users := userMessagesOf(branch)
		if cutIndex >= len(users) {
			// Nothing of the running turn is on disk; the whole branch is the copy.
			clone = true
		} else {
			cutEntry = users[cutIndex].ID
		}
	} else if !clone {
		users := userMessagesOf(branch)
		switch {
		case hasEnd && endIndex >= len(users):
			// The recorded turn ran to the end of the branch: copy all of it.
			clone = true
		case hasEnd:
			// Everything up to the turn's recorded end belongs to it (including a
			// steer Pi injected after the final answer); the next message is the next
			// turn.
			cutEntry = users[endIndex].ID
		default:
			// No record for this turn (imported session): fall back to the file
			// structure, which cannot tell a steer from a new prompt. A user message
			// right after a tool result is treated as a new turn (the run may have
			// ended inside the tool).
			if next, ok := nextTurnStart(turns, cutIndex); ok {
				cutEntry = next.EntryID
			} else {
				clone = true
			}
		}
	}
	file := r.historyFile()
	if file == "" {
		return runtime.SessionRef{}, fmt.Errorf("pi: session has no file to fork: %w", runtime.ErrUnsupported)
	}
	_, newID, err := writeForkFile(file, cutEntry, clone)
	if err != nil {
		return runtime.SessionRef{}, err
	}
	r.checkpoint()
	return runtime.SessionRef{Agent: runtime.KindPi, NativeID: newID}, nil
}

// turnEndIndex returns the recorded end position of a turn. When the turn is not
// recorded it reports ok=false and the caller falls back to the file structure.
func (r *Runner) turnEndIndex(turnID string, promptIndex int) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.turns {
		if rec.ID == turnID && rec.EndUserIndex > 0 {
			return rec.EndUserIndex, true
		}
	}
	// A caller that identified the turn only by anchor/prompt still wants the end
	// position of that turn when it is recorded.
	for _, rec := range r.turns {
		if rec.PromptUserIndex == promptIndex && rec.EndUserIndex > 0 {
			return rec.EndUserIndex, true
		}
	}
	return 0, false
}

// nextRecordedTurnIndex returns the prompt index of the recorded turn that follows
// the given one, when this process (or the session's sidecar) knows it.
func (r *Runner) nextRecordedTurnIndex(userIndex int) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	best := -1
	for _, rec := range r.turns {
		if rec.PromptUserIndex > userIndex && (best < 0 || rec.PromptUserIndex < best) {
			best = rec.PromptUserIndex
		}
	}
	return best, best >= 0
}

// nextTurnStart finds the first turn start after the given user-message index.
func nextTurnStart(turns []turnStart, userIndex int) (turnStart, bool) {
	for _, t := range turns {
		if t.UserIndex > userIndex {
			return t, true
		}
	}
	return turnStart{}, false
}

// resolveTurnIndex maps a TurnRef onto the index of the user message that opened
// that turn on the active branch.
//
// Pi never exposes entry ids during a turn, so the mapping goes through the turn
// records kept in AdapterState (TurnID, verified against the branch), an explicit
// Anchor, or - as a last resort - the prompt text as Pi stored it (expanded, so a
// template invocation still matches). Nothing is clamped: an unknown turn is
// ErrNotFound, never "the latest turn".
func (r *Runner) resolveTurnIndex(ctx context.Context, at runtime.TurnRef) (int, error) {
	branch, err := r.branch()
	if err != nil {
		return 0, err
	}
	return r.resolveTurnIndexWithBranch(ctx, at, branch)
}

func (r *Runner) resolveTurnIndexWithBranch(ctx context.Context, at runtime.TurnRef, branch []sessionEntry) (int, error) {
	users := userMessagesOf(branch)
	texts := make([]string, 0, len(users))
	for _, u := range users {
		var msg piMessage
		_ = json.Unmarshal(u.Message, &msg)
		texts = append(texts, msg.text())
	}
	if at.Anchor != "" {
		for i, u := range users {
			if u.ID == at.Anchor {
				return i, nil
			}
		}
		return 0, fmt.Errorf("pi: entry %q is not on the active branch: %w", at.Anchor, runtime.ErrNotFound)
	}
	if at.TurnID != "" {
		r.mu.Lock()
		var rec turnRecord
		found := false
		for _, candidate := range r.turns {
			if candidate.ID == at.TurnID {
				rec, found = candidate, true
				break
			}
		}
		r.mu.Unlock()
		mismatch := false
		switch {
		case !found:
			mismatch = true
		case rec.PromptUserIndex < 0 || rec.PromptUserIndex >= len(texts):
			mismatch = true
		default:
			// The record was taken when the turn ran; a mismatch means the branch
			// moved under it (rewind in another process, edited session).
			if rec.EchoHash != "" {
				hash, _ := echoFingerprint(texts[rec.PromptUserIndex])
				mismatch = hash != rec.EchoHash
			}
		}
		if !mismatch {
			return rec.PromptUserIndex, nil
		}
		// An unknown or stale TurnID is fine when the caller also names the turn:
		// runtimeenv always sends the prompt it recorded, which is the *original*
		// text - a template invocation only matches an imported session (there the
		// file holds the expanded text). Without a prompt, refuse.
		if at.Anchor == "" && strings.TrimSpace(at.Prompt) == "" {
			return 0, fmt.Errorf("pi: turn %q is not resolvable on this branch: %w", at.TurnID, runtime.ErrNotFound)
		}
	}
	if strings.TrimSpace(at.Prompt) != "" {
		// Only prompts that open a turn are candidates: a steer with the same text is
		// not a turn runtimeenv could be counting.
		want := strings.TrimSpace(at.Prompt)
		var matches []int
		for _, turn := range promptTurns(branch) {
			if strings.TrimSpace(turn.Text) == want {
				matches = append(matches, turn.UserIndex)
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

// turnPromptIndex returns the recorded prompt index of a turn.
func (r *Runner) turnPromptIndex(id string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.turns {
		if rec.ID == id {
			return rec.PromptUserIndex, true
		}
	}
	return 0, false
}

// branch returns the active branch of the session file.
func (r *Runner) branch() ([]sessionEntry, error) {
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
	return activeBranch(entries), nil
}

// userMessagesOf returns the user message entries of a branch in order.
func userMessagesOf(branch []sessionEntry) []sessionEntry {
	var out []sessionEntry
	for _, e := range branch {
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
	return out
}

// branchUserEntries returns the entry ids of the user messages on the active branch.
func (r *Runner) branchUserEntries() ([]string, error) {
	branch, err := r.branch()
	if err != nil {
		return nil, err
	}
	users := userMessagesOf(branch)
	out := make([]string, 0, len(users))
	for _, u := range users {
		out = append(out, u.ID)
	}
	return out, nil
}

// forkInProcess forks the running Pi onto a new session, used by Rewind where the
// conversation continues in the new one. cutIndex is the position of the cut
// among the user messages; the runner re-bases its counters on it so later turns
// resolve against the new branch instead of the old one.
func (r *Runner) forkInProcess(ctx context.Context, entryID string, cutIndex int) (runtime.SessionRef, error) {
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

	r.frameMu.Lock()
	prev := r.Ref().SessionID()
	r.applyState(st)
	r.mu.Lock()
	// The rewritten branch is shorter: the loop's prompt counter has to agree with
	// the file again, and turn records past the cut no longer exist.
	r.userItemSeq = cutIndex
	kept := r.turns[:0]
	for _, rec := range r.turns {
		if rec.PromptUserIndex < cutIndex {
			kept = append(kept, rec)
		}
	}
	r.turns = kept
	// A fresh fork file only appears on the next append; until then a restart
	// could not resume it, so idle release stays closed.
	r.forkFileLate = true
	ref := r.ref
	historyID := r.historyID
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionBoundEvent{EventMeta: m, Ref: ref, ContinuedFrom: prev, HistoryID: historyID}
	})
	// frameMu is already held here, so emit the checkpoint directly.
	r.emitCheckpoint()
	r.frameMu.Unlock()
	r.persistTurns()
	return ref, nil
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
