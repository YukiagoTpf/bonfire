package acp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round 12 (acp-fix12): tests for the mutants that survived round 12.

// r12FallbackDeferred: the steer awaits its fallback, wake W is the turn here,
// and Grok starts the steer's fallback fb: claimed, waiting in pendingNext.
func r12FallbackDeferred(t *testing.T, hid string) (*runtimetest.ReplayTransport, runtime.Runner, []runtime.Event, string) {
	t.Helper()
	ctx, tr, r, evs := r11AwaitingNoEcho(t, hid)
	tr.PushStdoutLine(r8Q("task-completed-W", "w"))
	tr.PushStdoutLine(r8Chunk("task-completed-W", "wake output"))
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.TurnStartedEvent)
		return ok && ts.NativeAnchor == "task-completed-W"
	})...)
	fb := grokSteerFallbackPrefix + "d"
	tr.PushStdoutLine(r8Q(fb, "also this"))
	evs = append(evs, r11Mark(tr, ctx, t, r, "__m__")...)
	return tr, r, evs, fb
}

// M19: the process exits before a claimed fallback's turn opened here: the steer
// is handed back (its turn never ran here), once.
func TestR12ExitBeforeClaimedFallbackOpens(t *testing.T) {
	tr, r, evs, _ := r12FallbackDeferred(t, "h-r12f-exit")
	tr.PushExit(1, "crash")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
}

// M14: a claimed fallback superseded in pendingNext by a newer wake (Grok ran
// it; its output is held for the newer turn) is reported taken, once.
func TestR12SupersededClaimedFallbackTaken(t *testing.T) {
	tr, r, evs, fb := r12FallbackDeferred(t, "h-r12f-super")
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r8Q("task-completed-W2", "w2"))
	tr.PushStdoutLine(r11FallbackDone("task-completed-W"))
	tr.PushStdoutLine(r11FallbackDone("task-completed-W2"))
	evs = append(evs, collectForWindow(r.Events(), 400*time.Millisecond)...)
	if hb, taken := r9Steers(evs, "c-steer"); len(hb) != 0 || taken != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer: handbacks %+v, taken %d; want taken once", hb, taken)
	}
}

// M09: a user cancel of a later turn does not cancel a steer written earlier and
// still unanswered (it is not of that turn, and not known accepted): its answer
// and fallback decide, taken once.
func TestR12CancelLaterTurnKeepsUnansweredSteer(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r12f-m09")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m__")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(r8Q("task-completed-B", "b"))
	tr.PushStdoutLine(r8Chunk("task-completed-B", "wake"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"task-completed-B","stopReason":"cancelled"}}`)
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		te, ok := ev.(runtime.TurnEndedEvent)
		return ok && te.NativeAnchor == "task-completed-B"
	})...)
	if hb, _ := r9Steers(evs, "c-steer"); len(hb) != 0 {
		rev2Dump(t, evs)
		t.Fatalf("unanswered steer of an earlier turn ended by a later cancel: %+v", hb)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	r9Fallback(tr, "m09", "also this")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	if hb, taken := r9Steers(evs, "c-steer"); len(hb) != 0 || taken != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer: handbacks %+v, taken %d; want taken once by its fallback", hb, taken)
	}
}

// r12Handoff: wake W is the turn here; wake X waits in pendingNext with its
// output "H" held. Interrupt settles W locally (unconfirmed after 30 ms).
func r12Handoff(t *testing.T, hid string) (context.Context, *runtimetest.ReplayTransport, *acpRunner) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: hid}, nil
	}
	rr, err := NewGrokAdapter(WithInterruptConfirmTimeout(30*time.Millisecond)).Open(ctx, host, runtime.OpenReq{SessionKey: "s-" + hid, Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("task-completed-W", "w", "task-completed-X=x"))
	tr.PushStdoutLine(r8Q("task-completed-X", "x"))
	tr.PushStdoutLine(r8Chunk("task-completed-X", "H"))
	r11Mark(tr, ctx, t, rr, "__m__")
	return ctx, tr, rr.(*acpRunner)
}

// r12ParkLoop parks readLoop at its loop top (after it ran its owed starts) and
// returns the function that lets it go on.
func r12ParkLoop(t *testing.T, tr *runtimetest.ReplayTransport) func() {
	t.Helper()
	entered := make(chan struct{}, 1)
	gate := make(chan struct{})
	var armed atomic.Bool
	armed.Store(true)
	hook := func() {
		if armed.CompareAndSwap(true, false) {
			entered <- struct{}{}
			<-gate
		}
	}
	testHookLoopTop.Store(&hook)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"x"}}}`)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("readLoop never reached its loop top")
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			testHookLoopTop.Store(nil)
			close(gate)
		})
	}
}

