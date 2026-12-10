package acp

import (
	"context"
	"encoding/json"
	"errors"
	mathrand "math/rand"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// R9-A: a wake Grok queued behind turn A makes Send(now_if_idle) busy. RuntimeEnv
// retries only after a TurnEnded or an answered card. If the entry leaves Grok's
// queue without running (for example Grok drops it with the cancelled turn), no
// such event comes: the drained message stays queued while the agent is idle.
func TestR9GrokTrackedWakeLeavesWithoutRunningNoRetrySignal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r9-a")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Q("pA", "A", "task-completed-W=bg done"))
	tr.PushStdoutLine(r8Q("", "", "task-completed-W=bg done"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })

	// RuntimeEnv drains: refused, the wake is ahead.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send B with a queued wake = %v, want ErrTurnBusy", err)
	}
	// The entry leaves without running.
	tr.PushStdoutLine(r8Q("", ""))
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent, runtime.InteractionClosedEvent:
			return
		case runtime.SessionMetaEvent:
			// Round-9 fix (acp-fix9 mid 2): the retry signal is an Idle SessionMetaEvent.
			if e.Idle != nil && *e.Idle {
				if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err != nil {
					t.Fatalf("retried Send B after the Idle signal: %v", err)
				}
				return
			}
		}
	}
	// Send would now succeed, but nobody calls it.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err != nil {
		t.Logf("Send B after the entry left: %v", err)
	}
	rev2Dump(t, evs)
	t.Fatalf("Send was refused for a queued wake that left Grok's queue without a turn; no TurnEnded/InteractionClosed follows, so RuntimeEnv never retries the drained message")
}

// R9-B: the user's own prompt tracked as a queue entry (its queue text is not an
// exact match and another entry waits with it). Before round 8 it was bound to the
// user's turn when it started; now anything that left trackedQueue is a wake.
func TestR9GrokUserPromptFromTrackedQueueBecomesWake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r9-b")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	// A scheduled task fired at the same time; Grok lists both, the user's prompt
	// with text that is not byte-equal (here: a trailing newline Grok kept).
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this\n"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this\n"))
	tr.PushStdoutLine(r8Chunk("sched-1", "tick"))
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this\n"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	if testing.Verbose() {
		rev2Dump(t, evs)
	}
	turnOf := map[string]runtime.TurnStartedEvent{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			turnOf[e.TurnID] = e
		case runtime.MessageEvent:
			if e.Role == runtime.RoleAssistant && turnOf[e.TurnID].ClientMsgID == "c-b" && e.Text != "answer to B" {
				rev2Dump(t, evs)
				t.Fatalf("user turn c-b holds assistant text %q; the scheduled wake's output %q belongs to its own turn", e.Text, "tick")
			}
		case runtime.TurnEndedEvent:
			t.Logf("TurnEnded %s anchor=%q trigger-of-start=%s", e.TurnID, e.NativeAnchor, turnOf[e.TurnID].Trigger)
			if ts := turnOf[e.TurnID]; ts.ClientMsgID == "c-b" && e.NativeAnchor != "" && e.NativeAnchor != "pB" {
				rev2Dump(t, evs)
				t.Fatalf("user turn c-b anchored %q, want pB", e.NativeAnchor)
			}
		}
	}
}

