package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Tests for the round-6 fixes (acp-fix6): the user-Send reservation state machine,
// numbering across live / history / resume, and the round-6 surviving mutations.

func rev6TurnStarts(evs []runtime.Event) []string {
	var ids []string
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
		}
	}
	return ids
}

func rev6LastPromptID(t *testing.T, tr *runtimetest.ReplayTransport) int64 {
	t.Helper()
	var last int64
	for _, l := range tr.WriteLines() {
		var m struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal([]byte(l), &m) == nil && m.Method == "session/prompt" {
			last = m.ID
		}
	}
	if last == 0 {
		t.Fatal("no session/prompt written")
	}
	return last
}

func rev6Reply(tr *runtimetest.ReplayTransport, id int64) {
	tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, id))
}

func rev6WaitEnd(t *testing.T, ctx context.Context, r runtime.Runner) []runtime.Event {
	t.Helper()
	return runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
}

// Mutation N2 analogue: the agent's reply to a prompt whose Write has not returned yet
// commits the turn first, so TurnStarted precedes TurnEnded; the Write's later success
// emits no second TurnStarted.
func TestRev6ReplyDuringPendingWriteCommitsFirst(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-r6-reply")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	type res struct {
		sr  *runtime.SendResult
		err error
	}
	done := make(chan res, 1)
	go func() {
		sr, err := r.Send(ctx, runtime.TurnInput{Text: "fast", ClientMsgID: "c-fast"})
		done <- res{sr, err}
	}()
	<-tr.entered
	rev6Reply(base, 3)
	evs := rev6WaitEnd(t, ctx, r)
	tr.release <- nil
	got := <-done
	if got.err != nil || got.sr.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send = %+v, %v; want started", got.sr, got.err)
	}
	evs = append(evs, collectForWindow(r.Events(), 80*time.Millisecond)...)
	var order []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			order = append(order, "TS:"+e.TurnID)
		case runtime.TurnEndedEvent:
			order = append(order, "TE:"+e.TurnID)
		}
	}
	want := []string{"TS:turn-agy-sess-1-1", "TE:turn-agy-sess-1-1"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("turn events = %v, want %v", order, want)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("runner busy after the turn settled: %s", why)
	}
}

// The owed TurnStarted of a committed user turn is emitted by whichever emitter takes
// emitMu next, before any event tagged with that turn.
func TestRev6OwedTurnStartFlushedBeforeTaggedEvent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r6-owed").(*acpRunner)
	defer tr.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	r.mu.Lock()
	r.rpcIDSeq++
	turnID, usedSeq, usedCounter := r.peekUserTurnIdentityLocked()
	p := &pendingUserTurn{rpcID: r.rpcIDSeq, turnID: turnID, usedSeq: usedSeq, usedCounter: usedCounter, input: runtime.TurnInput{Text: "x"}}
	r.pendingUserTurn = p
	if !r.commitPendingUserTurnLocked(p) {
		r.mu.Unlock()
		t.Fatal("commit failed")
	}
	r.mu.Unlock()
	// A readLoop-style emitter tags its event with the active (now committed) turn.
	r.emitForSession("", func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionMetaEvent{EventMeta: m, ContextTokens: 1}
	})
	evs := collectForWindow(r.Events(), 50*time.Millisecond)
	if len(evs) < 2 {
		t.Fatalf("events = %v", evs)
	}
	ts, ok := evs[0].(runtime.TurnStartedEvent)
	if !ok || ts.TurnID != turnID {
		t.Fatalf("first event = %#v, want TurnStarted(%s)", evs[0], turnID)
	}
	if sm, ok := evs[1].(runtime.SessionMetaEvent); !ok || sm.TurnID != turnID || sm.Seq <= ts.Seq {
		t.Fatalf("second event = %#v", evs[1])
	}
}

// Mutation N23 analogue: the process exits while Send's Write is in flight. The turn
// never started: no TurnStarted/TurnEnded, and Send reports ErrSessionClosed.
func TestRev6ExitDuringPendingWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-r6-exit")
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	done := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "doomed"})
		done <- err
	}()
	<-tr.entered
	base.PushExit(1, "boom")
	var evs []runtime.Event
	for ev := range r.Events() {
		evs = append(evs, ev)
	}
	tr.release <- nil
	if err := <-done; !errors.Is(err, runtime.ErrSessionClosed) {
		t.Fatalf("Send = %v, want ErrSessionClosed", err)
	}
	if s, e := countTurns(evs); s != 0 || e != 0 {
		t.Fatalf("exit during pending write emitted TurnStarted=%d TurnEnded=%d", s, e)
	}
	if _, ok := evs[len(evs)-1].(runtime.SessionClosedEvent); !ok {
		t.Fatalf("last event %T, want SessionClosedEvent", evs[len(evs)-1])
	}
}