// r12Deltas is the streamed text of each turn (TextDelta events; the turn's
// MessageEvent comes only when it ends).
func r12Deltas(evs []runtime.Event) map[string]string {
	out := map[string]string{}
	for _, ev := range evs {
		if d, ok := ev.(runtime.TextDeltaEvent); ok {
			if d.Reset {
				out[d.TurnID] = d.Delta
			} else {
				out[d.TurnID] += d.Delta
			}
		}
	}
	return out
}

func r12Drain(r runtime.Runner) []runtime.Event {
	var evs []runtime.Event
	for ev := range r.Events() {
		evs = append(evs, ev)
	}
	return evs
}

// F04 (M-3): a second unconfirmed Interrupt hits X while X's held output is still
// owed to readLoop: X must not end before that output is replayed in it.
func TestR12InterruptOwedTurnWaitsForReplay(t *testing.T) {
	ctx, tr, r := r12Handoff(t, "h-r12f-owed2")
	release := r12ParkLoop(t, tr)
	defer release()
	if _, err := r.Interrupt(ctx); err != nil { // W settles, X opens owed
		t.Fatal(err)
	}
	if _, err := r.Interrupt(ctx); err != nil { // X, before its replay
		t.Fatal(err)
	}
	release()
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	ended := map[string]int{}
	for _, ev := range evs {
		if te, ok := ev.(runtime.TurnEndedEvent); ok {
			ended[te.TurnID]++
		}
	}
	nx := 0
	for _, s := range starts {
		if ended[s.TurnID] != 1 {
			rev2Dump(t, evs)
			t.Fatalf("turn %s (%s) ended %d times", s.TurnID, anchors[s.TurnID], ended[s.TurnID])
		}
		if anchors[s.TurnID] == "task-completed-X" {
			nx++
			if text[s.TurnID] != "H" {
				rev2Dump(t, evs)
				t.Fatalf("X text %q, want its held output", text[s.TurnID])
			}
		}
	}
	if nx != 1 {
		rev2Dump(t, evs)
		t.Fatalf("%d X turns, want 1", nx)
	}
}

// F07 (M-3, L-1): readLoop's next select finds both the owed start and a frame
// (or Frames closed): the owed replay goes first either way. Each iteration is a
// coin flip of the select, so several run.
func TestR12OwedStartBeforeReadyFrame(t *testing.T) {
	for i := range 16 {
		t.Run("frame", func(t *testing.T) {
			ctx, tr, r := r12Handoff(t, fmt.Sprintf("h-r12f-ready-%d", i))
			release := r12ParkLoop(t, tr)
			defer release()
			if _, err := r.Interrupt(ctx); err != nil {
				t.Fatal(err)
			}
			// No promptId: not held, it goes to the turn open when it is read.
			tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"P"}}}}`)
			release()
			evs := collectForWindow(r.Events(), 200*time.Millisecond)
			_ = tr.Detach()
			text := r12Deltas(evs)
			for _, ev := range evs {
				if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.NativeAnchor == "task-completed-X" && text[ts.TurnID] == "HP" {
					return
				}
			}
			rev2Dump(t, evs)
			t.Fatal("X's text is not its held output, then the newer frame")
		})
		t.Run("detach", func(t *testing.T) {
			ctx, tr, r := r12Handoff(t, fmt.Sprintf("h-r12f-detach-%d", i))
			release := r12ParkLoop(t, tr)
			defer release()
			if _, err := r.Interrupt(ctx); err != nil {
				t.Fatal(err)
			}
			_ = tr.Detach()
			release()
			evs := r12Drain(r)
			text := r12Deltas(evs)
			for _, ev := range evs {
				if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.NativeAnchor == "task-completed-X" && text[ts.TurnID] == "H" {
					return
				}
			}
			rev2Dump(t, evs)
			t.Fatal("X's held output lost when Frames closed")
		})
	}
}

// M10: Interrupt owes X; a prompt_complete for X arrives in the next stdout
// frame. After replay, X ends Completed (end_turn), not Cancelled: the
// interrupt settled W, not X.
func TestR12OwedTurnEndIsCompleted(t *testing.T) {
	ctx, tr, r := r12Handoff(t, "h-r12f-m10")
	release := r12ParkLoop(t, tr)
	defer release()
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"task-completed-X","stopReason":"end_turn"}}`)
	release()
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	_ = tr.Detach()
	var xEnd *runtime.TurnEndedEvent
	anchors := map[string]string{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			anchors[e.TurnID] = e.NativeAnchor
		case runtime.TurnEndedEvent:
			if anchors[e.TurnID] == "task-completed-X" {
				cp := e
				xEnd = &cp
			}
		}
	}
	if xEnd == nil {
		rev2Dump(t, evs)
		t.Fatal("owed turn X never ended")
	}
	if xEnd.Status != runtime.TurnCompleted {
		rev2Dump(t, evs)
		t.Fatalf("owed turn X status %s, want Completed (interrupt settled W, X ran to end_turn)", xEnd.Status)
	}
}

