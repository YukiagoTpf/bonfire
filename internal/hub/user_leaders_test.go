package hub

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const leaderProjectDir = "/home/me/repo/app"

func userLeadersHello(hello *pb.ClientHello) {
	hello.Capabilities = append(hello.Capabilities, protocol.CapUserLeaders)
}

func appStart(m *pb.StartSession) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}}
}

func TestUserLeaderStart(t *testing.T) {
	for _, tc := range []struct {
		name       string
		withKeeper bool
		title      string
		wantTitle  string
	}{
		{name: "with Keeper", withKeeper: true, wantTitle: "一二三四五六七八九十甲乙"},
		{name: "without Keeper", title: "  Explicit title here ", wantTitle: "Explicit tit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTeamRig(t)
			project := seedProject(t, r.testHub, "native", leaderProjectDir, "")
			reportKeeper := func() {
				r.seedTeamMember(r.skey("claude:k"), pb.SessionRole_SESSION_ROLE_KEEPER, "")
				r.put(t, &pb.DaemonSession{SessionId: "claude:k", Cwd: leaderProjectDir,
					TeamRole: pb.SessionRole_SESSION_ROLE_KEEPER, HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
				waitFor(t, "Keeper with a project", func() bool {
					s := r.sum("claude:k")
					return s.GetProjectId() == project.Id && s.GetRole() == pb.SessionRole_SESSION_ROLE_KEEPER
				})
			}
			if tc.withKeeper {
				reportKeeper()
			}
			owner, welcome := r.clientWith(t, ledgerOwner, userLeadersHello)
			if !protocol.HasCap(welcome.Capabilities, protocol.CapUserLeaders) {
				t.Error("owner's user_leaders was not negotiated")
			}
			prompt := "  一二三四五六七八九十甲乙丙丁\nDetails"
			reply, err := owner.call(t, appStart(&pb.StartSession{
				MachineId: r.dev.ID, EnvId: "native", Cwd: leaderProjectDir, Workspace: "caller workspace",
				Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: tc.title, ParentPaneId: "caller-pane", Prompt: prompt,
			}))
			if err != nil {
				t.Fatal(err)
			}
			st := <-r.starts
			if st.EnvId != "runtime" || st.Role != pb.SessionRole_SESSION_ROLE_LEADER || st.TaskTitle != tc.wantTitle ||
				st.ParentPaneId != "" || st.Workspace != project.Name || st.Prompt != prompt {
				t.Fatalf("forwarded start: %v", st)
			}
			s := reply.GetSessionSummary()
			var parent string
			if tc.withKeeper {
				parent = "claude:k"
			}
			if !s.GetUserDriven() || s.GetRole() != st.Role || s.GetParent().GetSessionId() != parent || s.GetProjectId() != project.Id ||
				s.GetWorkspaceName() != project.Name {
				t.Fatalf("start reply: %v", s)
			}
			r.Hub.mu.Lock()
			task := proto.CloneOf(r.findTaskLocked(sessionKey(s.Ref)))
			r.Hub.mu.Unlock()
			ledger, err := r.store.ledgerPage(&pb.LedgerPage{ProjectId: project.Id, Limit: 10})
			if err != nil || task.GetGoal() != strings.TrimSpace(prompt) || task.GetProjectId() != project.Id ||
				len(ledger.GetEntries()) != 1 || ledger.Entries[0].Ref != task.GetId() {
				t.Fatalf("new task %v, ledger %v, error %v", task, ledger, err)
			}
			id := s.Ref.SessionId
			if !tc.withKeeper {
				reportKeeper()
				r.put(t, &pb.DaemonSession{SessionId: id, Cwd: st.Cwd, PaneId: "leader-pane",
					TeamRole: st.Role, HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
				waitFor(t, "Leader report", func() bool { return r.sum(id).GetPaneId() == "leader-pane" })
				if s := r.sum(id); s.Parent != nil || !s.UserDriven {
					t.Fatalf("a later Keeper took over the Leader: %v", s)
				}
				rep, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}})
				if err != nil || len(rep.GetMembers()) != 1 || !strings.Contains(rep.Members[0].Title, "driven by the user") {
					t.Fatalf("later Keeper's status: %v, %v", rep, err)
				}
			}
			r.feed(t, id, false, append([]*pb.Item{said(prompt)}, answered("on it")...)...)
			if turns := r.turns(t, id); len(turns) != 1 || turns[0].FromTeam {
				t.Fatalf("the first prompt belongs to the user: %v", turns)
			}
		})
	}
}

