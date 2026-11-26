package pi

// Round-12 review: tests that pass on 070e0a7 and kill surviving mutants.

import (
	"context"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// The user interrupts with a steer queued, the daemon restarts (Attach from the
// newest checkpoint), then Pi dies before answering the clear: the steer still
// ends cancelled. (kills N15: restoreRunner drops user_cancelled_ids)
func TestGap12ExitAfterInterruptAndRestartCancels(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(string, *runtimetest.ReplayTransport) {}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.UserCancelledIDs) == 1 && len(st.ClearCmds) == 1 })
	r2, tr2 := r12Attach(t, tr, r.State())
	got, seq := r11ExitOutcome(t, r2, tr2, nil)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled (%s)", got, seq)
	}
}

// Two steers the user cancelled: one parked behind a tracked settle clear, one
// still queued behind the user's own clear. The settle clear's late answer
// settles the first; the second stays recorded, so when Pi dies it ends
// cancelled too. (kills N9: pruning keeps the wrong ids)
func TestGap12PruneKeepsUnsettledCancel(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	setAnchorWait(r, 5*time.Second)
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`) // the settle clear's
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.Queue) == 0 })
	var settleID string
	waitForState(t, r, func(st adapterState) bool {
		if len(st.SettleClears) == 1 {
			settleID = st.SettleClears[0]
			return true
		}
		return false
	})
	// The extension's run is streaming: a second steer goes into Pi's queue.
	p.mu.Lock()
	p.steers = nil
	p.mu.Unlock()
	if res, err := r.Send(context.Background(), runtime.TurnInput{Text: "second", ClientMsgID: "c-second", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("second steer: %+v %v", res, err)
	}
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.UserCancelledIDs) == 2 && len(st.ClearCmds) == 2 })
	tr.PushStdoutLine(resp(cmdClearQueue, settleID, `{"steering":["first"],"followUp":[]}`))
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 0 && len(st.ClearCmds) == 1 })
	tr.PushExit(137, "killed")
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	out, seq := r9Outcomes(evs)
	if got := out["c-second"]; len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-second outcomes %v, want cancelled (%s)", got, seq)
	}
}
