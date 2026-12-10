package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Review round 10 repros. Each failing test is a finding.

const r10Echo = `{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"also this"}}`

func r10Outcomes(evs []runtime.Event, cid string) (handbacks, echoes, orphans int) {
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.ClientMsgID == cid {
				handbacks++
			}
		case runtime.MessageEvent:
			if e.Interjection {
				if e.ClientMsgID == cid {
					echoes++
				} else if e.ClientMsgID == "" {
					orphans++
				}
			}
		}
	}
	return
}

// R10-1: the steer's answer arrives in the turn, the prompt task's frames that end
// the turn are written before the interject handler's echo (two Grok tasks share
// stdout). Settlement hands the accepted steer back, then the echo arrives: the
// words reach the agent now and again from RuntimeEnv's queue.
func TestR10SettleBetweenSteerAnswerAndEcho(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-settle")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	tr.PushStdoutLine(r10Echo)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	hb, echoes, orphans := r10Outcomes(evs, "c-steer")
	if hb+echoes+orphans > 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer c-steer: %d handbacks, %d echoes, %d echoes without owner; Grok took it (echo) and RuntimeEnv also got it back", hb, echoes, orphans)
	}
}

// R10-2: the steer is answered after its turn ended and one unrelated frame (for
// example _x.ai/sessions/changed, written by another Grok task) lands between the
// answer and its echo. The "very next frame" rule hands it back, then the echo
// says Grok took it.
func TestR10LateAnswerEchoAfterUnrelatedFrame(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-late")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/sessions/changed","params":{"upserted":[]}}`)
	tr.PushStdoutLine(r10Echo)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	hb, echoes, orphans := r10Outcomes(evs, "c-steer")
	if hb+echoes+orphans > 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer c-steer: %d handbacks, %d echoes, %d echoes without owner", hb, echoes, orphans)
	}
}

// R10-3: an interject Grok never answers (request lost, agent wedged on it) keeps
// the steer pending for good: later turns run and end, the process lives on, and
// the steer is neither taken nor handed back.
func TestR10UnansweredSteerNeverResolved(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-unanswered")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	// Round 11 H1: Send is busy while the steer's outcome is open; with no turn to
	// count, the settle timeout resolves it.
	old := steerSettleTimeout.Load()
	steerSettleTimeout.Store(int64(200 * time.Millisecond))
	defer steerSettleTimeout.Store(old)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for i := range 3 {
		pid := fmt.Sprintf("p%d", i)
		if _, err := r.Send(ctx, runtime.TurnInput{Text: pid, ClientMsgID: "c-" + pid}); err != nil {
			if errors.Is(err, runtime.ErrTurnBusy) {
				evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
				break
			}
			t.Fatal(err)
		}
		tr.PushStdoutLine(r8Q(pid, pid))
		tr.PushStdoutLine(r8Chunk(pid, "ok"))
		tr.PushStdoutLine(r8Done(pid))
		tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, 5+i))
		evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	}
	evs = append(evs, collectForWindow(r.Events(), 200*time.Millisecond)...)
	if hb, echoes, _ := r10Outcomes(evs, "c-steer"); hb+echoes == 0 {
		var st adapterState
		_ = json.Unmarshal(r.State().AdapterState, &st)
		t.Fatalf("steer c-steer still pending after 3 more turns (pending=%+v): never taken, never handed back", st.PendingInterjects)
	}
}

// R10-4: past maxHeldForPendingNext held updates the wake's later output goes into
// the user's turn, and the held part is replayed afterwards in the wake's turn.
func TestR10HeldWakeOutputOverflowLandsInUserTurn(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-overflow")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	for range maxHeldForPendingNext + 10 {
		tr.PushStdoutLine(r8Chunk("sched-1", "t"))
	}
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	var evs []runtime.Event
	ends := 0
	evs = runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	evs = append(evs, collectForWindow(r.Events(), 200*time.Millisecond)...)
	starts, text, _ := r9Turns(evs)
	for _, s := range starts {
		if s.ClientMsgID == "c-b" && text[s.TurnID] != "answer to B" {
			n := strings.Count(text[s.TurnID], "t")
			t.Fatalf("user turn holds %d bytes of the wake's output besides its own answer (held limit %d)", n, maxHeldForPendingNext)
		}
	}
}

// R10-5: wake output held for pendingNext is not in AdapterState. A daemon
// restart while it is held (the frames were checkpointed, so they are acked and
// never redelivered) loses it: the wake's turn opens without "tick".
func TestR10HeldWakeOutputLostAcrossAttach(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r10-attach"}, nil
	}
	ad := NewGrokAdapter()
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r10-attach", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Chunk("sched-1", "tick"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"__mark__"}}}`)
	var last runtime.RunnerState
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			last = cp.State
		}
		sm, ok := ev.(runtime.SessionMetaEvent)
		return ok && sm.Title == "__mark__"
	})
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if ok {
			last = cp.State
		}
		return ok
	})
	var p adapterState
	_ = json.Unmarshal(last.AdapterState, &p)
	if p.PendingNext == nil || p.PendingNext.PromptID != "sched-1" {
		t.Fatalf("checkpoint pendingNext = %+v, want sched-1 waiting", p.PendingNext)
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
	tr2.PushStdoutLine(r8Q("", ""))
	tr2.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r2.Events(), 500*time.Millisecond)
	all := ""
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleAssistant {
			all += "|" + m.Text
		}
	}
	if !strings.Contains(all, "tick") {
		rev2Dump(t, evs)
		t.Fatalf("assistant text after Attach %q: the wake's held output %q is gone (acked before the restart, not in AdapterState)", all, "tick")
	}
}

