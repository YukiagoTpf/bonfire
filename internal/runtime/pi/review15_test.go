package pi

// Round-15 review repros (4d4482f). TestR15* fail on 4d4482f.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A kept user clear expires after agent_end but before agent_settled (Pi is
// compacting, or an agent_before_settle hook runs). runActive is still true, so
// expireKept leaves the parked steer for settleParkedAtRunEnd, whose agent_end
// has already passed. Nothing decides it afterwards: it never ends and the
// runner is never idle.
func TestR15KeptClearExpiryAfterAgentEndStrandsParked(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	setKeptWait(r, 400*time.Millisecond)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "parked", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	lt.failAfterNextWrite(context.DeadlineExceeded) // the Interrupt's clear: kept, never answered
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 })
	tr.PushStdoutLine(queueUpdate(nil)) // parked behind the kept clear
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.KeptCmds) == 1 })
	appendRaw(t, file, asstEntry("a1", "u1", "", "aborted"))
	for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd} {
		tr.PushStdoutLine(f)
	}
	// agent_end read with the clear still pending; then it expires, run active.
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 0 })
	tr.PushStdoutLine(frameSettledAbort)
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(300 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if len(out["c-steer"]) != 1 {
		var st adapterState
		_ = jsonUnmarshalState(r, &st)
		t.Fatalf("parked steer outcomes %v, want exactly one; limbo=%+v (%s)", out["c-steer"], st.Limbo, seq)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("runner not idle after the run settled: %s", why)
	}
}

// Control: the same expiry before agent_end is decided at agent_end.
func TestCtl15KeptClearExpiryBeforeAgentEnd(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "parked", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	lt.failAfterNextWrite(context.DeadlineExceeded)
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 })
	tr.PushStdoutLine(queueUpdate(nil))
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.KeptCmds) == 0 })
	endRun(p, tr, "aborted")
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(300 * time.Millisecond)
	if out, seq := r9Outcomes(evs.all()); len(out["c-steer"]) != 1 {
		t.Fatalf("parked steer outcomes %v, want exactly one (%s)", out["c-steer"], seq)
	}
}

// An Interrupt whose clear and abort the holder both refused returns an error:
// nothing reached Pi and the run goes on. Its userCancelled marks stay, so when
// an extension later aborts the run with the steer still queued, the settle
// clear reports the steer cancelled (not handed back): the user's message is
// lost although their Interrupt failed.
func TestR15FailedInterruptStillCancelsSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "s1", ClientMsgID: "c-s1", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	refuse := &holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 9, Message: "queue full"}
	lt.SetWriteResult(func(_ []byte) (bool, error) { return false, refuse })
	if _, err := r.Interrupt(context.Background()); err == nil {
		t.Fatal("Interrupt succeeded although the holder refused every write")
	}
	lt.SetWriteResult(nil)
	endRun(p, tr, "aborted") // an extension aborts the run; Pi keeps its queue
	var clearID string
	for end := time.Now().Add(3 * time.Second); clearID == ""; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 0 {
			clearID = p.clears[0]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("no settle clear written")
		}
	}
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":["s1"],"followUp":[]}`))
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(200 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if len(out["c-s1"]) != 1 || out["c-s1"][0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-s1 outcomes %v, want [discarded]: the Interrupt failed (%s)", out["c-s1"], seq)
	}
}

func jsonUnmarshalState(r runtime.Runner, st *adapterState) error {
	return json.Unmarshal(r.State().AdapterState, st)
}
