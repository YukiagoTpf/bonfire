package hub

import (
	"fmt"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) commandSpawn(caller, id string, op *pb.TeamSpawn) (*pb.TeamReply, error) {
	rep, err := h.executeCommand("spawn", caller, id, func(t *transition) error {
		c := h.sessions[caller]
		if c == nil {
			return errNotFound("caller")
		}
		role := below(c.sum.Role)
		if role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
			return forbiddenf("a %s may not spawn sessions; ask your leader (bonfire team escalate)", roleName(c.sum.Role))
		}
		if op.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED && op.Role != role {
			return forbiddenf("a %s may only spawn a %s", roleName(c.sum.Role), roleName(role))
		}
		mid, env, err := h.targetMachineLocked(c.sum, op.Machine)
		if err != nil {
			return err
		}
		m := &pb.StartSession{MachineId: mid, EnvId: env, Cwd: orElse(op.Cwd, c.sum.Cwd), Launcher: orElse(op.Launcher, c.sum.Launcher),
			Prompt: op.Prompt, Workspace: c.sum.WorkspaceName, Model: op.Model, Effort: op.Effort, PermissionMode: op.PermissionMode, Role: role, TaskTitle: teamTaskTitle(op.Title, op.Prompt)}
		if role == pb.SessionRole_SESSION_ROLE_WORKER {
			m.ParentPaneId = c.sum.PaneId
			m.Prompt = ""
		}
		if err := h.routeStartLocked(m); err != nil {
			return err
		}
		return h.queueStartLocked(t, m, effectPlan{Parent: caller, Prompt: op.Prompt})
	})
	return rep.GetTeamReply(), err
}

func (h *Hub) finishSpawnLocked(t *transition, e *effect, s *session) {
	m, p := e.req.GetStartSession(), e.plan
	ref := cloneRef(s.sum.Ref)
	key := sessionKey(ref)
	after := t.after
	t.after = func() {
		after()
		h.spawnedLocked(key)
		h.noteSaidLocked(key, p.Prompt)
		h.markFirstTurnLocked(key, s)
	}
	if m.Role == pb.SessionRole_SESSION_ROLE_WORKER && strings.TrimSpace(p.Prompt) != "" {
		msg := &pb.SendMessage{Session: ref, Text: p.Prompt, ClientMsgId: "first-" + ref.SessionId}
		t.enqueue(key, "send", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: msg}}, effectPlan{First: true, Message: m.TaskTitle})
		return
	}
	t.teamReply(h.spawnReplyLocked(s, ref, m.TaskTitle))
}

func (h *Hub) spawnReplyLocked(s *session, ref *pb.SessionRef, title string) *pb.TeamReply {
	mem := &pb.TeamMember{Ref: ref, Role: pb.SessionRole_SESSION_ROLE_WORKER}
	if s != nil {
		mem = h.memberLocked(s)
	}
	return &pb.TeamReply{Members: []*pb.TeamMember{mem}, Message: fmt.Sprintf("started %s %s (%s)", roleName(mem.Role), orElse(title, mem.Title), mem.Ref.SessionId)}
}
