package hub

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func taskOwner(t *testing.T, r *teamRig) *fakeClient {
	t.Helper()
	c, w := r.clientWith(t, ledgerOwner, func(m *pb.ClientHello) {
		m.Capabilities = append(m.Capabilities, "user_leaders", "task_groups")
	})
	if !slices.Contains(w.Capabilities, "task_groups") {
		t.Error("task_groups not negotiated")
	}
	return c
}

func finishRequest(m *pb.Finish) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_Finish{Finish: m}}
}

func TestOrch3Group(t *testing.T) {
	r := keeperLeaderWorker(t)
	owner := taskOwner(t, r)
	leader := r.sum(orchLeader)
	taskID := leader.TaskId
	if taskID == "" || r.sum(orchWorker).TaskId != taskID {
		t.Fatal("missing Leader or Worker task")
	}
	start := &pb.StartSession{MachineId: r.dev.ID, EnvId: "native", Cwd: "/home/me/other", Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskId: taskID, Prompt: "review"}
	if _, err := owner.call(t, appStart(start)); err == nil {
		t.Fatal("joined in another project")
	}
	start.Cwd = "/home/me/proj"
	legacy, _ := r.clientWith(t, ledgerOwner, userLeadersHello)
	if _, err := legacy.call(t, appStart(start)); err == nil {
		t.Fatal("unnegotiated join")
	}
	rep, err := owner.call(t, appStart(start))
	if err != nil || rep.GetSessionSummary().GetTaskId() != taskID {
		t.Fatalf("join %v %v", rep, err)
	}
	id := rep.GetSessionSummary().Ref.SessionId
	orchStatus(r, t, id, pb.HostStatus_HOST_STATUS_IDLE)
	op := spawn(pb.SessionRole_SESSION_ROLE_LEADER, "peer", "review")
	op.GetSpawn().TaskId = taskID
	peer, err := r.team(t, "claude:k", op)
	if err != nil {
		t.Fatal(err)
	}
	key := peer.Members[0].Ref.SessionId
	orchStatus(r, t, key, pb.HostStatus_HOST_STATUS_IDLE)
	h := afterCommandRestart(t, r.testHub)
	group := h.ledger.tasks[taskID]
	if group == nil || group.LeaderSessionId != r.skey(orchLeader) || !slices.Equal(group.LeaderSessionIds, []string{group.LeaderSessionId, r.skey(id), r.skey(key)}) || h.findTaskLocked(r.skey(id)) != group {
		t.Fatalf("persisted group %v", group)
	}
	fin := &pb.Finish{Session: r.sum(id).Ref, RequestId: "peer"}
	if res, err := owner.call(t, finishRequest(fin)); err != nil || res.GetFinishResult() == nil || len(res.GetFinishResult().Running) != 0 {
		t.Fatalf("peer close %v %v", res, err)
	}
	if len(r.ends) != 1 || (<-r.ends).Force || r.sum(id).FinishedAtMs == 0 || r.sum(orchLeader).FinishedAtMs != 0 {
		t.Fatal("peer scope or force")
	}
	orchStatus(r, t, id, pb.HostStatus_HOST_STATUS_NOT_RUNNING)
	r.Hub.mu.Lock()
	state := r.ledger.tasks[taskID].State
	r.Hub.mu.Unlock()
	if taskFinished(state) {
		t.Fatal("one Leader closed the group")
	}
}

func TestOrch3FinishTask(t *testing.T) {
	r := keeperLeaderWorker(t)
	owner := taskOwner(t, r)
	id := r.sum(orchLeader).TaskId
	m := &pb.Finish{TaskId: id, RequestId: "check"}
	res, err := owner.call(t, finishRequest(m))
	busy := res.GetFinishResult().GetRunning()
	if err != nil || len(busy) != 1 || !proto.Equal(busy[0], r.sum(orchWorker).Ref) || len(r.ends) != 0 {
		t.Fatalf("preflight %v %v", res, err)
	}
	m.RequestId, m.Confirm = "confirm", true
	for range 2 {
		res, err = owner.call(t, finishRequest(m))
		if err != nil || res.GetFinishResult() == nil || len(res.GetFinishResult().Running) != 0 {
			t.Fatalf("finish %v %v", res, err)
		}
	}
	if len(r.ends) != 2 {
		t.Fatalf("end count %d", len(r.ends))
	}
	for _, who := range []string{orchWorker, orchLeader} {
		e := <-r.ends
		if e.Session.SessionId != who || !e.Force || r.sum(who).FinishedAtMs == 0 || r.sum(who).ArchivedAtMs == 0 {
			t.Errorf("finish %v %v", e, r.sum(who))
		}
	}
	if _, err := r.team(t, orchLeader, spawn(pb.SessionRole_SESSION_ROLE_WORKER, "late", "")); err == nil {
		t.Error("finished Leader started a Worker before the next report")
	}
	h := afterCommandRestart(t, r.testHub)
	if h.ledger.tasks[id].GetState() != pb.TaskState_TASK_STATE_DONE || h.sessions[r.skey(orchLeader)].sum.FinishedAtMs == 0 {
		t.Fatal("missing persisted finish")
	}
}

