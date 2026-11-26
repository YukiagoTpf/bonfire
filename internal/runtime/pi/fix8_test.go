package pi

// Round-8 fixes: tests beyond the reviewer's repros (review8_test.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// The turn ends kept for Fork are bounded: past maxTurnEnds the oldest go, and a
// turn already recorded moves to the newest place. (mutation M8)
func TestTurnEndsAreBounded(t *testing.T) {
	r := &Runner{}
	for i := 0; i < maxTurnEnds+50; i++ {
		r.noteTurnEndLocked(fmt.Sprintf("u%d", i), fmt.Sprintf("a%d", i))
	}
	if len(r.turnEnds) != maxTurnEnds {
		t.Fatalf("%d turn ends kept, want %d", len(r.turnEnds), maxTurnEnds)
	}
	if _, ok := r.turnEndOf("u49"); ok {
		t.Fatal("the oldest turns are still kept")
	}
	if last, ok := r.turnEndOf("u50"); !ok || last != "a50" {
		t.Fatalf("turnEndOf(u50) = %q, %v; want a50", last, ok)
	}
	r.noteTurnEndLocked("u50", "a50b")
	if len(r.turnEnds) != maxTurnEnds || r.turnEnds[len(r.turnEnds)-1] != (turnBound{Anchor: "u50", Last: "a50b"}) {
		t.Fatalf("re-recorded turn: %d kept, newest %+v", len(r.turnEnds), r.turnEnds[len(r.turnEnds)-1])
	}
}

// A runner attached after a daemon restart names items exactly as the one before
// it: the same prefix, the numbers going on. (mutation M12)
func TestAttachKeepsItemPrefix(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	var before []string
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "one"}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if m, ok := ev.(runtime.MessageEvent); ok {
			before = append(before, m.ItemID)
		}
	}
	cp := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok }).(runtime.CheckpointEvent)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	var after []string
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "two"}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range collectUntil(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if m, ok := ev.(runtime.MessageEvent); ok {
			after = append(after, m.ItemID)
		}
	}
	if len(before) != 2 || len(after) != 2 {
		t.Fatalf("items before %v, after %v", before, after)
	}
	prefix := strings.TrimSuffix(before[0], "u1")
	if prefix == "" || prefix == before[0] {
		t.Fatalf("first item %q has no prefix", before[0])
	}
	if want := []string{prefix + "u2", prefix + "a2"}; strings.Join(after, " ") != strings.Join(want, " ") {
		t.Fatalf("items after Attach = %v, want %v", after, want)
	}
}

// The detach close holds frameMu from SessionClosed until the runner is marked
// closed: a lookup that gives up inside that window waits and then finds the
// runner closed. Without it the timeout's TurnEnded and checkpoint would follow
// SessionClosed. (mutation M16)
func TestLookupTimeoutInsideTheCloseWindow(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdGetEntries // never answered
	})
	pr := r.(*Runner)
	pr.mu.Lock()
	pr.anchorWait = 300 * time.Millisecond
	// The lookup times out while the close sits between SessionClosed and closed.
	pr.closeGap = func() { time.Sleep(time.Second) }
	pr.mu.Unlock()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	var evs []runtime.Event
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		return st.Settling != nil
	})...)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				if _, closed := evs[len(evs)-1].(runtime.SessionClosedEvent); !closed {
					t.Fatalf("last event %T, want SessionClosedEvent", evs[len(evs)-1])
				}
				return
			}
			evs = append(evs, ev)
		case <-timeout:
			t.Fatal("events never closed after Detach")
		}
	}
}

// What a settled turn's clear drops was not cancelled by the user, and an
// extension's steer queued meanwhile is not the user's words either: it is
// never handed back (QueueDiscarded; review 9: RuntimeEnv must not send an
// extension's text as a user message). Shown as queued (QueueQueued, no client
// id), it is closed with QueueCancelled (fix 15, L3; this test asserted no
// QueueCancelled at all before).
func TestSettleClearDropIsNotACancel(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		p.mu.Lock()
		text := p.steers[0]
		p.steers = nil
		p.mu.Unlock()
		appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", text), asstEntry("a2", "s1", "ok", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
			`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text),
			`{"type":"queue_update","steering":["ext steer"],"followUp":[]}`,
			`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":["ext steer"],"followUp":[]}`),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	ends := 0
	var states []string
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ends++
		case runtime.QueueEvent:
			states = append(states, string(e.State)+":"+e.Text)
		}
		return ends == 2
	})
	got := strings.Join(states, " ")
	if strings.Contains(got, "discarded:ext steer") || strings.Contains(got, "cancelled:and the tests") {
		t.Fatalf("queue events %q: want the extension's steer not handed back, the user's not cancelled", got)
	}
	if !strings.Contains(got, "queued:ext steer cancelled:ext steer") {
		t.Fatalf("queue events %q: want the extension's announced steer closed as cancelled", got)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s)", why)
	}
}
