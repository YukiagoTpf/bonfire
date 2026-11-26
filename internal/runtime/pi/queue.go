package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Turn and queue attribution.
//
// Every prompt Bonfire writes carries a command id, and Pi answers each prompt
// exactly once with that id (Pi 1.6.0 agent-session.js prompt/_preparePrompt):
//
//   - "started": Pi is about to run it. The answer goes out right before the
//     run's agent_start, and a second run cannot start before this one settles,
//     so the next agent_start opens this command's turn. A run that starts
//     without such an answer is Pi's own (an extension's sendMessage or
//     sendUserMessage): a continuation turn.
//   - "queued": the steer went into Pi's steering queue. The queue_update
//     announcing it always comes first, and Pi answers in the order it queues, so
//     the command owns the oldest steer no answer has claimed. If Pi took or
//     cleared the item before answering, the item was tied to the oldest
//     unanswered steer command when it left the queue.
//   - "handled" (an extension command or an input hook consumed it) or an error:
//     no turn and no queue item will come of it.
//
// A prompt that reaches Pi while it emits agent_settled is answered only after
// the settled record, possibly much later and possibly as "started" for a steer;
// nothing above depends on when the answer comes.
//
// Bonfire only sends steers into a running turn: the after-turn queue belongs to
// RuntimeEnv (contract v4). Pi's follow-up queue is still mirrored because an
// extension can fill it; those items are the agent's own and open agent-initiated
// turns when Pi takes them.
//
// The answers are applied in the read loop (deliverResponse), in stream order,
// from the runner's state rather than from the waiting caller, so they also work
// after a daemon restart. Texts are only a cross-check: Pi expands templates and
// skills, and input hooks rewrite messages, before it queues or echoes them.
//
// Pi removes a queue item right before the user message that delivers it. While a
// clear_queue is unanswered a removal can be either such a take or the clear
// itself; those items wait in limbo until their user message shows up (a take) or
// the clear's answer, whose lists name exactly what was cleared.

// errNotThisTurn stops a busy-time Send before anything is written.
var errNotThisTurn = errors.New("pi: no running turn")

// whenFollowUp marks an item of Pi's follow-up queue in the mirror. Only an
// extension puts items there; the value never leaves the adapter.
const whenFollowUp runtime.TurnWhen = "follow_up"

// busyLocked reports whether a turn is running or about to start, or a prompt
// command is still unanswered (it may start one). Callers hold r.mu.
func (r *Runner) busyLocked() bool {
	return r.runActive || r.turn != nil || len(r.pending) > 0 || r.settling != nil
}

// busy reports whether Pi is running a turn or has one queued to start.
func (r *Runner) busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busyLocked()
}

// awaitingStartLocked reports whether a prompt may still open a turn: one Pi has
// not answered while idle-sent, or one Pi answered "started" whose run has not
// opened yet. Callers hold r.mu.
func (r *Runner) awaitingStartLocked() bool {
	for _, p := range r.pending {
		if p.State == cmdStarted || (p.State == cmdWaiting && p.When == runtime.WhenNowIfIdle) {
			return true
		}
	}
	return false
}

// hasUnsettlablePendingLocked reports a restored command the stream can no longer
// settle on its own (see verifyRestoredTurn). Callers hold r.mu.
func (r *Runner) hasUnsettlablePendingLocked() bool {
	for _, p := range r.pending {
		if p.CmdID == "" || p.State == cmdStarted {
			return true
		}
	}
	return false
}

