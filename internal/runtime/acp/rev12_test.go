package acp

// Review round 12 repros (moved in from the reviewer; assertions unchanged).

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

// Q1c: the settle timer's stale-generation guard, deterministically. A fire of
// an older generation (a timer stopped too late to cancel) does nothing and
// leaves the live timer armed; the current generation hands the steer back.
func TestR12StaleTimerGenIgnored(t *testing.T) {
	prev := steerSettleTimeout.Load()
	steerSettleTimeout.Store(int64(time.Hour))
	defer steerSettleTimeout.Store(prev)
	_, _, rr, _ := r10bAwaiting(t, "h-r12-gen")
	r := rr.(*acpRunner)
	r.mu.Lock()
	g1 := r.steerTimerGen
	armed := r.steerTimer != nil
	r.armSteerTimerLocked(true)
	g2 := r.steerTimerGen
	r.mu.Unlock()
	if !armed || g2 == g1 {
		t.Fatalf("timer armed=%v gen %d -> %d, want armed and a new generation", armed, g1, g2)
	}
	r.onSteerTimeout(g1)
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	if hb, n := r9Steers(evs, "c-steer"); len(hb) != 0 || n != 0 {
		rev2Dump(t, evs)
		t.Fatalf("stale generation acted: handbacks %+v taken %d", hb, n)
	}
	r.mu.Lock()
	live := r.steerTimer != nil
	r.mu.Unlock()
	if !live {
		t.Fatal("stale fire cleared the live timer")
	}
	r.onSteerTimeout(g2)
	evs = collectForWindow(r.Events(), 150*time.Millisecond)
	r9WantHandback(t, evs, "c-steer", "also this", runtime.QueueDiscarded)
}

// Q1a: after Attach with a steer awaiting its fallback and no turn running, the
// settle timer must be armed: otherwise Send stays ErrTurnBusy until a turn ends,
// and with no fallback coming none does (the drain stalls).
func TestR12AttachAwaitingSteerArmsTimer(t *testing.T) {
	prev := steerSettleTimeout.Load()
	steerSettleTimeout.Store(int64(200 * time.Millisecond))
	defer steerSettleTimeout.Store(prev)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r12-att"}, nil
	}
	ad := NewGrokAdapter()
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-r12-att", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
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
	var last runtime.RunnerState
	evs = append(evs, r11Mark(tr, ctx, t, r, "__m__")...)
	for _, ev := range evs {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			last = cp.State
		}
	}
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if ok {
			last = cp.State
		}
		return ok && cp.State.LastSeq >= tr.LastSeq()
	})...)
	var p adapterState
	_ = json.Unmarshal(last.AdapterState, &p)
	open := false
	for _, s := range p.PendingInterjects {
		open = open || (!s.Closed && s.AwaitingFallback)
	}
	if !open {
		t.Fatalf("checkpoint has no awaiting steer: %+v", p.PendingInterjects)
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
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-n"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send after Attach with the steer awaiting = %v, want ErrTurnBusy", err)
	}
	evs2 := collectForWindow(r2.Events(), 800*time.Millisecond)
	r9WantHandback(t, evs2, "c-steer", "also this", runtime.QueueDiscarded)
}

// Q4b: a steer accepted, not read, in a turn that fails is handed back at once,
// and Send(now_if_idle) is open right after TurnEnded: if Grok then runs the
// steer as a fallback (unverified for a failed turn; it does after a normal end and a
// cancel, recordings 30, 34) the steer is delivered twice, the H1 shape.
func TestR12FailedTurnLeavesH1Window(t *testing.T) {
	ctx, tr, r := r9Open(t, "h-r12-failed")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "A", ClientMsgID: "c-a"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(r8Q("pA", "A"))
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "also this", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r10Echo)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"model unavailable"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, collectForWindow(r.Events(), 50*time.Millisecond)...)
	hb, _ := r9Steers(evs, "c-steer")
	_, err := r.Send(ctx, runtime.TurnInput{Text: "also this", ClientMsgID: "c-steer-resent"})
	if len(hb) == 1 && err == nil {
		t.Fatalf("steer handed back (%s) and the drain Send went through at once: a fallback Grok still runs delivers it twice", hb[0].State)
	}
}

// Q3: the original late_bound_anchor ordering (queue change before output),
// many times: whichever side wins, one turn, its output in it, the anchor bound
// at start or at end, never a second (foreign wake) turn.
func TestR12LateBoundOriginalOrderStress(t *testing.T) {
	const sid = gsid
	for i := range 200 {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			tr := basicTurnTransport(grokInitResp, grokNewResp, func(id string) []string {
				return []string{
					`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + sid + `","entries":[],"runningPromptId":"p-late","runningKind":"prompt","runningText":"late anchor"}}`,
					`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}},"_meta":{"promptId":"p-late"}}}`,
					`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`,
				}
			})
			r := rev2Open(t, NewGrokAdapter(), tr, fmt.Sprintf("h-r12-lba-%d", i))
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "late anchor", ClientMsgID: "c-l"}); err != nil {
				t.Fatal(err)
			}
			evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
			evs = append(evs, collectForWindow(r.Events(), 30*time.Millisecond)...)
			starts, text, anchors := r9Turns(evs)
			if len(starts) != 1 {
				rev2Dump(t, evs)
				t.Fatalf("iter %d: %d turns", i, len(starts))
			}
			s := starts[0]
			if s.ClientMsgID != "c-l" || text[s.TurnID] != "ok" || anchors[s.TurnID] != "p-late" || (s.NativeAnchor != "" && s.NativeAnchor != "p-late") {
				rev2Dump(t, evs)
				t.Fatalf("iter %d: start %+v text %q end anchor %q", i, s, text[s.TurnID], anchors[s.TurnID])
			}
			_ = tr.Detach()
		}()
	}
}

