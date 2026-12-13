package hub

import (
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) queueStartLocked(t *transition, m *pb.StartSession, p effectPlan) error {
	m.RequestId, m.EffectId = "", ""
	req := &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}}
	if h.daemons[m.MachineId] == nil || !h.canForwardLocked(m.MachineId, m.EnvId, req) {
		return protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	if m.Worktree != nil && !h.hasWorktreeEnvLocked(m.MachineId, m.EnvId) {
		return worktreeUnsupported()
	}
	key := "start/" + t.ID
	switch {
	case p.Resume != "":
		key = p.Resume
		if s := h.sessions[key]; s != nil {
			if s.sum.Worktree != nil && s.worktreeRemoving {
				return protocol.Errorf("busy", "正在删除这个会话的 worktree。")
			}
			h.memberLaunchLocked(m, s.sum)
		}
	case p.Fire:
		key = "start/fire"
	case t.Kind == "keeper":
		key = "keeper/" + p.Project
	case p.Parent != "" && !p.UserLeader:
		key = p.Parent
	}
	t.group = m.TaskId
	if member := h.sessions[p.Resume]; member != nil {
		t.group = member.sum.TaskId
	} else if m.Role == pb.SessionRole_SESSION_ROLE_WORKER {
		if parent := h.sessions[p.Parent]; parent != nil {
			t.group = parent.sum.TaskId
		}
	}
	if err := h.checkGroupBusyLocked(t.group, false); err != nil {
		return err
	}
	t.enqueue(key, "start", req, p)
	return nil
}

// Serialize the hub's current launch settings for a resume or a move.
// This is outbound configuration only. A resume never creates a relation.
func (h *Hub) memberLaunchLocked(m *pb.StartSession, sum *pb.SessionSummary) {
	switch sum.Role {
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		m.TaskTitle = keeperTitle
	case pb.SessionRole_SESSION_ROLE_LEADER:
		m.TaskTitle = clipTitle(orElse(sum.TabName, sessionTitle(sum)), teamTitleMax)
	case pb.SessionRole_SESSION_ROLE_WORKER:
		m.TaskTitle = clipTitle(sessionTitle(sum), teamTitleMax)
		if protocol.HasCap(h.envs[m.MachineId+"/"+m.EnvId].GetCaps(), protocol.EnvCapTeamLimits) {
			m.ParentPaneId = sum.Parent.GetSessionId()
		} else if parent := h.liveLocked(sum.Parent); parent != nil {
			m.ParentPaneId = parent.sum.PaneId
		}
	default:
		return
	}
	m.Role = sum.Role
}

func (h *Hub) reserveStartLocked(p effectPlan) {
	if p.Fire {
		h.ledger.fireStarting = true
	}
	if s := h.sessions[p.Resume]; s != nil && s.sum.Worktree != nil {
		s.worktreeResuming++
	}
}

func (h *Hub) releaseStartLocked(p effectPlan) {
	if p.Fire {
		h.ledger.fireStarting = false
	}
	if s := h.sessions[p.Resume]; s != nil && s.worktreeResuming > 0 {
		s.worktreeResuming--
	}
}

