package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round 9 (acp-fix9): tests for the fixes and for the mutations that survived the
// review's run.

func r9Open(t *testing.T, hid string) (context.Context, *runtimetest.ReplayTransport, runtime.Runner) {
	t.Helper()
	// Generous: a deadline for waits only; some tests push 1000+ frames, slow
	// under -race on a loaded machine.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, hid)
	t.Cleanup(func() { _ = tr.Detach() })
	return ctx, tr, r
}

func r9Steers(evs []runtime.Event, clientMsgID string) (handbacks []runtime.QueueEvent, echoes int) {
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			// Started and Completed are lifecycle (a fallback turn runs it), not outcomes.
			if e.ClientMsgID == clientMsgID && e.State != runtime.QueueStarted && e.State != runtime.QueueCompleted {
				handbacks = append(handbacks, e)
			}
		case runtime.MessageEvent:
			if e.Interjection && e.ClientMsgID == clientMsgID {
				echoes++
			}
		case runtime.TurnStartedEvent:
			// Grok's fallback turn for the steer (round 10b) is its outcome too.
			if e.AgentInitiated && e.ClientMsgID == clientMsgID {
				echoes++
			}
		}
	}
	return handbacks, echoes
}

func r9WantHandback(t *testing.T, evs []runtime.Event, clientMsgID, text string, state runtime.QueueState) {
	t.Helper()
	hb, echoes := r9Steers(evs, clientMsgID)
	if len(hb) != 1 || echoes != 0 {
		rev2Dump(t, evs)
		t.Fatalf("steer %s: %d handbacks %+v and %d echoes, want exactly one %s handback", clientMsgID, len(hb), hb, echoes, state)
	}
	q := hb[0]
	if q.State != state || q.When != runtime.WhenSteer || q.Text != text || q.MessageID != clientMsgID {
		t.Fatalf("handback = %+v, want state %s, When steer, Text %q, MessageID %s", q, state, text, clientMsgID)
	}
}

func r9WantTaken(t *testing.T, evs []runtime.Event, clientMsgID, text string) {
	t.Helper()
	hb, echoes := r9Steers(evs, clientMsgID)
	if len(hb) != 0 || echoes != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer %s: handbacks %+v, taken %d times; want taken once", clientMsgID, hb, echoes)
	}
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.ClientMsgID == clientMsgID && (m.Text != text || m.Role != runtime.RoleUser) {
			t.Fatalf("taken steer = %+v, want the user's words %q", m, text)
		}
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.ClientMsgID == clientMsgID && ts.AgentInitiated &&
			(ts.Prompt != text || ts.Trigger != runtime.TriggerUser || !isGrokSteerFallback(ts.NativeAnchor)) {
			t.Fatalf("steer fallback turn = %+v, want Trigger user, Prompt %q, a fallback anchor", ts, text)
		}
	}
}