// Mutation N19: a Grok wake without the task-completed- prefix is not a user message and
// must not take a native user ordinal.
func TestRev6GrokNonPrefixWakeTakesNoUserOrdinal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r6-n19")
	defer tr.Detach()
	qc := func(running, text string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"prompt","runningText":"` + text + `","entries":[]}}`)
	}
	end := func(pid string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}}`)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	qc("p-a", "A")
	end("p-a")
	rev6Reply(tr, 3)
	evs := rev6WaitEnd(t, ctx, r)
	qc("loop-wake-1", "scheduled check")
	end("loop-wake-1")
	evs = append(evs, rev6WaitEnd(t, ctx, r)...)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "B"}); err != nil {
		t.Fatal(err)
	}
	rev6Reply(tr, rev6LastPromptID(t, tr))
	evs = append(evs, rev6WaitEnd(t, ctx, r)...)
	want := []string{"turn-grok-sess-1-1", "turn-loop-wake-1", "turn-grok-sess-1-2"}
	if got := rev6TurnStarts(evs); !reflect.DeepEqual(got, want) {
		t.Fatalf("TurnIDs = %v, want %v", got, want)
	}
}

// Mutation N16: our prompt sitting in entries is the only evidence that the running
// promptId (same runningKind, no runningText, no prefix) is a foreign wake.
func TestRev6GrokOwnPromptInEntriesMarksRunningForeign(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r6-n16").(*acpRunner)
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hello", ClientMsgID: "c-h"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-wake-7","runningKind":"prompt","runningText":"","entries":[{"id":"p-hello","text":"hello"}]}}`)
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	r.mu.Lock()
	bound, ignored := r.activeNativePromptID, r.ignoredPreTurnWakeID
	r.mu.Unlock()
	if bound != "p-hello" || ignored != "loop-wake-7" {
		t.Fatalf("bound=%q ignored=%q, want p-hello / loop-wake-7", bound, ignored)
	}
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok {
			t.Fatalf("own prompt surfaced as queue item: %+v", q)
		}
	}
}

// Mutation N25: Grok truncates long runningText with "..."; the truncated text still
// identifies our own prompt (it is bound, not treated as a foreign wake).
func TestRev6GrokTruncatedRunningTextIsOwnPrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r6-n25").(*acpRunner)
	defer tr.Detach()
	long := "please analyse the repository structure and list every package"
	if _, err := r.Send(ctx, runtime.TurnInput{Text: long}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"p-long","runningKind":"prompt","runningText":"please analyse the repository...","entries":[]}}`)
	_ = collectForWindow(r.Events(), 100*time.Millisecond)
	r.mu.Lock()
	bound, ignored := r.activeNativePromptID, r.ignoredPreTurnWakeID
	r.mu.Unlock()
	if bound != "p-long" || ignored != "" {
		t.Fatalf("bound=%q ignored=%q, want p-long bound", bound, ignored)
	}
}

// Mutation N26: the numbering record only grows; a late, smaller save never lowers it.
func TestRev6TurnRecordMonotonicAndSteers(t *testing.T) {
	dir := t.TempDir()
	recordSessionTurn(dir, "s1", 5, false, false)
	recordSessionTurn(dir, "s1", 3, false, false)
	recordSessionTurn(dir, "s1", 2, true, false)
	recordSessionTurn(dir, "s1", 4, true, true)
	recordSessionTurn(dir, "s1", 2, true, false)
	rec, ok := loadSessionTurnRecord(dir, "s1")
	if !ok || rec.Seq != 5 || !reflect.DeepEqual(rec.Steers, []uint64{2, 4}) || !reflect.DeepEqual(rec.Hidden, []uint64{4}) {
		t.Fatalf("record = %+v (ok=%v), want seq 5 steers [2 4] hidden [4]", rec, ok)
	}
}

// Mutation N27: a queued item whose promptId was already settled must be discarded
// when Grok reports it running, never left queued.
func TestRev6GrokSettledQueuedItemDiscarded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r6-n27")
	defer tr.Detach()
	qc := func(running, text, entries string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"prompt","runningText":"` + text + `","entries":[` + entries + `]}}`)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	qc("p-a", "A", ``)
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "Q", When: runtime.WhenAfterTurn, ClientMsgID: "c-q"}); err != nil || res.Disposition != runtime.DispositionQueued {
		t.Fatalf("SendAfterTurn: %+v %v", res, err)
	}
	qc("p-a", "A", `{"id":"p-q","text":"Q"}`)
	// A stale completion for p-q arrives while A still runs: p-q is recorded as settled.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"p-q","stop_reason":"end_turn"}}}`)
	qc("p-q", "Q", ``)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	var states []runtime.QueueState
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID == "c-q" {
			states = append(states, q.State)
		}
	}
	if len(states) == 0 || states[len(states)-1] != runtime.QueueDiscarded {
		t.Fatalf("queued item states = %v, want ... discarded", states)
	}
}

