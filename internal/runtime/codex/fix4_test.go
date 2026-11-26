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

// Tests for the fourth review round. Each one fails when its fix is undone.
// Error texts are codex 0.172's own, recorded on a real app-server.

// The user interrupts: unread steers are Cancelled (not handed back to be sent
// again). A steer whose result comes after that end is cancelled too.
func TestFix4InterruptCancelsUnreadSteers(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/steer":
			if strings.Contains(string(p), `"late"`) {
				go func(p []byte) {
					<-release
					x.PushStdoutLine(v4steerResult(p, "turn-1"))
				}(append([]byte(nil), p...))
				return
			}
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		case "turn/interrupt":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			x.PushStdoutLine(f3done("turn-1", "interrupted"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "a", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	lateDone := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "late", When: runtime.WhenSteer, ClientMsgID: "s2"})
		lateDone <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(strings.Join(tr.WriteLines(), "\n"), `"late"`) {
		if time.Now().After(deadline) {
			t.Fatal("late steer never written")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-lateDone; err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 100*time.Millisecond)
	for _, id := range []string{"s1", "s2"} {
		if got := v4queueStates(evs, id); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCancelled}) {
			t.Fatalf("%s states = %v (%s)", id, got, eventBrief(evs))
		}
	}
}

// Interrupt marks the turn in the checkpoint: after a restart its unread
// steers are still cancelled, not discarded.
func TestFix4InterruptMarkSurvivesAttach(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/steer":
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		case "turn/interrupt":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "a", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	ictx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, _ = r.Interrupt(ictx)
	collectFor(t, r, 30*time.Millisecond)
	r2, tr2 := f3attach(t, tr, r.State())
	tr2.PushStdoutLine(f3done("turn-1", "interrupted"))
	evs := drainUntil(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if got := v4queueStates(evs, "s1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueCancelled}) {
		t.Fatalf("after attach, s1 states = %v", got)
	}
}

// Codex refuses the steer because its turn is over, and says so before the
// turn's turn/completed is read: "not this turn", not a raw error.
func TestFix4SteerRefusedForEndedTurn(t *testing.T) {
	for _, msg := range []string{
		"no active turn to steer",
		"expected active turn id `turn-1` but found `turn-2`",
	} {
		r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
			if methodOf(p) == "turn/steer" {
				x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"` + msg + `"}}`)
			}
		})
		res, err := r.Send(context.Background(), runtime.TurnInput{Text: "x", When: runtime.WhenSteer, ClientMsgID: "s1"})
		if err != nil || res.Disposition != runtime.DispositionNotThisTurn {
			t.Fatalf("%q: steer = %+v, %v", msg, res, err)
		}
	}
	// Another refusal is an error, not "not this turn".
	r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"input too large"}}`)
		}
	})
	if res, err := r.Send(context.Background(), runtime.TurnInput{Text: "x", When: runtime.WhenSteer}); err == nil {
		t.Fatalf("other refusal = %+v", res)
	}
}

