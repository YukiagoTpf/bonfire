package acp

import (
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// pendingInterjectSend is a Grok steer (_x.ai/interject) Bonfire wrote.
//
// What Grok does with a steer (recorded with grok 1.0.77, testdata/grok/25, 28-35):
//   - it answers the interject ({"status":"queued"}) and echoes the text as
//     _x.ai/session/interjection right after, as it accepts the steer;
//   - the model reads it at its next call in the running turn (25, 29);
//   - accepted too late for that (in the stop-hook window, 28; after the turn
//     ended, 30; before the prompt started, 33), Grok runs it as a turn of its
//     own, promptId "interject-fallback-<id>", next: before a pending wake (32)
//     and before a queued prompt (33). Fallback turns are never listed in the
//     queue entries; several run one after another;
//   - cancelling a turn drops a steer the model has not read in it (31); a
//     cancel does not drop fallback turns still to run (34), it only ends the one
//     running, even when it has just started (35).
//
// Every steer therefore ends exactly once:
//   - taken: MessageEvent Interjection with its ClientMsgID, emitted when agent
//     output follows its acceptance in the running turn (the model read it);
//   - run as its own turn: claimed by its fallback turn as soon as that is seen
//     running (claimSteerFallbackLocked, by its text). The turn's TurnStarted is
//     its outcome: Trigger user, AgentInitiated, its ClientMsgID and text,
//     preceded by QueueStarted and closed by QueueCompleted when that turn ends,
//     the way the Claude adapter reports a late steer. If its output arrived
//     before the queue text, report the steer when that text arrives (see
//     settleLateSteerFallbackLocked). Until then it waits
//     (AwaitingFallback once its turn ended, on its own or failed, or accepted
//     while no turn ran), and Send(WhenNowIfIdle) answers ErrTurnBusy: a prompt
//     sent meanwhile would run after the fallback and could not be told from it.
//     After a failed turn (unverified: not recorded) the fallback or the settle timer
//     decides, so a fallback Grok still runs is not a second delivery;
//   - refused: the interject failed (QueueRefused, handed back);
//   - cancelled: the user interrupted the turn the steer was written in before
//     the model read it, or before Grok answered (QueueCancelled, not handed back);
//   - discarded (handed back): the process exited first (also with its fallback
//     claimed but its turn not yet open here); or no answer or fallback came
//     within two turns started after it was written (a fallback seen queued holds
//     that count), or within steerSettleTimeout with no turn running (also after
//     Attach: the timer is armed again there).
//
// An entry whose outcome was reported stays as a tombstone (Closed) until its
// answer and echo have come, so a late answer or echo is absorbed, not reported
// again. Tombstones are dropped after closedSteerTurnEnds more turn ends.
type pendingInterjectSend struct {
	RPCID       int64  `json:"rpc_id"`
	ClientMsgID string `json:"client_msg_id"`
	Text        string `json:"text,omitempty"`
	Accepted    bool   `json:"accepted,omitempty"` // answered without an error, or echoed
	Answered    bool   `json:"answered,omitempty"` // the interject's answer came
	Echoed      bool   `json:"echoed,omitempty"`
	Closed      bool   `json:"closed,omitempty"`    // the outcome was reported
	TurnEnds    int    `json:"turn_ends,omitempty"` // counted turn ends (see steersAtTurnEndLocked)
	// AwaitingFallback: accepted, not read in its turn; Grok runs it as a turn of
	// its own next (see above).
	AwaitingFallback bool `json:"awaiting_fallback,omitempty"`
	// WrittenTurn is the turn running when the steer was written; its end does
	// not count in TurnEnds.
	WrittenTurn string `json:"written_turn,omitempty"`
	// FallbackQueued: Grok lists its fallback in the queue entries; other turns'
	// ends do not count while it waits there.
	FallbackQueued bool `json:"fallback_queued,omitempty"`
}

const (
	// unansweredSteerTurnEnds: a steer Grok has not answered by its second turn
	// end is handed back.
	unansweredSteerTurnEnds = 2
	// closedSteerTurnEnds: how long a tombstone waits for a late answer or echo.
	closedSteerTurnEnds = 4
	// maxSteerEntries bounds pendingInterjects; the oldest tombstones go first.
	maxSteerEntries = 64
)

// steerHandback is the QueueEvent for a steer the agent did not take.
// QueueDiscarded and QueueRefused go back to the head of RuntimeEnv's queue;
// QueueCancelled (the user's own cancel) does not.
func steerHandback(s pendingInterjectSend, state runtime.QueueState, reason string) runtime.QueueEvent {
	return runtime.QueueEvent{
		MessageID:   s.ClientMsgID,
		ClientMsgID: s.ClientMsgID,
		When:        runtime.WhenSteer,
		State:       state,
		Text:        s.Text,
		Reason:      reason,
	}
}

// steerTaken is the event that reports a steer reached the model.
func steerTaken(s pendingInterjectSend) runtime.MessageEvent {
	return runtime.MessageEvent{
		Role:         runtime.RoleUser,
		Text:         s.Text,
		ClientMsgID:  s.ClientMsgID,
		Interjection: true,
	}
}

// withEventMeta stamps a steer outcome built without metadata.
func withEventMeta(ev runtime.Event, m runtime.EventMeta) runtime.Event {
	switch e := ev.(type) {
	case runtime.MessageEvent:
		e.EventMeta = m
		return e
	case runtime.QueueEvent:
		e.EventMeta = m
		return e
	}
	return ev
}

// closeSteerLocked reports steer i's outcome and keeps it as a tombstone while
// its answer or echo may still come (r.mu held).
func (r *acpRunner) closeSteerLocked(i int, ev runtime.Event, out *[]runtime.Event) {
	s := &r.pendingInterjects[i]
	s.Closed = true
	s.TurnEnds = 0
	*out = append(*out, ev)
}

// pruneSteersLocked drops tombstones that need nothing more, then the oldest
// ones past maxSteerEntries (r.mu held).
func (r *acpRunner) pruneSteersLocked() {
	r.pendingInterjects = slices.DeleteFunc(r.pendingInterjects, func(s pendingInterjectSend) bool {
		if !s.Closed {
			return false
		}
		return (s.Answered && s.Echoed) || s.TurnEnds >= closedSteerTurnEnds
	})
	for len(r.pendingInterjects) > maxSteerEntries {
		i := slices.IndexFunc(r.pendingInterjects, func(s pendingInterjectSend) bool { return s.Closed })
		if i < 0 {
			break
		}
		r.pendingInterjects = slices.Delete(r.pendingInterjects, i, i+1)
	}
}

// steerAnsweredLocked handles the answer to the interject with rpcID (r.mu held).
// errMsg is non-nil for an error answer.
func (r *acpRunner) steerAnsweredLocked(rpcID int64, errMsg *string) []runtime.Event {
	var out []runtime.Event
	i := slices.IndexFunc(r.pendingInterjects, func(s pendingInterjectSend) bool { return s.RPCID == rpcID })
	if i < 0 {
		return nil
	}
	s := &r.pendingInterjects[i]
	s.Answered = true
	switch {
	case s.Closed:
		// Outcome already reported; the answer only completes the tombstone.
	case errMsg != nil:
		r.closeSteerLocked(i, steerHandback(*s, runtime.QueueRefused, *errMsg), &out)
		r.pendingInterjects[i].Echoed = true // no echo follows a refusal
	default:
		s.Accepted = true
		if !r.inTurn {
			// Accepted with no turn running: Grok runs it as a turn of its own.
			s.AwaitingFallback = true
		}
	}
	r.pruneSteersLocked()
	if !r.inTurn {
		r.armSteerTimerLocked(false)
	}
	return out
}

// steerEchoedLocked handles an interjection echo with text (r.mu held). It
// returns the outcome events and whether a steer owns the echo.
//
// The echo goes to the steer written with exactly this text (one just answered
// first), else to the oldest one just answered, else to the oldest one waiting.
func (r *acpRunner) steerEchoedLocked(text string) ([]runtime.Event, bool) {
	pick := func(match func(pendingInterjectSend) bool) int {
		for _, answered := range []bool{true, false} {
			for i, s := range r.pendingInterjects {
				if !s.Echoed && (s.Answered && s.Accepted) == answered && match(s) {
					return i
				}
			}
		}
		return -1
	}
	i := pick(func(s pendingInterjectSend) bool { return s.Text == text })
	if i < 0 {
		i = pick(func(pendingInterjectSend) bool { return true })
	}
	if i < 0 {
		return nil, false
	}
	var out []runtime.Event
	s := &r.pendingInterjects[i]
	s.Echoed = true
	if !s.Closed {
		s.Accepted = true
		if !r.inTurn {
			s.AwaitingFallback = true
		}
	}
	r.pruneSteersLocked()
	return out, true
}

// steersReadLocked reports the accepted steers taken once the agent produces
// output in the running turn: the model has been called since it accepted them
// (r.mu held).
func (r *acpRunner) steersReadLocked() []runtime.Event {
	var out []runtime.Event
	for i, s := range r.pendingInterjects {
		if s.Accepted && !s.Closed && !s.AwaitingFallback {
			r.closeSteerLocked(i, steerTaken(s), &out)
		}
	}
	if out != nil {
		r.pruneSteersLocked()
	}
	return out
}

// steersAtTurnEndLocked settles steers when turn endedTurnID ends with status
// (r.mu held). fallbackTurn is true for Grok's fallback turn of a steer.
//
// A turn end counts against a steer (TurnEnds) only for a turn started after it
// was written, and not while its fallback is listed in Grok's queue; a fallback
// turn's end does not count against steers waiting for theirs (Grok runs them one
// after another).
func (r *acpRunner) steersAtTurnEndLocked(status runtime.TurnStatus, endedTurnID string, fallbackTurn bool) []runtime.Event {
	var out []runtime.Event
	cancelled := status == runtime.TurnCancelled || status == runtime.TurnInterrupted
	for i := range r.pendingInterjects {
		s := &r.pendingInterjects[i]
		if s.Closed {
			s.TurnEnds++
			continue
		}
		inThisTurn := s.WrittenTurn == endedTurnID
		if !inThisTurn && !s.FallbackQueued && !(s.AwaitingFallback && fallbackTurn) {
			s.TurnEnds++
		}
		switch {
		case s.AwaitingFallback:
			// Its fallback is still to run; a cancel does not drop it (34).
			if s.TurnEnds >= unansweredSteerTurnEnds {
				r.closeSteerLocked(i, steerHandback(*s, runtime.QueueDiscarded, "the agent ran no turn for the steer"), &out)
			}
		case cancelled && (inThisTurn || s.Accepted):
			reason := "the turn was cancelled before the agent read the steer"
			if !s.Answered {
				reason = "the turn was cancelled before the agent answered the steer"
			}
			r.closeSteerLocked(i, steerHandback(*s, runtime.QueueCancelled, reason), &out)
		case s.Accepted:
			// Not read in the turn: Grok runs it as a turn of its own next. After a
			// failed turn too (unverified, not recorded): handing it back at once would
			// deliver it twice if Grok still runs it, so the fallback or the settle
			// timer decides.
			s.AwaitingFallback = true
		case s.TurnEnds >= unansweredSteerTurnEnds:
			r.closeSteerLocked(i, steerHandback(*s, runtime.QueueDiscarded, "the agent never answered the steer"), &out)
		}
	}
	r.pruneSteersLocked()
	r.armSteerTimerLocked(true)
	return out
}

// isGrokSteerFallback reports the promptId of the turn Grok runs for a steer it
// accepted too late for its turn.
func isGrokSteerFallback(promptID string) bool {
	return len(promptID) > len(grokSteerFallbackPrefix) && promptID[:len(grokSteerFallbackPrefix)] == grokSteerFallbackPrefix
}

// claimSteerFallbackLocked gives Grok's fallback turn (next, an
// interject-fallback- prompt, as soon as it is seen running) its steer: the
// oldest accepted open steer whose text matches (Grok may cut a long text). The
// steer's outcome is this turn: next gets Trigger user, its ClientMsgID and text,
// and the steer is closed now, even if the turn opens later (deferred behind the
// turn still settling here). With none matching (the steer was handed back or
// cancelled already, or is unknown) next stays an agent turn with no ClientMsgID,
// and false is returned (r.mu held).
func (r *acpRunner) claimSteerFallbackLocked(next *pendingNextTurn) bool {
	next.Trigger = runtime.TriggerContinuation
	next.ClientMsgID = ""
	s, ok := r.takeSteerFallbackLocked(next.Text, r.rpcIDSeq)
	if !ok {
		return false
	}
	next.Trigger = runtime.TriggerUser
	next.ClientMsgID = s.ClientMsgID
	next.Text = s.Text
	return true
}

// settleLateSteerFallbackLocked handles queue text for a fallback already opened
// from its output. Its TurnStarted has already been emitted. Attach may restore
// the observation even after the turn ended (r.mu held).
func (r *acpRunner) settleLateSteerFallbackLocked(promptID, text string) (string, runtime.Event) {
	maxRPCID, seen := r.unclaimedSteerFallbacks[promptID]
	if !seen {
		return "", nil
	}
	s, ok := r.takeSteerFallbackLocked(text, maxRPCID)
	if !ok {
		return "", nil
	}
	delete(r.unclaimedSteerFallbacks, promptID)
	if r.inTurn && r.activeNativePromptID == promptID {
		return r.activeTurnID, steerTaken(s)
	}
	return "", steerHandback(s, runtime.QueueCompleted, "")
}

func (r *acpRunner) takeSteerFallbackLocked(text string, maxRPCID int64) (pendingInterjectSend, bool) {
	i := r.openSteerByTextLocked(text, maxRPCID)
	if i < 0 {
		return pendingInterjectSend{}, false
	}
	s := r.pendingInterjects[i]
	r.pendingInterjects[i].Closed, r.pendingInterjects[i].TurnEnds = true, 0
	r.pruneSteersLocked()
	return s, true
}

// markSteerFallbackQueuedLocked notes a fallback listed in Grok's queue entries
// for the open steer with its text (r.mu held).
func (r *acpRunner) markSteerFallbackQueuedLocked(text string) {
	if i := r.openSteerByTextLocked(text, r.rpcIDSeq); i >= 0 {
		r.pendingInterjects[i].FallbackQueued = true
	}
}

// openSteerByTextLocked finds the oldest accepted open steer Grok's fallback text
// stands for: the same text, else one it is a prefix of (Grok may cut a long text,
// with or without an ellipsis). There is no other fallback: a fallback for a steer
// already ended must not take another one's place (r.mu held).
func (r *acpRunner) openSteerByTextLocked(text string, maxRPCID int64) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return -1
	}
	open := func(s pendingInterjectSend) bool { return s.Accepted && !s.Closed && s.RPCID <= maxRPCID }
	if i := slices.IndexFunc(r.pendingInterjects, func(s pendingInterjectSend) bool {
		return open(s) && matchesRunningPromptText(s.Text, text)
	}); i >= 0 {
		return i
	}
	cut := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(text, "..."), "…"))
	if cut == "" {
		return -1
	}
	return slices.IndexFunc(r.pendingInterjects, func(s pendingInterjectSend) bool {
		return open(s) && strings.HasPrefix(strings.TrimSpace(s.Text), cut)
	})
}

