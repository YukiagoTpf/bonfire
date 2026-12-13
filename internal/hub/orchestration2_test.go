package hub

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Seed the hub side of a launch before the fake daemon reports its state.
func (h *Hub) seedTeamMember(key string, role pb.SessionRole, parent string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessionLocked(splitKey(key))
	s.sum.Role = role
	if parent != "" {
		s.sum.Parent = splitKey(parent)
	}
}

func TestOrch2RelationBeforeDispatch(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.d.mu.Lock()
	previous := r.d.onRequest
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if req.GetStartSession() != nil {
			var parent string
			var role int
			err := r.store.db.QueryRow(`SELECT r.parent_key,r.role FROM team_relations r JOIN outbox o ON r.id=o.id
 JOIN commands c ON c.id=o.command_id WHERE c.status='pending' AND o.kind='start' AND r.child_key IS NULL`).Scan(&parent, &role)
			if err != nil || parent != r.skey("claude:s1") || role != int(pb.SessionRole_SESSION_ROLE_WORKER) {
				t.Errorf("missing committed relation: %v %s %d", err, parent, role)
			}
		}
		return previous(req)
	}
	r.d.mu.Unlock()
	if _, err := r.team(t, "claude:s1", spawn(pb.SessionRole_SESSION_ROLE_WORKER, "docs", "")); err != nil {
		t.Fatal(err)
	}
	h := afterCommandRestart(t, r.testHub)
	d := h.connect(t)
	d.send(t, reportIn("runtime", &pb.DaemonSession{SessionId: "claude:s1", Title: "reconnected", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "new report", func() bool { return h.fleet.session(r.skey("claude:s1")).GetTitle() == "reconnected" })
	key := r.skey("claude:s3")
	if s := h.fleet.session(key); s == nil || !running(s) || s.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.Parent.GetSessionId() != "claude:s1" {
		t.Fatalf("lost unreported worker: %v", s)
	}
	d.send(t, reportIn("runtime", &pb.DaemonSession{SessionId: "claude:s3", Title: "seen", TeamRole: pb.SessionRole_SESSION_ROLE_KEEPER, TeamParentPane: "bad", ParentSessionId: "wrong", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "worker report", func() bool { return h.fleet.session(key).GetTitle() == "seen" })
	if s := h.fleet.session(key); s.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.Parent.GetSessionId() != "claude:s1" {
		t.Fatalf("daemon overrode relation: %v", s)
	}
}

func TestOrch2ConflictingLaunchReply(t *testing.T) {
	r := keeperLeaderWorker(t)
	before := r.sum("claude:s1")
	r.d.mu.Lock()
	r.d.onRequest = func(*pb.Envelope) (*pb.Envelope, error) {
		return sessionStartReply(before), nil
	}
	r.d.mu.Unlock()
	if _, err := r.team(t, "claude:s1", spawn(pb.SessionRole_SESSION_ROLE_WORKER, "docs", "")); code(err) != "conflict" {
		t.Fatalf("launch reused Leader id: %v", err)
	}
	if s := r.sum("claude:s1"); s.Role != before.Role || !proto.Equal(s.Parent, before.Parent) {
		t.Fatalf("replaced Leader: %v", s)
	}
}

func TestOrch2QueuedWorkerRechecksLeader(t *testing.T) {
	r := keeperLeaderWorker(t)
	key := r.skey("claude:s1")
	// Admit the command, then end the parent while the daemon is still
	// waiting for its first opportunity to handle this start.
	r.mu.Lock()
	env := r.Hub.envs[r.dev.ID+"/runtime"]
	env.Caps = append(env.Caps, protocol.EnvCapTeamLimits)
	tr := &transition{command: command{ID: commandID("start", "owner", "queued"), Kind: "start", Key: "owner"}}
	err := r.prepareWorkerLocked(tr, &pb.StartSession{MachineId: r.dev.ID, EnvId: "runtime", Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentSessionId: "claude:s1"})
	if err == nil {
		err = tr.finishLocked(r.Hub, nil, nil)
	}
	r.sessions[key].sum.DoneAtMs = r.now().UnixMilli()
	r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.executeCommand("start", "owner", "queued", func(*transition) error { return invalidf("unexpected admission") })
	if code(err) != protocol.CodeInvalid || len(r.starts) != 0 {
		t.Fatalf("started under a finished Leader: %v, %d starts", err, len(r.starts))
	}
}

func TestOrch2OwnerWorker(t *testing.T) {
	r := keeperLeaderWorker(t)
	hello := func(m *pb.ClientHello) { m.Capabilities = append(m.Capabilities, "user_workers") }
	owner, w := r.clientWith(t, ledgerOwner, hello)
	if !protocol.HasCap(w.Capabilities, "user_workers") {
		t.Error("missing user_workers")
	}
	limited, lw := r.clientWith(t, pb.DeviceRole_DEVICE_ROLE_LIMITED, hello)
	if protocol.HasCap(lw.Capabilities, "user_workers") {
		t.Error("limited client negotiated Workers")
	}
	leader := r.sum("claude:s1")
	file := &pb.Attachment{BlobId: "0123456789abcdef0123456789abcdef", Name: "notes.txt"}
	start := func(c *fakeClient, parent, id string) (*pb.SessionSummary, error) {
		rep, err := c.call(t, appStart(&pb.StartSession{MachineId: r.dev.ID, EnvId: "runtime", ParentSessionId: parent, Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: "ignored", RequestId: id, Prompt: "unit tests", Attachments: []*pb.Attachment{file}}))
		return rep.GetSessionSummary(), err
	}
	for _, tc := range []struct {
		c            *fakeClient
		parent, code string
	}{
		{limited, "claude:s1", protocol.CodeForbidden}, {r.client(t, ledgerOwner), "claude:s1", protocol.CodeUnsupported},
		{owner, "claude:s1", protocol.CodeUnsupported},
		{owner, "absent", protocol.CodeNotFound}, {owner, "claude:s2", protocol.CodeInvalid},
	} {
		if _, err := start(tc.c, tc.parent, ""); code(err) != tc.code {
			t.Errorf("parent %s: %v want %s", tc.parent, err, tc.code)
		}
	}
	if len(r.starts) != 0 {
		t.Fatalf("forwarded %d refused starts", len(r.starts))
	}
	r.mu.Lock()
	env := r.Hub.envs[r.dev.ID+"/runtime"]
	env.Caps = append(env.Caps, "team_limits")
	r.mu.Unlock()
	worker, err := start(owner, "claude:s1", "same")
	if err != nil || worker.GetRole() != pb.SessionRole_SESSION_ROLE_WORKER || !worker.GetUserDriven() || !proto.Equal(worker.Parent, leader.Ref) {
		t.Fatalf("worker %v %v", worker, err)
	}
	if m := <-r.starts; m.Cwd != leader.Cwd || m.Launcher != leader.Launcher || m.ParentPaneId != "claude:s1" || !m.DeferFirstMessage || len(m.Attachments) != 1 || !proto.Equal(m.Attachments[0], file) || m.Prompt != "" || m.ParentSessionId != "" {
		t.Fatalf("worker launch: %v", m)
	}
	if m := <-r.d.sends; m.Text != "unit tests" || !proto.Equal(m.Session, worker.Ref) || len(m.Attachments) != 1 || !proto.Equal(m.Attachments[0], file) {
		t.Fatalf("first message: %v", m)
	}
	again, err := start(owner, "claude:s1", "same")
	if err != nil || !proto.Equal(worker, again) || len(r.starts) != 0 || len(r.d.sends) != 0 || r.sum("claude:s1").Team.GetWorkers() != 2 {
		t.Fatal("retry or counts")
	}
	if _, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: worker.Ref.SessionId, Text: "and docs"}}}); err != nil {
		t.Fatal(err)
	}
	<-r.d.sends
	if _, err := r.team(t, worker.Ref.SessionId, &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "input"}}}); err != nil {
		t.Fatal(err)
	}
	if m := <-r.d.sends; !proto.Equal(m.Session, leader.Ref) {
		t.Errorf("escalation sent to %v", m.Session)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING})
	waitFor(t, "leader ended", func() bool { return !running(r.sum("claude:s1")) })
	if _, err := start(owner, "claude:s1", "ended"); code(err) != protocol.CodeInvalid {
		t.Fatalf("dead leader: %v", err)
	}
}