// turn/start refused as not steerable (0.172: -32603, the reason only in the
// message) is busy, and leaves nothing registered.
func TestFix4StartRefusedNotSteerableIsBusy(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	refuse := true
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) != "turn/start" {
			return
		}
		if refuse {
			refuse = false
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32603,"message":"failed to submit turn input: ActiveTurnNotSteerable { turn_kind: Review }"}}`)
			return
		}
		x.PushStdoutLine(f3result(p, "turn-2"))
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("refused start: %v", err)
	}
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("start after a refusal = %+v, %v", res, err)
	}
}

// Send's ctx ends after turn/start is out: the request stays the user's, so
// its turn carries the ClientMsgID when it comes.
func TestFix4StartOutlivesSendCtx(t *testing.T) {
	_, r, tr, _ := openScript(t, context.Background(), nil)
	start := make(chan []byte, 1)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			start <- append([]byte(nil), p...)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("send = %v", err)
	}
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "again"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("second send while the first is out: %v", err)
	}
	p := <-start
	tr.PushStdoutLine(f3result(p, "turn-1"))
	ev := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if ev.ClientMsgID != "c1" || ev.AgentInitiated || ev.TurnID != "turn-1" {
		t.Fatalf("turn = %+v", ev)
	}
}

// A result already in when the caller's ctx ends is returned, not dropped.
func TestFix4ResultBeforeCtxEndIsKept(t *testing.T) {
	_, r, tr, _ := openScript(t, context.Background(), nil)
	rn := r.(*runner)
	var cancel context.CancelFunc
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) != "model/list" {
			return
		}
		key := itoa(rpcIDOf(p))
		x.PushStdoutLine(`{"id":` + key + `,"result":{"data":[{"id":"m1","displayName":"M1"}],"nextCursor":null}}`)
		// The read loop delivers the result, then the caller's ctx ends,
		// all before Write returns: both are ready when call selects.
		for {
			rn.mu.Lock()
			_, waiting := rn.pending[key]
			rn.mu.Unlock()
			if !waiting {
				break
			}
			time.Sleep(time.Millisecond)
		}
		cancel()
	})
	for i := 0; i < 20; i++ {
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		models, err := r.Models(ctx)
		stop()
		if err != nil || len(models) != 1 {
			t.Fatalf("try %d: models = %v, %v", i, models, err)
		}
	}
}

// A steer whose user message comes before its result, sent without a
// ClientMsgID: the message keeps the caller's (empty) id and is an
// interjection; the steer completes once.
func TestFix4SteerItemBeforeResultMessage(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			id := strings.Trim(string(paramsOf(t, []string{string(p)}, "turn/steer")["clientUserMessageId"]), `"`)
			x.PushStdoutLine(v4userItem("turn-1", id, "more"))
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	res, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer})
	if err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(f3done("turn-1", "completed"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if got := v4queueStates(evs, res.MessageID); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCompleted}) {
		t.Fatalf("states = %v", got)
	}
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && (m.ClientMsgID != "" || !m.Interjection) {
			t.Fatalf("steer message = %+v", m)
		}
	}
}

// Usage of a turn that ends after a daemon restart is still reported.
func TestFix4UsageSurvivesAttach(t *testing.T) {
	r, tr := v4busy(t, nil)
	tr.PushStdoutLine(`{"method":"thread/tokenUsage/updated","params":{"threadId":"thr-1","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":10,"outputTokens":5,"totalTokens":15},"modelContextWindow":1000}}}`)
	collectFor(t, r, 50*time.Millisecond)
	r2, tr2 := f3attach(t, tr, r.State())
	tr2.PushStdoutLine(f3done("turn-1", "completed"))
	end := waitEvent(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
	if end.Usage == nil || end.Usage.OutputTokens != 5 {
		t.Fatalf("usage after attach = %+v", end.Usage)
	}
}

// --- surviving mutants of review 4 ---

// M05: a discarded steer's text no longer names a later message without a
// clientId.
func TestFix4DiscardedSteerForgetsText(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "same", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(f3done("turn-1", "completed"))
	drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(f3started("turn-2"))
	tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-2","item":{"type":"userMessage","id":"u2","clientId":null,"content":[{"type":"text","text":"same"}]}}}`)
	m := waitEvent(t, r, func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Role == runtime.RoleUser
	}).(runtime.MessageEvent)
	if m.ClientMsgID != "" {
		t.Fatalf("later message took the discarded steer's id: %+v", m)
	}
}

// M15: the user's turn/start result names a turn that never starts here (a
// compaction ran when the result came), and that turn completes: the send is
// done, the runner is not left starting.
func TestFix4SendClearedWhenItsTurnEnds(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	startLine := make(chan []byte, 1)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			startLine <- append([]byte(nil), p...)
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			start := <-startLine
			x.PushStdoutLine(f3started("turn-c"))
			x.PushStdoutLine(f3result(start, "turn-u"))
			x.PushStdoutLine(f3done("turn-u", "completed"))
			x.PushStdoutLine(f3done("turn-c", "completed"))
		}
	})
	go func() { _, _ = r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}) }()
	for len(startLine) == 0 {
		time.Sleep(2 * time.Millisecond)
	}
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	collectFor(t, r, 50*time.Millisecond)
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("still busy after its turn ended: %s", why)
	}
}

