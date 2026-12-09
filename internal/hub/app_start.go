package hub

import (
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (c *clientConn) startSession(m *pb.StartSession) (*pb.Envelope, error) {
	h := c.hub
	if m.GetValidateFireKeeperSwap() {
		return nil, forbiddenf("only the hub may validate a Fire Keeper swap")
	}
	if m.GetValidateHeadlessMove() {
		return nil, forbiddenf("only the hub may validate a headless move")
	}
	m.Agent = ""
	if m.GetRole() == fireKeeperRole {
		if !c.supportsLedger() {
			return nil, ledgerUnsupported()
		}
		if m.GetWorktree() != nil {
			return nil, invalidf("Fire Keeper uses its own directory")
		}
		s, err := h.startFireKeeper(m)
		return wrap(sessionStartReply(s), err)
	}

	userDriven := c.userLeaders.Load() && m.Role == pb.SessionRole_SESSION_ROLE_LEADER && m.ResumeAgentSessionId == ""
	title := m.TaskTitle
	m.Role, m.ParentPaneId, m.TaskTitle = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "", ""
	h.mu.Lock()
	if err := h.routeAppStartLocked(m); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if s := h.runningElsewhereLocked(m); s != nil {
		reply := sessionStartReply(proto.CloneOf(s))
		h.mu.Unlock()
		return reply, nil
	}
	if h.resumingMovingSessionLocked(m) {
		h.mu.Unlock()
		return nil, protocol.Errorf("conflict", "the session is moving to headless")
	}
	if h.resumesFireKeeperLocked(m) {
		h.mu.Unlock()
		return nil, invalidf("start a new Fire Keeper instead of resuming the old session")
	}
	envKey := m.MachineId + "/" + m.EnvId
	var parent *pb.SessionRef
	projectID := ""
	if userDriven {
		if h.machines[m.MachineId].GetHubId() != "" {
			h.mu.Unlock()
			return nil, protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
		}
		m.Role = pb.SessionRole_SESSION_ROLE_LEADER
		m.TaskTitle = teamTaskTitle(title, m.Prompt)
		projectID = h.deepestLocked(m.MachineId, m.EnvId, m.Cwd)
		if p := h.ledger.projects[projectID]; p != nil {
			m.Workspace = p.Name
			parent, _ = h.keeperTargetLocked(p, &pb.ProjectLocation{MachineId: m.MachineId, EnvId: m.EnvId})
		}
		if h.userLeaderStarts == nil {
			h.userLeaderStarts = map[string]int{}
		}
		h.userLeaderStarts[envKey]++
	}
	resuming := h.resumedPlaceLocked(m)
	resumingWorktree := resuming != nil && resuming.sum.Worktree != nil
	if resumingWorktree {
		if resuming.worktreeRemoving {
			h.mu.Unlock()
			return nil, protocol.Errorf("busy", "正在删除这个会话的 worktree。")
		}
		resuming.worktreeResuming++
	}
	h.mu.Unlock()

	reply, err := h.forward(m.MachineId, m.EnvId, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}}, startSessionTimeout(m))
	h.mu.Lock()
	defer h.mu.Unlock()
	if resumingWorktree {
		resuming.worktreeResuming--
	}
	if userDriven {
		if h.userLeaderStarts[envKey]--; h.userLeaderStarts[envKey] == 0 {
			delete(h.userLeaderStarts, envKey)
		}
	}
	if err != nil {
		return nil, err
	}
	got := reply.GetSessionSummary()
	if !userDriven {
		if got.GetRef() != nil {
			got.Ref.MachineId = m.MachineId
		}
		if resuming != nil && resuming.sum.UserDriven && got.GetRef().GetSessionId() == resuming.sum.Ref.SessionId {
			got.Role, got.Parent, got.UserDriven = resuming.sum.Role, cloneRef(resuming.sum.Parent), true
		}
		return reply, nil
	}
	if !validID(got.GetRef().GetSessionId()) {
		return nil, protocol.Errorf(protocol.CodeInternal, "the machine did not say which session it started")
	}
	s := h.startedSessionLocked(m, got)
	s.sum.Role, s.sum.Parent, s.sum.UserDriven = m.Role, parent, true
	s.sum.ProjectId = projectID
	s.sum.WorkspaceName = orElse(m.Workspace, s.sum.WorkspaceName)
	s.sum.State = h.stateLocked(s.sum)
	if err := h.createTaskLocked(s.sum, m.Prompt); err != nil {
		return nil, err
	}
	if !running(s.sum) || s.sum.DoneAtMs != 0 {
		h.taskAfterReportLocked(s.sum)
	}
	return sessionStartReply(proto.CloneOf(s.sum)), nil
}

func sessionStartReply(s *pb.SessionSummary) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: s}}
}

func teamTaskTitle(title, prompt string) string {
	if title := clipTitle(title, teamTitleMax); title != "" {
		return title
	}
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	return clipTitle(line, teamTitleMax)
}
