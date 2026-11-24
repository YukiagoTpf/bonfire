package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// rev6BlockPromptTransport blocks the next session/prompt Write (once armed) until the test
// releases it with an error (nil = let the write through to the replay transport).
type rev6BlockPromptTransport struct {
	*runtimetest.ReplayTransport
	mu      sync.Mutex
	armed   bool
	entered chan struct{}
	release chan error
}

func newRev6Block(base *runtimetest.ReplayTransport) *rev6BlockPromptTransport {
	return &rev6BlockPromptTransport{ReplayTransport: base}
}

func (b *rev6BlockPromptTransport) arm() {
	b.mu.Lock()
	b.armed = true
	b.entered = make(chan struct{})
	b.release = make(chan error)
	b.mu.Unlock()
}

func (b *rev6BlockPromptTransport) Write(ctx context.Context, p []byte) error {
	b.mu.Lock()
	hit := b.armed && bytes.Contains(p, []byte(`"session/prompt"`))
	var entered chan struct{}
	var release chan error
	if hit {
		b.armed = false
		entered, release = b.entered, b.release
	}
	b.mu.Unlock()
	if hit {
		close(entered)
		if err := <-release; err != nil {
			return err
		}
	}
	return b.ReplayTransport.Write(ctx, p)
}

func rev6Open(t *testing.T, ad *Adapter, tr runtime.Transport, hid string) (runtime.Runner, *runtimetest.FakeHost) {
	t.Helper()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: hid}, nil
	}
	r, err := ad.Open(context.Background(), host, runtime.OpenReq{SessionKey: "s-" + hid, Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return r, host
}

func rev6WaitStartupCheckpoint(t *testing.T, ctx context.Context, r runtime.Runner) runtime.RunnerState {
	t.Helper()
	var st runtime.RunnerState
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if ok {
			st = cp.State
		}
		return ok
	})
	return st
}

func rev6InTurn(st runtime.RunnerState) bool {
	var p adapterState
	_ = json.Unmarshal(st.AdapterState, &p)
	return p.InTurn
}

// N1 (contract runtime.go:334 / events.go:109): while Send's session/prompt Write is in
// flight, a frame-boundary checkpoint (here: one stderr line from the agent) persists
// InTurn=true + ActiveTurnID before TurnStarted and before the write has succeeded. When
// the write then fails, no corrective checkpoint is emitted, so the durable state stays busy.
func TestZZRev6CheckpointDuringPendingSendWriteFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	ad := NewAgyAdapter()
	r, host := rev6Open(t, ad, tr, "h-z6-n1")
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"})
		sendErr <- err
	}()
	<-tr.entered
	base.PushStderr([]byte("agent log line\n"))
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok })
	tr.release <- errors.New("write: broken pipe")
	if err := <-sendErr; err == nil {
		t.Fatal("expected Send write failure")
	}
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)

	sawStarted := false
	var last runtime.RunnerState
	haveLast := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			sawStarted = true
		case runtime.CheckpointEvent:
			if !sawStarted && (e.TurnID != "" || rev6InTurn(e.State)) {
				t.Errorf("CheckpointEvent seq=%d persisted InTurn=%v ActiveTurnID=%q before the prompt write succeeded (no TurnStarted)", e.Seq, rev6InTurn(e.State), e.State.ActiveTurnID)
			}
			last, haveLast = e.State, true
		}
	}
	if !haveLast {
		t.Fatal("no checkpoint observed")
	}
	if rev6InTurn(last) {
		t.Errorf("last durable checkpoint after the FAILED write still says InTurn=true ActiveTurnID=%q", last.ActiveTurnID)
	}

	// Impact: a daemon restart that attaches from that checkpoint is wedged busy.
	_ = base.Detach()
	for range r.Events() {
	}
	tr2 := base.ResumeFrom(last.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, last)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "B"}); errors.Is(err, runtime.ErrTurnBusy) {
		t.Errorf("after Attach from the last checkpoint, Send returns ErrTurnBusy: runner wedged by a prompt that never reached the agent")
	}
}

