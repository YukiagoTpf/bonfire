package hub

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// teamRig is a hub with one machine that starts and ends sessions for
// teams, and reports them all on every change.
type teamRig struct {
	*testHub
	d      *fakeDaemon
	rmu    sync.Mutex
	n      int
	report map[string]*pb.DaemonSession
	// Where each session runs: "native" unless the hub started it, which
	// is in the runtime environment.
	envs   map[string]string
	starts chan *pb.StartSession
	ends   chan *pb.EndSession
	// The cursor of each session's last items report (feed).
	cursors map[string]int
}

func newTeamRig(t *testing.T) *teamRig {
	t.Helper()
	th := newTestHub(t)
	th.answerers = 1
	r := &teamRig{testHub: th, report: map[string]*pb.DaemonSession{}, envs: map[string]string{},
		starts: make(chan *pb.StartSession, 16), ends: make(chan *pb.EndSession, 16)}
	r.d = th.connect(t)
	r.d.mu.Lock()
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		switch {
		case req.GetStartSession() != nil:
			m := req.GetStartSession()
			r.rmu.Lock()
			r.n++
			id := fmt.Sprintf("claude:s%d", r.n)
			r.envs[id] = m.EnvId
			r.rmu.Unlock()
			r.starts <- m
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
				Ref: &pb.SessionRef{EnvId: m.EnvId, SessionId: id}, Agent: "claude", Cwd: m.Cwd,
				HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			}}}, nil
		case req.GetEndSession() != nil:
			r.ends <- req.GetEndSession()
			return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
		}
		return nil, nil
	}
	r.d.mu.Unlock()
	return r
}

// envOf is the environment a session runs in.
func (r *teamRig) envOf(id string) string {
	r.rmu.Lock()
	defer r.rmu.Unlock()
	if env := r.envs[id]; env != "" {
		return env
	}
	return "native"
}

// skey is the session's key where it runs.
func (r *teamRig) skey(id string) string { return r.dev.ID + "/" + r.envOf(id) + "/" + id }

// put reports a session as the daemon sees it, with all the others, each
// environment with its own.
func (r *teamRig) put(t *testing.T, ds *pb.DaemonSession) {
	t.Helper()
	r.rmu.Lock()
	if ds.RenamedFrom != "" && r.envs[ds.RenamedFrom] != "" {
		r.envs[ds.SessionId] = r.envs[ds.RenamedFrom]
	}
	if ds.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		delete(r.report, ds.SessionId)
	} else {
		r.report[ds.SessionId] = ds
	}
	r.rmu.Unlock()
	r.reportAll(t, r.d)
}

// follows has a session reported where another one runs: the same
// environment, as the pane it takes over.
func (r *teamRig) follows(old, id string) {
	r.rmu.Lock()
	defer r.rmu.Unlock()
	if env := r.envs[old]; env != "" {
		r.envs[id] = env
	}
}

// reportAll has the daemon report every session it holds.
func (r *teamRig) reportAll(t *testing.T, d *fakeDaemon) {
	t.Helper()
	r.rmu.Lock()
	byEnv := map[string][]*pb.DaemonSession{}
	envs := []string{"native", "runtime"}
	for id, env := range r.envs {
		if !slices.Contains(envs, env) {
			envs = append(envs, env)
		}
		if s := r.report[id]; s != nil {
			byEnv[env] = append(byEnv[env], proto.Clone(s).(*pb.DaemonSession))
		}
	}
	for id, s := range r.report {
		if r.envs[id] == "" {
			byEnv["native"] = append(byEnv["native"], proto.Clone(s).(*pb.DaemonSession))
		}
	}
	r.rmu.Unlock()
	for _, env := range envs {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: env, Sessions: byEnv[env]}}})
	}
}

func (r *teamRig) sum(id string) *pb.SessionSummary {
	r.Hub.mu.Lock()
	defer r.Hub.mu.Unlock()
	if s := r.sessions[r.skey(id)]; s != nil {
		return proto.Clone(s.sum).(*pb.SessionSummary)
	}
	return nil
}

func (r *teamRig) setRole(t *testing.T, id string, role pb.SessionRole) {
	t.Helper()
	r.Hub.mu.Lock()
	defer r.Hub.mu.Unlock()
	r.sessions[r.skey(id)].sum.Role = role
}

// team asks the hub as an agent in session id.
func (r *teamRig) team(t *testing.T, id string, op *pb.TeamRequest) (*pb.TeamReply, error) {
	t.Helper()
	op.EnvId, op.SessionId = r.envOf(id), id
	reply, err := r.d.conn.Call(context.Background(), &pb.Envelope{Body: &pb.Envelope_TeamRequest{TeamRequest: op}})
	return reply.GetTeamReply(), err
}

func spawn(role pb.SessionRole, title, prompt string) *pb.TeamRequest {
	return &pb.TeamRequest{Op: &pb.TeamRequest_Spawn{Spawn: &pb.TeamSpawn{Role: role, Title: title, Prompt: prompt}}}
}

func code(err error) string { return protocol.CodeOf(err) }

