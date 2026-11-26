package pi

// Round-14 fixes: tests beyond the reviewer's repros (review14_test.go).

import (
	"context"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Seed 113: the holder refuses the Interrupt's clear, and an extension's
// follow-up is queued with the user's steers. The run ends: the settle clear
// goes out all the same, the steer the user cancelled ends cancelled, the one
// sent after the Interrupt goes back, and the extension's follow-up is dropped
// without a QueueEvent.
func TestSettleClearsUserCancelledSteerBesideExtensionItem(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "s1", ClientMsgID: "c-cancel", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	lt.FailNextWrite(&holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 9, Message: "queue full"})
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort not answered
	waitForState(t, r, func(st adapterState) bool { return len(st.UserCancelledIDs) == 1 })
	time.Sleep(50 * time.Millisecond) // the clear was refused, the abort written
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "s2", ClientMsgID: "c-after", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 2 && st.Queue[1].Bound })
	tr.PushStdoutLine(`{"type":"queue_update","steering":["s1","s2"],"followUp":["f-ext"]}`)
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 3 })
	endRun(p, tr, "aborted") // Pi keeps its queue
	var clearID string
	for end := time.Now().Add(3 * time.Second); clearID == ""; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 0 {
			clearID = p.clears[0]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("no settle clear written: the user's cancelled steer stays in Pi's queue")
		}
	}
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	tr.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":["s1","s2"],"followUp":["f-ext"]}`))
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(200 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if len(out["c-cancel"]) != 1 || out["c-cancel"][0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-cancel outcomes %v, want [cancelled] (%s)", out["c-cancel"], seq)
	}
	if len(out["c-after"]) != 1 || out["c-after"][0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-after outcomes %v, want [discarded]: sent after the Interrupt (%s)", out["c-after"], seq)
	}
	for _, ev := range evs.all() {
		if q, ok := ev.(runtime.QueueEvent); ok && q.Text == "f-ext" {
			t.Fatalf("extension follow-up reported: %+v", q)
		}
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.Prompt == "f-ext" {
			t.Fatalf("dropped extension follow-up opened a turn: %+v", ts)
		}
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("runner not idle after the settle clear: %s", why)
	}
}

// A later clear's answer counts too: the kept clear written before it was never
// read, and the steer parked behind both is settled by that later clear's
// answer. (mutation M4)
func TestLaterClearAnswerDropsUnreadKeptClear(t *testing.T) {
	rr, r, tr := unreadClearRun(t, func(rr *Runner) {
		rr.pending = nil
		rr.clearCmds = append(rr.clearCmds, "bonfire-7")
	})
	tr.PushStdoutLine(resp(cmdClearQueue, "bonfire-7", `{"steering":["p"],"followUp":[]}`))
	got, seq := gapOutcome(t, r.Events(), nil, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("parked steer outcomes %v, want cancelled by the later clear (%s)", got, seq)
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.keptCmds) != 0 || len(rr.clearCmds) != 0 {
		t.Fatalf("kept %v clears %v, want both clears gone", rr.keptCmds, rr.clearCmds)
	}
}

// keptClearExpiredInRun leaves a steer (c-steer, not the user's cancel) parked
// behind an expired kept clear while the run goes on.
func keptClearExpiredInRun(t *testing.T) (*r13Pi, runtime.Runner, *r13Events, func(string)) {
	t.Helper()
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "parked", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	lt.failAfterNextWrite(context.DeadlineExceeded) // the Interrupt's clear: never answered
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 })
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.userCancelled = nil // as for a steer sent after the Interrupt
	rr.mu.Unlock()
	tr.PushStdoutLine(queueUpdate(nil))
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.KeptCmds) == 0 })
	return p, r, evs, func(stop string) { endRun(p, tr, stop) }
}

// No take showed by the run's end: the steer parked behind the expired clear
// was cleared, and as the user did not cancel it, it goes back. (mutation M14)
func TestParkedSteerHandedBackAtRunEnd(t *testing.T) {
	_, _, evs, end := keptClearExpiredInRun(t)
	end("stop")
	if !evs.wait(t, 2*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(100 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if len(out["c-steer"]) != 1 || out["c-steer"][0] != string(runtime.QueueDiscarded) {
		t.Fatalf("parked steer outcomes %v, want [discarded] (%s)", out["c-steer"], seq)
	}
}

// With another clear still pending at the run's end, the parked steer is that
// clear's to settle: settleParkedAtRunEnd leaves it. (mutation M13)
func TestParkedSteerLeftToPendingClearAtRunEnd(t *testing.T) {
	_, r, evs, _ := keptClearExpiredInRun(t)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.clearCmds = []string{"bonfire-other"}
	rr.mu.Unlock()
	rr.frameMu.Lock()
	rr.settleParkedAtRunEnd()
	rr.frameMu.Unlock()
	rr.mu.Lock()
	parked := len(rr.limbo)
	rr.clearCmds, rr.limbo = nil, nil // hand-made state, not for Close
	rr.mu.Unlock()
	if parked != 1 {
		t.Fatalf("limbo has %d, want the steer still parked behind the pending clear", parked)
	}
	if out, seq := r9Outcomes(evs.all()); len(out["c-steer"]) != 0 {
		t.Fatalf("parked steer decided %v though a clear is pending (%s)", out["c-steer"], seq)
	}
}
