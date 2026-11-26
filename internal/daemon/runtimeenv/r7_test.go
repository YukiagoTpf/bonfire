package runtimeenv_test

// Round-7 review repros (contract v4 queue). Each fails on 953cb7f.

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Decision after the fixer's report: a steer the agent reports Cancelled
// was cancelled by the user (interrupt). It must not go back to the queue,
// or the drain sends it as a new turn right after the user stopped work.
func TestR7CancelledSteerIsNotRequeued(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("S", "steer", "qs"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueCancelled), Text: "S"})
	r.turnEnd("t0") // the interrupt's turn end
	time.Sleep(500 * time.Millisecond)
	if n := len(r.sendsOf("qs")); n != 1 {
		t.Fatalf("a steer the user cancelled was sent again (%d sends)", n)
	}
	if q := r.queueFile(); q != nil {
		t.Fatalf("a cancelled steer went back to the queue: %v", q)
	}
}

// A drained message the agent handles without a turn (Disposition
// Handled, e.g. a Pi extension command) empties the queue, but nothing
// reports the session again: the hub keeps WORKING forever.
func TestR7HandledDrainLeavesHubWorking(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" {
				return &runtime.SendResult{Disposition: runtime.DispositionHandled}, nil, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("/ext-cmd", "qa")
	r.turnEnd("t0")
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	r.waitUntil("queue file gone", func() bool { return r.queueFile() == nil })
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
}

// "Send now" for the whole queue while the agent works: the head is
// refused unwritten (a slash command) and goes back to the head, yet the
// loop goes on and steers the later entry into the running turn, so the
// user's messages run out of order.
func TestR7SendNowAllKeepsOrder(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer && strings.HasPrefix(in.Text, "/") {
				return nil, runtime.ErrTurnBusy, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("/compact", "qc")
	r.mustQueue("B", "qb")
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(r.sendsOf("qb")); n != 0 {
		t.Fatalf("B jumped ahead of /compact, which is still queued (%v)", r.queueFile())
	}
}

// Send now as a steer takes the entry out of the queue file before the
// adapter has it: a daemon that dies in between loses the message.
func TestR7SteerFromQueueSavedUntilTheAdapterHasIt(t *testing.T) {
	var mu sync.Mutex
	var during []map[string]any
	var r *v4Rig
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer && in.ClientMsgID == "qa" {
				mu.Lock()
				during = r.queueFile()
				mu.Unlock()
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
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(during, func(m map[string]any) bool { return m["client_msg_id"] == "qa" }) {
		t.Fatalf("queue file while the steer was being written: %v (the message is on no disk)", during)
	}
}

// The holder dies mid-turn with a message queued: the reconnect budget
// runs out and the session goes to sleep (IDLE), but no TurnEndedEvent
// ever comes, nothing kicks the drain, and the queue keeps the session
// reported WORKING: the message never goes and the phone shows work that
// is not happening.
func TestR7QueueAfterHolderDeathNeitherMovesNorStopsWorking(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := &deadHolderMgr{fakeHolderManager: newFakeHolderManager(), dead: map[string]bool{}}
	ad := newFakeAdapter(runtime.KindClaude)
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad},
		ReconnectBackoff: []time.Duration{20 * time.Millisecond, 40 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	r := &v4Rig{t: t, ctx: ctx, tmp: tmp, stateDir: filepath.Join(tmp, "runtime"), ad: ad, env: env, up: up,
		ref: &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}, h: holders.latest()}
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	time.Sleep(50 * time.Millisecond)

	holders.dmu.Lock()
	holders.dead[r.h.holderID] = true
	holders.dmu.Unlock()
	if err := holders.detachLive(r.h.holderID); err != nil {
		t.Fatal(err)
	}
	up.waitFor(t, "session asleep", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == r.ref.SessionId && ds.Sleeping {
					return true
				}
			}
		}
		return false
	})
	time.Sleep(500 * time.Millisecond)
	_, st, _ := hubView(up.snapshot(), r.ref.GetSessionId())
	if st == pb.HostStatus_HOST_STATUS_WORKING && len(r.sendsOf("qa")) == 0 {
		t.Fatalf("asleep with a queued message that never goes, reported %v", st)
	}
}

// The daemon stops (update, SIGTERM) while the drain is inside Send: the
// drain's ctx ends and Send returns the cancellation. That is taken as a
// send failure: the head is saved "failed" with a notice, and after the
// restart the whole queue waits for the user instead of going on (and a
// message the agent may have read is offered for "send now" again).
func TestR7ShutdownDuringDrainSendDoesNotFailTheHead(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID != "qa" {
				return nil, nil, false
			}
			once.Do(func() { close(entered) })
			time.Sleep(200 * time.Millisecond) // Shutdown starts meanwhile
			return nil, context.Canceled, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.mustQueue("B", "qb")
	r.turnEnd("t0")
	<-entered
	r.env.Shutdown(r.ctx)
	q := r.queueFile()
	if len(q) == 0 || q[0]["state"] == "failed" {
		t.Fatalf("queue after a shutdown during the drain's send: %v", q)
	}
}