// M30: a tool open at a daemon restart is restored, and settled at turn end.
func TestFix4OpenToolSurvivesAttach(t *testing.T) {
	r, tr := v4busy(t, nil)
	tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"sleep 20","status":"inProgress"}}}`)
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	collectFor(t, r, 30*time.Millisecond)
	r2, tr2 := f3attach(t, tr, r.State())
	tr2.PushStdoutLine(f3done("turn-1", "interrupted"))
	evs := drainUntil(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.ToolUseID == "cmd-1" && c.TurnID == "turn-1" {
			return
		}
	}
	t.Fatalf("open tool not settled after attach: %s", eventBrief(evs))
}

// M43: Interrupt does not answer a card the user is answering right now.
func TestFix4InterruptLeavesCardBeingAnswered(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/interrupt" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			x.PushStdoutLine(f3done("turn-1", "interrupted"))
		}
	})
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":8,"params":{"threadId":"thr-1","turnId":"turn-1","itemId":"cmd-1","command":"ls","cwd":"/home/me/project"}}`)
	opened := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	rn := r.(*runner)
	rn.mu.Lock()
	rn.openIxs[opened.ID].answering = true
	rn.mu.Unlock()
	tr.ResetWrites()
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	for _, l := range tr.WriteLines() {
		if rpcIDOf([]byte(l)) == 8 && methodOf([]byte(l)) == "" {
			t.Fatalf("interrupt answered a card being answered: %s", l)
		}
	}
}

// M49: a failed thread/compact/start leaves no compaction expected: the next
// Send goes out, and its turn is the user's.
func TestFix4FailedCompactExpectsNothing(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"nothing to compact"}}`)
		case "turn/start":
			x.PushStdoutLine(f3started("turn-1"))
			x.PushStdoutLine(f3result(p, "turn-1"))
		}
	})
	if err := r.Compact(ctx, ""); err == nil {
		t.Fatal("compact error lost")
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if ev.ClientMsgID != "c1" || ev.Trigger != runtime.TriggerUser {
		t.Fatalf("turn after a failed compact = %+v", ev)
	}
}

// M54: the process exits with a tool running: it is settled, with its turn.
func TestFix4ExitSettlesOpenTool(t *testing.T) {
	r, tr := v4busy(t, nil)
	tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"sleep 20","status":"inProgress"}}}`)
	tr.PushExit(1, "killed")
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	for _, ev := range evs {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.ToolUseID == "cmd-1" && c.IsError && c.TurnID == "turn-1" {
			return
		}
	}
	t.Fatalf("open tool not settled at exit: %s", eventBrief(evs))
}

// M60: turn/start carries the caller's ClientMsgID as clientUserMessageId,
// which is how Codex tags the turn's user message.
func TestFix4StartSendsClientID(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			x.PushStdoutLine(f3result(p, "turn-1"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	if p := paramsOf(t, tr.WriteLines(), "turn/start"); string(p["clientUserMessageId"]) != `"c1"` {
		t.Fatalf("turn/start params = %v", p)
	}
}

// After a restart only the turn/start result arrives (turn/started not yet):
// the result claims the user's turn, with its ClientMsgID.
func TestFix4RestoredSendClaimedByResult(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	start := make(chan []byte, 1)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			start <- append([]byte(nil), p...)
		}
	})
	sctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, _ = r.Send(sctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1", FromTeam: true})
	p := <-start
	collectFor(t, r, 30*time.Millisecond)
	r2, tr2 := f3attach(t, tr, r.State())
	tr2.PushStdoutLine(f3result(p, "turn-1"))
	ev := waitEvent(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if ev.ClientMsgID != "c1" || ev.AgentInitiated || ev.Prompt != "go" || !ev.FromTeam || ev.TurnID != "turn-1" {
		t.Fatalf("turn claimed by the result after attach = %+v", ev)
	}
	if got := r2.State().ActiveTurnID; got != "turn-1" {
		t.Fatalf("active = %q", got)
	}
}

// One steer more than the table holds is refused before it is written.
func TestFix4SteerCapRefusesUnwritten(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	for i := 0; i < maxStoredSteers; i++ {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "s" + itoa(i), When: runtime.WhenSteer, ClientMsgID: "s" + itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	tr.ResetWrites()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "one more", When: runtime.WhenSteer, ClientMsgID: "x"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("steer over the cap: %v", err)
	}
	if n := len(tr.WriteLines()); n != 0 {
		t.Fatalf("steer over the cap wrote %v", tr.WriteLines())
	}
}

// Steers still waiting for their result count toward the cap.
func TestFix4SteerCapCountsInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, tr := v4busy(t, nil) // turn/steer gets no answer
	for i := 0; i < maxStoredSteers; i++ {
		go func(i int) {
			_, _ = r.Send(ctx, runtime.TurnInput{Text: "s" + itoa(i), When: runtime.WhenSteer, ClientMsgID: "s" + itoa(i)})
		}(i)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		n := 0
		for _, l := range tr.WriteLines() {
			if methodOf([]byte(l)) == "turn/steer" {
				n++
			}
		}
		if n == maxStoredSteers {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d steers written", n)
		}
		time.Sleep(2 * time.Millisecond)
	}
	tr.ResetWrites()
	octx, ocancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer ocancel()
	if _, err := r.Send(octx, runtime.TurnInput{Text: "one more", When: runtime.WhenSteer}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("steer over the cap with steers in flight: %v", err)
	}
	if n := len(tr.WriteLines()); n != 0 {
		t.Fatalf("wrote %v", tr.WriteLines())
	}
}