// Mutation N11: a ReadHistory page cache entry older than its TTL is never served.
func TestRev6HistoryCacheExpires(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host := runtimetest.NewFakeHost(t)
	ad := NewAgyAdapter()
	page := func() []runtimetest.RecordingEntry {
		entries := []runtimetest.RecordingEntry{
			{Dir: "out", Line: `{"method":"initialize"}`},
			{Dir: "in", Line: agyInitResp},
			{Dir: "out", Line: `{"method":"session/load"}`},
		}
		for i := 0; i < 150; i++ {
			entries = append(entries,
				runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u%d"}}}}`, i)},
				runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a%d"}}}}`, i)},
			)
		}
		return append(entries, runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"agy-sess-1"}}`})
	}
	hid := encodeHistoryID("agy-sess-1", "/home/me/proj")
	ref := runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "agy-sess-1"}
	host.QueueExec(page()...)
	b1, err := ad.ReadHistory(ctx, host, ref, hid, "")
	if err != nil {
		t.Fatal(err)
	}
	host.Advance(historyCacheTTL + time.Second)
	host.QueueExec(page()...)
	if _, err := ad.ReadHistory(ctx, host, ref, b1.HistoryID, b1.Cursor); err != nil {
		t.Fatal(err)
	}
	if host.ExecCount() != 2 {
		t.Fatalf("Exec count = %d: an expired cache entry was served", host.ExecCount())
	}
}

// Round-6 #11: where numbering continues after reopening a session.
func TestRev6ResumeStartPoint(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	grokResumeOnlyInit := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":false,"promptCapabilities":{"image":true,"embeddedContext":true},"sessionCapabilities":{"resume":{}}},"_meta":{"agentVersion":"1.0.77"}}}`
	resumeResp := func(turnCount int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"%s","_meta":{"x.ai/session/turnCount":%d}}}`, gsid, turnCount)
	}
	open := func(t *testing.T, host *runtimetest.FakeHost, entries ...runtimetest.RecordingEntry) (runtime.Runner, *runtimetest.ReplayTransport) {
		t.Helper()
		tr := runtimetest.NewReplayTransport(entries...)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-r6-l11"}, nil
		}
		r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-l11", Cwd: "/home/me/proj", ResumeNativeID: gsid})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tr.Detach() })
		return r, tr
	}
	nextTurnID := func(t *testing.T, r runtime.Runner, tr *runtimetest.ReplayTransport) string {
		t.Helper()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "next"}); err != nil {
			t.Fatal(err)
		}
		rev6Reply(tr, rev6LastPromptID(t, tr))
		ids := rev6TurnStarts(rev6WaitEnd(t, ctx, r))
		if len(ids) != 1 {
			t.Fatalf("turns = %v", ids)
		}
		return ids[0]
	}

	t.Run("load_replay_count_wins_over_turnCount_and_record", func(t *testing.T) {
		host := runtimetest.NewFakeHost(t)
		saveSessionTurnSeq(host.StateDir(), gsid, 9)
		rp := func(kind, text string) runtimetest.RecordingEntry {
			return runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}},"_meta":{"isReplay":true}}}`}
		}
		r, tr := open(t, host,
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
			rp("user_message_chunk", "u1"), rp("agent_message_chunk", "a1"),
			rp("user_message_chunk", "u2"), rp("agent_message_chunk", "a2"),
			runtimetest.RecordingEntry{Dir: "in", Line: resumeResp(7)},
		)
		if got := nextTurnID(t, r, tr); got != "turn-grok-sess-1-3" {
			t.Fatalf("after load replaying 2 user messages, next TurnID = %q, want turn-grok-sess-1-3", got)
		}
	})
	t.Run("resume_without_replay_uses_turnCount", func(t *testing.T) {
		host := runtimetest.NewFakeHost(t)
		r, tr := open(t, host,
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: grokResumeOnlyInit},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/resume"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: resumeResp(4)},
		)
		if got := nextTurnID(t, r, tr); got != "turn-grok-sess-1-5" {
			t.Fatalf("resume with turnCount 4, next TurnID = %q, want turn-grok-sess-1-5", got)
		}
	})
	t.Run("resume_without_replay_prefers_local_record", func(t *testing.T) {
		host := runtimetest.NewFakeHost(t)
		saveSessionTurnSeq(host.StateDir(), gsid, 6)
		r, tr := open(t, host,
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: grokResumeOnlyInit},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/resume"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: resumeResp(4)},
		)
		if got := nextTurnID(t, r, tr); got != "turn-grok-sess-1-7" {
			t.Fatalf("resume with local record 6, next TurnID = %q, want turn-grok-sess-1-7", got)
		}
	})
}

