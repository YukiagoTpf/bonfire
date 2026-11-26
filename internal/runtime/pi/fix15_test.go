package pi

// Round-15 fixes: tests beyond the reviewer's repros (review15_test.go).

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// keptPrompt registers kept prompt bonfire-k1 by hand on an idle runner, with
// the given wait, and starts its expiry.
func keptPrompt(t *testing.T, wait time.Duration, behind bool) (*Runner, runtime.Runner, func(string)) {
	t.Helper()
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	go func() {
		for range r.Events() {
		}
	}()
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.keptWait = wait
	rr.keptCmds = []string{"bonfire-k1"}
	if behind {
		rr.keptBehind = []string{"bonfire-k1"}
	}
	rr.pending = []pendingPrompt{{ID: "m120", CmdID: "bonfire-k1", ClientMsgID: "c-k", Text: "k", When: runtime.WhenSteer}}
	read := rr.framesRead
	rr.mu.Unlock()
	go rr.expireKept("bonfire-k1", behind, read)
	return rr, r, func(line string) { tr.PushStdoutLine(line) }
}

// A write behind a backlog: its clock starts at the first frame read after it,
// not at the write, however long the backlog took to come. (mutation N3)
func TestKeptBehindClockStartsAtFirstFrame(t *testing.T) {
	rr, _, push := keptPrompt(t, 200*time.Millisecond, true)
	time.Sleep(600 * time.Millisecond) // the backlog has not reached Frames yet
	push(`{"type":"extension_status","status":"busy"}`)
	time.Sleep(120 * time.Millisecond)
	if !isKept(rr, "bonfire-k1") {
		t.Fatal("behind command expired right after the first frame of its backlog")
	}
	for end := time.Now().Add(2 * time.Second); isKept(rr, "bonfire-k1"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("behind command never expired")
		}
	}
}

// When the recheck under frameMu finds frames waiting, the clock starts over:
// the command does not expire at the next quiet tick. (Mutation N4, dropping
// the reset at the recheck, survives: the tick buffered while expireKept waited
// for frameMu makes the next outer check run at once, with those frames still
// waiting, and it resets the clock too.)
func TestKeptRecheckFailureRestartsClock(t *testing.T) {
	rr, _, push := keptPrompt(t, 300*time.Millisecond, false)
	rr.frameMu.Lock()
	time.Sleep(500 * time.Millisecond) // the clock ran out: the expiry waits for frameMu
	for i := 0; i < 3; i++ {
		push(`{"type":"extension_status","status":"busy"}`)
	}
	time.Sleep(50 * time.Millisecond)
	rr.frameMu.Unlock() // the recheck finds frames waiting
	time.Sleep(150 * time.Millisecond)
	if !isKept(rr, "bonfire-k1") {
		t.Fatal("kept command expired at the next quiet tick after a failed recheck")
	}
}

// A take still waiting for its user message at agent_end is dropped there, a
// retried run's agent_end too: Pi delivers a take before its run's agent_end.
// (fix 15, M7)
func TestStaleTakeDroppedAtRetriedAgentEnd(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, _, _ := r13Run(t, p)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.steerTaken = []queuedItem{{ID: "m121", When: runtime.WhenSteer, Text: "x", ClientMsgID: "c-stale", Bound: true, Announced: true}}
	rr.mu.Unlock()
	tr.PushStdoutLine(simAgentEndRetry)
	waitForState(t, r, func(st adapterState) bool { return len(st.SteerTaken) == 0 })
}

// The clear may have reached Pi (its write ended with a ctx error after the
// holder had it) and only the abort was refused: the user's cancel stands.
// (fix 15, L1)
func TestInterruptWithDeliveredClearKeepsCancel(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, _, lt, _ := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "s1", ClientMsgID: "c-s1", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	refuse := &holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 9, Message: "queue full"}
	lt.SetWriteResult(func(b []byte) (bool, error) {
		var cmd map[string]any
		if json.Unmarshal(b, &cmd) == nil && cmd["type"] == cmdClearQueue {
			return true, context.DeadlineExceeded // the holder had it
		}
		return false, refuse
	})
	if _, err := r.Interrupt(context.Background()); err == nil {
		t.Fatal("Interrupt succeeded although the abort was refused")
	}
	lt.SetWriteResult(nil)
	rr := r.(*Runner)
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.userCancelled) != 1 || rr.userCancelled[0] != "c-s1" {
		t.Fatalf("userCancelled %v, want [c-s1]: the clear may have reached Pi", rr.userCancelled)
	}
}