// After thread/compact/start answers and before the compaction's turn/started,
// Send is busy without writing (Codex would refuse it).
func TestFix4SendBusyWhileCompactionPending(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/compact/start" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	})
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	tr.ResetWrites()
	sctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := r.Send(sctx, runtime.TurnInput{Text: "go"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("send during a pending compaction: %v", err)
	}
	if n := len(tr.WriteLines()); n != 0 {
		t.Fatalf("wrote %v", tr.WriteLines())
	}
}

// What made Send busy goes away without a TurnEnded (a refused turn/start, a
// failed compaction): SessionMetaEvent{Idle: true} tells RuntimeEnv to drain.
func TestFix4IdleWithoutTurnEnd(t *testing.T) {
	ctx := context.Background()
	isIdle := func(ev runtime.Event) bool {
		m, ok := ev.(runtime.SessionMetaEvent)
		return ok && m.Idle != nil && *m.Idle
	}
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32603,"message":"failed to submit turn input: ActiveTurnNotSteerable { turn_kind: Review }"}}`)
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"nothing to compact"}}`)
		}
	})
	collectFor(t, r, 30*time.Millisecond)
	_, _ = r.Send(ctx, runtime.TurnInput{Text: "go"})
	if !slices.ContainsFunc(collectFor(t, r, 50*time.Millisecond), isIdle) {
		t.Fatal("no Idle after a refused turn/start")
	}
	_ = r.Compact(ctx, "")
	if !slices.ContainsFunc(collectFor(t, r, 50*time.Millisecond), isIdle) {
		t.Fatal("no Idle after a failed compaction")
	}
}

// A compaction refused while a turn runs: the session is not idle.
func TestFix4NoIdleWhileTurnRuns(t *testing.T) {
	r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/compact/start" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"busy"}}`)
		}
	})
	_ = r.Compact(context.Background(), "")
	for _, ev := range collectFor(t, r, 50*time.Millisecond) {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.Idle != nil {
			t.Fatalf("Idle while a turn runs: %+v", m)
		}
	}
}

// Rewind reports a full rewrite and nothing else: RuntimeEnv reloads the
// thread with ReadHistory. No turn list is read, no history is re-emitted.
func TestFix4RewindHasNoLiveReplay(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/revert" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	})
	collectFor(t, r, 30*time.Millisecond)
	tr.ResetWrites()
	res, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: "turn-b"}})
	if err != nil || !res.Rewritten {
		t.Fatalf("rewind = %+v, %v", res, err)
	}
	var full bool
	for _, ev := range collectFor(t, r, 80*time.Millisecond) {
		switch e := ev.(type) {
		case runtime.HistoryRewrittenEvent:
			full = e.FullRewrite
		case runtime.MessageEvent, runtime.TurnStartedEvent, runtime.ToolStartedEvent:
			t.Fatalf("history re-emitted on the live stream: %+v", e)
		}
	}
	if !full {
		t.Fatal("no FullRewrite")
	}
	for _, l := range tr.WriteLines() {
		if m := methodOf([]byte(l)); m != "thread/revert" {
			t.Fatalf("rewind wrote %s", l)
		}
	}
}
