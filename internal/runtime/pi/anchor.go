package pi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Late native anchors (contract v4).
//
// Pi reports no entry ids while a turn runs: message events carry the message,
// not the session entry it becomes. Once Pi settles a turn, every entry of it is
// in the session (Pi appends an entry in the same step that emits its
// message_end), so the runner asks for the entries after a cursor
// (get_entries{since}) and walks from Pi's leaf back along parentId to the
// cursor. The turn's anchor is its first user entry; a turn an extension opened
// without one is anchored at its first entry (the extension's custom message, else
// its first message).
//
// The TurnEndedEvent carries the anchor, so it waits for the answer; every stdout
// line that arrives meanwhile is held back and processed after it, in order, so
// the next turn never starts before this one ends.
//
// The next cursor is not simply Pi's leaf: a prompt Pi deferred past
// agent_settled, or a run an extension started then, can already have written
// entries by the time get_entries is answered. Pi appends an entry in the same
// step that emits its message_end, so those entries are exactly the ones whose
// message events are among the held lines: the last m message entries on the
// walk belong to what comes next, and the cursor stops right before them. (A
// run an extension started begins with a custom message, so counting user
// entries alone would miss it.) When the count does not fit the walk, the turn's
// k reported user messages decide instead: a (k+1)th user entry begins the next
// turn.
//
// When Pi no longer knows the cursor ("Entry not found": the session was switched
// or rewritten under the runner) the whole session is read and the turn's own user
// messages are taken to be the last k on the leaf's branch. A Pi without
// get_entries, or one that does not answer within anchorTimeout, ends the turn
// without an anchor.

// anchorTimeout bounds the wait for a get_entries answer. Pi answers it
// synchronously; this only covers a lost write or a hung process.
const anchorTimeout = 10 * time.Second

// settleWithAnchor ends t once its native anchor is known. It runs in the read
// loop with frameMu held.
func (r *Runner) settleWithAnchor(t *turnState, status runtime.TurnStatus, apiErr *runtime.APIError) {
	r.closeTurn(t)
	r.mu.Lock()
	if r.noEntries || r.closed || r.sawExit {
		// No lookup possible (an older Pi, or the process is gone).
		r.mu.Unlock()
		r.emitTurnEnded(t, status, apiErr, "")
		return
	}
	r.settling = &settlingTurn{Turn: t, Status: status, Err: apiErr}
	if left := r.leftoverSteersLocked(); len(left) > 0 {
		r.settling.Leftover, r.settling.clearDue = left, true
	}
	r.mu.Unlock()
	r.lookupAnchorLocked()
}

// leftoverSteersLocked returns this runner's steers still in Pi's queue once the
// run settled. Pi only injects a steer while its run goes on; one it accepted too
// late (an extension aborted the run, or the steer reached Pi after its last
// steering check) stays queued and would surface in whatever turn comes next,
// keeping the session from ever being idle-released. Such steers are cleared and
// handed back to RuntimeEnv as QueueDiscarded before the turn ends (contract v4:
// it puts them back at the head of its queue).
//
// clear_queue drops everything, so it is normally only used when every queued
// item is one of this runner's steers; an extension's items stay where they are.
// The exception is a steer the user's Interrupt cancelled: its own clear did not
// reach Pi (refused, or never read), and left queued it would run in whatever
// turn comes next. Then the clear goes out anyway (round 14, seed 113): each
// steer of the runner's ends by itself (cancelled if the user cancelled it,
// handed back otherwise), and the extension's items it drops are only logged,
// as any extension item a clear drops is (cancelItem). Steers already handed
// back (their clear is still to be read) are not cleared again. The caller
// holds r.mu.
func (r *Runner) leftoverSteersLocked() []queuedItem {
	var out []queuedItem
	foreign, cancelled := false, false
	for _, item := range r.queue {
		if item.When != runtime.WhenSteer || !item.Bound {
			foreign = true
			continue
		}
		if !item.Handed {
			out = append(out, item)
			cancelled = cancelled || r.userCancelledLocked(item)
		}
	}
	if foreign && !cancelled {
		return nil
	}
	return clipItems(out)
}