// parkedBehindKeptClear queues c-steer, keeps the Interrupt's clear (never
// answered) and has Pi take the steer out of its queue: it is parked.
func parkedBehindKeptClear(t *testing.T) (*r13Pi, runtime.Runner, *r13Events, string, func(string)) {
	t.Helper()
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	setKeptWait(r, 300*time.Millisecond)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "parked", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	lt.failAfterNextWrite(context.DeadlineExceeded)
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 })
	tr.PushStdoutLine(queueUpdate(nil))
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.KeptCmds) == 1 })
	return p, r, evs, file, func(line string) { tr.PushStdoutLine(line) }
}

func steerSettled(evs *r13Events) bool {
	out, _ := r9Outcomes(evs.all())
	return len(out["c-steer"]) > 0
}

// The run ended (agent_end, no retry) before the kept clear expired: nothing
// can take the steer any more, so the expiry decides it at once, before
// agent_settled. (fix 15, M1)
func TestKeptClearExpiryAfterAgentEndDecidesAtOnce(t *testing.T) {
	_, r, evs, file, push := parkedBehindKeptClear(t)
	appendRaw(t, file, asstEntry("a1", "u1", "", "aborted"))
	for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd} {
		push(f)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 0 })
	if !evs.wait(t, time.Second, func(runtime.Event) bool { return steerSettled(evs) }) {
		t.Fatal("parked steer not decided at the expiry, though its run had ended")
	}
	push(frameSettledAbort)
	evs.wait(t, 2*time.Second, isTurnEnded)
}

// The kept clear expires during an auto-retry's backoff (agent_end with
// willRetry), and the retry is cancelled: Pi settles with no further agent_end.
// The parked steer is decided at agent_settled. (fix 15, M1 backstop)
func TestKeptClearExpiryInRetryBackoffDecidedAtSettle(t *testing.T) {
	_, r, evs, file, push := parkedBehindKeptClear(t)
	for _, f := range []string{assistantStart(), simErrorEnd, turnEnd("error"), simAgentEndRetry, simRetryStart} {
		push(f)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 0 })
	if steerSettled(evs) {
		t.Fatal("parked steer decided during the retry backoff: the retry could still take it")
	}
	appendRaw(t, file, asstEntry("a1", "u1", "", "error"))
	push(simRetryCancelled)
	push(frameSettledAbort)
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(200 * time.Millisecond)
	if out, seq := r9Outcomes(evs.all()); len(out["c-steer"]) != 1 {
		t.Fatalf("parked steer outcomes %v, want exactly one (%s)", out["c-steer"], seq)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("runner not idle after the run settled: %s", why)
	}
}

// undoUserCancel takes back each mark one failed Interrupt made, and only those:
// its client ids, the settling turn it marked (if still the same) and the settle
// clears it marked. (fix 15, L1; mutations M10, M11)
func TestUndoUserCancel(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	go func() {
		for range r.Events() {
		}
	}()
	rr := r.(*Runner)
	s := &settlingTurn{Turn: &turnState{ID: "t-settling"}, UserCancelled: true}
	rr.mu.Lock()
	rr.userCancelled = []string{"c-before", "c-mine"}
	rr.settling = s
	rr.clearMeta = map[string]clearMeta{"bonfire-s1": {Cancelled: true}, "bonfire-s2": {Cancelled: true}}
	rr.mu.Unlock()
	rr.undoUserCancel(userCancelMarks{cids: []string{"c-mine"}, settling: s, metas: []string{"bonfire-s1"}})
	rr.mu.Lock()
	defer func() {
		rr.settling = nil // hand-made state, not for Close
		rr.mu.Unlock()
	}()
	if len(rr.userCancelled) != 1 || rr.userCancelled[0] != "c-before" {
		t.Fatalf("userCancelled %v, want [c-before]", rr.userCancelled)
	}
	if s.UserCancelled {
		t.Fatal("settling turn still marked as the user's cancel")
	}
	if rr.clearMeta["bonfire-s1"].Cancelled || !rr.clearMeta["bonfire-s2"].Cancelled {
		t.Fatalf("clear meta %+v, want only bonfire-s1 unmarked", rr.clearMeta)
	}
	// A settling turn that is no longer the current one is left alone.
	other := &settlingTurn{Turn: &turnState{ID: "t-other"}, UserCancelled: true}
	rr.mu.Unlock()
	rr.undoUserCancel(userCancelMarks{settling: other})
	rr.mu.Lock()
	if !other.UserCancelled {
		t.Fatal("undo touched a settling turn that is not the current one")
	}
}
