package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round 10 (acp-fix10): tests for the fixes and for the mutants that survived.

// The flaky "CheckpointEvent tagged <turn> precedes its TurnStarted": a user Send
// commits its turn under r.mu alone while readLoop is between flushing owed
// TurnStarted events and taking r.mu for a checkpoint. The hook lands a commit
// exactly there.
func TestR10CheckpointNeverPrecedesTurnStarted(t *testing.T) {
	ctx, tr, rr := r9Open(t, "h-r10f-race")
	r := rr.(*acpRunner)
	var once sync.Once
	hook := func() {
		once.Do(func() {
			r.mu.Lock()
			r.inTurn = true
			r.turnExpectsRPC = true
			r.activeTurnID = "t_hook"
			r.owedTurnStart = &runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{TurnID: "t_hook"}, Trigger: runtime.TriggerUser}
			r.mu.Unlock()
		})
	}
	testHookBeforeSnapshotLock.Store(&hook)
	defer testHookBeforeSnapshotLock.Store(nil)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"x"}}}`)
	evs := runtimetest.CollectUntil(t, ctx, rr.Events(), func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.TurnStartedEvent)
		return ok && ts.TurnID == "t_hook"
	})
	for _, ev := range evs {
		if cp, ok := ev.(runtime.CheckpointEvent); ok && (cp.TurnID == "t_hook" || cp.State.ActiveTurnID == "t_hook") {
			t.Fatalf("checkpoint seq %d tagged t_hook before its TurnStarted", cp.Seq)
		}
	}
}

// The same race through the random interleavings: a pause where the commit lands
// makes it show up in the existing invariant (checkpoint before TurnStarted).
func TestR10RandomInterleavingSnapshotWindow(t *testing.T) {
	hook := func() { time.Sleep(20 * time.Microsecond) }
	testHookBeforeSnapshotLock.Store(&hook)
	defer testHookBeforeSnapshotLock.Store(nil)
	seeds := int64(4)
	if testing.Short() {
		seeds = 1
	}
	for seed := int64(201); seed < 201+seeds; seed++ {
		rng := mathrand.New(mathrand.NewSource(seed))
		for iter := range 300 {
			runGrokRandomInterleavingIter(t, rng, int(seed)*1000+iter)
		}
	}
}

// The failing sequence from the runtimeenv fixer's run, fixed: Send, chunk, steer,
// end notifications, unconfirmed interrupt, a wake that starts and ends, a second
// unconfirmed interrupt. No checkpoint carries a turn before its TurnStarted.
func TestR10ReportedCheckpointSequence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r10f-seq"}, nil
	}
	ad := NewGrokAdapter(WithInterruptConfirmTimeout(5 * time.Millisecond))
	rr, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r10f-seq", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	hook := func() { time.Sleep(50 * time.Microsecond) }
	testHookBeforeSnapshotLock.Store(&hook)
	defer testHookBeforeSnapshotLock.Store(nil)

	if _, err := rr.Send(ctx, runtime.TurnInput{Text: "user-1", ClientMsgID: "c-u-1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("p-u-1", "user-1"))
	tr.PushStdoutLine(r8Chunk("p-u-1", "chunk"))
	if _, err := rr.Send(ctx, runtime.TurnInput{Text: "nudge", When: runtime.WhenSteer, ClientMsgID: "c-st"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Done("p-u-1"))
	_, _ = rr.Interrupt(ctx)
	tr.PushStdoutLine(r8Q("task-completed-W3", "wake-3"))
	tr.PushStdoutLine(r8Done("task-completed-W3"))
	_, _ = rr.Interrupt(ctx)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{}}`)
	evs := collectForWindow(rr.Events(), 300*time.Millisecond)
	started := map[string]bool{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			started[e.TurnID] = true
		case runtime.CheckpointEvent:
			if id := e.TurnID; id != "" && !started[id] {
				rev2Dump(t, evs)
				t.Fatalf("checkpoint seq %d tagged %s before its TurnStarted", e.Seq, id)
			}
		}
	}
}