func TestOrch2CardAndWaitRestart(t *testing.T) {
	r := keeperLeaderWorker(t)
	workerCard(r, t, "restart-card")
	waitFor(t, "told", func() bool { return len(r.d.sends) > 0 })
	caller, child := r.skey("claude:s1"), r.skey("claude:s2")
	r.mu.Lock()
	s := r.sessions[child]
	s.sum.LastTurnEndedAtMs = r.now().UnixMilli()
	s.sum.HostStatus = pb.HostStatus_HOST_STATUS_IDLE
	r.publishLocked([]proto.Message{s.sum}, nil)
	r.mu.Unlock()
	if reply, err := r.teamWait(t.Context(), caller, &pb.TeamWait{TimeoutS: 1}); err != nil || reply.TimedOut {
		t.Fatalf("wait %v %v", reply, err)
	}
	r.clock.add(defaultEscalateAfter - time.Second)
	h := afterCommandRestart(t, r.testHub)
	h.now = r.clock.now
	h.teamSweep()
	if got := h.fleet.ix("restart-card").HandledBy.GetSessionId(); got != "claude:s1" {
		t.Fatalf("early handoff to %s", got)
	}
	r.clock.add(time.Second)
	h.teamSweep()
	if got := h.fleet.ix("restart-card").HandledBy.GetSessionId(); got != "claude:k" {
		t.Errorf("clock restarted, handler %s", got)
	}
	if reply, err := h.teamWait(t.Context(), caller, &pb.TeamWait{TimeoutS: 1}); err != nil || !reply.TimedOut {
		t.Fatalf("wait repeated %v %v", reply, err)
	}
}

