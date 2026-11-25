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
// live / history / resume turn identity (contract v4), and the round-6 surviving mutations.

func rev6TurnStarts(evs []runtime.Event) []string {
	var ids []string
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
		}
	}
	return ids
}

// rev6EndAnchors lists the NativeAnchor of every TurnEndedEvent (late-bound anchors).
func rev6EndAnchors(evs []runtime.Event) []string {
	var out []string
	for _, ev := range evs {
		if te, ok := ev.(runtime.TurnEndedEvent); ok {
			out = append(out, te.NativeAnchor)
		}
	}
	return out
}

// rev6AssertRandomIDs fails unless ids are distinct runtime.NewTurnID values.
func rev6AssertRandomIDs(t *testing.T, ids []string, n int) {
	t.Helper()
	seen := map[string]bool{}
	for _, id := range ids {
		if !strings.HasPrefix(id, "t_") || seen[id] {
			t.Fatalf("TurnIDs %v: want distinct random t_ ids", ids)
		}
		seen[id] = true
	}
	if len(ids) != n {
		t.Fatalf("TurnIDs %v: want %d", ids, n)
	}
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
	want := []string{"TS:" + strings.TrimPrefix(order[0], "TS:"), "TE:" + strings.TrimPrefix(order[0], "TS:")}
	if len(order) != 2 || !strings.HasPrefix(order[0], "TS:t_") || !reflect.DeepEqual(order, want) {
		t.Fatalf("turn events = %v, want %v", order, want)
	}
	if ok, why := pendingWork(r); !ok {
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
	turnID := runtime.NewTurnID()
	p := &pendingUserTurn{rpcID: r.rpcIDSeq, turnID: turnID, input: runtime.TurnInput{Text: "x"}}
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

// Mutation N19: a Grok wake without the task-completed- prefix is an agent-initiated
// scheduled turn anchored on its promptId, between two user turns.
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
	rev6AssertRandomIDs(t, rev6TurnStarts(evs), 3)
	var triggers, anchors []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			triggers = append(triggers, string(e.Trigger))
		case runtime.TurnEndedEvent:
			anchors = append(anchors, e.NativeAnchor)
		}
	}
	if want := []string{"user", "scheduled", "user"}; !reflect.DeepEqual(triggers, want) {
		t.Fatalf("triggers = %v, want %v", triggers, want)
	}
	if anchors[0] != "p-a" || anchors[1] != "loop-wake-1" {
		t.Fatalf("late-bound anchors = %v, want p-a then loop-wake-1", anchors)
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
	t       *testing.T
	ctx     context.Context
	host    *runtimetest.FakeHost
	r       runtime.Runner
	live    []string
	anchors []string // late-bound NativeAnchor of each ended live turn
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
	rr.anchors = append(rr.anchors, rev6EndAnchors(evs)...)
	return evs
}

func (rr *rev6RecordedRun) drain(d time.Duration) {
	evs := collectForWindow(rr.r.Events(), d)
	rr.live = append(rr.live, rev6TurnStarts(evs)...)
	rr.anchors = append(rr.anchors, rev6EndAnchors(evs)...)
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

// history reads the load recording back: TurnIDs, anchors, and the unstable flag.
func (rr *rev6RecordedRun) history(ad *Adapter, loadFixture string) (ids, anchors []string, unstable bool) {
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
	for _, ev := range b.Events {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
			anchors = append(anchors, ts.NativeAnchor)
		}
	}
	return ids, anchors, b.UnstableAnchors
}

// rev6WantGrokHistory checks a Grok history against the live turns: every live turn's
// late-bound anchor is a history turn "h:<anchor>", and the history is anchored.
func rev6WantGrokHistory(t *testing.T, rr *rev6RecordedRun, ids, anchors []string, unstable bool) {
	t.Helper()
	if unstable {
		t.Fatalf("Grok history %v flagged unstable", ids)
	}
	if len(rr.anchors) != len(rr.live) {
		t.Fatalf("live anchors %v for turns %v: want one per turn", rr.anchors, rr.live)
	}
	want := make([]string, 0, len(rr.anchors))
	for _, a := range rr.anchors {
		if a == "" {
			t.Fatalf("live turn without a late-bound anchor: %v", rr.anchors)
		}
		want = append(want, "h:"+a)
	}
	if !reflect.DeepEqual(ids, want) || !reflect.DeepEqual(anchors, rr.anchors) {
		t.Fatalf("history (%v, anchors %v), want (%v, %v)", ids, anchors, want, rr.anchors)
	}
}

// Real agy 1.5.16 / grok 1.0.77 recordings (acp-fix6): a steer/interjection or a
// background wake, then the session reopened with session/load. Contract v4: live TurnIDs
// are random; Grok's live turns late-bind the promptIds that ReadHistory uses as anchors
// ("h:<promptId>"); Agy's history has no anchors and is positional and unstable.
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
		rev6AssertRandomIDs(t, rr.live, 2)
		// Agy replays the steer as a user message of its own, so history has three turns.
		ids, _, unstable := rr.history(ad, "agy/13-steer-load.jsonl")
		if want := []string{"h:#1", "h:#2", "h:#3"}; !unstable || !reflect.DeepEqual(ids, want) {
			t.Fatalf("history TurnIDs %v unstable=%v, want %v unstable", ids, unstable, want)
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
		rev6AssertRandomIDs(t, rr.live, 2)
		ids, _, unstable := rr.history(ad, "agy/14-wake-load.jsonl")
		if !unstable || len(ids) < 2 || ids[0] != "h:#1" {
			t.Fatalf("history TurnIDs %v unstable=%v, want positional h:#n and unstable", ids, unstable)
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
		rev6AssertRandomIDs(t, rr.live, 2)
		// The interjection merges into its turn in history too.
		ids, anchors, unstable := rr.history(ad, "grok/18-interject-load.jsonl")
		rev6WantGrokHistory(t, rr, ids, anchors, unstable)
	})

	t.Run("grok_wake", func(t *testing.T) {
		ad := NewGrokAdapter()
		rr := rev6StartRecorded(t, ctx, ad, "grok/19-wake-live.jsonl")
		rr.send(runtime.TurnInput{Text: "start a background command and reply STARTED"})
		rr.untilTurnEnds(2) // the user turn, then the task-completed- wake turn
		rr.send(runtime.TurnInput{Text: "Reply C_OK"})
		rr.untilTurnEnds(1)
		rev6AssertRandomIDs(t, rr.live, 3)
		if len(rr.anchors) != 3 || !strings.HasPrefix(rr.anchors[1], "task-completed-") {
			t.Fatalf("live anchors = %v, want [user 1, task-completed- wake, user 2]", rr.anchors)
		}
		ids, anchors, unstable := rr.history(ad, "grok/19-wake-load.jsonl")
		rev6WantGrokHistory(t, rr, ids, anchors, unstable)
	})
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
