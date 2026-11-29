package acp

import (
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestGrokFallbackOutputBeforeQueueChange(t *testing.T) {
	for _, tc := range []struct {
		name        string
		alreadyDone bool
		reattach    bool
	}{
		{name: "running"},
		{name: "completed", alreadyDone: true},
		{name: "completed_then_reattached", alreadyDone: true, reattach: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, tr, r, evs := r10bAwaiting(t, "h-fallback-order-"+tc.name)
			pid := grokSteerFallbackPrefix + "late"
			tr.PushStdoutLine(r8Chunk(pid, "fallback answer"))
			if tc.alreadyDone {
				tr.PushStdoutLine(r11FallbackDone(pid))
			}
			if tc.reattach {
				var state runtime.RunnerState
				lastSeq := tr.LastSeq()
				evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
					cp, ok := ev.(runtime.CheckpointEvent)
					if ok && cp.State.LastSeq == lastSeq {
						state = cp.State
						return true
					}
					return false
				})...)
				if err := tr.Detach(); err != nil {
					t.Fatal(err)
				}
				for range r.Events() {
				}
				tr = tr.ResumeFrom(lastSeq)
				t.Cleanup(func() { _ = tr.Detach() })
				var err error
				r, err = NewGrokAdapter().Attach(ctx, runtimetest.NewFakeHost(t), tr, state)
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.alreadyDone {
				evs = append(evs, r11Mark(tr, ctx, t, r, "fallback ended")...)
				if _, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c-next"}); !errors.Is(err, runtime.ErrTurnBusy) {
					t.Fatalf("Send while the steer awaits its queue text: got %v, want ErrTurnBusy", err)
				}
			}
			tr.PushStdoutLine(r8Q(pid, "also this"))
			tr.PushStdoutLine(r8Q(pid, "also this")) // repeated snapshot
			if !tc.alreadyDone {
				tr.PushStdoutLine(r11FallbackDone(pid))
			}
			tr.PushExit(1, "agent exited")
			evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.SessionClosedEvent)
				return ok
			})...)
			if hb, _ := r9Steers(evs, "c-steer"); len(hb) != 0 {
				t.Fatalf("Grok ran the fallback, but the steer would be sent again: %+v", hb)
			}
			var turnID string
			var starts, ends, taken, idle int
			for _, ev := range evs {
				switch e := ev.(type) {
				case runtime.TurnStartedEvent:
					if e.NativeAnchor == pid {
						turnID = e.TurnID
						starts++
					}
				case runtime.TurnEndedEvent:
					if turnID != "" && e.TurnID == turnID {
						ends++
					}
				case runtime.MessageEvent:
					if !tc.alreadyDone && e.TurnID == turnID && e.Interjection && e.ClientMsgID == "c-steer" && e.Text == "also this" {
						taken++
					}
				case runtime.QueueEvent:
					if tc.alreadyDone && e.State == runtime.QueueCompleted && e.ClientMsgID == "c-steer" {
						taken++
					}
				case runtime.SessionMetaEvent:
					if e.Idle != nil && *e.Idle {
						idle++
					}
				}
			}
			if starts != 1 || ends != 1 || taken != 1 {
				rev2Dump(t, evs)
				t.Fatalf("fallback: %d starts, %d ends, %d steer outcomes; want one each", starts, ends, taken)
			}
			if tc.alreadyDone && idle != 1 {
				t.Fatalf("idle hints after a delayed steer match: got %d, want 1", idle)
			}
		})
	}
}

func TestGrokLateFallbackIgnoresSteerSentAfterOutput(t *testing.T) {
	ctx, tr, r, evs := r10bAwaiting(t, "h-fallback-older-than-steer")
	pid := grokSteerFallbackPrefix + "late"
	tr.PushStdoutLine(r8Chunk(pid, "fallback answer"))
	evs = append(evs, r11Mark(tr, ctx, t, r, "fallback started")...)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "new steer", When: runtime.WhenSteer, ClientMsgID: "c-new"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(r8Q(pid, "new steer")) // this steer was written after the fallback started
	tr.PushStdoutLine(r8Q(pid, "also this"))
	tr.PushStdoutLine(r11FallbackDone(pid))
	tr.PushExit(1, "agent exited")
	evs = append(evs, runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.SessionClosedEvent)
		return ok
	})...)
	r9WantHandback(t, evs, "c-new", "new steer", runtime.QueueDiscarded)
	r9WantTaken(t, evs, "c-steer", "also this")
}
