package pi

// Round-11 review: tests that pass on 00fd3b8 and kill surviving mutants.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func gapOutcome(t *testing.T, evs <-chan runtime.Event, prior []runtime.Event, d time.Duration) ([]string, string) {
	t.Helper()
	all := append([]runtime.Event(nil), prior...)
	deadline := time.After(d)
	for {
		if out, _ := r9Outcomes(all); len(out["c-steer"]) > 0 {
			break
		}
		select {
		case ev, ok := <-evs:
			if !ok {
				out, seq := r9Outcomes(all)
				return out["c-steer"], seq
			}
			all = append(all, ev)
		case <-deadline:
			out, seq := r9Outcomes(all)
			return out["c-steer"], seq
		}
	}
	all = append(all, drainEvents(evs, 100*time.Millisecond)...)
	out, seq := r9Outcomes(all)
	return out["c-steer"], seq
}

// Pi exits with a steer parked in limbo behind an unanswered settle clear: it is
// handed back once. (kills M11: discardUnresolvedSteers skips limbo)
func TestGap11ExitWithSteerParkedBehindSettleClear(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(_ string, tr *runtimetest.ReplayTransport) {
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`) // answer never comes
	}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			return true
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 200*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 })
	tr.PushExit(137, "killed")
	got, seq := gapOutcome(t, r.Events(), evs, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-steer outcomes %v, want handed back once (%s)", got, seq)
	}
}

// The user interrupts during the settle, the lookup times out, and the settle
// clear's answer comes late: the steer is cancelled. (kills M2: the tracked
// clear forgets UserCancelled)
func TestGap11InterruptDuringSettleThenLateClearAnswer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	var clears []string
	p.onClear = func(id string, _ *runtimetest.ReplayTransport) {
		mu.Lock()
		clears = append(clears, id)
		mu.Unlock()
	}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			return true
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	waitForState(t, r, func(st adapterState) bool { return st.Settling != nil && len(st.Settling.Clears) == 1 })
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool {
		return st.Settling != nil && st.Settling.UserCancelled && len(st.ClearCmds) == 1
	})
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	mu.Lock()
	cs, cu := clears[0], clears[1]
	mu.Unlock()
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	tr.PushStdoutLine(resp(cmdClearQueue, cs, `{"steering":["and the tests"],"followUp":[]}`))
	tr.PushStdoutLine(resp(cmdClearQueue, cu, `{"steering":[],"followUp":[]}`))
	got, seq := gapOutcome(t, r.Events(), evs, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled (%s)", got, seq)
	}
}

// A tracked settle clear the user's Interrupt marked cancelled survives a
// daemon restart: given up on the attached runner, its steer is cancelled.
// (kills M25/M26: clear_meta not restored or not saved)
func TestGap11AttachKeepsClearMeta(t *testing.T) {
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
	setAnchorWait(r, 5*time.Second)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	pr := r.(*Runner)
	time.Sleep(50 * time.Millisecond)
	pr.frameMu.Lock()
	pr.mu.Lock()
	s := pr.settling
	pr.mu.Unlock()
	pr.frameMu.Unlock()
	if s == nil {
		t.Fatal("not settling")
	}
	// The lookup times out (here: at once).
	pr.frameMu.Lock()
	pr.releaseSettling("", "", false)
	pr.frameMu.Unlock()
	appendRaw(t, file, customEntry("x1", "a1"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd, assistantStart()} {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	go func() { _, _ = r.Interrupt(ctx) }()
	waitForState(t, r, func(st adapterState) bool {
		for _, m := range st.ClearMeta {
			if m.Cancelled {
				return len(st.ClearCmds) == 2
			}
		}
		return false
	})
	st := r.State()
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(st.AdapterState, &raw)
	if _, ok := raw["clear_meta"]; !ok {
		t.Fatalf("checkpoint without clear_meta: %s", st.AdapterState)
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(st.LastSeq), st)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	setAnchorWait(r2, 150*time.Millisecond)
	got, seq := gapOutcome(t, r2.Events(), nil, 3*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v after Attach, want cancelled at the clear's expiry (%s)", got, seq)
	}
}
