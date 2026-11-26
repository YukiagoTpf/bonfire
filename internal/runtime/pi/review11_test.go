package pi

// Round-11 review repros (fixes 4f0c724, 00fd3b8). Each TestR11* fails on 00fd3b8.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// r11ExitOutcome kills Pi and returns c-steer's outcomes.
func r11ExitOutcome(t *testing.T, r runtime.Runner, tr *runtimetest.ReplayTransport, evs []runtime.Event) ([]string, string) {
	t.Helper()
	tr.PushExit(137, "killed")
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })...)
	out, seq := r9Outcomes(evs)
	return out["c-steer"], seq
}

// R11-1a: the user interrupts a running turn with a steer still in Pi's queue.
// Pi reads the clear (its queue_update shows the steer gone) but never answers
// it or the abort; the Interrupt is unconfirmed and RuntimeEnv recycles the
// process (recycleSession kills Pi and resumes the session). handleExit then
// hands the steer back as QueueDiscarded (discardUnresolvedSteers), so RuntimeEnv
// puts it at the head of its queue and sends it to the resumed Pi: the steer the
// user cancelled comes back.
func TestR11ExitAfterInterruptHandsBackACancelledSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`) // the answer never comes
	}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort never answered
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 })
	got, seq := r11ExitOutcome(t, r, tr, nil)
	t.Logf("%s", seq)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled: the user's Interrupt cleared it (%s)", got, seq)
	}
}

// R11-1b: same, the Interrupt's clear not read by Pi yet (the steer is still in
// the mirrored queue).
func TestR11ExitAfterInterruptHandsBackAQueuedCancelledSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(string, *runtimetest.ReplayTransport) {}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.ClearCmds) == 1 })
	got, seq := r11ExitOutcome(t, r, tr, nil)
	t.Logf("%s", seq)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled (%s)", got, seq)
	}
}

// R11-1c: R10-6 on exit. The user interrupts while the settled turn waits for
// its lookup (settling.UserCancelled is set and checkpointed); Pi dies before
// answering anything. discardLeftovers returns early on the exit and
// discardUnresolvedSteers reports QueueDiscarded without looking at
// UserCancelled: the steer the user cancelled is handed back.
func TestR11ExitAfterInterruptDuringSettleHandsBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(string, *runtimetest.ReplayTransport) {}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			return true // never answered
		}
		return p.handle(cmd, tr)
	})
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	waitForState(t, r, func(st adapterState) bool { return st.Settling != nil && len(st.Settling.Clears) == 1 })
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool {
		return st.Settling != nil && st.Settling.UserCancelled && len(st.ClearCmds) == 1
	})
	got, seq := r11ExitOutcome(t, r, tr, nil)
	t.Logf("%s", seq)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled: the user interrupted during the settle (%s)", got, seq)
	}
}

// R11-1d: the settled turn's clear is tracked (lookup timed out, answer still to
// come), the user interrupts the run an extension started next (clearMeta is
// marked Cancelled), then Pi dies. The steer is handed back instead of
// cancelled.
func TestR11ExitAfterInterruptWithTrackedClearHandsBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(string, *runtimetest.ReplayTransport) {}
	lookups := 0
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			lookups++
			return lookups == 1
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	appendRaw(t, file, customEntry("x1", "a1"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd, assistantStart()} {
		tr.PushStdoutLine(f)
	}
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })...)
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool {
		for _, m := range st.ClearMeta {
			if m.Cancelled {
				return len(st.ClearCmds) == 2
			}
		}
		return false
	})
	got, seq := r11ExitOutcome(t, r, tr, evs)
	t.Logf("%s", seq)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled (%s)", got, seq)
	}
}

// R11-2: a checkpoint written before round 10 (bb122c5) has settle_clears but
// no clear_meta. After Attach r.clearMeta is nil, and Interrupt's marking loop
// assigns into it: the daemon panics on the user's stop.
func TestR11InterruptAfterAttachFromCheckpointWithoutClearMeta(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(string, *runtimetest.ReplayTransport) {}
	lookups := 0
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			lookups++
			return lookups == 1
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 200*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	appendRaw(t, file, customEntry("x1", "a1"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd, assistantStart()} {
		tr.PushStdoutLine(f)
	}
	collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	time.Sleep(50 * time.Millisecond)
	st := r.State()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(st.AdapterState, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["settle_clears"]; !ok {
		t.Fatalf("no tracked settle clear in %s", st.AdapterState)
	}
	delete(raw, "clear_meta") // as bb122c5 wrote it
	st.AdapterState, _ = json.Marshal(raw)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(st.LastSeq), st)
	if err != nil {
		t.Fatal(err)
	}
	ictx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		_, _ = r2.Interrupt(ictx)
	}()
	if v := <-panicked; v != nil {
		// r2 is left with its locks held: no Close.
		t.Fatalf("Interrupt panicked: %v", v)
	}
	_ = r2.Close(ctx, true)
}

// R11-3: Pi reads the settle clear (its queue_update is held while the turn
// waits for its lookup) and dies before answering it. discardLeftovers returns
// early on the exit without tracking the clear, so when the held queue_update is
// processed no clear is pending and the removal reads as Pi taking the steer:
// QueueStarted, though no user message ever carried it. The user's words are
// lost; tracking the clear here (as when Pi is alive) would park the steer and
// discardUnresolvedSteers would hand it back.
func TestR11ExitAfterHeldClearUpdateReportsStarted(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(_ string, tr *runtimetest.ReplayTransport) {
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
		tr.PushExit(137, "killed")
	}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			return true
		}
		return p.handle(cmd, tr)
	})
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	got := out["c-steer"]
	if len(got) != 1 || got[0] == string(runtime.QueueStarted) && !strings.Contains(seq, "user:c-steer") {
		t.Fatalf("c-steer outcomes %v, want handed back: Pi never injected it (%s)", got, seq)
	}
}