// R10-6: two wakes run while the user's prompt waits; the second supersedes the
// first in pendingNext. The first wake's held output is replayed in the second
// wake's turn with the first wake's promptId; is it kept?
func TestR10SupersededWakeHeldOutputKept(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-supersede")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>one", "sched-2=<system-reminder>two", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>one", "sched-2=<system-reminder>two", "pB=check this"))
	tr.PushStdoutLine(r8Chunk("sched-1", "tick1"))
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("sched-2", "<system-reminder>two", "pB=check this"))
	tr.PushStdoutLine(r8Chunk("sched-2", "tick2"))
	tr.PushStdoutLine(r8Done("sched-2"))
	tr.PushStdoutLine(r8Q("pB", "check this"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	all := ""
	for _, s := range starts {
		all += fmt.Sprintf("[%s %s %q] ", s.ClientMsgID, anchors[s.TurnID], text[s.TurnID])
		if s.ClientMsgID == "c-b" && text[s.TurnID] != "answer to B" {
			rev2Dump(t, evs)
			t.Fatalf("user turn text %q", text[s.TurnID])
		}
	}
	if !strings.Contains(all, "tick1") || !strings.Contains(all, "tick2") {
		rev2Dump(t, evs)
		t.Fatalf("turns %s: a wake's output is lost", all)
	}
}

// R10-G: the round-9 random interleaving, with the full rule: every steer the
// adapter accepted (DispositionSteered) ends exactly once, echoed with its
// ClientMsgID, handed back (Discarded/Refused/Cancelled), and no echo is left
// without an owner while some steer was handed back.
func TestR10RandomInterleavingEverySteerEndsOnce(t *testing.T) {
	bad := 0
	rev6SnapHook = func(t *testing.T, iter int, evs []runtime.Event, trace []string) {
		sent := 0
		for _, s := range trace {
			if strings.HasPrefix(s, "SendSteer(") {
				sent++
			}
		}
		outcome := map[string]int{}
		orphan := 0
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.MessageEvent:
				if e.Interjection {
					if e.ClientMsgID == "" {
						orphan++
					} else {
						outcome[e.ClientMsgID]++
					}
				}
			case runtime.QueueEvent:
				switch e.State {
				case runtime.QueueDiscarded, runtime.QueueRefused, runtime.QueueCancelled:
					outcome[e.ClientMsgID]++
				}
			case runtime.TurnStartedEvent:
				// Round 10b (lead's decision): Grok's fallback turn for a steer is
				// that steer's outcome.
				if e.AgentInitiated && e.ClientMsgID != "" {
					outcome[e.ClientMsgID]++
				}
			}
		}
		report := func(format string, args ...any) {
			bad++
			if bad <= 5 {
				t.Errorf("iter %d: "+format+"\ntrace=%v", append(append([]any{iter}, args...), trace)...)
			}
		}
		for id, n := range outcome {
			if n > 1 {
				report("steer %s has %d outcomes", id, n)
			}
		}
		if len(outcome)+orphan < sent {
			report("%d steers sent, %d resolved (+%d orphan echoes): some never ended", sent, len(outcome), orphan)
		}
		if orphan > 0 {
			report("%d echo(es) without ClientMsgID", orphan)
		}
	}
	defer func() { rev6SnapHook = nil }()
	for seed := int64(101); seed < 101+int64(stressRuns(2, 12)); seed++ {
		rng := mathrand.New(mathrand.NewSource(seed))
		for iter := range 300 {
			runGrokRandomInterleavingIter(t, rng, int(seed)*1000+iter)
		}
	}
	if bad > 0 {
		t.Errorf("%d steer violations", bad)
	}
}