// Held wake output: past the byte limit it is dropped, never put in the running
// turn, and the wake's turn says how much was dropped.
func TestR10HeldWakeOutputByteLimitNotice(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-bytes")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	big := strings.Repeat("x", 64<<10)
	for range 5 {
		tr.PushStdoutLine(r8Chunk("sched-1", big))
	}
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 800*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	var wake string
	for _, s := range starts {
		if s.ClientMsgID == "c-b" && text[s.TurnID] != "answer to B" {
			t.Fatalf("user turn holds %d bytes besides its answer", len(text[s.TurnID]))
		}
		if anchors[s.TurnID] == "sched-1" {
			wake = s.TurnID
		}
	}
	deltas := 0
	for _, ev := range evs {
		if d, ok := ev.(runtime.TextDeltaEvent); ok && d.TurnID == wake && wake != "" {
			deltas += len(d.Delta)
		}
	}
	if wake == "" || deltas != 3*len(big) {
		t.Fatalf("wake turn %q streamed %d bytes, want the 3 chunks under the limit (%d)", wake, deltas, 3*len(big))
	}
	for _, ev := range evs {
		if n, ok := ev.(runtime.NoticeEvent); ok && n.TurnID == wake && n.NoticeKind == "warning" && strings.Contains(n.Text, "dropped") {
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("no notice in the wake's turn about the dropped output")
}

// Held wake output is in the checkpoint until its turn opens.
func TestR10HeldWakeOutputInCheckpoint(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-cp")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r10Tool("sched-1", "tool_call", ""))
	tr.PushStdoutLine(r10Tool("", "tool_call_update", "in_progress"))
	tr.PushStdoutLine(r8Chunk("sched-1", "tick"))
	var last adapterState
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		last = adapterState{}
		_ = json.Unmarshal(cp.State.AdapterState, &last)
		return last.HeldForPendingNext != nil && len(last.HeldForPendingNext.Updates) == 3
	})
	if !last.HeldForPendingNext.ToolIDs["call-w1"] {
		t.Fatalf("held tool ids %v, want call-w1", last.HeldForPendingNext.ToolIDs)
	}
	for _, ev := range collectForWindow(r.Events(), 100*time.Millisecond) {
		if u, ok := ev.(runtime.ToolUpdatedEvent); ok && u.ToolUseID == "call-w1" {
			t.Fatalf("the held tool's update was handled in the running turn: %+v", u)
		}
	}
}

// Low 2 / N13: a refused steer carries the agent's error as its reason.
// (TestR9SteerAnsweredAfterTurnEnd/refused checks it too.)

