package hub

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func effectDaemon(h *pb.DaemonHello) { h.Capabilities = append(h.Capabilities, "effect_ids") }

func afterCommandRestart(t *testing.T, th *testHub) *testHub {
	t.Helper()
	h := reloadHub(t, th.store)
	out := &testHub{Hub: h, store: h.store, dev: th.dev, fleet: newMirror(), clock: th.clock}
	if err := h.subscribeFleet(out.fleet, 0); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOrchRestartReceipts(t *testing.T) {
	th := newTestHub(t)
	var starts, sends atomic.Int32
	attach := func(h *testHub) *clientConn {
		d := h.connectWith(t, effectDaemon)
		d.mu.Lock()
		d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
			if s := req.GetStartSession(); s != nil {
				n := starts.Add(1)
				if s.EffectId == "" {
					t.Error("missing start effect id")
				}
				return sessionStartReply(&pb.SessionSummary{Ref: &pb.SessionRef{EnvId: s.EnvId, SessionId: fmt.Sprintf("claude:s%d", n)}}), nil
			}
			if m := req.GetSendMessage(); m != nil {
				sends.Add(1)
				if m.EffectId == "" {
					t.Error("missing send effect id")
				}
			}
			return nil, nil
		}
		d.mu.Unlock()
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
		waitFor(t, "session", func() bool {
			return h.fleet.session(h.skey("claude:a")).GetHostStatus() == pb.HostStatus_HOST_STATUS_IDLE
		})
		return &clientConn{hub: h.Hub, dev: &Device{ID: "owner", Role: ledgerOwner}}
	}
	run := func(c *clientConn) {
		rep, err := c.startSession(&pb.StartSession{MachineId: th.dev.ID, EnvId: "native", RequestId: "one"})
		if err != nil || rep.GetSessionSummary().GetRef().GetSessionId() != "claude:s1" {
			t.Errorf("start %v %v", rep, err)
		}
		res, err := c.hub.sendMessage(&pb.SendMessage{Session: splitKey(th.skey("claude:a")), ClientMsgId: "one", Text: "hello"})
		if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Errorf("send %v %v", res, err)
		}
	}
	c := attach(th)
	run(c)
	run(c)
	run(attach(afterCommandRestart(t, th)))
	if starts.Load() != 1 || sends.Load() != 1 {
		t.Fatalf("starts %d, typed %d, want one each", starts.Load(), sends.Load())
	}
}

func TestOrchLegacyAndParallel(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetSendMessage(); m != nil {
			if m.EffectId != "" {
				t.Error("legacy daemon received effect id")
			}
			if m.Text == "slow" {
				close(entered)
				<-release
			}
		}
		return nil, nil
	}
	d.mu.Unlock()
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "slow", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}, &pb.DaemonSession{SessionId: "fast", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "two sessions", func() bool {
		return th.fleet.session(th.skey("fast")) != nil && th.fleet.session(th.skey("slow")) != nil
	})
	errs := make(chan error, 3)
	send := func(id string) {
		_, err := th.sendMessage(&pb.SendMessage{Session: splitKey(th.skey(id)), Text: id})
		errs <- err
	}
	go send("slow")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow session did not start")
	}
	for range 2 {
		go send("fast")
		select {
		case err := <-errs:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("other session blocked")
		}
	}
	if len(d.sends) != 2 {
		t.Fatal("legacy messages without ids collapsed")
	}
	// Both no-id calls must have distinct, committed receipts even while
	// the slow call is still the head of its own queue.
	var done, pending int
	err := th.store.db.QueryRow(`SELECT
 (SELECT count(*) FROM commands WHERE kind='message' AND session_key=? AND status='done'),
 (SELECT count(*) FROM outbox WHERE session_key=? AND attempts=1 AND replayable=0)`,
		th.skey("fast"), th.skey("slow")).Scan(&done, &pending)
	if err != nil || done != 2 || pending != 1 {
		t.Errorf("fast receipts %d, pending legacy sends %d, error %v", done, pending, err)
	}
	unblock()
	select {
	case err := <-errs:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("slow session did not complete")
	}
}

func TestOrchTeamReplay(t *testing.T) {
	r := keeperLeaderWorker(t)
	call := func(who string, req *pb.TeamRequest) {
		t.Helper()
		a, err := r.team(t, who, proto.CloneOf(req))
		if err != nil {
			t.Fatal(err)
		}
		b, err := r.team(t, who, proto.CloneOf(req))
		if err != nil || !proto.Equal(a, b) {
			t.Errorf("different replies %v %v %v", a, b, err)
		}
	}
	start := spawn(pb.SessionRole_SESSION_ROLE_WORKER, "another", "new task")
	start.RequestId = "child"
	before := len(r.starts)
	call("claude:s1", start)
	if n := len(r.starts) - before; n != 1 {
		t.Errorf("spawn started %d sessions", n)
	}
	before = len(r.d.sends)
	call("claude:s1", &pb.TeamRequest{RequestId: "send", Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: "claude:s2", Text: "hello"}}})
	call("claude:s2", &pb.TeamRequest{RequestId: "ask", Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "which branch?"}}})
	// Escalation now acknowledges durable admission before the wake RPC.
	waitFor(t, "queued escalation", func() bool { return len(r.d.sends) >= before+2 })
	if n := len(r.d.sends) - before; n != 2 {
		t.Errorf("send and escalate typed %d times", n)
	}
}

func TestOrchKeeperReplay(t *testing.T) {
	r := newTeamRig(t)
	project := seedProject(t, r.testHub, "native", leaderProjectDir, "")
	for i := 0; i < 2; i++ {
		m := &pb.AskKeeper{ProjectId: project.Id, Text: "hello", RequestId: fmt.Sprint(i)}
		a, err := r.askKeeper(m)
		if err != nil {
			t.Fatal(err)
		}
		b, err := r.askKeeper(m)
		if err != nil || !proto.Equal(a, b) {
			t.Errorf("keeper replies %v %v %v", a, b, err)
		}
	}
	if len(r.starts) != 1 || len(r.d.sends) != 1 {
		t.Errorf("starts %d, typed %d", len(r.starts), len(r.d.sends))
	}
}

func TestOrchCommittedBeforeDispatch(t *testing.T) {
	th := newTestHub(t)
	d := th.connectWith(t, effectDaemon)
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetStartSession(); m != nil {
			var id string
			err := th.store.db.QueryRow("SELECT id FROM outbox").Scan(&id)
			if err != nil || id == "" || id != m.EffectId {
				t.Errorf("committed id %q wire %q err %v", id, m.EffectId, err)
			}
			return sessionStartReply(&pb.SessionSummary{Ref: &pb.SessionRef{EnvId: m.EnvId, SessionId: "claude:b"}}), nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	c := &clientConn{hub: th.Hub, dev: &Device{ID: "owner", Role: ledgerOwner}}
	if _, err := c.startSession(&pb.StartSession{RequestId: "first", MachineId: th.dev.ID, EnvId: "native"}); err != nil {
		t.Fatal(err)
	}
}
