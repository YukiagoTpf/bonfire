package hub

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	orchLeader = "claude:s1"
	orchWorker = "claude:s2"
)

func orchDispatch(h *Hub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dispatchLocked()
}

func orchSent(t *testing.T, d *fakeDaemon) *pb.SendMessage {
	t.Helper()
	select {
	case m := <-d.sends:
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("missing parent wake")
	}
	return nil
}

func orchAnswer(r *teamRig, t *testing.T, id, result string) {
	t.Helper()
	r.feed(t, id, false, append([]*pb.Item{said("work")}, answered(result)...)...)
}

func orchStatus(r *teamRig, t *testing.T, id string, st pb.HostStatus) {
	t.Helper()
	r.put(t, &pb.DaemonSession{SessionId: id, Agent: "claude", Cwd: "/home/me/proj", HostStatus: st})
	waitFor(t, "host status", func() bool { return r.sum(id).GetHostStatus() == st })
}

func TestOrch3WaitingAndWake(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(map[bool]string{true: "queued", false: "idle"}[busy], func(t *testing.T) {
			r := keeperLeaderWorker(t)
			r.feed(t, orchLeader, false, said("launch checks"))
			if _, err := r.team(t, orchLeader, spawn(pb.SessionRole_SESSION_ROLE_WORKER, "lint", "")); err != nil {
				t.Fatal(err)
			}
			launch := r.turns(t, orchLeader)[0]
			if len(launch.LaunchedWorkers) != 1 || launch.LaunchedWorkers[0].SessionId != "claude:s3" {
				t.Errorf("no launch notice: %v", launch)
			}
			if busy {
				orchStatus(r, t, orchLeader, pb.HostStatus_HOST_STATUS_WORKING)
			} else {
				r.feed(t, orchLeader, false, answered("waiting")...)
				if !r.sum(orchLeader).WaitingForWorkers {
					t.Error("idle while children still working")
				}
			}
			long := strings.Repeat("long", 1400) + "tail"
			orchAnswer(r, t, orchWorker, long)
			orchAnswer(r, t, "claude:s3", "lint clean")
			orchDispatch(r.Hub)
			m := orchSent(t, r.d)
			if m.Session.SessionId != orchLeader || m.Delivery != "after_turn" || m.ClientMsgId == "" || !strings.Contains(m.Text, "lint clean") || !strings.Contains(m.Text, "team result") || strings.Contains(m.Text, "tail") {
				t.Fatalf("bad batch %v", m)
			}
			if busy {
				r.feed(t, orchLeader, false, answered("before wake")...)
			}
			r.feed(t, orchLeader, false, said(m.Text))
			wake := r.turns(t, orchLeader)[1]
			if !wake.FromTeam || len(wake.WorkerNotices) != 2 {
				t.Fatalf("missing typed notices: %v", wake)
			}
			for _, n := range wake.WorkerNotices {
				if n.Outcome != pb.WorkerOutcome_WORKER_OUTCOME_DONE || n.AtMs == 0 || n.Worker == nil || n.Worker.SessionId == "claude:s3" && n.LaunchTurnId != launch.TurnId {
					t.Errorf("bad notice %v", n)
				}
			}
			reply, err := r.team(t, orchLeader, &pb.TeamRequest{Op: &pb.TeamRequest_Result{Result: orchWorker}})
			if err != nil || reply.GetMessage() != long {
				t.Errorf("full result: %v", err)
			}
			for _, id := range []string{orchWorker, "claude:s3", orchLeader} {
				orchStatus(r, t, id, pb.HostStatus_HOST_STATUS_IDLE)
			}
			if r.sum(orchLeader).WaitingForWorkers || len(r.d.sends) > 0 {
				t.Error("still waiting or duplicate batch")
			}
		})
	}
}