// N02-N05: the Idle signal needs the agent idle: no turn running (N02), no user
// Send in flight (N03), no wake waiting to open (N04); and the refusal that arms
// it only counts when nothing else made the Send busy (N05).
func TestR10IdleSignalOnlyWhenNothingRuns(t *testing.T) {
	setup := func(t *testing.T, hid string) (context.Context, *runtimetest.ReplayTransport, runtime.Runner) {
		ctx, tr, r := r9Open(t, hid)
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(r8Q("pA", "A"))
		tr.PushStdoutLine(r8Q("pA", "A", "task-completed-W=bg done"))
		tr.PushStdoutLine(r8Q("", "", "task-completed-W=bg done"))
		tr.PushStdoutLine(r8Done("pA"))
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		return ctx, tr, r
	}
	noIdle := func(t *testing.T, evs []runtime.Event) {
		t.Helper()
		for _, ev := range evs {
			if m, ok := ev.(runtime.SessionMetaEvent); ok && m.Idle != nil {
				rev2Dump(t, evs)
				t.Fatalf("Idle signal %+v while the agent is not idle", m)
			}
		}
	}
	t.Run("turn_running", func(t *testing.T) { // N02
		ctx, tr, r := setup(t, "h-r10f-idle-turn")
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err == nil {
			t.Fatal("Send B not refused")
		}
		// The agent starts a turn of its own (not from the queue), then the entry leaves.
		tr.PushStdoutLine(r8Chunk("cont-1", "thinking on"))
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
		tr.PushStdoutLine(r8Q("", ""))
		noIdle(t, collectForWindow(r.Events(), 200*time.Millisecond))
	})
	t.Run("wake_waiting", func(t *testing.T) { // N04
		ctx, tr, r := setup(t, "h-r10f-idle-next")
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err == nil {
			t.Fatal("Send B not refused")
		}
		ar := r.(*acpRunner)
		ar.mu.Lock()
		ar.pendingNext = grokWakeTurn("sched-9", "tick")
		ar.mu.Unlock()
		tr.PushStdoutLine(r8Q("", ""))
		noIdle(t, collectForWindow(r.Events(), 200*time.Millisecond))
		_ = ctx
	})
	t.Run("send_in_flight", func(t *testing.T) { // N03
		ctx, tr, r := setup(t, "h-r10f-idle-send")
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err == nil {
			t.Fatal("Send B not refused")
		}
		ar := r.(*acpRunner)
		ar.mu.Lock()
		ar.pendingUserTurn = &pendingUserTurn{state: pendingWriting, done: make(chan struct{})}
		ar.mu.Unlock()
		tr.PushStdoutLine(r8Q("", ""))
		evs := collectForWindow(r.Events(), 200*time.Millisecond)
		ar.mu.Lock()
		ar.pendingUserTurn = nil
		ar.mu.Unlock()
		noIdle(t, evs)
		_ = ctx
	})
	t.Run("busy_for_turn_not_queue", func(t *testing.T) { // N05
		ctx, tr, r := r9Open(t, "h-r10f-idle-arm")
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(r8Q("pA", "A"))
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"__b__"}}}`)
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			m, ok := ev.(runtime.SessionMetaEvent)
			return ok && m.Title == "__b__"
		})
		// Refused because turn A runs, not for Grok's queue.
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err == nil {
			t.Fatal("Send B not refused")
		}
		tr.PushStdoutLine(r8Done("pA"))
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		tr.PushStdoutLine(r8Q("", "", "task-completed-X=bg done"))
		tr.PushStdoutLine(r8Q("", ""))
		noIdle(t, collectForWindow(r.Events(), 200*time.Millisecond))
	})
}

// N06: a prompt that starts from Grok's queue is bound to the user's turn only if
// it is not a prompt Grok wrote itself. (N07's empty-text guard was removed: the
// queued texts now compare exactly as at entry time, see handleQueueChanged.)
func TestR10QueuedPromptBindGuards(t *testing.T) {
	t.Run("wake_with_user_text", func(t *testing.T) { // N06
		ctx, tr, r := r9Open(t, "h-r10f-bind-wake")
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "bg done", ClientMsgID: "c-a"}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(r8Q("", "", "task-completed-Q=bg done", "pA=bg done pl"))
		tr.PushStdoutLine(r8Q("task-completed-Q", "bg done", "pA=bg done pl"))
		tr.PushStdoutLine(r8Chunk("task-completed-Q", "wake out"))
		tr.PushStdoutLine(r8Done("task-completed-Q"))
		tr.PushStdoutLine(r8Q("pA", "bg done"))
		tr.PushStdoutLine(r8Chunk("pA", "answer"))
		tr.PushStdoutLine(r8Done("pA"))
		tr.PushStdoutLine(r8Q("", ""))
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
		evs := collectForWindow(r.Events(), 500*time.Millisecond)
		starts, text, anchors := r9Turns(evs)
		for _, s := range starts {
			if s.ClientMsgID == "c-a" && (anchors[s.TurnID] != "pA" || text[s.TurnID] != "answer") {
				rev2Dump(t, evs)
				t.Fatalf("user turn: anchor %q text %q, want pA and its answer", anchors[s.TurnID], text[s.TurnID])
			}
		}
	})
}

// Recording 28 (grok 1.0.77): a steer accepted in the stop-hook window, after the
// model's last call. Grok runs it as a turn of its own (interject-fallback-…)
// right after the turn: that turn (Trigger user, the steer's ClientMsgID) is the
// steer's one outcome.
func TestR10RecordedSteerInStopHookRunsAsOwnTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/28-steer-stop-hook-live.jsonl")
	rr.send(runtime.TurnInput{Text: "Do not use any tools. Write a numbered list of 8 short facts about rivers, one per line.", ClientMsgID: "c-a"})
	evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	evs = append(evs, collectForWindow(rr.r.Events(), 100*time.Millisecond)...)
	if res, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Also end your answer with the word STEER_OK.", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	ends := 0
	evs = append(evs, rr.until(func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})...)
	r9WantTaken(t, evs, "c-steer", "Also end your answer with the word STEER_OK.")
	starts, text, anchors := r9Turns(evs)
	var fallback runtime.TurnStartedEvent
	for _, s := range starts {
		if strings.HasPrefix(anchors[s.TurnID], grokSteerFallbackPrefix) {
			fallback = s
		}
	}
	if fallback.TurnID == "" || fallback.Trigger != runtime.TriggerUser || !fallback.AgentInitiated || fallback.ClientMsgID != "c-steer" ||
		!strings.HasSuffix(strings.TrimSpace(text[fallback.TurnID]), "STEER_OK") {
		rev2Dump(t, evs)
		t.Fatalf("fallback turn = %+v (%q), want the steer's turn ending with STEER_OK", fallback, text[fallback.TurnID])
	}
	rr.send(runtime.TurnInput{Text: "Reply exactly C_OK.", ClientMsgID: "c-c"})
	rr.untilTurnEnds(1)
	rev6AssertRandomIDs(t, rr.live, 3)
}

// Recording 29: a steer accepted before the model's first call is read in the
// same turn: taken, no turn of its own.
func TestR10RecordedSteerAtTurnStartReadInTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/29-steer-turn-start-live.jsonl")
	rr.send(runtime.TurnInput{Text: "Do not use any tools. Write a numbered list of 8 short facts about rivers, one per line.", ClientMsgID: "c-a"})
	evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Also end your answer with the word STEER_OK.", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	r9WantTaken(t, evs, "c-steer", "Also end your answer with the word STEER_OK.")
	rr.send(runtime.TurnInput{Text: "Reply exactly C_OK.", ClientMsgID: "c-c"})
	rr.untilTurnEnds(1)
	rev6AssertRandomIDs(t, rr.live, 2)
}

// Recording 31: a steer accepted while a tool runs, then the user cancels. Grok
// drops it (no fallback turn): the steer is cancelled, not handed back.
func TestR10RecordedSteerThenCancelCancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(WithInterruptConfirmTimeout(2*time.Second)), "grok/31-steer-then-cancel-live.jsonl")
	rr.send(runtime.TurnInput{Text: "Run the shell command `sleep 20` in the foreground and wait for it to finish, then reply exactly A_DONE.", ClientMsgID: "c-a"})
	evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	if _, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Also end your answer with the word STEER_OK.", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, collectForWindow(rr.r.Events(), 100*time.Millisecond)...)
	if _, err := rr.r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, collectForWindow(rr.r.Events(), 300*time.Millisecond)...)
	r9WantHandback(t, evs, "c-steer", "Also end your answer with the word STEER_OK.", runtime.QueueCancelled)
	rr.live = append(rr.live, rev6TurnStarts(evs)...)
	res, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Reply exactly C_OK.", ClientMsgID: "c-c"})
	if err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send after the cancel = %+v %v", res, err)
	}
	rr.untilTurnEnds(1)
}

// Recordings 28 and 30 in history: the fallback turn reads back as live does: a
// user-triggered, agent-initiated turn anchored at its interject-fallback- promptId.
func TestR10HistoryFallbackTurn(t *testing.T) {
	for _, f := range []string{"testdata/grok/28-steer-stop-hook-load.jsonl", "testdata/grok/30-steer-after-turn-load.jsonl"} {
		evs, _ := coalesceReplayHistory(r8LoadFrames(t, f), time.Unix(0, 0))
		found := false
		for _, ev := range evs {
			if ts, ok := ev.(runtime.TurnStartedEvent); ok && strings.HasPrefix(ts.NativeAnchor, grokSteerFallbackPrefix) {
				found = true
				if ts.Trigger != runtime.TriggerUser || !ts.AgentInitiated || ts.Prompt != "Also end your answer with the word STEER_OK." {
					t.Errorf("%s: fallback turn = %+v", f, ts)
				}
			}
		}
		if !found {
			rev2Dump(t, evs)
			t.Errorf("%s: no fallback turn in history", f)
		}
	}
}

// N15: output of the running turn's own prompt is never held, even when the
// same promptId also waits in pendingNext (defensive: the held copy would only
// replay into a duplicate turn).
func TestR10ActivePromptOutputNeverHeld(t *testing.T) {
	ctx, tr, rr := r9Open(t, "h-r10f-n15")
	if _, err := rr.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"__b__"}}}`)
	runtimetest.CollectUntil(t, ctx, rr.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.SessionMetaEvent)
		return ok && m.Title == "__b__"
	})
	r := rr.(*acpRunner)
	r.mu.Lock()
	r.pendingNext = grokWakeTurn("pA", "A")
	r.mu.Unlock()
	tr.PushStdoutLine(r8Chunk("pA", "answer"))
	evs := runtimetest.CollectUntil(t, ctx, rr.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })
	if d := evs[len(evs)-1].(runtime.TextDeltaEvent); d.Delta != "answer" {
		t.Fatalf("delta %q", d.Delta)
	}
	r.mu.Lock()
	r.pendingNext = nil
	r.mu.Unlock()
}

