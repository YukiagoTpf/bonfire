package acp

import (
	"context"
	"encoding/json"
	"errors"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Round 11 (acp-fix11): tests for the fixes and for the mutants that survived.

// H1: while a steer's outcome is open with no turn running, Send(now_if_idle) is
// busy and writes nothing; the fallback turn's TurnEnded is the retry signal.
func TestR11SendBusyWhileSteerAwaits(t *testing.T) {
	ctx, tr, r, _ := r10bAwaiting(t, "h-r11f-busy")
	tr.ResetWrites()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-n"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send while the steer awaits its fallback = %v, want ErrTurnBusy", err)
	}
	if n := len(tr.Writes()); n != 0 {
		t.Fatalf("refused Send wrote %d frames", n)
	}
	r9Fallback(tr, "1", "also this")
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		te, ok := ev.(runtime.TurnEndedEvent)
		return ok && isGrokSteerFallback(te.NativeAnchor)
	})
	r11Mark(tr, ctx, t, r, "__after__")
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-n"}); err != nil || res.Disposition != runtime.DispositionStarted {
		t.Fatalf("Send after the fallback turn = %+v %v", res, err)
	}
}

// H1: a refused Send waiting for a steer gets the Idle hint when the steer ends
// with no turn to follow (here: refused by Grok after its turn ended).
func TestR11IdleHintAfterSteerRefusedIdle(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-idle")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m__")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-n"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send with the steer unanswered = %v, want ErrTurnBusy", err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"no prompt is running"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueRefused)
	for _, ev := range evs {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.Idle != nil && *m.Idle {
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("no Idle hint after the steer ended")
}

// Recording 33: a steer accepted before the prompt started runs as a fallback
// turn before that prompt. The fallback is claimed (never ignored as a wake that
// raced the Send) and opens after the user's turn, with its own output.
func TestR11RecordedSteerBeforePrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/33-steer-before-prompt-live.jsonl")
	r := rr.r.(*acpRunner)
	// The recorded prompt is an image (a bad one) plus text; the adapter writes
	// whatever it builds, replay is not strict.
	rr.host.SeedBlob(r.Ref().SessionID(), "img", "image/png", makePNG(64, 64))
	rr.send(runtime.TurnInput{Text: "Describe this image.", ClientMsgID: "c-a", Attachments: []runtime.Attachment{{Mime: "image/png", BlobID: "img", Width: 64, Height: 64}}})
	if res, err := r.Send(ctx, runtime.TurnInput{Text: "Also end your answer with the word STEER_OK.", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer = %+v %v", res, err)
	}
	ends := 0
	evs := rr.until(func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	r9WantTaken(t, evs, "c-steer", "Also end your answer with the word STEER_OK.")
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if isGrokSteerFallback(anchors[s.TurnID]) && !strings.Contains(text[s.TurnID], "STEER_OK") {
			rev2Dump(t, evs)
			t.Fatalf("fallback turn text %q, want the steer's answer", text[s.TurnID])
		}
		if s.ClientMsgID == "c-a" && strings.Contains(text[s.TurnID], "STEER_OK") {
			rev2Dump(t, evs)
			t.Fatal("the fallback's output landed in the user's turn")
		}
	}
}

// Recording 34: two late steers; the user cancels during the first fallback. The
// first ends with its cancelled fallback turn, the second fallback still runs:
// both steers are taken, once each.
func TestR11RecordedCancelDuringFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(WithInterruptConfirmTimeout(2*time.Second)), "grok/34-cancel-during-fallback-live.jsonl")
	rr.send(runtime.TurnInput{Text: "Do not use any tools. Write a numbered list of 8 short facts about rivers, one per line.", ClientMsgID: "c-a"})
	evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	evs = append(evs, collectForWindow(rr.r.Events(), 100*time.Millisecond)...)
	for _, st := range []struct{ id, text string }{{"c-1", "Also end your answer with the word FIRST_OK."}, {"c-2", "Also end your answer with the word SECOND_OK."}} {
		if _, err := rr.r.Send(ctx, runtime.TurnInput{Text: st.text, When: runtime.WhenSteer, ClientMsgID: st.id}); err != nil {
			t.Fatal(err)
		}
	}
	evs = append(evs, rr.until(func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.TurnStartedEvent)
		return ok && ts.ClientMsgID == "c-1"
	})...)
	// The recorded burst after cancel can fill Events before Interrupt
	// returns. Keep consuming events as RuntimeEnv does during the call.
	interrupted := make(chan error, 1)
	go func() {
		_, err := rr.r.Interrupt(ctx)
		interrupted <- err
	}()