// discardLeftovers hands the settling turn's leftover steers that Pi cleared back
// to RuntimeEnv, right before its TurnEnded. Pi answers the clear before the
// lookup (both are synchronous and were written in that order), so the answer is
// normally among the held lines and names exactly what was cleared; a steer
// missing from it was taken by a run that started meanwhile. Pi takes from the
// head of its queue and the clear drops what is left, so among steers with the
// same text the cleared ones are the last.
//
// The clear itself takes effect where its answer sits in the stream: its id joins
// clearCmds before the held lines are processed, so its queue_update parks what
// it removes in limbo and clearAnswered settles takes and drops in order (an item
// a run took first, or a follow-up an extension queued meanwhile, is reported as
// what it was). The handed-back items stay in the mirror until then, marked
// Handed, and report nothing more.
//
// Without an answer among the held lines:
//   - the process exited: every leftover still mirrored is handed back;
//   - a run started after the settle: it may take some first, so the clear is
//     tracked like an answered one and its late answer decides (clearAnswered
//     hands back what it dropped); it is given up after a while (expireClear);
//   - otherwise (the lookup timed out, or Pi never answered the clear): every
//     leftover still mirrored counts as cleared and leaves the mirror now.
//
// Nothing is handed back when no clear reached the holder. The caller holds
// frameMu.
func (r *Runner) discardLeftovers(s *settlingTurn, held [][]byte) {
	r.mu.Lock()
	clears := append([]string(nil), s.Clears...)
	exited := r.sawExit
	r.mu.Unlock()
	if len(s.Leftover) == 0 || len(clears) == 0 {
		return
	}
	cleared := map[string]int{}
	var answered []string
	for _, line := range held {
		var resp responseMsg
		if json.Unmarshal(line, &resp) != nil || resp.Type != "response" || !slices.Contains(clears, resp.ID) {
			continue
		}
		var lists struct {
			Steering []string `json:"steering"`
		}
		if !resp.Success || json.Unmarshal(resp.Data, &lists) != nil {
			continue
		}
		answered = append(answered, resp.ID)
		for _, text := range lists.Steering {
			hash, _ := echoFingerprint(text)
			cleared[hash]++
		}
	}
	state := runtime.QueueDiscarded
	if s.UserCancelled {
		state = runtime.QueueCancelled
	}
	track := func(ids []string, expire bool) {
		var items []string
		for _, left := range s.Leftover {
			items = append(items, left.ID)
		}
		for _, id := range ids {
			if !slices.Contains(r.clearCmds, id) {
				r.clearCmds = append(r.clearCmds, id)
				r.settleClears = append(r.settleClears, id)
				if r.clearMeta == nil {
					r.clearMeta = map[string]clearMeta{}
				}
				r.clearMeta[id] = clearMeta{Items: items, Cancelled: s.UserCancelled}
				if expire {
					go r.expireClear(id)
				}
			}
		}
	}
	if len(answered) == 0 {
		if exited {
			// Track the clear (it may have been read: a held queue_update then parks
			// the steers instead of reading as a take), without an expiry: handleExit
			// settles what is still unresolved once the held lines (a take among
			// them) are processed.
			r.mu.Lock()
			track(clears, false)
			r.mu.Unlock()
			return
		}
		// The answer is still to come (the read loop is behind, or Pi is slow):
		// it decides, and the clear is given up after a while (expireClear).
		r.mu.Lock()
		track(clears, true)
		r.mu.Unlock()
		return
	}
	type handBack struct {
		item  queuedItem
		state runtime.QueueState
	}
	var gone []handBack
	r.mu.Lock()
	for j := len(s.Leftover) - 1; j >= 0; j-- {
		left := s.Leftover[j]
		i := slices.IndexFunc(r.queue, func(q queuedItem) bool { return q.ID == left.ID && q.Bound && !q.Handed })
		if i < 0 {
			continue
		}
		item := r.queue[i]
		if cleared[item.TextHash] == 0 {
			continue // taken, not cleared
		}
		cleared[item.TextHash]--
		r.queue[i].Handed = true
		st := state
		if r.userCancelledLocked(item) {
			st = runtime.QueueCancelled
		}
		gone = append(gone, handBack{item, st})
	}
	track(answered, false)
	r.mu.Unlock()
	slices.Reverse(gone) // in queue order
	for _, g := range gone {
		r.emitQueueEventIn(s.Turn.ID, g.item, g.state)
	}
}

// clearMeta is what a settle clear was written for.
type clearMeta struct {
	Items     []string `json:"items,omitempty"`
	Cancelled bool     `json:"cancelled,omitempty"`
}

// forgetSettleClearLocked drops a settle clear from the pending clears and
// returns its meta. The caller holds r.mu.
func (r *Runner) forgetSettleClearLocked(id string) clearMeta {
	r.clearCmds = slices.DeleteFunc(r.clearCmds, func(c string) bool { return c == id })
	r.settleClears = slices.DeleteFunc(r.settleClears, func(c string) bool { return c == id })
	meta := r.clearMeta[id]
	delete(r.clearMeta, id)
	return meta
}