// S6: an echo for a steer whose turn already ended makes it wait for its fallback
// turn, even before the interject's answer (Grok runs it as a turn of its own).
func TestR10EchoAfterTurnEndTakenAtOnce(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-echo-idle")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(r10Echo)
	r9Fallback(tr, "1", "also this")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r9WantTaken(t, evs, "c-steer", "also this")
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.ClientMsgID == "c-steer" {
			return
		}
	}
	t.Fatal("the fallback turn did not claim the steer")
}

// S7: the echo goes to the steer with its exact text, so that steer counts as
// accepted when its turn ends even though its answer has not come yet.
func TestR10EchoByTextAcceptsItsSteer(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-echo-text")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	for _, st := range []struct{ id, text string }{{"c-1", "first"}, {"c-2", "second"}} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: st.text, When: runtime.WhenSteer, ClientMsgID: st.id}); err != nil {
			t.Fatal(err)
		}
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"second"}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	r9Fallback(tr, "1", "first")
	r9Fallback(tr, "2", "second")
	evs = append(evs, collectForWindow(r.Events(), 400*time.Millisecond)...)
	r9WantTaken(t, evs, "c-1", "first")
	r9WantTaken(t, evs, "c-2", "second")
}

// S9: a steer already reported taken is not handed back when the process exits
// before its echo came.
func TestR10ExitKeepsTakenSteerTaken(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-exit")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Chunk("pA", "read it"))
	tr.PushExit(1, "killed")
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	r9WantTaken(t, evs, "c-steer", "also this")
}