interrupt:
	for {
		select {
		case ev, ok := <-rr.r.Events():
			if !ok {
				t.Fatal("events closed during interrupt")
			}
			evs = append(evs, ev)
		case err := <-interrupted:
			if err != nil {
				t.Fatal(err)
			}
			break interrupt
		case <-ctx.Done():
			t.Fatal("interrupt did not return:", ctx.Err())
		}
	}
	evs = append(evs, collectForWindow(rr.r.Events(), 400*time.Millisecond)...)
	r9WantTaken(t, evs, "c-1", "Also end your answer with the word FIRST_OK.")
	r9WantTaken(t, evs, "c-2", "Also end your answer with the word SECOND_OK.")
}

// Recording 32: a steer after the final answer while a background wake is
// pending: its fallback turn runs first and claims it, then the wake's turn.
func TestR11RecordedFallbackBeforeWake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/32-fallback-before-wake-live.jsonl")
	rr.send(runtime.TurnInput{Text: "First use run_terminal_command with is_background=true to start `sleep 2 && echo BG_DONE` as a BACKGROUND command. Then, in the foreground, run the shell command `sleep 8` and wait for it. Then reply exactly A_DONE.", ClientMsgID: "c-a"})
	evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	evs = append(evs, collectForWindow(rr.r.Events(), 200*time.Millisecond)...)
	if _, err := rr.r.Send(ctx, runtime.TurnInput{Text: "Also end your answer with the word STEER_OK.", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	ends := 0
	evs = append(evs, rr.until(func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 3
	})...)
	r9WantTaken(t, evs, "c-steer", "Also end your answer with the word STEER_OK.")
	var order []string
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			order = append(order, string(ts.Trigger))
		}
	}
	if strings.Join(order, ",") != "user,user,background_wake" {
		rev2Dump(t, evs)
		t.Fatalf("turn order %v, want the user turn, the steer's fallback, then the wake", order)
	}
}

// L4: a turn handed off outside readLoop (Interrupt's local settle of an RPC-less
// turn) replays its held output on readLoop, into its own turn.
func TestR11HandoffReplayOnReadLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r11f-handoff"}, nil
	}
	ad := NewGrokAdapter(WithInterruptConfirmTimeout(30 * time.Millisecond))
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r11f-handoff", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Detach()
	// Wake W runs (an RPC-less turn); wake X waits behind it and starts while W is
	// still the turn here: X is deferred and its output held.
	tr.PushStdoutLine(r8Q("task-completed-W", "w", "task-completed-X=x"))
	tr.PushStdoutLine(r8Q("task-completed-X", "x"))
	tr.PushStdoutLine(r8Chunk("task-completed-X", "held output"))
	r11Mark(tr, ctx, t, r, "__m__")
	var offLoop atomic.Int32
	hook := func() {
		buf := make([]byte, 64<<10)
		if !strings.Contains(string(buf[:goruntime.Stack(buf, false)]), "(*acpRunner).readLoop") {
			offLoop.Add(1)
		}
	}
	testHookReplayHeld.Store(&hook)
	defer testHookReplayHeld.Store(nil)
	if _, err := r.Interrupt(ctx); err != nil { // unconfirmed: settles W locally
		t.Fatal(err)
	}
	tr.PushStdoutLine(r11FallbackDone("task-completed-X"))
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	if n := offLoop.Load(); n != 0 {
		t.Fatalf("held output replayed off readLoop %d times", n)
	}
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if anchors[s.TurnID] == "task-completed-X" && text[s.TurnID] == "held output" {
			return
		}
	}
	rev2Dump(t, evs)
	t.Fatal("the held output was not replayed into X's turn")
}

