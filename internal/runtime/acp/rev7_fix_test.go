package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round-7 targeted tests (acp-fix7): each one fails when one of the reviewer's
// surviving mutations (M1, M2, M4, M5, M6, M16) or one of this round's
// fixes is undone.

// rev7PendingSend starts Send(in) with its session/prompt Write held, and waits
// until the Write is in flight. release lets the Write finish (nil) or fail.
func rev7PendingSend(t *testing.T, ctx context.Context, r runtime.Runner, tr *rev6BlockPromptTransport, in runtime.TurnInput) (release func(error), result func() (*runtime.SendResult, error)) {
	t.Helper()
	tr.arm()
	type out struct {
		res *runtime.SendResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, err := r.Send(ctx, in)
		done <- out{res, err}
	}()
	<-tr.entered
	rel := tr.release
	return func(err error) { rel <- err }, func() (*runtime.SendResult, error) { o := <-done; return o.res, o.err }
}

func rev7TurnStarted(evs []runtime.Event) []runtime.TurnStartedEvent {
	var out []runtime.TurnStartedEvent
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			out = append(out, ts)
		}
	}
	return out
}

// M1: a Grok permission request for the main session while the user's Write is in
// flight (and no foreign wake is known) is the agent working on that prompt: it
// commits the turn, and the card belongs to it.
func TestRev7GrokRequestDuringPendingWriteCommits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewGrokAdapter(), tr, "h-r7-m1")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	release, result := rev7PendingSend(t, ctx, r, tr, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + gsid + `","toolCall":{"toolCallId":"tc-p","title":"rm"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	starts := rev7TurnStarted(evs)
	opened := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	release(nil)
	if _, err := result(); err != nil {
		t.Fatal(err)
	}
	if len(starts) != 1 || starts[0].ClientMsgID != "c-b" || opened.TurnID != starts[0].TurnID {
		t.Fatalf("request during the Write: TurnStarted=%+v, card TurnID=%q; want the user turn started first and owning the card", starts, opened.TurnID)
	}
}

// M2: a Grok tool update for a tool this runner never saw, while the user's Write
// is in flight, is new agent output for that prompt: it commits the turn.
func TestRev7GrokUnknownToolUpdateDuringPendingWriteCommits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewGrokAdapter(), tr, "h-r7-m2")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	release, result := rev7PendingSend(t, ctx, r, tr, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-new","status":"in_progress","title":"ls"}}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	release(nil)
	if _, err := result(); err != nil {
		t.Fatal(err)
	}
	if starts := rev7TurnStarted(evs); len(starts) != 1 || starts[0].ClientMsgID != "c-b" {
		t.Fatalf("TurnStarted = %+v, want the user turn committed by the tool update", starts)
	}
}

// M4: while a user Send's Write is in flight the session is busy: idle release
// would kill the prompt the agent may already be running.
func TestRev7CanIdleReleaseFalseDuringPendingWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-r7-m4")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("idle runner: CanIdleRelease = false (%s)", why)
	}
	release, result := rev7PendingSend(t, ctx, r, tr, runtime.TurnInput{Text: "A"})
	ok, why := r.CanIdleRelease()
	release(nil)
	_, _ = result()
	if ok {
		t.Fatalf("CanIdleRelease = true (%q) while the prompt's Write is in flight", why)
	}
}

// M5: between committing a user turn (under r.mu) and emitting its TurnStarted,
// State() reports the last boundary snapshot, never a state ahead of Events().
func TestRev7StateHidesTurnUntilTurnStartedEmitted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	r0, _ := rev6Open(t, NewAgyAdapter(), base, "h-r7-m5")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r0)
	r := r0.(*acpRunner)

	r.mu.Lock()
	turnID, seq, counter := r.peekUserTurnIdentityLocked()
	p := &pendingUserTurn{rpcID: 99, turnID: turnID, usedSeq: seq, usedCounter: counter, input: runtime.TurnInput{Text: "x"}, done: make(chan struct{})}
	r.pendingUserTurn = p
	if !r.commitPendingUserTurnLocked(p) {
		r.mu.Unlock()
		t.Fatal("commit refused")
	}
	r.mu.Unlock()
	if st := r.State(); st.ActiveTurnID == turnID || rev6InTurn(st) {
		t.Fatalf("State() shows turn %s before its TurnStarted was emitted: %+v", turnID, st.ActiveTurnID)
	}
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.emitMu.Unlock()
	if st := r.State(); st.ActiveTurnID != turnID {
		t.Fatalf("after TurnStarted, State().ActiveTurnID = %q, want %q", st.ActiveTurnID, turnID)
	}
}

// M6: Grok's queue view treats a user Send in flight as holding the slot: when Grok
// lists that prompt in entries and then runs it, it binds to the user turn instead of
// starting a second (agent-initiated) turn for the same prompt.
func TestRev7GrokOwnPromptRunningDuringPendingWriteIsOneTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewGrokAdapter(), tr, "h-r7-m6")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	release, result := rev7PendingSend(t, ctx, r, tr, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-b","text":"B"}]}}`)
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-b","runningKind":"prompt","runningText":"B"}}`)
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	release(nil)
	if _, err := result(); err != nil {
		t.Fatal(err)
	}
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"b"},"_meta":{"promptId":"p-b"}}}}`)
	rev6Reply(base, rev6LastPromptID(t, base))
	evs = append(evs, rev6WaitEnd(t, ctx, r)...)
	starts := rev7TurnStarted(evs)
	if len(starts) != 1 || starts[0].ClientMsgID != "c-b" || starts[0].NativeAnchor != "p-b" {
		t.Fatalf("TurnStarted = %+v, want exactly the user turn, anchored to p-b", starts)
	}
}

// M16: during an Agy session/load, a replayed tool_call_update (Agy marks nothing as
// replay) is history: it must not reach the live event stream.
func TestRev7AgyLoadReplayedToolUpdateNotLive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	upd := func(u string) runtimetest.RecordingEntry {
		return runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":` + u + `}}`}
	}
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: agyInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}`),
		upd(`{"sessionUpdate":"tool_call_update","toolCallId":"old-tool","status":"completed","title":"ls"}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a"}}`),
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{}}`},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r7-m16"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r7-m16", Cwd: "/home/me/proj", ResumeNativeID: "agy-sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	for _, ev := range collectForWindow(r.Events(), 150*time.Millisecond) {
		switch e := ev.(type) {
		case runtime.ToolStartedEvent, runtime.ToolCompletedEvent, runtime.ToolUpdatedEvent, runtime.TurnStartedEvent:
			t.Errorf("replayed tool update re-emitted live: %#v", e)
		}
	}
}

// Round-7 low 13: past the startup bound the oldest live notification is dropped
// and the newest kept (they are state snapshots); agent requests are always kept.
func TestRev7StartupFramesKeepNewest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries := []runtimetest.RecordingEntry{
		{Dir: "out", Line: `{"method":"initialize"}`},
		{Dir: "in", Line: agyInitResp},
		{Dir: "out", Line: `{"method":"session/new"}`},
	}
	total := maxStartupFrames + 10
	for i := 1; i <= total; i++ {
		entries = append(entries, runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"usage_update","used":%d,"size":1048576}}}`, i)})
	}
	entries = append(entries, runtimetest.RecordingEntry{Dir: "in", Line: agyNewResp})
	tr := runtimetest.NewReplayTransport(entries...)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r7-l13"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r7-l13", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	rev6WaitStartupCheckpoint(t, ctx, r)
	var p adapterState
	if err := json.Unmarshal(r.State().AdapterState, &p); err != nil {
		t.Fatal(err)
	}
	if p.ContextTokens != uint64(total) {
		t.Fatalf("context tokens after %d startup usage updates = %d, want the newest (%d)", total, p.ContextTokens, total)
	}
}

