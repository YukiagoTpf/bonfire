package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round-7 reviewer repros (b11e430).

func z7Statuses(evs []runtime.Event) (starts []string, ends []runtime.TurnStatus, notices []string) {
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			starts = append(starts, e.TurnID+"("+e.Prompt+")")
		case runtime.TurnEndedEvent:
			ends = append(ends, e.Status)
		case runtime.NoticeEvent:
			notices = append(notices, e.NoticeKind+":"+e.Text)
		}
	}
	return
}

// R1: Interrupt while Send's session/prompt Write is in flight. The reservation is not
// inTurn, so Interrupt sees no turn, writes session/cancel (it reaches the agent BEFORE
// the prompt) and reports confirmed (Unconfirmed=false). The prompt then commits and
// runs to completion: the user pressed stop, was told it stopped, and the turn runs.
func TestZZRev7InterruptDuringPendingSendReportsConfirmed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-z7-int")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "A"})
		sendErr <- err
	}()
	<-tr.entered
	ictx, icancel := context.WithTimeout(ctx, 2*time.Second)
	res, ierr := r.Interrupt(ictx)
	icancel()
	tr.release <- nil
	if err := <-sendErr; err != nil {
		t.Fatal(err)
	}
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	starts, _, _ := z7Statuses(evs)
	var order []string
	for _, l := range base.WriteLines() {
		switch {
		case strings.Contains(l, `"session/cancel"`):
			order = append(order, "cancel")
		case strings.Contains(l, `"session/prompt"`):
			order = append(order, "prompt")
		}
	}
	inTurn := r.(*acpRunner).inTurnForTest()
	t.Logf("Interrupt=%+v err=%v; TurnStarted after Interrupt=%v; agent received %v; inTurn now=%v", res, ierr, starts, order, inTurn)
	if ierr == nil && res != nil && !res.Unconfirmed && len(starts) > 0 && inTurn {
		t.Errorf("Interrupt reported a confirmed stop, but the in-flight prompt then started (%v) and is running; the cancel reached the agent before the prompt (%v)", starts, order)
	}
}

func (r *acpRunner) inTurnForTest() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inTurn
}

// R2: the agent's reply to the in-flight prompt arrives (readLoop commits and completes
// the turn), then the Write reports an error (e.g. ctx cancelled while waiting for the
// holder's receipt). Send returns the error although TurnStarted/TurnEnded(completed)
// went out and the ordinal was consumed and persisted: a caller that retries on error
// sends the message twice.
func TestZZRev7WriteErrorAfterReplyReportsFailureForCompletedTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-z7-r2")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"})
		sendErr <- err
	}()
	<-tr.entered
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := rev6WaitEnd(t, ctx, r)
	tr.release <- context.Canceled
	err := <-sendErr
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	starts, ends, _ := z7Statuses(evs)
	t.Logf("Send err=%v TurnStarted=%v TurnEnded=%v", err, starts, ends)
	if err != nil && len(starts) == 1 && len(ends) == 1 && ends[0] == runtime.TurnCompleted {
		t.Errorf("Send returned %v for a prompt the agent answered: the turn was started and completed", err)
	}
}

