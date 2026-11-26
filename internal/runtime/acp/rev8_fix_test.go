package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round-8 targeted tests (acp-fix8).

// noCancelGrok is Grok with no native cancel for any card, to reach Respond's
// refusal of a Cancel the agent cannot express.
type noCancelGrok struct{ *grokFlavor }

func (noCancelGrok) CancelInteraction(pendingInteraction) ([]byte, bool) { return nil, false }

// M10: with no native cancel, Respond(Cancel) refuses with nothing written and the card
// open: questions (and dialogs) answer ErrUnsupported, permissions ErrInvalidOption
// (they have a reject option of their own).
func TestR8CancelWithoutNativeCancel(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		kind runtime.InteractionKind
		want error
	}{
		{"permission", `{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + gsid + `","toolCall":{"toolCallId":"call-p","kind":"execute","title":"ls"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`, runtime.InteractionPermission, runtime.ErrInvalidOption},
		{"question", `{"jsonrpc":"2.0","id":0,"method":"_x.ai/ask_user_question","params":{"sessionId":"` + gsid + `","toolCallId":"call-q","questions":[{"question":"A or B?","options":[{"label":"A"},{"label":"B"}]}]}}`, runtime.InteractionQuestion, runtime.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			r := rev2Open(t, newAdapter(noCancelGrok{&grokFlavor{}}), tr, "h-r8-m10-"+tc.name)
			defer tr.Detach()
			tr.PushStdoutLine(tc.line)
			evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
			op := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
			tr.ResetWrites()
			if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: tc.kind, Cancel: true}); !errors.Is(err, tc.want) {
				t.Fatalf("Respond(Cancel) = %v, want %v", err, tc.want)
			}
			if n := len(tr.Writes()); n != 0 {
				t.Fatalf("refused Cancel wrote %v", tr.WriteLines())
			}
			if ok, _ := pendingWork(r); ok {
				t.Fatal("the card closed after a refused Cancel")
			}
		})
	}
}

// M13 (live side of low 5): a subagent-completed- wake is a background wake carrying the
// subagent's id, like task-completed-.
func TestR8GrokLiveSubagentWakeTrigger(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r8-m13")
	defer tr.Detach()
	tr.PushStdoutLine(r8Q("subagent-completed-S1", "subagent finished"))
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	ts := evs[len(evs)-1].(runtime.TurnStartedEvent)
	if ts.Trigger != runtime.TriggerBackgroundWake || ts.TriggerTaskID != "S1" || !ts.AgentInitiated || ts.NativeAnchor != "subagent-completed-S1" {
		t.Fatalf("subagent wake TurnStarted = %+v, want background_wake, task S1, anchored", ts)
	}
}

// M18: two replayed turns claiming the same promptId cannot both be "h:<promptId>":
// the second is positional and the history is flagged unstable.
func TestR8HistoryDuplicatePromptIDDeduped(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	evs, unstable := coalesceReplayHistory([]rpcMessage{
		upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a"),
		upd("p1", "user_message_chunk", "two"), upd("p1", "agent_message_chunk", "b"),
	}, time.Unix(0, 0))
	var ids, anchors []string
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
			anchors = append(anchors, ts.NativeAnchor)
		}
	}
	if len(ids) != 2 || ids[0] != "h:p1" || ids[1] != "h:#2" || anchors[1] != "" || !unstable {
		t.Fatalf("history ids %v anchors %v unstable=%v, want [h:p1 h:#2], second unanchored, unstable", ids, anchors, unstable)
	}
}

// Low 8: a checkpoint written before contract v4 may say IdleRelease=true; Attach
// does not trust it.
func TestR8AttachForcesIdleReleaseOff(t *testing.T) {
	for _, tc := range []struct {
		name string
		ad   *Adapter
	}{{"agy", NewAgyAdapter()}, {"grok", NewGrokAdapter()}, {"generic", NewGenericAdapter("acp")}} {
		t.Run(tc.name, func(t *testing.T) {
			caps := tc.ad.Caps()
			caps.IdleRelease = true
			blob, _ := json.Marshal(adapterState{EffectiveCaps: caps, NextRPCID: 5})
			tr := runtimetest.NewManualTransport()
			defer tr.Detach()
			r, err := tc.ad.Attach(context.Background(), runtimetest.NewFakeHost(t), tr, runtime.RunnerState{
				Version:      1,
				Ref:          runtime.SessionRef{Agent: tc.ad.Kind(), NativeID: "s-old"},
				HolderID:     "h-old",
				AdapterState: blob,
			})
			if err != nil {
				t.Fatal(err)
			}
			if r.Caps().IdleRelease {
				t.Error("Attach kept IdleRelease=true from a pre-v4 checkpoint")
			}
			if ok, _ := r.CanIdleRelease(); ok {
				t.Error("CanIdleRelease() = true after Attach")
			}
		})
	}
}