// keeperLeaderWorker sets up claude:k (keeper), claude:s1 (its leader)
// and claude:s2 (the leader's worker), all idle in project proj.
func keeperLeaderWorker(t *testing.T) *teamRig {
	t.Helper()
	r := newTeamRig(t)
	seedProject(t, r.testHub, "native", "/home/me/proj", "")
	r.put(t, &pb.DaemonSession{SessionId: "claude:k", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "keeper", func() bool { return r.sum("claude:k") != nil })
	r.setRole(t, "claude:k", pb.SessionRole_SESSION_ROLE_KEEPER)

	rep, err := r.team(t, "claude:k", spawn(pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "写一个很长的解析器名字啊啊", "write the parser"))
	if err != nil {
		t.Fatal(err)
	}
	st := <-r.starts
	if st.Role != pb.SessionRole_SESSION_ROLE_LEADER || st.Workspace != "proj" || st.Cwd != "/home/me/proj" ||
		st.Launcher != "claude" || st.ParentPaneId != "" || st.TaskTitle != "写一个很长的解析器名字啊" || st.Prompt != "write the parser" {
		t.Fatalf("leader start %v", st)
	}
	if rep.Members[0].Ref.SessionId != "claude:s1" || rep.Members[0].Role != pb.SessionRole_SESSION_ROLE_LEADER {
		t.Fatalf("spawn reply %v", rep)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "leader pane", func() bool { return r.sum("claude:s1").GetPaneId() == "w1:p2" })

	if _, err := r.team(t, "claude:s1", spawn(pb.SessionRole_SESSION_ROLE_WORKER, "tests", "write tests")); err != nil {
		t.Fatal(err)
	}
	st = <-r.starts
	if st.Role != pb.SessionRole_SESSION_ROLE_WORKER || st.ParentPaneId != "w1:p2" || st.TaskTitle != "tests" {
		t.Fatalf("worker start %v", st)
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:s2" || m.Text != "write tests" {
		t.Fatalf("worker task %v", m)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s2", Agent: "claude", Cwd: "/home/me/proj", Title: "tests",
		WorkspaceName: "proj", PaneId: "w1:p3", HostStatus: pb.HostStatus_HOST_STATUS_WORKING})
	waitFor(t, "worker", func() bool { return r.sum("claude:s2").GetPaneId() == "w1:p3" })
	return r
}

func TestTeamSpawnRecordsTheTree(t *testing.T) {
	r := keeperLeaderWorker(t)
	k, l, w := r.sum("claude:k"), r.sum("claude:s1"), r.sum("claude:s2")
	if l.Role != pb.SessionRole_SESSION_ROLE_LEADER || l.Parent.GetSessionId() != "claude:k" {
		t.Fatalf("leader %v %v", l.Role, l.Parent)
	}
	if w.Role != pb.SessionRole_SESSION_ROLE_WORKER || w.Parent.GetSessionId() != "claude:s1" {
		t.Fatalf("worker %v %v", w.Role, w.Parent)
	}
	if !proto.Equal(k.Team, &pb.TeamCounts{Leaders: 1}) {
		t.Fatalf("keeper counts %v", k.Team)
	}
	if !proto.Equal(l.Team, &pb.TeamCounts{Workers: 1, Working: 1}) {
		t.Fatalf("leader counts %v", l.Team)
	}
	waitFor(t, "counts in the fleet", func() bool {
		s := r.fleet.session(r.skey("claude:s1"))
		return s != nil && s.Team.GetWorkers() == 1
	})

	// The tree survives a restart of the hub.
	h2 := reloadHub(t, r.store)
	if s := h2.sessions[r.skey("claude:s2")].sum; s.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.Parent.GetSessionId() != "claude:s1" {
		t.Fatalf("after restart %v %v", s.Role, s.Parent)
	}

	// And a new id (renamed_from).
	r.rmu.Lock()
	delete(r.report, "claude:s1")
	r.rmu.Unlock()
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1b", RenamedFrom: "claude:s1", Agent: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "renamed leader", func() bool {
		s := r.sum("claude:s1b")
		return s != nil && s.Role == pb.SessionRole_SESSION_ROLE_LEADER && s.Parent.GetSessionId() == "claude:k"
	})
	if p := r.sum("claude:s2").Parent.GetSessionId(); p != "claude:s1b" {
		t.Fatalf("worker's parent after the rename: %s", p)
	}
}

func TestTeamPermissions(t *testing.T) {
	r := keeperLeaderWorker(t)
	// A worker may ask for workers (its machine decides, [team]
	// allow_worker_spawn), in a split of its own pane; never for a leader.
	if _, err := r.team(t, "claude:s2", spawn(0, "", "more")); err != nil {
		t.Fatalf("worker spawn: %v", err)
	}
	if st := <-r.starts; st.Role != pb.SessionRole_SESSION_ROLE_WORKER || st.ParentPaneId != "w1:p3" {
		t.Fatalf("worker's worker start %v", st)
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:s3" || m.Text != "more" {
		t.Fatalf("worker's worker task %v", m)
	}
	if _, err := r.team(t, "claude:s2", spawn(pb.SessionRole_SESSION_ROLE_LEADER, "", "x")); code(err) != protocol.CodeForbidden {
		t.Fatalf("worker spawning a leader: %v", err)
	}
	// A keeper only leaders.
	if _, err := r.team(t, "claude:k", spawn(pb.SessionRole_SESSION_ROLE_WORKER, "", "x")); code(err) != protocol.CodeForbidden {
		t.Fatalf("keeper spawning a worker: %v", err)
	}
	// Only descendants: the worker may not message its leader, nor a
	// session on its own.
	r.put(t, &pb.DaemonSession{SessionId: "claude:solo", Agent: "claude", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "solo", func() bool { return r.sum("claude:solo") != nil })
	send := func(to string) *pb.TeamRequest {
		return &pb.TeamRequest{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: to, Text: "hi"}}}
	}
	for _, to := range []string{"claude:s1", "claude:solo"} {
		if _, err := r.team(t, "claude:s2", send(to)); code(err) != protocol.CodeForbidden {
			t.Fatalf("send to %s: %v", to, err)
		}
	}
	// The keeper may reach its grandchild, by title too.
	if _, err := r.team(t, "claude:k", send("tests")); err != nil {
		t.Fatal(err)
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:s2" || m.Text != "hi" {
		t.Fatalf("sent %v", m)
	}
	// Unknown callers get nothing.
	if _, err := r.team(t, "claude:nobody", &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}}); code(err) != protocol.CodeNotFound {
		t.Fatalf("unknown caller: %v", err)
	}
	st, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}})
	if err != nil || len(st.Members) != 1 || st.Members[0].PaneId != "w1:p3" || st.Members[0].Role != pb.SessionRole_SESSION_ROLE_WORKER {
		t.Fatalf("status %v %v", st, err)
	}
}

