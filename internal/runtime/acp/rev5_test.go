package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// ---- adapted round-4 repros from reviewer's zz_rev5_test.go ----

// Y3 adapted: NoticeKind is now "wakeup" (as requested); whitespace must be preserved verbatim.
func TestRev5Y3AgyIdleWakeupAdapted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r5y3")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "schedule"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	sid := "agy-sess-1"
	chunks := []string{"\n\nResult:\n```\nAGY_BG_", "LONG_WAKE\n```", " and", " more words"}
	for _, c := range chunks {
		b, _ := json.Marshal(c)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + string(b) + `}}}}`)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"call-edit","name":"edit_file","kind":"edit","status":"in_progress","title":"Edit a.txt"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-edit","status":"completed","content":[{"type":"diff","path":"/home/me/proj/a.txt","oldText":"old","newText":"new"}]}}}`)
	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	var wake []string
	var toolEvents int
	var diffKept bool
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.NoticeEvent:
			if e.NoticeKind == "wakeup" {
				wake = append(wake, e.Text)
			}
		case runtime.ToolStartedEvent:
			toolEvents++
		case runtime.ToolCompletedEvent:
			toolEvents++
			diffKept = diffKept || e.Diff != ""
		}
	}
	want := strings.Join(chunks, "")
	if len(wake) != 1 || wake[0] != want {
		t.Errorf("wakeup notices=%q want exactly one %q", wake, want)
	}
	if toolEvents < 2 || !diffKept {
		t.Errorf("idle tool events=%d diffKept=%v", toolEvents, diffKept)
	}
}

// Y4 adapted: Interrupt now waits; use a short confirm timeout and count the TurnStarted
// that CollectUntil consumed.
func TestRev5Y4GrokLocalInterruptTrailingAdapted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(50*time.Millisecond)), tr, "h-r5y4")
	defer tr.Detach()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	pre := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Unconfirmed {
		t.Errorf("Interrupt without agent confirmation returned Unconfirmed=false")
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial"}},"_meta":{"promptId":"task-completed-W"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-W","stop_reason":"cancelled"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"task-completed-W","stopReason":"cancelled"}}`)
	evs := append(pre, collectForWindow(r.Events(), 300*time.Millisecond)...)
	s, e := countTurns(evs)
	if ok, why := r.CanIdleRelease(); !ok || s != e {
		rev2Dump(t, evs)
		t.Errorf("starts=%d ends=%d CanIdleRelease=%v (%s)", s, e, ok, why)
	}
}

// ---- new round-5 repros ----

// R1: the SAME Grok prompt must get the exact same TurnID live (02-chat) and in history
// (11-load-resume): "turn-<sessionID>-<n>". Per rev5 #1 rule, live user TurnStarted leaves
// NativeAnchor empty while history fills NativeAnchor with native promptId.
func TestRev5GrokLiveVsHistoryTurnIDMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := loadFixtureTransport(t, "grok/02-chat.jsonl")
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r5-r1")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "只回复 ok"}); err != nil {
		t.Fatal(err)
	}
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	var live runtime.TurnStartedEvent
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			live = ts
		}
	}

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
		if json.Unmarshal([]byte(e.Line), &m) != nil {
			continue
		}
		if m.hasID() && m.Method == "" && m.idKey() == "2" {
			break
		}
		switch m.Method {
		case "session/update", "_x.ai/session/update", "_x.ai/session_notification", "x.ai/session_notification":
			frames = append(frames, m)
		}
	}
	hist := coalesceReplayEventsForSession(frames, time.Unix(0, 0), r.Ref().NativeID)
	var h runtime.TurnStartedEvent
	for _, ev := range hist {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			h = ts
			break
		}
	}
	t.Logf("live TurnID=%q anchor=%q | history TurnID=%q anchor=%q", live.TurnID, live.NativeAnchor, h.TurnID, h.NativeAnchor)
	if live.TurnID != h.TurnID {
		t.Errorf("same Grok prompt: live TurnID %q != history TurnID %q", live.TurnID, h.TurnID)
	}
	if live.NativeAnchor != "" {
		t.Errorf("live user turn NativeAnchor = %q, want empty (rev5 #1)", live.NativeAnchor)
	}
	if h.NativeAnchor != "11732357-2d36-49fb-a593-9524c05f4646" {
		t.Errorf("history Grok turn NativeAnchor = %q, want native promptId", h.NativeAnchor)
	}
}

// R2: Agy advertises loadSession:true; Open(ResumeNativeID) must prefer session/load so
// resumed turns stay in the history namespace turn-agy-sess-1-<n>.
func TestRev5AgyResumeTurnIDNotHistoryAligned(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: agyInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/resume"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: strings.Replace(agyNewResp, `"sessionId":"agy-sess-1",`, ``, 1)},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r5-r2"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r2", Cwd: "/home/me/proj", ResumeNativeID: "agy-sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	writes := strings.Join(tr.WriteLines(), "\n")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "third"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			t.Logf("resume method used: session/load=%v; TurnID=%q anchor=%q", strings.Contains(writes, "session/load"), ts.TurnID, ts.NativeAnchor)
			if !strings.HasPrefix(ts.TurnID, "turn-agy-sess-1-") {
				t.Errorf("resumed Agy turn TurnID=%q is not in the history namespace turn-agy-sess-1-<n>", ts.TurnID)
			}
		}
	}
}

// R3: a Send whose write fails must NOT consume a nativeTurnSeq number, so later live turns
// align with the native transcript and never collide with a later load-resumed process.
func TestRev5AgyFailedSendShiftsNativeSeq(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r5-r3")
	defer tr.Detach()
	turnIDs := []string{}
	grab := func(evs []runtime.Event) {
		for _, ev := range evs {
			if ts, ok := ev.(runtime.TurnStartedEvent); ok {
				turnIDs = append(turnIDs, ts.TurnID)
			}
		}
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }))
	tr.FailNextWrite(errors.New("context deadline exceeded"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "B-never-reached-agent"}); err == nil {
		t.Fatal("expected write failure")
	}
	// Per rev5 #1 ("序号在写成功以后才确定，写失败不占号"), a failed Write must NOT emit
	// a TurnStartedEvent or consume a nativeTurnSeq number.
	grab(collectForWindow(r.Events(), 50*time.Millisecond))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "C"}); err != nil {
		t.Fatal(err)
	}
	// The failed write's RPC id 4 is never reused (pitfall 16): C goes out as id 5.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn"}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }))
	t.Logf("live TurnIDs: %v", turnIDs)
	// Native transcript has exactly two user messages (A, C). History therefore names C turn-agy-sess-1-2.
	hist := coalesceReplayEventsForSession([]rpcMessage{
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}}`)},
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a"}}}`)},
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"C"}}}`)},
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"c"}}}`)},
	}, time.Unix(0, 0), "agy-sess-1")
	var histIDs []string
	for _, ev := range hist {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			histIDs = append(histIDs, ts.TurnID)
		}
	}
	t.Logf("history TurnIDs: %v", histIDs)
	if !reflect.DeepEqual(turnIDs, histIDs) {
		t.Errorf("live TurnIDs %v != history TurnIDs %v (failed Send must not emit or consume a TurnID)", turnIDs, histIDs)
	}
	nextAfterLoad := fmt.Sprintf("turn-agy-sess-1-%d", countReplayUserTurns([]rpcMessage{
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}}`)},
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a"}}}`)},
		{Method: "session/update", Params: json.RawMessage(`{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"C"}}}`)},
	})+1)
	for _, id := range turnIDs {
		if id == nextAfterLoad {
			t.Errorf("load-resumed process will reuse %q (already used live)", id)
		}
	}
}