func TestUserLeaderRequiresNegotiation(t *testing.T) {
	r := newTeamRig(t)
	for _, tc := range []struct {
		role pb.DeviceRole
		edit func(*pb.ClientHello)
		op   pb.SessionRole
		err  string
	}{
		{role: ledgerOwner, op: pb.SessionRole_SESSION_ROLE_LEADER},
		{role: ledgerOwner, edit: userLeadersHello, op: pb.SessionRole_SESSION_ROLE_WORKER},
		{role: pb.DeviceRole_DEVICE_ROLE_LIMITED, edit: userLeadersHello, op: pb.SessionRole_SESSION_ROLE_LEADER, err: protocol.CodeForbidden},
	} {
		c, w := r.clientWith(t, tc.role, tc.edit)
		negotiated := tc.role == ledgerOwner && tc.edit != nil
		if protocol.HasCap(w.Capabilities, protocol.CapUserLeaders) != negotiated {
			t.Errorf("capability for role %v: %v", tc.role, w.Capabilities)
		}
		_, err := c.call(t, appStart(&pb.StartSession{
			MachineId: r.dev.ID, EnvId: "runtime", Cwd: leaderProjectDir, Role: tc.op, TaskTitle: "title", ParentPaneId: "pane",
		}))
		if code(err) != tc.err {
			t.Fatalf("start for role %v: %v", tc.role, err)
		}
		if err != nil {
			select {
			case st := <-r.starts:
				t.Fatalf("non-owner start forwarded: %v", st)
			default:
			}
		} else if m := <-r.starts; m.Role != 0 || m.TaskTitle != "" || m.ParentPaneId != "" {
			t.Fatalf("unexpected team fields: %v", m)
		}
	}
}

func TestUserLeaderReportBeforeStartReply(t *testing.T) {
	h := newTestHub(t)
	d := h.connect(t)
	seedProject(t, h, "native", leaderProjectDir, "")
	h.seedTeamMember(h.skey("claude:k"), pb.SessionRole_SESSION_ROLE_KEEPER, "")
	d.send(t, reportIn("native", &pb.DaemonSession{SessionId: "claude:k", Cwd: leaderProjectDir,
		TeamRole: pb.SessionRole_SESSION_ROLE_KEEPER, HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "running Keeper", func() bool {
		return h.fleet.session(h.skey("claude:k")).GetRole() == pb.SessionRole_SESSION_ROLE_KEEPER
	})
	const id = "claude:app-leader"
	ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "runtime", SessionId: id}
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		m := req.GetStartSession()
		if m == nil {
			return nil, nil
		}
		d.send(t, reportIn("runtime", &pb.DaemonSession{SessionId: id, Cwd: m.Cwd,
			TeamRole: m.Role, HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		esc, err := d.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_TeamRequest{TeamRequest: &pb.TeamRequest{
			EnvId: "runtime", SessionId: id, Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "early question"}},
		}}})
		if err != nil || esc.GetTeamReply().GetMessage() != "asked the user" {
			t.Errorf("first-prompt escalation: %v, %v", esc, err)
		}
		return sessionStartReply(&pb.SessionSummary{Ref: ref}), nil
	}
	d.mu.Unlock()
	owner, _ := h.clientWith(t, ledgerOwner, userLeadersHello)
	reply, err := owner.call(t, appStart(&pb.StartSession{
		MachineId: h.dev.ID, EnvId: "native", Cwd: leaderProjectDir, Role: pb.SessionRole_SESSION_ROLE_LEADER, Prompt: "ask a question",
	}))
	if s := reply.GetSessionSummary(); err != nil || !s.GetUserDriven() ||
		s.GetParent().GetSessionId() != "claude:k" || s.GetEscalation().GetText() != "early question" {
		t.Fatalf("start reply after early report: %v, %v", s, err)
	}
}