// r9Fallback pushes Grok's fallback turn for a steer: queued, run, done.
func r9Fallback(tr *runtimetest.ReplayTransport, id, text string) {
	pid := grokSteerFallbackPrefix + id
	tr.PushStdoutLine(r8Q(pid, text))
	tr.PushStdoutLine(r8Chunk(pid, "fallback answer"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(r8Q("", ""))
}

// Round 10b (recordings 28, 30): a steer Grok accepted but the model did not read
// in its turn runs as a turn of its own after the turn ends on its own. That turn
// is its outcome: nothing is reported in the turn that ended.
func TestR10AcceptedSteerRunsAsFallbackTurn(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-accepted")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if hb, n := r9Steers(evs, "c-steer"); len(hb) != 0 || n != 0 {
		t.Fatalf("steer reported in the turn that ended (%+v, %d): its outcome is the fallback turn", hb, n)
	}
	r9Fallback(tr, "1", "also this")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r9WantTaken(t, evs, "c-steer", "also this")
}

// Round 10: agent output after the steer was accepted means the model read it:
// it is reported taken right there, before that output.
func TestR10AcceptedSteerTakenAtNextOutput(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10f-read")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Chunk("pA", "before"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"also this"}}`)
	tr.PushStdoutLine(r8Chunk("pA", "after"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	r9WantTaken(t, evs, "c-steer", "also this")
	var order []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TextDeltaEvent:
			order = append(order, e.Delta)
		case runtime.MessageEvent:
			if e.ClientMsgID == "c-steer" {
				order = append(order, "STEER")
			}
		}
	}
	if strings.Join(order, ",") != "before,STEER,after" {
		t.Fatalf("order %v, want the steer between the output before and after it was read", order)
	}
}

// Mid 4: a steer echoed as Grok takes it is the agent's: never handed back.
func TestR9EchoedSteerNotHandedBack(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-echoed")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"also this"}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	// Round 10b: an accepted steer the model did not read runs as its own turn.
	r9Fallback(tr, "1", "also this")
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	hb, echoes := r9Steers(evs, "c-steer")
	if len(hb) != 0 || echoes != 1 {
		rev2Dump(t, evs)
		t.Fatalf("echoed steer: handbacks %+v, echoes %d; want no handback, one echo", hb, echoes)
	}
}

// A steer answered after its turn ended: accepted, Grok runs it as a turn of its
// own (recording 30), so it is taken at once; answered with an error, it is
// refused (handed back), once.
func TestR9SteerAnsweredAfterTurnEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
		state runtime.QueueState
	}{
		{"accepted_no_echo", `{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`, ""},
		{"refused", `{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"no prompt is running"}}`, runtime.QueueRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, tr, r := r9Open(t, "h-r9f-late-"+tc.name)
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
			if hb, _ := r9Steers(evs, "c-steer"); len(hb) != 0 {
				t.Fatalf("steer not answered yet was handed back at turn end: %+v", hb)
			}
			tr.PushStdoutLine(tc.reply)
			tr.PushStdoutLine(r8Q("", ""))
			evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
			if tc.state == "" {
				r9Fallback(tr, "1", "also this")
				evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
				r9WantTaken(t, evs, "c-steer", "also this")
				return
			}
			r9WantHandback(t, evs, "c-steer", "also this", tc.state)
			if hb, _ := r9Steers(evs, "c-steer"); hb[0].Reason != "no prompt is running" {
				t.Fatalf("refusal reason %q, want the agent's error", hb[0].Reason)
			}
		})
	}
}

// M8, M30: steers the agent never took when the process exits are handed back,
// answered or not.
func TestR9ExitHandsBackSteers(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-exit")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", When: runtime.WhenSteer, ClientMsgID: "c-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "second", When: runtime.WhenSteer, ClientMsgID: "c-2"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushExit(1, "killed")
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	r9WantHandback(t, evs, "c-1", "first", runtime.QueueDiscarded)
	r9WantHandback(t, evs, "c-2", "second", runtime.QueueDiscarded)
}

