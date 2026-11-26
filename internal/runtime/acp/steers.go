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
//   - taken: MessageEvent Interjection with its ClientMsgID, emitted when it is
//     known to reach the model: agent output follows its acceptance in the turn,
//     the turn ends on its own, or it was accepted while no turn ran;
//   - refused: the interject failed (QueueRefused, handed back);
//   - cancelled: the user interrupted the turn before the model read it, or before
//     Grok answered the interject (QueueCancelled, not handed back);
//   - discarded (handed back): the process exited first, the turn failed before
//     the model read it, or Grok left the interject unanswered through a second
//     turn end.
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
			r.closeSteerLocked(i, steerTaken(*s), &out)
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
			r.closeSteerLocked(i, steerTaken(*s), &out)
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
		if s.Accepted && !s.Closed {
			r.closeSteerLocked(i, steerTaken(s), &out)
		}
	}
	if out != nil {
		r.pruneSteersLocked()
	}
	return out
}

// steersAtTurnEndLocked settles steers when a turn ends with status (r.mu held).
func (r *acpRunner) steersAtTurnEndLocked(status runtime.TurnStatus) []runtime.Event {
	var out []runtime.Event
	cancelled := status == runtime.TurnCancelled || status == runtime.TurnInterrupted
	for i := range r.pendingInterjects {
		s := r.pendingInterjects[i]
		if s.Closed {
			r.pendingInterjects[i].TurnEnds++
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
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueDiscarded, "the turn failed before the agent read the steer"), &out)
		case s.Accepted:
			// Read in the turn, or run by Grok as a turn of its own next.
			r.closeSteerLocked(i, steerTaken(s), &out)
		case r.pendingInterjects[i].TurnEnds >= unansweredSteerTurnEnds:
			r.closeSteerLocked(i, steerHandback(s, runtime.QueueDiscarded, "the agent never answered the steer"), &out)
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