// Low 3 (Agy too), round 9 mid 1: a history whose last turn is still open ends with a
// cursor that records it, and the next read resends the whole transcript (Reset).
func TestR8HistoryCursorBeforeOpenTrailingTurn(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	done := rpcMessage{Method: "_x.ai/session_notification", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"turn_completed","prompt_id":"p1","stop_reason":"end_turn"}}`)}
	frames := []rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a"), done, upd("p2", "user_message_chunk", "two"), upd("p2", "agent_message_chunk", "b")}
	evs, unstable := coalesceReplayHistory(frames, time.Unix(0, 0))
	b := sliceHistoryBatch(historyLoad{historyID: "h", events: evs, unstable: unstable}, "", true)
	start := trailingOpenTurnStart(evs)
	if start == len(evs) || b.Cursor != itoa(openTurnCursorBase+start) || len(b.Events) != len(evs) {
		t.Fatalf("cursor %s, events %d/%d, trailing turn at %d: want all events and the cursor at the trailing turn", b.Cursor, len(b.Events), len(evs), start)
	}
	// Once the turn has ended, the read at that cursor sends everything again with
	// Reset, and the cursor covers it.
	evs2, _ := coalesceReplayHistory(append(frames, rpcMessage{Method: "_x.ai/session_notification", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"turn_completed","prompt_id":"p2","stop_reason":"end_turn"}}`)}), time.Unix(0, 0))
	b2 := sliceHistoryBatch(historyLoad{historyID: "h", events: evs2}, b.Cursor, true)
	if b2.Cursor != itoa(len(evs2)) || !b2.Reset || len(b2.Events) != len(evs2) {
		t.Fatalf("after the turn ended: cursor %s reset=%v events %d, want reset, %d events, cursor %d", b2.Cursor, b2.Reset, len(b2.Events), len(evs2), len(evs2))
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// High 1, race side: the wake enters Grok's queue and starts while the user's Send is
// still being written (so the Send could not see it as busy). A wake that left the queue
// is the agent's own: it is never ignored as one that raced the Send, and gets a turn.
func TestR8GrokQueuedWakeStartedDuringPendingSendGetsTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := handshakeEntries(grokInitResp, grokNewResp)
	tr := newRev6Block(base)
	r, _ := rev6Open(t, NewGrokAdapter(), tr, "h-r8-race")
	defer base.Detach()
	rev6WaitStartupCheckpoint(t, ctx, r)

	tr.arm()
	sendErr := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"})
		sendErr <- err
	}()
	<-tr.entered
	base.PushStdoutLine(r8Q("", "", "task-completed-Q=bg done"))
	base.PushStdoutLine(r8Q("task-completed-Q", "bg done", "pB=B"))
	time.Sleep(30 * time.Millisecond)
	ar := r.(*acpRunner)
	ar.mu.Lock()
	var ignored, bound string
	if p := ar.pendingUserTurn; p != nil {
		ignored, bound = p.ignoredWakeID, p.nativePromptID
	}
	pn := clonePendingNextTurn(ar.pendingNext)
	ar.mu.Unlock()
	if ignored != "" || bound != "pB" || pn == nil || pn.PromptID != "task-completed-Q" {
		t.Fatalf("during the Send: ignored wake %q, bound %q, pendingNext %+v; want nothing ignored, pB bound, the wake deferred", ignored, bound, pn)
	}
	tr.release <- nil
	if err := <-sendErr; err != nil {
		t.Fatal(err)
	}
	base.PushStdoutLine(r8Done("task-completed-Q"))
	base.PushStdoutLine(r8Q("pB", "B"))
	base.PushStdoutLine(r8Chunk("pB", "doing B"))
	base.PushStdoutLine(r8Done("pB"))
	base.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.TurnStartedEvent)
		return ok && ts.TriggerTaskID == "Q"
	})
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	var anchors []string
	for _, ev := range evs {
		if te, ok := ev.(runtime.TurnEndedEvent); ok {
			anchors = append(anchors, te.NativeAnchor)
		}
	}
	if len(anchors) != 2 || anchors[0] != "pB" || anchors[1] != "task-completed-Q" {
		rev2Dump(t, evs)
		t.Fatalf("turn anchors %v, want B (pB) then the wake (task-completed-Q)", anchors)
	}
}