func TestTeamWait(t *testing.T) {
	r := keeperLeaderWorker(t)
	waitReq := func(until pb.TeamWaitUntil, secs uint32) *pb.TeamRequest {
		return &pb.TeamRequest{Op: &pb.TeamRequest_Wait{Wait: &pb.TeamWait{Until: until, TimeoutS: secs}}}
	}
	// Nothing happens: it times out.
	rep, err := r.team(t, "claude:s1", waitReq(pb.TeamWaitUntil_TEAM_WAIT_UNTIL_DONE, 1))
	if err != nil || !rep.TimedOut || len(rep.Members) != 1 {
		t.Fatalf("timeout %v %v", rep, err)
	}
	// A turn ends while it waits.
	got := make(chan *pb.TeamReply, 1)
	go func() {
		rep, err := r.team(t, "claude:s1", waitReq(pb.TeamWaitUntil_TEAM_WAIT_UNTIL_DONE, 10))
		if err != nil {
			t.Error(err)
		}
		got <- rep
	}()
	time.Sleep(100 * time.Millisecond)
	r.Hub.mu.Lock()
	s := r.sessions[r.skey("claude:s2")]
	s.sum.HostStatus, s.sum.LastTurnEndedAtMs = pb.HostStatus_HOST_STATUS_IDLE, r.clock.now().UnixMilli()
	r.publishLocked([]proto.Message{s.sum}, nil)
	r.Hub.mu.Unlock()
	if rep := <-got; rep.TimedOut || len(rep.Members) != 1 || !strings.Contains(rep.Message, "finished a turn") {
		t.Fatalf("done %v", rep)
	}
	// Told once: the same turn does not end a wait again.
	if rep, _ := r.team(t, "claude:s1", waitReq(pb.TeamWaitUntil_TEAM_WAIT_UNTIL_DONE, 1)); !rep.TimedOut {
		t.Fatalf("told twice %v", rep)
	}
	// A card ends a wait for needs.
	go func() {
		rep, _ := r.team(t, "claude:s1", waitReq(pb.TeamWaitUntil_TEAM_WAIT_UNTIL_NEEDS, 10))
		got <- rep
	}()
	time.Sleep(100 * time.Millisecond)
	workerCard(r, t, "ix_w")
	if rep := <-got; rep.TimedOut || len(rep.Members[0].Open) != 1 || !strings.Contains(rep.Message, "bonfire team answer ix_w") {
		t.Fatalf("needs %v", rep)
	}
}

func workerCard(r *teamRig, t *testing.T, id string) {
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: r.envOf("claude:s2"),
		Interaction: &pb.Interaction{
			Id: id, Session: &pb.SessionRef{SessionId: "claude:s2"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
			Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a color"}}}},
		},
	}}})
}

func TestWorkerCardsGoUpTheTeam(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.answerers = 0 // the leader answers even with no app around
	workerCard(r, t, "ix_w")
	waitFor(t, "card to the leader", func() bool {
		ix := r.fleet.ix("ix_w")
		return ix != nil && ix.HandledBy.GetSessionId() == "claude:s1"
	})
	// The idle leader is told in its input box.
	if m := <-r.d.sends; m.Session.SessionId != "claude:s1" || !strings.Contains(m.Text, "Worker tests 问：Pick a color") ||
		!strings.Contains(m.Text, "bonfire team answer ix_w") {
		t.Fatalf("told %v", m)
	}
	r.teamSweep()
	select {
	case m := <-r.d.sends:
		t.Fatalf("told twice: %v", m)
	default:
	}
	if w := r.sum("claude:s1").Team; w.GetWaiting() != 1 {
		t.Fatalf("leader counts %v", w)
	}

	// Nobody answers: the keeper gets it, then the user.
	r.clock.add(defaultEscalateAfter)
	r.teamSweep()
	waitFor(t, "card to the keeper", func() bool { return r.fleet.ix("ix_w").HandledBy.GetSessionId() == "claude:k" })
	if m := <-r.d.sends; m.Session.SessionId != "claude:k" {
		t.Fatalf("keeper told %v", m)
	}
	r.clock.add(defaultEscalateAfter)
	r.teamSweep()
	waitFor(t, "card to the user", func() bool { return r.fleet.ix("ix_w").HandledBy == nil })
	esc := r.sum("claude:k").Escalation
	if esc.GetInteractionId() != "ix_w" || esc.From.GetSessionId() != "claude:s2" || !strings.Contains(esc.Text, "Pick a color") {
		t.Fatalf("escalation %v", esc)
	}

	// Answered: the escalation goes.
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: r.envOf("claude:s2"), InteractionId: "ix_w", Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY,
	}}})
	waitFor(t, "escalation cleared", func() bool { return r.sum("claude:k").Escalation == nil })
}