// R4 (#7): TurnStarted handed out, crash before the post-Send checkpoint is persisted:
// Attach from the previous checkpoint must NOT reissue the same TurnID.
func TestRev5AttachFromPreSendCheckpointReusesTurnID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ad := NewAgyAdapter()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r5-r4"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r4", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	cp0, ok := lastCheckpoint(t, collectForWindow(r.Events(), 80*time.Millisecond))
	if !ok {
		t.Fatal("no startup checkpoint")
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	var id1 string
	for _, ev := range collectForWindow(r.Events(), 80*time.Millisecond) {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			id1 = ts.TurnID
		}
	}
	_ = tr.Detach()
	for range r.Events() {
	}
	tr2 := tr.ResumeFrom(cp0.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, cp0)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "B"}); err != nil {
		t.Fatal(err)
	}
	var id2 string
	for _, ev := range collectForWindow(r2.Events(), 80*time.Millisecond) {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			id2 = ts.TurnID
		}
	}
	t.Logf("before crash %q, after Attach %q", id1, id2)
	if id1 != "" && id1 == id2 {
		t.Errorf("TurnID %q reissued after Attach from the pre-Send checkpoint", id1)
	}
}

// R5 (#4): trailing turn never emits a synthetic TurnEnded, so incremental catch-up when
// the first read lands after an assistant reply and before a subsequent tool call is strictly
// append-stable (preserves ToolStarted, never duplicates TurnEnded).
func TestRev5HistoryReplyThenToolNotAppendStable(t *testing.T) {
	mk := func(u string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"g","update":` + u + `}`)}
	}
	u1 := mk(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u1"}}`)
	a1 := mk(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Let me check."}}`)
	t1 := mk(`{"sessionUpdate":"tool_call","toolCallId":"t1","name":"run","status":"in_progress","title":"run"}`)
	t1done := mk(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","rawOutput":{"output":"OK"}}`)
	a2 := mk(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"}}`)
	u2 := mk(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u2"}}`)
	a3 := mk(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a3"}}`)
	tc2 := rpcMessage{Method: "_x.ai/session/update", Params: json.RawMessage(`{"sessionId":"g","update":{"sessionUpdate":"turn_completed","stop_reason":"end_turn"}}`)}
	now := time.Unix(0, 0)

	first := coalesceReplayEventsForSession([]rpcMessage{u1, a1}, now, "g")
	later := coalesceReplayEventsForSession([]rpcMessage{u1, a1, t1, t1done, a2, u2, a3}, now, "g")
	seen := append(append([]runtime.Event(nil), first...), later[len(first):]...)
	if !reflect.DeepEqual(seen, later) {
		t.Fatalf("incremental catch-up is not append-stable: first=%d later=%d", len(first), len(later))
	}
	toolStarts, starts, ends := 0, 0, 0
	for _, ev := range seen {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		case runtime.ToolStartedEvent:
			toolStarts++
		}
	}
	if toolStarts != 1 || starts != 2 || ends != 1 {
		t.Errorf("without trailing turn_completed: toolStarts=%d starts=%d ends=%d, want 1/2/1", toolStarts, starts, ends)
	}
	// Once explicit turn_completed arrives for turn 2, turns pair 2/2 cleanly from the same cursor.
	closed := coalesceReplayEventsForSession([]rpcMessage{u1, a1, t1, t1done, a2, u2, a3, tc2}, now, "g")
	seenClosed := append(append([]runtime.Event(nil), first...), closed[len(first):]...)
	s2, e2 := countTurns(seenClosed)
	if s2 != 2 || e2 != 2 {
		t.Errorf("with explicit turn_completed: starts=%d ends=%d, want 2/2", s2, e2)
	}
}

// R6: real Grok reports runningKind "prompt" for autonomous wakes too (testdata/grok/12-bg-cmd
// line 78); wake racing user Send must still be recognized via entries text match.
func TestRev5GrokNonPrefixWakeRealRunningKind(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r5-r6")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "my question", ClientMsgID: "c-u1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-tick-99","runningKind":"prompt","runningText":"check status","entries":[{"id":"p-u1","text":"my question"}]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"loop-tick-99","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"p-u1","runningKind":"prompt","runningText":"my question","entries":[]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"p-u1","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	rev2Dump(t, evs)
	s, e := countTurns(evs)
	ghost := 0
	for _, ev := range evs {
		if _, ok := ev.(runtime.QueueEvent); ok {
			ghost++
		}
	}
	if s != 1 || e != 1 || ghost != 0 {
		t.Errorf("wake with runningKind=prompt racing Send: starts=%d ends=%d ghostQueueEvents=%d (want 1/1/0)", s, e, ghost)
	}
}

// R7: an Agy idle tool (ToolStarted TurnID "") that completes during a later user turn must
// still be reported with its own TurnID "".
func TestRev5AgyIdleToolCompletionAttributedToUserTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r5-r7")
	defer tr.Detach()
	sid := "agy-sess-1"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"idle-1","name":"run_command","kind":"execute","status":"in_progress","title":"cron job"}}}`)
	_ = collectForWindow(r.Events(), 80*time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"idle-1","status":"completed","rawOutput":{"output":"cron done"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if tc, ok := ev.(runtime.ToolCompletedEvent); ok && tc.ToolUseID == "idle-1" && tc.TurnID != "" {
			t.Errorf("idle tool started with TurnID \"\" completed with TurnID %q (user turn)", tc.TurnID)
		}
	}
}

// R8: HistoryBatch.Events must NOT alias the cached backing array; a caller append must not corrupt page 2.
func TestRev5HistoryPageAliasesCache(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host := runtimetest.NewFakeHost(t)
	ad := NewAgyAdapter()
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
	host.QueueExec(entries...)
	ref := runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "agy-sess-1"}
	hid := encodeHistoryID("agy-sess-1", "/home/me/proj")
	b1, err := ad.ReadHistory(ctx, host, ref, hid, "")
	if err != nil {
		t.Fatal(err)
	}
	b1.Events = append(b1.Events, runtime.NoticeEvent{NoticeKind: "warning", Text: "caller-local"})
	b2, err := ad.ReadHistory(ctx, host, ref, b1.HistoryID, b1.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := b2.Events[0].(runtime.NoticeEvent); ok && n.Text == "caller-local" {
		t.Errorf("page 2 returned the caller's appended event: cache shares the backing array")
	}
}

// R9: trailing chunk of a locally-settled wake must NOT leak into the next (user) turn.
func TestRev5GrokTrailingWakeChunkLeaksIntoNextTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(30*time.Millisecond)), tr, "h-r5-r9")
	defer tr.Detach()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "user"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"WAKE-TAIL"}},"_meta":{"promptId":"task-completed-W"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	rev2Dump(t, evs)
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && strings.Contains(m.Text, "WAKE-TAIL") {
			t.Errorf("settled wake's trailing chunk shown in user turn %q: %q", m.TurnID, m.Text)
		}
	}
}

// R10: trailing tool_call_update of a locally-settled wake must also be filtered so it cannot
// open an orphan tool outside any turn.
func TestRev5GrokTrailingToolUpdateOrphan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(30*time.Millisecond)), tr, "h-r5-r10")
	defer tr.Detach()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"tool_call","toolCallId":"t2","name":"bash","kind":"execute","status":"in_progress","title":"late"},"_meta":{"promptId":"task-completed-W"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"t2","status":"completed","title":"late","rawOutput":{"output":"late output"}},"_meta":{"promptId":"task-completed-W"}}}`)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	for _, ev := range evs {
		t.Logf("%T turn=%q", ev, ev.Meta().TurnID)
		if ts, ok := ev.(runtime.ToolStartedEvent); ok {
			t.Errorf("trailing tool of settled wake surfaced as ToolStarted (TurnID=%q)", ts.TurnID)
		}
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease=false (%s) after wake was settled", why)
	}
}

