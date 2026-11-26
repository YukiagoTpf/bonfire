package pi

// Round-12 review repros (fixes d2c3b3e, bfcf744, 070e0a7). Each TestR12* fails
// on 070e0a7; TestCtl12* are passing controls.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// r12SteerPi is leftoverPi whose steer answers are held back: the handler hands
// the steer's command id to ids and pushes nothing (queueFirst: only the
// queue_update, as when the read loop has processed it but not the answer yet).
func r12SteerPi(t *testing.T, file string, queueFirst bool) (runtime.Runner, *runtimetest.ReplayTransport, chan string, *leftoverPi) {
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(string, *runtimetest.ReplayTransport) {} // the clear is read later, by hand
	ids := make(chan string, 4)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdPrompt && cmd["streamingBehavior"] == "steer" {
			id, _ := cmd["id"].(string)
			if queueFirst {
				tr.PushStdoutLine(`{"type":"queue_update","steering":["and the tests"],"followUp":[]}`)
			}
			ids <- id
			return true
		}
		return p.handle(cmd, tr)
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	go func() {
		_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "and the tests", ClientMsgID: "c-steer", When: runtime.WhenSteer})
	}()
	return r, tr, ids, p
}

// R12-1: Pi queued the steer (its queue_update is processed) and its "queued"
// answer is the next record when the user interrupts. Interrupt records the
// mirrored item under its provisional id (qN); the answer then binds the item
// and renames it to the command's mN, so userCancelled no longer names it. Pi
// reads the Interrupt's clear (the steer is parked) and dies before answering:
// the steer the user cancelled is handed back (QueueDiscarded) and RuntimeEnv
// sends it to the resumed Pi.
func TestR12ExitAfterInterruptCancelsSteerQueuedBeforeItsAnswer(t *testing.T) {
	file := newSessionFile(t)
	r, tr, ids, _ := r12SteerPi(t, file, true)
	id := <-ids
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && !st.Queue[0].Bound })
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort never answered
	waitForState(t, r, func(st adapterState) bool { return len(st.UserCancelledIDs) == 1 && len(st.ClearCmds) == 1 })
	// On the wire: the steer's answer, then the clear's queue_update.
	tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && st.Limbo[0].Bound })
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	t.Logf("userCancelled %v, parked %s", st.UserCancelledIDs, st.Limbo[0].ID)
	got, seq := r11ExitOutcome(t, r, tr, nil)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled: it was in Pi's queue when the user interrupted (%s)", got, seq)
	}
}

// R12-2: the steer is written and unanswered when the user interrupts
// (needClear holds through waitingFor). Pi takes the steer, then reads the
// Interrupt's clear, which drops it; with the clear answered this ends
// QueueCancelled (TestCtl12InFlightSteerClearAnswered). Pi dies before the
// answer instead: the same steer is handed back.
func TestR12ExitAfterInterruptCancelsSteerInFlight(t *testing.T) {
	file := newSessionFile(t)
	r, tr, ids, _ := r12SteerPi(t, file, false)
	id := <-ids
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.ClearCmds) == 1 })
	tr.PushStdoutLine(`{"type":"queue_update","steering":["and the tests"],"followUp":[]}`)
	tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && st.Limbo[0].Bound })
	got, seq := r11ExitOutcome(t, r, tr, nil)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled as when the clear is answered (%s)", got, seq)
	}
}

// Control for R12-2: the same, the Interrupt's clear answered.
func TestCtl12InFlightSteerClearAnswered(t *testing.T) {
	file := newSessionFile(t)
	r, tr, ids, _ := r12SteerPi(t, file, false)
	id := <-ids
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.ClearCmds) == 1 })
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	clearID := st.ClearCmds[0]
	tr.PushStdoutLine(`{"type":"queue_update","steering":["and the tests"],"followUp":[]}`)
	tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	tr.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":["and the tests"],"followUp":[]}`))
	got, seq := gapOutcome(t, r.Events(), nil, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled (%s)", got, seq)
	}
}