// N1b: same window, write succeeds: a CheckpointEvent tagged with the new TurnID (and
// InTurn=true, NativeTurnSeq still old) is emitted BEFORE that turn's TurnStartedEvent.
func TestZZRev6CheckpointBeforeTurnStarted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-z6-n1b")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	done := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "A"})
		done <- err
	}()
	<-tr.entered
	base.PushStderr([]byte("agent log line\n"))
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok })
	tr.release <- nil
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })...)
	started := map[string]bool{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			started[e.TurnID] = true
		case runtime.CheckpointEvent:
			if e.TurnID != "" && !started[e.TurnID] {
				var p adapterState
				_ = json.Unmarshal(e.State.AdapterState, &p)
				t.Errorf("CheckpointEvent seq=%d TurnID=%q precedes its TurnStartedEvent (InTurn=%v NativeTurnSeq=%d)", e.Seq, e.TurnID, p.InTurn, p.NativeTurnSeq)
			}
		}
	}
}

// N2: a queued item promoted by Grok while Send's write is pending becomes r.pendingNext;
// the write-failure rollback clears inTurn but never starts or discards pendingNext, so the
// queued message has no TurnStarted, its QueueQueued never reaches a terminal state, and the
// stale pendingNext resurfaces later. (Before 39072ca the failure path went through settleTurn,
// which handed off to pendingNext.)
func TestZZRev6WriteFailureOrphansPendingNext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	r0, _ := rev6Open(t, NewGrokAdapter(), tr, "h-z6-n2")
	r := r0.(*acpRunner)
	defer base.Detach()
	var evs []runtime.Event
	qc := func(running, runningText, entries string) {
		base.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"prompt","runningText":"` + runningText + `","entries":[` + entries + `]}}`)
	}
	end := func(pid string) {
		base.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}}`)
		base.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"` + pid + `","stopReason":"end_turn"}}`)
	}
	// Turn A (rpc 3) running; SendAfterTurn Q (rpc 4) tracked in Grok's queue.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	qc("", "", `{"id":"p-a","text":"A"}`)
	qc("p-a", "A", ``)
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })...)
	time.Sleep(30 * time.Millisecond)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "Q", When: runtime.WhenAfterTurn, ClientMsgID: "c-q"})
	if err != nil || res.Disposition != runtime.DispositionQueued {
		t.Fatalf("SendAfterTurn: %+v %v", res, err)
	}
	qc("p-a", "A", `{"id":"p-q","text":"Q"}`)
	// A settles by its RPC reply before Grok announces Q as running.
	end("p-a")
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	time.Sleep(30 * time.Millisecond)

	// User Send B; while its write is pending Grok reports Q running.
	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
		sendErr <- err
	}()
	<-tr.entered
	qc("p-q", "Q", ``)
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		pn := r.pendingNext
		r.mu.Unlock()
		if pn != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queue/changed for Q never reached pendingNext")
		}
		time.Sleep(2 * time.Millisecond)
	}
	tr.release <- errors.New("write: broken pipe")
	if err := <-sendErr; err == nil {
		t.Fatal("expected write failure")
	}
	// Grok runs and finishes Q.
	end("p-q")
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	evs = append(evs, collectForWindow(r.Events(), 200*time.Millisecond)...)

	r.mu.Lock()
	stale := r.pendingNext
	r.mu.Unlock()
	var qStates []runtime.QueueState
	qTurn := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-q" {
				qStates = append(qStates, e.State)
			}
		case runtime.TurnStartedEvent:
			if e.ClientMsgID == "c-q" {
				qTurn = true
			}
		}
	}
	t.Logf("Q queue states=%v turnStarted=%v stalePendingNext=%+v", qStates, qTurn, stale)
	if stale != nil {
		t.Errorf("pendingNext %q orphaned after the failed write; it will be replayed after the next unrelated turn", stale.PromptID)
	}
	if !qTurn {
		t.Errorf("queued message Q ran in Grok but never got a TurnStarted")
	}
	if len(qStates) == 0 || qStates[len(qStates)-1] == runtime.QueueQueued || qStates[len(qStates)-1] == runtime.QueueStarted {
		t.Errorf("queued message Q lifecycle not terminal: %v", qStates)
	}
}

// N3: Send grabs the slot between handleQueueChanged deciding startNow (runner idle) and
// startPendingTurn running; startPendingTurnEmitLocked(fromSettle=false) sees inTurn and
// silently drops the queued item (no QueueStarted/Discarded, no TurnStarted, not kept as
// pendingNext). The window is widened deterministically by a full events channel.
func TestZZRev6StartPendingTurnDropsQueuedItemOnRace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r0 := rev2Open(t, NewGrokAdapter(), tr, "h-z6-n3")
	r := r0.(*acpRunner)
	defer tr.Detach()
	qc := func(running, runningText, entries string) {
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"` + running + `","runningKind":"prompt","runningText":"` + runningText + `","entries":[` + entries + `]}}`)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	qc("", "", `{"id":"p-a","text":"A"}`)
	qc("p-a", "A", ``)
	time.Sleep(30 * time.Millisecond)
	for _, q := range []string{"Q1", "Q2"} {
		res, err := r.Send(ctx, runtime.TurnInput{Text: q, When: runtime.WhenAfterTurn, ClientMsgID: "c-" + q})
		if err != nil || res.Disposition != runtime.DispositionQueued {
			t.Fatalf("SendAfterTurn %s: %+v %v", q, res, err)
		}
	}
	qc("p-a", "A", `{"id":"p-q1","text":"Q1"},{"id":"p-q2","text":"Q2"}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	var evs []runtime.Event
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	evs = append(evs, collectForWindow(r.Events(), 50*time.Millisecond)...)

	// Stop consuming: fill the channel so readLoop blocks on the discarded event for Q2,
	// after it has already decided to start Q1 (runner idle).
	r.emitMu.Lock()
	for len(r.events) < cap(r.events) {
		r.events <- runtime.NoticeEvent{NoticeKind: "warning", Text: "pad"}
	}
	r.emitMu.Unlock()
	qc("p-q1", "Q1", ``) // Q2 vanished (discarded), Q1 started from queue
	time.Sleep(30 * time.Millisecond)
	go func() { _, _ = r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		grabbed := r.inTurn && r.activePromptText == "B"
		r.mu.Unlock()
		if grabbed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Send B never reserved the slot")
		}
		time.Sleep(2 * time.Millisecond)
	}
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r.mu.Lock()
	pn := r.pendingNext
	r.mu.Unlock()
	var q1 []runtime.QueueState
	q1Turn := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-Q1" {
				q1 = append(q1, e.State)
			}
		case runtime.TurnStartedEvent:
			if e.ClientMsgID == "c-Q1" {
				q1Turn = true
			}
		}
	}
	t.Logf("Q1 states=%v turn=%v pendingNext=%+v", q1, q1Turn, pn)
	if !q1Turn && (pn == nil || pn.PromptID != "p-q1") && (len(q1) == 0 || q1[len(q1)-1] == runtime.QueueQueued) {
		t.Errorf("queued Q1 (started by Grok) was dropped: no TurnStarted, not kept as pendingNext, queue state %v", q1)
	}
}

func rev6HistIDs(frames []rpcMessage, sid string) []string {
	var ids []string
	for _, ev := range coalesceReplayEventsForSession(frames, time.Unix(0, 0), sid) {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
		}
	}
	return ids
}

func rev6Upd(sid, upd string) rpcMessage {
	return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"` + sid + `","update":` + upd + `}`)}
}