// S10: StillQueued lists only steers whose outcome is open, not ones already taken.
func TestR10StillQueuedSkipsTakenSteers(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-still")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "taken", When: runtime.WhenSteer, ClientMsgID: "c-taken"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Chunk("pA", "read it"))
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.ClientMsgID == "c-taken"
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "open", When: runtime.WhenSteer, ClientMsgID: "c-open"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`)
	}()
	res, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.StillQueued) != 1 || res.StillQueued[0] != "c-open" {
		t.Fatalf("StillQueued = %v, want [c-open]", res.StillQueued)
	}
}

// S12, round 12 M-2: a turn that fails before the model read an accepted steer
// leaves it awaiting its fallback (whether Grok runs one after a failure is
// unverified); with none, the settle timer hands it back. Send stays busy meanwhile.
func TestR10FailedTurnHandsBackUnreadSteer(t *testing.T) {
	prev := steerSettleTimeout.Load()
	steerSettleTimeout.Store(int64(200 * time.Millisecond))
	defer steerSettleTimeout.Store(prev)
	ctx, tr, r := r9Open(t, "h-r10f-failed")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"model unavailable"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if te := evs[len(evs)-1].(runtime.TurnEndedEvent); te.Status != runtime.TurnFailed {
		t.Fatalf("turn status %s, want failed", te.Status)
	}
	if hb, _ := r9Steers(evs, "c-steer"); len(hb) != 0 {
		t.Fatalf("handed back at the failure: %+v", hb)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-n"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send after the failure = %v, want ErrTurnBusy", err)
	}
	evs = append(evs, collectForWindow(r.Events(), 500*time.Millisecond)...)
	r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
}

// H6: held output is also bounded by frame count (each checkpoint carries it).
func TestR10HeldWakeOutputFrameLimit(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-frames")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	for range maxHeldForPendingNext + 5 {
		tr.PushStdoutLine(r8Chunk("sched-1", "t"))
	}
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	ends := 0
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	deltas, notice := 0, false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TextDeltaEvent:
			deltas++
		case runtime.NoticeEvent:
			notice = notice || strings.Contains(e.Text, "dropped")
		}
	}
	if deltas != maxHeldForPendingNext || !notice {
		t.Fatalf("wake deltas %d (want %d) notice=%v", deltas, maxHeldForPendingNext, notice)
	}
}

// Round 10b. r10bAwaiting leaves steer c-steer accepted and unread when turn A
// ends on its own, so it waits for Grok's fallback turn.
func r10bAwaiting(t *testing.T, hid string) (context.Context, *runtimetest.ReplayTransport, runtime.Runner, []runtime.Event) {
	t.Helper()
	ctx, tr, r := r9Open(t, hid)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r10Echo)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	return ctx, tr, r, evs
}

// The fallback turn's TurnStarted is the steer's outcome: Trigger user,
// AgentInitiated, the steer's ClientMsgID and text, the fallback promptId.
func TestR10bFallbackTurnCarriesSteer(t *testing.T) {
	_, tr, r, evs := r10bAwaiting(t, "h-r10b-fields")
	tr.PushStdoutLine(r8Q(grokSteerFallbackPrefix+"x", "also th"))
	tr.PushStdoutLine(r8Chunk(grokSteerFallbackPrefix+"x", "ok"))
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.AgentInitiated {
			if ts.Trigger != runtime.TriggerUser || ts.ClientMsgID != "c-steer" || ts.Prompt != "also this" || ts.NativeAnchor != grokSteerFallbackPrefix+"x" {
				t.Fatalf("fallback TurnStarted = %+v", ts)
			}
			r9WantTaken(t, evs, "c-steer", "also this")
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("no fallback turn")
}

// Round 11 (recordings 34, 35): a user Interrupt with no turn running does not
// drop a steer waiting for its fallback: Grok still starts the fallback (and the
// cancel may end it at once). The fallback claims the steer: taken once.
func TestR11IdleInterruptKeepsAwaitingSteer(t *testing.T) {
	ctx, tr, r, evs := r10bAwaiting(t, "h-r10b-int")
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	pid := grokSteerFallbackPrefix + "late"
	tr.PushStdoutLine(r8Q(pid, "also this"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"cancelled"}}}`)
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r9WantTaken(t, evs, "c-steer", "also this")
}