// Round-6 #1: requests the agent sends while session/load streams are answered, and
// replayed transcript content is not re-emitted as live events.
func TestRev6LoadAnswersRequestsAndSkipsReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old reply"}},"_meta":{"isReplay":true}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"_x.ai/session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"background_tasks","tasks":[{"task_id":"old-1","status":"running"}]},"_meta":{"isReplay":true}}}`},
		// Replayed frames whose method/kind would otherwise be live state: isReplay decides.
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"background_tasks","tasks":[{"task_id":"old-2","status":"running"}]},"_meta":{"isReplay":true}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"plan","entries":[{"content":"old step","status":"pending"}]},"_meta":{"isReplay":true}}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":"fs-1","method":"fs/read_text_file","params":{"sessionId":"` + gsid + `","path":"/home/me/proj/a.txt"}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokNewResp},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r6-load"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r6-load", Cwd: "/home/me/proj", ResumeNativeID: gsid})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TextDeltaEvent, runtime.MessageEvent, runtime.TurnStartedEvent, runtime.TodoUpdatedEvent, runtime.BackgroundTaskEvent:
			t.Errorf("replayed transcript re-emitted live: %#v", e)
		}
	}
	if tasks, _ := r.BackgroundTasks(ctx); len(tasks) != 0 {
		t.Errorf("replayed (historic) background_tasks applied as live state: %+v", tasks)
	}
	answered := false
	for _, l := range tr.WriteLines() {
		if strings.Contains(l, `"id":"fs-1"`) && strings.Contains(l, `"error"`) {
			answered = true
		}
	}
	if !answered {
		t.Errorf("agent request sent during load was not answered: writes=%v", tr.WriteLines())
	}
}

// Steers and interjections are numbered user messages: live they open no turn but take
// an ordinal, and ReadHistory merges them into the running turn (Agy via the recorded
// steer ordinals, Grok via _meta.interjection), so live and history TurnIDs match.
func TestRev6SteerNumberingLiveMatchesHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("agy", func(t *testing.T) {
		tr := handshakeEntries(agyInitResp, agyNewResp)
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-r6-steer"}, nil
		}
		r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r6-steer", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatal(err)
		}
		defer tr.Detach()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
			t.Fatal(err)
		}
		if res, err := r.Send(ctx, runtime.TurnInput{Text: "S", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("steer: %+v %v", res, err)
		}
		rev6Reply(tr, 3)
		rev6Reply(tr, 4)
		live := rev6TurnStarts(rev6WaitEnd(t, ctx, r))
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "C"}); err != nil {
			t.Fatal(err)
		}
		rev6Reply(tr, rev6LastPromptID(t, tr))
		live = append(live, rev6TurnStarts(rev6WaitEnd(t, ctx, r))...)
		rec, _ := loadSessionTurnRecord(host.StateDir(), "agy-sess-1")
		if rec.Seq != 3 || !reflect.DeepEqual(rec.Steers, []uint64{2}) {
			t.Fatalf("numbering record = %+v, want seq 3 steers [2]", rec)
		}
		frames := []rpcMessage{
			rev6Upd("agy-sess-1", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}`),
			rev6Upd("agy-sess-1", `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"sleep 8","status":"completed"}`),
			rev6Upd("agy-sess-1", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"S"}}`),
			rev6Upd("agy-sess-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"}}`),
			rev6Upd("agy-sess-1", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"C"}}`),
			rev6Upd("agy-sess-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"c"}}`),
		}
		hist := coalesceReplayEventsWithRecord(frames, time.Unix(0, 0), "agy-sess-1", rec)
		if got := rev6TurnStarts(hist); !reflect.DeepEqual(got, live) {
			t.Fatalf("history TurnIDs %v != live %v", got, live)
		}
		if n := countReplayUserTurns(frames); n != 3 {
			t.Fatalf("replay user-message count = %d, want 3 (load-resume continues at turn 4)", n)
		}
		sawSteer := false
		for _, ev := range hist {
			if m, ok := ev.(runtime.MessageEvent); ok && m.Interjection && m.Text == "S" && m.TurnID == "turn-agy-sess-1-1" {
				sawSteer = true
			}
		}
		if !sawSteer {
			t.Errorf("history did not show the steer inside turn 1")
		}
	})

	t.Run("grok", func(t *testing.T) {
		tr := handshakeEntries(grokInitResp, grokNewResp)
		r := rev2Open(t, NewGrokAdapter(), tr, "h-r6-interject")
		defer tr.Detach()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
			t.Fatal(err)
		}
		if res, err := r.Send(ctx, runtime.TurnInput{Text: "S", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("interject: %+v %v", res, err)
		}
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"status":"queued"}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"S"}}`)
		rev6Reply(tr, 3)
		live := rev6TurnStarts(rev6WaitEnd(t, ctx, r))
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "C"}); err != nil {
			t.Fatal(err)
		}
		rev6Reply(tr, rev6LastPromptID(t, tr))
		live = append(live, rev6TurnStarts(rev6WaitEnd(t, ctx, r))...)
		if want := []string{"turn-grok-sess-1-1", "turn-grok-sess-1-3"}; !reflect.DeepEqual(live, want) {
			t.Fatalf("live TurnIDs = %v, want %v", live, want)
		}
		up := func(u string) rpcMessage {
			return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"` + gsid + `","update":` + u + `,"_meta":{"isReplay":true}}`)}
		}
		tc := func(pid string) rpcMessage {
			return rpcMessage{Method: "_x.ai/session/update", Params: json.RawMessage(`{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"},"_meta":{"isReplay":true}}`)}
		}
		frames := []rpcMessage{
			up(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"},"_meta":{"promptIndex":0}}`),
			up(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"},"_meta":{"promptId":"p-a"}}`),
			up(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"The user sent a message while you were working: S","_meta":{"displayText":"S"}},"_meta":{"interjection":true}}`),
			up(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"},"_meta":{"promptId":"p-a"}}`),
			tc("p-a"),
			up(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"C"},"_meta":{"promptIndex":1}}`),
			up(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"c"},"_meta":{"promptId":"p-c"}}`),
		}
		hist := coalesceReplayEventsWithRecord(frames, time.Unix(0, 0), gsid, sessionTurnRecord{})
		if got := rev6TurnStarts(hist); !reflect.DeepEqual(got, live) {
			t.Fatalf("history TurnIDs %v != live %v", got, live)
		}
		if n := countReplayUserTurns(frames); n != 3 {
			t.Fatalf("replay user-message count = %d, want 3", n)
		}
		for _, ev := range hist {
			if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && m.Interjection && m.Text != "S" {
				t.Errorf("interjection shown as %q, want the user's words", m.Text)
			}
		}
	})
}