// N4: an attachment-only prompt (image, no text) is a user message written to the agent and
// gets turn-<sid>-1 live, but history skips user_message_chunk with empty text, so it becomes
// an autonomous turn and every later user turn shifts by one. countReplayUserTurns (used on
// session/load resume) counts it, so it also disagrees with history.
func TestZZRev6ImageOnlyPromptShiftsHistoryTurnIDs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-z6-n4"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-z6-n4", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	host.SeedBlob(r.Ref().SessionID(), "b1", "image/png", makePNG(64, 64))
	var live []string
	grab := func(evs []runtime.Event) {
		for _, ev := range evs {
			if ts, ok := ev.(runtime.TurnStartedEvent); ok {
				live = append(live, ts.TurnID)
			}
		}
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Attachments: []runtime.Attachment{{Mime: "image/png", BlobID: "b1", Width: 64, Height: 64}}}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "B"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }))

	const sid = "agy-sess-1"
	frames := []rpcMessage{
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"image","mimeType":"image/png","data":"AAAA"}}`),
		rev6Upd(sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a picture"}}`),
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"B"}}`),
		rev6Upd(sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"b"}}`),
	}
	hist := rev6HistIDs(frames, sid)
	t.Logf("live=%v history=%v countReplayUserTurns=%d", live, hist, countReplayUserTurns(frames))
	if !reflect.DeepEqual(live, hist) {
		t.Errorf("attachment-only prompt: live TurnIDs %v != history %v", live, hist)
	}
	userTurns := 0
	for _, id := range hist {
		if id == fmt.Sprintf("turn-%s-%d", sid, userTurns+1) {
			userTurns++
		}
	}
	if got := countReplayUserTurns(frames); int(got) != userTurns {
		t.Errorf("countReplayUserTurns=%d but history numbers %d user turns: after load-resume the next live TurnID skips/duplicates history numbering", got, userTurns)
	}
}