// Q5: output of X streaming while Interrupt's local settle hands X's start off
// to readLoop. X's text must be the held output first, then every chunk in order.
func TestR12HandoffInFlightChunkOrder(t *testing.T) {
	for iter := range 15 {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: fmt.Sprintf("h-r12-ho-%d", iter)}, nil
			}
			ad := NewGrokAdapter(WithInterruptConfirmTimeout(30 * time.Millisecond))
			r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: fmt.Sprintf("s-r12-ho-%d", iter), Cwd: "/home/me/proj"})
			if err != nil {
				t.Fatal(err)
			}
			defer tr.Detach()
			tr.PushStdoutLine(r8Q("task-completed-W", "w", "task-completed-X=x"))
			tr.PushStdoutLine(r8Q("task-completed-X", "x"))
			tr.PushStdoutLine(r8Chunk("task-completed-X", "H"))
			r11Mark(tr, ctx, t, r, "__m__")
			// Read events while the chunks stream in, as RuntimeEnv does: with
			// nobody reading, readLoop blocks on a full events channel holding
			// emitMu, and Interrupt waits for it (a test-only deadlock).
			events := make(chan runtime.Event, 1<<16)
			go func() {
				for ev := range r.Events() {
					events <- ev
				}
				close(events)
			}()
			var want strings.Builder
			want.WriteString("H")
			const n = 3000
			for i := range n {
				fmt.Fprintf(&want, "<%d>", i)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				time.Sleep(time.Duration(15+iter) * time.Millisecond)
				for i := range n {
					tr.PushStdoutLine(r8Chunk("task-completed-X", fmt.Sprintf("<%d>", i)))
				}
			}()
			if _, err := r.Interrupt(ctx); err != nil {
				t.Fatal(err)
			}
			<-done
			tr.PushStdoutLine(r11FallbackDone("task-completed-X"))
			evs := runtimetest.CollectUntil(t, ctx, events, func(ev runtime.Event) bool {
				te, ok := ev.(runtime.TurnEndedEvent)
				return ok && te.NativeAnchor == "task-completed-X"
			})
			evs = append(evs, collectForWindow(events, 100*time.Millisecond)...)
			starts, text, anchors := r9Turns(evs)
			var got string
			nx := 0
			for _, s := range starts {
				if anchors[s.TurnID] == "task-completed-X" {
					got = text[s.TurnID]
					nx++
				}
			}
			if nx != 1 || got != want.String() {
				i := 0
				for i < len(got) && i < want.Len() && got[i] == want.String()[i] {
					i++
				}
				t.Logf("len got %d want %d", len(got), want.Len())
				t.Fatalf("iter %d: %d X turns; text diverges at byte %d: got %.60q want %.60q", iter, nx, i, got[min(i, len(got)):], want.String()[min(i, want.Len()):])
			}
		}()
	}
}

// Q5b: X's end frame in flight while Interrupt's local settle hands X's start to
// readLoop: X must end once, no second turn opens for the replayed held output,
// and the session is free afterwards.
func TestR12HandoffInFlightDone(t *testing.T) {
	for k := 10; k < 70; k++ {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: fmt.Sprintf("h-r12-hd-%d", k)}, nil
			}
			ad := NewGrokAdapter(WithInterruptConfirmTimeout(30 * time.Millisecond))
			r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: fmt.Sprintf("s-r12-hd-%d", k), Cwd: "/home/me/proj"})
			if err != nil {
				t.Fatal(err)
			}
			defer tr.Detach()
			tr.PushStdoutLine(r8Q("task-completed-W", "w", "task-completed-X=x"))
			tr.PushStdoutLine(r8Q("task-completed-X", "x"))
			tr.PushStdoutLine(r8Chunk("task-completed-X", "H"))
			r11Mark(tr, ctx, t, r, "__m__")
			done := make(chan struct{})
			go func() {
				defer close(done)
				time.Sleep(15 * time.Millisecond)
				for i := range k {
					tr.PushStdoutLine(r8Chunk("task-completed-X", fmt.Sprintf("<%d>", i)))
				}
				tr.PushStdoutLine(r11FallbackDone("task-completed-X"))
			}()
			if _, err := r.Interrupt(ctx); err != nil {
				t.Fatal(err)
			}
			<-done
			evs := collectForWindow(r.Events(), 200*time.Millisecond)
			starts, _, anchors := r9Turns(evs)
			ended := map[string]bool{}
			for _, ev := range evs {
				if te, ok := ev.(runtime.TurnEndedEvent); ok {
					ended[te.TurnID] = true
				}
			}
			nx := 0
			for _, s := range starts {
				if !ended[s.TurnID] {
					rev2Dump(t, evs)
					t.Fatalf("k=%d: turn %s (%s) never ended", k, s.TurnID, s.NativeAnchor)
				}
				if anchors[s.TurnID] == "task-completed-X" {
					nx++
				}
			}
			if nx != 1 {
				rev2Dump(t, evs)
				t.Fatalf("k=%d: %d X turns", k, nx)
			}
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-n"}); err != nil {
				t.Fatalf("k=%d: Send after X = %v", k, err)
			}
		}()
	}
}