// expireClear gives up a settle clear whose answer never came. The leftovers it
// was written for that are still mirrored (in the queue or parked in limbo) go
// back; so does anything else parked in limbo, as long as no other clear is
// pending that could explain it (the user's Interrupt, whose answer reports its
// own drops as cancelled). While its answer is among the held lines it is not
// given up.
func (r *Runner) expireClear(id string) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	since := time.Now()
	for {
		select {
		case <-r.readDone:
			return
		case <-ticker.C:
		}
		r.mu.Lock()
		wait := r.anchorWait
		r.mu.Unlock()
		if time.Since(since) < wait {
			continue
		}
		r.frameMu.Lock()
		r.mu.Lock()
		if !slices.Contains(r.clearCmds, id) || r.closed {
			r.mu.Unlock()
			r.frameMu.Unlock()
			return
		}
		if r.answerHeldLocked(id) {
			r.mu.Unlock()
			r.frameMu.Unlock()
			since = time.Now()
			continue
		}
		meta := r.forgetSettleClearLocked(id)
		state := runtime.QueueDiscarded
		if meta.Cancelled {
			state = runtime.QueueCancelled
		}
		mine := func(q queuedItem) bool { return slices.Contains(meta.Items, q.ID) && q.Bound && !q.Handed }
		var dropped []queuedItem
		r.queue = slices.DeleteFunc(r.queue, func(q queuedItem) bool {
			if mine(q) {
				dropped = append(dropped, q)
				return true
			}
			return false
		})
		alone := len(r.clearCmds) == 0
		r.limbo = slices.DeleteFunc(r.limbo, func(q queuedItem) bool {
			if alone || mine(q) && !r.waitingClear() {
				dropped = append(dropped, q)
				return true
			}
			return false
		})
		r.mu.Unlock()
		r.logf("settle clear never answered", "cmd", id, "dropped", len(dropped))
		for _, item := range dropped {
			r.cancelItem(item, state) // a steer the user cancelled ends cancelled
		}
		r.mu.Lock()
		r.pruneUserCancelledLocked() // after cancelItem has looked the items up
		r.mu.Unlock()
		r.emitCheckpoint()
		r.frameMu.Unlock()
		return
	}
}

// expireKept rolls back a kept command's registration (writeTracked) that Pi has
// not answered: the write never reached Pi after all (the holder refused it once
// ctx had ended), and the runner must not stay busy on it. Pi's answers do not
// come in write order for prompts (rpc-mode handles each line concurrently and a
// prompt answers after its async input hooks), so a prompt can only expire by
// time; a clear is also dropped as soon as a later command is answered
// (dropUnreadKeptClears).
//
// The clock runs only while the read loop has caught up: a frame waiting in
// Frames restarts it, and so does Pi's answer held back by a settling turn. A
// frame read does not: a session whose extensions or stderr trickle output
// would otherwise never expire it (round 14, R14-2). It expires after keptWait
// (anchorTimeout) of that. A write that ended with ErrAnswerBehindOutput
// (behind) left output still to read before its answer; its clock starts only
// once a frame after read was taken. The wait ends when Pi exits, whose own
// path settles what is left.
//
// The registration is dropped whatever its state (a bound prompt's item keeps
// its binding); the command id is not given back, since Pi may yet answer it and
// a later command must not take that answer. A clear's parked steers, with no
// other clear pending, are decided once nothing more can say Pi took them: at
// once on an idle session or a run that already ended, at the run's end
// otherwise (settleParkedAtRunEnd),
// since a take's user message may be the next frame. Of those, the ones the
// user's Interrupt cancelled end cancelled (cancelItem), any other goes back.
// Once the runner has nothing left to do it says so (SessionMetaEvent Idle), so
// RuntimeEnv retries a drain that met ErrTurnBusy.
func (r *Runner) expireKept(id string, behind bool, read uint64) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	since := time.Now()
	caughtUp := !behind
	for {
		select {
		case <-r.readDone:
			return
		case <-ticker.C:
		}
		r.mu.Lock()
		wait := r.keptWait
		if !r.keptQuietLocked(id) {
			since = time.Now() // frames wait, or the answer is held back
		}
		if !caughtUp && r.framesRead != read {
			// Output after the write was read: the backlog it was behind is moving.
			since, caughtUp = time.Now(), true
		}
		r.mu.Unlock()
		if !caughtUp || time.Since(since) < wait {
			continue
		}
		r.frameMu.Lock()
		r.mu.Lock()
		if !slices.Contains(r.keptCmds, id) || r.closed {
			r.mu.Unlock()
			r.frameMu.Unlock()
			return
		}
		if !r.keptQuietLocked(id) {
			// Frames came in since the last tick: not caught up.
			since = time.Now()
			r.mu.Unlock()
			r.frameMu.Unlock()
			continue
		}
		r.forgetKeptLocked(id)
		if i := r.pendingIndexLocked(id); i >= 0 {
			r.removePendingLocked(i)
		}
		var dropped []queuedItem
		if slices.Contains(r.clearCmds, id) {
			r.clearCmds = slices.DeleteFunc(r.clearCmds, func(c string) bool { return c == id })
			// A run that already ended (agent_end, no retry) takes nothing more,
			// even while it settles.
			if len(r.clearCmds) == 0 && (!r.runActive || r.runEnded) {
				dropped, r.limbo = r.limbo, nil
			}
		}
		r.mu.Unlock()
		r.logf("kept command never answered", "cmd", id, "dropped", len(dropped))
		for _, item := range dropped {
			r.cancelItem(item, runtime.QueueDiscarded)
		}
		r.mu.Lock()
		r.pruneUserCancelledLocked()
		idle := !r.busyLocked() && !r.closed
		r.mu.Unlock()
		r.emitCheckpoint()
		if idle {
			r.emitIdle()
		}
		r.frameMu.Unlock()
		return
	}
}

