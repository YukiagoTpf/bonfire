package runtimeenv_test

// Tests for the review 12 fixes.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// j12overflowRig rewinds a two-turn Codex session whose reload reads with
// read, and pushes past the reload's backlog bound once reading is closed.
func j12overflowRig(t *testing.T, read func(ctx context.Context, cursor string) (*runtime.HistoryBatch, error)) *v4Rig {
	t.Helper()
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryCtxFn = func(ctx context.Context, historyID, cursor string) (*runtime.HistoryBatch, error) {
			return read(ctx, cursor)
		}
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.up.waitFor(t, "2 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 2 })
	return r
}

func j12flood(r *v4Rig, n int) {
	r.turnStart("t5", "", "q5")
	for i := range n {
		pushWire(r.h.tr, wireMsg{Type: "text_delta", TurnID: "t5", Delta: fmt.Sprintf("d%d ", i)})
	}
}

// Ended for its backlog after a first page: the page read is shown, with
// the notice that it may not be all.
func TestJ12FixOverflowShowsThePagesRead(t *testing.T) {
	defer runtimeenv.SetReloadBacklogForTest(50)()
	var rewound atomic.Bool
	second := make(chan struct{}, 1)
	r := j12overflowRig(t, func(ctx context.Context, cursor string) (*runtime.HistoryBatch, error) {
		switch {
		case !rewound.Load():
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "c0"}, nil
		case cursor == "":
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "c1", Events: historyTurn("t1", "t1", "q1", "a1")}, nil
		default:
			second <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
	})
	sid := r.ref.GetSessionId()
	rewound.Store(true)
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	<-second
	j12flood(r, 120)
	r.waitNotice(runtimeenv.UserTextsForTest()["history_reload_partial"])
	r.up.waitFor(t, "the page read", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, true), []string{"q1"})
	})
}

// The read again after an interrupt ended for its backlog: that is a read
// cut short, not an interrupted one.
func TestJ12FixRetryOverflowIsPartial(t *testing.T) {
	defer runtimeenv.SetReloadBacklogForTest(50)()
	var rewound atomic.Bool
	var reads atomic.Int32
	reading := make(chan struct{}, 2)
	r := j12overflowRig(t, func(ctx context.Context, cursor string) (*runtime.HistoryBatch, error) {
		if !rewound.Load() {
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "c0"}, nil
		}
		reads.Add(1)
		reading <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	rewound.Store(true)
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	<-reading
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.ref}}}); err != nil {
		t.Fatal(err)
	}
	<-reading // the read again
	j12flood(r, 120)
	texts := runtimeenv.UserTextsForTest()
	r.waitNotice(texts["history_reload_partial"])
	for _, n := range r.notices() {
		if strings.Contains(n, texts["history_reload_interrupted"]) {
			t.Fatalf("notice %q", n)
		}
	}
}

// A steer handed back and queued again, then run by the agent as a turn
// of its own (its TurnStarted carries the ClientMsgID): it leaves the
// queue and the user is told it will not go again.
func TestJ12FixLateTurnOfItsOwnTakesTheQueuedSteer(t *testing.T) {
	r := newV4Rig(t, runtime.KindAgy, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("steer ss", "steer", "ss"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ss", State: string(runtime.QueueDiscarded), Text: "steer ss"})
	r.waitQueued("steer ss")
	r.turnStart("t1", "ss", "steer ss")
	r.waitNotice(runtimeenv.UserTextsForTest()["queue_steer_taken_late"])
	if q := r.queueFile(); len(q) != 0 {
		t.Fatalf("queue file: %v", q)
	}
}

// A cancelled queue item without a ClientMsgID (Pi's settle clear of an
// extension's item) is not the user's: no "steer cancelled" notice.
func TestJ12FixCancelledExtensionItemNoNotice(t *testing.T) {
	r := newV4Rig(t, runtime.KindPi, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	pushWire(r.h.tr, wireMsg{Type: "queue", State: string(runtime.QueueQueued), Text: "extension words"})
	pushWire(r.h.tr, wireMsg{Type: "queue", State: string(runtime.QueueCancelled), Text: "extension words"})
	// A steer of the user's, cancelled after it: its notice comes, so the
	// extension's had its turn by then.
	if _, err := r.send("my words", "steer", "sm"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "sm", State: string(runtime.QueueCancelled), Text: "my words"})
	r.waitUntil("the user's notice", func() bool {
		for _, n := range r.notices() {
			if strings.Contains(n, "my words") {
				return true
			}
		}
		return false
	})
	for _, n := range r.notices() {
		if strings.Contains(n, "extension words") {
			t.Fatalf("notice for an extension's item: %q", n)
		}
	}
}

// The same for a send-now while idle: its turn starts and ends before the
// send returns, and the session ends DONE, not WORKING.
func TestJ12FixSendNowWorkingAfterItsTurnEnded(t *testing.T) {
	var calls atomic.Int32
	var r *v4Rig
	r = newV4Rig(t, runtime.KindPi, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID != "qa" {
				return nil, nil, false
			}
			if calls.Add(1) == 1 {
				return nil, errors.New("boom"), true // the drain's: the head fails
			}
			r.turnStart("t1", "qa", "A")
			r.turnEnd("t1")
			time.Sleep(400 * time.Millisecond) // the event loop wins the race
			return &runtime.SendResult{}, nil, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("the head failed", func() bool {
		q := r.queueFile()
		return len(q) == 1 && q[0]["state"] == "failed"
	})
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qa"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if _, st, sts := hubView(r.up.snapshot(), r.ref.GetSessionId()); st != pb.HostStatus_HOST_STATUS_DONE {
		t.Fatalf("final status %v (%v)", st, sts)
	}
}