func TestTeamAnswerAndEscalate(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", Agent: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p2", HostStatus: pb.HostStatus_HOST_STATUS_WORKING})
	waitFor(t, "busy leader", func() bool { return r.sum("claude:s1").HostStatus == pb.HostStatus_HOST_STATUS_WORKING })
	workerCard(r, t, "ix_1")
	waitFor(t, "card", func() bool { return r.fleet.ix("ix_1") != nil })
	// The leader passes it up to the keeper.
	rep, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{InteractionId: "ix_1"}}})
	if err != nil || !strings.Contains(rep.Message, "passed the card to") {
		t.Fatalf("escalate %v %v", rep, err)
	}
	waitFor(t, "card at the keeper", func() bool { return r.fleet.ix("ix_1").HandledBy.GetSessionId() == "claude:k" })
	<-r.d.sends // the idle keeper is told
	// The keeper answers it.
	if _, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Answer{Answer: &pb.TeamAnswer{InteractionId: "ix_1", Resolution: answer("Blue")}}}); err != nil {
		t.Fatal(err)
	}
	if got := <-r.d.resolves; got.InteractionId != "ix_1" {
		t.Fatalf("resolved %v", got)
	}
	if by := r.fleet.ix("ix_1").GetResolvedBy(); !strings.HasPrefix(by.GetDeviceName(), "Keeper") {
		t.Fatalf("resolved by %v", by)
	}
	// A plain question from the keeper goes to the user.
	if _, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "ship it?"}}}); err != nil {
		t.Fatal(err)
	}
	if e := r.sum("claude:k").Escalation; e.GetText() != "ship it?" || e.GetInteractionId() != "" {
		t.Fatalf("keeper escalation %v", e)
	}
	// The user writes to it: the question is answered.
	if _, err := r.sendMessage(&pb.SendMessage{Session: r.sum("claude:k").Ref, Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	<-r.d.sends
	r.answeredEscalation(r.skey("claude:k"))
	if e := r.sum("claude:k").Escalation; e != nil {
		t.Fatalf("escalation kept %v", e)
	}
	// The worker's own brief.
	rep, err = r.team(t, "claude:s2", &pb.TeamRequest{Op: &pb.TeamRequest_Brief{Brief: &pb.Brief{Goal: "tests", Now: "half"}}})
	if err != nil || r.sum("claude:s2").Brief.GetSource() != pb.BriefSource_BRIEF_SOURCE_AGENT || r.sum("claude:s2").Brief.GetNow() != "half" {
		t.Fatalf("brief %v %v", rep, err)
	}
}

func TestTeamDone(t *testing.T) {
	r := keeperLeaderWorker(t)
	rep, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Done{Done: &pb.TeamDone{Outcome: "parser merged"}}})
	if err != nil {
		t.Fatal(err)
	}
	if e := <-r.ends; e.Session.SessionId != "claude:s2" || !e.ClosePane {
		t.Fatalf("first end %v", e)
	}
	if e := <-r.ends; e.Session.SessionId != "claude:s1" || !e.ClosePane {
		t.Fatalf("leader end %v (%s)", e, rep.Message)
	}
	l := r.sum("claude:s1")
	if l.DoneAtMs == 0 || l.Brief.GetOutcome() != "parser merged" {
		t.Fatalf("done leader %v %v", l.DoneAtMs, l.Brief)
	}
	if k := r.sum("claude:k"); k.Team != nil {
		t.Fatalf("keeper counts a done leader: %v", k.Team)
	}
	// Only a leader is done.
	if _, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Done{Done: &pb.TeamDone{}}}); code(err) != protocol.CodeForbidden {
		t.Fatalf("keeper done: %v", err)
	}
}

func TestStopTeamAndTakeOver(t *testing.T) {
	r := keeperLeaderWorker(t)
	workerCard(r, t, "ix_t")
	waitFor(t, "card to the leader", func() bool { return r.fleet.ix("ix_t").GetHandledBy() != nil })
	<-r.d.sends
	if err := r.takeOver(r.sum("claude:s2").Ref); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "card to the user", func() bool { return r.fleet.ix("ix_t").HandledBy == nil })
	if !r.sum("claude:s2").TakenOver {
		t.Fatal("not taken over")
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:s1" || !strings.Contains(m.Text, "接管") {
		t.Fatalf("leader told %v", m)
	}
	if err := r.takeOver(r.sum("claude:s1").Ref); code(err) != protocol.CodeInvalid {
		t.Fatalf("taking over a leader: %v", err)
	}

	if err := r.stopTeam(r.sum("claude:s1").Ref); err != nil {
		t.Fatal(err)
	}
	// The worker is at work: it is ended anyway (force), with the leader.
	if e := <-r.ends; e.Session.SessionId != "claude:s2" || !e.Force || !e.ClosePane {
		t.Fatalf("first end %v", e)
	}
	if e := <-r.ends; e.Session.SessionId != "claude:s1" || !e.Force {
		t.Fatalf("second end %v", e)
	}
}