// keptQuietLocked reports whether, for kept command id, the read loop has caught
// up: no frame waits in Frames and Pi's answer to it is not held back by a
// settling turn. The caller holds r.mu.
func (r *Runner) keptQuietLocked(id string) bool {
	return len(r.tr.Frames()) == 0 && !r.answerHeldLocked(id)
}

// settleParkedAtRunEnd decides the steers left parked after a kept clear expired
// during the run (expireKept): no clear is pending any more, and the run is over,
// so no user message will show Pi took them. They were cleared: the ones the
// user's Interrupt cancelled end cancelled, any other goes back. Runs in the read
// loop at agent_end, and again at agent_settled for a clear that expired in
// between.
func (r *Runner) settleParkedAtRunEnd() {
	r.mu.Lock()
	if len(r.clearCmds) > 0 || len(r.limbo) == 0 {
		r.mu.Unlock()
		return
	}
	dropped := r.limbo
	r.limbo = nil
	r.mu.Unlock()
	r.logf("steers parked behind an expired clear settled at the run's end", "dropped", len(dropped))
	for _, item := range dropped {
		r.cancelItem(item, runtime.QueueDiscarded)
	}
	r.mu.Lock()
	r.pruneUserCancelledLocked()
	r.mu.Unlock()
}

// forgetKeptLocked drops id from the kept commands. The caller holds r.mu.
func (r *Runner) forgetKeptLocked(id string) {
	r.keptCmds = slices.DeleteFunc(r.keptCmds, func(c string) bool { return c == id })
	r.keptBehind = slices.DeleteFunc(r.keptBehind, func(c string) bool { return c == id })
}

// dropUnreadKeptClears rolls back each kept clear written before command answered:
// Pi answers clear_queue synchronously as it reads it, so a clear it had read
// would have been answered first. The steers parked behind it, with no other
// clear pending, left Pi's queue by Pi's own doing: they are takes, settled as
// a clear that dropped nothing settles them. Runs in the read loop.
//
// This rule holds for clears only; do not extend it to prompts. In Pi 1.6.0:
//   - rpc-mode.js reads stdin line by line and calls `void handleInputLine(line)`
//     for each: lines are handled concurrently, not one after another.
//   - Its "clear_queue" case returns success(session.clearQueue()) with no await;
//     the answer is output in a microtask queued before any later line's.
//   - Its "prompt" case answers from the preflightResult callback, which
//     agent-session.js prompt() calls only after `await _preparePrompt` (the
//     extension input hooks, `await _runInputHandlers`) and, for a steer,
//     `await _queueSteer`.
//
// So an answer to a command written after a prompt does not show that Pi never
// read the prompt: a later clear is regularly answered first. A kept prompt only
// expires on a quiet stream (expireKept).
//
// "Written after" comes from command ids, so only answers whose id is ordered
// against the kept clear count (deliverResponse): a pending prompt or a clear.
// A kept clear is the user's, written by writeTracked with frameMu held from
// its id to the end of its write, so every id taken under frameMu after it
// belongs to a later write. call() takes its id under mu alone and may reach
// writeMu first (round 14, R14-1): its answers do not count.
func (r *Runner) dropUnreadKeptClears(answered string) {
	r.mu.Lock()
	var unread []string
	for _, id := range r.keptCmds {
		if slices.Contains(r.clearCmds, id) && r.writtenBefore(id, answered) {
			unread = append(unread, id)
		}
	}
	if len(unread) == 0 {
		r.mu.Unlock()
		return
	}
	var taken []queuedItem
	for _, id := range unread {
		r.forgetKeptLocked(id)
		r.clearCmds = slices.DeleteFunc(r.clearCmds, func(c string) bool { return c == id })
	}
	if len(r.clearCmds) == 0 {
		taken, r.limbo = r.limbo, nil
	}
	r.mu.Unlock()
	r.logf("kept clear never read", "cmds", strings.Join(unread, ","), "taken", len(taken))
	r.takeItems(taken)
	r.mu.Lock()
	r.pruneUserCancelledLocked()
	r.mu.Unlock()
}

// writtenBefore reports whether command id a was written before command id b.
// Ids are a prefix and a sequence number; an attached runner has a new prefix,
// so a command with an older prefix was written before one with the current one.
// The caller holds r.mu.
func (r *Runner) writtenBefore(a, b string) bool {
	pa, na, okA := splitCmdID(a)
	pb, nb, okB := splitCmdID(b)
	if !okA || !okB {
		return false
	}
	if pa == pb {
		return na < nb
	}
	return pb == r.cmdPrefix
}

