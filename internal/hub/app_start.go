package hub

import (
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (c *clientConn) startSession(in *pb.StartSession) (*pb.Envelope, error) {
	h := c.hub
	scope := ""
	if c.dev != nil {
		scope = c.dev.ID
	}
	return h.executeCommand("start", scope, in.GetRequestId(), func(t *transition) error {
		m := proto.CloneOf(in)
		if m.GetValidateFireKeeperSwap() {
			return forbiddenf("only the hub may validate a Fire Keeper swap")
		}
		if m.GetValidateHeadlessMove() {
			return forbiddenf("only the hub may validate a headless move")
		}
		if m.GetDeferFirstMessage() {
			return forbiddenf("only the hub may defer the first message")
		}
		if m.TaskId != "" {
			if c.dev == nil || c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
				return forbiddenf("only owners can join a task")
			}
			if !c.taskGroups.Load() || !c.userLeaders.Load() {
				return protocol.Errorf(protocol.CodeUnsupported, "task_groups and user_leaders are required")
			}
			if m.Role != pb.SessionRole_SESSION_ROLE_LEADER || m.ResumeAgentSessionId != "" || m.ParentSessionId != "" {
				return invalidf("task_id requires a new Leader")
			}
		}
		m.Agent = ""
		if m.ParentSessionId != "" || m.Role == pb.SessionRole_SESSION_ROLE_WORKER && c.userWorkers.Load() {
			if c.dev == nil || c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
				return forbiddenf("only owners can start Workers")
			}
			if !c.userWorkers.Load() {
				return protocol.Errorf(protocol.CodeUnsupported, "user_workers capability is required")
			}
			return h.prepareWorkerLocked(t, m)
		}
		if m.GetRole() == fireKeeperRole {
			if !c.supportsLedger() {
				return ledgerUnsupported()
			}
			if m.GetWorktree() != nil {
				return invalidf("Fire Keeper uses its own directory")
			}
			return h.prepareFireStartLocked(t, m)
		}
		userDriven := c.userLeaders.Load() && m.Role == pb.SessionRole_SESSION_ROLE_LEADER && m.ResumeAgentSessionId == ""
		title := m.TaskTitle
		m.Role, m.ParentPaneId, m.TaskTitle = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "", ""
		if err := h.routeAppStartLocked(m); err != nil {
			return err
		}
		if s := h.runningElsewhereLocked(m); s != nil {
			reply := sessionStartReply(proto.CloneOf(s))
			t.reply = reply
			return nil
		}
		if h.resumingMovingSessionLocked(m) {
			return protocol.Errorf("conflict", "the session is moving to headless")
		}
		if h.resumesFireKeeperLocked(m) {
			return invalidf("start a new Fire Keeper instead of resuming the old session")
		}
		var parent *pb.SessionRef
		projectID := ""
		if userDriven {
			if h.machines[m.MachineId].GetHubId() != "" {
				return protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
			}
			m.Role = pb.SessionRole_SESSION_ROLE_LEADER
			m.TaskTitle = teamTaskTitle(title, m.Prompt)
			projectID = h.deepestLocked(m.MachineId, m.EnvId, m.Cwd)
			if err := h.checkTaskJoinLocked(m.TaskId, projectID); err != nil {
				return err
			}
			if p := h.ledger.projects[projectID]; p != nil {
				m.Workspace = p.Name
				parent, _ = h.keeperTargetLocked(p, &pb.ProjectLocation{MachineId: m.MachineId, EnvId: m.EnvId})
			}
		}
		p := effectPlan{UserLeader: userDriven, Project: projectID}
		if parent != nil {
			p.Parent = sessionKey(parent)
		}
		if id := m.ResumeAgentSessionId; validID(id) {
			if existing := h.sessionOnFilesLocked(m.MachineId, m.EnvId, id); existing != nil {
				p.Resume = sessionKey(existing.sum.Ref)
			}
		}
		if err := h.queueStartLocked(t, m, p); err != nil {
			return err
		}
		t.after = func() { h.reserveStartLocked(p) }
		return nil
	})
}

func (h *Hub) prepareWorkerLocked(t *transition, m *pb.StartSession) error {
	if m.Role != pb.SessionRole_SESSION_ROLE_WORKER || m.ResumeAgentSessionId != "" {
		return invalidf("parent_session_id is only for starting a new Worker")
	}
	ref := &pb.SessionRef{MachineId: m.MachineId, EnvId: m.EnvId, SessionId: m.ParentSessionId}
	if !validID(ref.MachineId) || !validID(ref.EnvId) || !validID(ref.SessionId) {
		return invalidf("missing or invalid parent Leader reference")
	}
	for _, file := range m.Attachments {
		if !protocol.ValidBlobID(file.GetBlobId()) {
			return invalidf("invalid first message attachment")
		}
	}
	if err := h.checkWorkerParentLocked(ref); err != nil {
		return err
	}
	m.ParentSessionId, m.ParentPaneId = "", ""
	return h.queueChildLocked(t, m, h.sessions[sessionKey(ref)].sum, true)
}

func (h *Hub) checkWorkerParentLocked(ref *pb.SessionRef) error {
	leader := h.sessions[sessionKey(ref)]
	switch {
	case leader == nil:
		return errNotFound("parent Leader")
	case leader.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER:
		return invalidf("the parent session must be a Leader")
	case !running(leader.sum) || leader.sum.DoneAtMs != 0 || leader.sum.FinishedAtMs != 0 || paneUnverified(leader.sum):
		return invalidf("the parent Leader has ended")
	case h.machines[ref.MachineId].GetHubId() != "":
		return protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
	case !h.envOnlineLocked(ref.MachineId, ref.EnvId):
		return protocol.Errorf(protocol.CodeEnvOffline, "the parent Leader's environment is offline")
	}
	return nil
}

func (h *Hub) prepareFireStartLocked(t *transition, m *pb.StartSession) error {
	if m.GetResumeAgentSessionId() != "" {
		return invalidf("Fire Keeper starts as a new session")
	}
	if h.ledger.fireStarting || swapBlocksStart(h.ledger.fireSwap) {
		return protocol.Errorf("conflict", "Fire Keeper is already starting")
	}
	for _, s := range h.sessions {
		if s.sum.Role == fireKeeperRole && running(s.sum) && s.sum.ContinuedBy == "" {
			return protocol.Errorf("conflict", "Fire Keeper already exists")
		}
	}
	d := h.daemons[m.GetMachineId()]
	env := h.envs[m.GetMachineId()+"/"+m.GetEnvId()]
	if d == nil || d.link != nil || env.GetHostKind() != runtimeHostKind {
		return invalidf("Fire Keeper needs a local runtime environment")
	}
	wireRole := protocol.HasCap(d.caps, protocol.CapLedger)
	if !wireRole && m.GetCwd() == "" {
		return invalidf("the current runtime needs a working directory for Fire Keeper")
	}

	if !protocol.HasCap(d.caps, protocol.CapRuntime) {
		return protocol.Errorf(protocol.CodeUnsupported, "the machine does not support runtime")
	}
	if !wireRole {
		m.Role = pb.SessionRole_SESSION_ROLE_UNSPECIFIED
	}
	m.ParentPaneId, m.TaskTitle, m.Workspace = "", "", ""
	if err := h.queueStartLocked(t, m, effectPlan{Fire: true}); err != nil {
		return err
	}
	t.after = func() { h.ledger.fireStarting = true }
	return nil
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
