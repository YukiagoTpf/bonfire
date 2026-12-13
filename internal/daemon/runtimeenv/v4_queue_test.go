package runtimeenv_test

// Contract v4 in RuntimeEnv: the local after_turn queue, late anchors,
// transcript import and catch-up, the idle gate before a restart, and
// Resolution.Cancel. Every test here fails with its fix taken out.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type v4Rig struct {
	t        *testing.T
	ctx      context.Context
	tmp      string
	stateDir string
	holders  *fakeHolderManager
	ad       *fakeAdapter
	env      *runtimeenv.Env
	up       *recordingUplink
	ref      *pb.SessionRef
	h        *fakeHolderEntry
	clock    *fakeClock
}

func newV4Rig(t *testing.T, kind runtime.Kind, mutate func(*fakeAdapter)) *v4Rig {
	t.Helper()
	return newV4RigClock(t, kind, nil, mutate)
}

func newV4RigClock(t *testing.T, kind runtime.Kind, clock *fakeClock, mutate func(*fakeAdapter)) *v4Rig {
	t.Helper()
	tmp := t.TempDir()
	r := &v4Rig{t: t, ctx: context.Background(), tmp: tmp, stateDir: filepath.Join(tmp, "runtime"),
		holders: newFakeHolderManager(), ad: newFakeAdapter(kind), clock: clock}
	r.ad.busyUntilTurnStarts = true
	if mutate != nil {
		mutate(r.ad)
	}
	r.startEnv()
	launcher := string(kind)
	rep, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: launcher}}})
	if err != nil {
		t.Fatal(err)
	}
	r.ref = &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	r.h = r.holders.latest()
	return r
}

// v4PersistEvery, when set, is the rig's checkpoint save interval: an
// hour leaves only the urgent saves (urgentPersist).
var v4PersistEvery time.Duration

func (r *v4Rig) startEnv() {
	r.t.Helper()
	cfg := runtimeenv.Config{HomeDir: r.tmp, StateDir: r.stateDir, Holders: r.holders, Adapters: []runtime.Adapter{r.ad}}
	if r.clock != nil {
		cfg.Now = r.clock.Now
	}
	cfg.PersistInterval = v4PersistEvery
	env, err := runtimeenv.New(cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := env.Start(r.ctx); err != nil {
		r.t.Fatal(err)
	}
	r.env = env
	r.up = newRecordingUplink()
	_ = env.Attach(r.ctx, r.up, nil)
	r.t.Cleanup(func() { env.Shutdown(context.Background()) })
}

// restart stops the daemon and starts a new one on the same state.
func (r *v4Rig) restart() {
	r.t.Helper()
	r.env.Shutdown(r.ctx)
	r.startEnv()
}

func (r *v4Rig) send(text, delivery, id string) (*pb.SendResult, error) {
	rep, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: r.ref, Text: text, Delivery: delivery, ClientMsgId: id,
	}}})
	return rep.GetSendResult(), err
}

func (r *v4Rig) mustQueue(text, id string) {
	r.t.Helper()
	res, err := r.send(text, "", id)
	if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
		r.t.Fatalf("send %q: %v %v", text, res, err)
	}
}

func (r *v4Rig) queueAction(m *pb.QueueAction) (*pb.QueueActionResult, error) {
	m.Session = r.ref
	rep, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_QueueAction{QueueAction: m}})
	return rep.GetQueueActionResult(), err
}

func (r *v4Rig) turnStart(id, clientMsgID, prompt string) {
	pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: id, ClientMsgID: clientMsgID, Prompt: prompt})
}

func (r *v4Rig) turnEnd(id string) {
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: id, Status: "completed"})
}

// sendsOf lists the inputs the adapter accepted for one client message.
func (r *v4Rig) sendsOf(id string) []runtime.TurnInput {
	r.ad.mu.Lock()
	defer r.ad.mu.Unlock()
	var out []runtime.TurnInput
	for _, in := range r.ad.sendInputs {
		if in.ClientMsgID == id {
			out = append(out, in)
		}
	}
	return out
}

func (r *v4Rig) sentIDs() []string {
	r.ad.mu.Lock()
	defer r.ad.mu.Unlock()
	var out []string
	for _, in := range r.ad.sendInputs {
		out = append(out, in.ClientMsgID)
	}
	return out
}

func (r *v4Rig) waitUntil(desc string, cond func() bool) {
	r.t.Helper()
	r.waitUntilFor(desc, 5*time.Second, cond)
}