func r10bWantUnclaimed(t *testing.T, evs []runtime.Event) {
	t.Helper()
	logged := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			if isGrokSteerFallback(e.NativeAnchor) && (e.ClientMsgID != "" || e.Trigger != runtime.TriggerContinuation || !e.AgentInitiated) {
				t.Fatalf("unclaimed fallback turn = %+v, want an agent continuation without ClientMsgID", e)
			}
		case runtime.RawEvent:
			logged = logged || (e.RawType == "acp:steer_fallback_unclaimed" && !e.Visible)
		}
	}
	if !logged {
		rev2Dump(t, evs)
		t.Fatal("unclaimed fallback turn not logged")
	}
}

// Round 12 M-2 (replaces decision 2): a fallback Grok runs after a failed turn
// is the steer's outcome, taken once, never also handed back.
func TestR10bFallbackAfterFailedTurnAbsorbed(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10b-failed")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"model unavailable"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	r9Fallback(tr, "late", "also this")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	if hb, taken := r9Steers(evs, "c-steer"); len(hb) != 0 || taken != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer: handbacks %+v, taken %d; want taken once by the fallback", hb, taken)
	}
}

// No fallback within two turns started after the steer was written (round 11 low
// 2: the turn it was written in does not count): handed back. A process exit
// while waiting hands it back too.
func TestR10bNoFallbackHandsBack(t *testing.T) {
	t.Run("two_later_turns_end", func(t *testing.T) {
		ctx, tr, r, evs := r10bAwaiting(t, "h-r10b-none")
		for i, pid := range []string{"cont-1", "cont-2"} {
			tr.PushStdoutLine(r8Chunk(pid, "on my own"))
			tr.PushStdoutLine(r8Done(pid))
			evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
			if hb, _ := r9Steers(evs, "c-steer"); i == 0 && len(hb) != 0 {
				t.Fatalf("handed back after one later turn: %+v", hb)
			}
		}
		r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
	})
	t.Run("exit", func(t *testing.T) {
		ctx, tr, r, evs := r10bAwaiting(t, "h-r10b-exit")
		tr.PushExit(1, "killed")
		evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })...)
		r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
	})
	t.Run("timeout", func(t *testing.T) {
		old := steerSettleTimeout.Load()
		steerSettleTimeout.Store(int64(100 * time.Millisecond))
		defer steerSettleTimeout.Store(old)
		_, _, r, evs := r10bAwaiting(t, "h-r10b-timeout")
		evs = append(evs, collectForWindow(r.Events(), 400*time.Millisecond)...)
		r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
	})
}