func TestAskKeeper(t *testing.T) {
	r := newTeamRig(t)
	if _, err := r.askKeeper(&pb.AskKeeper{Project: "proj", Text: "hi"}); code(err) != protocol.CodeInvalid {
		t.Fatalf("unknown project: %v", err)
	}
	seedProject(t, r.testHub, "native", "/home/me/proj", "")
	r.put(t, &pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, UpdatedAtMs: 5})
	waitFor(t, "session", func() bool { return r.sum("claude:a") != nil })

	rep, err := r.askKeeper(&pb.AskKeeper{Project: "proj", Text: "fix #20"})
	if err != nil || !rep.Started || rep.Keeper.GetRole() != pb.SessionRole_SESSION_ROLE_KEEPER {
		t.Fatalf("first ask %v %v", rep, err)
	}
	st := <-r.starts
	if st.Role != pb.SessionRole_SESSION_ROLE_KEEPER || st.Workspace != "proj" || st.TaskTitle != "Keeper" ||
		st.Cwd != "/home/me/proj" || st.Launcher != "claude" || st.Prompt != "fix #20" || st.MachineId != r.dev.ID {
		t.Fatalf("keeper start %v", st)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", Agent: "claude", Cwd: "/home/me/proj", WorkspaceName: "proj",
		HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "keeper reported", func() bool { return r.sum("claude:s1").GetWorkspaceName() == "proj" })

	rep, err = r.askKeeper(&pb.AskKeeper{Project: "proj", Text: "and #21"})
	if err != nil || rep.Started || rep.Keeper.Ref.SessionId != "claude:s1" {
		t.Fatalf("second ask %v %v", rep, err)
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:s1" || m.Text != "and #21" {
		t.Fatalf("sent %v", m)
	}
}

// A project on several machines and filesystems has a keeper each: an ask
// goes to the one on its machine and filesystem, or starts one there in
// the runtime environment.
func TestAskKeeperOnlyThere(t *testing.T) {
	r := newTeamRig(t)
	seedProject(t, r.testHub, "native", "/home/me/proj", "")
	seedProject(t, r.testHub, "wsl:Ubuntu", "/home/me/wsl/proj", "")
	r.put(t, &pb.DaemonSession{SessionId: "claude:k", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, UpdatedAtMs: 5})
	waitFor(t, "keeper", func() bool { return r.sum("claude:k") != nil })
	r.Hub.mu.Lock()
	r.sessions[r.skey("claude:k")].sum.Role = pb.SessionRole_SESSION_ROLE_KEEPER
	r.Hub.mu.Unlock()
	for _, env := range []*pb.EnvInfo{
		{EnvId: "wsl:Ubuntu", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "linux", Arch: "amd64", HostKind: herdrHostKind},
		{EnvId: "wsl:Ubuntu:runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "linux", Arch: "amd64", HostKind: runtimeHostKind, FilesEnvId: "wsl:Ubuntu"},
	} {
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: env}}})
	}
	wsl := sessionsReport(&pb.DaemonSession{SessionId: "claude:w", Agent: "claude", Cwd: "/home/me/wsl/proj",
		WorkspaceName: "proj", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, UpdatedAtMs: 9})
	wsl.GetSessionsReport().EnvId = "wsl:Ubuntu"
	r.d.send(t, wsl)
	wkey := r.dev.ID + "/wsl:Ubuntu/claude:w"
	waitFor(t, "wsl session", func() bool {
		r.Hub.mu.Lock()
		defer r.Hub.mu.Unlock()
		return r.sessions[wkey] != nil
	})

	// The other env has no keeper: one starts there, in its directory.
	rep, err := r.askKeeper(&pb.AskKeeper{Project: "proj", MachineId: r.dev.ID, EnvId: "wsl:Ubuntu", Text: "hi"})
	if err != nil || !rep.Started {
		t.Fatalf("wsl ask %v %v", rep, err)
	}
	if st := <-r.starts; st.EnvId != "wsl:Ubuntu:runtime" || st.Cwd != "/home/me/wsl/proj" || st.MachineId != r.dev.ID {
		t.Fatalf("wsl start %v", st)
	}
	select {
	case m := <-r.d.sends:
		t.Fatalf("sent to %v", m.Session)
	default:
	}
	// A machine the project never ran on: no keeper elsewhere stands in.
	if _, err := r.askKeeper(&pb.AskKeeper{Project: "proj", MachineId: "m-other", EnvId: "native", Text: "hi"}); code(err) != protocol.CodeInvalid {
		t.Fatalf("other machine: %v", err)
	}
	// Its own env: the keeper there hears it.
	rep, err = r.askKeeper(&pb.AskKeeper{Project: "proj", MachineId: r.dev.ID, EnvId: "native", Text: "and you"})
	if err != nil || rep.Started || rep.Keeper.GetRef().GetSessionId() != "claude:k" {
		t.Fatalf("native ask %v %v", rep, err)
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:k" || m.Session.EnvId != "native" {
		t.Fatalf("sent %v", m)
	}
}