func TestUserLeaderWorktreeStart(t *testing.T) {
	for _, supported := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsupported", true: "forwarded"}[supported], func(t *testing.T) {
			h := newTestHub(t)
			d := h.connectWith(t, func(m *pb.DaemonHello) {
				if supported {
					m.Envs[1].Caps = []string{protocol.EnvCapWorktrees}
				} else {
					m.Envs[0].Caps = []string{protocol.EnvCapWorktrees}
				}
			})
			gots := started(d)
			owner, _ := h.clientWith(t, ledgerOwner, userLeadersHello)
			want := &pb.WorktreeRequest{Branch: "topic", Base: "main"}
			_, err := owner.call(t, appStart(&pb.StartSession{MachineId: h.dev.ID, EnvId: "native", Cwd: leaderProjectDir, Worktree: want}))
			if supported {
				if err != nil {
					t.Fatal(err)
				}
				if m := <-gots.starts; m.EnvId != "runtime" || !proto.Equal(m.Worktree, want) || m.Role != 0 {
					t.Fatalf("forwarded start: %v", m)
				}
				return
			}
			if code(err) != protocol.CodeUnsupported || !strings.Contains(err.Error(), "环境") {
				t.Errorf("start without runtime worktree capability: %v", err)
			}
			select {
			case st := <-gots.starts:
				t.Fatalf("unsupported worktree start forwarded: %v", st)
			default:
			}
		})
	}
}