// N5: countReplayUserTurns (session/load resume) and groupReplayTurns (ReadHistory) disagree
// when a turn ends via turn_completed (an _x.ai/... frame) before any agent output, e.g. a
// prompt cancelled immediately: history counts 2 user turns, the resume counter counts 1.
func TestZZRev6ReplayCounterVsHistoryGroupingDisagree(t *testing.T) {
	const sid = "g"
	tc := rpcMessage{Method: "_x.ai/session/update", Params: json.RawMessage(`{"sessionId":"g","update":{"sessionUpdate":"turn_completed","stop_reason":"cancelled"}}`)}
	frames := []rpcMessage{
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}`),
		tc,
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"B"}}`),
		rev6Upd(sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"b"}}`),
	}
	hist := rev6HistIDs(frames, sid)
	n := countReplayUserTurns(frames)
	t.Logf("history=%v countReplayUserTurns=%d", hist, n)
	if int(n) != len(hist) {
		t.Errorf("history has %d user turns but countReplayUserTurns=%d: next live TurnID after load-resume = turn-g-%d collides with history %v", len(hist), n, n+1, hist)
	}
}

// N6 (assumes Agy replays a mid-turn steer as its own user_message_chunk run, which is how a
// second session/prompt is stored natively; not verified against a real load-after-steer
// recording): the steer is a user message written to the agent, live does not advance
// nativeTurnSeq for it, history opens a new user turn for it -> every later TurnID shifts.
func TestZZRev6AgySteerAfterOutputShiftsHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-z6-n6")
	defer tr.Detach()
	var live []string
	grab := func(evs []runtime.Event) {
		for _, ev := range evs {
			if ts, ok := ev.(runtime.TurnStartedEvent); ok {
				live = append(live, ts.TurnID)
			}
		}
	}
	const sid = "agy-sess-1"
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"}}}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok }))
	res, err := r.Send(ctx, runtime.TurnInput{Text: "S", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer: %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done+S"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "C"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn"}}`)
	grab(runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }))
	frames := []rpcMessage{
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}`),
		rev6Upd(sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"}}`),
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"S"}}`),
		rev6Upd(sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done+S"}}`),
		rev6Upd(sid, `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"C"}}`),
		rev6Upd(sid, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"c"}}`),
	}
	hist := rev6HistIDs(frames, sid)
	t.Logf("live=%v history=%v", live, hist)
	if live[len(live)-1] != hist[len(hist)-1] {
		t.Errorf("turn C: live %q != history %q (steer counted only in history)", live[len(live)-1], hist[len(hist)-1])
	}
}

// N7 (assumes Grok stores a background-task wake prompt as a user message and replays it as
// user_message_chunk with the task-completed- promptId; not verified, no load-after-wake
// recording): live gives the wake turn-task-completed-X and does not advance nativeTurnSeq,
// history numbers it as a user turn and shifts every later user turn.
func TestZZRev6GrokWakeReplayedAsUserShiftsHistory(t *testing.T) {
	const sid = "g"
	meta := func(pid string) string { return `,"_meta":{"promptId":"` + pid + `"}` }
	upd := func(u, pid string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"g","update":` + u + meta(pid) + `}`)}
	}
	tc := func(pid string) rpcMessage {
		return rpcMessage{Method: "_x.ai/session/update", Params: json.RawMessage(`{"sessionId":"g","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}`)}
	}
	frames := []rpcMessage{
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"A"}}`, "p-a"),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a"}}`, "p-a"),
		tc("p-a"),
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"<system-reminder>Background task X completed</system-reminder>"}}`, "task-completed-X"),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"bg done"}}`, "task-completed-X"),
		tc("task-completed-X"),
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"B"}}`, "p-b"),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"b"}}`, "p-b"),
	}
	live := []string{"turn-g-1", "turn-task-completed-X", "turn-g-2"}
	hist := rev6HistIDs(frames, sid)
	t.Logf("live(expected by runner rules)=%v history=%v countReplayUserTurns=%d", live, hist, countReplayUserTurns(frames))
	if !reflect.DeepEqual(live, hist) {
		t.Errorf("wake replayed as user message: history %v != live %v", hist, live)
	}
}