// hasOpenSteersLocked reports steers whose outcome is still open (r.mu held).
func (r *acpRunner) hasOpenSteersLocked() bool {
	return slices.ContainsFunc(r.pendingInterjects, func(s pendingInterjectSend) bool { return !s.Closed })
}

// takeActiveSteerLocked ends the steer the ending fallback turn ran: QueueCompleted,
// as the Claude adapter closes a started steer (r.mu held).
func (r *acpRunner) takeActiveSteerLocked() []runtime.Event {
	s := r.activeSteer
	if s == nil {
		return nil
	}
	r.activeSteer = nil
	return []runtime.Event{steerHandback(*s, runtime.QueueCompleted, "")}
}

// emitSteerStartedLocked emits QueueStarted for a steer whose fallback turn is
// about to start, right before its TurnStarted, as the Claude adapter does for a
// late steer (caller holds r.emitMu). clientMsgID "" (no steer claimed) emits
// nothing.
func (r *acpRunner) emitSteerStartedLocked(clientMsgID, text string) {
	if clientMsgID == "" || r.eventsClosed {
		return
	}
	ev := runtime.QueueEvent{
		EventMeta:   runtime.EventMeta{Seq: r.eventSeq.Add(1), At: r.host.Now()},
		MessageID:   clientMsgID,
		ClientMsgID: clientMsgID,
		When:        runtime.WhenSteer,
		State:       runtime.QueueStarted,
		Text:        text,
	}
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

// emitUnclaimedFallbackLocked logs a fallback turn no open steer claimed, as a
// hidden RawEvent in that turn (caller holds r.emitMu).
func (r *acpRunner) emitUnclaimedFallbackLocked(turnID string, next *pendingNextTurn) {
	if r.eventsClosed {
		return
	}
	ev := runtime.NewRawEvent(runtime.EventMeta{Seq: r.eventSeq.Add(1), At: r.host.Now(), TurnID: turnID},
		"acp:steer_fallback_unclaimed", "Grok ran a steer fallback turn with no open steer for it; run as an agent turn", nil)
	ev.Visible = false
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

// steersAtExitLocked hands back every steer whose outcome is still open: the
// process that had them is gone (r.mu held).
func (r *acpRunner) steersAtExitLocked() []runtime.Event {
	var out []runtime.Event
	for _, s := range r.pendingInterjects {
		if !s.Closed {
			out = append(out, steerHandback(s, runtime.QueueDiscarded, "the agent exited before it read the steer"))
		}
	}
	r.pendingInterjects = nil
	return out
}

// emitSteerOutcomes emits outcome events in the active turn (no locks held).
func (r *acpRunner) emitSteerOutcomes(evs []runtime.Event) {
	for _, ev := range evs {
		r.emit(func(m runtime.EventMeta) runtime.Event { return withEventMeta(ev, m) })
	}
}

// noteSteersRead reports accepted steers taken when the running turn produces
// agent output (called before that output is emitted).
func (r *acpRunner) noteSteersRead() {
	r.mu.Lock()
	if len(r.pendingInterjects) == 0 {
		r.mu.Unlock()
		return
	}
	out := r.steersReadLocked()
	r.mu.Unlock()
	r.emitSteerOutcomes(out)
}

// steerSettleTimeout bounds how long a steer may stay open with no turn running
// (waiting for Grok's answer or fallback turn), since Send(WhenNowIfIdle) is busy
// meanwhile, counted from the last turn end (or from the answer). Grok answers
// within milliseconds and starts a fallback within about 100 ms of the turn
// before it in every recording. A variable so tests can shorten it.
var steerSettleTimeout atomic.Int64

func init() { steerSettleTimeout.Store(int64(20 * time.Second)) }

// armSteerTimerLocked arms the settle timer when steers are open; restart
// re-arms a running one, so a turn end restarts the count (r.mu held). A timer
// stopped too late to cancel finds its generation stale and does nothing.
func (r *acpRunner) armSteerTimerLocked(restart bool) {
	if restart && r.steerTimer != nil {
		r.steerTimer.Stop()
		r.steerTimer = nil
	}
	if r.steerTimer != nil || r.closed || !r.hasOpenSteersLocked() {
		return
	}
	r.steerTimerGen++
	gen := r.steerTimerGen
	r.steerTimer = time.AfterFunc(time.Duration(steerSettleTimeout.Load()), func() { r.onSteerTimeout(gen) })
}

// onSteerTimeout hands back steers still open with no turn running when the
// settle timer of generation gen fires; with a turn running (it may be their
// fallback) it waits on.
func (r *acpRunner) onSteerTimeout(gen uint64) {
	r.mu.Lock()
	if gen != r.steerTimerGen {
		r.mu.Unlock()
		return
	}
	r.steerTimer = nil
	if r.closed {
		r.mu.Unlock()
		return
	}
	if r.inTurn || r.pendingUserTurn != nil || r.pendingNext != nil {
		r.armSteerTimerLocked(false)
		r.mu.Unlock()
		return
	}
	var out []runtime.Event
	for i, s := range r.pendingInterjects {
		if s.Closed {
			continue
		}
		reason := "the agent ran no turn for the steer in time"
		if !s.Answered && !s.Accepted {
			reason = "the agent never answered the steer"
		}
		r.closeSteerLocked(i, steerHandback(s, runtime.QueueDiscarded, reason), &out)
	}
	r.pruneSteersLocked()
	r.mu.Unlock()
	r.emitSteerOutcomes(out)
	r.emitStateCheckpointIfIdleFrame()
	r.emitIdleIfSteersSettled()
}

// steerSettledIdleLocked reports (and clears) that a Send refused for open steers
// may be retried: none is open and nothing runs (r.mu held).
func (r *acpRunner) steerSettledIdleLocked() bool {
	if !r.sendRefusedForSteer || r.hasOpenSteersLocked() {
		return false
	}
	r.sendRefusedForSteer = false
	return !r.inTurn && r.pendingUserTurn == nil && r.pendingNext == nil && len(r.trackedQueue) == 0
}

// emitIdleIfSteersSettled emits the Idle hint (SessionMetaEvent) once the steers
// a refused Send waited for have all ended with no turn to follow, under emitMu so
// a turn started meanwhile cannot get its TurnStarted out first.
func (r *acpRunner) emitIdleIfSteersSettled() {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	ok := r.steerSettledIdleLocked()
	r.mu.Unlock()
	if !ok || r.eventsClosed {
		return
	}
	idle := true
	ev := runtime.SessionMetaEvent{EventMeta: runtime.EventMeta{Seq: r.eventSeq.Add(1), At: r.host.Now()}, Idle: &idle}
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}