// R10-7: cursor encoding sanity: an open-turn cursor of a long transcript still
// fits a 32-bit int and never equals a real index.
func TestR10OpenTurnCursorFits32Bit(t *testing.T) {
	if openTurnCursorBase+1_000_000 > 1<<31-1 {
		t.Fatal("open-turn cursor overflows int32")
	}
}

func r10Tool(pid, kind, status string) string {
	meta := ""
	if pid != "" {
		meta = `,"_meta":{"promptId":"` + pid + `"}`
	}
	st := ""
	if status != "" {
		st = `,"status":"` + status + `"`
	}
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"` + kind + `","toolCallId":"call-w1","title":"run_terminal_command","kind":"execute"` + st + `}` + meta + `}}`
}

// R10-8: real Grok writes some tool_call_update frames without a promptId
// (recording 26: the in_progress update). While the wake's frames with its
// promptId are held, such an update is handled at once: the wake's tool starts
// in the user's turn, and its held start and completion follow it there.
func TestR10HeldWakeToolSplitByUpdateWithoutPromptID(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-tool")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>Scheduled task", "pB=check this"))
	tr.PushStdoutLine(r10Tool("sched-1", "tool_call", ""))
	tr.PushStdoutLine(r10Tool("", "tool_call_update", "in_progress"))
	tr.PushStdoutLine(r10Tool("sched-1", "tool_call_update", "completed"))
	tr.PushStdoutLine(r8Chunk("sched-1", "tick"))
	tr.PushStdoutLine(r8Done("sched-1"))
	tr.PushStdoutLine(r8Q("pB", "check this"))
	tr.PushStdoutLine(r8Chunk("pB", "answer to B"))
	tr.PushStdoutLine(r8Done("pB"))
	tr.PushStdoutLine(r8Q("", ""))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	starts, _, _ := r9Turns(evs)
	if testing.Verbose() {
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.ToolStartedEvent:
				t.Logf("ToolStarted %s turn=%s seq=%d", e.ToolUseID, e.TurnID, e.Seq)
			case runtime.ToolCompletedEvent:
				t.Logf("ToolCompleted %s turn=%s seq=%d", e.ToolUseID, e.TurnID, e.Seq)
			case runtime.ToolUpdatedEvent:
				t.Logf("ToolUpdated %s turn=%s seq=%d", e.ToolUseID, e.TurnID, e.Seq)
			case runtime.TurnStartedEvent:
				t.Logf("TurnStarted %s %s seq=%d", e.TurnID, e.ClientMsgID, e.Seq)
			}
		}
	}
	user := ""
	for _, s := range starts {
		if s.ClientMsgID == "c-b" {
			user = s.TurnID
		}
	}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolStartedEvent:
			if e.TurnID == user {
				rev2Dump(t, evs)
				t.Fatalf("the wake's tool call-w1 started in the user's turn %s", user)
			}
		case runtime.ToolCompletedEvent:
			if e.TurnID == user {
				rev2Dump(t, evs)
				t.Fatalf("the wake's tool call-w1 completed in the user's turn %s", user)
			}
		}
	}
}

// R10-9: the Idle signal is emitted after r.mu is released. A Send racing it
// (RuntimeEnv's own retry from another trigger, or the user's message) can start
// a turn in between: the session then reports Idle after TurnStarted.
func TestR10IdleAfterTurnStartedRace(t *testing.T) {
	hits := 0
	for iter := range 150 {
		func() {
			ctx, tr, r := r9Open(t, fmt.Sprintf("h-r10-race-%d", iter))
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
				t.Fatal(err)
			}
			tr.PushStdoutLine(r8Q("pA", "A"))
			tr.PushStdoutLine(r8Q("pA", "A", "task-completed-W=bg done"))
			tr.PushStdoutLine(r8Q("", "", "task-completed-W=bg done"))
			tr.PushStdoutLine(r8Done("pA"))
			tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
			runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err == nil {
				t.Fatal("Send B not refused")
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for range 2000 {
					if res, err := r.Send(ctx, runtime.TurnInput{Text: "B", ClientMsgID: "c-b"}); err == nil && res.Disposition == runtime.DispositionStarted {
						return
					}
				}
			}()
			tr.PushStdoutLine(r8Q("", ""))
			<-done
			evs := r11Mark(tr, ctx, t, r, "__idle_done__")
			started := false
			for _, ev := range evs {
				switch e := ev.(type) {
				case runtime.TurnStartedEvent:
					started = true
				case runtime.SessionMetaEvent:
					if e.Idle != nil && *e.Idle && started {
						hits++
					}
				}
			}
		}()
	}
	if hits > 0 {
		t.Fatalf("%d/150 runs reported Idle after the next turn's TurnStarted", hits)
	}
}

// R10 probe: are the new recordings' trailing turns closed in a load replay?
func TestR10ProbeNewLoadsTrailingTurn(t *testing.T) {
	for _, f := range []string{"testdata/grok/25-steer-final-answer-load.jsonl", "testdata/grok/27-cancel-pending-wake-load.jsonl"} {
		evs, unstable := coalesceReplayHistory(r8LoadFrames(t, f), time.Unix(0, 0))
		b := sliceHistoryBatch(historyLoad{historyID: "h", events: evs, unstable: unstable}, "", true)
		t.Logf("%s: %d events, cursor %s, trailing open at %d", f, len(evs), b.Cursor, trailingOpenTurnStart(evs))
		if open := trailingOpenTurnStart(evs); open < len(evs) {
			t.Errorf("%s: trailing turn open", f)
		}
	}
}

func TestR10ProbeDump25Load(t *testing.T) {
	evs, _ := coalesceReplayHistory(r8LoadFrames(t, "testdata/grok/25-steer-final-answer-load.jsonl"), time.Unix(0, 0))
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			t.Logf("TurnStarted %s trig=%s", e.TurnID, e.Trigger)
		case runtime.TurnEndedEvent:
			t.Logf("TurnEnded %s", e.TurnID)
		case runtime.MessageEvent:
			txt := e.Text
			if len(txt) > 60 {
				txt = txt[:60]
			}
			t.Logf("Message role=%s interj=%v %q", e.Role, e.Interjection, txt)
		default:
			t.Logf("%T", ev)
		}
	}
}

// R10-10: an echo whose text matches a steer not answered yet is given to an
// accepted steer with other text (accepted group first, then "first in group"
// when the text does not match). If the accepted one is never echoed, the user's
// second steer is handed back although Grok took it, and the first is reported
// taken although it was not.
func TestR10EchoTextMatchLosesToAcceptedGroup(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r10-echo-text")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", When: runtime.WhenSteer, ClientMsgID: "c-1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "second", When: runtime.WhenSteer, ClientMsgID: "c-2"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"second"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 400*time.Millisecond)
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Interjection && m.Text == "second" && m.ClientMsgID != "c-2" {
			rev2Dump(t, evs)
			t.Fatalf("echo %q attributed to %s, want c-2", m.Text, m.ClientMsgID)
		}
	}
}