func (h *Hub) finishStartLocked(t *transition, e *effect, rep *pb.Envelope) {
	m, p := e.req.GetStartSession(), e.plan
	t.after = func() {
		h.releaseStartLocked(p)
		if t.Kind == "keeper" {
			delete(h.outbox.keeperStarts, p.Project)
		}
	}
	if t.failure != nil {
		return
	}
	got := proto.CloneOf(rep.GetSessionSummary())
	if got.GetRef() != nil {
		got.Ref.MachineId = m.MachineId
		got.TaskId, got.FinishedAtMs = "", 0
	}
	if t.Kind == "start" && !p.UserLeader && !p.UserWorker && !p.Fire {
		if got != nil {
			got.Role, got.Parent, got.UserDriven = pb.SessionRole_SESSION_ROLE_UNSPECIFIED, nil, false
			if old := h.sessions[p.Resume]; old != nil && got.GetRef().GetSessionId() == old.sum.Ref.SessionId {
				got.Role, got.Parent, got.UserDriven = old.sum.Role, cloneRef(old.sum.Parent), old.sum.UserDriven
				got.TaskId = old.sum.TaskId
				if old.sum.FinishedAtMs != 0 && running(got) {
					h.reopenFinishedLocked(t, old)
				}
			}
		}
		t.reply = sessionStartReply(got)
		return
	}
	if !validID(got.GetRef().GetSessionId()) {
		t.failure = protocol.Errorf(protocol.CodeInternal, "the machine did not say which session it started")
		return
	}
	key := sessionKey(&pb.SessionRef{MachineId: m.MachineId, EnvId: m.EnvId, SessionId: got.Ref.SessionId})
	old := h.sessions[key]
	// A report can precede its reply, but a new start must never replace
	// an existing team member (including its own parent).
	if old != nil && (old.awaitingReport || old.sum.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED) {
		t.failure = protocol.Errorf("conflict", "the machine returned an existing team member for a new launch")
		return
	}
	var snapshot *pb.SessionSummary
	if old != nil {
		snapshot = proto.CloneOf(old.sum)
	}
	t.undo = func() {
		if old == nil {
			delete(h.sessions, key)
		} else {
			old.sum = snapshot
		}
	}
	s := h.startedSessionLocked(m, got)
	s.reportedFire = false
	t.childKey = key
	s.sum.Role, s.sum.Parent, s.sum.UserDriven = m.Role, nil, p.UserLeader || p.UserWorker
	if p.Parent != "" {
		s.sum.Parent = splitKey(p.Parent)
	}
	s.sum.ProjectId = h.deepestLocked(m.MachineId, m.EnvId, projectDirForSession(s.sum))
	if p.UserLeader {
		s.sum.ProjectId = p.Project
		s.sum.WorkspaceName = orElse(m.Workspace, s.sum.WorkspaceName)
	}
	if p.Fire {
		s.sum.Role, s.sum.ProjectId, s.sum.RepoKey = fireKeeperRole, "", ""
	}
	s.sum.State = h.stateLocked(s.sum)
	t.objects = []proto.Message{s.sum}
	if m.Role == pb.SessionRole_SESSION_ROLE_LEADER && (p.UserLeader || p.Parent != "") && h.findTaskLocked(key) == nil {
		if m.TaskId == "" {
			t.task = h.newTaskLocked(s.sum, m.Prompt)
		} else {
			t.task = proto.CloneOf(h.ledger.tasks[m.TaskId])
			t.task.LeaderSessionIds = append(t.task.LeaderSessionIds, key)
			t.task.UpdatedAtMs = h.now().UnixMilli()
			s.sum.TaskId, s.sum.ProjectId = t.task.Id, t.task.ProjectId
		}
	}
	if m.Role == pb.SessionRole_SESSION_ROLE_WORKER {
		if parent := h.sessions[p.Parent]; parent != nil {
			s.sum.TaskId = parent.sum.TaskId
		}
		// Persist the new handler with the launch. Tell it only after commit.
		if hd := h.cardHandlerLocked(key); hd != nil {
			cards := h.unassignedWorkerCardsLocked(key)
			for _, ix := range cards {
				ix.HandledBy = cloneRef(hd.sum.Ref)
				t.objects = append(t.objects, ix)
			}
			undo := t.undo
			t.undo = func() {
				undo()
				for _, ix := range cards {
					ix.HandledBy = nil
				}
			}
		}
	}
	previous := t.after
	t.after = func() {
		previous()
		if p.UserLeader && (!running(s.sum) || s.sum.DoneAtMs != 0) {
			h.taskAfterReportLocked(s.sum)
		}
	}
	switch {
	case t.Kind == "spawn" || p.UserWorker:
		h.finishSpawnLocked(t, e, s)
		if m.Role == pb.SessionRole_SESSION_ROLE_WORKER {
			h.registerWorker(t, p, s.sum)
		}
	case t.Kind == "keeper":
		t.keeper(s, true)
	default:
		t.reply = sessionStartReply(s.sum)
	}
}
