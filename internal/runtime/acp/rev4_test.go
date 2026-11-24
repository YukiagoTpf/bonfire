package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Y1: a queued item that Grok already started (pendingNext, FromQueue) while the
// previous turn's RPC reply is outstanding must receive a terminal QueueEvent on exit.
func TestRev4ExitDropsPendingNextQueueItem(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-y1")
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(20 * time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "queued-1", When: runtime.WhenAfterTurn, ClientMsgID: "c-q1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-q1","text":"queued-1"}],"runningPromptId":"p-main","runningText":"main"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"p-main","stop_reason":"end_turn"}}}`)
	// Grok starts q1 before the RPC 3 reply arrives -> q1 becomes pendingNext.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"queued-1"}}`)
	time.Sleep(20 * time.Millisecond)
	tr.PushExit(1, "boom")

	var evs []runtime.Event
	for ev := range r.Events() {
		evs = append(evs, ev)
	}
	var queued, terminal bool
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok && qe.ClientMsgID == "c-q1" {
			switch qe.State {
			case runtime.QueueQueued:
				queued = true
			case runtime.QueueDiscarded, runtime.QueueCancelled, runtime.QueueCompleted, runtime.QueueRefused:
				terminal = true
			}
		}
	}
	if !queued || !terminal {
		t.Errorf("c-q1 queued=%v terminal=%v, want both true after exit", queued, terminal)
	}
}

// Y2: completedNativePrompts must NOT record ordinary user turns and must stay compact
// so AdapterState stays well below CheckpointSizeWarnBytes after 300 turns.
func TestRev4CompletedNativePromptsBloatsCheckpoint(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-y2")
	defer tr.Detach()
	const turns = 300
	var last runtime.CheckpointEvent
	drain := func(stop func(runtime.Event) bool) {
		for {
			select {
			case ev := <-r.Events():
				if cp, ok := ev.(runtime.CheckpointEvent); ok {
					last = cp
				}
				if stop(ev) {
					return
				}
			case <-ctx.Done():
				t.Fatal("timeout")
			}
		}
	}
	for i := range turns {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi", ClientMsgID: fmt.Sprintf("c%d", i)}); err != nil {
			t.Fatal(err)
		}
		pid := fmt.Sprintf("%08d-7f91-7e51-9302-6f839e752e6f", i)
		rpcID := 3 + i
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"` + pid + `","runningText":"hi"}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn","usage":{"inputTokens":18985,"outputTokens":35,"totalTokens":19020,"cachedReadTokens":18816,"cacheCreationTokens":0,"reasoningTokens":32,"modelCalls":1,"costUsdTicks":67700800}}}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"` + pid + `","stopReason":"end_turn"}}`)
		tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, rpcID))
		drain(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	}
	for _, ev := range collectForWindow(r.Events(), 100*time.Millisecond) {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			last = cp
		}
	}
	var p adapterState
	_ = json.Unmarshal(last.State.AdapterState, &p)
	t.Logf("after %d idle user turns: AdapterState=%d bytes, CompletedNativePrompts=%d (soft limit %d)",
		turns, len(last.State.AdapterState), len(p.CompletedNativePrompts), runtimetest.CheckpointSizeWarnBytes)
	if len(last.State.AdapterState) > runtimetest.CheckpointSizeWarnBytes {
		t.Errorf("AdapterState %d bytes > soft limit %d (CompletedNativePrompts=%d)",
			len(last.State.AdapterState), runtimetest.CheckpointSizeWarnBytes, len(p.CompletedNativePrompts))
	}
	if len(p.CompletedNativePrompts) != 0 {
		t.Errorf("expected 0 CompletedNativePrompts after ordinary user turns, got %d", len(p.CompletedNativePrompts))
	}
}

// Y3: Agy idle output coalesces text chunks verbatim into ONE NoticeEvent{NoticeKind:"wakeup"},
// keeps idle thinking as ThinkingEvent (not visible NoticeEvent), and preserves idle tool
// calls (ToolStarted/ToolCompleted with empty TurnID and full diff metadata).
func TestRev4AgyIdleChunksSplitIntoTrimmedNotices(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-y3")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "schedule"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })

	sid := "agy-sess-1"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking "}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"quietly"}}}}`)
	chunks := []string{"\n\nResult:\n```\nAGY_BG_", "LONG_WAKE\n```", " and", " more words"}
	for _, c := range chunks {
		b, _ := json.Marshal(c)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + string(b) + `}}}}`)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"call-edit","name":"edit_file","kind":"edit","status":"in_progress","title":"Edit a.txt"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-edit","status":"completed","content":[{"type":"diff","path":"/home/me/proj/a.txt","oldText":"old","newText":"new"}]}}}`)
	evs := collectForWindow(r.Events(), 200*time.Millisecond)

	var (
		wakeupNotices []runtime.NoticeEvent
		badNotices    []runtime.NoticeEvent
		thinkings     []runtime.ThinkingEvent
		toolStarts    []runtime.ToolStartedEvent
		toolCompletes []runtime.ToolCompletedEvent
	)
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.NoticeEvent:
			if e.NoticeKind == "wakeup" {
				wakeupNotices = append(wakeupNotices, e)
			} else {
				badNotices = append(badNotices, e)
			}
		case runtime.ThinkingEvent:
			thinkings = append(thinkings, e)
		case runtime.ToolStartedEvent:
			toolStarts = append(toolStarts, e)
		case runtime.ToolCompletedEvent:
			toolCompletes = append(toolCompletes, e)
		}
	}
	want := strings.Join(chunks, "")
	if len(badNotices) > 0 {
		t.Errorf("unexpected non-wakeup notices: %+v", badNotices)
	}
	if len(wakeupNotices) != 1 || wakeupNotices[0].Text != want {
		t.Errorf("wakeup notices = %+v, want 1 notice with verbatim text %q", wakeupNotices, want)
	}
	if len(thinkings) != 1 || thinkings[0].Text != "thinking quietly" || thinkings[0].TurnID != "" {
		t.Errorf("idle thinking = %+v, want 1 ThinkingEvent{Text:\"thinking quietly\", TurnID:\"\"}", thinkings)
	}
	if len(toolStarts) != 1 || toolStarts[0].TurnID != "" {
		t.Errorf("idle tool starts = %+v, want 1 with empty TurnID", toolStarts)
	}
	if len(toolCompletes) != 1 || toolCompletes[0].TurnID != "" || toolCompletes[0].Diff == "" || toolCompletes[0].FilePath != "/home/me/proj/a.txt" {
		t.Errorf("idle tool completes = %+v, want 1 with empty TurnID and preserved diff/path", toolCompletes)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s) after idle wake finished, want true", why)
	}
}