// waitUntilFor is waitUntil with its own bound.
func (r *v4Rig) waitUntilFor(desc string, d time.Duration, cond func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hubView replays what the hub keeps for the session (docs/protocol.md
// §6.5): SessionSummary.queued from queue markers, cleared when the session
// turns idle or done, and the last reported status.
func hubView(evs []*pb.Envelope, sid string) (queued []string, status pb.HostStatus, statuses []pb.HostStatus) {
	for _, ev := range evs {
		if rep := ev.GetItemsReport(); rep != nil && rep.GetSessionId() == sid {
			if rep.GetRewritten() {
				queued = nil
			}
			for _, it := range rep.GetItems() {
				if it.GetKind() != pb.ItemKind_ITEM_KIND_MARKER {
					continue
				}
				switch it.GetNoticeKind() {
				case "queue_add":
					queued = append(queued, it.GetText())
				case "queue_take":
					if i := slices.Index(queued, it.GetText()); i >= 0 {
						queued = slices.Delete(queued, i, i+1)
					}
				}
			}
		}
		if rep := ev.GetSessionsReport(); rep != nil {
			for _, ds := range rep.GetSessions() {
				if ds.GetSessionId() != sid {
					continue
				}
				st := ds.GetHostStatus()
				if st != status && (st == pb.HostStatus_HOST_STATUS_IDLE || st == pb.HostStatus_HOST_STATUS_DONE) {
					queued = nil
				}
				status = st
				statuses = append(statuses, st)
			}
		}
	}
	return queued, status, statuses
}

func (r *v4Rig) waitQueued(want ...string) {
	r.t.Helper()
	r.up.waitFor(r.t, "hub queue "+strings.Join(want, ","), func(evs []*pb.Envelope) bool {
		q, _, _ := hubView(evs, r.ref.GetSessionId())
		return slices.Equal(q, want) || (len(want) == 0 && len(q) == 0)
	})
}

func (r *v4Rig) waitStatus(want pb.HostStatus) {
	r.t.Helper()
	r.up.waitFor(r.t, "status "+want.String(), func(evs []*pb.Envelope) bool {
		_, st, _ := hubView(evs, r.ref.GetSessionId())
		return st == want
	})
}

func (r *v4Rig) notices() []string {
	var out []string
	for _, ev := range r.up.snapshot() {
		for _, it := range ev.GetItemsReport().GetItems() {
			if it.GetKind() == pb.ItemKind_ITEM_KIND_NOTICE {
				out = append(out, it.GetText())
			}
		}
	}
	return out
}

func (r *v4Rig) waitNotice(want string) {
	r.t.Helper()
	r.waitUntil("notice "+want, func() bool { return slices.Contains(r.notices(), want) })
}

func (r *v4Rig) queueFile() []map[string]any {
	r.t.Helper()
	m, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.queue"))
	if len(m) == 0 {
		return nil
	}
	b, err := os.ReadFile(m[0])
	if errors.Is(err, fs.ErrNotExist) {
		return nil // removed since the glob
	}
	if err != nil {
		r.t.Error(err) // may run off the test goroutine
		return nil
	}
	var qf struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(b, &qf); err != nil {
		r.t.Error(err)
		return nil
	}
	return qf.Entries
}

func (r *v4Rig) setHeadState(state string) {
	r.t.Helper()
	m, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.queue"))
	if len(m) != 1 {
		r.t.Fatalf("queue files: %v", m)
	}
	b, _ := os.ReadFile(m[0])
	var qf map[string]any
	_ = json.Unmarshal(b, &qf)
	qf["entries"].([]any)[0].(map[string]any)["state"] = state
	b, _ = json.Marshal(qf)
	if err := os.WriteFile(m[0], b, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// Queued messages leave in order, one per turn end, and an old App sees
// them as before: in SessionSummary.queued, with the session WORKING until
// the last one went.
func TestV4QueueOrderAndOldAppView(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	sid := r.ref.GetSessionId()
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	for _, m := range [][2]string{{"A", "qa"}, {"B", "qb"}, {"C", "qc"}} {
		r.mustQueue(m[0], m[1])
	}
	r.waitQueued("A", "B", "C")
	if got := r.sentIDs(); len(got) != 0 {
		t.Fatalf("queued messages reached the adapter while it worked: %v", got)
	}
	if es := r.queueFile(); len(es) != 3 || es[0]["text"] != "A" || es[2]["client_msg_id"] != "qc" {
		t.Fatalf("queue file %v", es)
	}

	r.turnEnd("t0")
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	if in := r.sendsOf("qa")[0]; in.EffectiveWhen() != runtime.WhenNowIfIdle || in.Text != "A" {
		t.Fatalf("drain send %+v", in)
	}
	r.waitQueued("B", "C")
	r.turnStart("t1", "qa", "A")
	r.turnEnd("t1")
	r.waitUntil("B sent", func() bool { return len(r.sendsOf("qb")) == 1 })
	r.turnStart("t2", "qb", "B")
	r.turnEnd("t2")
	r.waitUntil("C sent", func() bool { return len(r.sendsOf("qc")) == 1 })
	r.turnStart("t3", "qc", "C")
	r.turnEnd("t3")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	if got := r.sentIDs(); !slices.Equal(got, []string{"qa", "qb", "qc"}) {
		t.Fatalf("sent %v", got)
	}
	_, _, statuses := hubView(r.up.snapshot(), sid)
	// WORKING from t0 to the end: the hub never saw the session stop while
	// the queue still had messages.
	first := slices.Index(statuses, pb.HostStatus_HOST_STATUS_WORKING)
	if first < 0 || slices.Contains(statuses[first:len(statuses)-1], pb.HostStatus_HOST_STATUS_DONE) {
		t.Fatalf("statuses %v", statuses)
	}
	if r.queueFile() != nil {
		t.Fatal("the queue file outlived the queue")
	}
}

// A drain refused with ErrTurnBusy (the agent opened a turn of its own)
// is not a failure: the head stays and goes after that turn ends.
func TestV4QueueWaitsForTheAgentsOwnTurn(t *testing.T) {
	// The agent is busy with work of its own from the turn end until its
	// wake turn ends: every drain Send meanwhile gets ErrTurnBusy.
	var attempts atomic.Int32
	var agentBusy atomic.Bool
	agentBusy.Store(true)
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.EffectiveWhen() == runtime.WhenNowIfIdle && agentBusy.Load() {
				attempts.Add(1)
				return nil, runtime.ErrTurnBusy, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("first drain refused", func() bool { return attempts.Load() >= 1 })
	time.Sleep(100 * time.Millisecond)
	if len(r.sendsOf("qa")) != 0 {
		t.Fatal("a refused head counted as sent")
	}
	r.waitQueued("A")
	if es := r.queueFile(); len(es) != 1 || es[0]["state"] != "queued" {
		t.Fatalf("head after ErrTurnBusy: %v", es)
	}

	// The agent's own wake turn: nothing is sent while it runs.
	pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "w1", Trigger: string(runtime.TriggerBackgroundWake), Prompt: "wake"})
	r.up.waitFor(t, "wake turn", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.GetTurnStart() && it.GetText() == "wake" {
					return true
				}
			}
		}
		return false
	})
	before := attempts.Load()
	time.Sleep(150 * time.Millisecond)
	if attempts.Load() != before {
		t.Fatal("the drain tried to send while the agent ran its own turn")
	}
	agentBusy.Store(false)
	r.turnEnd("w1")
	r.waitUntil("A sent after the wake turn", func() bool { return len(r.sendsOf("qa")) == 1 })
	for _, n := range r.notices() {
		if strings.Contains(n, "没发出去") {
			t.Fatalf("busy agent reported as a failure: %q", n)
		}
	}
}

// Any other drain failure stops the queue and tells the user; the rest
// waits. Withdrawing the failed head lets the next one go.
func TestV4QueueFailedHeadStopsAndWithdrawFromOldApp(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" && fail.Load() {
				return nil, errors.New("pi: broken pipe"), true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.mustQueue("B", "qb")
	r.turnEnd("t0")
	r.waitNotice("排队的消息没发出去：操作失败，请稍后重试。可以撤回，或点立即发送重试；后面排队的消息会等你处理完再发")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	// The hub cleared its queue when the session turned done; it was told
	// the queue again.
	r.waitQueued("A", "B")
	time.Sleep(100 * time.Millisecond)
	if len(r.sendsOf("qb")) != 0 {
		t.Fatal("an entry behind a failed head was sent")
	}
	if es := r.queueFile(); es[0]["state"] != "failed" {
		t.Fatalf("head %v", es[0])
	}
	// An old App withdraws by index and text.
	res, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Index: 0, Text: "A"})
	if err != nil || res.GetText() != "A" {
		t.Fatalf("withdraw: %v %v", res, err)
	}
	r.waitUntil("B sent", func() bool { return len(r.sendsOf("qb")) == 1 })
}

// A head the daemon was sending when it stopped is neither lost nor sent
// twice.
func TestV4QueueHeadSendingAtCrash(t *testing.T) {
	defer runtimeenv.SetQueueVerifyGraceForTest(200 * time.Millisecond)()
	setup := func(t *testing.T) *v4Rig {
		var refused atomic.Int32
		r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
			ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
				refused.Add(1)
				return nil, runtime.ErrTurnBusy, true // the queue cannot drain before the crash
			}
		})
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		r.mustQueue("A", "qa")
		r.turnEnd("t0")
		// The turn end was handled (the drain tried once) before the crash.
		r.waitUntil("drain refused", func() bool { return refused.Load() >= 1 })
		r.env.Shutdown(r.ctx)
		r.ad.mu.Lock()
		r.ad.sendFn = nil
		r.ad.mu.Unlock()
		r.setHeadState("sending")
		return r
	}

	t.Run("turn_already_recorded", func(t *testing.T) {
		r := setup(t)
		tl, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.turns.jsonl"))
		f, _ := os.OpenFile(tl[0], os.O_APPEND|os.O_WRONLY, 0o600)
		_, _ = f.WriteString(`{"op":"add","turn":{"turn_id":"t1","prompt":"A","client_msg_id":"qa"}}` + "\n")
		_ = f.Close()
		r.startEnv()
		r.waitUntil("queue emptied", func() bool { return r.queueFile() == nil })
		time.Sleep(400 * time.Millisecond)
		if n := len(r.sendsOf("qa")); n != 0 {
			t.Fatalf("a message the agent took was sent again (%d)", n)
		}
	})

	t.Run("holder_replays_the_turn", func(t *testing.T) {
		r := setup(t)
		// The agent took it; the daemon died before reading the frame. The
		// replayed turn takes it out of the queue at once, not after the grace.
		defer runtimeenv.SetQueueVerifyGraceForTest(30 * time.Second)()
		r.turnStart("t1", "qa", "A")
		r.startEnv()
		r.waitUntil("queue emptied", func() bool { return r.queueFile() == nil })
		time.Sleep(400 * time.Millisecond)
		if n := len(r.sendsOf("qa")); n != 0 {
			t.Fatalf("a message the replay showed taken was sent again (%d)", n)
		}
	})

	t.Run("not_taken_live_holder", func(t *testing.T) {
		r := setup(t)
		r.startEnv()
		r.waitUntil("A sent again", func() bool { return len(r.sendsOf("qa")) == 1 })
		time.Sleep(300 * time.Millisecond)
		if n := len(r.sendsOf("qa")); n != 1 {
			t.Fatalf("sent %d times", n)
		}
	})

	t.Run("not_taken_holder_gone", func(t *testing.T) {
		r := setup(t)
		_ = r.holders.Cleanup(r.ctx, r.h.holderID) // the machine rebooted
		r.startEnv()
		r.waitUntil("A sent again", func() bool { return len(r.sendsOf("qa")) == 1 })
	})
}