func TestOrch3WakeRescan(t *testing.T) {
	r := keeperLeaderWorker(t)
	orchAnswer(r, t, orchWorker, "persisted")
	if _, err := r.store.db.Exec("DELETE FROM outbox WHERE kind='wake'"); err != nil {
		t.Fatal(err)
	}
	h := afterCommandRestart(t, r.testHub)
	d := h.connectWith(t, effectDaemon)
	r.reportAll(t, d)
	waitFor(t, "online", func() bool {
		return h.fleet.session(r.skey(orchLeader)).GetState() != pb.SessionState_SESSION_STATE_OFFLINE
	})
	orchDispatch(h.Hub)
	m := orchSent(t, d)
	if m.EffectId == "" || !strings.Contains(m.Text, "persisted") {
		t.Fatalf("wake %v", m)
	}
	waitFor(t, "receipt", func() bool {
		var n int
		return h.store.db.QueryRow("SELECT count(*) FROM outbox WHERE kind='send'").Scan(&n) == nil && n == 0
	})
	again := afterCommandRestart(t, h)
	peer := again.connect(t)
	r.reportAll(t, peer)
	orchDispatch(again.Hub)
	var n int
	if err := again.store.db.QueryRow("SELECT count(*) FROM outbox WHERE kind IN ('send','wake')").Scan(&n); err != nil || n != 0 || len(peer.sends) > 0 {
		t.Fatalf("duplicate wake %d %v", n, err)
	}
}

func TestOrch3StopRecovery(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.d.mu.Lock()
	blocked, release := make(chan struct{}), make(chan struct{})
	prev := r.d.onRequest
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if e := req.GetEndSession(); e != nil && e.Session.SessionId == orchLeader {
			close(blocked)
			<-release
		}
		return prev(req)
	}
	r.d.mu.Unlock()
	done := make(chan error, 1)
	ref := proto.CloneOf(r.sum(orchLeader).Ref)
	go func() { done <- r.stopTeam(ref) }()
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("no parent stop")
	}
	orchAnswer(r, t, orchWorker, "late result")
	h := afterCommandRestart(t, r.testHub)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	d := h.connect(t)
	ended := make(chan *pb.EndSession, 4)
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if e := req.GetEndSession(); e != nil {
			ended <- e
			return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	r.reportAll(t, d)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go h.runOutbox(ctx)
	select {
	case e := <-ended:
		if e.Session.SessionId != orchLeader || !e.Force {
			t.Errorf("repeated acknowledged child: %v", e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("lost cascade on restart")
	}
	var state string
	if err := h.store.db.QueryRow("SELECT delivery FROM worker_delivery WHERE worker=?", r.skey(orchWorker)).Scan(&state); err != nil || state != "void" || len(d.sends) > 0 {
		t.Errorf("late wake was not void: %s %v", state, err)
	}
}

func TestOrch3Notices(t *testing.T) {
	r := keeperLeaderWorker(t)
	workerCard(r, t, "notice")
	m := orchSent(t, r.d)
	prompt := said("provider prefixed the card")
	prompt.ClientMsgId = m.ClientMsgId
	r.feed(t, orchLeader, false, prompt)
	check := func(index int, want pb.WorkerOutcome) {
		t.Helper()
		got := r.turns(t, orchLeader)[index]
		if len(got.WorkerNotices) != 1 || got.WorkerNotices[0].Outcome != want || !got.FromTeam {
			t.Errorf("bad notice %v", got)
		}
	}
	check(0, pb.WorkerOutcome_WORKER_OUTCOME_NEEDS_YOU)
	if _, err := r.team(t, orchWorker, &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "need help"}}}); err != nil {
		t.Fatal(err)
	}
	r.feed(t, orchLeader, false, said(orchSent(t, r.d).Text))
	check(1, pb.WorkerOutcome_WORKER_OUTCOME_NEEDS_YOU)
	r.feed(t, orchWorker, false, said("check"), &pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, NoticeKind: "api_error", Text: "quota", TurnEnd: true})
	orchDispatch(r.Hub)
	r.feed(t, orchLeader, false, said(orchSent(t, r.d).Text))
	check(2, pb.WorkerOutcome_WORKER_OUTCOME_FAILED)
}