// Round-6 #9: a queued item's TurnStarted precedes its QueueStarted.
func TestRev6QueueStartedFollowsTurnStarted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r6-l9")
	defer tr.Detach()
	qc := func(running, text, entries string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"prompt","runningText":"` + text + `","entries":[` + entries + `]}}`)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	qc("p-a", "A", ``)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Q", When: runtime.WhenAfterTurn, ClientMsgID: "c-q"}); err != nil {
		t.Fatal(err)
	}
	qc("p-a", "A", `{"id":"p-q","text":"Q"}`)
	rev6Reply(tr, 3)
	qc("p-q", "Q", ``)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	tsIdx, qsIdx := -1, -1
	for i, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			if e.ClientMsgID == "c-q" {
				tsIdx = i
			}
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-q" && e.State == runtime.QueueStarted {
				qsIdx = i
				if e.TurnID == "" {
					t.Errorf("QueueStarted carries no TurnID")
				}
			}
		}
	}
	if tsIdx < 0 || qsIdx < 0 || qsIdx < tsIdx {
		t.Fatalf("TurnStarted index %d, QueueStarted index %d: want TurnStarted first", tsIdx, qsIdx)
	}
}

// Round-6 #16: Resolution.Cancel maps to the agent's native cancel; kinds with their own
// action reject it; an interaction without a native cancel is ErrUnsupported (no write).
func TestRev6ResolutionCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r6-cancel").(*acpRunner)
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":50,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"tc-c","title":"rm"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":51,"method":"elicitation/create","params":{"sessionId":"agy-sess-1","message":"name?","requestedSchema":{"type":"object"}}}`)
	var perm, form string
	for _, ev := range runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		ix, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && ix.Kind == runtime.InteractionForm
	}) {
		if ix, ok := ev.(runtime.InteractionOpenedEvent); ok {
			if ix.Kind == runtime.InteractionPermission {
				perm = ix.ID
			} else {
				form = ix.ID
			}
		}
	}
	tr.ResetWrites()
	if err := r.Respond(ctx, form, runtime.Resolution{Kind: runtime.InteractionForm, Cancel: true}); !errors.Is(err, runtime.ErrInvalidOption) {
		t.Errorf("form Cancel = %v, want ErrInvalidOption (forms use FormCancel)", err)
	}
	// A dialog has no ACP-native cancel.
	r.mu.Lock()
	r.openIxs["ix-dialog"] = pendingInteraction{ID: "ix-dialog", RPCID: json.RawMessage(`52`), Kind: runtime.InteractionDialog}
	r.mu.Unlock()
	if err := r.Respond(ctx, "ix-dialog", runtime.Resolution{Kind: runtime.InteractionDialog, Cancel: true}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("dialog Cancel = %v, want ErrUnsupported", err)
	}
	if w := tr.WriteLines(); len(w) != 0 {
		t.Fatalf("rejected cancels wrote %v", w)
	}
	if err := r.Respond(ctx, perm, runtime.Resolution{Kind: runtime.InteractionPermission, Cancel: true}); err != nil {
		t.Fatal(err)
	}
	w := strings.Join(tr.WriteLines(), "\n")
	if !strings.Contains(w, `"id":50`) || !strings.Contains(w, `"outcome":"cancelled"`) {
		t.Fatalf("permission Cancel wrote %s", w)
	}
	closed := false
	for _, ev := range collectForWindow(r.Events(), 80*time.Millisecond) {
		if c, ok := ev.(runtime.InteractionClosedEvent); ok && c.ID == perm && c.Reason == runtime.IxCancelled {
			closed = true
		}
	}
	if !closed {
		t.Errorf("cancelled card not closed as IxCancelled")
	}
}