// Rule 3: history continuation turns are AgentInitiated, as live.
func TestR10bHistoryContinuationAgentInitiated(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	done := func(pid string) rpcMessage {
		return rpcMessage{Method: "_x.ai/session_notification", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}`)}
	}
	evs, _ := coalesceReplayHistory([]rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a"), done("p1"),
		upd("cont-1", "agent_message_chunk", "b"), done("cont-1")}, time.Unix(0, 0))
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.NativeAnchor == "cont-1" {
			if ts.Trigger != runtime.TriggerContinuation || !ts.AgentInitiated {
				t.Fatalf("history continuation = %+v, want AgentInitiated", ts)
			}
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("no continuation turn")
}

// B3: a fallback turn claims the steer with its text, even out of order.
func TestR10bFallbackClaimsByText(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10b-order")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	for i, st := range []struct{ id, text string }{{"c-1", "first"}, {"c-2", "second"}} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: st.text, When: runtime.WhenSteer, ClientMsgID: st.id}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"result":{"status":"queued"}}}`, 4+i))
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	r9Fallback(tr, "two", "second")
	r9Fallback(tr, "one", "first")
	evs = append(evs, collectForWindow(r.Events(), 400*time.Millisecond)...)
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.NativeAnchor == grokSteerFallbackPrefix+"two" && ts.ClientMsgID != "c-2" {
			rev2Dump(t, evs)
			t.Fatalf("fallback for %q claimed by %s", "second", ts.ClientMsgID)
		}
	}
	r9WantTaken(t, evs, "c-1", "first")
	r9WantTaken(t, evs, "c-2", "second")
}

