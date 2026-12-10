package hub

// What `bonfire team …` asks of the hub (TeamRequest, docs/protocol.md
// §11.12), and the apps' team requests (StopTeam, AskKeeper, §5.7).

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func invalidf(format string, a ...any) error {
	return protocol.Errorf(protocol.CodeInvalid, format, a...)
}

func forbiddenf(format string, a ...any) error {
	return protocol.Errorf(protocol.CodeForbidden, format, a...)
}

// teamRequest does what an agent asked, as the session the daemon knows it
// as.
func (h *Hub) teamRequest(ctx context.Context, d *daemonConn, r *pb.TeamRequest) (*pb.TeamReply, error) {
	if d.link != nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
	}
	if !validID(r.EnvId) || !validID(r.SessionId) {
		return nil, invalidf("missing session")
	}
	caller := sessionKey(&pb.SessionRef{MachineId: d.dev.ID, EnvId: r.EnvId, SessionId: r.SessionId})
	h.mu.Lock()
	s := h.sessions[caller]
	fireKeeper := s != nil && s.sum.Role == fireKeeperRole
	h.mu.Unlock()
	if s == nil {
		return nil, errNotFound("this session on the hub")
	}
	if op, ok := r.Op.(*pb.TeamRequest_Ledger); ok {
		return h.agentLedger(caller, op.Ledger)
	}
	if fireKeeper {
		return nil, forbiddenf("Fire Keeper may not operate agent teams")
	}
	switch op := r.Op.(type) {
	case *pb.TeamRequest_Spawn:
		return h.teamSpawn(caller, op.Spawn)
	case *pb.TeamRequest_Send:
		return h.teamSend(caller, op.Send)
	case *pb.TeamRequest_Status:
		return h.teamStatus(caller, op.Status)
	case *pb.TeamRequest_Wait:
		return h.teamWait(ctx, caller, op.Wait)
	case *pb.TeamRequest_Answer:
		return h.teamAnswer(caller, op.Answer)
	case *pb.TeamRequest_Brief:
		return h.teamBrief(caller, op.Brief)
	case *pb.TeamRequest_Escalate:
		return h.teamEscalate(caller, op.Escalate)
	case *pb.TeamRequest_Done:
		return h.teamDone(caller, op.Done)
	case *pb.TeamRequest_Stop:
		return h.teamStop(caller, op.Stop)
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported team request")
}

// memberLocked is a team member as agents read it.
func (h *Hub) memberLocked(s *session) *pb.TeamMember {
	sum := s.sum
	m := &pb.TeamMember{
		Ref: cloneRef(sum.Ref), Title: memberName(sum), Role: sum.Role, State: sum.State,
		LastText: sum.LastText, PaneId: sum.PaneId,
	}
	if sum.Brief != nil {
		m.Brief = proto.Clone(sum.Brief).(*pb.Brief)
	}
	if sum.Team != nil {
		m.Team = proto.Clone(sum.Team).(*pb.TeamCounts)
	}
	m.Open = h.openCardsLocked(sessionKey(sum.Ref))
	return m
}

// openCardsLocked lists a session's pending cards, oldest first.
func (h *Hub) openCardsLocked(skey string) []*pb.Interaction {
	var out []*pb.Interaction
	for _, it := range h.ixs {
		if it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && sessionKey(it.ix.Session) == skey {
			out = append(out, proto.Clone(it.ix).(*pb.Interaction))
		}
	}
	slices.SortFunc(out, func(a, b *pb.Interaction) int { return int(a.CreatedAtMs - b.CreatedAtMs) })
	return out
}

// findMemberLocked finds a session below the caller by id, title or id
// prefix (TeamSend.session).
func (h *Hub) findMemberLocked(caller, name string) (*session, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, invalidf("which session?")
	}
	var team []*session
	for _, s := range h.sessions {
		if h.descendantLocked(caller, s) || h.keeperSeesUserLeaderLocked(caller, s.sum) {
			team = append(team, s)
		}
	}
	match := func(f func(s *pb.SessionSummary) bool) []*session {
		var out []*session
		for _, s := range team {
			if f(s.sum) {
				out = append(out, s)
			}
		}
		return out
	}
	for _, f := range []func(s *pb.SessionSummary) bool{
		func(s *pb.SessionSummary) bool { return s.Ref.SessionId == name || sessionKey(s.Ref) == name },
		func(s *pb.SessionSummary) bool { return memberName(s) == name },
		func(s *pb.SessionSummary) bool {
			id := s.Ref.SessionId
			_, bare, _ := strings.Cut(id, ":")
			return strings.HasPrefix(id, name) || (bare != "" && strings.HasPrefix(bare, name))
		},
	} {
		switch got := match(f); len(got) {
		case 0:
		case 1:
			return got[0], nil
		default:
			// Running ones before ended ones of the same name.
			var live []*session
			for _, s := range got {
				if running(s.sum) {
					live = append(live, s)
				}
			}
			if len(live) == 1 {
				return live[0], nil
			}
			return nil, invalidf("%q names %d sessions of your team; use its id", name, len(got))
		}
	}
	if s := h.sessions[caller]; s != nil {
		for _, other := range h.sessions {
			if other.sum.Ref.SessionId == name && !h.descendantLocked(caller, other) {
				return nil, forbiddenf("%s is not in your team: you may only manage sessions you spawned", name)
			}
		}
	}
	return nil, errNotFound(fmt.Sprintf("team member %q", name))
}