// R11: Detach while Interrupt is waiting must report Unconfirmed=true (never confirmed).
func TestRev5InterruptConfirmedOnDetach(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(2*time.Second)), tr, "h-r5-r11")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "long"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for range r.Events() {
		}
	}()
	done := make(chan *runtime.InterruptResult, 1)
	go func() {
		res, _ := r.Interrupt(ctx)
		done <- res
	}()
	time.Sleep(100 * time.Millisecond)
	_ = tr.Detach()
	res := <-done
	if res != nil && !res.Unconfirmed {
		t.Errorf("Interrupt returned Unconfirmed=false after Detach; the agent never confirmed the turn end")
	}
}

// R13: idle Agy text printed before a permission request must be flushed BEFORE InteractionOpenedEvent.
func TestRev5AgyIdleTextAfterPermissionOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r5-r13")
	defer tr.Detach()
	sid := "agy-sess-1"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"About to run the nightly job, please approve:"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":50,"method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"call-wake","title":"Run job","name":"run_command"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"usage_update","used":1,"size":2}}}`)
	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	var noticeSeq, ixSeq uint64
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.NoticeEvent:
			if e.NoticeKind == "wakeup" {
				noticeSeq = e.Seq
			}
		case runtime.InteractionOpenedEvent:
			ixSeq = e.Seq
		}
	}
	_ = ctx
	if noticeSeq == 0 || ixSeq == 0 || noticeSeq > ixSeq {
		t.Errorf("wakeup text seq=%d, permission card seq=%d: text the agent printed first is shown after the card", noticeSeq, ixSeq)
	}
}

// R14 (#11 + #1): unified turn grouping aligns user turns ("turn-g-1", "turn-g-2") and
// autonomous wakes ("turn-task-completed-W") with their exact NativeAnchor promptIds
// ("P1", "task-completed-W", "P2") without drifting when a wake replays without user chunks.
func TestRev5HistoryPromptIDPrescanMisaligned(t *testing.T) {
	mk := func(method, u, meta string) rpcMessage {
		p := `{"sessionId":"g","update":` + u
		if meta != "" {
			p += `,"_meta":` + meta
		}
		return rpcMessage{Method: method, Params: json.RawMessage(p + `}`)}
	}
	frames := []rpcMessage{
		mk("_x.ai/session/update", `{"sessionUpdate":"hook_execution","prompt_id":"P1"}`, ""),
		mk("session/update", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u1"}}`, ""),
		mk("session/update", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a1"}}`, `{"promptId":"P1"}`),
		mk("_x.ai/session/update", `{"sessionUpdate":"turn_completed","prompt_id":"P1","stop_reason":"end_turn"}`, ""),
		mk("session/update", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"wake output"}}`, `{"promptId":"task-completed-W"}`),
		mk("_x.ai/session/update", `{"sessionUpdate":"turn_completed","prompt_id":"task-completed-W","stop_reason":"end_turn"}`, ""),
		mk("_x.ai/session/update", `{"sessionUpdate":"hook_execution","prompt_id":"P2"}`, ""),
		mk("session/update", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u2"}}`, ""),
		mk("session/update", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a2"}}`, `{"promptId":"P2"}`),
		mk("_x.ai/session/update", `{"sessionUpdate":"turn_completed","prompt_id":"P2","stop_reason":"end_turn"}`, ""),
	}
	evs := coalesceReplayEventsForSession(frames, time.Unix(0, 0), "g")
	var ids, anchors []string
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
			anchors = append(anchors, ts.NativeAnchor)
		}
	}
	t.Logf("history TurnIDs=%v NativeAnchors=%v", ids, anchors)
	wantIDs := []string{"turn-g-1", "turn-task-completed-W", "turn-g-2"}
	wantAnchors := []string{"P1", "task-completed-W", "P2"}
	if fmt.Sprint(ids) != fmt.Sprint(wantIDs) {
		t.Errorf("history TurnIDs %v, want %v", ids, wantIDs)
	}
	if fmt.Sprint(anchors) != fmt.Sprint(wantAnchors) {
		t.Errorf("history NativeAnchors %v, want %v", anchors, wantAnchors)
	}
}

