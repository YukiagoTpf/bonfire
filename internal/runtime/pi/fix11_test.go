package pi

// Round-11 fixes: tests beyond the reviewer's repros (review11_test.go,
// gap11_test.go).

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// trackedClearRun leaves the settled turn's clear unanswered (its lookup times
// out) and starts an extension's run. It returns the runner and transport.
func trackedClearRun(t *testing.T, p *leftoverPi, file string) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	var mu sync.Mutex
	lookups := 0
	p.onClear = func(string, *runtimetest.ReplayTransport) {}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			lookups++
			n := lookups
			mu.Unlock()
			return n == 1
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "first")
	p.abort(tr)
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	appendRaw(t, file, customEntry("x1", "a1"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd, assistantStart()} {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	return r, tr
}

// The last pending clear expires with something parked that is not one of its
// leftovers (a steer sent into the next run, dropped by the same late clear):
// nothing else can settle it, so it goes back too. (mutation M6)
func TestExpiryHandsBackWhatElseTheLastClearParked(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	if res, err := r.Send(context.Background(), runtime.TurnInput{Text: "second", ClientMsgID: "c-second", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("second steer: %+v %v", res, err)
	}
	// Pi reads the settle clear now: both leave its queue; the answer is lost.
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	var evs []runtime.Event
	deadline := time.After(3 * time.Second)
	for {
		if out, _ := r9Outcomes(evs); len(out["c-second"]) > 0 && len(out["c-steer"]) > 0 {
			break
		}
		select {
		case ev := <-r.Events():
			evs = append(evs, ev)
		case <-deadline:
			_, seq := r9Outcomes(evs)
			t.Fatalf("not every steer settled: %s", seq)
		}
	}
	out, seq := r9Outcomes(evs)
	for _, c := range []string{"c-steer", "c-second"} {
		if got := out[c]; len(got) != 1 || got[0] != string(runtime.QueueDiscarded) {
			t.Errorf("%s outcomes %v, want handed back (%s)", c, got, seq)
		}
	}
}

// A steer sent without a client id cannot be matched by RuntimeEnv: when Pi
// exits with it still queued, it is not handed back. (mutation M9)
func TestExitDoesNotHandBackASteerWithoutClientID(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if res, err := r.Send(context.Background(), runtime.TurnInput{Text: "anonymous", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer: %+v %v", res, err)
	}
	tr.PushExit(137, "killed")
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok }) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueDiscarded {
			t.Fatalf("handed back a steer without a client id: %+v", q)
		}
	}
}

// An expired settle clear is checkpointed: a runner attached from the newest
// checkpoint does not expire it again and report the steer a second time.
// (mutation M27)
func TestExpiryIsCheckpointed(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	var last runtime.CheckpointEvent
	seen := false
	deadline := time.After(3 * time.Second)
	for !seen {
		select {
		case ev := <-r.Events():
			switch e := ev.(type) {
			case runtime.QueueEvent:
				if e.ClientMsgID == "c-steer" && e.State == runtime.QueueDiscarded {
					seen = true
				}
			case runtime.CheckpointEvent:
				last = e
			}
		case <-deadline:
			t.Fatal("the settle clear never expired")
		}
	}
	for _, ev := range drainEvents(r.Events(), 200*time.Millisecond) {
		if c, ok := ev.(runtime.CheckpointEvent); ok {
			last = c
		}
	}
	var st adapterState
	_ = json.Unmarshal(last.State.AdapterState, &st)
	if len(st.ClearCmds) != 0 || len(st.SettleClears) != 0 {
		t.Fatalf("newest checkpoint still tracks the expired clear: %v %v", st.ClearCmds, st.SettleClears)
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(last.State.LastSeq), last.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	setAnchorWait(r2, 100*time.Millisecond)
	for _, ev := range drainEvents(r2.Events(), 600*time.Millisecond) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID == "c-steer" {
			t.Fatalf("after Attach the steer is reported again: %+v", q)
		}
	}
}

// The settled turn's clear is tracked and Pi has read it (the steer is parked),
// the user interrupts the next run, then Pi dies: the steer the user cancelled
// ends cancelled, though it was no longer in the queue when they interrupted.
// (mutation M94)
func TestExitAfterInterruptWithParkedSteerCancels(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`) // the settle clear's, no answer yet
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.Queue) == 0 })
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort never answered
	waitForState(t, r, func(st adapterState) bool { return len(st.UserCancelledIDs) == 1 })
	got, seq := r11ExitOutcome(t, r, tr, nil)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled (%s)", got, seq)
	}
}
