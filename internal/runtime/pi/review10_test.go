package pi

// Round-10 review repros (e645936). Each TestR10* fails on e645936.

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

// r10Delivered reports whether a user message with the client's text reached the
// conversation (as a prompt or an interjection, tagged or not).
func r10Delivered(evs []runtime.Event, text string) bool {
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && m.Text == text {
			return true
		}
	}
	return false
}

// R10-1: the read loop is behind Pi by more than the lookup timeout. When the
// lookup gives up, neither the clear's answer nor the agent_start of the run an
// extension started right after the settle has been read, so discardLeftovers
// takes the "otherwise" branch: the steer leaves the mirror and is handed back
// (QueueDiscarded). The late frames then show the run took the steer before Pi
// read the clear: it reaches the conversation (an untagged interjection) and
// RuntimeEnv sends it again. Same lag as R9-2, one frame earlier.
func TestR10LateRunStartAfterLookupTimeoutHandsBackAUsedSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	clearID := ""
	lookups := 0
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		mu.Lock()
		clearID = id
		mu.Unlock()
	}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			lookups++
			first := lookups == 1
			mu.Unlock()
			return first // read too late: the lookup times out
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	// What Pi wrote meanwhile: an extension's run took the steer, then Pi read
	// the clear (nothing left to clear).
	mu.Lock()
	id := clearID
	mu.Unlock()
	const text = "and the tests"
	appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", text), asstEntry("a2", "s1", "ok", "stop"))
	for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
		`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text),
		`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":[],"followUp":[]}`),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
	} {
		tr.PushStdoutLine(f)
	}
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	got := out["c-steer"]
	if len(got) != 1 {
		t.Fatalf("c-steer outcomes %v, want one", got)
	}
	if got[0] == string(runtime.QueueDiscarded) && r10Delivered(evs, text) {
		t.Fatalf("c-steer was handed back (RuntimeEnv sends it again) and Pi ran it: %s", seq)
	}
}