// N8: Grok now resumes via session/load (it advertises loadSession + resume). Live state
// notifications Grok sends during load (background_tasks, model_changed; see
// testdata/grok/11-load-resume.jsonl lines 15-16, no isReplay marker) are dropped by the new
// processLoadReplayFrames, which skips every non-"session/update" frame. Before 39072ca Grok
// used session/resume and these frames were dispatched. Result: a running background task is
// invisible after resume and CanIdleRelease() lets the holder be released under it.
func TestZZRev6GrokLoadResumeDropsLiveStateNotifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bg := `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"background_tasks","tasks":[{"task_id":"bg-1","command":"sleep 600","description":"long job","kind":"shell","status":"running"}]}}}`
	mc := `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"model_changed","model_id":"grok-4.7-build-fast","reasoning_effort":"low"}}}`
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: bg},
		runtimetest.RecordingEntry{Dir: "in", Line: mc},
		runtimetest.RecordingEntry{Dir: "in", Line: grokNewResp},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-z6-n8"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-z6-n8", Cwd: "/home/me/proj", ResumeNativeID: "grok-sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	_ = collectForWindow(r.Events(), 150*time.Millisecond)
	t.Logf("handshake writes: %v", tr.WriteLines())
	tasks, _ := r.BackgroundTasks(ctx)
	ok, why := r.CanIdleRelease()
	t.Logf("tasks=%+v CanIdleRelease=%v (%s) effort=%q", tasks, ok, why, r.(*acpRunner).currentOptions().Effort)
	if len(tasks) == 0 {
		t.Errorf("background_tasks sent during session/load was dropped: BackgroundTasks() empty")
	}
	if ok {
		t.Errorf("CanIdleRelease()=true while Grok reported a running background task during resume")
	}
	if e := r.(*acpRunner).currentOptions().Effort; e != "low" {
		t.Errorf("model_changed during session/load dropped: effort=%q want low", e)
	}
}

