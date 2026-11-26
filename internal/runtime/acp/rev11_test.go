package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round 11 review repros.

func r11FallbackDone(pid string) string {
	return `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + pid + `","stop_reason":"end_turn"}}}`
}

func r11Mark(tr *runtimetest.ReplayTransport, ctx context.Context, t *testing.T, r runtime.Runner, tag string) []runtime.Event {
	t.Helper()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"` + tag + `"}}}`)
	return runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		sm, ok := ev.(runtime.SessionMetaEvent)
		return ok && sm.Title == tag
	})
}

// R11-1 (recording 30 timing): the user steers at the very end of turn A. Grok
// answers the interject after A's RPC reply, so the steer becomes
// AwaitingFallback with no turn running here. Before Grok's fallback
// queue/changed is read, RuntimeEnv drains its next entry (it does so right
// after TurnEnded): Send(U) is accepted. Grok runs the fallback first (U waits
// in its queue); the adapter treats the fallback as a foreign pre-turn wake of
// U (ignoreWake), its output lands in U, and U's end counts as "another turn
// ended first": the steer is handed back as Discarded although Grok ran it.
// RuntimeEnv then sends it a second time.
func TestR11DrainSendBeforeFallbackHandsBackRunSteer(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11-drain")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m1__")
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	// Grok: A already ended (turn_completed, prompt_complete, RPC reply), then the
	// interject's answer and echo.
	tr.PushStdoutLine(r11FallbackDone("pA"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r10Echo)
	evs = append(evs, r11Mark(tr, ctx, t, r, "__m2__")...)

	// RuntimeEnv drains its queue: Send(U).
	res, err := r.Send(ctx, runtime.TurnInput{Text: "next one", ClientMsgID: "c-u"})
	if errors.Is(err, runtime.ErrTurnBusy) {
		return // fixed: busy until Grok's fallback has run
	}
	if err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send(U) = %+v %v", res, err)
	}
	// Grok: the fallback was already running; U waits behind it.
	fb := grokSteerFallbackPrefix + "x1"
	tr.PushStdoutLine(r8Q(fb, "also this", "pU=next one"))
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r11FallbackDone(fb))
	tr.PushStdoutLine(r8Q("pU", "next one"))
	tr.PushStdoutLine(r8Chunk("pU", "answer to U"))
	tr.PushStdoutLine(r11FallbackDone("pU"))
	tr.PushStdoutLine(r8Done("pU"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn"}}`)
	evs = append(evs, collectForWindow(r.Events(), 400*time.Millisecond)...)
	hb, _ := r9Steers(evs, "c-steer")
	for _, q := range hb {
		if q.State == runtime.QueueDiscarded || q.State == runtime.QueueRefused {
			rev2Dump(t, evs)
			t.Fatalf("steer handed back (%s, %q) although Grok ran it as %s: RuntimeEnv delivers it twice", q.State, q.Reason, fb)
		}
	}
}

// R11-2: a steer accepted too late for turn A while a background wake W already
// waits in Grok's queue. If Grok runs W before the fallback (Grok's queue order
// for a fallback behind a waiting wake is not recorded; the fallback entry is
// visible in queue/changed), W's end hands the steer back as Discarded and the
// fallback that follows is unclaimed: the steer runs twice.
func TestR11FallbackQueuedBehindWakeHandedBack(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11-behind")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	tr.PushStdoutLine(r8Q("pA", "A", "task-completed-W1=bg done"))
	r11Mark(tr, ctx, t, r, "__m1__")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	fb := grokSteerFallbackPrefix + "x2"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r10Echo)
	tr.PushStdoutLine(r11FallbackDone("pA"))
	tr.PushStdoutLine(r8Q("task-completed-W1", "bg done", fb+"=also this"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(r8Chunk("task-completed-W1", "wake output"))
	tr.PushStdoutLine(r11FallbackDone("task-completed-W1"))
	tr.PushStdoutLine(r8Q(fb, "also this"))
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r11FallbackDone(fb))
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	hb, taken := r9Steers(evs, "c-steer")
	if len(hb) != 0 || taken != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer: handbacks %+v, taken %d; Grok ran it once (%s, visible in its queue), want taken once by that turn", hb, taken, fb)
	}
}