// A steer the agent did not take goes back to the head of the queue.
func TestV4SteerNotTakenGoesBackToTheQueue(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		if _, err := r.send("S", "steer", "qs"); err != nil {
			t.Fatal(err)
		}
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueRefused), Text: "S"})
		r.waitQueued("S")
		r.waitNotice("agent 没有收下这条插话，已排到下一轮开头")
	})
	// Cancelled is the user's doing (an interrupt, a clear): not sent again.
	t.Run("cancelled", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		if _, err := r.send("S", "steer", "qs"); err != nil {
			t.Fatal(err)
		}
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueCancelled), Text: "S"})
		r.waitNotice("插话已取消，没有发出：「S」")
		r.turnEnd("t0")
		r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
		time.Sleep(100 * time.Millisecond)
		if n := len(r.sendsOf("qs")); n != 1 {
			t.Fatalf("a cancelled steer was sent again (%d sends)", n)
		}
		if q, _, _ := hubView(r.up.snapshot(), r.ref.GetSessionId()); len(q) != 0 || r.queueFile() != nil {
			t.Fatalf("a cancelled steer stayed queued: %v", q)
		}
	})
	t.Run("discarded", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		r.mustQueue("B", "qb")
		if _, err := r.send("S", "steer", "qs"); err != nil {
			t.Fatal(err)
		}
		if in := r.sendsOf("qs"); len(in) != 1 || in[0].When != runtime.WhenSteer {
			t.Fatalf("steer %+v", in)
		}
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded), Text: "S"})
		r.waitQueued("S", "B")
		r.waitNotice("agent 没有收下这条插话，已排到下一轮开头")
		r.turnEnd("t0")
		r.waitUntil("S sent as a turn", func() bool { return len(r.sendsOf("qs")) == 2 })
		if in := r.sendsOf("qs")[1]; in.EffectiveWhen() != runtime.WhenNowIfIdle {
			t.Fatalf("requeued steer sent as %q", in.When)
		}
	})
	t.Run("not_this_turn_then_busy", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
			ad.firstSendDisposition = runtime.DispositionNotThisTurn
			ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
				if in.ClientMsgID == "qs" && in.EffectiveWhen() == runtime.WhenNowIfIdle {
					return nil, runtime.ErrTurnBusy, true
				}
				return nil, nil, false
			}
		})
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		res, err := r.send("S", "steer", "qs")
		if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("%v %v", res, err)
		}
		r.waitQueued("S")
		r.waitNotice("这条插话没赶上这一轮，已排到下一轮开头")
	})
}

// An adapter that refuses a steer unwritten (a slash command mid-turn)
// gets it from the queue after the turn.
func TestV4RefusedSteerIsQueued(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer {
				return nil, runtime.ErrTurnBusy, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	res, err := r.send("/compact", "steer", "qc")
	if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
		t.Fatalf("%v %v", res, err)
	}
	r.waitQueued("/compact")
	r.waitNotice("斜杠命令要等这轮结束才能执行，已排队")
	r.turnEnd("t0")
	r.waitUntil("command sent after the turn", func() bool { return len(r.sendsOf("qc")) == 1 })
}

func TestV4QueueActions(t *testing.T) {
	t.Run("withdraw_and_clear", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		for _, m := range [][2]string{{"A", "qa"}, {"B", "qb"}, {"C", "qc"}} {
			r.mustQueue(m[0], m[1])
		}
		// An old App whose list is out of step names the entry by its text.
		res, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Index: 0, Text: "C"})
		if err != nil || res.GetText() != "C" {
			t.Fatalf("withdraw by text: %v %v", res, err)
		}
		r.mustQueue("C", "qc2")
		res, err = r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, MessageId: "qb"})
		if err != nil || res.GetText() != "B" {
			t.Fatalf("withdraw: %v %v", res, err)
		}
		r.waitQueued("A", "C")
		res, err = r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_CLEAR})
		if err != nil || !slices.Equal(res.GetTexts(), []string{"A", "C"}) {
			t.Fatalf("clear: %v %v", res, err)
		}
		r.waitQueued()
		r.turnEnd("t0")
		r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
		if got := r.sentIDs(); len(got) != 0 {
			t.Fatalf("withdrawn messages reached the adapter: %v", got)
		}
	})
	t.Run("send_now_steer", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		r.mustQueue("A", "qa")
		r.mustQueue("B", "qb")
		if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qb"}); err != nil {
			t.Fatal(err)
		}
		if in := r.sendsOf("qb"); len(in) != 1 || in[0].When != runtime.WhenSteer || in[0].Text != "B" {
			t.Fatalf("send now %+v", in)
		}
		r.waitQueued("A")
		// The agent hands it back: it is the user's, so it heads the queue.
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qb", State: string(runtime.QueueDiscarded), Text: "B"})
		r.waitQueued("B", "A")
	})
	t.Run("send_now_without_steer", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) { ad.caps.Steer = false })
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		r.mustQueue("A", "qa")
		_, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qa"})
		var pe *protocol.Error
		if protocol.CodeOf(err) != protocol.CodeUnsupported || !errors.As(err, &pe) ||
			pe.Msg.GetMessage() != "这个 agent 不能在工作时插话，排队的消息要等这一轮做完才发" {
			t.Fatalf("send now without steer: %v", err)
		}
		r.waitQueued("A")
		if len(r.sendsOf("qa")) != 0 {
			t.Fatal("sent")
		}
		// The caps an App reads say so too.
		for _, ag := range r.env.Info().GetAgents() {
			c := ag.GetCaps()
			if !c.GetQueueAfterTurn() || !c.GetWithdrawQueued() || !c.GetClearQueue() || c.GetQueueSendNow() || c.GetBusyDefault() != "after_turn" {
				t.Fatalf("caps %v", c)
			}
			if slices.Contains(ag.GetActions(), protocol.ActionQueueSendNow) || !slices.Contains(ag.GetActions(), protocol.ActionQueueWithdraw) {
				t.Fatalf("actions %v", ag.GetActions())
			}
		}
	})
	t.Run("send_now_idle", func(t *testing.T) {
		// Busy until the user presses "send now": every drain is refused.
		var attempts atomic.Int32
		var busy atomic.Bool
		busy.Store(true)
		r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
			ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
				if busy.Load() {
					attempts.Add(1)
					return nil, runtime.ErrTurnBusy, true
				}
				return nil, nil, false
			}
		})
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		r.mustQueue("A", "qa")
		r.turnEnd("t0")
		r.waitUntil("drain refused", func() bool { return attempts.Load() >= 1 })
		time.Sleep(100 * time.Millisecond) // every drain the turn end kicked is done
		busy.Store(false)
		if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW}); err != nil {
			t.Fatal(err)
		}
		if in := r.sendsOf("qa"); len(in) != 1 || in[0].EffectiveWhen() != runtime.WhenNowIfIdle {
			t.Fatalf("send now while idle %+v", in)
		}
		r.waitQueued()
	})
}