// splitCmdID splits a command id into its prefix and sequence number.
func splitCmdID(id string) (string, int, bool) {
	i := len(id)
	for i > 0 && id[i-1] >= '0' && id[i-1] <= '9' {
		i--
	}
	if i == len(id) {
		return "", 0, false
	}
	n, err := strconv.Atoi(id[i:])
	return id[:i], n, err == nil
}

// emitIdle says the runner became idle without a TurnEnded (SessionMetaEvent).
func (r *Runner) emitIdle() {
	idle := true
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionMetaEvent{EventMeta: m, Idle: &idle}
	})
}

// answerHeldLocked reports whether Pi's answer to command id is among the held
// lines (it is applied once the settling turn is released). The caller holds
// r.mu.
func (r *Runner) answerHeldLocked(id string) bool {
	for _, line := range r.held {
		var head struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if json.Unmarshal(line, &head) == nil && head.Type == "response" && head.ID == id {
			return true
		}
	}
	return false
}

// waitingClear reports a pending clear that is not a settle clear (the user's
// Interrupt). The caller holds r.mu.
func (r *Runner) waitingClear() bool {
	for _, id := range r.clearCmds {
		if !slices.Contains(r.settleClears, id) {
			return true
		}
	}
	return false
}

// discardUnresolvedSteers settles, once Pi has exited, every steer of the
// user's still waiting in its queue or parked behind a clear: it was neither
// injected nor cleared, and the next process does not have it. One the user
// cancelled (Interrupt, see userCancelled) ends cancelled; any other goes back
// to RuntimeEnv (QueueDiscarded). The pending clears die with the process. The
// caller holds frameMu.
func (r *Runner) discardUnresolvedSteers() {
	r.mu.Lock()
	type outcome struct {
		item  queuedItem
		state runtime.QueueState
	}
	var gone []outcome
	for _, list := range [][]queuedItem{r.queue, r.limbo} {
		for _, item := range list {
			if item.When == runtime.WhenSteer && item.Bound && item.ClientMsgID != "" && !item.Handed {
				state := runtime.QueueDiscarded
				if r.userCancelledLocked(item) {
					state = runtime.QueueCancelled
				}
				gone = append(gone, outcome{item, state})
			}
		}
	}
	r.queue, r.limbo = nil, nil
	r.clearCmds, r.settleClears, r.clearMeta, r.userCancelled = nil, nil, map[string]clearMeta{}, nil
	r.mu.Unlock()
	for _, o := range gone {
		r.emitQueueEvent(o.item, o.state)
	}
}

// pruneUserCancelledLocked keeps userCancelled to steers still unsettled: queued,
// parked, or written and not answered yet. The caller holds r.mu.
func (r *Runner) pruneUserCancelledLocked() {
	r.userCancelled = slices.DeleteFunc(r.userCancelled, func(cid string) bool {
		in := func(q queuedItem) bool { return q.ClientMsgID == cid }
		waiting := slices.ContainsFunc(r.pending, func(p pendingPrompt) bool { return p.ClientMsgID == cid })
		return !slices.ContainsFunc(r.queue, in) && !slices.ContainsFunc(r.limbo, in) && !waiting
	})
}

// userCancelledLocked reports whether the user's Interrupt cancelled this steer.
// The caller holds r.mu.
func (r *Runner) userCancelledLocked(item queuedItem) bool {
	return item.ClientMsgID != "" && slices.Contains(r.userCancelled, item.ClientMsgID)
}

// noteUserCancelLocked records what the user's Interrupt cancels: every steer of
// theirs queued, parked behind a clear, or written and not answered yet, at
// this moment (one sent later is not). It returns the client ids it added.
// The caller holds r.mu.
func (r *Runner) noteUserCancelLocked() []string {
	var added []string
	add := func(cid string) {
		if cid != "" && !slices.Contains(r.userCancelled, cid) {
			r.userCancelled = append(r.userCancelled, cid)
			added = append(added, cid)
		}
	}
	for _, list := range [][]queuedItem{r.queue, r.limbo} {
		for _, item := range list {
			if item.When == runtime.WhenSteer && item.Bound && !item.Handed {
				add(item.ClientMsgID)
			}
		}
	}
	for _, p := range r.pending {
		// A bound command's item is in the queue or parked (above).
		if p.When == runtime.WhenSteer && p.State == cmdWaiting {
			add(p.ClientMsgID)
		}
	}
	return added
}