// R2b: agent output for the in-flight prompt commits it, then the Write errors. The turn
// is settled as failed(network) and Send errors, but the agent keeps running the prompt:
// the rest of its answer arrives as idle "wakeup" notices outside any turn and its real
// end_turn reply is ignored.
func TestZZRev7WriteErrorAfterOutputSplitsRunningTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-z7-r2b")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"})
		sendErr <- err
	}()
	<-tr.entered
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part one. "}}}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })
	tr.release <- context.Canceled
	err := <-sendErr
	evs = append(evs, collectForWindow(r.Events(), 80*time.Millisecond)...)
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part two."}}}}`)
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"usage_update","used":10,"size":100}}}`)
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs = append(evs, collectForWindow(r.Events(), 150*time.Millisecond)...)
	starts, ends, notices := z7Statuses(evs)
	t.Logf("Send err=%v TurnStarted=%v TurnEnded=%v notices=%q", err, starts, ends, notices)
	if err != nil && len(ends) == 1 && ends[0] == runtime.TurnFailed && len(notices) > 0 {
		t.Errorf("one agent answer split into a failed turn plus idle notices %q, and Send reported %v", notices, err)
	}
}

// R5: Grok wake output (promptId W, already recognized as a foreign running wake) arrives
// while the user's Send Write is in flight. It commits the user's reservation (and is
// tagged with the user's turn); the Write then fails, and the never-delivered prompt keeps
// its TurnStarted, a failed TurnEnded and a persisted ordinal. Next real message C is
// numbered 2 although Grok's transcript has one user message.
func TestZZRev7GrokForeignWakeOutputCommitsPendingSend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	r0, _ := rev6Open(t, NewGrokAdapter(), tr, "h-z7-r5")
	r := r0.(*acpRunner)
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
		sendErr <- err
	}()
	<-tr.entered
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-wake-9","runningKind":"prompt","runningText":"scheduled check","entries":[]}}`)
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"wake says hi"},"_meta":{"promptId":"loop-wake-9"}}}}`)
	evs := collectForWindow(r.Events(), 120*time.Millisecond)
	tr.release <- errors.New("write: broken pipe")
	err := <-sendErr
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	starts, ends, _ := z7Statuses(evs)
	var deltaTurn string
	for _, ev := range evs {
		if d, ok := ev.(runtime.TextDeltaEvent); ok {
			deltaTurn = d.TurnID
		}
	}
	t.Logf("Send err=%v TurnStarted=%v TurnEnded=%v wake text tagged %q", err, starts, ends, deltaTurn)
	if err != nil && len(starts) > 0 {
		t.Errorf("a failed Send was committed by a foreign wake's output: TurnStarted=%v", starts)
	}
}

// R8 (low): a steer sent while the first prompt's Write is in flight waits for that
// prompt: once it commits the steer joins its turn; if the Write fails there is no turn,
// and the steer answers not_this_turn with nothing written (never a later turn).
func TestZZRev7SteerDuringPendingWriteIsLost(t *testing.T) {
	for _, writeFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("write_fails=%v", writeFails), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			base := handshakeEntries(agyInitResp, agyNewResp)
			tr := newRev6Block(base)
			r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-z7-r8")
			defer base.Detach()
			rev6WaitStartupCheckpoint(t, ctx, r)
			tr.arm()
			sendErr := make(chan error, 1)
			go func() {
				_, err := r.Send(ctx, runtime.TurnInput{Text: "A"})
				sendErr <- err
			}()
			<-tr.entered
			type steerOut struct {
				res *runtime.SendResult
				err error
			}
			steered := make(chan steerOut, 1)
			go func() {
				res, err := r.Send(ctx, runtime.TurnInput{Text: "S", When: runtime.WhenSteer})
				steered <- steerOut{res, err}
			}()
			select {
			case got := <-steered:
				t.Fatalf("steer returned %+v %v before the prompt's Write finished", got.res, got.err)
			case <-time.After(50 * time.Millisecond):
			}
			nBefore := len(base.Writes())
			if writeFails {
				tr.release <- errors.New("write: broken pipe")
			} else {
				tr.release <- nil
			}
			<-sendErr
			got := <-steered
			if writeFails {
				if got.err != nil || got.res == nil || got.res.Disposition != runtime.DispositionNotThisTurn {
					t.Fatalf("steer after the failed prompt = %+v %v, want not_this_turn", got.res, got.err)
				}
				if n := len(base.Writes()); n != nBefore {
					t.Fatalf("steer after the failed prompt wrote %d lines", n-nBefore)
				}
				return
			}
			if got.err != nil || got.res == nil || got.res.Disposition != runtime.DispositionSteered {
				t.Fatalf("steer after the prompt committed = %+v %v, want steered", got.res, got.err)
			}
		})
	}
}

// R9: a checkpoint taken while a user Send is in flight can hold PendingNext with
// InTurn=false (Grok started a queued wake Q meanwhile); that state did not exist
// before the reservation left inTurn. Attach from it restores an idle runner with a
// pendingNext that nothing starts: Q's output opens a continuation turn, and when that
// settles the stale pendingNext opens Q a second time.
func TestZZRev7AttachIdleWithPendingNext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	ad := NewGrokAdapter()
	r0, host := rev6Open(t, ad, tr, "h-z7-r9")
	r := r0.(*acpRunner)
	qc := func(t2 *runtimetest.ReplayTransport, running, runningText, entries string) {
		t2.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"prompt","runningText":"` + runningText + `","entries":[` + entries + `]}}`)
	}
	end := func(t2 *runtimetest.ReplayTransport, pid string) {
		t2.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}}`)
		t2.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"` + pid + `","stopReason":"end_turn"}}`)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	qc(base, "", "", `{"id":"p-a","text":"A"}`)
	qc(base, "p-a", "A", ``)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	time.Sleep(30 * time.Millisecond)
	qc(base, "p-a", "A", `{"id":"task-completed-Q","text":"Q"}`)
	end(base, "p-a")
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	rev6WaitEnd(t, ctx, r)
	time.Sleep(30 * time.Millisecond)

	tr.arm()
	go func() { _, _ = r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}) }()
	<-tr.entered
	qc(base, "task-completed-Q", "Q", ``)
	var last runtime.RunnerState
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if ok {
			var p adapterState
			_ = json.Unmarshal(cp.State.AdapterState, &p)
			if p.PendingNext != nil {
				last = cp.State
				return true
			}
		}
		return false
	})
	var lp adapterState
	_ = json.Unmarshal(last.AdapterState, &lp)
	t.Logf("checkpoint: InTurn=%v PendingNext=%+v", lp.InTurn, lp.PendingNext)
	_ = base.Detach()
	for range r.Events() {
	}
	tr.release <- nil

	tr2 := base.ResumeFrom(last.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, last)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	tr2.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"q answer"},"_meta":{"promptId":"task-completed-Q"}}}}`)
	end(tr2, "task-completed-Q")
	evs := collectForWindow(r2.Events(), 300*time.Millisecond)
	var turns []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			turns = append(turns, "start "+e.TurnID+" cm="+e.ClientMsgID)
		case runtime.TurnEndedEvent:
			turns = append(turns, "end "+e.TurnID+" "+string(e.Status))
		case runtime.QueueEvent:
			turns = append(turns, "queue "+e.ClientMsgID+" "+string(e.State))
		}
	}
	ar := r2.(*acpRunner)
	ar.mu.Lock()
	inTurn, pn := ar.inTurn, ar.pendingNext
	ar.mu.Unlock()
	ok, why := pendingWork(r2)
	t.Logf("after Attach: %v; inTurn=%v pendingNext=%+v CanIdleRelease=%v %s", turns, inTurn, pn, ok, why)
	starts := 0
	for _, s := range turns {
		if strings.HasPrefix(s, "start ") {
			starts++
		}
	}
	if starts != 1 || inTurn || pn != nil {
		t.Errorf("Q should run as one turn and leave the runner idle; got %v inTurn=%v pendingNext=%v", turns, inTurn, pn != nil)
	}
}

// R10: Grok's scheduler_create (a recurring/one-shot scheduled prompt) is not tracked:
// after the turn that created it ends, CanIdleRelease() is true. Whether Grok keeps the
// schedule across a new process is unverified (no recording); pitfall 18 says not to
// release when unsure.
func TestZZRev7GrokSchedulerCreateAllowsIdleRelease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-z7-r10"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-z7-r10", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "every 10 minutes check the build"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"tool_call","toolCallId":"call-s1","title":"scheduler_create","kind":"other","status":"in_progress","rawInput":{"cron":"*/10 * * * *","prompt":"check the build"},"_meta":{"x.ai/tool":{"name":"scheduler_create"}}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-s1","status":"completed","rawOutput":{"output":"scheduled job-1"}}}}`)
	rev6Reply(tr, rev6LastPromptID(t, tr))
	rev6WaitEnd(t, ctx, r)
	_ = collectForWindow(r.Events(), 50*time.Millisecond)
	ok, why := pendingWork(r)
	t.Logf("CanIdleRelease=%v %q", ok, why)
	if ok {
		t.Errorf("CanIdleRelease()=true right after Grok scheduler_create")
	}
}