func TestUserLeaderWorktreeLifecycle(t *testing.T) {
	h := newTestHub(t)
	fleet := watchProjects(t, h)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs[1].Caps = []string{protocol.EnvCapWorktrees}
	})
	fs := listenTroublePushes(t, h)
	project := seedProject(t, h, "native", leaderProjectDir, "")
	owner, _ := h.clientWith(t, ledgerOwner, userLeadersHello)
	oldOwner := h.client(t, ledgerOwner)
	viewer, _ := h.clientWith(t, pb.DeviceRole_DEVICE_ROLE_LIMITED, userLeadersHello)
	ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "runtime", SessionId: "claude:worktree"}
	key := sessionKey(ref)
	tree := &pb.SessionWorktree{Dir: "/home/me/repo/.bonfire/worktrees/topic-2", Branch: "topic-2",
		Base: "main", RepoRoot: "/home/me/repo", State: pb.WorktreeState_WORKTREE_STATE_ACTIVE}
	remove := make(chan *pb.RemoveWorktree, 4)
	refused := &pb.WorktreeResult{UnmergedCommits: 2, UncommittedFiles: 3}
	removed := &pb.WorktreeResult{Done: true}
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if req.GetStartSession() != nil {
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
				Ref: &pb.SessionRef{SessionId: ref.SessionId}, Cwd: tree.Dir + "/app", HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
			}}}, nil
		}
		if op := req.GetRemoveWorktree(); op != nil {
			remove <- op
			result := refused
			if op.Force {
				result = removed
			}
			return &pb.Envelope{Body: &pb.Envelope_WorktreeResult{WorktreeResult: result}}, nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	reply, err := owner.call(t, appStart(&pb.StartSession{
		MachineId: h.dev.ID, EnvId: "native", Cwd: leaderProjectDir, Role: pb.SessionRole_SESSION_ROLE_LEADER,
		Prompt: "worktree task", Worktree: &pb.WorktreeRequest{Branch: "topic", Base: "main"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s := reply.GetSessionSummary(); s.GetProjectId() != project.Id {
		t.Fatalf("started in project %q, want %q", s.GetProjectId(), project.Id)
	}
	report := func(host pb.HostStatus, state pb.WorktreeState, pane string) {
		t.Helper()
		wt := proto.CloneOf(tree)
		wt.State = state
		d.send(t, reportIn(ref.EnvId, &pb.DaemonSession{
			SessionId: ref.SessionId, Cwd: tree.Dir + "/app", HostStatus: host, PaneId: pane,
			Worktree: wt, TeamRole: pb.SessionRole_SESSION_ROLE_LEADER,
		}))
		waitFor(t, "worktree report "+pane, func() bool { return fleet.session(key).GetPaneId() == pane })
	}
	active, ask, kept, gone := pb.WorktreeState_WORKTREE_STATE_ACTIVE, pb.WorktreeState_WORKTREE_STATE_ASK,
		pb.WorktreeState_WORKTREE_STATE_KEPT, pb.WorktreeState_WORKTREE_STATE_REMOVED
	idle, stopped := pb.HostStatus_HOST_STATUS_IDLE, pb.HostStatus_HOST_STATUS_NOT_RUNNING
	report(idle, active, "running")
	if s := fleet.session(key); !proto.Equal(s.GetWorktree(), tree) || s.GetProjectId() != project.Id {
		t.Fatalf("reported worktree or project: %v (project directory %q, want %q)", s, projectDirForSession(s), leaderProjectDir)
	}
	waitFor(t, "resolved branch on task", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		task := h.findTaskLocked(key)
		return task.GetBranch() == tree.Branch && task.GetProjectId() == project.Id
	})
	resolve := func(c *fakeClient, action pb.WorktreeAction, force bool, wantCode string) *pb.WorktreeResult {
		t.Helper()
		reply, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_ResolveWorktree{ResolveWorktree: &pb.ResolveWorktree{
			Session: ref, Action: action, Force: force,
		}}})
		if code(err) != wantCode {
			t.Fatalf("resolve worktree with %v force=%v: %v", action, force, err)
		}
		return reply.GetWorktreeResult()
	}
	keep, del := pb.WorktreeAction_WORKTREE_ACTION_KEEP, pb.WorktreeAction_WORKTREE_ACTION_DELETE
	resolve(owner, keep, false, "busy")
	resolve(viewer, keep, false, protocol.CodeForbidden)
	resolve(oldOwner, keep, false, protocol.CodeUnsupported)

	report(stopped, active, "ended")
	if s := fleet.session(key); s.GetWorktree().GetState() != ask || s.GetAttention() != pb.Attention_ATTENTION_WAITING_ON_YOU ||
		s.GetState() == pb.SessionState_SESSION_STATE_NEEDS_YOU {
		t.Fatalf("worktree after end: %v", s)
	}
	if got := resolve(owner, keep, false, ""); !got.GetDone() {
		t.Fatalf("KEEP: %v", got)
	}
	report(stopped, active, "still ended")
	if s := fleet.session(key); s.GetWorktree().GetState() != kept || s.GetAttention() == pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatalf("worktree after keep: %v", s)
	}
	checkRemoved := func(got *pb.WorktreeResult, want *pb.WorktreeResult, force bool) {
		t.Helper()
		if !proto.Equal(got, want) {
			t.Fatalf("DELETE result: %v, want %v", got, want)
		}
		select {
		case op := <-remove:
			if op.EnvId != ref.EnvId || op.Dir != tree.Dir || op.Branch != tree.Branch || op.Base != tree.Base || op.Force != force {
				t.Fatalf("remove request: %v", op)
			}
		default:
			t.Fatal("daemon did not receive remove")
		}
	}
	checkRemoved(resolve(owner, del, false, ""), refused, false)
	if s := fleet.session(key); s.GetWorktree().GetState() != kept {
		t.Fatalf("refused deletion changed state: %v", s)
	}
	checkRemoved(resolve(owner, del, true, ""), removed, true)
	report(stopped, active, "stale daemon state")
	if s := fleet.session(key); s.GetWorktree().GetState() != gone {
		t.Fatalf("stale daemon state after deletion: %v", s)
	}
	restored := reloadHub(t, h.store)
	if s := restored.sessions[key].sum; !s.UserDriven || s.GetWorktree().GetState() != gone {
		t.Fatalf("restored summary: %v", s)
	}
	report(idle, active, "resumed")
	if s := fleet.session(key); s.GetWorktree().GetState() != active {
		t.Fatalf("resumed worktree: %v", s)
	}
	report(stopped, active, "ended again")
	d.disconnect()
	waitFor(t, "daemon disconnected", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.daemons[h.dev.ID] == nil
	})
	resolve(owner, del, false, protocol.CodeEnvOffline)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.sent) != 0 {
		t.Fatalf("worktree state sent a push: %v", fs.sent)
	}
}

func TestUserLeaderStartTimeout(t *testing.T) {
	if got := startSessionTimeout(&pb.StartSession{}); got != 30*time.Second {
		t.Fatalf("ordinary start timeout: %v", got)
	}
	if got := startSessionTimeout(&pb.StartSession{Worktree: &pb.WorktreeRequest{}}); got != 120*time.Second {
		t.Fatalf("worktree start timeout: %v", got)
	}
}