// Mid 2: no Idle signal when no Send was refused for Grok's own queue.
func TestR9NoIdleSignalWithoutRefusedSend(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-noidle")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Q("pA", "A", "task-completed-W=bg done"))
	tr.PushStdoutLine(r8Q("", "", "task-completed-W=bg done"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(r8Q("", ""))
	for _, ev := range collectForWindow(r.Events(), 300*time.Millisecond) {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.Idle != nil {
			t.Fatalf("Idle signal %+v with no refused Send to retry", m)
		}
	}
}

// Low 8: the slash-command check splits at any whitespace and, before the agent
// advertised commands, takes "/" plus a letter as a command; a first word with
// another "/" is an ordinary steer.
func TestR9SlashSteerWithoutCommandList(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-slash")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "work", ClientMsgID: "c-w"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pW", "work"))
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	tr.ResetWrites()
	for _, text := range []string{"/review", "\t/compact\tnow", "/x"} {
		if res, err := r.Send(ctx, runtime.TurnInput{Text: text, When: runtime.WhenSteer, ClientMsgID: "c-cmd"}); !errors.Is(err, runtime.ErrTurnBusy) {
			t.Fatalf("steer %q with no command list = %+v %v, want ErrTurnBusy", text, res, err)
		}
	}
	if n := len(tr.Writes()); n != 0 {
		t.Fatalf("refused slash steers wrote %d frames", n)
	}
	for i, text := range []string{"/home/me/project is wrong", "/1 more thing", "/ spaced"} {
		res, err := r.Send(ctx, runtime.TurnInput{Text: text, When: runtime.WhenSteer, ClientMsgID: "c-plain"})
		if err != nil || res.Disposition != runtime.DispositionSteered || len(tr.Writes()) != i+1 {
			t.Fatalf("steer %q = %+v %v (writes %d), want an ordinary steer", text, res, err, len(tr.Writes()))
		}
	}

	// With a command list, only its names count, at any whitespace.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"Compact"}]}}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CommandsUpdatedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "/compact\nplease", When: runtime.WhenSteer, ClientMsgID: "c-cmd"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("listed command before a newline = %v, want ErrTurnBusy", err)
	}
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "/review", When: runtime.WhenSteer, ClientMsgID: "c-plain"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("unlisted /review with a command list = %+v %v, want an ordinary steer", res, err)
	}
}

// Low 7: Cancel with an answer is refused before anything else, even for a card
// that no longer exists.
func TestR9RespondChecksCancelFirst(t *testing.T) {
	ctx, _, r := r9Open(t, "h-r9f-cancel")
	err := r.Respond(ctx, "no-such-card", runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true,
		Answers: []runtime.QuestionAnswer{{QuestionID: "q", Text: "x"}}})
	if !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("Respond(Cancel+Answers) on an unknown card = %v, want ErrInvalidOption", err)
	}
}

// r9Turns maps each turn to its TurnStarted and the assistant text it holds.
func r9Turns(evs []runtime.Event) (starts []runtime.TurnStartedEvent, text map[string]string, anchors map[string]string) {
	text, anchors = map[string]string{}, map[string]string{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			starts = append(starts, e)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleAssistant {
				text[e.TurnID] += e.Text
			}
		case runtime.TurnEndedEvent:
			anchors[e.TurnID] = e.NativeAnchor
		}
	}
	return starts, text, anchors
}