// Round 11 low 1 (was TestR10bFallbackSeenByOutputClaims, which claimed the
// oldest awaiting steer): a fallback turn seen only through its output (no queue
// change with its text) has nothing to claim a steer by. Its frames carry no
// steer text, and its id (interject-fallback-<uuid>) is Grok's own, unrelated to
// the interject request (recordings 28, 30, 32-35). It runs as an unclaimed
// agent turn; the steer stays open. This ordering was never recorded: Grok
// always sent the queue change first. If it happens, the steer is handed back
// later (timer or two turn ends) and delivered twice.
func TestR10bFallbackSeenByOutputUnclaimed(t *testing.T) {
	_, tr, r, evs := r10bAwaiting(t, "h-r10b-output")
	tr.PushStdoutLine(r8Chunk(grokSteerFallbackPrefix+"o", "ok"))
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r10bWantUnclaimed(t, evs)
	if hb, n := r9Steers(evs, "c-steer"); len(hb) != 0 || n != 0 {
		t.Fatalf("steer resolved by a fallback it was not matched to: %+v %d", hb, n)
	}
}

// Round 10c: as the Claude adapter, the claimed fallback turn is preceded by
// QueueStarted for its steer (ClientMsgID, When steer, its text); an unclaimed one
// by none. Both ways a fallback turn is first seen.
func TestR10cQueueStartedBeforeFallbackTurn(t *testing.T) {
	for _, tc := range []struct {
		name string
		push func(tr *runtimetest.ReplayTransport)
	}{
		{"from_queue", func(tr *runtimetest.ReplayTransport) { r9Fallback(tr, "q", "also this") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tr, r, evs := r10bAwaiting(t, "h-r10c-"+tc.name)
			tc.push(tr)
			evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
			started := -1
			for i, ev := range evs {
				switch e := ev.(type) {
				case runtime.QueueEvent:
					if e.ClientMsgID == "c-steer" && e.State == runtime.QueueStarted {
						if started >= 0 || e.When != runtime.WhenSteer || e.Text != "also this" || e.MessageID != "c-steer" {
							t.Fatalf("QueueStarted = %+v (seen before: %v)", e, started >= 0)
						}
						started = i
					}
				case runtime.TurnStartedEvent:
					if e.ClientMsgID == "c-steer" {
						if started < 0 || started != i-1 {
							rev2Dump(t, evs)
							t.Fatalf("TurnStarted at %d, QueueStarted at %d: want QueueStarted right before", i, started)
						}
						return
					}
				}
			}
			rev2Dump(t, evs)
			t.Fatal("no claimed fallback turn")
		})
	}
	t.Run("unclaimed", func(t *testing.T) {
		ctx, tr, r := r9Open(t, "h-r10c-none")
		_ = ctx
		r9Fallback(tr, "x", "nobody's")
		for _, ev := range collectForWindow(r.Events(), 300*time.Millisecond) {
			if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueStarted {
				t.Fatalf("QueueStarted %+v for an unclaimed fallback turn", q)
			}
		}
	})
}

// Round 10c: the started steer ends with QueueCompleted when its fallback turn
// ends, before that TurnEnded (no steer stays "started").
func TestR10cQueueCompletedWhenFallbackTurnEnds(t *testing.T) {
	_, tr, r, evs := r10bAwaiting(t, "h-r10c-done")
	r9Fallback(tr, "q", "also this")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	var states []string
	fallbackTurn := ""
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-steer" {
				states = append(states, string(e.State))
			}
		case runtime.TurnStartedEvent:
			if e.ClientMsgID == "c-steer" {
				fallbackTurn = e.TurnID
			}
		case runtime.TurnEndedEvent:
			if e.TurnID == fallbackTurn && fallbackTurn != "" {
				states = append(states, "turn_ended")
			}
		}
	}
	if strings.Join(states, ",") != "started,completed,turn_ended" {
		rev2Dump(t, evs)
		t.Fatalf("steer lifecycle %v, want started, completed, then the fallback turn's end", states)
	}
}