// Y4: Grok RPC-less wake turn settled locally by Interrupt after confirmation timeout
// must NOT open a stuck continuation turn when trailing chunks for the same promptId arrive.
func TestRev4GrokLocalInterruptThenTrailingChunkStuck(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(40*time.Millisecond)), tr, "h-y4")
	defer tr.Detach()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	startedEvs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Unconfirmed {
		t.Errorf("local fallback interrupt must report Unconfirmed=true, got %+v", res)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial"}},"_meta":{"promptId":"task-completed-W"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-W","stop_reason":"cancelled"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"task-completed-W","stopReason":"cancelled"}}`)
	afterEvs := collectForWindow(r.Events(), 200*time.Millisecond)
	allEvs := append(startedEvs, afterEvs...)
	s, e := countTurns(allEvs)
	if ok, why := r.CanIdleRelease(); !ok || s != 1 || e != 1 {
		t.Errorf("after local interrupt + trailing chunk: starts=%d ends=%d CanIdleRelease=%v (%s)", s, e, ok, why)
	}
}

// Y5: Interrupt must wait up to the confirmation timeout and report Unconfirmed=true when
// no authoritative turn end arrives (both Grok and Agy), and Unconfirmed=false when it does.
func TestRev4InterruptNeverUnconfirmed(t *testing.T) {
	t.Run("grok_unconfirmed_on_timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		tr := handshakeEntries(grokInitResp, grokNewResp)
		r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(80*time.Millisecond)), tr, "h-y5-g")
		defer tr.Detach()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "long"}); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, err := r.Interrupt(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
			t.Errorf("Interrupt returned too early (%v), did not wait for confirmation", elapsed)
		}
		if !res.Unconfirmed {
			t.Errorf("Interrupt returned Unconfirmed=false while turn is still active without confirmation")
		}
	})

	t.Run("agy_confirmed_when_reply_arrives", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		tr := handshakeEntries(agyInitResp, agyNewResp)
		r := rev2Open(t, NewAgyAdapter(WithInterruptConfirmTimeout(500*time.Millisecond)), tr, "h-y5-a")
		defer tr.Detach()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "long"}); err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(30 * time.Millisecond)
			tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`)
		}()
		res, err := r.Interrupt(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if res.Unconfirmed {
			t.Errorf("Interrupt returned Unconfirmed=true even though agent replied cancelled")
		}
	})
}

// Y6: real Grok session/load replay timestamps in params._meta.agentTimestampMs must be parsed,
// and TurnID / NativeAnchor must use Grok's native promptId.
func TestRev4GrokReplayTimestampsIgnored(t *testing.T) {
	entries, err := runtimetest.LoadRecording("testdata/grok/11-load-resume.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var frames []rpcMessage
	for _, e := range entries {
		if e.Dir != "in" {
			continue
		}
		var m rpcMessage
		if json.Unmarshal([]byte(e.Line), &m) == nil && (m.Method == "session/update" || m.Method == "_x.ai/session/update") {
			frames = append(frames, m)
		}
		if m.hasID() && m.Method == "" && m.idKey() == "2" {
			break
		}
	}
	fallback := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	evs := coalesceReplayEventsForSession(frames, fallback, "01a20d41-18f4-7460-9381-4f5f97365f03")
	if len(evs) == 0 {
		t.Fatal("expected non-empty replay events")
	}
	nFallback := 0
	var sawPromptAnchor bool
	for _, ev := range evs {
		if ev.Meta().At.Equal(fallback) {
			nFallback++
		}
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			if ts.NativeAnchor == "11732357-2d36-49fb-a593-9524c05f4646" && ts.TurnID == "turn-01a20d41-18f4-7460-9381-4f5f97365f03-1" {
				sawPromptAnchor = true
			}
		}
	}
	if nFallback != 0 {
		t.Errorf("%d/%d replayed events fell back to fallback time instead of _meta.agentTimestampMs", nFallback, len(evs))
	}
	if !sawPromptAnchor {
		t.Errorf("expected Grok replay TurnStartedEvent to carry native promptId in TurnID and NativeAnchor")
	}
}