// rebuildUserCancelled completes userCancelled from what older checkpoints
// recorded: item ids (070e0a7), a settle clear marked cancelled (its items) and
// a settling turn the user interrupted (its leftovers), both afcc84e. Called on
// Attach.
func (r *Runner) rebuildUserCancelled(st adapterState) {
	byID := func(id string) string {
		for _, list := range [][]queuedItem{r.queue, r.limbo} {
			for _, item := range list {
				if item.ID == id {
					return item.ClientMsgID
				}
			}
		}
		return ""
	}
	r.userCancelled = nil
	add := func(cid string) {
		if cid != "" && !slices.Contains(r.userCancelled, cid) {
			r.userCancelled = append(r.userCancelled, cid)
		}
	}
	for _, id := range st.UserCancelledIDs {
		if cid := byID(id); cid != "" {
			add(cid) // an item id, as 070e0a7 wrote
		} else {
			add(id)
		}
	}
	for _, meta := range r.clearMeta {
		if meta.Cancelled {
			for _, id := range meta.Items {
				add(byID(id))
			}
		}
	}
	if s := r.settling; s != nil && s.UserCancelled {
		for _, left := range s.Leftover {
			add(left.ClientMsgID)
		}
	}
	r.pruneUserCancelledLocked()
}

// lookupAnchorLocked writes the get_entries command for the settling turn. The
// caller holds frameMu. The write happens off the read loop: its answer is read
// by the read loop.
func (r *Runner) lookupAnchorLocked() {
	r.mu.Lock()
	s := r.settling
	if s == nil || r.closed {
		r.mu.Unlock()
		return
	}
	var clear []byte
	clearCmd := ""
	if s.clearDue {
		// The clear goes first, so Pi answers it before the lookup and before any
		// prompt RuntimeEnv writes once the turn has ended.
		s.clearDue = false
		r.nextCmdID++
		clearID := r.cmdIDLocked(r.nextCmdID)
		if payload, err := command(clearID, cmdClearQueue, nil); err == nil {
			s.Clears = append(s.Clears, clearID)
			clear = payload
			clearCmd = clearID
		}
	}
	r.nextCmdID++
	id := r.cmdIDLocked(r.nextCmdID)
	s.Cmd = id
	args := map[string]any{}
	if r.cursorOK && r.cursor != "" && !s.Full {
		args["since"] = r.cursor
	}
	if !r.cursorOK {
		s.Full = true
	}
	done := make(chan struct{})
	s.done = done
	r.mu.Unlock()
	payload, err := command(id, cmdGetEntries, args)
	if err != nil {
		r.releaseSettling("", "", false)
		return
	}
	go r.writeLookup(id, clearCmd, clear, payload, done)
}

// writeLookup writes one lookup and gives it up after anchorTimeout, ending the
// turn without an anchor if it is still the lookup in flight.
func (r *Runner) writeLookup(id, clearCmd string, clear, payload []byte, done chan struct{}) {
	r.mu.Lock()
	wait := r.anchorWait
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	// A failed write is usually the holder detaching (a daemon restart): the turn
	// then stays unsettled in the checkpoint and the attached runner asks again.
	// So a failure, like a missing answer, only ends the turn without an anchor
	// once anchorTimeout passed while this runner kept reading. Each command is
	// its own Write (one whole message per Write).
	r.writeMu.Lock()
	// A clear never written (the wait for writeMu used up the time) or refused by
	// the holder did not reach Pi: it still has the steers, so they must not be
	// handed back on this clear's account. Anything else may have landed.
	if clear != nil && (ctx.Err() != nil || writeRefused(r.tr.Write(ctx, clear))) {
		r.mu.Lock()
		if s := r.settling; s != nil {
			s.Clears = slices.DeleteFunc(s.Clears, func(c string) bool { return c == clearCmd })
		}
		r.mu.Unlock()
	}
	_ = r.tr.Write(ctx, payload)
	r.writeMu.Unlock()
	select {
	case <-done:
		return
	case <-r.readDone:
		return
	case <-ctx.Done():
	}
	r.frameMu.Lock()
	r.mu.Lock()
	live := r.settling != nil && r.settling.Cmd == id && !r.closed
	r.mu.Unlock()
	if live {
		r.releaseSettling("", "", false)
		r.emitCheckpoint()
	}
	r.frameMu.Unlock()
}

// holdLine applies the lookup's answer or holds a line back while a turn waits
// for its anchor. It reports whether the line was taken care of. The caller holds
// frameMu.
func (r *Runner) holdLine(line []byte) bool {
	r.mu.Lock()
	s := r.settling
	if s == nil {
		r.mu.Unlock()
		return false
	}
	cmd := s.Cmd
	r.mu.Unlock()
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(line, &head) == nil && head.Type == "response" && head.ID != "" && head.ID == cmd {
		var resp responseMsg
		if err := json.Unmarshal(line, &resp); err == nil {
			r.anchorAnswered(resp)
			return true
		}
	}
	r.mu.Lock()
	r.held = append(r.held, append([]byte(nil), line...))
	r.mu.Unlock()
	return true
}

