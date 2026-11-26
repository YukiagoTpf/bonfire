package codex

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Review round 5 reproductions. Each fails on 0076b3c.

// The user interrupts; turn/interrupt is written and Codex stops the turn,
// but its result comes after Interrupt's ctx ended. Interrupt puts the old
// interrupt mark back (the turn was still active when it gave up), so the
// unread steer is Discarded: RuntimeEnv hands it back and sends it again,
// although the user stopped the turn.
func TestR5InterruptCtxExpiryLosesCancel(t *testing.T) {
	release := make(chan struct{})
	r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/steer":
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		case "turn/interrupt":
			go func(id int) {
				<-release
				x.PushStdoutLine(`{"id":` + itoa(id) + `,"result":{}}`)
				x.PushStdoutLine(f3done("turn-1", "interrupted"))
			}(rpcIDOf(p))
		}
	})
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "a", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	ictx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := r.Interrupt(ictx); err == nil {
		t.Fatal("interrupt did not time out")
	}
	close(release)
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if got := v4queueStates(evs, "s1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCancelled}) {
		t.Fatalf("s1 states = %v, want [queued cancelled]: the user's interrupt took effect", got)
	}
}

// After Attach a stored steer has no text. When its turn ends unread it is
// Discarded with an empty Text, and RuntimeEnv's requeueUntakenSteer drops a
// hand-back with no text (TestRLRestoredSteerDiscardedWithoutTextIsLost):
// the steer's only outcome is lost.
func TestR5AttachedSteerDiscardedHasNoText(t *testing.T) {
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "keep me", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	collectFor(t, r, 30*time.Millisecond)
	r2, tr2 := f3attach(t, tr, r.State())
	tr2.PushStdoutLine(f3done("turn-1", "completed"))
	evs := drainUntil(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.MessageID == "s1" && q.State == runtime.QueueDiscarded {
			if q.Text == "" && len(q.Attachments) == 0 {
				t.Fatalf("handed back after Attach with no text: %+v", q)
			}
			return
		}
	}
	t.Fatalf("no Discarded for s1: %s", eventBrief(evs))
}