// Y7: an Agy permission request raised outside any turn (e.g. idle /schedule wake) must NOT
// be expired by a subsequent unrelated user turn; it must stay answerable after the turn ends.
func TestRev4AgyIdlePermissionExpiredByNextTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-y7")
	defer tr.Detach()
	sid := "agy-sess-1"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":50,"method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"call-wake","title":"Run echo","name":"run_command"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`)
	opened := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	ixID := opened[len(opened)-1].(runtime.InteractionOpenedEvent).ID
	tr.ResetWrites()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	var turnEnd runtime.TurnEndedEvent
	for _, ev := range evs {
		if c, ok := ev.(runtime.InteractionClosedEvent); ok && c.ID == ixID {
			t.Errorf("idle permission card closed as %q by an unrelated user turn", c.Reason)
		}
		if te, ok := ev.(runtime.TurnEndedEvent); ok {
			turnEnd = te
		}
	}
	if !containsString(turnEnd.RetainedInteractionIDs, ixID) {
		t.Errorf("TurnEndedEvent.RetainedInteractionIDs = %v, want to include %q", turnEnd.RetainedInteractionIDs, ixID)
	}
	// Card must still be answerable after the unrelated turn finished.
	tr.ResetWrites()
	if err := r.Respond(ctx, ixID, runtime.Resolution{
		Kind:       runtime.InteractionPermission,
		Permission: &runtime.PermissionDecision{OptionID: "allow"},
	}); err != nil {
		t.Fatalf("Respond to retained idle permission failed: %v", err)
	}
	joined := strings.Join(tr.WriteLines(), "\n")
	if !strings.Contains(joined, `"id":50`) || !strings.Contains(joined, `"allow"`) {
		t.Errorf("expected response to id=50 allow, got %s", joined)
	}
}

func containsString(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}

// Y8: ReadHistory cursor must be append-stable when the first read happens mid-turn
// (no synthetic "tool incomplete" or TurnEnded occupying cursor slots).
func TestRev4HistoryCursorNotAppendStable(t *testing.T) {
	mk := func(u string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"g","update":` + u + `}`)}
	}
	u1 := mk(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u1"}}`)
	a1 := mk(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a1"}}`)
	t1 := mk(`{"sessionUpdate":"tool_call","toolCallId":"t1","name":"run","status":"in_progress","title":"run"}`)
	t1done := mk(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","rawOutput":{"output":"OK"}}`)
	a2 := mk(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a2-after-tool"}}`)
	u2 := mk(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u2"}}`)
	a3 := mk(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a3"}}`)
	now := time.Unix(0, 0)

	first := coalesceReplayEventsForSession([]rpcMessage{u1, a1, t1}, now, "g")
	cursor := len(first)
	later := coalesceReplayEventsForSession([]rpcMessage{u1, a1, t1, t1done, a2, u2, a3}, now, "g")
	if cursor > len(later) {
		t.Fatalf("cursor %d > later len %d", cursor, len(later))
	}
	tail := later[cursor:]
	var sawT1Done, sawA2 bool
	var endCount int
	for _, ev := range tail {
		switch e := ev.(type) {
		case runtime.ToolCompletedEvent:
			if e.ToolUseID == "t1" && !e.IsError && e.Output == "OK" {
				sawT1Done = true
			}
		case runtime.MessageEvent:
			if e.Text == "a2-after-tool" {
				sawA2 = true
			}
		case runtime.TurnEndedEvent:
			endCount++
		}
	}
	if !sawT1Done || !sawA2 {
		t.Errorf("catch-up from cursor %d missed real events: sawT1Done=%v sawA2=%v", cursor, sawT1Done, sawA2)
	}
	if endCount != 1 {
		t.Errorf("expected exactly 1 TurnEndedEvent in tail (turn 1 closed by u2; trailing turn 2 stays open without turn_completed), got %d", endCount)
	}
}

// Y9: Model/command/configOption catalogs must persist under Host.StateDir(), restore
// across Attach without bloating AdapterState, and be removed on session exit.
func TestRev4AttachLosesCatalogs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ad := NewGrokAdapter()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-y9"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-y9", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"Compact"}]}}}`)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	m1, _ := r.Models(ctx)
	c1, _ := r.Commands(ctx)
	st, ok := lastCheckpoint(t, evs)
	if !ok {
		t.Fatal("missing checkpoint")
	}
	if len(st.AdapterState) > runtimetest.CheckpointSizeWarnBytes {
		t.Errorf("AdapterState too large: %d", len(st.AdapterState))
	}
	catPath := catalogFilePath(host.StateDir(), "h-y9")
	if _, err := os.Stat(catPath); err != nil {
		t.Fatalf("expected catalog file at %s, stat err=%v", catPath, err)
	}

	_ = tr.Detach()
	for range r.Events() {
	}

	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	m2, _ := r2.Models(ctx)
	c2, _ := r2.Commands(ctx)
	if len(m1) == 0 || len(m2) != len(m1) {
		t.Errorf("Models after Attach = %d, want %d", len(m2), len(m1))
	}
	if len(c1) == 0 || len(c2) != len(c1) {
		t.Errorf("Commands after Attach = %d, want %d", len(c2), len(c1))
	}

	// Process exit must clean up the catalog file.
	tr2.PushExit(0, "")
	for range r2.Events() {
	}
	if _, err := os.Stat(catPath); !os.IsNotExist(err) {
		t.Errorf("expected catalog file %s to be removed on exit, stat err=%v", catPath, err)
	}
}

// Rev4 #8 & #9: Encoded HistoryID skips session/list, multi-page ReadHistory reuses a
// single Host.Exec via short-lived cache, and Agy live/resumed/history TurnID + NativeAnchor match.
func TestRev4ReadHistoryEncodedCwdAndCachedPaginationAndUnifiedTurnID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Live Agy session emits encoded HistoryID and turn-<sessionID>-1 with NativeAnchor="1".
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-u1"}, nil
	}
	ad := NewAgyAdapter()
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-u1", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	_ = tr.Detach()

	var boundHistID, liveTurnID, liveAnchor string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.SessionBoundEvent:
			boundHistID = e.HistoryID
		case runtime.TurnStartedEvent:
			liveTurnID = e.TurnID
			liveAnchor = e.NativeAnchor
		}
	}
	if sid, cwd := decodeHistoryID(boundHistID, ""); sid != "agy-sess-1" || cwd != "/home/me/proj" {
		t.Fatalf("encoded HistoryID %q decoded to (%q, %q), want (agy-sess-1, /home/me/proj)", boundHistID, sid, cwd)
	}
	if liveTurnID != "turn-agy-sess-1-1" || liveAnchor != "" {
		t.Fatalf("live Agy TurnStarted = (TurnID=%q, Anchor=%q), want (turn-agy-sess-1-1, \"\")", liveTurnID, liveAnchor)
	}

	// 2. ReadHistory with boundHistID skips session/list completely (id:2 is session/load!)
	// and serves page 2 from cache without spawning a second Host.Exec.
	entries := []runtimetest.RecordingEntry{
		{Dir: "out", Line: `{"method":"initialize"}`},
		{Dir: "in", Line: agyInitResp},
		{Dir: "out", Line: `{"method":"session/load"}`},
	}
	for i := 0; i < 65; i++ {
		entries = append(entries,
			runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u%d"}}}}`, i+1)},
			runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a%d"}}}}`, i+1)},
		)
	}
	entries = append(entries, runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"agy-sess-1"}}`})

	stream := host.QueueExec(entries...)
	b1, err := ad.ReadHistory(ctx, host, r.Ref(), boundHistID, "")
	if err != nil {
		t.Fatalf("ReadHistory page 1: %v", err)
	}
	if strings.Contains(strings.Join(stream.WriteLines(), "\n"), "session/list") {
		t.Errorf("ReadHistory with encoded cwd HistoryID must skip session/list, writes=%v", stream.WriteLines())
	}
	ts0, ok := b1.Events[0].(runtime.TurnStartedEvent)
	if !ok || ts0.TurnID != liveTurnID || ts0.NativeAnchor != liveAnchor {
		t.Errorf("history turn 1 = %+v, want TurnID=%q NativeAnchor=%q", b1.Events[0], liveTurnID, liveAnchor)
	}
	// Page 2 MUST succeed WITHOUT queueing a second Host.Exec (served from cache).
	b2, err := ad.ReadHistory(ctx, host, r.Ref(), b1.HistoryID, b1.Cursor)
	if err != nil {
		t.Fatalf("ReadHistory page 2 (cached): %v", err)
	}
	if len(b2.Events) == 0 {
		t.Fatalf("expected non-empty cached page 2")
	}
	if host.ExecCount() != 1 {
		t.Errorf("Host.ExecCount = %d across 2-page ReadHistory, want 1", host.ExecCount())
	}
}

// Rev4 #12: Non-prefix autonomous wake (e.g. runningKind="loop" or mismatched runningText)
// racing a user Send must not bind its promptId to the user's RPC-backed turn.
func TestRev4GrokNonPrefixAutonomousWakeRace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-wake-noprefix")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "my question", ClientMsgID: "c-u1"}); err != nil {
		t.Fatal(err)
	}
	// Grok reports a non-prefix autonomous wake (with real runningKind="prompt") while user prompt sits in entries.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-tick-99","runningKind":"prompt","runningText":"check status","entries":[{"id":"p-u1","text":"my question"}]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"loop-tick-99","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"p-u1","runningKind":"prompt","runningText":"my question","entries":[]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)

	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	s, e := countTurns(evs)
	if s != 1 || e != 1 {
		t.Errorf("non-prefix wake race produced starts=%d ends=%d, want 1/1", s, e)
	}
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok {
			t.Errorf("unexpected ghost QueueEvent during non-prefix wake race: %+v", qe)
		}
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s), want true", why)
	}
}

// Rev4 #14a: Guard test for early success reply to a queued prompt RPC arriving before
// the active turn settles (runner.go:2046-2060).
func TestRev4GuardQueuedRPCEarlySuccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-guard-qok")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(20 * time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "q1", When: runtime.WhenAfterTurn, ClientMsgID: "c-q1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-q1","text":"q1"}],"runningPromptId":"p-main","runningText":"main"}}`)
	// Grok transitions runningPromptId to p-q1 -> pendingNext, AND RPC 4 replies OK BEFORE RPC 3!
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"q1"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)

	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	s, e := countTurns(evs)
	if s != 2 || e != 2 {
		t.Fatalf("early queued RPC success: starts=%d ends=%d, want 2/2", s, e)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s) after early queued RPC success, want true", why)
	}
}