// R15: a SendAfterTurn that Grok promotes straight to running (never listed in entries) must
// still set FromQueue=true so exit emits QueueDiscarded (and normal run emits QueueStarted/Completed).
func TestRev5GrokQueuedSendNeverInEntriesNoQueueLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r5-r15")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(30 * time.Millisecond)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "queued-1", When: runtime.WhenAfterTurn, ClientMsgID: "c-q1"})
	if err != nil || res.Disposition != runtime.DispositionQueued {
		t.Fatalf("SendAfterTurn: %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"p-main","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"queued-1"}}`)
	time.Sleep(30 * time.Millisecond)
	tr.PushExit(1, "boom")
	var states []string
	for ev := range r.Events() {
		if qe, ok := ev.(runtime.QueueEvent); ok && qe.ClientMsgID == "c-q1" {
			states = append(states, string(qe.State))
		}
	}
	t.Logf("QueueEvents for c-q1: %v", states)
	if len(states) == 0 {
		t.Errorf("Send returned DispositionQueued for c-q1 but no QueueEvent (queued/started/discarded) was ever emitted")
	}
}

// R16: deterministic replay of the settled-prompt reopened as pendingNext bug.
func TestRev5GrokSettledPromptReopenedAsPendingNext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r5-r16")
	defer tr.Detach()
	qc := func(running, kind, entries string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"` + kind + `","runningText":"x","entries":[` + entries + `]}}`)
	}
	end := func(pid string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"` + pid + `","stopReason":"end_turn"}}`)
	}
	var evs []runtime.Event
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "user-2", ClientMsgID: "c2"}); err != nil {
		t.Fatal(err)
	}
	qc("loop-wake-1", "prompt", ``)
	qc("loop-wake-1", "prompt", `{"id":"p-u-2","text":"user-2"}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "user-4", ClientMsgID: "c4"}); err != nil {
		t.Fatal(err)
	}
	qc("loop-wake-1", "prompt", `{"id":"p-u-4","text":"user-4"}`)
	end("loop-wake-1")
	qc("p-u-2", "prompt", `{"id":"p-u-4","text":"user-4"}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	end("p-u-2")
	qc("", "", ``)
	evs = append(evs, collectForWindow(r.Events(), 200*time.Millisecond)...)
	s, e := countTurns(evs)
	ok, why := r.CanIdleRelease()
	if s != e || !ok {
		rev2Dump(t, evs)
		t.Errorf("starts=%d ends=%d CanIdleRelease=%v (%s)", s, e, ok, why)
	}
}

// ---- Low #13, #14, #16 (M3-M43 mutation killers), #17 tests ----

// Kills M3 & M31: settleTurn must close unclosed tools opened INSIDE the turn, while leaving
// out-of-turn idle tools open and un-errored across an unrelated user turn.
func TestRev5GuardToolTurnOwnershipM3M31(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-m3-m31")
	defer tr.Detach()
	sid := "agy-sess-1"

	// Open an idle tool before any user turn.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"idle-open","name":"run_command","kind":"execute","status":"in_progress","title":"bg"}}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.ToolStartedEvent)
		return ok && ts.ToolUseID == "idle-open"
	})

	// Start user turn and open an in-turn tool that never completes before TurnEnded.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"turn-open","name":"run_command","kind":"execute","status":"in_progress","title":"fg"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })

	var sawTurnToolClosed, sawIdleToolClosed bool
	for _, ev := range evs {
		if tc, ok := ev.(runtime.ToolCompletedEvent); ok {
			if tc.ToolUseID == "turn-open" && tc.IsError {
				sawTurnToolClosed = true
			}
			if tc.ToolUseID == "idle-open" {
				sawIdleToolClosed = true
			}
		}
	}
	if !sawTurnToolClosed {
		t.Errorf("in-turn open tool turn-open was NOT error-closed on TurnEnded (M31)")
	}
	if sawIdleToolClosed {
		t.Errorf("out-of-turn idle tool idle-open was erroneously closed by unrelated user TurnEnded (M3)")
	}
}

// Kills M30: permission cards opened INSIDE a turn MUST expire when that turn ends.
func TestRev5GuardInTurnCardExpiresM30(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-m30")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":60,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"call-in-turn","title":"Run","name":"run_command"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	opened := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	ixID := opened[len(opened)-1].(runtime.InteractionOpenedEvent).ID

	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	var expired bool
	for _, ev := range evs {
		if ic, ok := ev.(runtime.InteractionClosedEvent); ok && ic.ID == ixID && ic.Reason == runtime.IxExpired {
			expired = true
		}
	}
	if !expired {
		t.Errorf("in-turn permission card %q did not expire on TurnEnded (M30)", ixID)
	}
}

// Kills M6 & verifies Low #13: settleTurnIfID with a mismatched turnID must neither settle
// the active turn NOR flush its buffered text / stop its watchdog.
func TestRev5GuardSettleTurnIfIDAndPreCheckM6(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m6").(*acpRunner)
	defer tr.Detach()

	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W2","runningText":"wake"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"still streaming"}},"_meta":{"promptId":"task-completed-W2"}}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })

	// Call settleTurnIfID with a WRONG turnID: must be a total no-op (no TurnEnded, no premature MessageEvent flush).
	r.settleTurnIfID("turn-stale-W1", runtime.TurnCancelled, nil, nil)
	evs := collectForWindow(r.Events(), 80*time.Millisecond)
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnEndedEvent:
			t.Fatalf("settleTurnIfID with mismatched turnID settled the active turn (M6)")
		case runtime.MessageEvent:
			t.Fatalf("settleTurnIfID with mismatched turnID flushed active turn's pending text (#13)")
		}
	}
	if ok, _ := r.CanIdleRelease(); ok {
		t.Fatalf("active turn should still be busy after mismatched settleTurnIfID")
	}

	// Second check (kills M6 inner emitMu->mu re-check): pass the outer pre-check while
	// emitMu is held, switch activeTurnID to a newer no-RPC turn before releasing emitMu,
	// and verify the inner wantTurnID check refuses to settle the newer turn.
	r.emitMu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.settleTurnIfID("turn-task-completed-W2", runtime.TurnCancelled, nil, nil)
	}()
	// Wait briefly until settleTurnIfID passes pre-check and blocks on r.emitMu.Lock().
	time.Sleep(30 * time.Millisecond)
	r.mu.Lock()
	r.activeTurnID = "turn-task-completed-W3"
	r.mu.Unlock()
	r.emitMu.Unlock()
	<-done
	r.mu.Lock()
	stillInTurn := r.inTurn && r.activeTurnID == "turn-task-completed-W3"
	r.mu.Unlock()
	if !stillInTurn {
		t.Fatalf("settleTurnIfID settled newer turn turn-task-completed-W3 after turn switch before emitMu (M6)")
	}
}

// Kills M11: countReplayUserTurns counts replayed user messages during session/load resume
// so the next live user turn continues at N+1.
func TestRev5GuardCountReplayUserTurnsM11(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: agyInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-load-2","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u1"}}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-load-2","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a1"}}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-load-2","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u2"}}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-load-2","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a2"}}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"agy-load-2"}}`},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-m11"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-m11", Cwd: "/home/me/proj", ResumeNativeID: "agy-load-2"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "u3"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			if ts.TurnID != "turn-agy-load-2-3" {
				t.Fatalf("resumed turn after 2 replayed user turns got TurnID=%q, want turn-agy-load-2-3 (M11)", ts.TurnID)
			}
		}
	}
}