func TestOrch3AutoFinish(t *testing.T) {
	for _, tc := range []string{"settled", "taken", "new-turn", "unread"} {
		t.Run(tc, func(t *testing.T) {
			r := keeperLeaderWorker(t)
			orchAnswer(r, t, orchWorker, "checked")
			orchDispatch(r.Hub)
			m := orchSent(t, r.d)
			orchStatus(r, t, orchWorker, pb.HostStatus_HOST_STATUS_IDLE)
			if tc != "unread" {
				r.feed(t, orchLeader, false, said(m.Text))
			}
			if tc == "taken" {
				if err := r.takeOver(r.sum(orchWorker).Ref); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "new-turn" {
				r.feed(t, orchWorker, false, said("again"))
			}
			r.clock.add(5*time.Minute - time.Second)
			orchDispatch(r.Hub)
			if len(r.ends) > 0 {
				t.Fatal("early auto-finish")
			}
			r.clock.add(time.Second)
			orchDispatch(r.Hub)
			if tc == "settled" {
				waitFor(t, "read Worker auto-finished", func() bool { return r.sum(orchWorker).FinishedAtMs > 0 })
				if a := r.sum(orchWorker).Attention; a != pb.Attention_ATTENTION_ARCHIVED {
					t.Errorf("finished Worker still in team: %s", a)
				}
				if err := r.takeOver(r.sum(orchWorker).Ref); err == nil {
					t.Error("took over a Worker that already finished")
				}
				if len(r.ends) != 1 {
					t.Fatalf("close count %d", len(r.ends))
				}
				if e := <-r.ends; e.Force || !e.OnlyIfIdle || e.Session.SessionId != orchWorker {
					t.Fatal(e)
				}
			} else {
				var n int
				if err := r.store.db.QueryRow("SELECT count(*) FROM outbox WHERE kind='stop'").Scan(&n); err != nil || n != 0 || len(r.ends) != 0 || r.sum(orchWorker).FinishedAtMs != 0 {
					t.Fatalf("unsafe auto-finish %d %v", n, err)
				}
			}
		})
	}
}

func TestOrch3FinishResume(t *testing.T) {
	r := keeperLeaderWorker(t)
	owner := taskOwner(t, r)
	task := r.sum(orchLeader).TaskId
	if _, err := owner.call(t, finishRequest(&pb.Finish{TaskId: task, Confirm: true, RequestId: "all"})); err != nil {
		t.Fatal(err)
	}
	r.ended(t, orchWorker)
	r.ended(t, orchLeader)
	r.resume(t, owner, orchLeader)
	orchStatus(r, t, orchLeader, pb.HostStatus_HOST_STATUS_WORKING)
	if l := r.sum(orchLeader); l.TaskId != task || l.FinishedAtMs != 0 || l.ArchivedAtMs != 0 || r.sum(orchWorker).FinishedAtMs == 0 {
		t.Fatalf("bad resumed group %v", l)
	}
	r.Hub.mu.Lock()
	state := r.ledger.tasks[task].State
	r.Hub.mu.Unlock()
	if state != pb.TaskState_TASK_STATE_WORKING {
		t.Fatalf("resume did not reopen task: %v", state)
	}
}

func TestOrch3LongResultAndRestart(t *testing.T) {
	r := keeperLeaderWorker(t)
	long := strings.Repeat("result", 500)
	orchAnswer(r, t, orchWorker, long)
	orchDispatch(r.Hub)
	msg := orchSent(t, r.d)
	orchStatus(r, t, orchWorker, pb.HostStatus_HOST_STATUS_IDLE)
	r.feed(t, orchLeader, false, said(msg.Text))
	r.clock.add(6 * time.Minute)
	orchDispatch(r.Hub)
	if timers, err := r.store.timers("auto-finish"); err != nil || len(timers) != 0 || len(r.ends) > 0 {
		t.Fatalf("preview closed Worker %v %v", timers, err)
	}
	rep, err := r.team(t, orchLeader, &pb.TeamRequest{Op: &pb.TeamRequest_Result{Result: orchWorker}})
	if err != nil || rep.GetMessage() != long {
		t.Fatal("result tool", err)
	}
	h := afterCommandRestart(t, r.testHub)
	h.now = r.clock.now
	d := h.connect(t)
	ended := make(chan *pb.EndSession, 2)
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
	waitFor(t, "online", func() bool {
		return h.fleet.session(r.skey(orchWorker)).GetState() != pb.SessionState_SESSION_STATE_OFFLINE
	})
	r.clock.add(5 * time.Minute)
	orchDispatch(h.Hub)
	waitFor(t, "restored auto-finish", func() bool { return h.fleet.session(r.skey(orchWorker)).GetFinishedAtMs() != 0 })
	if len(ended) != 1 || !(<-ended).OnlyIfIdle {
		t.Fatal("missing gentle close")
	}
}

func TestOrch3LaunchRewrite(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.feed(t, orchLeader, false, said("check"))
	if _, err := r.team(t, orchLeader, spawn(pb.SessionRole_SESSION_ROLE_WORKER, "lint", "")); err != nil {
		t.Fatal(err)
	}
	r.feed(t, orchLeader, true, said("check"))
	if len(r.turns(t, orchLeader)[0].LaunchedWorkers) != 1 {
		t.Fatal("rewriting the same turn dropped its launch")
	}
}

func TestOrch3FinishFailure(t *testing.T) {
	r := keeperLeaderWorker(t)
	owner := taskOwner(t, r)
	task := r.sum(orchLeader).TaskId
	r.d.mu.Lock()
	prev := r.d.onRequest
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if e := req.GetEndSession(); e != nil && e.Session.SessionId == orchLeader {
			return nil, invalidf("refused")
		}
		return prev(req)
	}
	r.d.mu.Unlock()
	if _, err := owner.call(t, finishRequest(&pb.Finish{TaskId: task, Confirm: true, RequestId: "finish"})); err == nil {
		t.Fatal("lost failure")
	}
	h := afterCommandRestart(t, r.testHub)
	if h.sessions[r.skey(orchWorker)].sum.FinishedAtMs == 0 || h.sessions[r.skey(orchLeader)].sum.FinishedAtMs != 0 || taskFinished(h.ledger.tasks[task].State) {
		t.Fatal("wrong partial result")
	}
}