// Work that arrived after the hub's idle check must survive a gentle Finish.
func TestOrch3FinishRechecksIdle(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	req := &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: r.ref, OnlyIfIdle: true}}}
	if _, err := r.env.HandleRequest(r.ctx, req); err == nil {
		t.Fatal("idle-only close cancelled active work")
	}
	r.waitQueued("A")
}

// Explicitly ending a session cancels what it had queued and says so.
func TestV4EndSessionCancelsTheQueue(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.mustQueue("第二条\n还有一行", "qb")
	r.waitQueued("A", "第二条\n还有一行")
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: r.ref}}}); err != nil {
		t.Fatal(err)
	}
	r.waitNotice("会话已结束，排队的消息没有发出：「A」、「第二条…」")
	r.waitQueued()
	r.waitUntil("queue file removed", func() bool { return r.queueFile() == nil })
	if got := r.sentIDs(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
}

// A session with queued messages is not released while idle.
func TestV4QueuedSessionIsNotReleased(t *testing.T) {
	var attempts atomic.Int32
	clk := newFakeClock()
	r := newV4RigClock(t, runtime.KindClaude, clk, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			attempts.Add(1)
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("drain refused", func() bool { return attempts.Load() >= 1 })
	_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: r.ref}}})
	var pe *protocol.Error
	if protocol.CodeOf(err) != protocol.CodeRefused || !errors.As(err, &pe) || pe.Msg.GetMessage() != "还有排队的消息，暂时不能休眠" {
		t.Fatalf("release with a queue: %v", err)
	}
	// Nor by the idle reaper, however long it sits.
	clk.Advance(2 * time.Hour)
	r.env.CheckIdleOnce(r.ctx)
	time.Sleep(100 * time.Millisecond)
	_, st, _ := hubView(r.up.snapshot(), r.ref.GetSessionId())
	for _, ev := range r.up.snapshot() {
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.GetSessionId() == r.ref.GetSessionId() && ds.GetSleeping() {
				t.Fatalf("a session with a queue was released (status %v)", st)
			}
		}
	}
}

// A native anchor reported only when the turn ended is kept across a
// restart, so Rewind and an old client's prompt+skip reach it.
func TestV4LateAnchorSurvivesRestart(t *testing.T) {
	r := newV4Rig(t, runtime.KindPi, func(ad *fakeAdapter) { ad.caps.RewindConversation = true })
	r.turnStart("t1", "", "fix it")
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed", NativeAnchor: "entry-1"})
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	time.Sleep(50 * time.Millisecond)
	r.restart()
	for name, rw := range map[string]*pb.Rewind{
		"turn_id": {Session: r.ref, TurnId: "t1", DryRun: true},
		"legacy":  {Session: r.ref, Prompt: "fix it", DryRun: true},
	} {
		if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: rw}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r.ad.mu.Lock()
		got := r.ad.rewindReqs[len(r.ad.rewindReqs)-1].Target
		r.ad.mu.Unlock()
		if got != (runtime.TurnRef{TurnID: "t1", Anchor: "entry-1"}) {
			t.Fatalf("%s: target %+v", name, got)
		}
	}
}

func historyTurn(id, anchor, prompt, answer string) []runtime.Event {
	return []runtime.Event{
		runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{TurnID: id}, Trigger: runtime.TriggerUser, Prompt: prompt, NativeAnchor: anchor},
		runtime.MessageEvent{EventMeta: runtime.EventMeta{TurnID: id}, Role: runtime.RoleAssistant, Text: answer},
		runtime.TurnEndedEvent{EventMeta: runtime.EventMeta{TurnID: id}, Status: runtime.TurnCompleted},
	}
}

func prompts(evs []*pb.Envelope, sid string, rewrittenOnly bool) []string {
	var out []string
	for _, ev := range evs {
		rep := ev.GetItemsReport()
		if rep == nil || rep.GetSessionId() != sid || (rewrittenOnly && !rep.GetRewritten()) {
			continue
		}
		if rep.GetRewritten() {
			out = nil
		}
		for _, it := range rep.GetItems() {
			if it.GetTurnStart() {
				out = append(out, it.GetText())
			}
		}
	}
	return out
}

// Importing a native session reports its transcript and records its turns
// (h:<anchor>) for Rewind; waking it after a terminal continued it catches
// up by cursor, or reloads it whole when the transcript has no stable
// anchors.
func TestV4TranscriptImportAndCatchUp(t *testing.T) {
	for _, unstable := range []bool{false, true} {
		name := "stable"
		if unstable {
			name = "unstable_anchors"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			tmp := t.TempDir()
			holders := newFakeHolderManager()
			ad := newFakeAdapter(runtime.KindClaude)
			ad.caps.RewindConversation = true
			old := historyTurn("h:u1", "u1", "old question", "old answer")
			// The terminal's turn learns its anchor only when it ends (Pi-like).
			added := historyTurn("h:u2", "", "terminal question", "terminal answer")
			added[2] = runtime.TurnEndedEvent{EventMeta: runtime.EventMeta{TurnID: "h:u2"}, Status: runtime.TurnCompleted, NativeAnchor: "u2"}
			var continued atomic.Bool
			ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
				all := old
				if continued.Load() {
					all = append(slices.Clone(old), added...)
				}
				end := "c1"
				if continued.Load() {
					end = "c2"
				}
				b := &runtime.HistoryBatch{HistoryID: "hist", Cursor: end, UnstableAnchors: unstable}
				switch cursor {
				case "":
					b.Events = all
				case "c1":
					if continued.Load() {
						b.Events = added
					}
				}
				return b, nil
			}
			env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad}})
			_ = env.Start(ctx)
			defer env.Shutdown(ctx)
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
			rewindTarget := func(turnID string) runtime.TurnRef {
				t.Helper()
				if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: turnID, DryRun: true}}}); err != nil {
					t.Fatalf("Rewind(%s): %v", turnID, err)
				}
				ad.mu.Lock()
				defer ad.mu.Unlock()
				return ad.rewindReqs[len(ad.rewindReqs)-1].Target
			}
			if got := rewindTarget("h:u1"); got != (runtime.TurnRef{TurnID: "h:u1", Anchor: "u1"}) {
				t.Fatalf("imported turn target %+v", got)
			}

			// A live turn, so the position read at import is out of date.
			h := holders.latest()
			pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "live1", Prompt: "live question"})
			pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "live1", Status: "completed"})
			up.waitFor(t, "live turn done", func(evs []*pb.Envelope) bool {
				_, st, _ := hubView(evs, ref.GetSessionId())
				return slices.Contains(prompts(evs, ref.GetSessionId(), false), "live question") && st == pb.HostStatus_HOST_STATUS_DONE
			})

			// Released while idle, continued in a terminal, then woken by a message.
			if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}}); err != nil {
				t.Fatal(err)
			}
			continued.Store(true)
			if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "back"}}}); err != nil {
				t.Fatal(err)
			}
			if unstable {
				up.waitFor(t, "whole transcript again", func(evs []*pb.Envelope) bool {
					return slices.Equal(prompts(evs, ref.GetSessionId(), true), []string{"old question", "terminal question"})
				})
			} else {
				up.waitFor(t, "terminal turn appended", func(evs []*pb.Envelope) bool {
					return slices.Equal(prompts(evs, ref.GetSessionId(), false), []string{"old question", "live question", "terminal question"})
				})
				for _, ev := range up.snapshot() {
					if ev.GetItemsReport().GetRewritten() {
						t.Fatal("stable anchors reloaded the whole transcript")
					}
				}
			}
			if got := rewindTarget("h:u2"); got != (runtime.TurnRef{TurnID: "h:u2", Anchor: "u2"}) {
				t.Fatalf("caught-up turn target %+v", got)
			}
		})
	}
}