func TestNoPushForCardsTheLeaderHandles(t *testing.T) {
	r := newPushRig(t, nil)
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
		&pb.DaemonSession{SessionId: "claude:l", Agent: "claude", Title: "lead", PaneId: "p0", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
	))
	waitFor(t, "leader", func() bool { return r.fleet.session(r.skey("claude:l")) != nil })
	r.mu.Lock()
	w := r.sessions[r.skey("claude:a")].sum
	w.Role, w.Parent = pb.SessionRole_SESSION_ROLE_WORKER, &pb.SessionRef{MachineId: r.dev.ID, EnvId: "native", SessionId: "claude:l"}
	r.sessions[r.skey("claude:l")].sum.Role = pb.SessionRole_SESSION_ROLE_LEADER
	r.mu.Unlock()

	openQuestion(r.d, t, "q1")
	waitFor(t, "card", func() bool { return r.fleet.ix("q1").GetHandledBy() != nil })
	time.Sleep(200 * time.Millisecond)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed %v", k)
	}
	// Taken over: the card is the user's now, and pushed.
	if err := r.takeOver(&pb.SessionRef{MachineId: r.dev.ID, EnvId: "native", SessionId: "claude:a"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
	if d := r.fs.last().Data; d["kind"] != "needs_you" || d["ix"] != "q1" {
		t.Fatalf("push %v", d)
	}
}

func TestEscalateCarriesFiles(t *testing.T) {
	r := keeperLeaderWorker(t)
	esc := func(id, text string, files ...*pb.Attachment) {
		t.Helper()
		if _, err := r.team(t, id, &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: text, Attachments: files}}}); err != nil {
			t.Fatal(err)
		}
	}
	page := &pb.Attachment{BlobId: strings.Repeat("a", 32), Name: "plan.html", Mime: "text/html"}
	shot := &pb.Attachment{BlobId: strings.Repeat("b", 32), Name: "A.png", Mime: "image/png", Seq: 7}
	// The leader shared a screenshot in the turn it is in, and names the page.
	r.Hub.mu.Lock()
	r.sessions[r.skey("claude:s1")].fold = &folder{cur: &pb.Turn{State: pb.TurnState_TURN_STATE_RUNNING, Shared: []*pb.Attachment{shot, page}}}
	r.Hub.mu.Unlock()
	esc("claude:s1", "A or B?", page)
	told := <-r.d.sends
	if !strings.Contains(told.Text, "附件：plan.html、A.png") {
		t.Fatalf("keeper told %q", told.Text)
	}
	// The keeper passes it on in its own words: the files and the leader
	// come along.
	esc("claude:k", "Leader 问：A 还是 B？")
	e := r.sum("claude:k").Escalation
	if len(e.GetAttachments()) != 2 || e.Attachments[0].Name != "plan.html" || e.Attachments[1].Seq != 0 ||
		e.GetFrom().GetSessionId() != "claude:s1" || e.GetFilesFrom().GetSessionId() != "claude:s1" {
		t.Fatalf("keeper escalation %v", e)
	}
	// Its next question is its own.
	esc("claude:k", "ship it?")
	if e := r.sum("claude:k").Escalation; len(e.GetAttachments()) != 0 || e.GetFrom().GetSessionId() != "claude:k" || e.GetFilesFrom() != nil {
		t.Fatalf("own escalation %v", e)
	}
	// A question the keeper answered itself does not lend its files.
	esc("claude:s1", "again?", page)
	<-r.d.sends
	if _, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: "claude:s1", Text: "A"}}}); err != nil {
		t.Fatal(err)
	}
	<-r.d.sends
	// The keeper's own files stay with it.
	esc("claude:k", "look", shot)
	if e := r.sum("claude:k").Escalation; len(e.GetAttachments()) != 1 || e.GetFrom().GetSessionId() != "claude:k" || e.GetFilesFrom().GetSessionId() != "claude:k" {
		t.Fatalf("keeper's files %v", e)
	}
}

// An app's StartSession never carries a team role: only the hub's own team
// requests set it (docs/architecture.md §5.8).
func TestStartSessionFromAppHasNoRole(t *testing.T) {
	r := newTeamRig(t)
	c := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: r.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj",
		Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: "w1:p9", TaskTitle: "sneaky",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if st := <-r.starts; st.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED || st.ParentPaneId != "" || st.TaskTitle != "" {
		t.Fatalf("forwarded %v", st)
	}
}

// place is a session's role, parent and taken_over, to compare.
func (r *teamRig) place(id string) string {
	s := r.sum(id)
	return fmt.Sprintf("%v/%s/%v", s.GetRole(), s.GetParent().GetSessionId(), s.GetTakenOver())
}