// Send delivers one user message. WhenNowIfIdle starts a turn, WhenSteer injects
// into the running turn. Anything else is RuntimeEnv's (after-turn queueing) and
// unsupported here.
//
// A steer Pi could not inject into the running turn is refused with ErrTurnBusy
// before anything is written, instead of letting Pi run it later as a turn of its
// own: while Pi compacts (it refuses every prompt then), and once the run has
// ended but the turn is not settled yet (Pi no longer injects; a prompt written
// then becomes the next run).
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
	args := map[string]any{"message": in.Text}
	if len(images) > 0 {
		args["images"] = images
	}
	if when == runtime.WhenSteer {
		args["streamingBehavior"] = "steer"
	}

	textHash, _ := echoFingerprint(in.Text)
	var msgID string
	resp, err := r.writeTracked(ctx, cmdPrompt, args, callTimeout,
		func(cmdID string) error {
			// Decide and register under one lock: a turn that settles between the
			// two steps must not let a between-turns message through, and vice versa.
			if r.compacting {
				return runtime.ErrTurnBusy
			}
			if when == runtime.WhenNowIfIdle && r.busyLocked() {
				return runtime.ErrTurnBusy
			}
			if when == runtime.WhenSteer && !r.busyLocked() {
				// A steer needs a running turn. Pi parks such a message in a queue that
				// only drains once something else starts a turn, so tell the caller to
				// retry as a fresh turn instead of writing anything.
				return errNotThisTurn
			}
			if when == runtime.WhenSteer && (r.runEnded || r.settling != nil) {
				return runtime.ErrTurnBusy
			}
			if when == runtime.WhenSteer && r.promptWithTextPendingLocked(textHash) {
				// Pi removes a queued item by text when a user message starts: a steer
				// with the words of a prompt whose message has not started yet would
				// leave Pi's displayed queue with it, unseen. It waits in RuntimeEnv.
				return runtime.ErrTurnBusy
			}
			r.nextLocalID++
			msgID = fmt.Sprintf("m%d", r.nextLocalID)
			r.pending = append(r.pending, pendingPrompt{
				ID: msgID, CmdID: cmdID, ClientMsgID: in.ClientMsgID,
				Text: in.Text, TextHash: textHash, When: when,
			})
			return nil
		},
		func(cmdID string) {
			if i := r.pendingIndexLocked(cmdID); i >= 0 {
				r.removePendingLocked(i)
			}
			if r.nextLocalID > 0 && msgID == fmt.Sprintf("m%d", r.nextLocalID) {
				r.nextLocalID--
			}
		})
	if errors.Is(err, errNotThisTurn) {
		return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
	}
	if err != nil {
		return nil, err
	}
	if !resp.Success {
		return nil, fmt.Errorf("pi: %s: %s", cmdPrompt, resp.Error)
	}
	var out struct {
		Disposition string `json:"disposition"`
	}
	_ = json.Unmarshal(resp.Data, &out)

	// The read loop already applied the answer (deliverResponse); only the
	// reported disposition is decided here.
	res := &runtime.SendResult{MessageID: msgID}
	switch {
	case out.Disposition == "started":
		// Also a steer that reached Pi after the run had settled: Pi ran it as a
		// new turn, and says so.
		res.Disposition = runtime.DispositionStarted
	case out.Disposition == "handled":
		res.Disposition = runtime.DispositionHandled
	case out.Disposition == "queued" && when == runtime.WhenSteer:
		// Pi injects a queued steer at the next boundary of the running turn,
		// which is what Steered means.
		res.Disposition = runtime.DispositionSteered
	default:
		res.Disposition = runtime.DispositionUndecided
	}
	return res, nil
}

// writeTracked writes one command whose effect on turns or the queue is tracked
// by its id, and waits for the answer.
//
// register runs under r.mu with frameMu held from before register until the write
// has returned. No record is processed in between, so Pi's answer and the
// queue_update it sends first always find the registration, and commands
// registered concurrently reach Pi in the order they were registered. A failed
// write calls unregister (under r.mu), gives the command id back and publishes no
// checkpoint (contract v3); after a successful write the registration is
// checkpointed before waiting. A write that may have reached Pi all the same
// (writeMaybeDelivered) keeps its registration and id, like a written one, so
// Pi's answer still finds them; only the error goes back to the caller.
func (r *Runner) writeTracked(ctx context.Context, typ string, args map[string]any, timeout time.Duration,
	register func(cmdID string) error, unregister func(cmdID string)) (responseMsg, error) {
	r.frameMu.Lock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.frameMu.Unlock()
		return responseMsg{}, runtime.ErrSessionClosed
	}
	r.nextCmdID++
	num := r.nextCmdID
	id := r.cmdIDLocked(num)
	if err := register(id); err != nil {
		r.nextCmdID--
		r.mu.Unlock()
		r.frameMu.Unlock()
		return responseMsg{}, err
	}
	ch := make(chan responseMsg, 1)
	r.pendingCalls[id] = ch
	r.mu.Unlock()

	payload, err := command(id, typ, args)
	if err == nil {
		// A ctx already over writes nothing; any transport may return it bare.
		err = ctx.Err()
	}
	written := false
	if err == nil {
		r.writeMu.Lock()
		err = r.tr.Write(ctx, payload)
		r.writeMu.Unlock()
		written = true
	}
	if err != nil && written && writeMaybeDelivered(err) {
		behind := errors.Is(err, holderclient.ErrAnswerBehindOutput)
		r.mu.Lock()
		delete(r.pendingCalls, id)
		r.keptCmds = append(r.keptCmds, id)
		if behind {
			r.keptBehind = append(r.keptBehind, id)
		}
		read := r.framesRead
		r.mu.Unlock()
		r.emitCheckpoint()
		r.frameMu.Unlock()
		go r.expireKept(id, behind, read)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return responseMsg{}, err
		}
		return responseMsg{}, fmt.Errorf("pi: write %s: %w", typ, err)
	}
	if err != nil {
		r.mu.Lock()
		delete(r.pendingCalls, id)
		unregister(id)
		// A write that never landed must not consume a command id: the next command
		// reuses it, so a retry looks exactly like the first attempt on the wire.
		if r.nextCmdID == num {
			r.nextCmdID--
		}
		r.mu.Unlock()
		r.frameMu.Unlock()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return responseMsg{}, err
		}
		if r.isClosed() {
			return responseMsg{}, runtime.ErrSessionClosed
		}
		return responseMsg{}, fmt.Errorf("pi: write %s: %w", typ, err)
	}
	r.emitCheckpoint()
	r.frameMu.Unlock()
	return r.awaitResponse(ctx, typ, id, ch, timeout)
}

