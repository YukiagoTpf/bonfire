package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Review round 4 repros. Each one fails on a1c1795.

// The steer's user message reaches the stream before the turn/steer result
// (both are on Codex's one stdout, from different tasks). The steer was read,
// so it must not be reported Discarded at turn end: RuntimeEnv would put it
// back at the head of its queue and send it a second time.
func TestR4SteerItemBeforeResult(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4userItem("turn-1", "s1", "more"))
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	res, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer, ClientMsgID: "s1"})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v, %v", res, err)
	}
	tr.PushStdoutLine(f3done("turn-1", "completed"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	states := v4queueStates(evs, "s1")
	if slices.Contains(states, runtime.QueueDiscarded) {
		t.Fatalf("a steer Codex already read is reported discarded: %v (%s)", states, eventBrief(evs))
	}
}

// A turn/start written just before a daemon crash. The post-write checkpoint
// is the last durable state. After Attach, the result and turn/started arrive:
// the turn is the user's and must carry the ClientMsgID, or RuntimeEnv cannot
// tell the drained entry was sent (runtime.go TurnWhen doc) and sends it again.
func TestR4AttachLosesInFlightTurnStart(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	collectFor(t, r, 30*time.Millisecond)
	tr.ResetWrites()
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _, _ = r.Send(sendCtx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}) }()
	var startLine string
	deadline := time.Now().Add(2 * time.Second)
	for startLine == "" {
		for _, l := range tr.WriteLines() {
			if methodOf([]byte(l)) == "turn/start" {
				startLine = l
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("turn/start never written")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cp := f3lastCheckpoint(t, collectFor(t, r, 80*time.Millisecond))
	r2, tr2 := f3attach(t, tr, cp.State)
	tr2.PushStdoutLine(f3result([]byte(startLine), "turn-1"))
	tr2.PushStdoutLine(f3started("turn-1"))
	ev := waitEvent(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if ev.ClientMsgID != "c1" || ev.AgentInitiated {
		t.Fatalf("user's turn after Attach = %+v", ev)
	}
}

// A tool settled at turn end ("turn ended"), then a daemon restart, then
// Codex's own late item/completed for it: the tool completes twice.
func TestR4SettledToolDuplicatedAcrossAttach(t *testing.T) {
	r, tr := v4busy(t, nil)
	tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"sleep 20","status":"inProgress"}}}`)
	tr.PushStdoutLine(f3done("turn-1", "interrupted"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, collectFor(t, r, 50*time.Millisecond)...)
	cp := f3lastCheckpoint(t, evs)
	r2, tr2 := f3attach(t, tr, cp.State)
	tr2.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"sleep 20","status":"failed","exitCode":130}}}`)
	for _, ev := range collectFor(t, r2, 100*time.Millisecond) {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.ToolUseID == "cmd-1" {
			t.Fatalf("cmd-1 completed again after Attach: %+v", c)
		}
	}
}

// Send(now_if_idle) in the window between thread/compact/start's result and
// the compaction's turn/started. Codex refuses the turn/start with
// activeTurnNotSteerable; that is "busy", which RuntimeEnv retries after the
// turn ends, not a failure that stops the queue.
func TestR4StartRefusedDuringCompactionIsBusy(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		case "turn/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"cannot steer a compact turn","data":{"message":"cannot steer a compact turn","codexErrorInfo":{"activeTurnNotSteerable":{"turnKind":"compact"}}}}}`)
		}
	})
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	_, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"})
	if !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("turn/start refused during compaction: %v (want ErrTurnBusy)", err)
	}
}

// Rewind replays the rewritten transcript on the live stream without turn
// boundaries, while ReadHistory wraps every turn in TurnStarted/TurnEnded.
// The replayed turns carry no NativeAnchor, so RuntimeEnv's TurnID->anchor
// table cannot learn the rewritten history from the stream.
func TestR4RewindReplayHasNoTurnBounds(t *testing.T) {
	t.Skip("fix4 low 3 waits for a decision: RuntimeEnv relies on the live replay after FullRewrite")
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "thread/revert":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		case "thread/turns/list":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"data":[{"id":"turn-a","status":"completed","items":[{"type":"userMessage","id":"u1","clientId":null,"content":[{"type":"text","text":"hi"}]},{"type":"agentMessage","id":"m1","text":"hello"}]}],"nextCursor":null}}`)
		}
	})
	collectFor(t, r, 30*time.Millisecond)
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: "turn-b"}}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 80*time.Millisecond)
	var msgs, starts int
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.MessageEvent:
			msgs++
		case runtime.TurnStartedEvent:
			starts++
		}
	}
	if msgs > 0 && starts == 0 {
		t.Fatalf("rewind replay: %d messages, no TurnStarted (%s)", msgs, eventBrief(evs))
	}
}

// More than maxStoredSteers steers in one turn: the oldest is dropped from
// the table with no QueueEvent, so it never reaches Completed or Discarded.
func TestR4SteerEvictedSilently(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	for i := 0; i <= maxStoredSteers; i++ {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "s" + itoa(i), When: runtime.WhenSteer, ClientMsgID: "s" + itoa(i)})
		// fix4: one more than the table holds is refused unwritten, not evicted.
		if i == maxStoredSteers && errors.Is(err, runtime.ErrTurnBusy) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	tr.PushStdoutLine(f3done("turn-1", "interrupted"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	states := v4queueStates(evs, "s0")
	if !slices.Contains(states, runtime.QueueDiscarded) && !slices.Contains(states, runtime.QueueCompleted) {
		t.Fatalf("steer s0 has no final state: %v", states)
	}
	_ = strings.TrimSpace
}