// rev6RecordedRun drives a live recording through the adapter (each recorded client
// write is a barrier), then reads the session back with ReadHistory over the
// matching session/load recording, and returns both TurnID lists.
type rev6RecordedRun struct {
	t    *testing.T
	ctx  context.Context
	host *runtimetest.FakeHost
	r    runtime.Runner
	live []string
}

func rev6StartRecorded(t *testing.T, ctx context.Context, ad *Adapter, liveFixture string) *rev6RecordedRun {
	t.Helper()
	tr := loadFixtureTransport(t, liveFixture)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-rec"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-rec", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Detach() })
	return &rev6RecordedRun{t: t, ctx: ctx, host: host, r: r}
}

func (rr *rev6RecordedRun) until(pred func(runtime.Event) bool) []runtime.Event {
	rr.t.Helper()
	evs := runtimetest.CollectUntil(rr.t, rr.ctx, rr.r.Events(), pred)
	rr.live = append(rr.live, rev6TurnStarts(evs)...)
	return evs
}

func (rr *rev6RecordedRun) drain(d time.Duration) {
	rr.live = append(rr.live, rev6TurnStarts(collectForWindow(rr.r.Events(), d))...)
}

func (rr *rev6RecordedRun) untilTurnEnds(n int) {
	rr.t.Helper()
	for range n {
		rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	}
}

func (rr *rev6RecordedRun) send(in runtime.TurnInput) {
	rr.t.Helper()
	if _, err := rr.r.Send(rr.ctx, in); err != nil {
		rr.t.Fatalf("Send(%+v): %v", in, err)
	}
}

func (rr *rev6RecordedRun) history(ad *Adapter, loadFixture string) []string {
	rr.t.Helper()
	entries, err := runtimetest.LoadRecording("testdata/" + loadFixture)
	if err != nil {
		rr.t.Fatal(err)
	}
	rr.host.QueueExec(entries...)
	b, err := ad.ReadHistory(rr.ctx, rr.host, rr.r.Ref(), encodeHistoryID(rr.r.Ref().NativeID, "/home/me/proj"), "")
	if err != nil {
		rr.t.Fatalf("ReadHistory: %v", err)
	}
	return rev6TurnStarts(b.Events)
}

