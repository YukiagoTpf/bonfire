package hub

import (
	"fmt"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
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
		m := &pb.StartSession{MachineId: mid, EnvId: env, Cwd: op.Cwd, Launcher: op.Launcher, Prompt: op.Prompt,
			Model: op.Model, Effort: op.Effort, PermissionMode: op.PermissionMode, Role: role, TaskTitle: op.Title, TaskId: op.TaskId}
		return h.queueChildLocked(t, m, c.sum, false)
	})
	return rep.GetTeamReply(), err
}

func workerRuntime(env *pb.Env) error {
	if env.GetHostKind() != runtimeHostKind || !protocol.HasCap(env.GetCaps(), protocol.EnvCapTeamLimits) {
		return protocol.Errorf(protocol.CodeUnsupported, "the runtime needs team_limits to start a Worker")
	}
	return nil
}

// Agent and owner starts freeze the same parent, launch defaults and quota key.
func (h *Hub) queueChildLocked(t *transition, m *pb.StartSession, parent *pb.SessionSummary, user bool) error {
	if parent.FinishedAtMs != 0 {
		return invalidf("the parent session has finished")
	}
	m.Cwd, m.Launcher = orElse(m.Cwd, parent.Cwd), orElse(m.Launcher, parent.Launcher)
	m.Workspace, m.TaskTitle = parent.WorkspaceName, teamTaskTitle(m.TaskTitle, m.Prompt)
	if err := h.routeStartLocked(m); err != nil {
		return err
	}
	if m.TaskId != "" {
		project := h.deepestLocked(m.MachineId, m.EnvId, m.Cwd)
		if parent.Role != pb.SessionRole_SESSION_ROLE_KEEPER || m.Role != pb.SessionRole_SESSION_ROLE_LEADER || parent.ProjectId != project {
			return forbiddenf("only a Keeper can add a Leader to its own project's task")
		}
		if err := h.checkTaskJoinLocked(m.TaskId, project); err != nil {
			return err
		}
	}
	p := effectPlan{Parent: sessionKey(parent.Ref), Prompt: m.Prompt, UserWorker: user}
	if m.Role == pb.SessionRole_SESSION_ROLE_WORKER {
		if s := h.sessions[p.Parent]; s != nil {
			if err := h.streamLocked(p.Parent, s); err != nil {
				return err
			}
			if s.fold.cur != nil && !s.fold.cur.Abandoned && (!user || s.hasOpenTurn()) {
				p.Launch = s.fold.cur.TurnId
			}
		}
		env := h.envs[m.MachineId+"/"+m.EnvId]
		if user {
			if err := workerRuntime(env); err != nil {
				return err
			}
		}
		m.ParentPaneId = parent.PaneId
		if protocol.HasCap(env.GetCaps(), protocol.EnvCapTeamLimits) {
			m.ParentPaneId = parent.Ref.SessionId
		}
		m.Prompt = ""
		m.DeferFirstMessage = user && len(m.Attachments) > 0
	}
	return h.queueStartLocked(t, m, p)
}

func (h *Hub) finishSpawnLocked(t *transition, e *effect, s *session) {
	m, p := e.req.GetStartSession(), e.plan
	ref := cloneRef(s.sum.Ref)
	key := sessionKey(ref)
	after := t.after
	t.after = func() {
		after()
		if p.UserWorker {
			return
		}
		h.spawnedLocked(key)
		h.noteSaidLocked(key, p.Prompt)
		h.markFirstTurnLocked(key, s)
	}
	if m.Role == pb.SessionRole_SESSION_ROLE_WORKER && (strings.TrimSpace(p.Prompt) != "" || len(m.Attachments) > 0) {
		msg := &pb.SendMessage{Session: ref, Text: p.Prompt, Attachments: m.Attachments, ClientMsgId: "first-" + ref.SessionId}
		t.enqueue(key, "send", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: msg}}, effectPlan{First: true, Message: m.TaskTitle})
		return
	}
	if p.UserWorker {
		t.reply = sessionStartReply(s.sum)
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
