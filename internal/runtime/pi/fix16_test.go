package pi

// Round-16 fixes: tests beyond the reviewer's repros (review16_test.go).

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

var r16Refused = &holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 9, Message: "queue full"}

// parkedInterruptRun runs a turn with steer c-y parked behind an earlier user
// clear (so an Interrupt writes no clear of its own) and returns it.
func parkedInterruptRun(t *testing.T) (*Runner, runtime.Runner, *runtimetest.ReplayTransport, *r13Events) {
	t.Helper()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	evs := r13Collect(r)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	if !evs.wait(t, 3*time.Second, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }) {
		t.Fatal("no turn")
	}
	rr := r.(*Runner)
	hash, _ := echoFingerprint("y")
	rr.mu.Lock()
	rr.limbo = append(rr.limbo, queuedItem{ID: "m130", When: runtime.WhenSteer, Text: "y", TextHash: hash, ClientMsgID: "c-y", Bound: true})
	rr.clearCmds = append(rr.clearCmds, "bonfire-earlier")
	rr.mu.Unlock()
	return rr, r, tr, evs
}

func cpUserCancelled(ev runtime.Event) ([]string, bool) {
	cp, ok := ev.(runtime.CheckpointEvent)
	if !ok {
		return nil, false
	}
	var st adapterState
	_ = json.Unmarshal(cp.State.AdapterState, &st)
	return st.UserCancelledIDs, true
}

// No clear was needed and the abort was refused: nothing reached Pi, so the
// marks are taken back, and the checkpoint says so. (mutations E, I)
func TestFailedInterruptWithoutClearUndoesAndCheckpoints(t *testing.T) {
	rr, r, tr, evs := parkedInterruptRun(t)
	tr.FailNextWrite(r16Refused) // the abort, the only write
	if _, err := r.Interrupt(context.Background()); err == nil {
		t.Fatal("Interrupt succeeded although its abort was refused")
	}
	rr.mu.Lock()
	left := slices.Clone(rr.userCancelled)
	rr.mu.Unlock()
	if len(left) != 0 {
		t.Fatalf("userCancelled %v, want the failed Interrupt's mark taken back", left)
	}
	// The last checkpoint, which RuntimeEnv persists, no longer has the mark,
	// and it comes after the one that had it.
	unmarked := func() bool {
		marked, after := false, false
		for _, ev := range evs.all() {
			ids, ok := cpUserCancelled(ev)
			if !ok {
				continue
			}
			if slices.Contains(ids, "c-y") {
				marked, after = true, false
			} else if marked {
				after = true
			}
		}
		return after
	}
	deadline := time.Now().Add(time.Second)
	for !unmarked() {
		if time.Now().After(deadline) {
			t.Fatal("no checkpoint without the mark after the failed Interrupt")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The clear reached Pi and was answered; only the abort was refused. The user
// did interrupt: a steer in flight at that moment (queued by Pi after the
// clear) still ends cancelled when the run's settle clear drops it.
// (mutation M)
func TestInterruptWithAnsweredClearKeepsCancel(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file, deferred: map[string]bool{"s1": true}}
	r, tr, lt, evs := r13Run(t, p)
	go func() {
		_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "s1", ClientMsgID: "c-s1", When: runtime.WhenSteer})
	}()
	waitForState(t, r, func(st adapterState) bool { return len(st.Pending) == 1 && st.Pending[0].ClientMsgID == "c-s1" })
	lt.SetWriteResult(func(b []byte) (bool, error) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) == nil && cmd["type"] == cmdAbort {
			return false, r16Refused
		}
		return true, nil
	})
	done := make(chan error, 1)
	go func() { _, err := r.Interrupt(context.Background()); done <- err }()
	var clearID string
	for end := time.Now().Add(3 * time.Second); clearID == ""; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 0 {
			clearID = p.clears[0]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("clear never written")
		}
	}
	tr.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":[],"followUp":[]}`)) // s1 not queued yet
	if err := <-done; err == nil {
		t.Fatal("Interrupt succeeded although its abort was refused")
	}
	lt.SetWriteResult(nil)
	p.release() // Pi queues s1 now
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	endRun(p, tr, "aborted")
	var settleClear string
	for end := time.Now().Add(3 * time.Second); settleClear == ""; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 1 {
			settleClear = p.clears[1]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("no settle clear written")
		}
	}
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(resp(cmdClearQueue, settleClear, `{"steering":["s1"],"followUp":[]}`))
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(200 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if len(out["c-s1"]) != 1 || out["c-s1"][0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-s1 outcomes %v, want [cancelled]: the user's clear reached Pi (%s)", out["c-s1"], seq)
	}
}