// A wake superseded in pendingNext finished (Grok runs one prompt at a time): its
// late output is a trailing chunk, not a new turn.
func TestR11SupersededWakeTrailingChunkIgnored(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-super")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "check this", ClientMsgID: "c-b"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("", "", "sched-1=<system-reminder>one", "sched-2=<system-reminder>two", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-1", "<system-reminder>one", "sched-2=<system-reminder>two", "pB=check this"))
	tr.PushStdoutLine(r8Q("sched-2", "<system-reminder>two", "pB=check this"))
	tr.PushStdoutLine(r8Done("sched-2"))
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
	tr.PushStdoutLine(r8Chunk("sched-1", "late"))
	evs = append(evs, collectForWindow(r.Events(), 200*time.Millisecond)...)
	if starts, _, _ := r9Turns(evs); len(starts) != 2 {
		rev2Dump(t, evs)
		t.Fatalf("%d turns, want the user's and sched-2's (sched-1's late chunk opens none)", len(starts))
	}
}

// Q17: the commit race in finishFrame (the hook lands a commit right where
// finishFrame takes r.mu for its checkpoint).
func TestR11FinishFrameCheckpointRace(t *testing.T) {
	ctx, tr, rr := r9Open(t, "h-r11f-ff")
	r := rr.(*acpRunner)
	var once sync.Once
	hook := func(site string) {
		if site != "finishFrame" {
			return
		}
		once.Do(func() {
			r.mu.Lock()
			r.inTurn = true
			r.turnExpectsRPC = true
			r.activeTurnID = "t_ff"
			r.owedTurnStart = &runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{TurnID: "t_ff"}, Trigger: runtime.TriggerUser}
			r.mu.Unlock()
		})
	}
	testHookSnapshotSite.Store(&hook)
	defer testHookSnapshotSite.Store(nil)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"session_info_update","title":"x"}}}`)
	evs := runtimetest.CollectUntil(t, ctx, rr.Events(), func(ev runtime.Event) bool {
		ts, ok := ev.(runtime.TurnStartedEvent)
		return ok && ts.TurnID == "t_ff"
	})
	for _, ev := range evs {
		if cp, ok := ev.(runtime.CheckpointEvent); ok && cp.State.ActiveTurnID == "t_ff" {
			t.Fatalf("checkpoint seq %d carries t_ff before its TurnStarted", cp.Seq)
		}
	}
}

func r11State(t *testing.T, r runtime.Runner) adapterState {
	t.Helper()
	var st adapterState
	if err := json.Unmarshal(r.State().AdapterState, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// Q26: a refused steer's tombstone needs no echo: it is dropped at once.
func TestR11RefusedSteerTombstoneDropped(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-refused")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m__")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer, ClientMsgID: "c-x"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"no"}}`)
	r11Mark(tr, ctx, t, r, "__m2__")
	if st := r11State(t, r); len(st.PendingInterjects) != 0 {
		t.Fatalf("pending steers after a refusal: %+v", st.PendingInterjects)
	}
}

// r11AwaitingNoEcho is r10bAwaiting without the echo: the steer was accepted
// during turn A, never read, and A ended.
func r11AwaitingNoEcho(t *testing.T, hid string) (context.Context, *runtimetest.ReplayTransport, runtime.Runner, []runtime.Event) {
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
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	return ctx, tr, r, evs
}

func r11AgentTurn(t *testing.T, ctx context.Context, tr *runtimetest.ReplayTransport, r runtime.Runner, pid string) []runtime.Event {
	t.Helper()
	tr.PushStdoutLine(r8Chunk(pid, "on my own"))
	tr.PushStdoutLine(r8Done(pid))
	return runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
}