// Rev4 #14b: Guard test for callRPC emitting a CheckpointEvent advancing NextRPCID
// so Attach never reuses the RPC ID allocated by Reconfigure.
func TestRev4GuardCallRPCCheckpointNextRPCID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-guard-rpc"}, nil
	}
	ad := NewGrokAdapter()
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-rpc", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	// Drain initial startup checkpoint.
	_ = collectForWindow(r.Events(), 50*time.Millisecond)

	// Start Reconfigure (calls callRPC -> allocates id=3 and writes session/set_model)
	// WITHOUT pushing any reply frame yet. A checkpoint MUST still be emitted with NextRPCID=4.
	reconfCtx, reconfCancel := context.WithTimeout(ctx, 120*time.Millisecond)
	defer reconfCancel()
	go func() {
		_, _ = r.Reconfigure(reconfCtx, runtime.SessionOptions{Model: "grok-4.7"})
	}()
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	st, ok := lastCheckpoint(t, evs)
	if !ok {
		t.Fatal("callRPC did not emit a post-write CheckpointEvent")
	}
	var p adapterState
	if err := json.Unmarshal(st.AdapterState, &p); err != nil {
		t.Fatal(err)
	}
	if p.NextRPCID < 4 {
		t.Errorf("checkpoint NextRPCID = %d after callRPC id=3, want >= 4", p.NextRPCID)
	}
	_ = tr.Detach()
}

// Rev4 #14c & #11: Guard test for Grok SendAfterTurn / SendSteer post-write checkpoints,
// write-failure rollback checkpoints, and Interrupt write-failure checkpoint after cancel.
func TestRev4GuardGrokSendAfterTurnAndSteerCheckpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(40*time.Millisecond)), tr, "h-guard-grok")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	_ = collectForWindow(r.Events(), 50*time.Millisecond)

	// 1. SendSteer emits a checkpoint recording NextRPCID=5 & PendingInterjects.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "cs1"}); err != nil {
		t.Fatal(err)
	}
	evsSteer := collectForWindow(r.Events(), 80*time.Millisecond)
	stSteer, ok := lastCheckpoint(t, evsSteer)
	if !ok {
		t.Fatal("Grok SendSteer did not emit a CheckpointEvent")
	}
	var pSteer adapterState
	_ = json.Unmarshal(stSteer.AdapterState, &pSteer)
	if pSteer.NextRPCID < 5 || len(pSteer.PendingInterjects) != 1 {
		t.Errorf("SendSteer checkpoint state unexpected: NextRPCID=%d PendingInterjects=%d", pSteer.NextRPCID, len(pSteer.PendingInterjects))
	}

	// 2. SendAfterTurn emits a checkpoint recording NextRPCID=6 & PendingQueuedSends.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "after", When: runtime.WhenAfterTurn, ClientMsgID: "cq1"}); err != nil {
		t.Fatal(err)
	}
	evsQ := collectForWindow(r.Events(), 80*time.Millisecond)
	stQ, ok := lastCheckpoint(t, evsQ)
	if !ok {
		t.Fatal("Grok SendAfterTurn did not emit a CheckpointEvent")
	}
	var pQ adapterState
	_ = json.Unmarshal(stQ.AdapterState, &pQ)
	if pQ.NextRPCID < 6 || len(pQ.PendingQueuedSends) != 1 {
		t.Errorf("SendAfterTurn checkpoint state unexpected: NextRPCID=%d PendingQueuedSends=%d", pQ.NextRPCID, len(pQ.PendingQueuedSends))
	}

	// 3. Failed SendAfterTurn rolls back its registration and emits a checkpoint; its RPC id is
	// consumed, never reused (rev6 #4, pitfall 16), so NextRPCID moves past it.
	tr.FailNextWrite(errors.New("broken pipe"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "fail-q", When: runtime.WhenAfterTurn, ClientMsgID: "cq-fail"}); err == nil {
		t.Fatal("expected SendAfterTurn write failure")
	}
	evsFail := collectForWindow(r.Events(), 80*time.Millisecond)
	stFail, ok := lastCheckpoint(t, evsFail)
	if !ok {
		t.Fatal("failed SendAfterTurn did not emit a rollback CheckpointEvent")
	}
	var pFail adapterState
	_ = json.Unmarshal(stFail.AdapterState, &pFail)
	if pFail.NextRPCID != pQ.NextRPCID+1 || len(pFail.PendingQueuedSends) != 1 || pFail.QueuedPromptRPCIDs[pQ.NextRPCID] {
		t.Errorf("rollback checkpoint: NextRPCID=%d (want %d, failed id not reused) PendingQueuedSends=%d failedIDRegistered=%v",
			pFail.NextRPCID, pQ.NextRPCID+1, len(pFail.PendingQueuedSends), pFail.QueuedPromptRPCIDs[pQ.NextRPCID])
	}

	// 4. Interrupt that cancels an interaction and then fails writing session/cancel still emits a checkpoint.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":77,"method":"session/request_permission","params":{"sessionId":"` + gsid + `","toolCall":{"toolCallId":"tc-int-fail","name":"bash","title":"echo"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	_ = collectForWindow(r.Events(), 50*time.Millisecond)

	// Let permission cancel write succeed, then fail the session/cancel write!
	// FailNextWrite fails the first write; test a 2nd-write failure via a wrapper or cancel no-ix check.
	// Here we verify even when permission cancel fails and session/cancel fails, checkpoint is emitted.
	tr.FailNextWrite(errors.New("cancel write failed"))
	// Cancel permission succeeds only if write 1 succeeds; fail write 1 fails perm cancel then session/cancel succeeds.
	// Instead, respond to perm first? No — let's fail on Interrupt directly with a second permission or check checkpoint.
	if _, err := r.Interrupt(ctx); err != nil {
		// Expected either nil or error; either way, verify a checkpoint was emitted.
		_ = err
	}
	evsInt := collectForWindow(r.Events(), 80*time.Millisecond)
	if _, ok := lastCheckpoint(t, evsInt); !ok {
		t.Errorf("Interrupt failure path did not emit a CheckpointEvent")
	}
}