// Kills M19: queued RPC returning stopReason:"cancelled" must emit QueueCancelled immediately
// and remove the item from trackedQueue instead of storing it in completedQueuedRPCs.
func TestRev5GuardQueuedRPCCancelledM19(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m19")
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
	// Queued RPC 4 replies cancelled directly without ever moving to runningPromptId.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"cancelled"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)

	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	var sawCancelled bool
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok && qe.ClientMsgID == "c-q1" && qe.State == runtime.QueueCancelled {
			sawCancelled = true
		}
	}
	if !sawCancelled {
		t.Errorf("queued RPC stopReason=cancelled did not emit QueueCancelled (M19)")
	}
}

// Kills M21: duplicate queue/changed for the same runningPromptId already in pendingNext must
// preserve its RPCID and FromQueue metadata rather than overwriting with RPCID=0.
func TestRev5GuardDuplicatePendingNextPreservedM21(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m21")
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
	// Promote p-q1 into pendingNext, then send a DUPLICATE queue/changed for the same p-q1!
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"q1"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"q1"}}`)
	// Settle main (id:3), then settle queued turn ONLY via RPC id:4 (if RPCID was overwritten with 0, turn 2 hangs!).
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)

	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	s, e := countTurns(evs)
	if s != 2 || e != 2 {
		t.Fatalf("duplicate pendingNext queue/changed broke turn settlement: starts=%d ends=%d (M21)", s, e)
	}
	var sawStarted, sawCompleted bool
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok && qe.ClientMsgID == "c-q1" {
			if qe.State == runtime.QueueStarted {
				sawStarted = true
			}
			if qe.State == runtime.QueueCompleted {
				sawCompleted = true
			}
		}
	}
	if !sawStarted || !sawCompleted {
		t.Errorf("duplicate pendingNext lost FromQueue metadata: started=%v completed=%v (M21)", sawStarted, sawCompleted)
	}
}

// failNthWriteTransport fails ONLY the Nth write call (1-based) so we can let Interrupt's
// permission-cancel write succeed and fail the subsequent session/cancel write (kills M25).
type failNthWriteTransport struct {
	runtime.Transport
	mu     sync.Mutex
	count  int
	failAt int
	err    error
}

func (f *failNthWriteTransport) Write(ctx context.Context, p []byte) error {
	f.mu.Lock()
	f.count++
	n := f.count
	f.mu.Unlock()
	if n == f.failAt {
		return f.err
	}
	return f.Transport.Write(ctx, p)
}

// Kills M25: Interrupt cancels a pending interaction (write 1 succeeds) and then fails writing
// session/cancel (write 2 fails) — must still emit a CheckpointEvent persisting the closed card.
func TestRev5GuardInterruptCancelWriteFailCheckpointM25(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	// Writes 1=initialize, 2=session/new, 3=session/prompt, 4=perm-cancel (OK), 5=session/cancel (FAIL).
	tr := &failNthWriteTransport{Transport: base, failAt: 5, err: errors.New("cancel write failed")}
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-m25"}, nil
	}
	r, err := NewAgyAdapter(WithInterruptConfirmTimeout(40*time.Millisecond)).Open(ctx, host, runtime.OpenReq{SessionKey: "s-m25", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer base.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":70,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"tc-m25","title":"Run","name":"run_command"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	_ = collectForWindow(r.Events(), 50*time.Millisecond)

	if _, err := r.Interrupt(ctx); err == nil {
		t.Fatal("expected session/cancel write failure")
	}
	evs := collectForWindow(r.Events(), 80*time.Millisecond)
	cp, ok := lastCheckpoint(t, evs)
	if !ok {
		t.Fatalf("Interrupt with failed session/cancel write did not emit CheckpointEvent (M25)")
	}
	var p adapterState
	_ = json.Unmarshal(cp.AdapterState, &p)
	if len(p.OpenIxs) != 0 {
		t.Errorf("post-Interrupt checkpoint still has %d open interactions after permission cancel succeeded (M25)", len(p.OpenIxs))
	}
}

// Kills M26: during StreamExit settlement, beginFrame() must keep Runner.State() returning
// the pre-exit committedState (and block off-frame checkpoints) until finishFrame publishes
// the fully-settled exit checkpoint.
func TestRev5GuardHandleExitBeginFrameM26(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-m26").(*acpRunner)
	defer tr.Detach()

	// Wait for readLoop to finish emitting its startup CheckpointEvent so it is
	// guaranteed to be reading tr.Frames() before we fill r.events below.
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		return ok && cp.State.ActiveTurnID == ""
	})

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		return ok && cp.State.ActiveTurnID != ""
	})

	// Fill r.events completely so handleExit blocks while emitting TurnEndedEvent mid-settlement;
	// verify r.inFrame is true (set by beginFrame before handleExit) so State() never exposes
	// half-settled exit state (ActiveTurnID=="" with Exited==false).
	r.emitMu.Lock()
	for len(r.events) < cap(r.events) {
		r.events <- runtime.NoticeEvent{NoticeKind: "warning", Text: "pad"}
	}
	r.emitMu.Unlock()

	tr.PushExit(1, "boom")
	deadline := time.Now().Add(500 * time.Millisecond)
	sawInFrame := false
	for time.Now().Before(deadline) {
		r.mu.Lock()
		inF := r.inFrame
		r.mu.Unlock()
		if inF {
			sawInFrame = true
			st := r.State()
			var p adapterState
			_ = json.Unmarshal(st.AdapterState, &p)
			if !p.Exited && st.ActiveTurnID == "" {
				t.Errorf("State() exposed half-settled exit state (ActiveTurnID empty while Exited=false)")
			}
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	// Drain channel so readLoop finishes cleanly.
	for range r.Events() {
	}
	if !sawInFrame {
		t.Errorf("readLoop did not call beginFrame() before handleExit (M26)")
	}
}

// Kills M33: handleExit must flush buffered idle wakeup text before SessionClosedEvent.
func TestRev5GuardExitFlushesIdleOutputM33(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-m33")

	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"final wake note"}}}}`)
	time.Sleep(30 * time.Millisecond)
	tr.PushExit(0, "")

	var sawWakeNotice bool
	for ev := range r.Events() {
		if n, ok := ev.(runtime.NoticeEvent); ok && n.NoticeKind == "wakeup" && n.Text == "final wake note" {
			sawWakeNotice = true
		}
	}
	_ = ctx
	if !sawWakeNotice {
		t.Errorf("handleExit did not flush buffered idle wakeup text before SessionClosedEvent (M33)")
	}
}