// Round-7 #1: Grok replays both scheduled_task_created and scheduled_task_deleted
// on load; a deleted loop is not re-announced live and must not keep the process.
// (Tracking follows the live re-announce, which grok sends only for loops it
// re-armed, so replayed created/deleted pairs never pin a session.)
func TestRev7GrokLoadDeletedLoopNotPinned(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	replay := func(kind, extra string) runtimetest.RecordingEntry {
		return runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"_x.ai/session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"` + kind + `","task_id":"loop-1"` + extra + `},"_meta":{"isReplay":true}}}`}
	}
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		replay("scheduled_task_created", `,"prompt":"tick","human_schedule":"every 1 minute"`),
		replay("scheduled_task_deleted", `,"reason":"deleted"`),
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"background_tasks","tasks":[]}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokNewResp},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r7-loopdel"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r7-loopdel", Cwd: "/home/me/proj", ResumeNativeID: gsid})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	collectForWindow(r.Events(), 100*time.Millisecond)
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s) for a session whose only loop was deleted", why)
	}
}

// Round-7 #4 (Agy): with a schedule that can wake the agent on its own, output that
// arrives while a user Send's Write is in flight cannot be told from the wake's: it
// is handled as idle output and does not start the user's turn.
func TestRev7AgyWakeOutputDuringPendingWriteStaysIdle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-r7-agywake")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "schedule it"}); err != nil {
		t.Fatal(err)
	}
	base.PushStdoutLine(agySchedToolCall("tc-sched", ""))
	rev6Reply(base, rev6LastPromptID(t, base))
	rev6WaitEnd(t, ctx, r)

	release, result := rev7PendingSend(t, ctx, r, tr, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
	agyIdleWake(base, "WAKE_1")
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		n, ok := ev.(runtime.NoticeEvent)
		return ok && n.NoticeKind == "wakeup"
	})
	if starts := rev7TurnStarted(evs); len(starts) != 0 {
		t.Fatalf("wake output during the Write started %+v", starts)
	}
	release(nil)
	if res, err := result(); err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send: %+v %v", res, err)
	}
}