// findControlledMemberLocked follows a member's recorded continuation for
// send and stop. Status and wait can still address the original session.
func (h *Hub) findControlledMemberLocked(caller, name string) (*session, error) {
	member, err := h.findMemberLocked(caller, name)
	if err != nil {
		return nil, err
	}
	if err := h.teamControlLocked(caller, member); err != nil {
		return nil, err
	}
	ref := member.sum.Ref
	envKey := ref.MachineId + "/" + ref.EnvId + "/"
	current := member
	const maxContinuations = 32
	for range maxContinuations {
		if running(current.sum) || !validID(current.sum.ContinuedBy) {
			break
		}
		next := h.sessions[envKey+current.sum.ContinuedBy]
		if next == nil || !h.descendantLocked(caller, next) {
			break
		}
		if err := h.teamControlLocked(caller, next); err != nil {
			return nil, err
		}
		if running(next.sum) {
			return next, nil
		}
		current = next
	}
	return member, nil
}

// targetMachineLocked finds where a spawn goes: the caller's machine and
// environment, or a machine by name or id and its environment of the same
// id (else an online environment of its own: its runtime first, then a
// herdr one, never a plugin's).
func (h *Hub) targetMachineLocked(caller *pb.SessionSummary, name string) (string, string, error) {
	mid, env := caller.Ref.MachineId, caller.Ref.EnvId
	if name != "" {
		mid = ""
		for id, m := range h.machines {
			if id == name || strings.EqualFold(m.GetName(), name) {
				mid = id
				break
			}
		}
		if mid == "" {
			return "", "", errNotFound(fmt.Sprintf("machine %q", name))
		}
	}
	if d := h.daemons[mid]; d != nil && d.link != nil {
		return "", "", protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
	}
	if !h.envOnlineLocked(mid, env) {
		env = ""
		var ids []string
		for k, e := range h.envs {
			if strings.HasPrefix(k, mid+"/") && e.Status == pb.EnvStatus_ENV_STATUS_ONLINE && e.GetHostKind() != pluginHostKind {
				ids = append(ids, e.EnvId)
			}
		}
		slices.Sort(ids)
		// A team runs headless: its runtime environment comes first. A
		// herdr environment is only the one that routeStartLocked refuses
		// with the reason.
		rank := func(id string) int {
			if h.envs[mid+"/"+id].GetHostKind() == runtimeHostKind {
				return 0
			}
			return 1
		}
		slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
		if len(ids) == 0 || h.daemons[mid] == nil {
			return "", "", protocol.Errorf(protocol.CodeEnvOffline, "that machine is offline")
		}
		env = ids[0]
	}
	return mid, env, nil
}

// startTeamSession starts a session for a team and records its role and
// parent. It runs in the runtime environment sharing the filesystem of the
// environment it was meant for (docs/ledger.md §2.9).
func (h *Hub) startTeamSession(m *pb.StartSession, parent *pb.SessionRef) (*session, error) {
	h.mu.Lock()
	err := h.routeStartLocked(m)
	if err == nil && m.Role == pb.SessionRole_SESSION_ROLE_KEEPER && h.movingKeeperLocked(m) {
		err = protocol.Errorf("conflict", "the project Keeper is moving to headless")
	}
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	reply, err := h.forward(m.MachineId, m.EnvId, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}}, startTimeout)
	if err != nil {
		return nil, err
	}
	got := reply.GetSessionSummary()
	if got == nil || !validID(got.GetRef().GetSessionId()) {
		return nil, protocol.Errorf(protocol.CodeInternal, "the machine did not say which session it started")
	}
	ref := &pb.SessionRef{MachineId: m.MachineId, EnvId: m.EnvId, SessionId: got.Ref.SessionId}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.startedSessionLocked(m, got)
	s.sum.Role, s.sum.Parent = m.Role, cloneRef(parent)
	s.sum.ProjectId = h.deepestLocked(ref.MachineId, ref.EnvId, projectDirForSession(s.sum))
	if m.Role == fireKeeperRole {
		s.sum.ProjectId = ""
	}
	s.sum.State = h.stateLocked(s.sum)
	if m.Role == pb.SessionRole_SESSION_ROLE_LEADER && parent != nil {
		if err := h.createTaskLocked(s.sum, m.Prompt); err != nil {
			return nil, err
		}
	} else {
		changed := h.routeUnassignedWorkerCardsLocked([]proto.Message{s.sum}, sessionKey(ref), h.now())
		h.publishLocked(changed, nil)
	}
	return s, nil
}

