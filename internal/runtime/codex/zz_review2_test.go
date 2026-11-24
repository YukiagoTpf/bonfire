package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func rpcIDOf(p []byte) int {
	var m struct {
		ID int `json:"id"`
	}
	_ = json.Unmarshal(p, &m)
	return m.ID
}

func methodOf(p []byte) string {
	var m struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal(p, &m)
	return m.Method
}

func countTurns(evs []runtime.Event) (starts, ends int) {
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		}
	}
	return
}

func drainClosed(t *testing.T, r runtime.Runner, d time.Duration) []runtime.Event {
	t.Helper()
	var out []runtime.Event
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-timer.C:
			t.Fatalf("events did not close; got %s", eventBrief(out))
		}
	}
}

// R2-1: StreamExit during a turn must settle the active turn (events.go
// SessionClosedEvent doc: "settle open tools, non-surviving/open interactions,
// and any active turn").
func TestR2CrashLeavesTurnOpen(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			id := rpcIDOf(p)
			tr.PushStdoutLine(`{"id":` + itoa(id) + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	transport.PushExit(1, "killed")
	evs := drainClosed(t, r, 2*time.Second)
	_, ends := countTurns(evs)
	if ends != 1 {
		t.Fatalf("crash mid-turn: TurnEnded count after TurnStarted = %d (events %s)", ends, eventBrief(evs))
	}
}

// R2-2: Interrupt must wait for turn/completed (or report Unconfirmed).
func TestR2InterruptReturnsBeforeTurnEnds(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		id := itoa(rpcIDOf(p))
		switch methodOf(p) {
		case "turn/start":
			tr.PushStdoutLine(`{"id":` + id + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
		case "turn/interrupt":
			// Real order (testdata/interrupt.jsonl): {} first, turn/completed later.
			// Here the turn never completes (e.g. a wedged tool).
			tr.PushStdoutLine(`{"id":` + id + `,"result":{}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	start := time.Now()
	res, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	busy := r.State().ActiveTurnID
	_, sendErr := r.Send(ctx, runtime.TurnInput{Text: "next"})
	if !res.Unconfirmed {
		t.Fatalf("Interrupt returned confirmed after %v with no turn/completed; ActiveTurnID=%q; next Send err=%v", took, busy, sendErr)
	}
}

// R2-3: the checkpoint emitted for the thread/start response frame is taken
// before applyThread sets Ref; nothing re-checkpoints after Ref is set.
func TestR2OpenCheckpointMissingRef(t *testing.T) {
	bad := 0
	const n = 30
	var attachErr error
	for i := 0; i < n; i++ {
		ctx := context.Background()
		_, r, tr, _ := openScript(t, ctx, nil)
		evs := collectFor(t, r, 50*time.Millisecond)
		var last *runtime.CheckpointEvent
		for _, ev := range evs {
			if cp, ok := ev.(runtime.CheckpointEvent); ok {
				c := cp
				last = &c
			}
		}
		if last == nil {
			t.Fatal("no checkpoint after Open")
		}
		if last.State.Ref.NativeID == "" {
			bad++
			_ = tr.Detach()
			tr2 := tr.ResumeFrom(last.State.LastSeq)
			_, attachErr = New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, last.State)
		}
	}
	if bad > 0 {
		t.Fatalf("%d/%d opens: last checkpoint after Open has empty Ref; Attach from it: %v", bad, n, attachErr)
	}
}

// R2-4: Send's ctx ends after turn/started was claimed -> synthetic
// TurnEnded{Failed}; the real turn/completed then adds a second TurnEnded.
func TestR2SendCtxCancelDoubleTurnEnd(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			// notification before the response (both orders occur on the wire)
			tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "go"})
		done <- err
	}()
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("send err = %v", err)
	}
	transport.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"completed","error":null}}}`)
	evs = append(evs, collectFor(t, r, 200*time.Millisecond)...)
	starts, ends := countTurns(evs)
	if starts != ends {
		t.Fatalf("starts=%d ends=%d (%s)", starts, ends, eventBrief(evs))
	}
}

// R2-5: each mcpServer/startupStatus/updated emits McpServers with ONE entry,
// which per SessionMetaEvent docs replaces the whole list.
func TestR2McpStatusReplacesList(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(`{"method":"mcpServer/startupStatus/updated","params":{"threadId":"thr-1","name":"docs","status":"ready","error":null}}`)
	transport.PushStdoutLine(`{"method":"mcpServer/startupStatus/updated","params":{"threadId":"thr-1","name":"github","status":"starting","error":null}}`)
	var last []runtime.McpServerStatus
	seen := 0
	for _, ev := range collectFor(t, r, 200*time.Millisecond) {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.McpServers != nil {
			last = m.McpServers
			seen++
		}
	}
	if seen == 2 && len(last) != 2 {
		t.Fatalf("final McpServers list = %+v; server %q dropped", last, "docs")
	}
}

// R2-6: network policy amendments (allow / deny) come out as two unlabeled options.
func TestR2NetworkAmendmentOptionsIndistinguishable(t *testing.T) {
	opts := permissionOptions([]byte(`["accept",{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.com","action":"allow"}}},{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.com","action":"deny"}}},"cancel"]`))
	if opts[1].Label == opts[2].Label && opts[1].Kind == opts[2].Kind {
		t.Fatalf("allow/deny network options look identical: %+v / %+v", opts[1], opts[2])
	}
}

// R2-7: after Rewind replay, an old plan item flips planPending and Caps.Questions.
func TestR2RewindReplayFlipsPlanState(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"thread/revert"}`,
		`{"id":3,"result":{"thread":{"id":"thr-1"}}}`,
		`OUT {"id":4,"method":"thread/turns/list"}`,
		`{"id":4,"result":{"data":[{"id":"turn-1","status":"completed","items":[{"type":"plan","id":"p-old","text":"old plan"}]}],"nextCursor":null}}`,
	)
	_, r, _, _ := openScript(t, ctx, lines)
	if r.Caps().Questions {
		t.Fatal("precondition")
	}
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "turn-2"}}); err != nil {
		t.Fatal(err)
	}
	if r.Caps().Questions {
		t.Fatalf("replaying history turned Caps.Questions on (default mode session)")
	}
}

// R2-8: Send(WhenAfterTurn) registers the queue entry without a checkpoint.
func TestR2EnqueueNoCheckpoint(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"turn/start"}`,
		`{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`,
		`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`,
		`OUT {"id":4,"method":"thread/queue/add"}`,
		`{"id":4,"result":{"queuedSubmission":{"id":"q-1"}}}`,
	)
	_, r, _, _ := openScript(t, ctx, lines)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "run"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenAfterTurn, ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 200*time.Millisecond)
	sawQueued := false
	sawCPWithQueue := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			sawQueued = true
		case runtime.CheckpointEvent:
			if sawQueued && strings.Contains(string(e.State.AdapterState), `"q-1"`) {
				sawCPWithQueue = true
			}
		}
	}
	if !sawCPWithQueue {
		t.Fatalf("no checkpoint after the queue entry was registered: %s", eventBrief(evs))
	}
}

