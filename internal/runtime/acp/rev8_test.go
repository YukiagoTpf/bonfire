package acp

import (
	"context"
	"encoding/json"
	"errors"
	mathrand "math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// R8-A: random interleavings: a turn's NativeAnchor (start or late-bound end) is
// never another prompt's promptId, and no two turns share one.
func TestR8RandomInterleavingAnchors(t *testing.T) {
	bad := 0
	rev6SnapHook = func(t *testing.T, iter int, evs []runtime.Event, trace []string) {
		startCID := map[string]string{}
		startAnchor := map[string]string{}
		owner := map[string]string{}
		check := func(tid, anchor string) {
			if anchor == "" {
				return
			}
			if cid := startCID[tid]; strings.HasPrefix(cid, "c-u-") {
				want := "p-u-" + strings.TrimPrefix(cid, "c-u-")
				if anchor != want {
					bad++
					if bad <= 5 {
						t.Errorf("iter %d: user turn %s anchored %q, want %q or none\ntrace=%v", iter, cid, anchor, want, trace)
					}
				}
			}
			if o, ok := owner[anchor]; ok && o != tid {
				bad++
				if bad <= 5 {
					t.Errorf("iter %d: anchor %q on two turns\ntrace=%v", iter, anchor, trace)
				}
			}
			owner[anchor] = tid
		}
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				startCID[e.TurnID] = e.ClientMsgID
				startAnchor[e.TurnID] = e.NativeAnchor
				check(e.TurnID, e.NativeAnchor)
			case runtime.TurnEndedEvent:
				if sa := startAnchor[e.TurnID]; sa != "" && e.NativeAnchor != "" && sa != e.NativeAnchor {
					bad++
					t.Errorf("iter %d: turn started with anchor %q ended with %q", iter, sa, e.NativeAnchor)
				}
				check(e.TurnID, e.NativeAnchor)
			}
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
		t.Errorf("%d anchor violations", bad)
	}
}

// r8LoadFrames returns the session/load replay frames of a recording (inbound
// notifications between the session/load request and its reply).
func r8LoadFrames(t *testing.T, path string) []rpcMessage {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var frames []rpcMessage
	inLoad := false
	var loadID string
	for _, l := range strings.Split(string(data), "\n") {
		if l == "" {
			continue
		}
		var e struct{ Dir, Line string }
		if json.Unmarshal([]byte(l), &e) != nil {
			continue
		}
		var m rpcMessage
		if json.Unmarshal([]byte(e.Line), &m) != nil {
			continue
		}
		if e.Dir == "out" && m.Method == "session/load" {
			inLoad, loadID = true, m.idKey()
			continue
		}
		if !inLoad || e.Dir != "in" {
			continue
		}
		if m.hasID() && m.Method == "" && m.idKey() == loadID {
			break
		}
		if m.Method != "" && !m.hasID() {
			switch m.Method {
			case "session/update", "_x.ai/session/update", "_x.ai/session_notification", "x.ai/session_notification":
				frames = append(frames, m)
			}
		}
	}
	return frames
}

// R8-B: a Grok subagent-completed wake is a BackgroundWake with its task id live
// (grokWakeTurn); history labels the same turn TriggerScheduled with no task id.
func TestR8GrokHistorySubagentWakeTrigger(t *testing.T) {
	evs, _ := coalesceReplayHistory(r8LoadFrames(t, "testdata/grok/20-loop-load.jsonl"), time.Unix(0, 0))
	n := 0
	for _, ev := range evs {
		ts, ok := ev.(runtime.TurnStartedEvent)
		if !ok || !strings.HasPrefix(ts.NativeAnchor, "subagent-completed-") {
			continue
		}
		n++
		live := grokWakeTurn(ts.NativeAnchor, "")
		if ts.Trigger != live.Trigger || ts.TriggerTaskID != live.TaskID {
			t.Errorf("history turn %s: trigger=%s task=%q; live gives trigger=%s task=%q", ts.TurnID, ts.Trigger, ts.TriggerTaskID, live.Trigger, live.TaskID)
		}
	}
	if n == 0 {
		t.Fatal("no subagent-completed turn in the recording's history")
	}
}

// R8-C: Grok history (stable anchors) is appended by event index. When the
// trailing turn was mid-message at the first read, the later read coalesces that
// message into one longer MessageEvent at the same index, so the catch-up batch
// starts after it: the rest of the message is lost and the client keeps the
// truncated text.
func TestR8GrokHistoryCatchUpLosesTailOfTrailingMessage(t *testing.T) {
	upd := func(u string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"p1","isReplay":true},"update":` + u + `}`)}
	}
	user := upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hi"}}`)
	a1 := upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hel"}}`)
	a2 := upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"lo world"}}`)
	done := rpcMessage{Method: "_x.ai/session_notification", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"turn_completed","prompt_id":"p1","stop_reason":"end_turn"}}`)}

	ev1, u1 := coalesceReplayHistory([]rpcMessage{user, a1}, time.Unix(0, 0))
	h1 := historyLoad{historyID: "h", events: ev1, unstable: u1}
	b1 := sliceHistoryBatch(h1, "", true)
	ev2, u2 := coalesceReplayHistory([]rpcMessage{user, a1, a2, done}, time.Unix(0, 0))
	b2 := sliceHistoryBatch(historyLoad{historyID: "h", events: ev2, unstable: u2}, b1.Cursor, true)
	if b2.Reset {
		return // a full reload would be correct
	}
	text := ""
	for _, ev := range append(append([]runtime.Event(nil), b1.Events...), b2.Events...) {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleAssistant {
			text += m.Text + "|"
		}
	}
	if !strings.Contains(text, "lo world") {
		t.Fatalf("assistant text seen by the client across first read + catch-up = %q; the tail %q is lost", text, "lo world")
	}
}