// A planned restart waits for running turns, open cards and queued
// messages, up to its longest wait; not at all before the runtime started.
func TestV4WaitIdleForRestart(t *testing.T) {
	defer runtimeenv.SetIdleWaitPollForTest(10 * time.Millisecond)()
	t.Run("not_started", func(t *testing.T) {
		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: t.TempDir()})
		start := time.Now()
		if !env.WaitIdleForRestart(context.Background(), time.Hour) || time.Since(start) > time.Second {
			t.Fatal("waited for a runtime that is not running")
		}
	})
	t.Run("turn_then_idle", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		r.turnStart("t0", "", "work")
		r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
		done := make(chan bool, 1)
		go func() { done <- r.env.WaitIdleForRestart(r.ctx, time.Hour) }()
		select {
		case <-done:
			t.Fatal("did not wait for the running turn")
		case <-time.After(200 * time.Millisecond):
		}
		r.turnEnd("t0")
		select {
		case idle := <-done:
			if !idle {
				t.Fatal("not idle")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting after the turn ended")
		}
	})
	t.Run("card_only", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, nil)
		pushWire(r.h.tr, wireMsg{Type: "perm_req", NativeKey: "k1", Tool: "Bash", Summary: "ls"})
		r.waitStatus(pb.HostStatus_HOST_STATUS_BLOCKED)
		if r.env.WaitIdleForRestart(r.ctx, 200*time.Millisecond) {
			t.Fatal("idle with a card open")
		}
	})
	t.Run("card_and_queue_then_timeout", func(t *testing.T) {
		r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
			ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
				return nil, runtime.ErrTurnBusy, true
			}
		})
		pushWire(r.h.tr, wireMsg{Type: "perm_req", NativeKey: "k1", Tool: "Bash", Summary: "ls"})
		r.waitStatus(pb.HostStatus_HOST_STATUS_BLOCKED)
		r.mustQueue("A", "qa")
		start := time.Now()
		if r.env.WaitIdleForRestart(r.ctx, 300*time.Millisecond) {
			t.Fatal("idle with a card open and a message queued")
		}
		if w := time.Since(start); w < 250*time.Millisecond || w > 3*time.Second {
			t.Fatalf("waited %v", w)
		}
	})
}

// Resolution.Cancel reaches the adapter; its refusals come back in words
// that tell the user what to do instead.
func TestV4ResolutionCancel(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
		msg  string
	}{
		{"cancelled", nil, "", ""},
		{"no_native_cancel", runtime.ErrUnsupported, protocol.CodeUnsupported, "这个 agent 不能直接关掉提问，请选一个回答"},
		{"card_takes_an_answer", runtime.ErrInvalidOption, protocol.CodeInvalid, "这类卡片不能关掉，请允许或拒绝"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) { ad.respondErr = tc.err })
			pushWire(r.h.tr, wireMsg{Type: "perm_req", NativeKey: "k1", Tool: "Bash", Summary: "ls"})
			evs := r.up.waitFor(t, "card", func(evs []*pb.Envelope) bool {
				for _, ev := range evs {
					if ev.GetInteractionOpened() != nil {
						return true
					}
				}
				return false
			})
			var id string
			for _, ev := range evs {
				if o := ev.GetInteractionOpened(); o != nil {
					id = o.GetInteraction().GetId()
				}
			}
			_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
				InteractionId: id, Resolution: &pb.Resolution{Cancel: true}}}})
			r.ad.mu.Lock()
			got := r.ad.lastResolution
			r.ad.mu.Unlock()
			if !got.Cancel || got.Kind != runtime.InteractionPermission {
				t.Fatalf("adapter got %+v", got)
			}
			if tc.err == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var pe *protocol.Error
			if protocol.CodeOf(err) != tc.code || !errors.As(err, &pe) || pe.Msg.GetMessage() != tc.msg {
				t.Fatalf("err %v, want %s %q", err, tc.code, tc.msg)
			}
		})
	}
}

// An agent that exits on its own takes its session with it: the queue is
// cancelled with a notice, never sent into a closed session.
func TestV4AgentExitCancelsTheQueue(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.waitQueued("A")
	r.h.tr.PushExit(1, "crashed")
	r.waitNotice("会话已结束，排队的消息没有发出：「A」")
	r.waitUntil("queue file removed", func() bool { return r.queueFile() == nil })
	time.Sleep(100 * time.Millisecond)
	if got := r.sentIDs(); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
	for _, n := range r.notices() {
		if strings.Contains(n, "没发出去") {
			t.Fatalf("closed session reported as a send failure: %q", n)
		}
	}
}

// The head is saved as "sending" before the adapter sees it, so a crash
// during the send is resolved on restart instead of losing the message.
func TestV4QueueHeadSavedAsSendingBeforeTheSend(t *testing.T) {
	var r *v4Rig
	var seen atomic.Value
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" {
				if es := r.queueFile(); len(es) > 0 {
					seen.Store(es[0]["state"])
				} else {
					seen.Store("none")
				}
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	if got := seen.Load(); got != "sending" {
		t.Fatalf("head on disk during the send: %v", got)
	}
}

// An open card holds the queue even while no turn runs; answering it lets
// the next message go.
func TestV4QueueWaitsForAnOpenCard(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	pushWire(r.h.tr, wireMsg{Type: "perm_req", NativeKey: "k1", Tool: "Bash", Summary: "ls"})
	evs := r.up.waitFor(t, "card", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ev.GetInteractionOpened() != nil {
				return true
			}
		}
		return false
	})
	var id string
	for _, ev := range evs {
		if o := ev.GetInteractionOpened(); o != nil {
			id = o.GetInteraction().GetId()
		}
	}
	r.mustQueue("A", "qa")
	r.waitQueued("A")
	time.Sleep(200 * time.Millisecond)
	if len(r.sendsOf("qa")) != 0 {
		t.Fatal("a queued message went while a card was open")
	}
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: id, Resolution: &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "opt-once"}}}}}}); err != nil {
		t.Fatal(err)
	}
	r.waitUntil("A sent after the card", func() bool { return len(r.sendsOf("qa")) == 1 })
}

