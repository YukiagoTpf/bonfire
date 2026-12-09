package hub

import (
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	worktreeStartTimeout  = 120 * time.Second
	worktreeRemoveTimeout = 60 * time.Second
	worktreeActive        = pb.WorktreeState_WORKTREE_STATE_ACTIVE
	worktreeAsk           = pb.WorktreeState_WORKTREE_STATE_ASK
	worktreeKept          = pb.WorktreeState_WORKTREE_STATE_KEPT
	worktreeRemoved       = pb.WorktreeState_WORKTREE_STATE_REMOVED
)

func startSessionTimeout(m *pb.StartSession) time.Duration {
	if m.GetWorktree() != nil {
		return worktreeStartTimeout
	}
	return startTimeout
}

func worktreeUnsupported() error {
	return protocol.Errorf(protocol.CodeUnsupported, "这个运行环境不支持新开或删除 worktree。")
}

func (h *Hub) routeAppStartLocked(m *pb.StartSession) error {
	if err := h.routeStartLocked(m); err != nil {
		return err
	}
	if m.GetWorktree() != nil && !h.hasWorktreeEnvLocked(m.MachineId, m.EnvId) {
		return worktreeUnsupported()
	}
	return nil
}

func (h *Hub) hasWorktreeEnvLocked(machine, env string) bool {
	return h.machines[machine].GetHubId() == "" && protocol.HasCap(h.envs[machine+"/"+env].GetCaps(), protocol.EnvCapWorktrees)
}

// projectDirForSession matches a worktree subfolder at its original
// location in the checkout, including projects added below the repo root.
func projectDirForSession(s *pb.SessionSummary) string {
	w := s.GetWorktree()
	if w != nil {
		dir, root, cwd := directoryPath(w.Dir), directoryPath(w.RepoRoot), directoryPath(s.Cwd)
		if root != "" && containsDir(dir, cwd) {
			relative := strings.TrimPrefix(cwd, dir)
			if relative == "" {
				return w.RepoRoot
			}
			return strings.TrimSuffix(root, "/") + relative
		}
	}
	return s.Cwd
}

func sameWorktree(a, b *pb.SessionWorktree) bool {
	return a != nil && b != nil && a.Dir == b.Dir && a.Branch == b.Branch && a.Base == b.Base && a.RepoRoot == b.RepoRoot
}

// applyWorktreeReport keeps the hub's decision across reports of an ended
// session. An ACTIVE report from a running session starts that cycle again.
func applyWorktreeReport(s *pb.SessionSummary, reported *pb.SessionWorktree) bool {
	old := s.Worktree
	w := reported
	if w == nil {
		w = old
	}
	state := w.GetState()
	switch {
	case sameWorktree(old, w) && (old.State == worktreeKept || old.State == worktreeRemoved) &&
		state != worktreeRemoved && !(state == worktreeActive && running(s)):
		state = old.State
	case !running(s) && state == worktreeActive:
		state = worktreeAsk
	case running(s) && state == worktreeAsk:
		state = worktreeActive
	}
	if w != nil && w.State != state {
		w = proto.CloneOf(w)
		w.State = state
	}
	if proto.Equal(old, w) {
		return false
	}
	s.Worktree = proto.CloneOf(w)
	return true
}

func (h *Hub) resolveWorktree(op *pb.ResolveWorktree) (*pb.WorktreeResult, error) {
	ref := op.GetSession()
	if !validID(ref.GetMachineId()) || !validID(ref.GetEnvId()) || !validID(ref.GetSessionId()) {
		return nil, invalidf("missing session")
	}
	key := sessionKey(ref)
	h.mu.Lock()
	s := h.sessions[key]
	if s == nil || s.sum.Worktree == nil {
		h.mu.Unlock()
		return nil, errNotFound("session worktree")
	}
	if running(s.sum) || s.worktreeRemoving || s.worktreeResuming > 0 {
		h.mu.Unlock()
		return nil, protocol.Errorf("busy", "会话仍在运行或正在处理 worktree。")
	}
	w := s.sum.Worktree
	switch op.GetAction() {
	case pb.WorktreeAction_WORKTREE_ACTION_KEEP:
		if w.State == worktreeRemoved {
			h.mu.Unlock()
			return nil, errNotFound("session worktree")
		}
		err := h.setWorktreeStateLocked(s, worktreeKept)
		h.mu.Unlock()
		return &pb.WorktreeResult{Done: true}, err
	case pb.WorktreeAction_WORKTREE_ACTION_DELETE:
		if w.State == worktreeRemoved {
			h.mu.Unlock()
			return &pb.WorktreeResult{Done: true}, nil
		}
	default:
		h.mu.Unlock()
		return nil, invalidf("unknown worktree action")
	}
	if !h.envConnectedLocked(ref.MachineId, ref.EnvId) {
		h.mu.Unlock()
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	if !h.hasWorktreeEnvLocked(ref.MachineId, ref.EnvId) {
		h.mu.Unlock()
		return nil, worktreeUnsupported()
	}
	s.worktreeRemoving = true
	h.mu.Unlock()

	reply, err := h.forward(ref.MachineId, ref.EnvId, &pb.Envelope{Body: &pb.Envelope_RemoveWorktree{RemoveWorktree: &pb.RemoveWorktree{
		EnvId: ref.EnvId, Dir: w.Dir, Branch: w.Branch, Base: w.Base, Force: op.Force,
	}}}, worktreeRemoveTimeout)

	h.mu.Lock()
	defer h.mu.Unlock()
	s.worktreeRemoving = false
	if err != nil {
		return nil, err
	}
	result := reply.GetWorktreeResult()
	if result == nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "the daemon did not return a worktree result")
	}
	if current := h.sessions[key]; result.Done && current != nil && !running(current.sum) && sameWorktree(current.sum.Worktree, w) {
		if err := h.setWorktreeStateLocked(current, worktreeRemoved); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (h *Hub) setWorktreeStateLocked(s *session, state pb.WorktreeState) error {
	if s.sum.Worktree.State == state {
		return nil
	}
	before := s.sum
	s.sum = proto.CloneOf(before)
	s.sum.Worktree.State = state
	if err := h.publishWithLocked([]proto.Message{s.sum}, nil, nil); err != nil {
		s.sum = before
		return err
	}
	return nil
}