func r8Q(running, runningText string, entries ...string) string {
	type ent struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	es := []ent{}
	for _, e := range entries {
		id, text, _ := strings.Cut(e, "=")
		es = append(es, ent{id, text})
	}
	p := map[string]any{"sessionId": gsid, "entries": es}
	if running != "" {
		p["runningPromptId"], p["runningText"], p["runningKind"] = running, runningText, "prompt"
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "_x.ai/queue/changed", "params": p})
	return string(b)
}

func r8Chunk(pid, text string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + text + `"}},"_meta":{"promptId":"` + pid + `"}}}`
}

func r8Done(pid string) string {
	return `{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"` + pid + `","stopReason":"end_turn"}}`
}

// R8-D: a background wake Grok queued behind the user's turn (tracked, not
// started yet) when that turn settles. RuntimeEnv drains its after_turn queue at
// once: Send(B) succeeds, Grok runs the queued wake first and B after it. The
// adapter binds B to the queue entry and ignores the wake as "pre-existing"
// (X5) although it was a known queued item: the wake never gets its own turn and
// its output is attributed to B's turn.
func TestR8GrokQueuedWakeSwallowedByDrainSend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r8-d")
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Chunk("pA", "doing A"))
	// A background task finishes; Grok queues its wake behind A.
	tr.PushStdoutLine(r8Q("pA", "A", "task-completed-Q=bg done"))
	tr.PushStdoutLine(r8Q("", "", "task-completed-Q=bg done"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })

	// RuntimeEnv drains the next queued user message right after TurnEnded.
	res, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
	if errors.Is(err, runtime.ErrTurnBusy) {
		return // RuntimeEnv would retry after the wake: fine
	}
	if err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send B = %+v %v", res, err)
	}
	// Grok runs the queued wake first, B waits in the queue.
	tr.PushStdoutLine(r8Q("task-completed-Q", "bg done", "pB=B"))
	tr.PushStdoutLine(r8Chunk("task-completed-Q", "wake output"))
	tr.PushStdoutLine(r8Done("task-completed-Q"))
	tr.PushStdoutLine(r8Q("pB", "B"))
	tr.PushStdoutLine(r8Chunk("pB", "doing B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		te, ok := ev.(runtime.TurnEndedEvent)
		return ok && te.NativeAnchor == "pB"
	})
	turnOf := map[string]runtime.TurnStartedEvent{}
	wakeTurn := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			turnOf[e.TurnID] = e
			if e.Trigger == runtime.TriggerBackgroundWake && e.TriggerTaskID == "Q" {
				wakeTurn = true
			}
		case runtime.TextDeltaEvent:
			if e.Delta == "wake output" && turnOf[e.TurnID].ClientMsgID == "c-b" {
				t.Errorf("the queued wake's output is attributed to the user's turn B")
			}
		}
	}
	if !wakeTurn {
		rev2Dump(t, evs)
		t.Errorf("the queued background wake Q never got a turn of its own")
	}
}

// R8-E: a Grok steer accepted by the agent ("queued") but never echoed back as an
// interjection before the turn ends is dropped from pendingInterjects in silence.
// Contract v4: an unconsumed steer must surface (QueueEvent Discarded) so
// RuntimeEnv puts it back at the head of its queue; otherwise the words are lost.
func TestR8GrokUnconsumedSteerVanishesSilently(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r8-e")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	res, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	// Round 10b: Grok runs such a steer as a turn of its own (recording 28); that
	// turn is the steer's outcome.
	tr.PushStdoutLine(r8Q("interject-fallback-1", "also this"))
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID == "c-steer" && (q.State == runtime.QueueDiscarded || q.State == runtime.QueueCancelled) {
			return
		}
		if m, ok := ev.(runtime.MessageEvent); ok && m.ClientMsgID == "c-steer" {
			return
		}
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.ClientMsgID == "c-steer" {
			return
		}
	}
	t.Fatalf("steer c-steer was accepted, never consumed, and the turn ended without any event for it")
}

// R8-E2: same on Interrupt: the confirmed cancel settles the turn first, which
// clears pendingInterjects, so InterruptResult.StillQueued is always empty.
func TestR8GrokInterruptStillQueuedAlwaysEmpty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(2*time.Second)), tr, "h-r8-e2")
	defer tr.Detach()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	go func() {
		time.Sleep(50 * time.Millisecond)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`)
	}()
	res, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Unconfirmed || len(res.StillQueued) == 0 {
		t.Fatalf("Interrupt = %+v; the unconsumed steer c-steer is not reported", res)
	}
}
