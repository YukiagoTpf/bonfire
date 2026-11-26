package acp

import (
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// pendingInterjectSend is a Grok steer (_x.ai/interject) Bonfire wrote.
//
// What Grok does with a steer (recorded with grok 1.0.77, testdata/grok/25, 28-31):
//   - it answers the interject ({"status":"queued"}) and echoes the text as
//     _x.ai/session/interjection right after, as it accepts the steer;
//   - the model reads it at its next call in the running turn (25, 29);
//   - accepted too late for that (in the stop-hook window, 28, or after the turn
//     ended, 30), Grok runs it as a turn of its own, promptId
//     "interject-fallback-<id>", right after the turn;
//   - when the turn is cancelled before the model read it, Grok drops it: no
//     fallback turn (31).
//
// Every steer therefore ends exactly once:
//   - taken: MessageEvent Interjection with its ClientMsgID, emitted when agent
//     output follows its acceptance in the running turn (the model read it);
//   - run as its own turn: accepted but not read when its turn ended on its own,
//     or accepted while no turn ran, it waits (AwaitingFallback) for Grok's
//     interject-fallback- turn. That turn's TurnStarted is its outcome: Trigger
//     user, AgentInitiated, its ClientMsgID and text (claimSteerFallbackLocked),
//     preceded by QueueStarted and closed by QueueCompleted when that turn ends,
//     the way the Claude adapter reports a late steer. If no such turn comes
//     (process exit, user cancel, or another turn ends first), it ends as below;
//   - refused: the interject failed (QueueRefused, handed back);
//   - cancelled: the user interrupted the turn before the model read it, or before
//     Grok answered the interject (QueueCancelled, not handed back);
//   - discarded (handed back): the process exited first, the turn failed before
//     the model read it (未验证: whether Grok still runs a fallback then is not
//     recorded; if it does, the fallback is absorbed as an unclaimed agent turn and
//     RuntimeEnv may deliver the steer twice), Grok left the interject unanswered
//     through a second turn end, or no fallback turn came before another turn
//     ended.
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
	TurnEnds    int    `json:"turn_ends,omitempty"` // turn ends seen since it was written
	// AwaitingFallback: accepted, not read in its turn; Grok runs it as a turn of
	// its own next (see above).
	AwaitingFallback bool `json:"awaiting_fallback,omitempty"`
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

// steersAtTurnEndLocked settles steers when a turn ends with status (r.mu held).
// fallbackTurn is true for Grok's fallback turn of a steer: Grok runs those one
// after another, so its end does not count against steers awaiting theirs.
func (r *acpRunner) steersAtTurnEndLocked(status runtime.TurnStatus, fallbackTurn bool) []runtime.Event {
	var out []runtime.Event
	cancelled := status == runtime.TurnCancelled || status == runtime.TurnInterrupted
	for i := range r.pendingInterjects {
		s := r.pendingInterjects[i]
		if s.Closed {
			r.pendingInterjects[i].TurnEnds++
			continue
		}
		if s.AwaitingFallback && fallbackTurn && !cancelled {
			continue
		}
		r.pendingInterjects[i].TurnEnds++
		switch {
		case cancelled:
			reason := "the turn was cancelled before the agent read the steer"
			if !s.Answered {
				reason = "the turn was cancelled before the agent answered the steer"
			}
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueCancelled, reason), &out)
		case s.Accepted && status == runtime.TurnFailed:
			// 未验证: Grok's behaviour after a failed turn is not recorded.
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueDiscarded, "the turn failed before the agent read the steer"), &out)
		case s.AwaitingFallback && r.pendingInterjects[i].TurnEnds >= unansweredSteerTurnEnds:
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueDiscarded, "the agent ran no turn for the steer"), &out)
		case s.Accepted:
			// Not read in the turn: Grok runs it as a turn of its own next.
			r.pendingInterjects[i].AwaitingFallback = true
		case r.pendingInterjects[i].TurnEnds >= unansweredSteerTurnEnds:
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueDiscarded, "the agent never answered the steer"), &out)
		}
	}
	r.pruneSteersLocked()
	return out
}

// isGrokSteerFallback reports the promptId of the turn Grok runs for a steer it
// accepted too late for its turn.
func isGrokSteerFallback(promptID string) bool {
	return len(promptID) > len(grokSteerFallbackPrefix) && promptID[:len(grokSteerFallbackPrefix)] == grokSteerFallbackPrefix
}

// claimSteerFallbackLocked gives a fallback turn (next, an interject-fallback-
// prompt) its steer: the oldest one awaiting a fallback with the same text, else
// the oldest one awaiting (Grok's text may be cut). The steer's outcome is this
// turn: next gets Trigger user, its ClientMsgID and text. With none awaiting (the
// steer was handed back or cancelled already, or is unknown) next stays an agent
// turn with no ClientMsgID, and false is returned (r.mu held).
func (r *acpRunner) claimSteerFallbackLocked(next *pendingNextTurn) bool {
	next.Trigger = runtime.TriggerContinuation
	next.ClientMsgID = ""
	r.activeSteer = nil
	i := slices.IndexFunc(r.pendingInterjects, func(s pendingInterjectSend) bool {
		return s.AwaitingFallback && !s.Closed && s.Text == next.Text
	})
	if i < 0 {
		i = slices.IndexFunc(r.pendingInterjects, func(s pendingInterjectSend) bool { return s.AwaitingFallback && !s.Closed })
	}
	if i < 0 {
		return false
	}
	s := &r.pendingInterjects[i]
	s.Closed, s.TurnEnds = true, 0
	next.Trigger = runtime.TriggerUser
	next.ClientMsgID = s.ClientMsgID
	next.Text = s.Text
	cp := *s
	r.activeSteer = &cp
	r.pruneSteersLocked()
	return true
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

// steersCancelAwaitingLocked cancels steers waiting for their fallback turn when
// the user interrupts with no turn running (r.mu held).
func (r *acpRunner) steersCancelAwaitingLocked() []runtime.Event {
	var out []runtime.Event
	for i, s := range r.pendingInterjects {
		if s.AwaitingFallback && !s.Closed {
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueCancelled, "the user interrupted before the agent ran the steer"), &out)
		}
	}
	r.pruneSteersLocked()
	return out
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