// Kills M37: autonomous wake turn must use "turn-"+nativePromptID and NativeAnchor=nativePromptID.
func TestRev5GuardAutonomousWakeTurnIDM37(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m37")
	defer tr.Detach()

	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W37","runningKind":"prompt","runningText":"wake"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	ts := evs[len(evs)-1].(runtime.TurnStartedEvent)
	if ts.TurnID != "turn-task-completed-W37" || ts.NativeAnchor != "task-completed-W37" {
		t.Errorf("autonomous wake TurnStarted = (TurnID=%q, Anchor=%q), want turn-task-completed-W37 / task-completed-W37 (M37)", ts.TurnID, ts.NativeAnchor)
	}
}

// Kills M39: queued SendAfterTurn promoted straight to running (never in entries) must bind its
// RPCID from pendingQueuedSends so RPC reply settles the turn cleanly.
func TestRev5GuardDirectPromotedQueuedRPCSearchM39(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m39")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(20 * time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "q-direct", When: runtime.WhenAfterTurn, ClientMsgID: "c-qd"}); err != nil {
		t.Fatal(err)
	}
	// Jump straight to runningPromptId=p-qd without listing p-qd in entries!
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-qd","runningText":"q-direct"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	// Only send RPC id:4 (no turn_completed) -> only settles if M39 bound RPCID=4!
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)

	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	s, e := countTurns(evs)
	if ok, why := r.CanIdleRelease(); !ok || s != 2 || e != 2 {
		t.Errorf("direct-promoted queued Send did not bind RPCID=4: starts=%d ends=%d idle=%v (%s) (M39)", s, e, ok, why)
	}
}