// A report sent between a spawn and the daemon's first word on the new
// session does not have it: the session stays, running, with its place.
func TestTeamSpawnRace(t *testing.T) {
	r := keeperLeaderWorker(t)
	if _, err := r.team(t, "claude:s1", spawn(pb.SessionRole_SESSION_ROLE_WORKER, "docs", "write docs")); err != nil {
		t.Fatal(err)
	}
	<-r.starts
	r.put(t, &pb.DaemonSession{SessionId: "claude:k", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING})
	waitFor(t, "keeper working", func() bool { return r.sum("claude:k").HostStatus == pb.HostStatus_HOST_STATUS_WORKING })
	if s := r.sum("claude:s3"); s == nil || !running(s) {
		t.Fatalf("spawned worker dropped: %v", s)
	}
	r.put(t, &pb.DaemonSession{SessionId: "claude:s3", Agent: "claude", Cwd: "/home/me/proj", Title: "docs",
		WorkspaceName: "proj", PaneId: "w1:p4", HostStatus: pb.HostStatus_HOST_STATUS_WORKING})
	waitFor(t, "worker reported", func() bool { return r.sum("claude:s3").GetPaneId() == "w1:p4" })
	if p := r.place("claude:s3"); p != "SESSION_ROLE_WORKER/claude:s1/false" {
		t.Fatalf("spawned worker %s", p)
	}

	// One the daemon never reports ends after the grace, and keeps its
	// place though it has no items.
	if _, err := r.team(t, "claude:s1", spawn(pb.SessionRole_SESSION_ROLE_WORKER, "lint", "lint it")); err != nil {
		t.Fatal(err)
	}
	<-r.starts
	r.clock.add(teamSpawnGrace)
	r.put(t, &pb.DaemonSession{SessionId: "claude:k", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "lost spawn ended", func() bool { return !running(r.sum("claude:s4")) })
	if p := r.place("claude:s4"); p != "SESSION_ROLE_WORKER/claude:s1/false" {
		t.Fatalf("ended worker %s", p)
	}
}

// Roles live in the hub's store and survive a restart, and a daemon
// coming back with its full list.
func TestTeamRolesSurviveRestartAndReconnect(t *testing.T) {
	r := keeperLeaderWorker(t)
	want := map[string]string{
		"claude:k":  "SESSION_ROLE_KEEPER//false",
		"claude:s1": "SESSION_ROLE_LEADER/claude:k/false",
		"claude:s2": "SESSION_ROLE_WORKER/claude:s1/false",
	}
	h2 := reloadHub(t, r.store)
	for id, w := range want {
		s := h2.sessions[r.skey(id)].sum
		if got := fmt.Sprintf("%v/%s/%v", s.Role, s.Parent.GetSessionId(), s.TakenOver); got != w {
			t.Fatalf("%s after restart: %s", id, got)
		}
	}

	d2 := r.connect(t)
	r.reportAll(t, d2)
	waitFor(t, "machine back", func() bool {
		r.Hub.mu.Lock()
		defer r.Hub.mu.Unlock()
		return r.daemons[r.dev.ID] != nil && r.machines[r.dev.ID].Online
	})
	time.Sleep(50 * time.Millisecond)
	for id, w := range want {
		if got := r.place(id); got != w {
			t.Fatalf("%s after reconnect: %s", id, got)
		}
	}
}

// After /clear the pane runs a new session: it takes the old one's place,
// children and cards; the old one stays, ended.
func TestTeamClearKeepsThePlace(t *testing.T) {
	r := keeperLeaderWorker(t)
	workerCard(r, t, "ix_c")
	waitFor(t, "card to the leader", func() bool { return r.fleet.ix("ix_c").GetHandledBy().GetSessionId() == "claude:s1" })
	<-r.d.sends

	// The leader's pane.
	r.rmu.Lock()
	delete(r.report, "claude:s1")
	r.rmu.Unlock()
	r.follows("claude:s1", "claude:s1c")
	r.put(t, &pb.DaemonSession{SessionId: "claude:s1c", Agent: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "new leader", func() bool { return r.sum("claude:s1c") != nil })
	if p := r.place("claude:s1c"); p != "SESSION_ROLE_LEADER/claude:k/false" {
		t.Fatalf("new leader %s", p)
	}
	old := r.sum("claude:s1")
	if old.ContinuedBy != "claude:s1c" || running(old) || old.Role != pb.SessionRole_SESSION_ROLE_LEADER {
		t.Fatalf("old leader %v %v %v", old.ContinuedBy, old.HostStatus, old.Role)
	}
	if p := r.sum("claude:s2").Parent.GetSessionId(); p != "claude:s1c" {
		t.Fatalf("worker's parent %s", p)
	}
	if hb := r.fleet.ix("ix_c").GetHandledBy().GetSessionId(); hb != "claude:s1c" {
		t.Fatalf("card handled by %s", hb)
	}

	// A taken-over worker's pane.
	r.Hub.mu.Lock()
	r.sessions[r.skey("claude:s2")].sum.TakenOver = true
	r.Hub.mu.Unlock()
	r.rmu.Lock()
	delete(r.report, "claude:s2")
	r.rmu.Unlock()
	r.follows("claude:s2", "claude:s2c")
	r.put(t, &pb.DaemonSession{SessionId: "claude:s2c", Agent: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p3", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "new worker", func() bool { return r.sum("claude:s2c") != nil })
	if p := r.place("claude:s2c"); p != "SESSION_ROLE_WORKER/claude:s1c/true" {
		t.Fatalf("new worker %s", p)
	}
	if c := r.sum("claude:s2").ContinuedBy; c != "claude:s2c" {
		t.Fatalf("old worker continued by %q", c)
	}
}

// Writing to a team member in the app leaves its place alone.
func TestAppSendMessageKeepsTeamPlace(t *testing.T) {
	r := keeperLeaderWorker(t)
	c := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	for _, id := range []string{"claude:s1", "claude:s2"} {
		before := r.place(id)
		if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: r.sum(id).Ref, Text: "hello", ClientMsgId: "m-" + id,
		}}}); err != nil {
			t.Fatal(err)
		}
		if m := <-r.d.sends; m.Session.SessionId != id {
			t.Fatalf("sent to %v", m.Session)
		}
		if got := r.place(id); got != before {
			t.Fatalf("%s: %s, was %s", id, got, before)
		}
	}
}