// R11-3: claim by "oldest awaiting" when the text does not match. Steer S1 is
// handed back by a failed turn (decision: TurnFailed hands back, unverified whether
// Grok still runs a fallback). Steer S2, answered after the failure, awaits its
// fallback. Grok's fallback for S1 ("first") arrives: no awaiting steer has its
// text, so it claims S2: S2's QueueStarted/TurnStarted announce "second" while
// Grok runs "first", and S2's own fallback is then logged as unclaimed.
func TestR11FallbackForHandedBackSteerClaimsAnother(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11-misclaim")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m1__")
	for _, st := range []struct{ id, text string }{{"c-1", "first"}, {"c-2", "second"}} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: st.text, When: runtime.WhenSteer, ClientMsgID: st.id}); err != nil {
			t.Fatal(err)
		}
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"model unavailable"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
	r9Fallback(tr, "one", "first")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok && ts.NativeAnchor == grokSteerFallbackPrefix+"one" && ts.ClientMsgID == "c-2" {
			rev2Dump(t, evs)
			t.Fatalf("Grok's fallback for %q was claimed by steer c-2 (%q): its TurnStarted shows the wrong words", "first", ts.Prompt)
		}
	}
}

// R11-4: Attach in the middle of a claimed fallback turn (active_steer in the
// checkpoint): the steer ends once, with one QueueCompleted, whether the turn
// then ends or the process exits.
func TestR11AttachMidFallback(t *testing.T) {
	for _, end := range []string{"turn_end", "exit", "interrupt"} {
		t.Run(end, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: "h-r11-att-" + end}, nil
			}
			ad := NewGrokAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
			r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r11-att-" + end, Cwd: "/home/me/proj"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
				t.Fatal(err)
			}
			tr.PushStdoutLine(r8Q("pA", "A"))
			r11Mark(tr, ctx, t, r, "__m1__")
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
				t.Fatal(err)
			}
			fb := grokSteerFallbackPrefix + "att"
			tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
			tr.PushStdoutLine(r10Echo)
			tr.PushStdoutLine(r11FallbackDone("pA"))
			tr.PushStdoutLine(r8Q(fb, "also this"))
			tr.PushStdoutLine(r8Done("pA"))
			tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
			tr.PushStdoutLine(r8Chunk(fb, "part one"))
			evs := r11Mark(tr, ctx, t, r, "__m2__")
			var last runtime.RunnerState
			evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				cp, ok := ev.(runtime.CheckpointEvent)
				if ok {
					last = cp.State
				}
				return ok
			})...)
			var p adapterState
			_ = json.Unmarshal(last.AdapterState, &p)
			if p.ActiveSteer == nil || p.ActiveSteer.ClientMsgID != "c-steer" {
				t.Fatalf("checkpoint active_steer = %+v, want c-steer", p.ActiveSteer)
			}
			_ = tr.Detach()
			for ev := range r.Events() {
				evs = append(evs, ev)
			}
			tr2 := tr.ResumeFrom(last.LastSeq)
			r2, err := ad.Attach(ctx, host, tr2, last)
			if err != nil {
				t.Fatal(err)
			}
			defer tr2.Detach()
			switch end {
			case "turn_end":
				tr2.PushStdoutLine(r8Chunk(fb, "part two"))
				tr2.PushStdoutLine(r11FallbackDone(fb))
				evs = append(evs, collectForWindow(r2.Events(), 300*time.Millisecond)...)
			case "exit":
				tr2.PushExit(1, "killed")
				evs = append(evs, runtimetest.CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })...)
			case "interrupt":
				go func() {
					time.Sleep(10 * time.Millisecond)
					tr2.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + fb + `","stop_reason":"cancelled"}}}`)
				}()
				if _, err := r2.Interrupt(ctx); err != nil {
					t.Fatal(err)
				}
				evs = append(evs, collectForWindow(r2.Events(), 300*time.Millisecond)...)
			}
			r9WantTaken(t, evs, "c-steer", "also this")
			var states []string
			for _, ev := range evs {
				if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID == "c-steer" {
					states = append(states, string(q.State))
				}
			}
			if strings.Join(states, ",") != "started,completed" {
				rev2Dump(t, evs)
				t.Fatalf("steer lifecycle across Attach %v, want started,completed", states)
			}
		})
	}
}

// R11-5: two steers awaiting their fallbacks; the user interrupts during the
// first fallback. The first ends completed, the second cancelled; a second
// fallback that still comes is absorbed. Each ends exactly once.
func TestR11InterruptDuringFirstOfTwoFallbacks(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11-two")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m1__")
	for i, st := range []struct{ id, text string }{{"c-1", "first"}, {"c-2", "second"}} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: st.text, When: runtime.WhenSteer, ClientMsgID: st.id}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"result":{"status":"queued"}}}`, 4+i))
	}
	fb1 := grokSteerFallbackPrefix + "one"
	tr.PushStdoutLine(r11FallbackDone("pA"))
	tr.PushStdoutLine(r8Q(fb1, "first"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(r8Chunk(fb1, "x"))
	evs := r11Mark(tr, ctx, t, r, "__m2__")
	go func() {
		time.Sleep(10 * time.Millisecond)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"` + fb1 + `","stop_reason":"cancelled"}}}`)
	}()
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	r9Fallback(tr, "two", "second")
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	r9WantTaken(t, evs, "c-1", "first")
	// Recording 34: a cancel during the first fallback does not drop the second;
	// it runs, and claims c-2 (the review expected cancelled).
	r9WantTaken(t, evs, "c-2", "second")
}

