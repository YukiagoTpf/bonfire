package runtimeenv_test

// Round-8 review repros (runtimeenv r7 follow-up, 91407e5). Each fails on
// 91407e5 unless noted.

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The drain's Send fails with ErrSessionClosed because the holder's
// transport is going away (the head stays queued, "its session's end
// decides the queue"). The holder survives and the reconnect succeeds; the
// TurnEnded that kicked the drain was checkpointed and acked before, so
// the replay does not bring it again. Nothing kicks the drain after the
// reconnect: the head never goes and the session is reported WORKING
// (IDLE + pending queue) forever.
func TestR8ReconnectAfterAckedTurnEndLeavesQueueStuck(t *testing.T) {
	var once sync.Once
	var r *v4Rig
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID != "qa" {
				return nil, nil, false
			}
			first := false
			once.Do(func() { first = true })
			if !first {
				return nil, nil, false
			}
			// The transport drops while the drain writes.
			_ = r.holders.detachLive(r.h.holderID)
			return nil, runtime.ErrSessionClosed, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("first drain attempt", func() bool {
		r.ad.mu.Lock()
		defer r.ad.mu.Unlock()
		return r.ad.sendAttempts > 0
	})
	// Reconnected: the session reports again (IDLE held as WORKING by the
	// queue). Give it the reconnect backoff and more.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.sendsOf("qa")) > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, st, _ := hubView(r.up.snapshot(), r.ref.GetSessionId())
	t.Fatalf("after the reconnect the queued message never went (queue %v, reported %v)", r.queueFile(), st)
}

// The last queued message is drained: Send succeeds, the drain dequeues
// and now reports at once (for Handled). Until the agent's TurnStarted
// comes, the session's own status is still DONE from the turn before, so
// the hub sees WORKING -> DONE -> WORKING between two turns it was told
// were one queue (the hub clears its queue and marks the turn unread).
func TestR8DrainReportsDoneBeforeTheQueuedTurnStarts(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	time.Sleep(200 * time.Millisecond) // the agent has not echoed the turn yet
	_, st, statuses := hubView(r.up.snapshot(), r.ref.GetSessionId())
	if st != pb.HostStatus_HOST_STATUS_WORKING {
		t.Fatalf("between the drained Send and its TurnStarted the hub was told %v (statuses %v)", st, statuses)
	}
}

// The drain sends the first message of a session with a pending system
// prompt (team guide, agent without AppendSystemPrompt): the agent's turn
// prompt is guide + "---" + text. The restart fallback (turns_at_send,
// for a TurnStarted without ClientMsgID) compares the head's own text
// with the turn's prompt and misses it, so the message is sent again.
// Here the pending prompt is simulated by recording the turn's prompt as
// the joined text; the head is "sending" at the restart.
func TestR8TurnsAtSendMissesAJoinedPendingPrompt(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	// Record the agent taking the joined prompt, with no ClientMsgID,
	// before simulating a crash with the queue head still marked sending.
	const joinedPrompt = "GUIDE\n\n---\n\nA"
	r.turnEnd("t0")
	r.turnStart("t1", "", joinedPrompt)
	r.turnEnd("t1")
	sid := r.ref.GetSessionId()
	r.up.waitFor(t, "joined turn ended", func(evs []*pb.Envelope) bool {
		joined := false
		for _, ev := range evs {
			report := ev.GetItemsReport()
			if report.GetSessionId() != sid {
				continue
			}
			for _, item := range report.GetItems() {
				joined = joined || item.GetRole() == pb.Role_ROLE_USER && item.GetText() == joinedPrompt
				if joined && item.GetTurnEnd() {
					return true
				}
			}
		}
		return false
	})
	r.env.Shutdown(r.ctx)
	r.ad.mu.Lock()
	r.ad.sendFn = nil
	r.ad.mu.Unlock()
	r.setHeadSending(1)
	r.startEnv()
	r.waitUntil("reconciled queue removed from disk", func() bool { return len(r.queueFile()) == 0 })
	if n := len(r.sendsOf("qa")); n != 0 {
		t.Fatalf("a message the agent took before the restart was sent again (%d)", n)
	}
}

// Two steers handed back wait at the head [S1, S2, A]. "Send now" on S1
// is refused again (a slash command, or the agent still cannot take it):
// keepAtHead puts it "behind the steers waiting", counting S2 but not S1
// itself, so S1 moves behind S2 and the user's order flips: [S2, S1, A].
// Send-all hits the same: S1 refused first, then the loop stops with S2
// in front.
func TestR8RefusedSendNowOfTheHeadSteerKeepsItsPlace(t *testing.T) {
	var refuse sync.Map
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if _, ok := refuse.Load(in.ClientMsgID); ok && in.When == runtime.WhenSteer {
				return nil, runtime.ErrTurnBusy, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	for _, id := range []string{"1", "2"} {
		if _, err := r.send("S"+id, "steer", "qs"+id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs" + id, State: string(runtime.QueueDiscarded), Text: "S" + id})
	}
	r.waitQueued("S1", "S2", "A")
	refuse.Store("qs1", true)
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qs1"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	var got []string
	for _, e := range r.queueFile() {
		got = append(got, e["client_msg_id"].(string))
	}
	if !slices.Equal(got, []string{"qs1", "qs2", "qa"}) {
		t.Fatalf("queue order after a refused send-now of the head steer: %v", got)
	}
}

// Send now as a steer: the agent hands it back right as Send returns. The
// in-flight mark is cleared under one lock and the entry dequeued under the
// next; a hand-back handled in between is neither noted in flight nor
// queued (enqueue finds the entry still there), and then the entry is
// dequeued: the words are lost. The gap is microseconds; this test only
// fails reliably with a delay injected there (container run), and passes
// on the unchanged tree almost always.
func TestR8HandBackInTheSteerSettleGap(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer && in.ClientMsgID == "qa" {
				pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueDiscarded), Text: "A"})
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qa"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if q := r.queueFile(); len(q) != 1 || q[0]["client_msg_id"] != "qa" {
		t.Fatalf("a steer handed back as its Send returned is in no queue: %v", q)
	}
}

// keep imports used if a test above is trimmed
var _ = errors.New
var _ = strings.TrimSpace