// An agent that refused a drain for work of its own reports, with
// SessionMetaEvent.Idle, when that work left without a turn: the queue is
// tried again then, with no TurnEndedEvent. Other meta events do not.
func TestV4QueueRetriesOnIdle(t *testing.T) {
	var attempts atomic.Int32
	var busy atomic.Bool
	busy.Store(true)
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if busy.Load() {
				attempts.Add(1)
				return nil, runtime.ErrTurnBusy, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("drain refused", func() bool { return attempts.Load() >= 1 })
	time.Sleep(100 * time.Millisecond) // every drain the turn end kicked is done
	busy.Store(false)                  // the agent's own work left, no turn started
	time.Sleep(100 * time.Millisecond)
	if len(r.sendsOf("qa")) != 0 {
		t.Fatal("sent with nothing saying the agent is free")
	}
	before := attempts.Load()
	pushWire(r.h.tr, wireMsg{Type: "meta", Title: "a new title"})
	r.up.waitFor(t, "title", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.GetTitle() == "a new title" {
					return true
				}
			}
		}
		return false
	})
	time.Sleep(100 * time.Millisecond)
	if len(r.sendsOf("qa")) != 0 || attempts.Load() != before {
		t.Fatal("a meta event without Idle retried the queue")
	}
	idle := true
	pushWire(r.h.tr, wireMsg{Type: "meta", Idle: &idle})
	r.waitUntil("A sent after Idle", func() bool { return len(r.sendsOf("qa")) == 1 })
}

// Cancel carries no answer; a form or plan refusing Cancel points at its
// own buttons.
func TestV4CancelWithAnswerAndOnForms(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) { ad.respondErr = runtime.ErrInvalidOption })
	pushWire(r.h.tr, wireMsg{Type: "perm_req", NativeKey: "k1", Tool: "Bash", Summary: "ls"})
	evs := r.up.waitFor(t, "card", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ev.GetInteractionOpened() != nil {
				return true
			}
		}
		return false
	})
	var id string
	for _, ev := range evs {
		if o := ev.GetInteractionOpened(); o != nil {
			id = o.GetInteraction().GetId()
		}
	}
	_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: id, Resolution: &pb.Resolution{Cancel: true, Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "opt-once"}}}}}})
	var pe *protocol.Error
	if protocol.CodeOf(err) != protocol.CodeInvalid || !errors.As(err, &pe) || pe.Msg.GetMessage() != "关掉卡片时不能同时回答" {
		t.Fatalf("cancel with an answer: %v", err)
	}
	r.ad.mu.Lock()
	reached := r.ad.lastResolution.Cancel || r.ad.lastResolution.Permission != nil
	r.ad.mu.Unlock()
	if reached {
		t.Fatal("a cancel with an answer reached the adapter")
	}
	if got := runtimeenv.CancelRefusalTextForTest(runtime.InteractionForm, runtime.ErrInvalidOption); got != "这类卡片不能直接关掉，请用卡片上的按钮回复" {
		t.Fatalf("form refusal %q", got)
	}
	if got := runtimeenv.CancelRefusalTextForTest(runtime.InteractionPermission, runtime.ErrInvalidOption); got != "这类卡片不能关掉，请允许或拒绝" {
		t.Fatalf("permission refusal %q", got)
	}
}

// A transcript longer than one page (ACP returns 200 events at a time) is
// read to its end on import, on the idle release and on catch-up: nothing
// is left out and nothing is reported twice.
func TestV4TranscriptReadAcrossPages(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	var mu sync.Mutex
	var transcript []runtime.Event
	addTurns := func(names ...string) {
		mu.Lock()
		defer mu.Unlock()
		for _, n := range names {
			transcript = append(transcript, historyTurn("h:"+n, n, n+" question", n+" answer")...)
		}
	}
	addTurns("u1", "u2", "u3")
	const page = 2 // turns are 3 events: pages end mid-turn
	ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
		mu.Lock()
		defer mu.Unlock()
		start := 0
		if cursor != "" {
			start, _ = strconv.Atoi(cursor)
		}
		start = min(start, len(transcript))
		end := min(start+page, len(transcript))
		return &runtime.HistoryBatch{HistoryID: "hist", Cursor: strconv.Itoa(end), Events: slices.Clone(transcript[start:end])}, nil
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:imp-p"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	want := []string{"u1 question", "u2 question", "u3 question"}
	up.waitFor(t, "whole imported transcript", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, ref.GetSessionId(), false), want)
	})
	// Turns the daemon ran itself are in the transcript too by the release;
	// the release reads past them, so the catch-up does not report them.
	addTurns("l1", "l2")
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}}); err != nil {
		t.Fatal(err)
	}
	addTurns("u4", "u5") // continued in a terminal
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "back"}}}); err != nil {
		t.Fatal(err)
	}
	want = append(want, "u4 question", "u5 question")
	up.waitFor(t, "terminal turns appended once", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, ref.GetSessionId(), false), want)
	})
	time.Sleep(100 * time.Millisecond)
	if got := prompts(up.snapshot(), ref.GetSessionId(), false); !slices.Equal(got, want) {
		t.Fatalf("prompts %v, want %v", got, want)
	}
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "h:u5", DryRun: true}}}); err != nil {
		t.Fatalf("Rewind(h:u5): %v", err)
	}
}

// Only a steer this RuntimeEnv wrote goes back to the queue when the agent
// hands it back. An item with no ClientMsgID, or an id it never sent, is
// the agent's or an extension's own: not resent as the user's message.
func TestV4OnlyOwnSteersAreRequeued(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	pushWire(r.h.tr, wireMsg{Type: "queue", State: string(runtime.QueueDiscarded), Text: "agent's own"})
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ext-1", State: string(runtime.QueueRefused), Text: "extension's"})

	// A steer from an old client without client_msg_id still gets an id
	// and comes back.
	if _, err := r.send("S", "steer", ""); err != nil {
		t.Fatal(err)
	}
	r.ad.mu.Lock()
	id := r.ad.lastSendInput.ClientMsgID
	r.ad.mu.Unlock()
	if id == "" {
		t.Fatal("a steer went out without an id")
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(runtime.QueueDiscarded), Text: "S"})
	r.waitQueued("S")
	if q, _, _ := hubView(r.up.snapshot(), r.ref.GetSessionId()); !slices.Equal(q, []string{"S"}) {
		t.Fatalf("hub queue %v, want only the user's steer", q)
	}
	// Handed back once only.
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(runtime.QueueDiscarded), Text: "S"})
	time.Sleep(150 * time.Millisecond)
	if es := r.queueFile(); len(es) != 1 || es[0]["text"] != "S" {
		t.Fatalf("queue file %v", es)
	}
	n := 0
	for _, s := range r.notices() {
		if s == "agent 没有收下这条插话，已排到下一轮开头" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d hand-back notices, want 1", n)
	}
	// Once it went out as a turn, a late duplicate does not queue it again.
	r.turnEnd("t0")
	r.waitUntil("S sent as a turn", func() bool { return len(r.sendsOf(id)) == 2 })
	r.turnStart("t1", id, "S")
	r.turnEnd("t1")
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(runtime.QueueDiscarded), Text: "S"})
	time.Sleep(200 * time.Millisecond)
	if es := r.queueFile(); es != nil {
		t.Fatalf("a steer handed back twice was queued again: %v", es)
	}
	if n := len(r.sendsOf(id)); n != 2 {
		t.Fatalf("sent %d times", n)
	}
}