// Round-7 #4 (Grok): output that belongs to something else than the user's prompt in
// flight does not commit it: a foreign wake Grok reported running, an agent-generated
// prompt (task-completed-, subagent-completed-).
func TestRev7GrokForeignOutputDuringPendingWriteDoesNotCommit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before string // optional frame pushed first
		pid    string
	}{
		{"running_foreign_wake", `{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-wake-9","runningKind":"prompt","runningText":"scheduled check","entries":[]}}`, "loop-wake-9"},
		{"task_completed_wake", "", "task-completed-x1"},
		{"subagent_completed_wake", "", "subagent-completed-y1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			base := handshakeEntries(grokInitResp, grokNewResp)
			tr := newRev6Block(base)
			r, _ := rev6Open(t, NewGrokAdapter(), tr, "h-r7-foreign-"+tc.name)
			defer base.Detach()
			rev6WaitStartupCheckpoint(t, ctx, r)

			release, result := rev7PendingSend(t, ctx, r, tr, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
			if tc.before != "" {
				base.PushStdoutLine(tc.before)
			}
			base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"not yours"},"_meta":{"promptId":"` + tc.pid + `"}}}}`)
			evs := collectForWindow(r.Events(), 120*time.Millisecond)
			release(nil)
			if _, err := result(); err != nil {
				t.Fatal(err)
			}
			for _, ts := range rev7TurnStarted(evs) {
				if ts.ClientMsgID == "c-b" {
					t.Fatalf("output of %s committed the user's prompt before its Write returned", tc.pid)
				}
			}
		})
	}
}

// Round-7 low 13: during a Grok load only _meta.isReplay marks replay; a live chunk
// arriving meanwhile (a re-armed loop's subagent) is dispatched, not dropped.
func TestRev7GrokLoadLiveChunkDispatched(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old"}},"_meta":{"isReplay":true}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"child-loop-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"LOOP_TICK"}}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokNewResp},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r7-livechunk"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r7-livechunk", Cwd: "/home/me/proj", ResumeNativeID: gsid})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	var live, replayed bool
	for _, ev := range collectForWindow(r.Events(), 150*time.Millisecond) {
		if d, ok := ev.(runtime.TextDeltaEvent); ok {
			live = live || d.Delta == "LOOP_TICK"
			replayed = replayed || d.Delta == "old"
		}
	}
	if !live || replayed {
		t.Fatalf("live chunk dispatched=%v, replayed chunk re-emitted=%v", live, replayed)
	}
}