// R9-C: contract (Runtime.ReadHistory): with stable anchors "catch-up appends by
// anchor or cursor", and RuntimeEnv's ingestHistory appends the batch's turns.
// The round-8 cursor stops before an open trailing turn and the next read sends
// that turn again with the same TurnID: appended, the turn is there twice.
func TestR9HistoryCatchUpResendAppendsTurnTwice(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	done := func(pid string) rpcMessage {
		return rpcMessage{Method: "_x.ai/session_notification", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}`)}
	}
	first := []rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a"), done("p1"), upd("p2", "user_message_chunk", "two"), upd("p2", "agent_message_chunk", "b")}
	ev1, u1 := coalesceReplayHistory(first, time.Unix(0, 0))
	b1 := sliceHistoryBatch(historyLoad{historyID: "h", events: ev1, unstable: u1}, "", true)
	later := append(append([]rpcMessage(nil), first...), done("p2"), upd("p3", "user_message_chunk", "three"), upd("p3", "agent_message_chunk", "c"), done("p3"))
	ev2, u2 := coalesceReplayHistory(later, time.Unix(0, 0))
	b2 := sliceHistoryBatch(historyLoad{historyID: "h", events: ev2, unstable: u2}, b1.Cursor, true)
	if b2.Reset || b2.UnstableAnchors {
		return // a whole reload replaces: fine
	}
	// Consumer: append (runtimeenv ingestHistory with rewrite=false).
	seen := map[string]int{}
	for _, ev := range append(append([]runtime.Event(nil), b1.Events...), b2.Events...) {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			seen[ts.TurnID]++
		}
	}
	for id, n := range seen {
		if n > 1 {
			t.Errorf("turn %s appended %d times across the first read and the catch-up (cursor %q)", id, n, b1.Cursor)
		}
	}
}

// R9-D: a steer whose turn ended before Grok answered the interject is handed back
// (QueueDiscarded) and RuntimeEnv queues it again. If Grok then echoes it as an
// interjection (it did take it), the user's words reach the agent twice: once
// now, once from the queue.
func TestR9GrokDiscardedSteerEchoedLater(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r9-d")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"also this"}}`)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	discarded, echoed := false, false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-steer" && e.State == runtime.QueueDiscarded {
				discarded = true
			}
		case runtime.MessageEvent:
			if e.Interjection && e.Text == "also this" {
				echoed = true
			}
		}
	}
	if discarded && echoed {
		rev2Dump(t, evs)
		t.Fatalf("steer c-steer was handed back (QueueDiscarded) and also echoed as taken by the agent: RuntimeEnv sends it again")
	}
}

// R9-E: within the cache TTL a catch-up read at the round-8 cursor (before the
// open trailing turn) is served from the cached load, so it returns the same
// unfinished turn again instead of reading the transcript.
func TestR9HistoryCursorBeforeOpenTurnServedFromStaleCache(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	ev1, u1 := coalesceReplayHistory([]rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a")}, time.Unix(0, 0))
	a := NewGrokAdapter()
	h := historyLoad{historyID: encodeHistoryID("sess-x", "/home/me/project"), events: ev1, unstable: u1}
	now := time.Unix(1000, 0)
	a.putCachedHistory("sess-x", "/home/me/project", h, now)
	b1 := sliceHistoryBatch(h, "", true)
	b2, cached := a.tryServeCachedHistoryPage("sess-x", "/home/me/project", mustAtoi(t, b1.Cursor), now.Add(2*time.Second))
	if cached {
		t.Fatalf("catch-up at cursor %s served from the cache (%d events, cursor %s): the open turn is never re-read within the TTL", b1.Cursor, len(b2.Events), b2.Cursor)
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			t.Fatalf("cursor %q", s)
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// R9-B2: same as R9-B with exact text: a scheduled task that fired as the user's
// Send went out runs first, its output streams while the user's prompt waits in
// Grok's queue. Its output must not land in the user's turn.
func TestR9GrokWakeOutputBeforeUserPromptAttributedToUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r9-b2")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Chunk("sched-1", "tick"))
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	turnOf := map[string]runtime.TurnStartedEvent{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			turnOf[e.TurnID] = e
		case runtime.MessageEvent:
			if e.Role == runtime.RoleAssistant && turnOf[e.TurnID].ClientMsgID == "c-b" && e.Text != "answer to B" {
				rev2Dump(t, evs)
				t.Fatalf("user turn c-b holds assistant text %q", e.Text)
			}
		}
	}
}

// R9-F: Grok answers the interject with an error (it did not take the steer). The
// entry is dropped with an api_error notice only: no QueueEvent hands the words
// back, so RuntimeEnv cannot queue them again (contract v4: a steer is never
// silently lost).
func TestR9GrokSteerRefusedByAgentNotHandedBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r9-f")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"no prompt is running"}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID == "c-steer" && q.Text != "" {
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatalf("steer c-steer refused by the agent (RPC error) left no QueueEvent with its text: RuntimeEnv cannot put it back")
}