// Kills M40: when Send + SendAfterTurn both run before queue/changed arrives (len(pendingQueuedSends)>0),
// entry text matching activePromptText must still bind activeNativePromptID and avoid ghost QueueQueued.
func TestRev5GuardEntryTextMatchWithPendingQueuedM40(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m40")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "alpha-user", ClientMsgID: "c-u"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "beta-queued", When: runtime.WhenAfterTurn, ClientMsgID: "c-q"}); err != nil {
		t.Fatal(err)
	}
	// Now queue/changed arrives with BOTH entries while runningPromptId="":
	// alpha-user must bind activeNativePromptID (NO QueueQueued), beta-queued must become QueueQueued with c-q.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-u","text":"alpha-user"},{"id":"p-q","text":"beta-queued"}]}}`)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok && qe.MessageID == "p-u" {
			t.Errorf("active user prompt p-u emitted ghost QueueEvent: %+v (M40)", qe)
		}
	}
}

// Agy SendSteer write failure must NOT recycle its RPC id (rev6 #4, pitfall 16): the
// holder may still have delivered the request, so its late reply must never match the
// retry. The retry gets a fresh id and the failed steer leaves no registration behind.
func TestRev5GuardAgySteerRollbackRPCIDM41(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-m41")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "first"}); err != nil {
		t.Fatal(err)
	}
	tr.ResetWrites()
	tr.FailNextWrite(errors.New("write failed"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer-fail", When: runtime.WhenSteer}); err == nil {
		t.Fatal("expected steer write failure")
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer-retry", When: runtime.WhenSteer}); err != nil {
		t.Fatalf("retry steer failed: %v", err)
	}
	writes := tr.WriteLines()
	if len(writes) != 1 || !strings.Contains(writes[0], `"id":5`) {
		t.Errorf("retry Agy steer must use a fresh RPC id 5 (failed id 4 is never reused): %v", writes)
	}
	ar := r.(*acpRunner)
	ar.mu.Lock()
	steers := append([]int64(nil), ar.steerPromptRPCIDs...)
	ar.mu.Unlock()
	if slices.Contains(steers, 4) {
		t.Errorf("failed steer id 4 left registered: %v", steers)
	}
	// A late reply to the failed id must not touch the running turn.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	for _, ev := range collectForWindow(r.Events(), 50*time.Millisecond) {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			t.Errorf("late reply to the failed steer id settled the running turn")
		}
	}
}