func (h *Hub) startedSessionLocked(m *pb.StartSession, got *pb.SessionSummary) *session {
	ref := &pb.SessionRef{MachineId: m.MachineId, EnvId: m.EnvId, SessionId: got.Ref.SessionId}
	s := h.sessions[sessionKey(ref)]
	if s == nil {
		// Not reported yet: start from what the machine said.
		s = h.sessionLocked(ref)
		s.sum = proto.CloneOf(got)
		s.sum.Ref = ref
		// Reports that do not have it yet leave it be for a while.
		s.teamStarted = h.now()
	}
	s.sum.Cwd = orElse(s.sum.Cwd, m.Cwd)
	reported := s.sum.Worktree
	if reported == nil {
		reported = got.Worktree
	}
	applyWorktreeReport(s.sum, reported)
	return s
}

// resumedPlaceLocked gives a StartSession from an app that resumes a team
// member (resume_agent_session_id) the member's place, from what the hub
// holds for that session on the same machine and filesystem. The app may not set
// it (it is cleared before this), but the daemon starts a team member in
// its place and in the mode that asks nothing (unless [team]
// ask_permissions) only when StartSession says its role, so without this a
// member ended and resumed in the app came back as a plain session. Its
// task name is a keeper's tab name, a leader's tab name as last reported,
// else its title now; a worker's parent pane is the
// one its leader runs in now, none when the leader does not run (the
// daemon then opens it in a tab of its own). The parent the hub records
// stays as it is.
func (h *Hub) resumedPlaceLocked(m *pb.StartSession) *session {
	id := m.GetResumeAgentSessionId()
	if !validID(id) {
		return nil
	}
	// The member may still be recorded on the herdr environment the start
	// was routed away from: it is the same filesystem.
	s := h.sessionOnFilesLocked(m.MachineId, m.EnvId, id)
	if s != nil && s.sum.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED && s.sum.Role != fireKeeperRole {
		h.sessionStartPlaceLocked(m, s.sum)
	}
	return s
}

func (h *Hub) sessionStartPlaceLocked(m *pb.StartSession, s *pb.SessionSummary) {
	m.Role = s.Role
	if m.Role == pb.SessionRole_SESSION_ROLE_KEEPER {
		m.TaskTitle = keeperTitle
	} else if t := s.TabName; m.Role == pb.SessionRole_SESSION_ROLE_LEADER && t != "" {
		m.TaskTitle = clipTitle(t, teamTitleMax)
	} else {
		m.TaskTitle = clipTitle(sessionTitle(s), teamTitleMax)
	}
	if m.Role == pb.SessionRole_SESSION_ROLE_WORKER {
		if p := h.liveLocked(s.Parent); p != nil {
			m.ParentPaneId = p.sum.PaneId
		}
	}
}