// Real agy 1.5.16 / grok 1.0.77 recordings (acp-fix6): a steer/interjection or a
// background wake, then the session reopened with session/load. Live TurnIDs must equal
// the TurnIDs ReadHistory derives from the load replay, and load-resume must continue
// numbering after every user message in the replay.
func TestRev6RecordedLoadAfterSteerAndWake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	t.Run("agy_steer", func(t *testing.T) {
		ad := NewAgyAdapter()
		rr := rev6StartRecorded(t, ctx, ad, "agy/13-steer-live.jsonl")
		rr.send(runtime.TurnInput{Text: "Run the shell command `sleep 8`, then reply exactly A_DONE."})
		if res, err := rr.r.Send(ctx, runtime.TurnInput{Text: "S: also say STEER_OK", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("steer: %+v %v", res, err)
		}
		var perm runtime.InteractionOpenedEvent
		rr.until(func(ev runtime.Event) bool {
			ix, ok := ev.(runtime.InteractionOpenedEvent)
			if ok {
				perm = ix
			}
			return ok
		})
		if err := rr.r.Respond(ctx, perm.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "allow"}}); err != nil {
			t.Fatal(err)
		}
		rr.untilTurnEnds(1)
		rr.send(runtime.TurnInput{Text: "Reply C_OK"})
		rr.untilTurnEnds(1)
		sid := rr.r.Ref().NativeID
		want := []string{"turn-" + sid + "-1", "turn-" + sid + "-3"}
		if !reflect.DeepEqual(rr.live, want) {
			t.Fatalf("live TurnIDs = %v, want %v (the steer takes ordinal 2)", rr.live, want)
		}
		if hist := rr.history(ad, "agy/13-steer-load.jsonl"); !reflect.DeepEqual(hist, rr.live) {
			t.Fatalf("history TurnIDs %v != live %v", hist, rr.live)
		}
	})

	t.Run("agy_wake", func(t *testing.T) {
		ad := NewAgyAdapter()
		rr := rev6StartRecorded(t, ctx, ad, "agy/14-wake-live.jsonl")
		rr.send(runtime.TurnInput{Text: "schedule a one-shot wake"})
		rr.untilTurnEnds(1)
		rr.until(func(ev runtime.Event) bool {
			n, ok := ev.(runtime.NoticeEvent)
			return ok && n.NoticeKind == "wakeup"
		})
		rr.send(runtime.TurnInput{Text: "Reply C_OK"})
		rr.untilTurnEnds(1)
		sid := rr.r.Ref().NativeID
		if want := []string{"turn-" + sid + "-1", "turn-" + sid + "-2"}; !reflect.DeepEqual(rr.live, want) {
			t.Fatalf("live TurnIDs = %v, want %v", rr.live, want)
		}
		if hist := rr.history(ad, "agy/14-wake-load.jsonl"); !reflect.DeepEqual(hist, rr.live) {
			t.Fatalf("history TurnIDs %v != live %v", hist, rr.live)
		}
	})

	t.Run("grok_interject", func(t *testing.T) {
		ad := NewGrokAdapter()
		rr := rev6StartRecorded(t, ctx, ad, "grok/18-interject-live.jsonl")
		rr.send(runtime.TurnInput{Text: "Run the shell command `sleep 8`, then reply exactly A_DONE."})
		rr.drain(100 * time.Millisecond) // Grok accepted the prompt; the recorded interject came before any tool
		if res, err := rr.r.Send(ctx, runtime.TurnInput{Text: "also say STEER_OK", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("interject: %+v %v", res, err)
		}
		rr.untilTurnEnds(1)
		rr.send(runtime.TurnInput{Text: "Reply C_OK"})
		rr.untilTurnEnds(1)
		sid := rr.r.Ref().NativeID
		want := []string{"turn-" + sid + "-1", "turn-" + sid + "-3"}
		if !reflect.DeepEqual(rr.live, want) {
			t.Fatalf("live TurnIDs = %v, want %v (the interjection takes ordinal 2)", rr.live, want)
		}
		if hist := rr.history(ad, "grok/18-interject-load.jsonl"); !reflect.DeepEqual(hist, rr.live) {
			t.Fatalf("history TurnIDs %v != live %v", hist, rr.live)
		}
	})

	t.Run("grok_wake", func(t *testing.T) {
		ad := NewGrokAdapter()
		rr := rev6StartRecorded(t, ctx, ad, "grok/19-wake-live.jsonl")
		rr.send(runtime.TurnInput{Text: "start a background command and reply STARTED"})
		rr.untilTurnEnds(2) // the user turn, then the task-completed- wake turn
		rr.send(runtime.TurnInput{Text: "Reply C_OK"})
		rr.untilTurnEnds(1)
		sid := rr.r.Ref().NativeID
		if len(rr.live) != 3 || rr.live[0] != "turn-"+sid+"-1" || !strings.HasPrefix(rr.live[1], "turn-task-completed-") || rr.live[2] != "turn-"+sid+"-2" {
			t.Fatalf("live TurnIDs = %v, want [user 1, wake, user 2]", rr.live)
		}
		if hist := rr.history(ad, "grok/19-wake-load.jsonl"); !reflect.DeepEqual(hist, rr.live) {
			t.Fatalf("history TurnIDs %v != live %v", hist, rr.live)
		}
	})
}

// The load replays of the recordings count every user message (steers and
// interjections included, wake prompts excluded), so load-resume continues after them.
func TestRev6RecordedLoadReplayCounts(t *testing.T) {
	for fixture, want := range map[string]uint64{
		"agy/13-steer-load.jsonl":      3,
		"agy/14-wake-load.jsonl":       2,
		"grok/18-interject-load.jsonl": 3,
		"grok/19-wake-load.jsonl":      2,
	} {
		entries, err := runtimetest.LoadRecording("testdata/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		var frames []rpcMessage
		for _, e := range entries {
			if e.Dir != "in" {
				continue
			}
			var m rpcMessage
			if json.Unmarshal([]byte(e.Line), &m) == nil && m.Method != "" && isReplayTranscriptFrame(m, strings.HasPrefix(fixture, "grok/")) {
				frames = append(frames, m)
			}
		}
		if got := countReplayUserTurns(frames); got != want {
			t.Errorf("%s: replay user-message count = %d, want %d", fixture, got, want)
		}
	}
}

// Agy's session/load replays no user message for an attachment-only prompt (verified
// on agy 1.5.16). The live runner records that ordinal as hidden, so ReadHistory and
// load-resume keep numbering every later message like the live runner did.
func TestRev6AgyAttachmentOnlyPromptHiddenFromReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r6-hidden"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r6-hidden", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	host.SeedBlob(r.Ref().SessionID(), "b1", "image/png", makePNG(64, 64))
	var live []string
	for _, in := range []runtime.TurnInput{
		{Text: "A"},
		{Attachments: []runtime.Attachment{{Mime: "image/png", BlobID: "b1", Width: 64, Height: 64}}},
		{Text: "C"},
	} {
		if _, err := r.Send(ctx, in); err != nil {
			t.Fatal(err)
		}
		rev6Reply(tr, rev6LastPromptID(t, tr))
		live = append(live, rev6TurnStarts(rev6WaitEnd(t, ctx, r))...)
	}
	rec, _ := loadSessionTurnRecord(host.StateDir(), "agy-sess-1")
	if rec.Seq != 3 || !reflect.DeepEqual(rec.Hidden, []uint64{2}) {
		t.Fatalf("record = %+v, want seq 3 hidden [2]", rec)
	}
	// What agy replays: A and C only; the image turn's reply follows A's.
	frames := []rpcMessage{
		rev6Upd("agy-sess-1", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}`),
		rev6Upd("agy-sess-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a"}}`),
		rev6Upd("agy-sess-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a red square"}}`),
		rev6Upd("agy-sess-1", `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"C"}}`),
		rev6Upd("agy-sess-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"c"}}`),
	}
	hist := rev6TurnStarts(coalesceReplayEventsWithRecord(frames, time.Unix(0, 0), "agy-sess-1", rec))
	if want := []string{live[0], live[2]}; !reflect.DeepEqual(hist, want) {
		t.Fatalf("history TurnIDs %v, want %v (live %v minus the hidden attachment-only turn)", hist, want, live)
	}
	g := newReplayGrouper(time.Time{}, rec, false)
	for _, f := range frames {
		g.add(f)
	}
	if g.userCount() != 3 {
		t.Fatalf("load-resume count = %d, want 3", g.userCount())
	}
	// A trailing hidden message (the last prompt was attachment-only) is counted too.
	recordSessionTurn(host.StateDir(), "agy-sess-1", 4, false, true)
	rec, _ = loadSessionTurnRecord(host.StateDir(), "agy-sess-1")
	g = newReplayGrouper(time.Time{}, rec, false)
	for _, f := range frames {
		g.add(f)
	}
	if g.userCount() != 4 {
		t.Fatalf("load-resume count with a trailing hidden message = %d, want 4", g.userCount())
	}
}

