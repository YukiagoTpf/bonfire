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
		m.Agent = ""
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
		envKey := m.MachineId + "/" + m.EnvId
		var parent *pb.SessionRef
		projectID := ""
		if userDriven {
			if h.machines[m.MachineId].GetHubId() != "" {
				return protocol.Errorf(protocol.CodeUnsupported, "teams are not supported over a hub link")
			}
			m.Role = pb.SessionRole_SESSION_ROLE_LEADER
			m.TaskTitle = teamTaskTitle(title, m.Prompt)
			projectID = h.deepestLocked(m.MachineId, m.EnvId, m.Cwd)
			if p := h.ledger.projects[projectID]; p != nil {
				m.Workspace = p.Name
				parent, _ = h.keeperTargetLocked(p, &pb.ProjectLocation{MachineId: m.MachineId, EnvId: m.EnvId})
			}
		}
		resuming := h.resumedPlaceLocked(m)
		if resuming != nil && resuming.sum.Worktree != nil && resuming.worktreeRemoving {
			return protocol.Errorf("busy", "正在删除这个会话的 worktree。")
		}
		p := effectPlan{UserLeader: userDriven, Project: projectID}
		if parent != nil {
			p.Parent = sessionKey(parent)
		}
		if resuming != nil {
			p.Resume = sessionKey(resuming.sum.Ref)
		}
		if err := h.queueStartLocked(t, m, p); err != nil {
			return err
		}
		t.after = func() { h.reserveStartLocked(envKey, p) }
		return nil
	})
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
