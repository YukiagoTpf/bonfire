package runtimeenv_test

// Tests for mutants that survived review round 7 (contract v4 queue).

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Withdrawing by text: the hub shows a queued message cut to 500
// characters, so the cut text names it; among entries with the same text
// the hub's index picks one.
func TestV4WithdrawByTextAsTheHubShowsIt(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	long := strings.Repeat("长", 600)
	r.mustQueue(long, "ql")
	r.mustQueue("same", "qa")
	r.mustQueue("same", "qb")
	res, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Text: string([]rune(long)[:500])})
	if err != nil || res.GetText() != long {
		t.Fatalf("withdraw by the hub's cut text: %v %v", res, err)
	}
	// The hub lists [same, same] now; the second one.
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Text: "same", Index: 1}); err != nil {
		t.Fatal(err)
	}
	if q := r.queueFile(); len(q) != 1 || q[0]["client_msg_id"] != "qa" {
		t.Fatalf("queue: %v", q)
	}
}

// A message sent while the agent is idle waits behind what is queued (a
// failed head waiting for the user): it never jumps the queue.
func TestV4NewMessageWaitsBehindTheQueue(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" {
				return nil, errors.New("boom"), true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("A failed", func() bool {
		q := r.queueFile()
		return len(q) == 1 && q[0]["state"] == "failed"
	})
	r.mustQueue("B", "qb")
	time.Sleep(150 * time.Millisecond)
	if n := len(r.sendsOf("qb")); n != 0 {
		t.Fatal("B went ahead of the queued A")
	}
	if q := r.queueFile(); len(q) != 2 || q[1]["client_msg_id"] != "qb" {
		t.Fatalf("queue: %v", q)
	}
}

// A planned restart waits for a queued message even with no turn running
// and no card open (the agent keeps refusing it as busy).
func TestV4WaitIdleForRestartQueueOnly(t *testing.T) {
	defer runtimeenv.SetIdleWaitPollForTest(10 * time.Millisecond)()
	var refused atomic.Int32
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			refused.Add(1)
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("drain refused", func() bool { return refused.Load() >= 1 })
	start := time.Now()
	if r.env.WaitIdleForRestart(r.ctx, 300*time.Millisecond) {
		t.Fatal("idle with a message queued")
	}
	if w := time.Since(start); w < 250*time.Millisecond {
		t.Fatalf("waited only %v", w)
	}
}

// After a restart with the head left "sending" and the holder alive, the
// drain waits for the holder's replay (queueVerifyGrace) even when a
// replayed turn end kicks it: the replay may yet show the head taken.
func TestV4QueueVerifyHoldsTheDrainDuringTheReplay(t *testing.T) {
	defer runtimeenv.SetQueueVerifyGraceForTest(time.Second)()
	var refused atomic.Int32
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			refused.Add(1)
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("drain refused", func() bool { return refused.Load() >= 1 })
	r.env.Shutdown(r.ctx)
	r.ad.mu.Lock()
	r.ad.sendFn = nil
	r.ad.mu.Unlock()
	r.setHeadState("sending")
	// The agent ran a turn of its own meanwhile; its end is replayed.
	pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "w1", Trigger: string(runtime.TriggerBackgroundWake), Prompt: "wake"})
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "w1", Status: "completed"})
	start := time.Now()
	r.startEnv()
	r.up.waitFor(t, "replayed wake turn", func(evs []*pb.Envelope) bool {
		return slices.Contains(prompts(evs, r.ref.GetSessionId(), false), "wake")
	})
	time.Sleep(300 * time.Millisecond)
	if n := len(r.sendsOf("qa")); n != 0 && time.Since(start) < 900*time.Millisecond {
		t.Fatal("the head was sent again before the replay could show it taken")
	}
	r.waitUntil("A sent after the grace", func() bool { return len(r.sendsOf("qa")) == 1 })
}

// Turns the daemon ran after the last read of the transcript make that
// position stale: a later wake after an unclean stop does not catch up
// from it (it would report the daemon's own turns again as history).
func TestV4StaleTranscriptCursorIsNotCaughtUp(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	old := historyTurn("h:u1", "u1", "old question", "old answer")
	ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
		b := &runtime.HistoryBatch{HistoryID: "hist", Cursor: "c1"}
		if cursor == "" {
			b.Events = old
		}
		return b, nil
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env.Start(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:imp-9"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	up.waitFor(t, "imported history", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, ref.GetSessionId(), false), []string{"old question"})
	})
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "live1", Prompt: "live question"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "live1", Status: "completed"})
	up.waitFor(t, "live turn done", func(evs []*pb.Envelope) bool {
		_, st, _ := hubView(evs, ref.GetSessionId())
		return st == pb.HostStatus_HOST_STATUS_DONE
	})
	// An unclean stop (no idle release, so no fresh read), and the holder
	// is gone by the next start: the session comes back asleep.
	env.Shutdown(ctx)
	_ = holders.Cleanup(ctx, h.holderID)
	ad.mu.Lock()
	ad.historyReads = nil
	ad.mu.Unlock()
	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	up2 := newRecordingUplink()
	_ = env2.Attach(ctx, up2, nil)
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "back"}}}); err != nil {
		t.Fatal(err)
	}
	ad.mu.Lock()
	reads := slices.Clone(ad.historyReads)
	ad.mu.Unlock()
	if slices.Contains(reads, "c1") {
		t.Fatalf("caught up from a stale position: reads %q", reads)
	}
}