// anchorAnswered applies the get_entries answer. The caller holds frameMu.
func (r *Runner) anchorAnswered(resp responseMsg) {
	r.mu.Lock()
	s := r.settling
	if s == nil {
		r.mu.Unlock()
		return
	}
	full := s.Full
	since := r.cursor
	k := s.Turn.UserCount
	m := heldMessages(r.held)
	r.mu.Unlock()
	if !resp.Success {
		switch {
		case strings.HasPrefix(resp.Error, "Entry not found") && !full:
			// Pi no longer has the cursor entry: read the whole session instead.
			r.mu.Lock()
			s.Full = true
			r.mu.Unlock()
			r.lookupAnchorLocked()
			return
		case strings.HasPrefix(resp.Error, "Unknown command"):
			// An older Pi: no anchors at all, and no more lookups.
			r.mu.Lock()
			r.noEntries = true
			r.mu.Unlock()
		}
		r.releaseSettling("", "", false)
		return
	}
	var data struct {
		Entries []sessionEntry `json:"entries"`
		LeafID  string         `json:"leafId"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		r.releaseSettling("", "", false)
		return
	}
	anchor, next, ok := anchorFrom(data.Entries, data.LeafID, since, full, k, m)
	r.releaseSettling(anchor, next, ok)
}

// heldMessages counts the session entries the held lines report: every message
// Pi persisted (message_end of a user, assistant, tool result, custom or system
// message) and every message entry it announced with entry_appended. Pi writes a
// bash execution's entry with no event at all, so anchorFrom leaves those out of
// its count too.
func heldMessages(held [][]byte) int {
	n := 0
	for _, line := range held {
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				Role string `json:"role"`
			} `json:"message"`
			Entry struct {
				Type string `json:"type"`
			} `json:"entry"`
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		switch rec.Type {
		case evtMessageEnd:
			switch rec.Message.Role {
			case "user", "assistant", "toolResult", "custom", "system":
				n++
			}
		case evtEntryAppended:
			if rec.Entry.Type == "message" || rec.Entry.Type == "custom_message" {
				n++
			}
		}
	}
	return n
}

// writeRefused reports whether a failed Write is known not to have reached the
// agent: the holder refused it (its input queue was full, or the agent's stdin is
// closed), or the holder client never sent it (holderclient.ErrNotSent: its
// reader had stopped, or ctx ended first). Any other error (a context ending
// while the holder had the input, a broken socket write, an answer that never
// came) leaves it unknown, and an unknown Write counts as possibly delivered.
func writeRefused(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, holderclient.ErrNotSent) {
		return true
	}
	var refused *holderclient.WriteError
	return errors.As(err, &refused) &&
		(refused.Kind == protocol.ErrorInputQueueOverflow || refused.Kind == protocol.ErrorStdinClosed)
}

// writeMaybeDelivered reports whether a failed Write may have reached the agent
// all the same: the holder had the input when the caller's ctx ended, or its
// answer was lost behind output (holderclient.ErrAnswerBehindOutput). A command
// written so keeps its registration, since Pi may answer it. Every other failure
// is treated as not delivered: the runner must not stay busy on a write that
// failed (runtime.Runner.Send), and only these two are known to have left the
// holder client.
func writeMaybeDelivered(err error) bool {
	if err == nil || writeRefused(err) {
		return false
	}
	return errors.Is(err, holderclient.ErrAnswerBehindOutput) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// heldRunStarted reports whether a held line starts a run.
func heldRunStarted(held [][]byte) bool {
	for _, line := range held {
		var head struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &head) == nil && head.Type == evtAgentStart {
			return true
		}
	}
	return false
}

// releaseSettling ends the settling turn with anchor, moves the cursor, reports
// the queue items Pi took meanwhile and then processes the held lines in order
// (one of them may start the next wait). The caller holds frameMu.
func (r *Runner) releaseSettling(anchor, cursor string, cursorOK bool) {
	r.mu.Lock()
	s := r.settling
	if s == nil {
		r.mu.Unlock()
		return
	}
	r.settling = nil
	r.ckOK = false // the held lines are processed below
	r.cursor, r.cursorOK = cursor, cursorOK
	if anchor != "" && cursorOK && cursor != "" {
		// The next cursor is this turn's last entry: everything after it belongs to
		// what came next.
		r.noteTurnEndLocked(anchor, cursor)
	}
	held := r.held
	r.held = nil
	if s.done != nil {
		close(s.done)
	}
	r.mu.Unlock()
	r.discardLeftovers(s, held)
	r.emitTurnEnded(s.Turn, s.Status, s.Err, anchor)
	r.takeItems(s.Takes)
	for _, line := range held {
		r.handleLine(line)
	}
}

// maxTurnEnds bounds the turn ends kept for Fork; older turns fall back to the
// boundaries read off the file.
const maxTurnEnds = 200

// turnBound is the last session entry of the turn anchored at Anchor.
type turnBound struct {
	Anchor string `json:"anchor"`
	Last   string `json:"last"`
}

// noteTurnEndLocked records where the turn anchored at anchor ended. The caller
// holds r.mu.
func (r *Runner) noteTurnEndLocked(anchor, last string) {
	r.turnEnds = slices.DeleteFunc(r.turnEnds, func(e turnBound) bool { return e.Anchor == anchor })
	r.turnEnds = append(r.turnEnds, turnBound{Anchor: anchor, Last: last})
	if n := len(r.turnEnds) - maxTurnEnds; n > 0 {
		r.turnEnds = append([]turnBound(nil), r.turnEnds[n:]...)
	}
}

// turnEndOf returns the recorded last entry of the turn anchored at anchor.
func (r *Runner) turnEndOf(anchor string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.turnEnds) - 1; i >= 0; i-- {
		if r.turnEnds[i].Anchor == anchor {
			return r.turnEnds[i].Last, true
		}
	}
	return "", false
}

// anchorFrom finds a settled turn's anchor in a get_entries answer and the cursor
// for the next turn. entries are Pi's entries after since (all of them when full),
// leaf is Pi's leaf, k is how many user messages the turn reported and m how many
// message entries Pi wrote after it (their events are still held). ok is false
// when the next cursor is unknown.
func anchorFrom(entries []sessionEntry, leaf, since string, full bool, k, m int) (anchor, next string, ok bool) {
	byID := make(map[string]sessionEntry, len(entries))
	for _, e := range entries {
		if e.ID != "" {
			byID[e.ID] = e
		}
	}
	var chain []sessionEntry
	reached := false
	id := leaf
	for id != "" && len(chain) <= len(entries) {
		if !full && id == since {
			reached = true
			break
		}
		e, found := byID[id]
		if !found {
			break
		}
		chain = append(chain, e)
		id = e.ParentID
	}
	if full || (id == "" && since == "") {
		// The whole session was read (or the cursor is the session's start): the
		// walk covers the turn whatever it ends on.
		reached = true
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	// What came after the turn: the last m message entries. Whatever decides the
	// anchor, the next cursor stops before them, or the next turn walks from its
	// own leaf and misses its first entries. Only entries Pi reports count, as in
	// heldMessages: a bash execution's entry is written without any event.
	end := len(chain)
	var msgs []int
	for i, e := range chain {
		if (e.Type == "message" && !isEntryRole(e, "bashExecution")) || e.Type == "custom_message" {
			msgs = append(msgs, i)
		}
	}
	fits := m <= len(msgs)
	if m > 0 && fits {
		end = msgs[len(msgs)-m]
	}
	if !reached {
		// The leaf does not descend from the cursor: something moved Pi to another
		// branch meanwhile. No anchor can be told apart; start over from the leaf,
		// short of what came next. When that cannot be told either, the cursor is
		// unknown and the next lookup reads the whole session.
		switch {
		case m == 0:
			return "", leaf, true
		case fits && end > 0:
			return "", chain[end-1].ID, true
		default:
			return "", "", false
		}
	}
	var users []int
	for i, e := range chain[:end] {
		if isUserEntry(e) {
			users = append(users, i)
		}
	}
	if full {
		// Without a cursor the turn's own user messages are the last k before what
		// came after it. The walk starts at the session's first entry, so when
		// everything on it came after the turn the cursor is the session's start.
		next = leaf
		if end < len(chain) {
			next = ""
			if end > 0 {
				next = chain[end-1].ID
			}
		}
		if k == 0 || len(users) < k {
			return "", next, true
		}
		return chain[users[len(users)-k]].ID, next, true
	}
	if !fits && len(users) > k {
		end = users[k]
	}
	next = leaf
	if end < len(chain) {
		next = since
		if end > 0 {
			next = chain[end-1].ID
		}
	}
	if k > 0 {
		if len(users) > 0 && users[0] < end {
			anchor = chain[users[0]].ID
		}
		return anchor, next, true
	}
	// A turn an extension opened without a user message: its first entry, the
	// extension's message if there is one.
	for _, e := range chain[:end] {
		if e.Type == "custom_message" {
			return e.ID, next, true
		}
	}
	for _, e := range chain[:end] {
		if e.Type == "message" && !isEntryRole(e, "bashExecution") {
			return e.ID, next, true
		}
	}
	return "", next, true
}

// isUserEntry reports whether e is a user message entry.
func isUserEntry(e sessionEntry) bool { return isEntryRole(e, "user") }

// isEntryRole reports whether e is a message entry with the given role.
func isEntryRole(e sessionEntry, role string) bool {
	if e.Type != "message" || len(e.Message) == 0 {
		return false
	}
	var msg struct {
		Role string `json:"role"`
	}
	return json.Unmarshal(e.Message, &msg) == nil && msg.Role == role
}

// clipSettling copies a settling turn for a checkpoint, dropping long texts.
func clipSettling(s *settlingTurn) *settlingTurn {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Takes = clipItems(s.Takes)
	cp.Leftover = clipItems(s.Leftover)
	cp.Clears = append([]string(nil), s.Clears...)
	return &cp
}