// R11-6: held wake output past the byte cap: a tool_call dropped over the cap is
// not remembered in ToolIDs, so its later tool_call_update without promptId
// (recording 26 shape) is handled at once, in the user's running turn.
func TestR11HeldDroppedToolUpdateLandsInUserTurn(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11-dropped-tool")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	big := strings.Repeat("x", 64<<10)
	for range 4 {
		tr.PushStdoutLine(r8Chunk("sched-1", big))
	}
	tr.PushStdoutLine(r10Tool("sched-1", "tool_call", ""))            // over the cap: dropped
	tr.PushStdoutLine(r10Tool("", "tool_call_update", "in_progress")) // no promptId
	evs := r11Mark(tr, ctx, t, r, "__m1__")
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolUpdatedEvent:
			if e.ToolUseID == "call-w1" {
				rev2Dump(t, evs)
				t.Fatalf("the dropped wake tool's update was handled in the running user turn %s", e.TurnID)
			}
		case runtime.ToolStartedEvent:
			if e.ToolUseID == "call-w1" {
				rev2Dump(t, evs)
				t.Fatalf("the dropped wake tool started in the running user turn %s", e.TurnID)
			}
		}
	}
}

// R11-7: held output survives Attach at the caps: the dropped count is in the
// checkpoint and the notice still comes in the wake's turn after the restart.
func TestR11HeldDroppedNoticeAcrossAttach(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r11-capatt"}, nil
	}
	ad := NewGrokAdapter()
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r11-capatt", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	big := strings.Repeat("x", 64<<10)
	for range 5 {
		tr.PushStdoutLine(r8Chunk("sched-1", big))
	}
	r11Mark(tr, ctx, t, r, "__m1__")
	var last runtime.RunnerState
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if ok {
			last = cp.State
		}
		return ok
	})
	var p adapterState
	_ = json.Unmarshal(last.AdapterState, &p)
	if p.HeldForPendingNext == nil || p.HeldForPendingNext.DroppedBytes == 0 || p.HeldForPendingNext.Bytes > maxHeldForPendingNextBytes {
		t.Fatalf("checkpoint held = %+v", p.HeldForPendingNext)
	}
	_ = tr.Detach()
	for range r.Events() {
	}
	tr2 := tr.ResumeFrom(last.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, last)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	tr2.PushStdoutLine(r8Done("sched-1"))
	tr2.PushStdoutLine(r8Q("pB", "check this"))
	tr2.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr2.PushStdoutLine(r8Done("pB"))
	tr2.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r2.Events(), 500*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	wake := ""
	for _, s := range starts {
		if anchors[s.TurnID] == "sched-1" {
			wake = s.TurnID
		}
		if s.ClientMsgID == "c-b" && text[s.TurnID] != "answer to B" {
			t.Fatalf("user turn text %d bytes", len(text[s.TurnID]))
		}
	}
	got := 0
	notice := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TextDeltaEvent:
			if e.TurnID == wake {
				got += len(e.Delta)
			}
		case runtime.NoticeEvent:
			notice = notice || (e.TurnID == wake && strings.Contains(e.Text, "dropped"))
		}
	}
	if wake == "" || got != 3*len(big) || !notice {
		rev2Dump(t, evs)
		t.Fatalf("after Attach: wake turn %q got %d bytes (want %d), notice %v", wake, got, 3*len(big), notice)
	}
}

// R11-8: two steers with the same text both awaiting; Grok's fallback for the
// first comes after the first was already handed back (another turn ended
// first). The late fallback claims the second (same text): fine, the words are
// the same; the second's own fallback is then unclaimed. Each steer ends once.
func TestR11SameTextSteersOneHandedBack(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11-same")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m1__")
	for i, id := range []string{"c-1", "c-2"} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "same", When: runtime.WhenSteer, ClientMsgID: id}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"result":{"status":"queued"}}}`, 4+i))
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	r9Fallback(tr, "one", "same")
	r9Fallback(tr, "two", "same")
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	r9WantTaken(t, evs, "c-1", "same")
	r9WantTaken(t, evs, "c-2", "same")
}