// A FullRewrite (Codex after Rewind) is followed by no live replay: the
// session is reloaded from ReadHistory as a rewrite, turns.jsonl rebuilt
// with anchors, and the reloaded turn ends neither drain the queue nor end
// the live turn. If the transcript cannot be read, the user is told and the
// session stays usable.
func TestV4FullRewriteReloadsFromHistory(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "reloaded"
		if fail {
			name = "read_fails"
		}
		t.Run(name, func(t *testing.T) {
			r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
				ad.caps.RewindConversation = true
				ad.rewindFullRewrite = true
				ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
					if fail {
						return nil, errors.New("codex: thread/read failed")
					}
					if cursor != "" {
						return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end"}, nil
					}
					// The transcript after rewinding to before t2: t1 only.
					return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end", Events: historyTurn("t1", "a1", "q1", "answer 1")}, nil
				}
			})
			sid := r.ref.GetSessionId()
			for _, n := range []string{"1", "2", "3"} {
				pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "a" + n, Prompt: "q" + n})
				pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
			}
			r.up.waitFor(t, "3 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 3 })
			r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
			// The agent works on and a message waits in the queue.
			r.turnStart("t4", "", "q4")
			r.up.waitFor(t, "turn 4", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 4 })
			r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
			r.mustQueue("A", "qa")
			r.waitQueued("A")
			if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
				t.Fatal(err)
			}
			if fail {
				// The old conversation goes: the notice comes in a rewritten report.
				r.up.waitFor(t, "rewritten notice", func(evs []*pb.Envelope) bool {
					for _, ev := range evs {
						rep := ev.GetItemsReport()
						if rep.GetSessionId() == sid && rep.GetRewritten() && len(rep.GetItems()) > 0 &&
							rep.GetItems()[0].GetText() == "对话已经改写，但没能重新读出对话记录，这里显示的内容可能不全；会话可以照常使用" {
							return true
						}
					}
					return false
				})
			} else {
				r.up.waitFor(t, "reloaded history", func(evs []*pb.Envelope) bool {
					return slices.Equal(prompts(evs, sid, true), []string{"q1"})
				})
			}
			r.waitQueued("A")
			time.Sleep(150 * time.Millisecond)
			if len(r.sendsOf("qa")) != 0 {
				t.Fatal("a reloaded turn end drained the queue")
			}
			_, st, _ := hubView(r.up.snapshot(), sid)
			if st != pb.HostStatus_HOST_STATUS_WORKING {
				t.Fatalf("status %v: a reloaded turn end ended the live turn", st)
			}
			dry := func(turnID string) (runtime.TurnRef, error) {
				_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: turnID, DryRun: true}}})
				r.ad.mu.Lock()
				defer r.ad.mu.Unlock()
				return r.ad.rewindReqs[len(r.ad.rewindReqs)-1].Target, err
			}
			if fail {
				if _, err := dry("t1"); protocol.CodeOf(err) != protocol.CodeNotFound {
					t.Fatalf("turns kept after a failed reload: %v", err)
				}
				// turns.jsonl is cleared too: a restart must not bring the
				// rewound turns back.
				tl, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.turns.jsonl"))
				for _, p := range tl {
					if b, _ := os.ReadFile(p); strings.Contains(string(b), `"turn_id"`) {
						t.Fatalf("turns.jsonl after a failed reload: %s", b)
					}
				}
			} else {
				if got, err := dry("t1"); err != nil || got != (runtime.TurnRef{TurnID: "t1", Anchor: "a1"}) {
					t.Fatalf("reloaded turn: %+v %v", got, err)
				}
				if _, err := dry("t3"); protocol.CodeOf(err) != protocol.CodeNotFound {
					t.Fatalf("a rewound turn is still known: %v", err)
				}
				tl, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.turns.jsonl"))
				b, _ := os.ReadFile(tl[0])
				if !strings.Contains(string(b), `"anchor":"a1"`) || strings.Contains(string(b), `"turn_id":"t3"`) {
					t.Fatalf("turns.jsonl not rebuilt: %s", b)
				}
			}
			// Usable: the queued message goes when the live turn ends.
			r.turnEnd("t4")
			r.waitUntil("A sent after the live turn", func() bool { return len(r.sendsOf("qa")) == 1 })
		})
	}
}

// Rewind's own trim of the turns must not cut a reload that already
// replaced them: the daemon saw only the agent's later turns live, and the
// reloaded transcript holds earlier ones the live index does not count.
func TestV4FullRewriteReloadNotTrimmedByRewind(t *testing.T) {
	var r *v4Rig
	var mu sync.Mutex
	var histIDs []string
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.rewindNewHistory = "th2"
		ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
			mu.Lock()
			histIDs = append(histIDs, historyID)
			mu.Unlock()
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end"}, nil
			}
			// Two turns from before the daemon followed the session.
			evs := append(historyTurn("h:a1", "a1", "q1", "answer 1"), historyTurn("h:a2", "a2", "q2", "answer 2")...)
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end", Events: evs}, nil
		}
		ad.afterFullRewrite = func() {
			// The reload lands before Rewind returns and trims.
			r.up.waitFor(t, "reloaded history", func(evs []*pb.Envelope) bool {
				return slices.Equal(prompts(evs, r.ref.GetSessionId(), true), []string{"q1", "q2"})
			})
		}
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"3", "4"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "a" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.up.waitFor(t, "2 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 2 })
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t3"}}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"h:a1", "h:a2"} {
		if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: id, DryRun: true}}}); err != nil {
			t.Fatalf("reloaded turn %s lost: %v", id, err)
		}
	}
	// The read follows the rewrite's new history, and the session takes it.
	mu.Lock()
	first := histIDs[0]
	mu.Unlock()
	if first != "th2" {
		t.Fatalf("read history %q, want th2", first)
	}
	r.up.waitFor(t, "session history th2", func(evs []*pb.Envelope) bool {
		hist := ""
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.GetSessionId() == sid {
					hist = ds.GetHistory()
				}
			}
		}
		return hist == "th2"
	})
}

// The daemon stops while the drain's Send is under way and the agent
// already started the turn, but its TurnStarted carries no ClientMsgID.
// After the restart the head, still "sending", is known taken from the
// turn recorded after it was marked with its text: not sent twice.
func TestV4QueueHeadTakenWithoutClientMsgID(t *testing.T) {
	defer runtimeenv.SetQueueVerifyGraceForTest(200 * time.Millisecond)()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID != "qa" {
				return nil, nil, false
			}
			once.Do(func() { close(entered) })
			<-release
			return nil, context.Canceled, true
		}
	})
	r.turnStart("t0", "", "A") // an earlier turn with the same text
	r.turnEnd("t0")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	r.turnStart("t1", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t1")
	<-entered
	// The agent takes the message; its turn names no client message.
	r.turnStart("t2", "", "A")
	r.up.waitFor(t, "turn t2", func(evs []*pb.Envelope) bool {
		return len(prompts(evs, r.ref.GetSessionId(), false)) == 3
	})
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(release)
	}()
	r.env.Shutdown(r.ctx)
	if q := r.queueFile(); len(q) != 1 || q[0]["state"] != "sending" {
		t.Fatalf("queue at the stop: %v", q)
	}
	r.ad.mu.Lock()
	r.ad.sendFn = nil
	r.ad.mu.Unlock()
	before := len(r.sendsOf("qa"))
	r.startEnv()
	r.waitUntil("queue emptied", func() bool { return r.queueFile() == nil })
	time.Sleep(400 * time.Millisecond)
	if n := len(r.sendsOf("qa")) - before; n != 0 {
		t.Fatalf("a message the agent took was sent again (%d)", n)
	}

	// Only turns after the mark count: the same text in an earlier turn
	// does not make a head that was never taken look taken.
	r2 := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r2.turnStart("t0", "", "A")
	r2.turnEnd("t0")
	r2.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	r2.turnStart("t1", "", "work")
	r2.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r2.mustQueue("A", "qa")
	r2.env.Shutdown(r2.ctx)
	r2.ad.mu.Lock()
	r2.ad.sendFn = nil
	r2.ad.mu.Unlock()
	r2.setHeadSending(2)
	r2.turnEnd("t1")
	r2.startEnv()
	r2.waitUntil("A sent again", func() bool { return len(r2.sendsOf("qa")) == 1 })
}