// R10-2: Pi exits while the settled turn waits for its lookup, after an
// extension's run took the leftover steer and before Pi read the clear.
// discardLeftovers sees the exit and hands every leftover back without looking
// at the held take; the held user message then puts the same steer in the
// conversation. RuntimeEnv sends it again to the next process.
func TestR10ExitAfterHeldTakeHandsBackAUsedSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	const text = "and the tests"
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", text))
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
			`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text)} {
			tr.PushStdoutLine(f)
		}
		tr.PushExit(137, "killed")
	}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			return true // Pi dies first
		}
		return p.handle(cmd, tr)
	})
	steerLeftOver(t, p, r, text)
	p.abort(tr)
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	got := out["c-steer"]
	if len(got) != 1 {
		t.Fatalf("c-steer outcomes %v, want one", got)
	}
	if got[0] == string(runtime.QueueDiscarded) && r10Delivered(evs, text) {
		t.Fatalf("c-steer was handed back and also reached the conversation: %s", seq)
	}
}

// R10-3: the lookup timed out after an extension's run started (the clear is
// tracked, its answer still to come), then Pi exits. Nothing settles the steer:
// expireClear stops with the read loop and handleExit leaves the mirror alone.
// The session closes with the steer neither used nor handed back.
func TestR10ExitWhileSettleClearTrackedLeavesSteerUnresolved(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd} {
			tr.PushStdoutLine(f)
		}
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
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushExit(137, "killed")
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })...)
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	if len(out["c-steer"]) != 1 {
		t.Fatalf("c-steer outcomes %v: the session closed with the steer unresolved", out["c-steer"])
	}
}

// R10-4: Pi exits in the middle of a run with a steer still in its queue (it
// was never injected). handleExit ends the turn but reports nothing for the
// steer: it is neither used, handed back nor cancelled, and RuntimeEnv does not
// resend steers on SessionClosed. The Codex adapter hands such steers back on
// exit (QueueDiscarded).
func TestR10ExitMidRunLeavesQueuedSteerUnresolved(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	tr.PushExit(137, "killed")
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	if len(out["c-steer"]) != 1 {
		t.Fatalf("c-steer outcomes %v: the session closed with the steer unresolved (%s)", out["c-steer"], strings.TrimSpace(seq))
	}
}

// R10-5: a steer with the same words as the prompt it was sent behind (the
// prompt is accepted, its run has not started yet). Pi removes the steer's entry
// from its displayed queue when the prompt's user message starts (it removes by
// text, agent-session.js), although the steer stays in the agent's own queue. The
// runner reads that queue_update as Pi taking the steer: QueueStarted. The user
// then interrupts: Pi's clear_queue drops the steer from the agent's queue but
// lists only the displayed queue, so nothing more is reported. The steer was
// reported started and never reached the conversation (it should be cancelled).
// Found by the sim (SIM_R9, a NotThisTurn steer retried as a prompt).
func TestR10PromptTextRemovesQueuedSteerReportedStartedThenLost(t *testing.T) {
	file := newSessionFile(t)
	const text = "same words"
	var mu sync.Mutex
	promptID := ""
	agentQueue := 0 // steers in Pi's agent queue (not the displayed one)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdPrompt:
			if cmd["streamingBehavior"] == "steer" {
				mu.Lock()
				agentQueue++
				mu.Unlock()
				tr.PushStdoutLine(`{"type":"queue_update","steering":["` + text + `"],"followUp":[]}`)
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
				return true
			}
			mu.Lock()
			promptID = id // the run starts later (_prepareRun)
			mu.Unlock()
			return true
		case cmdClearQueue:
			mu.Lock()
			agentQueue = 0 // clearAllQueues: the agent's queue too
			mu.Unlock()
			tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
			tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":[],"followUp":[]}`))
			return true
		case cmdAbort:
			appendRaw(t, file, asstEntry("a1", "u1", "", "aborted"))
			for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort, resp(cmdAbort, id, "")} {
				tr.PushStdoutLine(f)
			}
			return true
		}
		return false
	})
	go func() { _, _ = r.Send(context.Background(), runtime.TurnInput{Text: text, ClientMsgID: "c-prompt"}) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.Pending) == 1 })
	// This setup check assumed the old behaviour (the steer accepted as Steered).
	// The fix (review 10, low 2) refuses a steer with the words of a prompt whose
	// message has not started: ErrTurnBusy, nothing written, the steer waits in
	// RuntimeEnv. Only this check changed; the final assertion is the original.
	tr.ResetWrites()
	res, err := r.Send(context.Background(), runtime.TurnInput{Text: text, ClientMsgID: "c-steer", When: runtime.WhenSteer})
	if !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("steer with the pending prompt's words: %+v %v, want ErrTurnBusy", res, err)
	}
	if w := tr.WriteLines(); len(w) != 0 {
		t.Fatalf("refused steer wrote %v", w)
	}
	mu.Lock()
	id := promptID
	mu.Unlock()
	appendRaw(t, file, userEntry("u1", "", text))
	// The prompt's run starts: Pi drops the displayed steer with the same text.
	for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart,
		`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text), assistantStart()} {
		tr.PushStdoutLine(f)
	}
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Role == runtime.RoleUser
	})
	if _, err := r.Interrupt(context.Background()); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	interjected := false
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && m.Interjection {
			interjected = true
		}
	}
	if got := out["c-steer"]; len(got) == 1 && got[0] == string(runtime.QueueStarted) && !interjected {
		t.Fatalf("c-steer reported started, never injected, and Pi's clear dropped it: %s", seq)
	}
}

// R10-6: the user interrupts after Pi settled the run but before the turn ended
// (its lookup is still out). The settle clear already dropped the leftover steer,
// so it is handed back (QueueDiscarded) right before TurnEnded, and RuntimeEnv
// sends it again as the next turn: the user pressed stop and a new turn starts
// with the words they meant to cancel. The contract reports a steer the user
// cancelled (Interrupt) as QueueCancelled.
func TestR10InterruptWhileSettlingHandsTheSteerBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	lookup := ""
	clears := 0
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			mu.Lock()
			defer mu.Unlock()
			if lookup == "" {
				lookup = id // answered after the interrupt
				return true
			}
		case cmdAbort:
			tr.PushStdoutLine(resp(cmdAbort, id, "")) // Pi is idle already
			return true
		case cmdClearQueue:
			mu.Lock()
			clears++
			second, lk := clears == 2, lookup
			mu.Unlock()
			if second {
				// The interrupt's clear: Pi answers the lookup written before it first.
				tr.PushStdoutLine(entriesAnswer(file, lk, ""))
			}
		}
		return p.handle(cmd, tr)
	})
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	waitForState(t, r, func(st adapterState) bool { return st.Settling != nil && len(st.Settling.Clears) == 1 })
	if _, err := r.Interrupt(context.Background()); err != nil {
		t.Fatal(err)
	}
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	t.Logf("%s", seq)
	if got := out["c-steer"]; len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v after the user's interrupt, want cancelled", got)
	}
}