// A leader the hub lost the role of gets it back from its daemon, with
// its project's keeper on that machine; a role the hub holds stays.
func TestTeamHintRestoresLeader(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.put(t, &pb.DaemonSession{SessionId: "claude:k2", Agent: "claude", Cwd: "/home/me/other",
		WorkspaceName: "other", PaneId: "w2:p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, UpdatedAtMs: 99})
	waitFor(t, "other keeper", func() bool { return r.sum("claude:k2") != nil })
	r.setRole(t, "claude:k2", pb.SessionRole_SESSION_ROLE_KEEPER)
	r.Hub.mu.Lock()
	l := r.sessions[r.skey("claude:s1")].sum
	l.Role, l.Parent = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, nil
	r.Hub.mu.Unlock()

	r.put(t, &pb.DaemonSession{SessionId: "claude:s1", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, TeamRole: pb.SessionRole_SESSION_ROLE_LEADER})
	waitFor(t, "leader back", func() bool { return r.place("claude:s1") == "SESSION_ROLE_LEADER/claude:k/false" })

	// Never over the hub's word.
	r.put(t, &pb.DaemonSession{SessionId: "claude:s2", Agent: "claude", Cwd: "/home/me/proj", Title: "tests",
		WorkspaceName: "proj", PaneId: "w1:p3", HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
		TeamRole: pb.SessionRole_SESSION_ROLE_LEADER, TeamParentPane: "w2:p1"})
	waitFor(t, "worker idle", func() bool { return r.sum("claude:s2").HostStatus == pb.HostStatus_HOST_STATUS_IDLE })
	if p := r.place("claude:s2"); p != "SESSION_ROLE_WORKER/claude:s1/false" {
		t.Fatalf("worker %s", p)
	}
}

// pushTeam is a push rig with leader claude:l in pane p0.
func pushTeam(t *testing.T) *pushRig {
	t.Helper()
	r := newPushRig(t, nil)
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
		&pb.DaemonSession{SessionId: "claude:l", Agent: "claude", Title: "lead", PaneId: "p0", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
	))
	waitFor(t, "leader", func() bool { return r.fleet.session(r.skey("claude:l")) != nil })
	r.mu.Lock()
	r.sessions[r.skey("claude:l")].sum.Role = pb.SessionRole_SESSION_ROLE_LEADER
	r.mu.Unlock()
	return r
}

// A worker the hub lost the role of gets it back from its daemon, its
// leader by pane; its card that went to the user goes to the leader, and
// the push is taken down.
func TestTeamHintRestoresWorker(t *testing.T) {
	r := pushTeam(t)
	openQuestion(r.d, t, "q1")
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })

	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			TeamRole: pb.SessionRole_SESSION_ROLE_WORKER, TeamParentPane: "p0"},
		&pb.DaemonSession{SessionId: "claude:l", Agent: "claude", Title: "lead", PaneId: "p0", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
	))
	waitFor(t, "card to the leader", func() bool { return r.fleet.ix("q1").GetHandledBy().GetSessionId() == "claude:l" })
	s := r.fleet.session(r.skey("claude:a"))
	if s.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.Parent.GetSessionId() != "claude:l" {
		t.Fatalf("worker %v %v", s.Role, s.Parent)
	}
	waitFor(t, "dismiss", func() bool { return len(r.fs.kinds()) == 2 })
	if d := r.fs.last().Data; d["kind"] != "dismiss" || d["ix"] != "q1" {
		t.Fatalf("push %v", d)
	}
}

// A card of a session the hub cannot place yet waits before it is pushed:
// handed to a leader by then, never pushed; else pushed late. Ordinary
// sessions push at once.
func TestTeamCardPushWaits(t *testing.T) {
	old := teamCardWait
	teamCardWait = 300 * time.Millisecond
	t.Cleanup(func() { teamCardWait = old })
	r := newPushRig(t, nil)
	// A worker whose leader is not reported yet.
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			TeamRole: pb.SessionRole_SESSION_ROLE_WORKER, TeamParentPane: "p0"},
	))
	waitFor(t, "worker role", func() bool {
		return r.fleet.session(r.skey("claude:a")).GetRole() == pb.SessionRole_SESSION_ROLE_WORKER
	})
	openQuestion(r.d, t, "q1")
	waitFor(t, "card", func() bool { return r.fleet.ix("q1") != nil })
	time.Sleep(100 * time.Millisecond)
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			TeamRole: pb.SessionRole_SESSION_ROLE_WORKER, TeamParentPane: "p0"},
		&pb.DaemonSession{SessionId: "claude:l", Agent: "claude", Title: "lead", PaneId: "p0", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			TeamRole: pb.SessionRole_SESSION_ROLE_LEADER},
	))
	waitFor(t, "card to the leader", func() bool { return r.fleet.ix("q1").GetHandledBy().GetSessionId() == "claude:l" })
	time.Sleep(2 * teamCardWait)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed %v", k)
	}

	// A card of a session the hub has not heard of: pushed after the wait.
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: "q2", Session: &pb.SessionRef{SessionId: "claude:new"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
			Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a color"}}}},
		},
	}}})
	waitFor(t, "card", func() bool { return r.fleet.ix("q2") != nil })
	time.Sleep(teamCardWait / 3)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed at once %v", k)
	}
	waitFor(t, "late push", func() bool { return len(r.fs.kinds()) == 1 })
	if d := r.fs.last().Data; d["kind"] != "needs_you" || d["ix"] != "q2" {
		t.Fatalf("push %v", d)
	}

	// An ordinary session: at once.
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			TeamRole: pb.SessionRole_SESSION_ROLE_WORKER, TeamParentPane: "p0"},
		&pb.DaemonSession{SessionId: "claude:l", Agent: "claude", Title: "lead", PaneId: "p0", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			TeamRole: pb.SessionRole_SESSION_ROLE_LEADER},
		&pb.DaemonSession{SessionId: "claude:b", Agent: "claude", Title: "solo", PaneId: "p5", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
	))
	waitFor(t, "solo", func() bool { return r.fleet.session(r.skey("claude:b")) != nil })
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: "q3", Session: &pb.SessionRef{SessionId: "claude:b"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
			Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a color"}}}},
		},
	}}})
	waitFor(t, "solo push", func() bool { return len(r.fs.kinds()) == 2 })
	if d := r.fs.last().Data; d["ix"] != "q3" {
		t.Fatalf("push %v", d)
	}
}