// R2-9: completed subagent tasks are never dropped from AdapterState.
func TestR2BgTasksGrowForever(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	for i := 0; i < 200; i++ {
		id := "agent-" + itoa(i)
		transport.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"t","item":{"type":"subAgentActivity","id":"sa-` + itoa(i) + `","kind":"started","agentThreadId":"` + id + `","agentPath":"/root/explorer-` + itoa(i) + `"}}}`)
	}
	collectFor(t, r, 300*time.Millisecond)
	size := len(r.State().AdapterState)
	if size > 8<<10 {
		t.Fatalf("AdapterState = %d bytes after 200 finished subagents", size)
	}
}

// R2-10: reject note is written as decision.message, which is not in
// CommandExecutionRequestApprovalResponse (only {decision}). Show the bytes.
func TestR2RejectMessageFieldNotInSchema(t *testing.T) {
	_, r, tr, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr-1","turnId":"t1","itemId":"exec-1","command":"curl x","availableDecisions":["accept","cancel"]}}`)
	o := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	tr.ResetWrites()
	if err := r.Respond(context.Background(), o.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "cancel", Message: "use wget instead"}}); err != nil {
		t.Fatal(err)
	}
	wrote := strings.Join(tr.WriteLines(), "\n")
	t.Logf("AllowRejectMessage=%v wrote %s", o.Permission.AllowRejectMessage, wrote)
	if o.Permission == nil || o.Permission.AllowRejectMessage {
		t.Fatalf("AllowRejectMessage = %v, want false", o.Permission)
	}
	if strings.Contains(wrote, "use wget") || strings.Contains(wrote, `"message"`) {
		t.Fatalf("reject note is not in the approval schema but was written: %s", wrote)
	}
}

