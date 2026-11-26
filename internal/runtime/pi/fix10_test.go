package pi

// Round-10 fixes: tests beyond the reviewer's repros (review10_test.go).

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Several steers handed back go out in the order Pi queued them, so RuntimeEnv
// puts them back at the head of its queue in the user's order. (mutation R4)
func TestHandBackKeepsQueueOrder(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "first")
	for _, c := range []string{"second", "third"} {
		if res, err := r.Send(context.Background(), runtime.TurnInput{Text: c, ClientMsgID: "c-" + c, When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("steer %s: %+v %v", c, res, err)
		}
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 3 })
	p.abort(tr)
	var order []string
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueDiscarded {
			order = append(order, q.ClientMsgID)
		}
	}
	if got := strings.Join(order, " "); got != "c-steer c-second c-third" {
		t.Fatalf("handed back in order %q, want the queue's", got)
	}
}

// A settle clear given up while the user's Interrupt clear is still out: what
// was parked behind both is the Interrupt clear's to settle (taken or
// cancelled), not dropped by the expiry. (mutation R8)
func TestSettleClearExpiryLeavesInterruptClearsItems(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	settleClear := ""
	interruptClear := ""
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		mu.Lock()
		defer mu.Unlock()
		if settleClear == "" {
			settleClear = id // never answered
			return
		}
		// The Interrupt's clear: Pi drops both steers; the answer comes later.
		interruptClear = id
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	}
	lookups := 0
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			mu.Lock()
			lookups++
			n := lookups
			mu.Unlock()
			return n == 1 // the settled turn's lookup times out
		case cmdAbort:
			appendRaw(t, file, asstEntry("a2", "x1", "", "aborted"))
			for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort, resp(cmdAbort, id, "")} {
				tr.PushStdoutLine(f)
			}
			return true
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "first")
	p.abort(tr)
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	// An extension's run goes on; the user steers into it, then interrupts.
	appendRaw(t, file, customEntry("x1", "a1"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd, assistantStart()} {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "second", ClientMsgID: "c-second", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("second steer: %+v %v", res, err)
	}
	interrupted := make(chan error, 1)
	go func() { _, err := r.Interrupt(ctx); interrupted <- err }()
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 2 })
	// Past the settle clear's expiry, with the Interrupt's clear still out.
	time.Sleep(600 * time.Millisecond)
	mu.Lock()
	id := interruptClear
	mu.Unlock()
	// Pi had taken the second steer just before reading the Interrupt's clear: its
	// message comes now, and the clear dropped only the first.
	tr.PushStdoutLine(userStart("second"))
	tr.PushStdoutLine(userEnd("second"))
	tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":["first"],"followUp":[]}`))
	if err := <-interrupted; err != nil {
		t.Fatal(err)
	}
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	if got := out["c-steer"]; len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Errorf("c-steer outcomes %v, want cancelled by the Interrupt (%s)", got, seq)
	}
	if got := out["c-second"]; len(got) != 1 || got[0] != string(runtime.QueueStarted) || !strings.Contains(seq, "user:c-second:second") {
		t.Errorf("c-second outcomes %v, want started and injected with its id (%s)", got, seq)
	}
}

// A steer with the words of the open turn's prompt, before that prompt's own
// message: refused with ErrTurnBusy and nothing written; other words go through.
func TestSteerWithThePendingPromptsWordsIsBusy(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		if cmd["type"] != cmdPrompt {
			return false
		}
		if cmd["streamingBehavior"] == "steer" {
			text, _ := cmd["message"].(string)
			tr.PushStdoutLine(`{"type":"queue_update","steering":["` + text + `"],"followUp":[]}`)
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
			return true
		}
		// The run starts, its prompt's message is still to come.
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart} {
			tr.PushStdoutLine(f)
		}
		return true
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "same words", ClientMsgID: "c-prompt"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	tr.ResetWrites()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "same words", ClientMsgID: "c-steer", When: runtime.WhenSteer}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("steer with the prompt's words: %v, want ErrTurnBusy", err)
	}
	if w := tr.WriteLines(); len(w) != 0 {
		t.Fatalf("refused steer wrote %v", w)
	}
	if res, err := r.Send(context.Background(), runtime.TurnInput{Text: "other words", ClientMsgID: "c-other", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer with other words: %+v %v", res, err)
	}
}

// interruptAfterTrackedClear leaves the settled turn's clear unanswered (its
// lookup times out), runs an extension's run, and interrupts it; Pi answers the
// Interrupt's clear with nothing (the settle clear already dropped the steer)
// and the abort with the run's end. lateAnswer, when set, then delivers the
// settle clear's answer.
func interruptAfterTrackedClear(t *testing.T, lateAnswer bool) []runtime.Event {
	t.Helper()
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	settleClear := ""
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		mu.Lock()
		defer mu.Unlock()
		if settleClear == "" {
			settleClear = id // answered late, or never
			return
		}
		tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":[],"followUp":[]}`))
	}
	lookups := 0
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			mu.Lock()
			lookups++
			n := lookups
			mu.Unlock()
			return n == 1
		case cmdAbort:
			appendRaw(t, file, asstEntry("a2", "x1", "", "aborted"))
			for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort, resp(cmdAbort, id, "")} {
				tr.PushStdoutLine(f)
			}
			return true
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "first")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	appendRaw(t, file, customEntry("x1", "a1"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd, assistantStart()} {
		tr.PushStdoutLine(f)
	}
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })...)
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	if lateAnswer {
		mu.Lock()
		id := settleClear
		mu.Unlock()
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
		tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":["first"],"followUp":[]}`))
	}
	deadline := time.After(3 * time.Second)
	for {
		if out, _ := r9Outcomes(evs); len(out["c-steer"]) > 0 {
			break
		}
		select {
		case ev := <-r.Events():
			evs = append(evs, ev)
		case <-deadline:
			_, seq := r9Outcomes(evs)
			t.Fatalf("no outcome for the steer: %s", seq)
		}
	}
	return append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
}

// The user interrupts while the settled turn's clear is still unanswered: what
// that clear dropped is the user's cancel, when its answer comes or when it is
// given up. (mutations R78, R80)
func TestInterruptCancelsWhatATrackedSettleClearDrops(t *testing.T) {
	for _, late := range []bool{true, false} {
		evs := interruptAfterTrackedClear(t, late)
		out, seq := r9Outcomes(evs)
		if got := out["c-steer"]; len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
			t.Fatalf("late answer %v: c-steer outcomes %v, want cancelled (%s)", late, got, seq)
		}
	}
}

// A clear that never reached the holder (the lookup's time ran out while the
// write waited its turn) cannot have dropped anything: the steer is not handed
// back on its account, and Pi never sees it. (mutation R82)
func TestClearNeverWrittenHandsNothingBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	setAnchorWait(r, 150*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	tr.ResetWrites()
	pr := r.(*Runner)
	pr.writeMu.Lock() // another Write holds the transport past the lookup's time
	p.abort(tr)
	time.Sleep(300 * time.Millisecond)
	pr.writeMu.Unlock()
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, drainEvents(r.Events(), 600*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	if len(out["c-steer"]) != 0 {
		t.Fatalf("c-steer outcomes %v, but no clear reached Pi (%s)", out["c-steer"], seq)
	}
	for _, w := range tr.WriteLines() {
		if strings.Contains(w, cmdClearQueue) {
			t.Fatalf("a clear was written: %s", w)
		}
	}
}