// R9-G: random interleavings (rev4 simulator): every accepted steer ends exactly
// once, either echoed as an interjection with its ClientMsgID or handed back
// (QueueDiscarded), and no interjection echo is left without an owner.
func TestR9RandomInterleavingSteersResolvedOnce(t *testing.T) {
	bad := 0
	rev6SnapHook = func(t *testing.T, iter int, evs []runtime.Event, trace []string) {
		echo := map[string]int{}
		disc := map[string]int{}
		orphan := 0
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.MessageEvent:
				if e.Interjection {
					if e.ClientMsgID == "" {
						orphan++
					} else {
						echo[e.ClientMsgID]++
					}
				}
			case runtime.QueueEvent:
				if e.State == runtime.QueueDiscarded {
					disc[e.ClientMsgID]++
				}
			}
		}
		report := func(format string, args ...any) {
			bad++
			if bad <= 5 {
				t.Errorf("iter %d: "+format+"\ntrace=%v", append(append([]any{iter}, args...), trace)...)
			}
		}
		for id, n := range disc {
			if echo[id]+n > 1 {
				report("steer %s echoed %d times and handed back %d times", id, echo[id], n)
			}
		}
		if orphan > 0 && len(disc) > 0 {
			report("%d interjection echo(es) with no ClientMsgID while %d steer(s) were handed back", orphan, len(disc))
		}
	}
	defer func() { rev6SnapHook = nil }()
	for seed := int64(1); seed <= int64(stressRuns(2, 12)); seed++ {
		rng := mathrand.New(mathrand.NewSource(seed))
		for iter := range 300 {
			runGrokRandomInterleavingIter(t, rng, int(seed)*1000+iter)
		}
	}
	if bad > 0 {
		t.Errorf("%d steer violations", bad)
	}
}

// R9-H: the round-8 test stops at ErrTurnBusy. Continue: the queued wake runs as
// its own turn with its output, its TurnEnded lets RuntimeEnv retry, and the
// retried Send starts B.
func TestR9GrokQueuedWakeRunsThenRetryStarts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r9-h")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Q("pA", "A", "task-completed-Q=bg done"))
	tr.PushStdoutLine(r8Q("", "", "task-completed-Q=bg done"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send B = %v, want ErrTurnBusy", err)
	}
	tr.PushStdoutLine(r8Q("task-completed-Q", "bg done"))
	tr.PushStdoutLine(r8Chunk("task-completed-Q", "wake output"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(r8Done("task-completed-Q"))
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	var wake runtime.TurnStartedEvent
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			wake = e
		case runtime.MessageEvent:
			if e.Role == runtime.RoleAssistant && e.TurnID != wake.TurnID {
				t.Errorf("wake output outside the wake turn")
			}
		}
	}
	if wake.Trigger != runtime.TriggerBackgroundWake || wake.TriggerTaskID != "Q" {
		rev2Dump(t, evs)
		t.Fatalf("wake turn = %+v", wake)
	}
	res, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
	if err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("retried Send B = %+v %v", res, err)
	}
}

// R9-I (probe): in real Grok load recordings, is the last turn of the history closed
// (TurnEnded)? If not, the round-8 cursor never moves past it.
func TestR9ProbeRealLoadTrailingTurnClosed(t *testing.T) {
	for _, f := range []string{"testdata/grok/18-interject-load.jsonl", "testdata/grok/19-wake-load.jsonl", "testdata/grok/20-loop-load.jsonl", "testdata/grok/22-compact-load.jsonl", "testdata/grok/23-reject-load.jsonl", "testdata/grok/24-image-only-load.jsonl", "testdata/grok/11-load-resume.jsonl"} {
		evs, unstable := coalesceReplayHistory(r8LoadFrames(t, f), time.Unix(0, 0))
		b := sliceHistoryBatch(historyLoad{historyID: "h", events: evs, unstable: unstable}, "", true)
		t.Logf("%s: %d events, cursor %s, trailing open at %d", f, len(evs), b.Cursor, trailingOpenTurnStart(evs))
	}
}