// R2-11: an off-frame checkpoint racing Detach can persist exited=true,
// close_reason=detached; Attach from it closes a live session.
func TestR2DetachRaceCheckpointsDetached(t *testing.T) {
	hits := 0
	for i := 0; i < 300 && hits == 0; i++ {
		_, r, tr, _ := openScript(t, context.Background(), nil)
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = r.Reconfigure(context.Background(), runtime.SessionOptions{CollaborationMode: runtime.CollaborationPlan})
			}
		}()
		time.Sleep(time.Duration(i%7) * 100 * time.Microsecond)
		_ = tr.Detach()
		var bad *runtime.CheckpointEvent
		for ev := range r.Events() {
			if cp, ok := ev.(runtime.CheckpointEvent); ok && strings.Contains(string(cp.State.AdapterState), `"close_reason":"detached"`) {
				c := cp
				bad = &c
			}
		}
		close(stop)
		if bad != nil {
			hits++
			tr2 := tr.ResumeFrom(bad.State.LastSeq)
			r2, err := New().Attach(context.Background(), runtimetest.NewFakeHost(t), tr2, bad.State)
			if err != nil {
				t.Fatal(err)
			}
			var last runtime.Event
			for ev := range r2.Events() {
				last = ev
			}
			t.Fatalf("iteration %d: checkpoint persisted exited/detached; Attach on a live holder ended with %#v", i, last)
		}
	}
}

// R2-12: startTurn emits TurnStarted from the caller goroutine after the
// response; the read loop can emit the turn's first items before it.
func TestR2TurnStartedOrderRace(t *testing.T) {
	bad := 0
	const n = 300
	for i := 0; i < n; i++ {
		_, r, _, transport := openScript(t, context.Background(), nil)
		transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
			if methodOf(p) == "turn/start" {
				tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
				tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
				tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"go"}]}}}`)
			}
		})
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
			t.Fatal(err)
		}
		evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
		for _, ev := range evs {
			if m, ok := ev.(runtime.MessageEvent); ok && m.TurnID == "turn-1" {
				bad++
				break
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d/%d runs: turn-1 MessageEvent before its TurnStartedEvent", bad, n)
	}
}

// R2-13: abandonCall rolls nextRPC back after a failed Write. When the
// failure's outcome is unknown (client.ErrAnswerBehindOutput: holder may have
// taken the bytes), the late reply for the old request is delivered to the
// next call that reuses the id.
func TestR2RPCIDReuseAfterUnknownWrite(t *testing.T) {
	ctx := context.Background()
	_, r, tr, transport := openScript(t, ctx, nil)
	tr.FailNextWrite(errors.New("answer behind output (outcome unknown)"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err == nil {
		t.Fatal("precondition: write should fail")
	}
	var modelListID int
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "model/list" {
			modelListID = rpcIDOf(p)
			id := itoa(modelListID)
			// late reply to the turn/start that the holder did accept
			tr.PushStdoutLine(`{"id":` + id + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"id":` + id + `,"result":{"data":[{"id":"gpt-x","displayName":"X","isDefault":true}]}}`)
		}
	})
	models, err := r.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if modelListID == 3 && len(models) == 0 {
		t.Fatalf("model/list reused id %d of the failed turn/start and got its reply: models=%v", modelListID, models)
	}
}

// R2-14: Rewind replays items through onItem(done=true); tools come out as
// ToolCompleted with no ToolStarted (historyEvents emits both).
func TestR2RewindReplayToolsOrphanCompleted(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"thread/revert"}`,
		`{"id":3,"result":{"thread":{"id":"thr-1"}}}`,
		`OUT {"id":4,"method":"thread/turns/list"}`,
		`{"id":4,"result":{"data":[{"id":"turn-1","status":"completed","items":[{"type":"userMessage","id":"u1","clientId":null,"content":[{"type":"text","text":"hi"}]},{"type":"commandExecution","id":"cmd-1","command":"ls","status":"completed","exitCode":0,"aggregatedOutput":"a"}]}],"nextCursor":null}}`,
	)
	_, r, _, _ := openScript(t, ctx, lines)
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "turn-2"}}); err != nil {
		t.Fatal(err)
	}
	started, completed := 0, 0
	for _, ev := range collectFor(t, r, 200*time.Millisecond) {
		switch ev.(type) {
		case runtime.ToolStartedEvent:
			started++
		case runtime.ToolCompletedEvent:
			completed++
		}
	}
	if completed != started {
		t.Fatalf("replayed tool: started=%d completed=%d", started, completed)
	}
}