// The holder dies mid-turn and is gone by the reconnect: the session goes
// to sleep from the dead holder's spool, with no TurnEnded. The queued
// message goes then (the session is woken for it), instead of the queue
// holding WORKING forever.
func TestV4QueueAfterHolderGoneOnReconnect(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.holders.mu.Lock()
	r.holders.connectErr = runtime.ErrNotFound
	r.holders.mu.Unlock()
	if err := r.holders.detachLive(r.h.holderID); err != nil {
		t.Fatal(err)
	}
	r.waitUntil("A sent after the holder was gone", func() bool { return len(r.sendsOf("qa")) == 1 })
}

// A replay of an earlier turn with the head's text, recorded again after
// the head was marked "sending", is not the head's turn: the head goes.
func TestV4QueueHeadNotTakenByAReplayedOlderTurn(t *testing.T) {
	defer runtimeenv.SetQueueVerifyGraceForTest(200 * time.Millisecond)()
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r.turnStart("t0", "", "A")
	r.turnEnd("t0")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	r.turnStart("t1", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.env.Shutdown(r.ctx)
	r.ad.mu.Lock()
	r.ad.sendFn = nil
	r.ad.mu.Unlock()
	r.setHeadSending(2)
	// The holder replays t0 (its checkpoint lagged), then t1 ends.
	r.turnStart("t0", "", "A")
	r.turnEnd("t0")
	r.turnEnd("t1")
	r.startEnv()
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
}

// The agent hands back the steers it held one event each, in their order:
// they go to the head of the queue together, in that order, ahead of what
// was queued for after the turn.
func TestV4HandBacksKeepTheirOrder(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	for _, id := range []string{"1", "2", "3"} {
		if _, err := r.send("S"+id, "steer", "qs"+id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"1", "2", "3"} {
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs" + id, State: string(runtime.QueueDiscarded), Text: "S" + id})
	}
	r.waitQueued("S1", "S2", "S3", "A")
	var got []string
	for _, e := range r.queueFile() {
		got = append(got, e["client_msg_id"].(string))
	}
	if !slices.Equal(got, []string{"qs1", "qs2", "qs3", "qa"}) {
		t.Fatalf("queue file order %v", got)
	}
	// They leave in that order too.
	r.turnEnd("t0")
	r.waitUntil("S1 sent first", func() bool { return len(r.sendsOf("qs1")) == 2 })
	if len(r.sendsOf("qs2")) != 1 || len(r.sendsOf("qa")) != 0 {
		t.Fatal("the head was not S1")
	}
}

// A steer handed back later, even after a restart, waits behind the ones
// already waiting at the head, not in front of them: the user said them
// in that order. The mark is in the queue file.
func TestV4LaterHandBackWaitsBehindEarlierOnes(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	for _, id := range []string{"1", "2"} {
		if _, err := r.send("S"+id, "steer", "qs"+id); err != nil {
			t.Fatal(err)
		}
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs1", State: string(runtime.QueueDiscarded), Text: "S1"})
	r.waitQueued("S1", "A")
	r.env.Shutdown(r.ctx)
	r.startEnv()
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs2", State: string(runtime.QueueDiscarded), Text: "S2"})
	r.waitUntil("S2 queued", func() bool { return len(r.queueFile()) == 3 })
	var got []string
	for _, e := range r.queueFile() {
		got = append(got, e["client_msg_id"].(string))
	}
	if !slices.Equal(got, []string{"qs1", "qs2", "qa"}) {
		t.Fatalf("queue file order %v", got)
	}
}

// A queued message sent now that the agent refuses as a steer waits with
// the steers: behind those already waiting at the head, ahead of a steer
// handed back after it.
func TestV4SentNowAndRefusedWaitsWithTheSteers(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer && in.ClientMsgID == "qb" {
				return nil, runtime.ErrTurnBusy, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.mustQueue("B", "qb")
	for _, id := range []string{"1", "2"} {
		if _, err := r.send("S"+id, "steer", "qs"+id); err != nil {
			t.Fatal(err)
		}
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs1", State: string(runtime.QueueDiscarded), Text: "S1"})
	r.waitQueued("S1", "A", "B")
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qb"}); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs2", State: string(runtime.QueueDiscarded), Text: "S2"})
	r.waitQueued("S1", "B", "S2", "A")
	var got []string
	for _, e := range r.queueFile() {
		got = append(got, e["client_msg_id"].(string))
	}
	if !slices.Equal(got, []string{"qs1", "qb", "qs2", "qa"}) {
		t.Fatalf("queue file order %v", got)
	}
}