// M3: a prompt the user's Send raced (ignored as a wake already running) that
// later waits in Grok's queue and starts from there gets a turn of its own.
func TestR9IgnoredWakeStartedFromQueueGetsTurn(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-m3")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("sched-X", "tick", "pA=A"))
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Q("pA", "A", "sched-X=tick again"))
	tr.PushStdoutLine(r8Q("sched-X", "tick again"))
	tr.PushStdoutLine(r8Chunk("sched-X", "tock"))
	tr.PushStdoutLine(r8Done("sched-X"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if s.AgentInitiated && anchors[s.TurnID] == "sched-X" && text[s.TurnID] == "tock" {
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("the queued sched-X never got a turn of its own with its output")
}

// M5: a wake waiting in Grok's queue with the same text as the user's prompt is
// not taken for the user's prompt, so the prompt running is not taken for a wake.
func TestR9WakeEntryWithPromptTextIsNotOwnPrompt(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-m5")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "bg done", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "bg done", "task-completed-Q=bg done"))
	tr.PushStdoutLine(r8Chunk("pA", "answer"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if s.ClientMsgID == "c-a" {
			if anchors[s.TurnID] != "pA" || text[s.TurnID] != "answer" {
				rev2Dump(t, evs)
				t.Fatalf("user turn: anchor %q text %q, want pA and its answer", anchors[s.TurnID], text[s.TurnID])
			}
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("no user turn")
}

// M29: a subagent-completed- prompt running when the user's Send goes out is a
// wake, never bound as the user's prompt.
func TestR9RunningSubagentWakeIsForeign(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-m29")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("subagent-completed-S", ""))
	tr.PushStdoutLine(r8Done("subagent-completed-S"))
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Chunk("pA", "answer"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if s.ClientMsgID == "c-a" {
			if anchors[s.TurnID] != "pA" || text[s.TurnID] != "answer" {
				rev2Dump(t, evs)
				t.Fatalf("user turn: anchor %q text %q, want pA and its answer", anchors[s.TurnID], text[s.TurnID])
			}
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("no user turn")
}

// M27, M25: in history, a subagent-completed- prompt is a background wake for the
// named task, whether its prompt text was recorded or only its output.
func TestR9HistorySubagentWakeClassified(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	done := func(pid string) rpcMessage {
		return rpcMessage{Method: "_x.ai/session_notification", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}`)}
	}
	for _, tc := range []struct {
		name   string
		frames []rpcMessage
	}{
		{"with_prompt", []rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a"), done("p1"),
			upd("subagent-completed-S", "user_message_chunk", "subagent S finished"), upd("subagent-completed-S", "agent_message_chunk", "b"), done("subagent-completed-S")}},
		{"output_only", []rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a"), done("p1"),
			upd("subagent-completed-S", "agent_message_chunk", "b"), done("subagent-completed-S")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs, _ := coalesceReplayHistory(tc.frames, time.Unix(0, 0))
			for _, ev := range evs {
				if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && m.Text == "subagent S finished" {
					t.Errorf("the wake's prompt shows as a user message")
				}
				ts, ok := ev.(runtime.TurnStartedEvent)
				if !ok || ts.NativeAnchor != "subagent-completed-S" {
					continue
				}
				if ts.Trigger != runtime.TriggerBackgroundWake || ts.TriggerTaskID != "S" || !ts.AgentInitiated {
					t.Fatalf("history wake turn = %+v, want background wake for task S", ts)
				}
				return
			}
			rev2Dump(t, evs)
			t.Fatal("no turn anchored at the subagent wake")
		})
	}
}

// Mid 1 / low 6 through ReadHistory: a read at a cursor that stopped before an
// open turn reloads (never served from the cache) and sends everything again.
func TestR9ReadHistoryOpenTurnCursorReloads(t *testing.T) {
	upd := func(pid, kind, text string) rpcMessage {
		return rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","_meta":{"promptId":"` + pid + `"},"update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}}}`)}
	}
	evs, unstable := coalesceReplayHistory([]rpcMessage{upd("p1", "user_message_chunk", "one"), upd("p1", "agent_message_chunk", "a")}, time.Unix(0, 0))
	h := historyLoad{historyID: "h", events: evs, unstable: unstable}
	b1 := sliceHistoryBatch(h, "", true)
	if b1.Cursor != itoa(openTurnCursorBase) {
		t.Fatalf("cursor %s, want the open-turn cursor at 0", b1.Cursor)
	}
	// Same load again (the turn has not moved on): still a full resend.
	b2 := sliceHistoryBatch(h, b1.Cursor, true)
	if !b2.Reset || len(b2.Events) != len(evs) || b2.Cursor != b1.Cursor {
		t.Fatalf("re-read: reset=%v events %d cursor %s, want a full resend and the same cursor", b2.Reset, len(b2.Events), b2.Cursor)
	}
	a := NewGrokAdapter()
	now := time.Unix(1000, 0)
	a.putCachedHistory("sess-x", "/home/me/project", h, now)
	if _, cached := a.tryServeCachedHistoryPage("sess-x", "/home/me/project", openTurnCursorBase, now); cached {
		t.Fatal("open-turn cursor served from the cache")
	}
}

// Mid 4: an echo goes to the steer whose interject was just answered, not to an
// older one still waiting for its answer.
func TestR9EchoMatchesAcceptedSteer(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-match")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	for _, id := range []string{"c-1", "c-2"} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "nudge", When: runtime.WhenSteer, ClientMsgID: id}); err != nil {
			t.Fatal(err)
		}
	}
	// Grok answers the second interject first and echoes it.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"nudge"}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"no prompt is running"}}`)
	// Round 10b: an accepted steer the model did not read runs as its own turn.
	r9Fallback(tr, "1", "nudge")
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	if hb, echoes := r9Steers(evs, "c-2"); len(hb) != 0 || echoes != 1 {
		rev2Dump(t, evs)
		t.Fatalf("c-2 (answered, echoed): handbacks %+v echoes %d, want one echo only", hb, echoes)
	}
	r9WantHandback(t, evs, "c-1", "nudge", runtime.QueueRefused)
}

// Mid 4: two steers answered together after their turn ended, each answer before
// either echo: neither is handed back while the other's answer or echo comes.
func TestR9TwoSteersAnsweredTogetherAfterTurnEnd(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-two")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	for i, id := range []string{"c-1", "c-2"} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer " + itoa(i+1), When: runtime.WhenSteer, ClientMsgID: id}); err != nil {
			t.Fatal(err)
		}
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"steer 1"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"steer 2"}}`)
	tr.PushStdoutLine(r8Q("", ""))
	// Round 10b: an accepted steer the model did not read runs as its own turn.
	r9Fallback(tr, "1", "steer 1")
	r9Fallback(tr, "2", "steer 2")
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	for _, id := range []string{"c-1", "c-2"} {
		if hb, echoes := r9Steers(evs, id); len(hb) != 0 || echoes != 1 {
			rev2Dump(t, evs)
			t.Fatalf("%s: handbacks %+v echoes %d, want one echo only", id, hb, echoes)
		}
	}
}

// Low 5: the wake's output held while the user's turn was active lands in the
// wake's own turn.
func TestR9WakeOutputHeldForItsTurn(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-held")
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
	starts, text, anchors := r9Turns(evs)
	var user, wake string
	for _, s := range starts {
		switch {
		case s.ClientMsgID == "c-b":
			user = s.TurnID
		case s.AgentInitiated && anchors[s.TurnID] == "sched-1":
			wake = s.TurnID
		}
	}
	if user == "" || wake == "" || text[user] != "answer to B" || text[wake] != "tick" || anchors[user] != "pB" {
		rev2Dump(t, evs)
		t.Fatalf("user turn %q (%q, anchor %q), wake turn %q (%q): want each turn's own output", user, text[user], anchors[user], wake, text[wake])
	}
}

// R9-B, second form: the user's prompt tracked in Grok's queue (its entry text
// did not match) is bound to the user's turn when it starts with matching text.
func TestR9OwnPromptStartedFromQueueIsBound(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-bind")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this please", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this pl"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this pl"))
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this please"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if s.ClientMsgID == "c-b" {
			if anchors[s.TurnID] != "pB" || text[s.TurnID] != "answer to B" {
				rev2Dump(t, evs)
				t.Fatalf("user turn: anchor %q text %q, want pB and its answer", anchors[s.TurnID], text[s.TurnID])
			}
		}
		if anchors[s.TurnID] == "pB" && s.ClientMsgID != "c-b" {
			rev2Dump(t, evs)
			t.Fatalf("the user's prompt pB opened a turn of its own: %+v", s)
		}
	}
}

// Recording 1 (grok 1.0.77): a steer sent while the turn writes its final answer
// (no tool call after it). Grok answers the interject and echoes it at once, and
// honors it in the same turn with one more model call: the steer is taken, never
// handed back, and no turn of its own follows.
func TestR9RecordedSteerInFinalAnswerTaken(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/25-steer-final-answer-live.jsonl")
	rr.send(runtime.TurnInput{Text: "Do not use any tools. Write a numbered list of 40 short facts about rivers, one per line.", ClientMsgID: "c-a"})
	evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })
	if res, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Also end your answer with the word STEER_OK.", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	evs = append(evs, rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	hb, echoes := r9Steers(evs, "c-steer")
	if len(hb) != 0 || echoes != 1 {
		t.Fatalf("recorded steer: handbacks %+v, echoes %d; want taken (one echo, no handback)", hb, echoes)
	}
	var answer string
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleAssistant {
			answer = m.Text
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(answer), "STEER_OK") {
		t.Fatalf("last answer %q, want it to end with STEER_OK (the steer was honored in the same turn)", answer)
	}
	rr.send(runtime.TurnInput{Text: "Reply exactly C_OK.", ClientMsgID: "c-c"})
	rr.untilTurnEnds(1)
	rev6AssertRandomIDs(t, rr.live, 2)
}

// Recording 2 (grok 1.0.77): session/cancel while a background task's wake is
// pending (the task finished during the turn). Grok never lists the wake in its
// queue and drops it with the cancelled turn: no wake turn runs, and the next
// Send starts at once.
func TestR9RecordedCancelDropsPendingWake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/27-cancel-pending-wake-live.jsonl")
	rr.send(runtime.TurnInput{Text: "First use run_terminal_command with is_background=true to start `sleep 3 && echo BG_DONE` ", ClientMsgID: "c-a"})
	rr.drain(200 * time.Millisecond)
	if _, err := rr.r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	rr.drain(300 * time.Millisecond)
	if len(rr.live) != 1 || len(rr.anchors) != 1 {
		t.Fatalf("turns %d, ended %d after the cancel, want only the cancelled user turn", len(rr.live), len(rr.anchors))
	}
	res, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Reply exactly C_OK.", ClientMsgID: "c-c"})
	if err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send after the cancel = %+v %v, want started", res, err)
	}
	rr.untilTurnEnds(1)
	rev6AssertRandomIDs(t, rr.live, 2)
}

// Mid 4: within a turn, an accepted steer's echo may trail other output; it is
// handed back only if its turn ends without the echo.
func TestR9InTurnEchoMayTrailOtherOutput(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-trail")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Chunk("pA", "partial"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"also this"}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	if hb, echoes := r9Steers(evs, "c-steer"); len(hb) != 0 || echoes != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer echoed later in its turn: handbacks %+v, echoes %d; want one echo, no handback", hb, echoes)
	}
}

// Mid 2: when the refused Send's blocker is a wake that starts running, its
// TurnEnded is the retry signal; no Idle signal while it runs.
func TestR9NoIdleSignalWhenQueuedWakeStarts(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-idle-start")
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
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	for _, ev := range evs {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.Idle != nil {
			rev2Dump(t, evs)
			t.Fatalf("Idle signal %+v while the queued wake runs", m)
		}
	}
}

// R9-B: Grok's queue text for the user's prompt may keep surrounding whitespace.
func TestR9PromptTextMatchIgnoresSurroundingWhitespace(t *testing.T) {
	for _, tc := range []struct {
		sent, queued string
		want         bool
	}{
		{"check this", "check this\n", true},
		{"  check this", "check this", true},
		{"check this", "check that", false},
		{"check this", "  ", false},
	} {
		if got := matchesRunningPromptText(tc.sent, tc.queued); got != tc.want {
			t.Errorf("matchesRunningPromptText(%q, %q) = %v, want %v", tc.sent, tc.queued, got, tc.want)
		}
	}
}

// Contract (round 10): when the user interrupts, steers the model has not read
// are cancelled: not handed back, not resent. Recording 31: Grok drops an
// accepted steer with the cancelled turn and runs no turn for it.
func TestR10InterruptedSteersCancelled(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r9f-int")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "and this", When: runtime.WhenSteer, ClientMsgID: "c-unanswered"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"also this"}}`)
	go func() {
		time.Sleep(50 * time.Millisecond)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`)
		// A late answer to the second steer is absorbed.
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"and this"}}`)
	}()
	res, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.StillQueued) != 2 {
		t.Fatalf("StillQueued = %v, want both steers", res.StillQueued)
	}
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueCancelled)
	r9WantHandback(t, evs, "c-unanswered", "and this", runtime.QueueCancelled)
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Interjection {
			t.Fatalf("interjection %+v after the steers were cancelled", m)
		}
	}
}