// awaitResponse waits for the answer to a written command. Giving up (ctx, timeout)
// only stops waiting: the command reached Pi, and its answer is still applied when
// it comes.
func (r *Runner) awaitResponse(ctx context.Context, typ, id string, ch chan responseMsg, timeout time.Duration) (responseMsg, error) {
	if timeout <= 0 {
		timeout = callTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	forget := func() {
		r.mu.Lock()
		delete(r.pendingCalls, id)
		r.mu.Unlock()
	}
	select {
	case resp := <-ch:
		return resp, nil
	case <-r.readDone:
		select {
		case resp := <-ch:
			return resp, nil
		default:
		}
		return responseMsg{}, fmt.Errorf("pi: %s: %w (%s)", typ, runtime.ErrSessionClosed, r.stderrTail())
	case <-ctx.Done():
		forget()
		return responseMsg{}, ctx.Err()
	case <-timer.C:
		forget()
		return responseMsg{}, fmt.Errorf("pi: %s timed out after %s", typ, timeout)
	}
}

// promptWithTextPendingLocked reports a prompt with this text fingerprint whose
// own user message Pi has not reported yet: a command not answered or not run
// yet, or the open turn's prompt still to come. Callers hold r.mu.
func (r *Runner) promptWithTextPendingLocked(textHash string) bool {
	if textHash == "" {
		return false
	}
	for _, p := range r.pending {
		if p.When == runtime.WhenNowIfIdle && p.TextHash == textHash {
			return true
		}
	}
	if t := r.turn; t != nil && t.ExpectPrompt && !t.FirstUserSeen {
		if hash, _ := echoFingerprint(t.Prompt); hash == textHash {
			return true
		}
	}
	return false
}

// pendingIndexLocked finds a prompt command by its wire id. Callers hold r.mu.
func (r *Runner) pendingIndexLocked(cmdID string) int {
	if cmdID == "" {
		return -1
	}
	for i, p := range r.pending {
		if p.CmdID == cmdID {
			return i
		}
	}
	return -1
}

// removePendingLocked drops pending[i]. Callers hold r.mu.
func (r *Runner) removePendingLocked(i int) {
	r.pending = append(r.pending[:i:i], r.pending[i+1:]...)
}

// applyResponse applies what an answer means for a tracked command. It runs in the
// read loop and reports whether the answer belonged to one.
func (r *Runner) applyResponse(resp responseMsg) bool {
	if resp.ID == "" {
		return false
	}
	r.mu.Lock()
	isPrompt := r.pendingIndexLocked(resp.ID) >= 0
	isClear := slices.Contains(r.clearCmds, resp.ID)
	r.mu.Unlock()
	switch {
	case isPrompt:
		r.promptAnswered(resp)
		return true
	case isClear:
		r.clearAnswered(resp)
		return true
	}
	return false
}

// promptAnswered applies Pi's answer to one prompt command (see the top of this
// file).
func (r *Runner) promptAnswered(resp responseMsg) {
	disposition := ""
	if resp.Success {
		var out struct {
			Disposition string `json:"disposition"`
		}
		_ = json.Unmarshal(resp.Data, &out)
		disposition = out.Disposition
	}
	var announce []queuedItem
	r.mu.Lock()
	i := r.pendingIndexLocked(resp.ID)
	if i < 0 {
		r.mu.Unlock()
		return
	}
	p := r.pending[i]
	switch {
	case disposition == "started":
		r.pending[i].State = cmdStarted
	case disposition == "queued" && p.State == cmdBound:
		// Pi took or cleared the item before answering; it is tied already.
		r.removePendingLocked(i)
	case disposition == "queued":
		r.removePendingLocked(i)
		if j := unclaimedItem(r.queue, p.When, p.TextHash); j >= 0 {
			item := &r.queue[j]
			r.bindLocked(item, p)
			if !item.Announced {
				item.Announced = true
				announce = append(announce, *item)
			}
		} else {
			r.logf("queued answer without a queue item", "cmd", p.CmdID, "message", p.ID)
		}
	default:
		// "handled", an error, or a disposition this version does not know: no
		// turn and no queue item will come of it.
		r.removePendingLocked(i)
	}
	announce = append(announce, r.orphanItemsLocked()...)
	r.mu.Unlock()
	for _, item := range announce {
		r.emitQueueEvent(item, runtime.QueueQueued)
	}
}

// unclaimedItem returns the index of the oldest item of kind when that no command
// claimed yet, preferring one whose text matches the command's: an item an
// extension queued may sit in front of it. -1 when there is none.
func unclaimedItem(items []queuedItem, when runtime.TurnWhen, textHash string) int {
	first := -1
	for i, item := range items {
		if item.Bound || item.When != when {
			continue
		}
		if textHash != "" && item.TextHash == textHash {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// bindLocked ties a queue item to the command that queued it. Callers hold r.mu.
func (r *Runner) bindLocked(item *queuedItem, p pendingPrompt) {
	item.ID, item.ClientMsgID, item.Bound, item.SentText = p.ID, p.ClientMsgID, true, p.Text
	if p.TextHash != "" && item.TextHash != p.TextHash {
		// A template, a skill or an input hook rewrote the message; the command id
		// decided, the text only cross-checks.
		slog.Debug("pi: queued text differs from the command", "holder", r.holderID, "cmd", p.CmdID, "message", p.ID)
	}
}

// bindOnLeaveLocked ties an item that leaves the queue before its command was
// answered to the oldest unanswered command of its kind (one with the same text
// first), and marks that command so its later "queued" answer does not claim
// another item. Callers hold r.mu.
func (r *Runner) bindOnLeaveLocked(item *queuedItem) {
	if item.Bound {
		return
	}
	best := -1
	for i, p := range r.pending {
		// A kept command may never have reached Pi: an item it did not queue must
		// not be tied to it.
		if p.State != cmdWaiting || p.When != item.When || slices.Contains(r.keptCmds, p.CmdID) {
			continue
		}
		if p.TextHash != "" && p.TextHash == item.TextHash {
			best = i
			break
		}
		if best < 0 {
			best = i
		}
	}
	if best < 0 {
		return
	}
	r.pending[best].State = cmdBound
	r.bindLocked(item, r.pending[best])
}

// orphanItemsLocked marks, and returns, steers no unanswered command can claim
// any more: an extension queued them. They are announced without a client id.
// Follow-ups (only an extension queues those) are never announced: QueueEvent is
// about steers. Callers hold r.mu.
func (r *Runner) orphanItemsLocked() []queuedItem {
	var out []queuedItem
	for i := range r.queue {
		item := &r.queue[i]
		if item.When != runtime.WhenSteer || item.Bound || item.Announced || r.waitingFor(item.When) {
			continue
		}
		item.Announced = true
		out = append(out, *item)
	}
	return out
}

// waitingFor reports an unanswered prompt command of the given kind. Callers hold
// r.mu.
func (r *Runner) waitingFor(when runtime.TurnWhen) bool {
	for _, p := range r.pending {
		if p.State == cmdWaiting && p.When == when {
			return true
		}
	}
	return false
}

// emitQueueEvent publishes one queue lifecycle event, keeping the client_msg_id
// that Send supplied so the optimistic bubble can be matched.
func (r *Runner) emitQueueEvent(item queuedItem, state runtime.QueueState) {
	turnID := ""
	if t := r.currentTurn(); t != nil {
		turnID = t.ID
	}
	r.emitQueueEventIn(turnID, item, state)
}

// emitQueueEventIn publishes one queue lifecycle event in the given turn.
func (r *Runner) emitQueueEventIn(turnID string, item queuedItem, state runtime.QueueState) {
	if item.When != runtime.WhenSteer {
		return
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = turnID
		ev := runtime.QueueEvent{
			EventMeta:   m,
			MessageID:   item.ID,
			ClientMsgID: item.ClientMsgID,
			When:        item.When,
			State:       state,
			Text:        item.Text,
		}
		if state == runtime.QueueDiscarded {
			// Handed back: RuntimeEnv sends again what the user sent, before Pi
			// expanded templates.
			if item.SentText != "" {
				ev.Text = item.SentText
			}
			ev.Reason = "the turn ended before Pi took the steer"
		}
		return ev
	})
}

// queueChanged mirrors Pi's queue snapshot. Each queue_update reflects one change:
// an item appended (Pi queued a message), one removed (Pi took it for the next
// user message, matched by text, which is the head in practice), or everything
// removed (clear). A steer leaving the queue was injected into the running turn; a
// follow-up (an extension's) leaving it means Pi read it in, so the current turn
// closes and the next one, the agent's own, opens on that item.
func (r *Runner) queueChanged(steering, followUp []string) {
	r.mu.Lock()
	var next, removed []queuedItem
	for _, kind := range []struct {
		when  runtime.TurnWhen
		texts []string
	}{{runtime.WhenSteer, steering}, {whenFollowUp, followUp}} {
		var prev []queuedItem
		for _, item := range r.queue {
			if item.When == kind.when {
				prev = append(prev, item)
			}
		}
		hashes := make([]string, len(kind.texts))
		for i, text := range kind.texts {
			hashes[i], _ = echoFingerprint(text)
		}
		gone := removedFromQueue(prev, hashes)
		for i, item := range prev {
			if gone[i] {
				removed = append(removed, item)
			} else {
				next = append(next, item)
			}
		}
		for i := len(prev) - len(gone); i < len(kind.texts); i++ {
			r.nextLocalID++
			next = append(next, queuedItem{
				ID: fmt.Sprintf("q%d", r.nextLocalID), When: kind.when,
				Text: kind.texts[i], TextHash: hashes[i],
			})
		}
	}
	r.queue = next
	if len(r.clearCmds) > 0 {
		// Taken or cleared: decided by the user message or the clear's answer.
		r.limbo = append(r.limbo, removed...)
		removed = nil
	}
	announce := r.orphanItemsLocked()
	r.mu.Unlock()

	for _, item := range announce {
		r.emitQueueEvent(item, runtime.QueueQueued)
	}
	r.takeItems(removed)
}

// removedFromQueue tells which of the previous items of one kind are gone from the
// new snapshot (given as text fingerprints). Pi removes an item by the first
// occurrence of its text, and appends new ones at the end.
func removedFromQueue(prev []queuedItem, next []string) map[int]bool {
	gone := map[int]bool{}
	switch {
	case len(next) == 0:
		for i := range prev {
			gone[i] = true
		}
	case len(next) >= len(prev):
		// Nothing left; anything past the old length is new.
	case len(prev)-len(next) == 1:
		i := 0
		for i < len(next) && prev[i].TextHash == next[i] {
			i++
		}
		for j := 0; j <= i; j++ {
			if prev[j].TextHash == prev[i].TextHash {
				gone[j] = true
				break
			}
		}
	default:
		for i := 0; i < len(prev)-len(next); i++ {
			gone[i] = true
		}
	}
	return gone
}

// takeItems reports items Pi took together (one queue snapshot, or the takes
// a settling turn deferred). Only the first follow-up among them ends the running
// turn; the others are read into the same next turn.
func (r *Runner) takeItems(items []queuedItem) {
	followUp := false
	for _, item := range items {
		if item.When == whenFollowUp {
			if followUp {
				r.mu.Lock()
				if r.settling != nil {
					// The batch's first follow-up is waiting with the settling turn: this
					// one joins it there.
					r.settling.Takes = append(r.settling.Takes, item)
				}
				r.mu.Unlock()
				continue
			}
			followUp = true
		}
		r.takeItem(item)
	}
}

// takeItem reports an item Pi took from its queue. While a settled turn waits for
// its anchor the take waits too: it happened after that turn's end.
func (r *Runner) takeItem(item queuedItem) {
	r.mu.Lock()
	if r.settling != nil {
		r.settling.Takes = append(r.settling.Takes, item)
		r.mu.Unlock()
		return
	}
	if item.When == whenFollowUp {
		r.mu.Unlock()
		// Pi read the follow-up in: the running turn is over, the next is this one,
		// once the running turn has its anchor.
		if r.currentTurn() != nil {
			r.settleCurrentTurn()
			r.mu.Lock()
			if r.settling != nil {
				r.settling.Takes = append(r.settling.Takes, item)
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
		}
		r.openTurnForQueued(item)
		return
	}
	if item.Handed {
		// Already handed back as cleared, yet Pi took it: of steers with the same
		// text Pi took another one. The take belongs to a twin not handed back,
		// which counts as the cleared one from now on.
		item = r.swapHandedLocked(item)
	}
	r.bindOnLeaveLocked(&item)
	announce := !item.Announced
	item.Announced = true
	r.mu.Unlock()
	if announce {
		r.emitQueueEvent(item, runtime.QueueQueued)
	}
	r.emitQueueEvent(item, runtime.QueueStarted)
	r.mu.Lock()
	r.steerTaken = append(r.steerTaken, item)
	r.mu.Unlock()
}

// swapHandedLocked returns the twin (same text, not handed back) of a handed-back
// steer Pi took, and marks the twin handed back in its place. Without a twin the
// item is returned as is. The caller holds r.mu.
func (r *Runner) swapHandedLocked(item queuedItem) queuedItem {
	for _, list := range [][]queuedItem{r.queue, r.limbo} {
		for i := range list {
			twin := &list[i]
			if twin.When == item.When && twin.TextHash == item.TextHash && twin.Bound && !twin.Handed {
				taken := *twin
				twin.Handed = true
				r.logf("Pi took a steer handed back as cleared; its twin takes its place", "item", item.ID, "twin", taken.ID)
				return taken
			}
		}
	}
	r.logf("Pi took a steer handed back as cleared", "item", item.ID)
	return item
}

// cancelItem reports an item a clear_queue dropped.
//
// QueueCancelled is the user's cancel (Interrupt) and is not handed back; an item
// a settled turn's clear dropped was not cancelled by anyone, so it goes back to
// RuntimeEnv as QueueDiscarded. An item already handed back reports nothing more.
//
// An item without a client id that a settle clear dropped is an extension's own,
// not the user's words: it is not handed back, only logged, and closed as
// cancelled if it was announced.
func (r *Runner) cancelItem(item queuedItem, state runtime.QueueState) {
	if item.Handed {
		return
	}
	r.mu.Lock()
	r.bindOnLeaveLocked(&item)
	if state == runtime.QueueDiscarded && r.userCancelledLocked(item) {
		// The user's Interrupt cancelled it, whichever clear dropped it.
		state = runtime.QueueCancelled
	}
	if state == runtime.QueueDiscarded && item.ClientMsgID == "" {
		announced := item.Announced
		r.mu.Unlock()
		r.logf("settle clear dropped an extension's queue item", "item", item.ID, "kind", string(item.When), "item_hash", item.TextHash)
		if announced {
			// It was shown as queued (QueueQueued, no client id): close that, so the
			// App's queue marker does not stay (round 15, L3).
			r.emitQueueEvent(item, runtime.QueueCancelled)
		}
		return
	}
	announce := !item.Announced
	r.mu.Unlock()
	if announce {
		r.emitQueueEvent(item, runtime.QueueQueued)
	}
	r.emitQueueEvent(item, state)
}

// resolveLimboTake settles a parked removal as a take when the user message Pi
// delivers it with starts.
func (r *Runner) resolveLimboTake(text string) {
	r.mu.Lock()
	idx := -1
	for i, item := range r.limbo {
		if sameQueuedText(item, text) {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.mu.Unlock()
		return
	}
	item := r.limbo[idx]
	r.limbo = append(r.limbo[:idx:idx], r.limbo[idx+1:]...)
	r.mu.Unlock()
	r.takeItem(item)
}

// clearAnswered applies the answer to a clear_queue: the lists it carries are
// exactly what Pi cleared. Parked removals that are not on them were takes.
func (r *Runner) clearAnswered(resp responseMsg) {
	var lists struct {
		Steering []string `json:"steering"`
		FollowUp []string `json:"followUp"`
	}
	cleared := resp.Success && json.Unmarshal(resp.Data, &lists) == nil
	r.mu.Lock()
	r.clearCmds = slices.DeleteFunc(r.clearCmds, func(id string) bool { return id == resp.ID })
	state := runtime.QueueCancelled
	if slices.Contains(r.settleClears, resp.ID) {
		if meta := r.forgetSettleClearLocked(resp.ID); !meta.Cancelled {
			state = runtime.QueueDiscarded
		}
	}
	cancelLimbo := map[int]bool{}
	var cancelQueued []queuedItem
	if cleared {
		for _, kind := range []struct {
			when  runtime.TurnWhen
			texts []string
		}{{runtime.WhenSteer, lists.Steering}, {whenFollowUp, lists.FollowUp}} {
			fromLimbo, fromQueue := r.splitClearedLocked(kind.when, kind.texts)
			for _, i := range fromLimbo {
				cancelLimbo[i] = true
			}
			cancelQueued = append(cancelQueued, fromQueue...)
		}
	}
	var taken, cancelled []queuedItem
	for i, item := range r.limbo {
		if cancelLimbo[i] {
			cancelled = append(cancelled, item)
		} else {
			taken = append(taken, item)
		}
	}
	r.limbo = nil
	r.mu.Unlock()

	// Takes happened before the clear (Pi only takes from a non-empty queue).
	r.takeItems(taken)
	for _, item := range append(cancelled, cancelQueued...) {
		r.cancelItem(item, state) // a steer the user cancelled ends cancelled
	}
	// Only now: cancelItem looks each item up in userCancelled.
	r.mu.Lock()
	r.pruneUserCancelledLocked()
	r.mu.Unlock()
}

// splitClearedLocked matches one kind's cleared texts against the items that left
// the queue meanwhile (limbo) and the items still in it. Pi sends the clear's
// queue_update before its answer, so the cleared items are normally the last ones
// in limbo; if the answer came first they are still the head of the queue (and
// are removed from it here). It returns the limbo indexes and the queue items
// that were cleared. Callers hold r.mu.
func (r *Runner) splitClearedLocked(when runtime.TurnWhen, texts []string) ([]int, []queuedItem) {
	if len(texts) == 0 {
		return nil, nil
	}
	hashes := make([]string, len(texts))
	for i, text := range texts {
		hashes[i], _ = echoFingerprint(text)
	}
	var limboIdx, queueIdx []int
	for i, item := range r.limbo {
		if item.When == when {
			limboIdx = append(limboIdx, i)
		}
	}
	for i, item := range r.queue {
		if item.When == when {
			queueIdx = append(queueIdx, i)
		}
	}
	matches := func(items []queuedItem, idx []int) bool {
		for k, i := range idx {
			if items[i].TextHash != hashes[k] {
				return false
			}
		}
		return true
	}
	n := len(hashes)
	if n <= len(limboIdx) && matches(r.limbo, limboIdx[len(limboIdx)-n:]) {
		return limboIdx[len(limboIdx)-n:], nil
	}
	if n <= len(queueIdx) && matches(r.queue, queueIdx[:n]) {
		return nil, r.dropQueueLocked(queueIdx[:n])
	}
	// Mixed or inconsistent: match each cleared text to the first unused item,
	// limbo first.
	r.logf("clear_queue answer does not line up with the mirrored queue", "kind", string(when), "cleared", n)
	usedLimbo := map[int]bool{}
	var fromLimbo, fromQueue []int
	for _, h := range hashes {
		found := false
		for _, i := range limboIdx {
			if !usedLimbo[i] && r.limbo[i].TextHash == h {
				usedLimbo[i], found = true, true
				fromLimbo = append(fromLimbo, i)
				break
			}
		}
		if found {
			continue
		}
		for _, i := range queueIdx {
			if !slices.Contains(fromQueue, i) && r.queue[i].TextHash == h {
				fromQueue = append(fromQueue, i)
				break
			}
		}
	}
	return fromLimbo, r.dropQueueLocked(fromQueue)
}

// dropQueueLocked removes the queue items at idx and returns them. Callers hold
// r.mu.
func (r *Runner) dropQueueLocked(idx []int) []queuedItem {
	if len(idx) == 0 {
		return nil
	}
	var out, kept []queuedItem
	for i, item := range r.queue {
		if slices.Contains(idx, i) {
			out = append(out, item)
		} else {
			kept = append(kept, item)
		}
	}
	r.queue = kept
	return out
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
	r.settleWithAnchor(t, status, apiErr)
}

// sameQueuedText cross-checks an item against the message Pi delivered it as. Pi
// appends resize hints to a queued message with images, so a prefix counts.
func sameQueuedText(item queuedItem, text string) bool {
	if hash, _ := echoFingerprint(text); hash == item.TextHash {
		return true
	}
	return item.Text != "" && strings.HasPrefix(text, item.Text)
}

// clipPending copies pending commands for a checkpoint, dropping long texts (the
// fingerprint stays).
func clipPending(in []pendingPrompt) []pendingPrompt {
	out := append([]pendingPrompt(nil), in...)
	for i := range out {
		if len(out[i].Text) > maxPersistedText {
			out[i].Text = ""
		}
	}
	return out
}

// clipItems copies queue items for a checkpoint, dropping long texts.
func clipItems(in []queuedItem) []queuedItem {
	out := append([]queuedItem(nil), in...)
	for i := range out {
		if len(out[i].Text) > maxPersistedText {
			out[i].Text = ""
		}
		if len(out[i].SentText) > maxPersistedText {
			out[i].SentText = ""
		}
	}
	return out
}

// clearQueue sends clear_queue. What Pi dropped is reported from the read loop
// when the answer arrives.
func (r *Runner) clearQueue(ctx context.Context) error {
	resp, err := r.writeTracked(ctx, cmdClearQueue, nil, callTimeout,
		func(id string) error {
			r.clearCmds = append(r.clearCmds, id)
			return nil
		},
		func(id string) {
			r.clearCmds = slices.DeleteFunc(r.clearCmds, func(c string) bool { return c == id })
		})
	if err != nil {
		return err
	}
	if !resp.Success {
		return fmt.Errorf("pi: %s: %s", cmdClearQueue, resp.Error)
	}
	return nil
}

// Interrupt aborts the running turn.
//
// Pi's abort does not touch the steering/follow-up queues: leftover messages
// would be fed into the next run and keep the session non-releasable. The
// terminal's Esc sends clear_queue before abort for the same reason, so this does
// too and reports each dropped steer as QueueCancelled. InterruptResult's
// StillQueued stays empty: those messages are gone, not waiting.
func (r *Runner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	if !r.Caps().Interrupt {
		return nil, fmt.Errorf("pi: interrupt: %w", runtime.ErrUnsupported)
	}
	if !r.busy() {
		return nil, runtime.ErrNoActiveTurn
	}
	select {
	case r.interruptMu <- struct{}{}:
		defer func() { <-r.interruptMu }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	r.frameMu.Lock()
	r.mu.Lock()
	needClear := len(r.queue) > 0 || r.waitingFor(runtime.WhenSteer)
	// The user stopped the turn: steers its settle clear drops, now or when its
	// answer comes, are cancelled with it, not handed back.
	marks := userCancelMarks{cids: r.noteUserCancelLocked(), clearsBefore: slices.Clone(r.settleClears)}
	if s := r.settling; s != nil && len(s.Leftover) > 0 && !s.UserCancelled {
		s.UserCancelled, marks.settling = true, s
	}
	for _, id := range r.settleClears {
		if meta := r.clearMeta[id]; !meta.Cancelled {
			meta.Cancelled = true
			r.clearMeta[id] = meta
			marks.metas = append(marks.metas, id)
		}
	}
	r.mu.Unlock()
	if !marks.empty() {
		r.emitCheckpoint()
	}
	r.frameMu.Unlock()
	clearRefused := true // nothing to clear: nothing reached Pi either
	if needClear {
		// Best effort: a failed clear still lets the abort through.
		err := r.clearQueue(ctx)
		clearRefused = err != nil && writeRefused(err)
	}
	if _, err := r.call(ctx, cmdAbort, nil, abortTimeout); err != nil {
		if strings.Contains(err.Error(), "timed out") {
			return &runtime.InterruptResult{Unconfirmed: true}, nil
		}
		if clearRefused && writeRefused(err) {
			// Neither the clear nor the abort reached Pi: the run goes on as if the
			// user had not interrupted, and their steers are theirs again (round 15,
			// L1).
			r.undoUserCancel(marks)
		}
		return nil, err
	}
	return &runtime.InterruptResult{}, nil
}

// userCancelMarks are what one Interrupt call marked as the user's cancel.
type userCancelMarks struct {
	cids     []string      // added to userCancelled
	settling *settlingTurn // set UserCancelled on
	metas    []string      // settle clears marked Cancelled
	// clearsBefore are the settle clears there were when it marked: a settle
	// clear of the marked settling turn written since took its Cancelled from
	// that mark.
	clearsBefore []string
}

func (m userCancelMarks) empty() bool {
	return len(m.cids) == 0 && m.settling == nil && len(m.metas) == 0
}

// undoUserCancel takes back what a failed Interrupt marked, and checkpoints.
// Interrupts run one at a time (interruptMu), so the marks are this call's own.
// What already went out while they stood stays as it is: a settle clear
// answered, or a leftover handed over, in that window reported its steers
// cancelled (the events are sent); only what is still unsettled is taken back,
// including a settle clear the marked settling turn wrote meanwhile.
func (r *Runner) undoUserCancel(m userCancelMarks) {
	if m.empty() {
		return
	}
	r.frameMu.Lock()
	r.mu.Lock()
	r.userCancelled = slices.DeleteFunc(r.userCancelled, func(cid string) bool { return slices.Contains(m.cids, cid) })
	if m.settling != nil && r.settling == m.settling {
		r.settling.UserCancelled = false
		for _, id := range r.settling.Clears {
			if slices.Contains(m.clearsBefore, id) {
				continue
			}
			if meta, ok := r.clearMeta[id]; ok {
				meta.Cancelled = false
				r.clearMeta[id] = meta
			}
		}
	}
	for _, id := range m.metas {
		if meta, ok := r.clearMeta[id]; ok {
			meta.Cancelled = false
			r.clearMeta[id] = meta
		}
	}
	r.mu.Unlock()
	r.emitCheckpoint()
	r.frameMu.Unlock()
}