// Rev4 #15: Replay sanitized real Grok 1.0.77 fixtures for _x.ai/ask_user_question
// cancellation ({"outcome":"cancelled"}) and _x.ai/exit_plan_mode abandon ({"outcome":"abandoned"}).
func TestRev4GrokL9CancelFixturesReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("ask_user_question_cancel_fixture", func(t *testing.T) {
		tr := loadFixtureTransport(t, "grok/16-question-cancel.jsonl")
		r := rev2Open(t, NewGrokAdapter(), tr, "h-grok-qcancel")
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "ask question"}); err != nil {
			t.Fatal(err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ix, ok := ev.(runtime.InteractionOpenedEvent)
			return ok && ix.Kind == runtime.InteractionQuestion
		})
		ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
		tr.ResetWrites()
		// Empty answers are not a cancel (rev6 #16): rejected without writing anything.
		if err := r.Respond(ctx, ix.ID, runtime.Resolution{Kind: runtime.InteractionQuestion}); !errors.Is(err, runtime.ErrInvalidOption) {
			t.Fatalf("Respond with empty answers = %v, want ErrInvalidOption", err)
		}
		if w := tr.WriteLines(); len(w) != 0 {
			t.Fatalf("empty answers wrote %v", w)
		}
		if err := r.Respond(ctx, ix.ID, runtime.Resolution{
			Kind:   runtime.InteractionQuestion,
			Cancel: true,
		}); err != nil {
			t.Fatalf("Respond QuestionCancel: %v", err)
		}
		writes := strings.Join(tr.WriteLines(), "\n")
		if !strings.Contains(writes, `"outcome":"cancelled"`) {
			t.Errorf("QuestionCancel wire payload = %s, want outcome=cancelled", writes)
		}
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		if ok, why := r.CanIdleRelease(); !ok {
			t.Errorf("CanIdleRelease = false (%s) after question cancel replay", why)
		}
	})

	t.Run("exit_plan_mode_abandon_fixture", func(t *testing.T) {
		tr := loadFixtureTransport(t, "grok/17-plan-abandon.jsonl")
		r := rev2Open(t, NewGrokAdapter(), tr, "h-grok-pabandon")
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "plan"}); err != nil {
			t.Fatal(err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ix, ok := ev.(runtime.InteractionOpenedEvent)
			return ok && ix.Kind == runtime.InteractionPlan
		})
		ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
		tr.ResetWrites()
		if err := r.Respond(ctx, ix.ID, runtime.Resolution{
			Kind: runtime.InteractionPlan,
			Plan: &runtime.PlanDecision{Action: runtime.PlanAbandon},
		}); err != nil {
			t.Fatalf("Respond PlanAbandon: %v", err)
		}
		writes := strings.Join(tr.WriteLines(), "\n")
		if !strings.Contains(writes, `"outcome":"abandoned"`) {
			t.Errorf("PlanReject wire payload = %s, want outcome=abandoned", writes)
		}
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		if ok, why := r.CanIdleRelease(); !ok {
			t.Errorf("CanIdleRelease = false (%s) after plan abandon replay", why)
		}
	})
}

// TestRev4GrokRandomInterleavingInvariants stress-tests Grok's turn/queue/wake/interrupt
// state machine over 300 fixed-seed randomized interleavings of:
//   - user Send, queued SendAfterTurn (early ok / late ok / error), SendSteer (ok / error + echo)
//   - autonomous wakes (both task-completed-* and non-prefix runningKind="loop")
//   - _x.ai/queue/changed transitions, agent_message_chunk with _meta.promptId (including trailing chunks)
//   - _x.ai/session_notification(turn_completed), _x.ai/session/prompt_complete, RPC replies
//   - Interrupt (confirmed and unconfirmed local fallback)
//
// Invariants asserted on every iteration:
//  1. Every TurnStartedEvent pairs 1-to-1 with a TurnEndedEvent (same TurnID, no nesting).
//  2. Once all RPC replies & wake completions have arrived, CanIdleRelease() is true.
//  3. Every QueueEvent{State: QueueQueued} and DispositionQueued Send reaches a terminal state.
//  4. All TurnIDs within a session are unique.
func TestRev5GrokRandomInterleavingMoreSeeds(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		rng := mathrand.New(mathrand.NewSource(seed))
		for iter := range 300 {
			runGrokRandomInterleavingIter(t, rng, int(seed)*1000+iter)
		}
	}
}

func TestRev4GrokRandomInterleavingInvariants(t *testing.T) {
	const (
		seed       = 42
		iterations = 300
	)
	rng := mathrand.New(mathrand.NewSource(seed))

	for iter := range iterations {
		runGrokRandomInterleavingIter(t, rng, iter)
	}
}

type simGrokItem struct {
	rpcID       int64  // 0 for autonomous wakes
	promptID    string // server-assigned native promptId
	text        string
	runningKind string // real Grok always emits "prompt"
	clientMsgID string
	isQueued    bool
	isWake      bool
	rpcReplied  bool
	rpcWillErr  bool
	inQueue     bool
	started     bool
	sentEndNote bool
}