func TestUserLeaderOrdinaryWorktreeDisappearsFromReport(t *testing.T) {
	h := newTestHub(t)
	d := h.connect(t)
	const id = "claude:plain"
	key := h.skey(id)
	d.send(t, reportIn("native", &pb.DaemonSession{SessionId: id, HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
		Worktree: &pb.SessionWorktree{Dir: "/repo/.bonfire/worktrees/topic", Branch: "topic", State: pb.WorktreeState_WORKTREE_STATE_ACTIVE}}))
	waitFor(t, "ordinary session", func() bool { return h.fleet.session(key) != nil })
	d.send(t, reportIn("native"))
	waitFor(t, "empty ordinary session kept for cleanup", func() bool {
		s := h.fleet.session(key)
		return s.GetHostStatus() == pb.HostStatus_HOST_STATUS_NOT_RUNNING &&
			s.GetWorktree().GetState() == pb.WorktreeState_WORKTREE_STATE_ASK
	})
}

func TestUserLeaderRouting(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.Hub.mu.Lock()
	r.sessions[r.skey("claude:s1")].sum.UserDriven = true
	r.Hub.mu.Unlock()
	team := func(caller string, op *pb.TeamRequest) *pb.TeamReply {
		t.Helper()
		reply, err := r.team(t, caller, op)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	t.Run("escalate", func(t *testing.T) {
		rep := team("claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "ship it?"}}})
		if rep.Message != "asked the user" || r.sum("claude:s1").GetEscalation().GetText() != "ship it?" {
			t.Fatalf("Leader escalation: %v", rep)
		}
	})
	t.Run("pass up Worker card", func(t *testing.T) {
		workerCard(r, t, "ix_user_leader")
		waitFor(t, "card at Leader", func() bool { return r.fleet.ix("ix_user_leader").GetHandledBy().GetSessionId() == "claude:s1" })
		r.clock.add(defaultEscalateAfter)
		r.teamSweep()
		if ix, s := r.fleet.ix("ix_user_leader"), r.sum("claude:s1"); ix.GetHandledBy() != nil ||
			s.GetEscalation().GetInteractionId() != ix.Id {
			t.Fatalf("card %v, Leader escalation %v", ix, s.GetEscalation())
		}
	})
	t.Run("stall", func(t *testing.T) {
		row := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		r.put(t, stallOn(row, r.clock.now().UnixMilli(), 1))
		waitFor(t, "Leader stall", func() bool { return r.sum("claude:s1").GetTrouble().GetStep() == 1 })
		if s := r.sum("claude:s1"); s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("Leader stall: %v", s)
		}
	})
	t.Run("status and wait", func(t *testing.T) {
		status := team("claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}})
		if len(status.Members) != 1 || !strings.Contains(status.Members[0].Title, "driven by the user") {
			t.Errorf("Keeper status: %v", status)
		}
		r.Hub.mu.Lock()
		s := r.sessions[r.skey("claude:s1")].sum
		s.HostStatus, s.LastTurnEndedAtMs = pb.HostStatus_HOST_STATUS_DONE, r.clock.now().UnixMilli()
		hit, err := r.waitHitsLocked(r.skey("claude:k"), []string{r.skey("claude:s1")}, pb.TeamWaitUntil_TEAM_WAIT_UNTIL_ANY)
		r.Hub.mu.Unlock()
		if hit != nil || err != nil {
			t.Fatalf("Leader woke Keeper: %v %v", hit, err)
		}
	})
	t.Run("Keeper controls", func(t *testing.T) {
		for _, op := range []*pb.TeamRequest{
			{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: "claude:s1", Text: "hi"}}},
			{Op: &pb.TeamRequest_Answer{Answer: &pb.TeamAnswer{InteractionId: "ix_user_leader", Resolution: answer("Blue")}}},
			{Op: &pb.TeamRequest_Stop{Stop: &pb.TeamStop{Session: "claude:s1"}}},
		} {
			_, err := r.team(t, "claude:k", op)
			if code(err) != protocol.CodeForbidden || !strings.Contains(err.Error(), "user") {
				t.Errorf("%T: %v", op.Op, err)
			}
		}
		select {
		case got := <-r.ends:
			t.Fatalf("Keeper ended sessions: %v", got)
		default:
		}
	})
}