// Kills M42: X5 race where runningKind is empty ("") and runningText != activePromptText
// (no task-completed- prefix, entries empty) must still treat runningPromptId as foreign.
func TestRev5GuardTextMismatchForeignNoRunningKindM42(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m42")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "my exact prompt", ClientMsgID: "c-u"}); err != nil {
		t.Fatal(err)
	}
	// First queue/changed has runningKind="" and a completely different runningText with entries=[].
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"cron-job-1","runningText":"nightly backup","entries":[]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"cron-job-1","runningText":"nightly backup","entries":[{"id":"p-u","text":"my exact prompt"}]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)

	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok {
			t.Errorf("unexpected ghost QueueEvent when foreign wake had empty runningKind: %+v (M42)", qe)
		}
	}
}

// Kills M43: non-matching turn_completed for an ignored pre-turn wake must record it in
// recentlySettledPrompts so a trailing chunk after the user turn finishes does not open a stuck turn.
func TestRev5GuardNonMatchingEndRecordsSettledM43(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-m43")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "user-1", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"task-completed-W43","runningKind":"prompt","runningText":"wake","entries":[{"id":"p-u1","text":"user-1"}]}}`)
	// Only turn_completed arrives for W43 while user-1 is running (no prompt_complete).
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-W43","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })

	// Late trailing chunk for W43 arrives while idle: must be ignored, not open a zombie turn.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"stale"}},"_meta":{"promptId":"task-completed-W43"}}}`)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	s, e := countTurns(evs)
	if ok, why := r.CanIdleRelease(); !ok || s != 0 || e != 0 {
		t.Errorf("trailing chunk for ignored pre-turn wake opened stuck turn: starts=%d ends=%d idle=%v (%s) (M43)", s, e, ok, why)
	}
}

// Low #14: atomic settleTurn -> startPendingTurn handoff prevents concurrent Send(WhenNowIfIdle)
// from stealing the turn slot between TurnEnded and a queued turn's TurnStarted.
func TestRev5GuardAtomicSettleToPendingNextHandoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-handoff")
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
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"q1"}}`)
	time.Sleep(20 * time.Millisecond)

	// Hammer Send(WhenNowIfIdle) concurrently while id:3 settles and hands off to p-q1.
	stopHammer := make(chan struct{})
	var stole atomicBool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stopHammer:
				return
			default:
				if _, err := r.Send(ctx, runtime.TurnInput{Text: "thief"}); err == nil {
					stole.Store(true)
					return
				}
			}
		}
	}()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.TurnStartedEvent)
		return ok && ts.ClientMsgID == "c-q1"
	})
	close(stopHammer)
	wg.Wait()
	if stole.Load() {
		t.Fatalf("concurrent Send(WhenNowIfIdle) stole the slot between settleTurn and startPendingTurn (#14)")
	}
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (a *atomicBool) Store(v bool) { a.mu.Lock(); a.v = v; a.mu.Unlock() }
func (a *atomicBool) Load() bool   { a.mu.Lock(); defer a.mu.Unlock(); return a.v }

// Low #17: catalog store post-exit guard (no recreation after exit) & 90-day stale file GC.
func TestRev5GuardCatalogStorePostExitAnd90DayGC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Abandoned store files are pruned once per handshake (rev6 #14), not on every write:
	// 91-day-old catalogs and numbering records and stale temp files go, fresh ones stay.
	host := runtimetest.NewFakeHost(t)
	stateDir := host.StateDir()
	oldTime := time.Now().Add(-91 * 24 * time.Hour)
	writeAged := func(p string, at time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	oldPath := catalogFilePath(stateDir, "h-abandoned-old")
	writeAged(oldPath, oldTime)
	oldSeq := turnSeqFilePath(stateDir, "sess-abandoned-old")
	writeAged(oldSeq, oldTime)
	staleTmp := filepath.Join(filepath.Dir(oldSeq), ".acp-123.tmp")
	writeAged(staleTmp, time.Now().Add(-time.Hour))
	freshTmp := filepath.Join(filepath.Dir(oldSeq), ".acp-456.tmp")
	writeAged(freshTmp, time.Now())
	saveSessionCatalog(stateDir, "h-fresh", sessionCatalog{Models: []runtime.Model{{ID: "m1"}}})
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("saving a catalog must not scan or prune the directory (hot path): %v", err)
	}

	// 2. Late persistCatalog() after handleExit must NOT recreate the deleted catalog file.
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-cat-exit"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-cat-exit", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	catPath := catalogFilePath(host.StateDir(), "h-cat-exit")
	if _, err := os.Stat(catPath); err != nil {
		t.Fatalf("expected catalog file %s after Open", catPath)
	}
	for _, p := range []string{oldPath, oldSeq, staleTmp} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("abandoned store file %s was not pruned at handshake (stat err=%v)", p, err)
		}
	}
	for _, p := range []string{freshTmp, catalogFilePath(stateDir, "h-fresh")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("fresh store file %s was pruned: %v", p, err)
		}
	}
	tr.PushExit(0, "")
	for range r.Events() {
	}
	if _, err := os.Stat(catPath); !os.IsNotExist(err) {
		t.Fatalf("catalog file %s not removed on exit", catPath)
	}
	// Simulate late callConfigOption calling persistCatalog after exit.
	r.(*acpRunner).persistCatalog()
	if _, err := os.Stat(catPath); !os.IsNotExist(err) {
		t.Errorf("late persistCatalog() recreated deleted catalog file %s after exit (#17)", catPath)
	}
}