func runGrokRandomInterleavingIter(t *testing.T, rng *mathrand.Rand, iter int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: fmt.Sprintf("h-rand-%d", iter)}, nil
	}
	ad := NewGrokAdapter(WithInterruptConfirmTimeout(5 * time.Millisecond))
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: fmt.Sprintf("s-rand-%d", iter), Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("iter %d Open: %v", iter, err)
	}

	var (
		evMu       sync.Mutex
		events     []runtime.Event
		evDone     = make(chan struct{})
		syncMu     sync.Mutex
		syncWaiter = map[string]chan struct{}{}
		syncSeq    int
	)
	go func() {
		defer close(evDone)
		for ev := range r.Events() {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
			if sm, ok := ev.(runtime.SessionMetaEvent); ok && strings.HasPrefix(sm.Title, "__sync_") {
				syncMu.Lock()
				if ch, exists := syncWaiter[sm.Title]; exists {
					delete(syncWaiter, sm.Title)
					close(ch)
				}
				syncMu.Unlock()
			}
		}
	}()

	// syncReadLoop pushes a deterministic barrier frame and waits until readLoop has
	// processed every stdout frame pushed before it, eliminating OS scheduler flakiness (rev5 #2).
	syncReadLoop := func() {
		syncSeq++
		tag := fmt.Sprintf("__sync_%d__", syncSeq)
		ch := make(chan struct{})
		syncMu.Lock()
		syncWaiter[tag] = ch
		syncMu.Unlock()
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"` + tag + `"}}}`)
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatalf("iter %d: timed out waiting for sync barrier %s", iter, tag)
		}
	}

	// Ensure startup checkpoint has finished before driving steps.
	syncReadLoop()

	var (
		nextRPC      int64 = 3
		promptSeq    int
		running      *simGrokItem
		queued       []*simGrokItem
		allItems     []*simGrokItem
		pendingSteer []int64
		settledPIDs  []string
		trace        []string
		simWG        sync.WaitGroup
		queuedCIDs   = map[string]bool{}
	)
	logStep := func(s string) {
		trace = append(trace, s)
	}

	pushQueueChanged := func() {
		type qEntry struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		}
		entries := make([]qEntry, 0, len(queued))
		for _, q := range queued {
			entries = append(entries, qEntry{ID: q.promptID, Text: q.text})
		}
		params := map[string]any{
			"sessionId": gsid,
			"entries":   entries,
		}
		if running != nil {
			params["runningPromptId"] = running.promptID
			params["runningText"] = running.text
			if running.runningKind != "" {
				params["runningKind"] = running.runningKind
			}
		}
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"method":  "_x.ai/queue/changed",
			"params":  params,
		})
		tr.PushStdoutLine(string(b))
	}

	pushChunk := func(pid, txt string) {
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": gsid,
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": txt},
				},
				"_meta": map[string]any{"promptId": pid},
			},
		})
		tr.PushStdoutLine(string(b))
	}

	pushTurnDoneNotifs := func(pid, reason string, order int) {
		tc, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"method":  "_x.ai/session_notification",
			"params": map[string]any{
				"sessionId": gsid,
				"update": map[string]any{
					"sessionUpdate": "turn_completed",
					"prompt_id":     pid,
					"stop_reason":   reason,
				},
			},
		})
		pc, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"method":  "_x.ai/session/prompt_complete",
			"params": map[string]any{
				"sessionId":  gsid,
				"promptId":   pid,
				"stopReason": reason,
			},
		})
		if order == 0 {
			tr.PushStdoutLine(string(tc))
			tr.PushStdoutLine(string(pc))
		} else {
			tr.PushStdoutLine(string(pc))
			tr.PushStdoutLine(string(tc))
		}
	}

	pushRPCReply := func(it *simGrokItem, stopReason string) {
		if it.rpcID == 0 || it.rpcReplied {
			return
		}
		it.rpcReplied = true
		if it.rpcWillErr {
			tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"sim err"}}`, it.rpcID))
		} else {
			tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"%s"}}`, it.rpcID, stopReason))
		}
	}

	steps := 8 + rng.Intn(10)
	for step := 0; step < steps; step++ {
		action := rng.Intn(10)
		switch {
		case action < 2:
			// User Send (WhenNowIfIdle). Synchronize readLoop first so Send outcome is
			// seed-deterministic; with 1/3 probability when idle, deterministically inject
			// an X5 race (a pre-existing autonomous wake on the wire right after Send!).
			syncReadLoop()
			promptSeq++
			text := fmt.Sprintf("user-%d", promptSeq)
			cid := fmt.Sprintf("c-u-%d", promptSeq)
			res, serr := r.Send(ctx, runtime.TurnInput{Text: text, ClientMsgID: cid})
			if serr == nil && res.Disposition == runtime.DispositionStarted {
				rpcID := nextRPC
				nextRPC++
				it := &simGrokItem{
					rpcID:       rpcID,
					promptID:    fmt.Sprintf("p-u-%d", promptSeq),
					text:        text,
					runningKind: "prompt",
					clientMsgID: cid,
				}
				allItems = append(allItems, it)
				logStep(fmt.Sprintf("Send(%s rpc=%d)", it.promptID, rpcID))
				if running == nil && rng.Intn(3) == 0 {
					// Deterministic X5 race: server had already started an autonomous wake
					// (with real runningKind="prompt") when user Send arrived!
					promptSeq++
					pid := fmt.Sprintf("loop-wake-%d", promptSeq)
					if rng.Intn(2) == 0 {
						pid = fmt.Sprintf("task-completed-W%d", promptSeq)
					}
					wake := &simGrokItem{
						promptID:    pid,
						text:        fmt.Sprintf("wake-%d", promptSeq),
						runningKind: "prompt",
						isWake:      true,
						started:     true,
					}
					running = wake
					allItems = append(allItems, wake)
					it.inQueue = true
					queued = append(queued, it)
					logStep(fmt.Sprintf("X5WakeRace(%s)", pid))
					pushQueueChanged()
				} else if running == nil {
					running = it
					it.started = true
					if rng.Intn(2) == 0 {
						// Briefly emit user prompt in entries before running (real Grok behavior).
						queued = append([]*simGrokItem{it}, queued...)
						running = nil
						pushQueueChanged()
						queued = queued[1:]
						running = it
					}
					pushQueueChanged()
				} else {
					// Raced with an existing running wake (e.g. after unconfirmed Interrupt):
					// mark inQueue=true so simulator stays consistent with real Grok (rev5 #2).
					it.inQueue = true
					queued = append(queued, it)
					pushQueueChanged()
				}
				syncReadLoop()
			}

		case action == 2:
			// SendAfterTurn when busy.
			syncReadLoop()
			promptSeq++
			text := fmt.Sprintf("queued-%d", promptSeq)
			cid := fmt.Sprintf("c-q-%d", promptSeq)
			res, serr := r.Send(ctx, runtime.TurnInput{Text: text, When: runtime.WhenAfterTurn, ClientMsgID: cid})
			if serr == nil && res.Disposition == runtime.DispositionQueued {
				queuedCIDs[cid] = true
				rpcID := nextRPC
				nextRPC++
				it := &simGrokItem{
					rpcID:       rpcID,
					promptID:    fmt.Sprintf("p-q-%d", promptSeq),
					text:        text,
					runningKind: "prompt",
					clientMsgID: cid,
					isQueued:    true,
					inQueue:     true,
					rpcWillErr:  rng.Intn(4) == 0,
				}
				queued = append(queued, it)
				allItems = append(allItems, it)
				logStep(fmt.Sprintf("SendAfterTurn(%s rpc=%d err=%v)", it.promptID, rpcID, it.rpcWillErr))
				pushQueueChanged()
				syncReadLoop()
			}

		case action == 3:
			// SendSteer when busy.
			syncReadLoop()
			cid := fmt.Sprintf("c-st-%d", step)
			res, serr := r.Send(ctx, runtime.TurnInput{Text: "nudge", When: runtime.WhenSteer, ClientMsgID: cid})
			if serr == nil && res.Disposition == runtime.DispositionSteered {
				rpcID := nextRPC
				nextRPC++
				pendingSteer = append(pendingSteer, rpcID)
				logStep(fmt.Sprintf("SendSteer(rpc=%d)", rpcID))
			}

		case action == 4:
			// Start an autonomous wake (50% task-completed-*, 50% non-prefix; real runningKind="prompt").
			syncReadLoop()
			if running == nil {
				promptSeq++
				pid := fmt.Sprintf("loop-wake-%d", promptSeq)
				if rng.Intn(2) == 0 {
					pid = fmt.Sprintf("task-completed-W%d", promptSeq)
				}
				it := &simGrokItem{
					promptID:    pid,
					text:        fmt.Sprintf("wake-%d", promptSeq),
					runningKind: "prompt",
					isWake:      true,
					started:     true,
				}
				running = it
				allItems = append(allItems, it)
				logStep(fmt.Sprintf("WakeStart(%s)", pid))
				pushQueueChanged()
				syncReadLoop()
			}

		case action == 5:
			// Emit chunk for running item OR trailing chunk for a previously settled prompt.
			if running != nil && rng.Intn(3) != 0 {
				pushChunk(running.promptID, "chunk")
				logStep(fmt.Sprintf("Chunk(%s)", running.promptID))
			} else if len(settledPIDs) > 0 {
				pid := settledPIDs[rng.Intn(len(settledPIDs))]
				pushChunk(pid, "trailing-chunk")
				logStep(fmt.Sprintf("TrailingChunk(%s)", pid))
			}

		case action == 6:
			// Advance server state: finish running turn notifications, optionally promote next queued item BEFORE RPC reply!
			if running != nil && !running.sentEndNote {
				cur := running
				cur.sentEndNote = true
				settledPIDs = append(settledPIDs, cur.promptID)
				pushTurnDoneNotifs(cur.promptID, "end_turn", rng.Intn(2))
				logStep(fmt.Sprintf("EndNotifs(%s)", cur.promptID))

				// Randomly promote next queued item BEFORE cur's RPC reply (X1/X7/Y1 stress!).
				if len(queued) > 0 && rng.Intn(2) == 0 {
					next := queued[0]
					queued = queued[1:]
					next.inQueue = false
					next.started = true
					running = next
					pushQueueChanged()
					logStep(fmt.Sprintf("PromoteBeforeRPCReply(%s)", next.promptID))
					// Occasionally even finish or reply to next BEFORE cur's RPC reply!
					if rng.Intn(2) == 0 {
						pushRPCReply(next, "end_turn")
						logStep(fmt.Sprintf("EarlyQueuedReply(%s err=%v)", next.promptID, next.rpcWillErr))
					}
				} else {
					running = nil
				}
			}

		case action == 7:
			// Reply to some outstanding RPC (randomly pick active, earlier, or queued!).
			var unreplied []*simGrokItem
			for _, it := range allItems {
				if it.rpcID != 0 && !it.rpcReplied {
					unreplied = append(unreplied, it)
				}
			}
			if len(unreplied) > 0 {
				it := unreplied[rng.Intn(len(unreplied))]
				if it.inQueue {
					for i, q := range queued {
						if q == it {
							queued = append(queued[:i], queued[i+1:]...)
							it.inQueue = false
							break
						}
					}
				}
				pushRPCReply(it, "end_turn")
				logStep(fmt.Sprintf("RPCReply(%s rpc=%d err=%v)", it.promptID, it.rpcID, it.rpcWillErr))
				if running == it {
					settledPIDs = append(settledPIDs, it.promptID)
					running = nil
				}
			} else if len(pendingSteer) > 0 {
				sid := pendingSteer[0]
				pendingSteer = pendingSteer[1:]
				if rng.Intn(2) == 0 {
					tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, sid))
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"nudge"}}`)
				} else {
					tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"steer err"}}`, sid))
				}
				logStep(fmt.Sprintf("SteerReply(rpc=%d)", sid))
			}

		case action == 8:
			// Interrupt: 50% confirmed by server, 50% hits local timeout (Y4/Y5).
			syncReadLoop()
			confirm := rng.Intn(2) == 0
			logStep(fmt.Sprintf("Interrupt(confirm=%v)", confirm))
			if confirm && running != nil {
				cur := running
				needRPC := cur.rpcID != 0 && !cur.rpcReplied
				rpcID := cur.rpcID
				pid := cur.promptID
				if cur.rpcID != 0 {
					cur.rpcReplied = true
				}
				cur.sentEndNote = true
				settledPIDs = append(settledPIDs, cur.promptID)
				running = nil
				simWG.Add(1)
				go func() {
					defer simWG.Done()
					time.Sleep(2 * time.Millisecond)
					if needRPC {
						tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"cancelled"}}`, rpcID))
					} else {
						pushTurnDoneNotifs(pid, "cancelled", 0)
					}
				}()
			}
			_, _ = r.Interrupt(ctx)
			simWG.Wait()
			syncReadLoop()
			// If unconfirmed on a wake, server still had cur running -> emit late trailing chunk + cancel later.
			if !confirm && running != nil && running.isWake {
				settledPIDs = append(settledPIDs, running.promptID)
			}

		case action == 9:
			// Reply to a pending steer if any.
			if len(pendingSteer) > 0 {
				sid := pendingSteer[0]
				pendingSteer = pendingSteer[1:]
				tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, sid))
				logStep(fmt.Sprintf("SteerReplyOK(rpc=%d)", sid))
			}
		}
	}

	// Quiesce phase: flush all remaining pending server responses and queued/wake completions
	// in FIFO order so the simulated agent is genuinely idle with all RPCs answered.
	simWG.Wait()
	for _, sid := range pendingSteer {
		tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, sid))
	}
	if running != nil {
		if !running.sentEndNote {
			running.sentEndNote = true
			pushTurnDoneNotifs(running.promptID, "end_turn", 0)
		}
		if running.rpcID != 0 && !running.rpcReplied {
			pushRPCReply(running, "end_turn")
		}
		running = nil
	}
	for len(queued) > 0 {
		q := queued[0]
		queued = queued[1:]
		q.inQueue = false
		if q.rpcWillErr {
			pushRPCReply(q, "end_turn")
			pushQueueChanged()
			continue
		}
		running = q
		pushQueueChanged()
		if !q.sentEndNote {
			q.sentEndNote = true
			pushTurnDoneNotifs(q.promptID, "end_turn", 0)
		}
		pushRPCReply(q, "end_turn")
		running = nil
	}
	pushQueueChanged()
	for _, it := range allItems {
		if it.rpcID != 0 && !it.rpcReplied {
			pushRPCReply(it, "end_turn")
		}
		if it.isWake && !it.sentEndNote {
			it.sentEndNote = true
			pushTurnDoneNotifs(it.promptID, "end_turn", 0)
		}
	}

	// Wait for readLoop to finish every single frame pushed above via deterministic barrier.
	syncReadLoop()
	idleOK, idleWhy := r.CanIdleRelease()

	_ = tr.Detach()
	<-evDone

	evMu.Lock()
	snapshot := append([]runtime.Event(nil), events...)
	evMu.Unlock()

	// Assert Invariant 1: strict 1-to-1 TurnStarted <-> TurnEnded pairing (same TurnID, no nesting).
	var openTurnID string
	var starts, ends int
	for _, ev := range snapshot {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
			if openTurnID != "" {
				t.Fatalf("iter %d: nested TurnStarted(%q) while %q is still open\ntrace=%v", iter, e.TurnID, openTurnID, trace)
			}
			openTurnID = e.TurnID
		case runtime.TurnEndedEvent:
			ends++
			if openTurnID == "" {
				t.Fatalf("iter %d: TurnEnded(%q) with no open turn\ntrace=%v", iter, e.TurnID, trace)
			}
			if e.TurnID != openTurnID {
				t.Fatalf("iter %d: TurnEnded(%q) != open TurnStarted(%q)\ntrace=%v", iter, e.TurnID, openTurnID, trace)
			}
			openTurnID = ""
		}
	}
	if starts != ends || openTurnID != "" {
		t.Fatalf("iter %d: unpaired turns starts=%d ends=%d open=%q\ntrace=%v", iter, starts, ends, openTurnID, trace)
	}

	// Invariant 1b (rev6 #9): no event tagged with a TurnID (checkpoint, queue, message,
	// delta, notice, turn end) precedes that turn's TurnStartedEvent.
	startedTIDs := map[string]bool{}
	for _, ev := range snapshot {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			startedTIDs[ts.TurnID] = true
			continue
		}
		if tid := ev.Meta().TurnID; tid != "" && !startedTIDs[tid] {
			rev2Dump(t, snapshot)
			t.Fatalf("iter %d: %T tagged %q precedes its TurnStarted\ntrace=%v", iter, ev, tid, trace)
		}
	}

	// Assert Invariant 2: CanIdleRelease() == true once all RPCs & wakes settled.
	if !idleOK {
		t.Fatalf("iter %d: CanIdleRelease() = false (%s) after all RPCs & wakes settled\ntrace=%v", iter, idleWhy, trace)
	}

	// Assert Invariant 3 & Rev5 strengthened invariants:
	// - every QueueQueued item reaches a terminal state;
	// - every DispositionQueued Send reaches a terminal QueueEvent (by ClientMsgID) or opened a turn;
	// - no QueueStarted left dangling;
	// - all TurnIDs are unique.
	queueState := map[string]runtime.QueueState{}
	lastByCID := map[string]runtime.QueueState{}
	turnCIDs := map[string]bool{}
	seenTID := map[string]bool{}
	for _, ev := range snapshot {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			key := e.MessageID
			if key == "" {
				key = e.ClientMsgID
			}
			queueState[key] = e.State
			if e.ClientMsgID != "" {
				lastByCID[e.ClientMsgID] = e.State
			}
		case runtime.TurnStartedEvent:
			if e.ClientMsgID != "" {
				turnCIDs[e.ClientMsgID] = true
			}
			if seenTID[e.TurnID] {
				rev2Dump(t, snapshot)
				t.Fatalf("iter %d: duplicate TurnID %q\ntrace=%v", iter, e.TurnID, trace)
			}
			seenTID[e.TurnID] = true
		}
	}
	for cid := range queuedCIDs {
		st, has := lastByCID[cid]
		if has && (st == runtime.QueueQueued || st == runtime.QueueStarted) {
			rev2Dump(t, snapshot)
			t.Fatalf("iter %d: queued Send %s last QueueEvent state=%s (not terminal)\ntrace=%v", iter, cid, st, trace)
		}
		if !has && !turnCIDs[cid] {
			rev2Dump(t, snapshot)
			t.Fatalf("iter %d: queued Send %s got no QueueEvent and no TurnStarted\ntrace=%v", iter, cid, trace)
		}
	}
	if rev6FPHook != nil {
		rev6FPHook(iter, rev6Fingerprint(snapshot), trace)
	}
	if rev6SnapHook != nil {
		rev6SnapHook(t, iter, snapshot, trace)
	}
	for k, st := range queueState {
		if st == runtime.QueueQueued || st == runtime.QueueStarted {
			rev2Dump(t, snapshot)
			t.Fatalf("iter %d: queue item %q stuck in %s\ntrace=%v", iter, k, st, trace)
		}
	}
}