// Q11, Q27: a tombstone waits closedSteerTurnEnds turn ends counted from its
// close (not from its write) for a late echo, which it absorbs; then it goes.
func TestR11TombstoneLifetime(t *testing.T) {
	t.Run("late_echo_absorbed", func(t *testing.T) {
		ctx, tr, r, evs := r11AwaitingNoEcho(t, "h-r11f-tomb")
		evs = append(evs, r11AgentTurn(t, ctx, tr, r, "cont-1")...)
		evs = append(evs, r11AgentTurn(t, ctx, tr, r, "cont-2")...)
		r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
		// Three more turn ends: five since the write, three since the close.
		for _, pid := range []string{"cont-3", "cont-4", "cont-5"} {
			evs = append(evs, r11AgentTurn(t, ctx, tr, r, pid)...)
		}
		tr.PushStdoutLine(r10Echo)
		evs = append(evs, r11Mark(tr, ctx, t, r, "__m__")...)
		for _, ev := range evs {
			if m, ok := ev.(runtime.MessageEvent); ok && m.Interjection && m.ClientMsgID == "" {
				rev2Dump(t, evs)
				t.Fatal("late echo for a tombstone reported as an orphan")
			}
		}
		if st := r11State(t, r); len(st.PendingInterjects) != 0 {
			t.Fatalf("tombstone kept after its echo: %+v", st.PendingInterjects)
		}
	})
	t.Run("dropped_after_turn_ends", func(t *testing.T) {
		ctx, tr, r, _ := r11AwaitingNoEcho(t, "h-r11f-tomb2")
		for i := range 2 + closedSteerTurnEnds - 1 {
			r11AgentTurn(t, ctx, tr, r, "c2-"+string(rune('a'+i)))
		}
		r11Mark(tr, ctx, t, r, "__m__")
		if st := r11State(t, r); len(st.PendingInterjects) != 1 {
			t.Fatalf("tombstone gone before %d turn ends since its close: %+v", closedSteerTurnEnds, st.PendingInterjects)
		}
		r11AgentTurn(t, ctx, tr, r, "c2-last")
		r11Mark(tr, ctx, t, r, "__m2__")
		if st := r11State(t, r); len(st.PendingInterjects) != 0 {
			t.Fatalf("tombstone kept past %d turn ends: %+v", closedSteerTurnEnds, st.PendingInterjects)
		}
	})
}

// Q29: tombstones are bounded by maxSteerEntries.
func TestR11SteerEntriesBounded(t *testing.T) {
	_, _, rr := r9Open(t, "h-r11f-bound")
	r := rr.(*acpRunner)
	r.mu.Lock()
	for i := range maxSteerEntries + 10 {
		r.pendingInterjects = append(r.pendingInterjects, pendingInterjectSend{RPCID: int64(100 + i), ClientMsgID: "c", Closed: true, Answered: true})
	}
	r.pruneSteersLocked()
	n := len(r.pendingInterjects)
	r.mu.Unlock()
	if n > maxSteerEntries {
		t.Fatalf("%d steer entries, want at most %d", n, maxSteerEntries)
	}
}

// Q31: a turn ending "interrupted" cancels the steers of that turn too.
func TestR11InterruptedStopReasonCancels(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-intr")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m__")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"interrupted"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueCancelled)
}

// Q32: thinking after the steer was accepted is the model reading it too.
func TestR11SteerTakenAtThinking(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-think")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	r11Mark(tr, ctx, t, r, "__m__")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hmm"}},"_meta":{"promptId":"pA"}}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.ThinkingDeltaEvent); return ok })
	r9WantTaken(t, evs, "c-steer", "also this")
}

// Q24: a fallback running with the user's own prompt text is still Grok's
// fallback, never bound as the user's prompt.
func TestR11FallbackWithPromptTextNotBound(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-same")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "same", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "same", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	fb := grokSteerFallbackPrefix + "s"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Q(fb, "same"))
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r11FallbackDone(fb))
	tr.PushStdoutLine(r8Q("pA", "same"))
	tr.PushStdoutLine(r8Chunk("pA", "answer"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if s.ClientMsgID == "c-a" && (anchors[s.TurnID] != "pA" || text[s.TurnID] != "answer") {
			rev2Dump(t, evs)
			t.Fatalf("user turn: anchor %q text %q, want pA and its answer", anchors[s.TurnID], text[s.TurnID])
		}
	}
	r9WantTaken(t, evs, "c-steer", "same")
}

// Q24, listed: a fallback listed in Grok's queue (M1) with the user's own
// prompt text, while the user's turn is unbound, is not the user's prompt.
// (Its output before any queue/changed naming it is not recorded: in recordings
// 28, 30 and 32-35 queue/changed always comes first.)
func TestR11ListedFallbackNotBound(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r11f-listed")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "same", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "same", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	fb := grokSteerFallbackPrefix + "s"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Q("", "", fb+"=same"))
	tr.PushStdoutLine(r8Q(fb, "same"))
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r11FallbackDone(fb))
	tr.PushStdoutLine(r8Q("pA", "same"))
	tr.PushStdoutLine(r8Chunk("pA", "answer"))
	tr.PushStdoutLine(r8Done("pA"))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 500*time.Millisecond)
	starts, text, anchors := r9Turns(evs)
	for _, s := range starts {
		if s.ClientMsgID == "c-a" && (anchors[s.TurnID] != "pA" || text[s.TurnID] != "answer") {
			rev2Dump(t, evs)
			t.Fatalf("user turn: anchor %q text %q, want pA and its answer", anchors[s.TurnID], text[s.TurnID])
		}
	}
	r9WantTaken(t, evs, "c-steer", "same")
}

