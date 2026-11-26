package pi

// Round-9 review repros (fixes after e457907). Each TestR9* fails on b7e2053.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// r9Outcomes counts each client's terminal queue outcomes (started, discarded,
// cancelled, refused).
func r9Outcomes(evs []runtime.Event) (map[string][]string, string) {
	out := map[string][]string{}
	var seq []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			seq = append(seq, string(e.State)+":"+e.ClientMsgID)
			switch e.State {
			case runtime.QueueStarted, runtime.QueueDiscarded, runtime.QueueCancelled, runtime.QueueRefused:
				out[e.ClientMsgID] = append(out[e.ClientMsgID], string(e.State))
			}
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				seq = append(seq, "user:"+e.ClientMsgID+":"+e.Text)
			}
		case runtime.TurnEndedEvent:
			seq = append(seq, "end")
		}
	}
	return out, strings.Join(seq, " ")
}

// R9-1: two leftover steers with the same text. The run an extension started
// right after the settle takes the first; the clear drops the second.
// discardLeftovers matches the clear's answer by text and marks the FIRST
// leftover with that text Handed (QueueDiscarded), while the held queue_update
// then removes that same first item (Pi removes the first occurrence) and the
// user message settles it as a take: c-steer is both handed back and started,
// and c-second, the one Pi really cleared, is handed back by clearAnswered as
// well. RuntimeEnv sends the text twice more although Pi ran it once.
func TestR9SameTextLeftoversOneTakenOneCleared(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		p.mu.Lock()
		text := p.steers[0]
		p.steers = nil
		p.mu.Unlock()
		appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", text), asstEntry("a2", "s1", "ok", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
			`{"type":"queue_update","steering":["` + text + `"],"followUp":[]}`, userStart(text), userEnd(text),
			`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":["`+text+`"],"followUp":[]}`),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "same words")
	res, err := r.Send(context.Background(), runtime.TurnInput{Text: "same words", ClientMsgID: "c-second", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("second steer: %+v %v", res, err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 2 })
	p.abort(tr)
	ends := 0
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	discarded := 0
	for cid, states := range out {
		if len(states) != 1 {
			t.Errorf("client %s has %d outcomes %v, want exactly one", cid, len(states), states)
		}
		for _, s := range states {
			if s == string(runtime.QueueDiscarded) {
				discarded++
			}
		}
	}
	if discarded != 1 {
		t.Errorf("%d steers handed back, Pi cleared one", discarded)
	}
}

// R9-2: the lookup gives up (anchorTimeout) after a run an extension started
// following the settle, but before Pi's answer to the settle clear was read (the
// read loop was behind, or Pi was slow). discardLeftovers then leaves the steer in
// the mirror for the run to take, and does not keep the clear in clearCmds. When
// the clear's queue_update arrives it reads as Pi taking the steer (QueueStarted),
// and the clear's answer, which says it dropped it, is ignored as an unknown
// response: the steer is reported started, never reaches the conversation and is
// never handed back.
func TestR9LateClearAnswerAfterLookupTimeoutLosesTheSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	clearID := ""
	lookups := 0
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		mu.Lock()
		clearID = id
		mu.Unlock()
		// An extension starts a run right after the settle; Pi has not answered
		// the clear yet.
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd} {
			tr.PushStdoutLine(f)
		}
	}
	handle := func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			lookups++
			first := lookups == 1
			mu.Unlock()
			return first // the first lookup is never answered
		}
		return p.handle(cmd, tr)
	}
	r, tr := v4Runner(t, file, handle)
	pr := r.(*Runner)
	pr.mu.Lock()
	pr.anchorWait = 300 * time.Millisecond
	pr.mu.Unlock()
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	// Now the clear's answer: it dropped the steer.
	mu.Lock()
	id := clearID
	mu.Unlock()
	p.mu.Lock()
	text := p.steers[0]
	p.steers = nil
	p.mu.Unlock()
	appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "ok", "stop"))
	for _, f := range []string{`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":["`+text+`"],"followUp":[]}`),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr.PushStdoutLine(f)
	}
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	injected := strings.Contains(seq, "user:c-steer:")
	if got := out["c-steer"]; len(got) != 1 || (got[0] == string(runtime.QueueStarted) && !injected) {
		t.Fatalf("c-steer outcomes %v (injected %v): Pi cleared it, want it handed back once", got, injected)
	}
}

// R9-3 (low): Pi exits while the settled turn waits for its lookup, after an
// extension's run started and before Pi read the clear. handleExit releases the
// turn without an answer; discardLeftovers sees the run start and keeps the steer
// for the run, which never takes it: the session closes with the steer neither
// used, handed back nor cancelled.
func TestR9ExitAfterRunStartLeavesSteerUnresolved(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd} {
			tr.PushStdoutLine(f)
		}
		tr.PushExit(137, "killed")
	}
	handle := func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			return true // never answered: Pi dies first
		}
		return p.handle(cmd, tr)
	}
	r, tr := v4Runner(t, file, handle)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	if len(out["c-steer"]) != 1 {
		t.Fatalf("c-steer outcomes %v: the session closed with the steer unresolved", out["c-steer"])
	}
}