func (h *Hub) teamSpawn(caller string, op *pb.TeamSpawn) (*pb.TeamReply, error) {
	h.mu.Lock()
	c := h.sessions[caller]
	role := below(c.sum.Role)
	if role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		h.mu.Unlock()
		return nil, forbiddenf("a %s may not spawn sessions; ask your leader (bonfire team escalate)", roleName(c.sum.Role))
	}
	if op.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED && op.Role != role {
		h.mu.Unlock()
		return nil, forbiddenf("a %s may only spawn a %s", roleName(c.sum.Role), roleName(role))
	}
	mid, env, err := h.targetMachineLocked(c.sum, op.Machine)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	title := teamTaskTitle(op.Title, op.Prompt)
	m := &pb.StartSession{
		MachineId: mid, EnvId: env, Cwd: orElse(op.Cwd, c.sum.Cwd), Launcher: orElse(op.Launcher, c.sum.Launcher),
		Prompt: op.Prompt, Workspace: c.sum.WorkspaceName,
		Model: op.Model, Effort: op.Effort, PermissionMode: op.PermissionMode,
		Role: role, TaskTitle: title,
	}
	if role == pb.SessionRole_SESSION_ROLE_WORKER {
		m.ParentPaneId = c.sum.PaneId
		// A runtime can ask for permission during its first message, before
		// it replies to StartSession. Record the Worker before sending the task.
		m.Prompt = ""
	}
	parent := cloneRef(c.sum.Ref)
	h.mu.Unlock()

	s, err := h.startTeamSession(m, parent)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	// Its task is the team's words (docs/protocol.md §11.12).
	ref := cloneRef(s.sum.Ref)
	skey := sessionKey(ref)
	h.spawnedLocked(skey)
	h.noteSaidLocked(skey, op.Prompt)
	h.markFirstTurnLocked(skey, s)
	h.mu.Unlock()
	if role == pb.SessionRole_SESSION_ROLE_WORKER && strings.TrimSpace(op.Prompt) != "" {
		if _, err := h.sendMessage(&pb.SendMessage{Session: ref, Text: op.Prompt, ClientMsgId: "first-" + ref.SessionId}); err != nil {
			h.log.Warn("initial prompt failed", "session", skey, "err", err)
		}
	}
	h.mu.Lock()
	mem := h.memberLocked(s)
	h.mu.Unlock()
	return &pb.TeamReply{
		Members: []*pb.TeamMember{mem},
		Message: fmt.Sprintf("started %s %s (%s)", roleName(role), orElse(title, mem.Title), mem.Ref.SessionId),
	}, nil
}

// orElse is a, else b.
func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (h *Hub) teamSend(caller string, op *pb.TeamSend) (*pb.TeamReply, error) {
	if strings.TrimSpace(op.Text) == "" {
		return nil, invalidf("nothing to send")
	}
	h.mu.Lock()
	s, err := h.findControlledMemberLocked(caller, op.Session)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	ref := cloneRef(s.sum.Ref)
	h.mu.Unlock()
	if _, err := h.sayForTeam(ref, op.Text); err != nil {
		return nil, err
	}
	h.answeredEscalation(sessionKey(ref))
	h.dropRelay(caller, sessionKey(ref))
	return h.replyAbout(ref, "sent to %s")
}

// replyAbout is a reply with one member, its title in the message.
func (h *Hub) replyAbout(ref *pb.SessionRef, format string) (*pb.TeamReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(ref)]
	if s == nil {
		return &pb.TeamReply{Message: fmt.Sprintf(format, ref.GetSessionId())}, nil
	}
	mem := h.memberLocked(s)
	return &pb.TeamReply{Members: []*pb.TeamMember{mem}, Message: fmt.Sprintf(format, mem.Title)}, nil
}

// membersLocked resolves names, or all the caller's direct children.
func (h *Hub) membersLocked(caller string, names []string) ([]*session, error) {
	var out []*session
	if len(names) == 0 {
		for _, s := range h.sessions {
			if sessionKey(s.sum.Parent) == caller || h.keeperSeesUserLeaderLocked(caller, s.sum) {
				out = append(out, s)
			}
		}
		slices.SortFunc(out, func(a, b *session) int { return cmp.Compare(sessionKey(a.sum.Ref), sessionKey(b.sum.Ref)) })
		return out, nil
	}
	for _, n := range names {
		s, err := h.findMemberLocked(caller, n)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func (h *Hub) keeperSeesUserLeaderLocked(caller string, leader *pb.SessionSummary) bool {
	k := h.sessions[caller]
	return leader.UserDriven && k != nil && k.sum.Role == pb.SessionRole_SESSION_ROLE_KEEPER &&
		leader.ProjectId != "" && k.sum.ProjectId == leader.ProjectId && h.sameFilesLocked(k.sum.Ref, leader.Ref)
}

func (h *Hub) teamStatus(caller string, op *pb.TeamStatus) (*pb.TeamReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ss, err := h.membersLocked(caller, op.Sessions)
	if err != nil {
		return nil, err
	}
	r := &pb.TeamReply{}
	for _, s := range ss {
		m := h.memberLocked(s)
		if s.sum.UserDriven {
			m.Title += " (driven by the user)"
		}
		r.Members = append(r.Members, m)
	}
	if len(ss) == 0 {
		r.Message = "no team members yet"
	}
	return r, nil
}
