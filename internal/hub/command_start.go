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
	case p.Fire:
		key = "start/fire"
	case t.Kind == "keeper":
		key = "keeper/" + p.Project
	case p.Parent != "" && !p.UserLeader:
		key = p.Parent
	}
	t.enqueue(key, "start", req, p)
	return nil
}

func (h *Hub) reserveStartLocked(env string, p effectPlan) {
	if p.UserLeader {
		if h.userLeaderStarts == nil {
			h.userLeaderStarts = map[string]int{}
		}
		h.userLeaderStarts[env]++
	}
	if p.Fire {
		h.ledger.fireStarting = true
	}
	if s := h.sessions[p.Resume]; s != nil && s.sum.Worktree != nil {
		s.worktreeResuming++
	}
}

func (h *Hub) releaseStartLocked(env string, p effectPlan) {
	if p.UserLeader {
		if h.userLeaderStarts[env] <= 1 {
			delete(h.userLeaderStarts, env)
		} else {
			h.userLeaderStarts[env]--
		}
	}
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
		h.releaseStartLocked(m.MachineId+"/"+m.EnvId, p)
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
	}
	if t.Kind == "start" && !p.UserLeader && !p.Fire {
		if old := h.sessions[p.Resume]; old != nil && old.sum.UserDriven && got.GetRef().GetSessionId() == old.sum.Ref.SessionId {
			got.Role, got.Parent, got.UserDriven = old.sum.Role, cloneRef(old.sum.Parent), true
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
	s.sum.Role, s.sum.Parent = m.Role, nil
	if p.Parent != "" {
		s.sum.Parent = splitKey(p.Parent)
	}
	s.sum.ProjectId = h.deepestLocked(m.MachineId, m.EnvId, projectDirForSession(s.sum))
	if p.UserLeader {
		s.sum.UserDriven = true
		s.sum.ProjectId = p.Project
		s.sum.WorkspaceName = orElse(m.Workspace, s.sum.WorkspaceName)
	}
	if p.Fire {
		s.sum.Role, s.sum.ProjectId, s.sum.RepoKey = fireKeeperRole, "", ""
	}
	s.sum.State = h.stateLocked(s.sum)
	t.objects = []proto.Message{s.sum}
	if m.Role == pb.SessionRole_SESSION_ROLE_LEADER && (p.UserLeader || p.Parent != "") && h.findTaskLocked(key) == nil {
		t.task = h.newTaskLocked(s.sum, m.Prompt)
	}
	if m.Role == pb.SessionRole_SESSION_ROLE_WORKER {
		// Persist the new handler with the launch. Tell it only after commit.
		if hd := h.cardHandlerLocked(key); hd != nil {
			cards := h.unassignedWorkerCardsLocked(key)
			for _, ix := range cards {
				ix.HandledBy = cloneRef(hd.sum.Ref)
				t.objects = append(t.objects, ix)
			}
			undo, after := t.undo, t.after
			t.undo = func() {
				undo()
				for _, ix := range cards {
					ix.HandledBy = nil
				}
			}
			t.after = func() {
				after()
				for _, ix := range cards {
					h.handToLocked(ix, hd, h.now())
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
	switch t.Kind {
	case "spawn":
		h.finishSpawnLocked(t, e, s)
	case "keeper":
		t.keeper(s, true)
	default:
		t.reply = sessionStartReply(s.sum)
	}
}