// rev6AcceptWrite blocks the next session/prompt Write (once armed) and then reports
// success WITHOUT forwarding it, like a holder that took the bytes just as the agent
// process exited.
type rev6AcceptWrite struct {
	*runtimetest.ReplayTransport
	armed   chan struct{}
	entered chan struct{}
	release chan struct{}
}

func (a *rev6AcceptWrite) Write(ctx context.Context, p []byte) error {
	select {
	case <-a.armed:
		if strings.Contains(string(p), `"session/prompt"`) {
			close(a.entered)
			<-a.release
			return nil
		}
	default:
	}
	return a.ReplayTransport.Write(ctx, p)
}

// A Write that succeeds after the agent process already exited must not start a turn:
// SessionClosed is the last event, so Send reports ErrSessionClosed.
func TestRev6WriteAcceptedAfterExitStartsNoTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := &rev6AcceptWrite{ReplayTransport: base, armed: make(chan struct{}), entered: make(chan struct{}), release: make(chan struct{})}
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-r6-accept")
	rev6WaitStartupCheckpoint(t, ctx, r)
	close(tr.armed)
	done := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "late"})
		done <- err
	}()
	<-tr.entered
	base.PushExit(0, "")
	var evs []runtime.Event
	for ev := range r.Events() {
		evs = append(evs, ev)
	}
	close(tr.release)
	if err := <-done; !errors.Is(err, runtime.ErrSessionClosed) {
		t.Fatalf("Send = %v, want ErrSessionClosed", err)
	}
	if s, e := countTurns(evs); s != 0 || e != 0 {
		t.Fatalf("turn events after exit: TurnStarted=%d TurnEnded=%d", s, e)
	}
}

// Round-6 #7: an attachment-only Send has no text to compare, so its queue entry is
// recognized by its content blocks (no text, or only placeholders such as
// "[Image #1]"). With no runningText to contradict it, that entry alone proves the
// running wake is foreign.
func TestRev6GrokImageOnlyOwnEntryMarksWakeForeign(t *testing.T) {
	for _, entryText := range []string{"", "[Image #1]"} {
		t.Run(fmt.Sprintf("entry=%q", entryText), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: "h-r6-m7"}, nil
			}
			r0, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-r6-m7", Cwd: "/home/me/proj"})
			if err != nil {
				t.Fatal(err)
			}
			r := r0.(*acpRunner)
			defer tr.Detach()
			host.SeedBlob(r.Ref().SessionID(), "b1", "image/png", makePNG(64, 64))
			if _, err := r.Send(ctx, runtime.TurnInput{Attachments: []runtime.Attachment{{Mime: "image/png", BlobID: "b1", Width: 64, Height: 64}}}); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(entryText)
			tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-wake-2","runningKind":"prompt","runningText":"","entries":[{"id":"p-img","text":` + string(b) + `}]}}`)
			evs := collectForWindow(r.Events(), 120*time.Millisecond)
			r.mu.Lock()
			bound, ignored := r.activeNativePromptID, r.ignoredPreTurnWakeID
			r.mu.Unlock()
			if bound != "p-img" || ignored != "loop-wake-2" {
				t.Fatalf("bound=%q ignored=%q, want p-img / loop-wake-2", bound, ignored)
			}
			for _, ev := range evs {
				if q, ok := ev.(runtime.QueueEvent); ok {
					t.Fatalf("own attachment-only prompt surfaced as queue item: %+v", q)
				}
			}
		})
	}
}