// cancelItem closes an extension's item with QueueCancelled only if it was
// announced as queued: one never shown gets no event. (mutation K)
func TestDroppedExtensionItemClosedOnlyIfAnnounced(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	rr.cancelItem(queuedItem{ID: "q40", When: runtime.WhenSteer, Text: "hidden"}, runtime.QueueDiscarded)
	rr.cancelItem(queuedItem{ID: "q41", When: runtime.WhenSteer, Text: "shown", Announced: true}, runtime.QueueDiscarded)
	var got []string
	for _, ev := range drainEvents(r.Events(), 200*time.Millisecond) {
		if q, ok := ev.(runtime.QueueEvent); ok {
			got = append(got, string(q.State)+":"+q.Text+":"+q.ClientMsgID)
		}
	}
	if !slices.Equal(got, []string{"cancelled:shown:"}) {
		t.Fatalf("queue events %v, want only the announced item closed as cancelled", got)
	}
}

// A settle clear the marked settling turn wrote after the mark took its
// Cancelled from it: a failed Interrupt takes that back too; one written
// before the mark, not by this call, is left alone. (fix 16, L-b)
func TestUndoUserCancelCoversSettleClearWrittenMeanwhile(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	go func() {
		for range r.Events() {
		}
	}()
	rr := r.(*Runner)
	s := &settlingTurn{Turn: &turnState{ID: "t-s"}, UserCancelled: true, Clears: []string{"bonfire-old", "bonfire-new"}}
	rr.mu.Lock()
	rr.settling = s
	rr.clearMeta = map[string]clearMeta{"bonfire-old": {Cancelled: true}, "bonfire-new": {Cancelled: true}}
	rr.mu.Unlock()
	rr.undoUserCancel(userCancelMarks{settling: s, clearsBefore: []string{"bonfire-old"}})
	rr.mu.Lock()
	defer func() {
		rr.settling = nil // hand-made state, not for Close
		rr.mu.Unlock()
	}()
	if rr.clearMeta["bonfire-new"].Cancelled {
		t.Fatal("settle clear written after the mark still marked cancelled")
	}
	if !rr.clearMeta["bonfire-old"].Cancelled {
		t.Fatal("settle clear from before the mark (not this call's) was unmarked")
	}
}

// The run ended with a steer parked behind an expired kept clear: agent_end
// decides it at once. A message with the same words later in the same settle
// (here an extension's, before agent_settled) is not taken for it.
// (mutation N)
func TestParkedSteerDecidedAtAgentEndNotTakenLater(t *testing.T) {
	_, r, evs, end := keptClearExpiredInRun(t)
	_ = end
	rr := r.(*Runner)
	rr.mu.Lock()
	tr := rr.tr.(*lateErrTransport).ReplayTransport
	rr.mu.Unlock()
	for _, f := range []string{assistantEnd("", "stop"), turnEnd("stop"), frameAgentEnd} {
		tr.PushStdoutLine(f)
	}
	if !evs.wait(t, 2*time.Second, func(runtime.Event) bool { return steerSettled(evs) }) {
		t.Fatal("parked steer not decided at agent_end")
	}
	tr.PushStdoutLine(userStart("parked"))
	tr.PushStdoutLine(userEnd("parked"))
	time.Sleep(150 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if len(out["c-steer"]) != 1 || out["c-steer"][0] != string(runtime.QueueDiscarded) {
		t.Fatalf("parked steer outcomes %v, want [discarded] once (%s)", out["c-steer"], seq)
	}
}