func TestOrch2EndAfterRestart(t *testing.T) {
	r := keeperLeaderWorker(t)
	if _, err := r.teamDone(r.skey("claude:s1"), &pb.TeamDone{}); err != nil {
		t.Fatal(err)
	}
	// Isolate the idle deadline. A crash before the child's acknowledgement
	// must replay that child too (covered by TestOrch3StopRecovery).
	waitFor(t, "durable child stop", func() bool {
		var n int
		return r.store.db.QueryRow("SELECT count(*) FROM commands WHERE kind='done-children' AND status='done'").Scan(&n) == nil && n == 1
	})
	if len(r.ends) != 1 {
		t.Fatalf("expected a single child stop, got %d", len(r.ends))
	}
	if e := <-r.ends; e.Session.SessionId != "claude:s2" || !e.Force {
		t.Fatalf("child end: %v", e)
	}
	h := afterCommandRestart(t, r.testHub)
	h.now = r.clock.now
	d := h.connect(t)
	ended := make(chan *pb.EndSession, 4)
	d.mu.Lock()
	d.onRequest = func(m *pb.Envelope) (*pb.Envelope, error) {
		if e := m.GetEndSession(); e != nil {
			ended <- e
		}
		return nil, nil
	}
	d.mu.Unlock()
	r.reportAll(t, d)
	waitFor(t, "online", func() bool {
		return h.fleet.session(r.skey("claude:s1")).GetState() != pb.SessionState_SESSION_STATE_OFFLINE
	})
	r.clock.add(time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go h.Run(ctx)
	select {
	case m := <-ended:
		if m.Session.SessionId != "claude:s1" || m.Force {
			t.Fatalf("end: %v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("done Leader left running")
	}
}

// Simulate upgrading a hub whose open cards and done sessions predate
// timer rows. The original timestamps are the only surviving anchors.
func TestOrch2UpgradeTimers(t *testing.T) {
	r := keeperLeaderWorker(t)
	workerCard(r, t, "upgrade")
	waitFor(t, "card", func() bool { return len(r.d.sends) > 0 })
	if _, err := r.teamDone(r.skey("claude:s1"), &pb.TeamDone{}); err != nil {
		t.Fatal(err)
	}
	old := reloadHub(t, r.store).store
	if _, err := old.db.Exec(`DELETE FROM meta WHERE key='team_timers_v1';
 DELETE FROM outbox WHERE kind IN ('handoff','end-idle');
 DELETE FROM commands WHERE kind IN ('handoff','end-idle');
 DROP TABLE team_relations; DROP TABLE team_wait;`); err != nil {
		t.Fatal(err)
	}
	h := reloadHub(t, old)
	for _, kind := range []string{"handoff", "end-idle"} {
		rows, err := h.store.timers(kind)
		if err != nil || len(rows) != 1 {
			t.Errorf("upgraded %s: %v %v", kind, rows, err)
		}
	}
}

func TestOrch2PushRestart(t *testing.T) {
	r := newPushRig(t, nil)
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native", Interaction: &pb.Interaction{Id: "held", Session: &pb.SessionRef{SessionId: "unknown"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK, Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "pick"}}}}},
	}}})
	waitFor(t, "held", func() bool { return r.fleet.ix("held") != nil })
	h := afterCommandRestart(t, r.testHub)
	h.now = r.clock.now
	fs := &fakeSender{gone: map[string]bool{}}
	h.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.clock.add(59 * time.Second)
	go h.runPusher(ctx)
	time.Sleep(150 * time.Millisecond)
	if len(fs.kinds()) != 0 {
		t.Fatal("early push")
	}
	r.clock.add(time.Second)
	waitFor(t, "one recovered push", func() bool { return len(fs.kinds()) == 1 })
	if fs.last().Data["ix"] != "held" {
		t.Fatal("wrong card")
	}
	cancel()
	h2 := afterCommandRestart(t, h)
	h2.now = r.clock.now
	h2.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	go h2.runPusher(t.Context())
	r.clock.add(time.Minute)
	time.Sleep(300 * time.Millisecond)
	if len(fs.kinds()) != 1 {
		t.Fatal("push repeated")
	}
}