// r12FailingWrite fails the armed Write after the test lets it go on.
type r12FailingWrite struct {
	*runtimetest.ReplayTransport
	armed   atomic.Bool
	writing chan struct{}
	gate    chan struct{}
}

func (w *r12FailingWrite) Write(ctx context.Context, p []byte) error {
	if w.armed.CompareAndSwap(true, false) {
		close(w.writing)
		<-w.gate
		return errors.New("write failed")
	}
	return w.ReplayTransport.Write(ctx, p)
}

// F06 (M-3): a wake deferred behind a Send whose write then fails opens its turn
// off readLoop (rollback): its held output is still replayed, in it.
func TestR12RollbackHandsOffHeldWake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rt := handshakeEntries(grokInitResp, grokNewResp)
	tr := &r12FailingWrite{ReplayTransport: rt, writing: make(chan struct{}), gate: make(chan struct{})}
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r12f-rollback"}, nil
	}
	rr, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-h-r12f-rollback", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Detach()
	r := rr.(*acpRunner)
	r11Mark(rt, ctx, t, rr, "__m__")
	tr.armed.Store(true)
	sent := make(chan error, 1)
	go func() {
		_, err := rr.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"})
		sent <- err
	}()
	<-tr.writing
	rt.PushStdoutLine(r8Q("", "", "task-completed-X=x"))
	rt.PushStdoutLine(r8Q("task-completed-X", "x"))
	rt.PushStdoutLine(r8Chunk("task-completed-X", "H"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		held := r.pendingNext != nil && len(r.heldForPendingNext.Updates) == 1
		r.mu.Unlock()
		if held {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("X never deferred with its output held")
		}
		time.Sleep(time.Millisecond)
	}
	close(tr.gate)
	if err := <-sent; err == nil {
		t.Fatal("Send with a failed write succeeded")
	}
	rt.PushStdoutLine(r11FallbackDone("task-completed-X"))
	evs := collectForWindow(rr.Events(), 300*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if anchors[s.TurnID] == "task-completed-X" && text[s.TurnID] == "H" {
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("X's held output not replayed in its turn after the rollback")
}

// L2: replay of an owed start takes longer than Interrupt's confirm timeout
// (consumer not reading Events; replay stalled in testHookReplayHeld). A
// local settle mid-replay must not open a turn that never ends: remaining
// held output would otherwise land in a continuation with no TurnEnded.
func TestR12InterruptDuringSlowReplayEndsEveryTurn(t *testing.T) {
	ctx, tr, r := r12Handoff(t, "h-r12f-slowreplay")
	release := r12ParkLoop(t, tr)
	defer release()

	entered := make(chan struct{})
	gate := make(chan struct{})
	hook := func() {
		close(entered)
		<-gate
	}
	testHookReplayHeld.Store(&hook)
	defer testHookReplayHeld.Store(nil)

	if _, err := r.Interrupt(ctx); err != nil { // W settles, X is owed
		t.Fatal(err)
	}
	release()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("replay never started")
	}
	// Events are unread: the consumer is stuck. Interrupt times out (30 ms)
	// while X's held output is still mid-replay.
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	close(gate)

	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	_ = tr.Detach()
	evs = append(evs, r12Drain(r)...)
	started := map[string]string{}
	ended := map[string]int{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			started[e.TurnID] = e.NativeAnchor
		case runtime.TurnEndedEvent:
			ended[e.TurnID]++
		}
	}
	if len(started) == 0 {
		rev2Dump(t, evs)
		t.Fatal("owed turn X never started")
	}
	for id, anchor := range started {
		if ended[id] != 1 {
			rev2Dump(t, evs)
			t.Fatalf("turn %s (%s) ended %d times; a settle mid-replay opened a turn that never ended", id, anchor, ended[id])
		}
	}
}

// M09: output without a promptId (Agy, generic) that arrives while the next
// turn is owed must join that hold, so replay keeps arrival order (held "H",
// then "P"). Same-frame processLines would otherwise emit P before the replay.
func TestR12UnpromptedOutputWhileOwedKeepsArrivalOrder(t *testing.T) {
	ctx, tr, r := r12Handoff(t, "h-r12f-m09")
	release := r12ParkLoop(t, tr)
	defer release()
	if _, err := r.Interrupt(ctx); err != nil { // W settles, X owed with held "H"
		t.Fatal(err)
	}
	r.handleSessionUpdate([]byte(`{"sessionId":"`+gsid+`","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"P"}}}`), nil)
	release()
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	_ = tr.Detach()
	text := r12Deltas(evs)
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.NativeAnchor == "task-completed-X" {
			if text[ts.TurnID] != "HP" {
				rev2Dump(t, evs)
				t.Fatalf("X text %q, want held output then the unprompted chunk", text[ts.TurnID])
			}
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("owed turn X never started")
}