// N9: any unrelated readLoop event during the pending write (here an Agy usage_update) is
// tagged with the reserved TurnID and commits it (TurnStarted + seq saved). If the write then
// fails, the turn is settled as failed and its number stays consumed: "write failure = zero
// events, zero numbers" does not hold, and the next real prompt is turn-...-2 while the native
// transcript has one user message.
func TestZZRev6UnrelatedEventDuringPendingWriteConsumesSeq(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(agyInitResp, agyNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewAgyAdapter(), tr, "h-z6-n9")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "never-delivered"})
		sendErr <- err
	}()
	<-tr.entered
	base.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"usage_update","used":1200,"size":200000}}}`)
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	tr.release <- errors.New("write: broken pipe")
	if err := <-sendErr; err == nil {
		t.Fatal("expected write failure")
	}
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "first-real"}); err != nil {
		t.Fatal(err)
	}
	var lastID int64
	for _, l := range base.WriteLines() {
		var m struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal([]byte(l), &m) == nil && m.Method == "session/prompt" {
			lastID = m.ID
		}
	}
	base.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, lastID))
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		te, ok := ev.(runtime.TurnEndedEvent)
		return ok && te.Status == runtime.TurnCompleted
	})...)
	var ids []string
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID+"("+ts.Prompt+")")
		}
	}
	t.Logf("TurnStarted: %v", ids)
	if len(ids) != 1 || ids[0] != "turn-agy-sess-1-1(first-real)" {
		t.Errorf("failed write produced events / consumed a number: TurnStarted=%v, want only turn-agy-sess-1-1(first-real)", ids)
	}
}

// N10: X5 race with an attachment-only prompt. activePromptText is "", so neither the new
// entries-text match nor the runningText mismatch clause can mark the running non-prefixed
// wake as foreign: the user turn is bound to the wake's promptId and our own prompt is
// tracked as a ghost queue item. (Grok's entry text for an image-only prompt is unknown; both
// "" and a placeholder fail the same way.)
func TestZZRev6ImageOnlySendRacingWakeBindsWake(t *testing.T) {
	for _, entryText := range []string{"", "[Image #1]"} {
		t.Run(fmt.Sprintf("entry=%q", entryText), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: "h-z6-n10"}, nil
			}
			r0, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-z6-n10", Cwd: "/home/me/proj"})
			if err != nil {
				t.Fatal(err)
			}
			r := r0.(*acpRunner)
			defer tr.Detach()
			host.SeedBlob(r.Ref().SessionID(), "b1", "image/png", makePNG(64, 64))
			if _, err := r.Send(ctx, runtime.TurnInput{ClientMsgID: "c-img", Attachments: []runtime.Attachment{{Mime: "image/png", BlobID: "b1", Width: 64, Height: 64}}}); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(entryText)
			tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","runningPromptId":"loop-wake-1","runningKind":"prompt","runningText":"scheduled check","entries":[{"id":"p-img","text":` + string(b) + `}]}}`)
			evs := collectForWindow(r.Events(), 150*time.Millisecond)
			r.mu.Lock()
			bound := r.activeNativePromptID
			r.mu.Unlock()
			ghost := false
			for _, ev := range evs {
				if q, ok := ev.(runtime.QueueEvent); ok && q.MessageID == "p-img" && q.State == runtime.QueueQueued {
					ghost = true
				}
			}
			t.Logf("activeNativePromptID=%q ghostQueued=%v", bound, ghost)
			if bound == "loop-wake-1" {
				t.Errorf("image-only user turn bound to the foreign wake promptId")
			}
			if ghost {
				t.Errorf("our own image-only prompt surfaced as a ghost QueueQueued item")
			}
		})
	}
}