// M1: while the steer's fallback is listed in Grok's queue, other turns ending
// (two wakes run ahead of it) do not hand it back.
func TestR11ListedFallbackOutlastsTwoTurns(t *testing.T) {
	_, tr, r, evs := r11AwaitingNoEcho(t, "h-r11f-outlast")
	fb := grokSteerFallbackPrefix + "o"
	tr.PushStdoutLine(r8Q("task-completed-W1", "one", "task-completed-W2=two", fb+"=also this"))
	tr.PushStdoutLine(r8Chunk("task-completed-W1", "w1"))
	tr.PushStdoutLine(r11FallbackDone("task-completed-W1"))
	tr.PushStdoutLine(r8Q("task-completed-W2", "two", fb+"=also this"))
	tr.PushStdoutLine(r8Chunk("task-completed-W2", "w2"))
	tr.PushStdoutLine(r11FallbackDone("task-completed-W2"))
	tr.PushStdoutLine(r8Q(fb, "also this"))
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r11FallbackDone(fb))
	evs = append(evs, collectForWindow(r.Events(), 500*time.Millisecond)...)
	if hb, taken := r9Steers(evs, "c-steer"); len(hb) != 0 || taken != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer: handbacks %+v, taken %d; want taken once by %s", hb, taken, fb)
	}
}

// The settle timer leaves a steer open while a turn runs (it may be its fallback
// behind a long wake), and restarts at that turn's end: the fallback starting
// soon after it is not raced by a timer re-armed during the wake.
func TestR11SteerTimerWaitsForRunningTurn(t *testing.T) {
	prev := steerSettleTimeout.Load()
	// Timeout 1s; the wake runs 1.5s (the timer fires in it and waits on); the
	// fallback starts 0.7s after the wake ends. Restarted at the wake's end the
	// timer fires at 2.5s, after the fallback started; not restarted it would
	// fire at 2s, between the two turns.
	steerSettleTimeout.Store(int64(time.Second))
	defer steerSettleTimeout.Store(prev)
	_, tr, r, evs := r11AwaitingNoEcho(t, "h-r11f-timer")
	tr.PushStdoutLine(r8Q("task-completed-W", "long wake"))
	tr.PushStdoutLine(r8Chunk("task-completed-W", "working"))
	evs = append(evs, collectForWindow(r.Events(), 1500*time.Millisecond)...)
	fb := grokSteerFallbackPrefix + "t"
	tr.PushStdoutLine(r11FallbackDone("task-completed-W"))
	evs = append(evs, collectForWindow(r.Events(), 700*time.Millisecond)...)
	tr.PushStdoutLine(r8Q(fb, "also this"))
	tr.PushStdoutLine(r8Chunk(fb, "fallback answer"))
	tr.PushStdoutLine(r11FallbackDone(fb))
	evs = append(evs, collectForWindow(r.Events(), 300*time.Millisecond)...)
	if hb, taken := r9Steers(evs, "c-steer"); len(hb) != 0 || taken != 1 {
		rev2Dump(t, evs)
		t.Fatalf("steer: handbacks %+v, taken %d; want taken once by %s", hb, taken, fb)
	}
}

// A fallback claims only an accepted steer: Grok answers and echoes a steer
// before it runs its fallback (recordings 28, 30, 32-35), so a fallback seen
// while a same-text steer is still unanswered is another steer's.
func TestR11FallbackSkipsUnansweredSteer(t *testing.T) {
	_, _, rr := r9Open(t, "h-r11f-unans")
	r := rr.(*acpRunner)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pendingInterjects = append(r.pendingInterjects, pendingInterjectSend{RPCID: 99, ClientMsgID: "c-new", Text: "x"})
	next := grokWakeTurn(grokSteerFallbackPrefix+"u", "x")
	if r.claimSteerFallbackLocked(next) || next.ClientMsgID != "" {
		t.Fatalf("fallback claimed the unanswered steer: %+v", next)
	}
}