// r12Attach detaches tr and attaches a runner from st with the given adapter
// state keys removed (an older checkpoint format).
func r12Attach(t *testing.T, tr *runtimetest.ReplayTransport, st runtime.RunnerState, drop ...string) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(st.AdapterState, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range drop {
		delete(raw, k)
	}
	if s, ok := raw["settling"]; ok {
		var sm map[string]json.RawMessage
		if json.Unmarshal(s, &sm) == nil && sm != nil {
			for _, k := range drop {
				delete(sm, "settling."+k)
				if k == "settling.user_cancelled" {
					delete(sm, "user_cancelled")
				}
			}
			raw["settling"], _ = json.Marshal(sm)
		}
	}
	st.AdapterState, _ = json.Marshal(raw)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := New().Attach(context.Background(), runtimetest.NewFakeHost(t), tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r2.Close(context.Background(), true) })
	return r2, tr2
}

// R12-3: a checkpoint written by afcc84e: the user interrupted while the settle
// clear was tracked (clear_meta Cancelled) and the steer is parked behind it.
// That format has no user_cancelled_ids. After Attach, Pi dies: the steer the
// user cancelled is handed back. On 070e0a7 without the restart it ends
// cancelled (TestExitAfterInterruptWithParkedSteerCancels).
func TestR12ExitAfterAttachFromAfcc84eCheckpointCancels(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	setAnchorWait(r, 5*time.Second)
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`) // the settle clear's, no answer yet
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.Queue) == 0 })
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort never answered
	waitForState(t, r, func(st adapterState) bool {
		for _, m := range st.ClearMeta {
			if m.Cancelled {
				return len(st.UserCancelledIDs) == 1
			}
		}
		return false
	})
	r2, tr2 := r12Attach(t, tr, r.State(), "user_cancelled_ids")
	got, seq := r11ExitOutcome(t, r2, tr2, nil)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled: clear_meta says the user cancelled it (%s)", got, seq)
	}
}

// R12-4: a checkpoint written by bb122c5 (no clear_meta, no user_cancelled_ids)
// with the settle clear tracked and the steer parked behind it. After Attach
// the user interrupts, then Pi dies. Interrupt marks the clear Cancelled but has
// no meta.Items to record, so the steer is handed back.
func TestR12InterruptThenExitAfterAttachFromBb122c5Checkpoint(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	setAnchorWait(r, 5*time.Second)
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.Queue) == 0 })
	r2, tr2 := r12Attach(t, tr, r.State(), "clear_meta", "user_cancelled_ids", "settling.user_cancelled")
	setAnchorWait(r2, 5*time.Second)
	go func() { _, _ = r2.Interrupt(context.Background()) }()
	waitForState(t, r2, func(st adapterState) bool {
		for _, m := range st.ClearMeta {
			if m.Cancelled {
				return true
			}
		}
		return false
	})
	got, seq := r11ExitOutcome(t, r2, tr2, nil)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled as without the restart (%s)", got, seq)
	}
}

// Control: a bb122c5 checkpoint (no clear_meta) whose settle clear is answered
// after Attach and an Interrupt: no panic, the steer ends once.
func TestCtl12Bb122c5CheckpointLateClearAnswer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := trackedClearRun(t, p, file)
	setAnchorWait(r, 5*time.Second)
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 && len(st.Queue) == 0 })
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	clearID := st.SettleClears[0]
	r2, tr2 := r12Attach(t, tr, r.State(), "clear_meta", "user_cancelled_ids", "settling.user_cancelled")
	setAnchorWait(r2, 5*time.Second)
	go func() { _, _ = r2.Interrupt(context.Background()) }()
	waitForState(t, r2, func(st adapterState) bool { return len(st.ClearMeta) == 1 })
	tr2.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":["first"],"followUp":[]}`))
	got, seq := gapOutcome(t, r2.Events(), nil, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled once (%s)", got, seq)
	}
}

// R12-5: the user interrupts with a steer queued; the holder refuses the
// Interrupt's clear (input queue full), so Pi keeps the steer. The run ends
// (abort) and the settle clears the leftover: it is handed back
// (QueueDiscarded), though the user cancelled it and the same steer ends
// cancelled if Pi exits instead (userCancelled). clearAnswered/discardLeftovers
// decide by the settling turn's flag, not by userCancelled.
func TestR12RefusedInterruptClearThenSettleHandsBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	tr.FailNextWrite(&holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 9, Message: "queue full"})
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort not answered
	waitForState(t, r, func(st adapterState) bool { return len(st.UserCancelledIDs) == 1 })
	time.Sleep(50 * time.Millisecond) // the clear's write failed; the abort is written
	p.abort(tr)
	got, seq := gapOutcome(t, r.Events(), nil, 3*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-steer outcomes %v, want cancelled: the user interrupted with it queued (%s)", got, seq)
	}
}