// setHeadSending marks the queue file's head "sending" with the turn count
// at the mark.
func (r *v4Rig) setHeadSending(turnsAtSend int) {
	r.t.Helper()
	m, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.queue"))
	if len(m) != 1 {
		r.t.Fatalf("queue files: %v", m)
	}
	b, _ := os.ReadFile(m[0])
	var qf map[string]any
	_ = json.Unmarshal(b, &qf)
	head := qf["entries"].([]any)[0].(map[string]any)
	head["state"] = "sending"
	head["turns_at_send"] = turnsAtSend
	// As setQueueSending marks it: the id of the last turn then.
	tl, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.turns.jsonl"))
	if len(tl) == 1 && turnsAtSend > 0 {
		lines, _ := os.ReadFile(tl[0])
		var turns []string
		for _, l := range strings.Split(strings.TrimSpace(string(lines)), "\n") {
			var op struct {
				Op   string `json:"op"`
				Turn struct {
					TurnID string `json:"turn_id"`
				} `json:"turn"`
			}
			if json.Unmarshal([]byte(l), &op) == nil && op.Op == "add" {
				turns = append(turns, op.Turn.TurnID)
			}
		}
		if len(turns) >= turnsAtSend {
			head["last_turn_at_send"] = turns[turnsAtSend-1]
		}
	}
	b, _ = json.Marshal(qf)
	if err := os.WriteFile(m[0], b, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// A drained message whose delivery is unknown gets a notice of its own,
// not "was not sent" wrapped around "may have been sent".
func TestV4QueueUnknownDeliveryNotice(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" {
				return nil, fmt.Errorf("adapter write: %w", holderclient.ErrAnswerBehindOutput), true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitNotice("排队的消息可能已经发出，先看看对话里有没有收到；没有的话可以撤回，或点立即发送。后面排队的消息会等你处理完再发")
	for _, n := range r.notices() {
		if strings.Contains(n, "没发出去") {
			t.Fatalf("unknown delivery told as not sent: %q", n)
		}
	}
	if q := r.queueFile(); len(q) != 1 || q[0]["state"] != "failed" {
		t.Fatalf("queue: %v", q)
	}
}

// A steer the App sent that the adapter refused unwritten (a slash command
// between turns) waits at the head of the queue: the user meant it now.
func TestV4RefusedAppSteerGoesToTheHead(t *testing.T) {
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
	r.mustQueue("A", "qa")
	if _, err := r.send("/compact", "steer", "qc"); err != nil {
		t.Fatal(err)
	}
	r.waitQueued("/compact", "A")
	q := r.queueFile()
	if len(q) != 2 || q[0]["client_msg_id"] != "qc" {
		t.Fatalf("queue: %v", q)
	}
}

// "Send now" as a steer: the agent hands the steer back (or the user
// cancels it) while Send is still under way, with the entry still in the
// queue. Handed back, it stays at the head; cancelled, it leaves.
func TestV4SteerFromQueueHandedBackDuringTheSend(t *testing.T) {
	for _, state := range []runtime.QueueState{runtime.QueueDiscarded, runtime.QueueCancelled} {
		t.Run(string(state), func(t *testing.T) {
			var r *v4Rig
			r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
				ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
					if in.When == runtime.WhenSteer && in.ClientMsgID == "qa" {
						pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(state), Text: "A"})
						time.Sleep(150 * time.Millisecond) // the event loop handles it meanwhile
					}
					return nil, nil, false
				}
			})
			r.turnStart("t0", "", "work")
			r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
			r.mustQueue("B", "qb")
			r.mustQueue("A", "qa")
			if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qa"}); err != nil {
				t.Fatal(err)
			}
			if state == runtime.QueueCancelled {
				r.waitQueued("B")
				if q := r.queueFile(); len(q) != 1 || q[0]["client_msg_id"] != "qb" {
					t.Fatalf("queue: %v", q)
				}
				return
			}
			r.waitQueued("A", "B")
			r.waitNotice("agent 没有收下这条插话，已排到下一轮开头")
			if q := r.queueFile(); len(q) != 2 || q[0]["client_msg_id"] != "qa" {
				t.Fatalf("queue: %v", q)
			}
			r.turnEnd("t0")
			r.waitUntil("A sent as a turn", func() bool {
				for _, in := range r.sendsOf("qa") {
					if in.When == runtime.WhenNowIfIdle {
						return true
					}
				}
				return false
			})
		})
	}
}

// A steer written before a restart and handed back after it still goes
// back to the queue: the ids of written steers are in the SessionRecord.
// One taken before the restart is not taken again by a replayed hand-back.
func TestV4SentSteersSurviveARestart(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("S", "steer", "qs"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.send("T", "steer", "qt"); err != nil {
		t.Fatal(err)
	}
	// Saved before they are written, not only when the daemon stops.
	if got := r.savedSentSteers(); !slices.Equal(got, []string{"qs", "qt"}) {
		t.Fatalf("record sent_steers after the steers: %v", got)
	}
	// T is handed back before the restart and goes to the queue; then it is
	// withdrawn, so a replayed hand-back would show up as a new entry.
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qt", State: string(runtime.QueueDiscarded), Text: "T"})
	r.waitQueued("T")
	// Forgotten once queued (after the queue file).
	r.waitUntil("qt forgotten in the record", func() bool { return slices.Equal(r.savedSentSteers(), []string{"qs"}) })
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, MessageId: "qt"}); err != nil {
		t.Fatal(err)
	}
	r.env.Shutdown(r.ctx)
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	found := false
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var rec struct {
			SentSteers map[string]json.RawMessage `json:"steers_sent"`
		}
		if json.Unmarshal(b, &rec) != nil || rec.SentSteers == nil {
			continue
		}
		found = true
		if _, ok := rec.SentSteers["qs"]; !ok || len(rec.SentSteers) != 1 {
			t.Fatalf("record sent_steers: %v", rec.SentSteers)
		}
	}
	if !found {
		t.Fatalf("no sent_steers in the session record (%v)", recs)
	}
	r.startEnv()
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qt", State: string(runtime.QueueDiscarded), Text: "T"})
	// Handed back without its words (as restored on Attach): they come
	// from the record.
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded)})
	r.waitQueued("S")
	time.Sleep(150 * time.Millisecond)
	if q := r.queueFile(); len(q) != 1 || q[0]["client_msg_id"] != "qs" {
		t.Fatalf("queue after the restart: %v", q)
	}
}

// savedSentSteers lists the steer ids in the session record on disk.
func (r *v4Rig) savedSentSteers() []string {
	r.t.Helper()
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	var out []string
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var rec struct {
			SentSteers map[string]json.RawMessage `json:"steers_sent"`
		}
		if json.Unmarshal(b, &rec) == nil {
			for id := range rec.SentSteers {
				out = append(out, id)
			}
		}
	}
	slices.Sort(out)
	return out
}

// savedSteerIDs lists the steers the session record keeps by id only.
func (r *v4Rig) savedSteerIDs() []string {
	r.t.Helper()
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	var out []string
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var rec struct {
			IDs map[string]json.RawMessage `json:"sent_steers"`
		}
		if json.Unmarshal(b, &rec) == nil {
			for id := range rec.IDs {
				out = append(out, id)
			}
		}
	}
	slices.Sort(out)
	return out
}
