package runtimeenv

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// sessionWorktree is immutable once published in a session or its record.
type sessionWorktree struct {
	repogit.Worktree
	Removed    bool `json:"removed,omitempty"`
	BranchKept bool `json:"branch_kept,omitempty"`
}

func (w *sessionWorktree) report() *pb.SessionWorktree {
	if w == nil {
		return nil
	}
	state := pb.WorktreeState_WORKTREE_STATE_ACTIVE
	if w.Removed {
		state = pb.WorktreeState_WORKTREE_STATE_REMOVED
	}
	return &pb.SessionWorktree{Dir: w.Dir, Branch: w.Branch, Base: w.Base, RepoRoot: w.RepoRoot, State: state}
}

func (w *sessionWorktree) matches(m *pb.RemoveWorktree) bool {
	return w != nil && w.Dir == m.GetDir() && w.Branch == m.GetBranch() && w.Base == m.GetBase()
}

func (e *Env) openStartedSession(ctx context.Context, ad runtime.Adapter, l runtime.LauncherConfig, key, cwd, resume string,
	opts runtime.SessionOptions, m *pb.StartSession, prior *SessionRecord,
) (*rtSession, error) {
	if prior != nil {
		if m.GetWorktree() != nil {
			return nil, protocol.Errorf(protocol.CodeInvalid, "恢复会话时不能替换已记录的工作树")
		}
		if !prior.Worktree.Removed && cwd != prior.State.Cwd {
			return nil, protocol.Errorf(protocol.CodeForbidden, "请在会话原有的工作树目录恢复")
		}
		return e.openNewSession(ctx, ad, l, key, cwd, resume, nil, opts, m, prior.Worktree)
	}
	q := m.GetWorktree()
	if q == nil {
		return e.openNewSession(ctx, ad, l, key, cwd, resume, nil, opts, m, nil)
	}
	if e.stateDir == "" {
		return nil, protocol.Errorf(protocol.CodeInternal, "无法保存工作树会话")
	}
	branch := q.GetBranch()
	if branch == "" {
		prefix := "session-"
		if m.GetRole() == pb.SessionRole_SESSION_ROLE_LEADER {
			prefix = "leader-"
		}
		branch = prefix + e.now().Format("0102") + "-" + randomHex(2)
	}

	e.worktreeMu.Lock()
	w, workCwd, err := repogit.AddWorktree(ctx, cwd, branch, q.GetBase(), e.policy.DirAllowed, e.reservedWorktreeDir)
	e.worktreeMu.Unlock()
	if err != nil {
		return nil, e.worktreeError(err, "无法新建工作树")
	}
	s, err := e.openNewSession(ctx, ad, l, key, workCwd, resume, nil, opts, m, &sessionWorktree{Worktree: w})
	if err != nil {
		e.worktreeMu.Lock()
		cleanupErr := w.Rollback(ctx)
		e.worktreeMu.Unlock()
		if cleanupErr != nil {
			e.log.Warn("worktree rollback failed", "err", cleanupErr)
			return nil, protocol.Errorf(protocol.CodeInternal, "启动失败，无法清理新建的工作树")
		}
	}
	return s, err
}

func (e *Env) reservedWorktreeDir(dir string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	// RemoveWorktree has no session ID. Reserving recorded paths keeps a
	// retry for an older session from matching a later checkout.
	for _, rec := range e.endedWorktrees {
		if rel, err := filepath.Rel(rec.Worktree.Dir, dir); err == nil && rel == "." {
			return true
		}
	}
	for _, s := range e.sessions {
		if s.worktree != nil {
			if rel, err := filepath.Rel(s.worktree.Dir, dir); err == nil && rel == "." {
				return true
			}
		}
	}
	return false
}

func (e *Env) worktreeError(err error, message string) error {
	switch {
	case errors.Is(err, repogit.ErrWorktreeInvalid):
		return protocol.Errorf(protocol.CodeInvalid, "工作目录、分支名或基准提交无效")
	case errors.Is(err, repogit.ErrWorktreeForbidden):
		return protocol.Errorf(protocol.CodeForbidden, "不允许操作该工作树目录或分支")
	default:
		e.log.Warn("worktree operation failed", "err", err)
		return protocol.Errorf(protocol.CodeInternal, "%s", message)
	}
}

// rememberEndedWorktreeLocked keeps the ownership record independent of the
// runner and its transcript. The caller holds e.mu.
func (e *Env) rememberEndedWorktreeLocked(s *rtSession) {
	if s.worktree == nil {
		return
	}
	e.endedWorktrees[s.id] = &SessionRecord{
		SessionKey:    s.key,
		SessionID:     s.id,
		HistoryID:     s.historyID,
		State:         runtime.RunnerState{Ref: s.ref, Cwd: s.cwd, Launcher: cloneLauncher(s.launcher)},
		Title:         s.title,
		WorkspaceName: s.workspaceName,
		Repo:          s.repo,
		Worktree:      s.worktree,
		Role:          int32(s.role),
		Closed:        true,
		CreatedAt:     s.createdAt,
		UpdatedAt:     e.now(),
	}
}

// saveEndedWorktree runs under worktreeMu and the session's persist/turns
// locks. A concurrent resume may already have replaced the closed record.
func (e *Env) saveEndedWorktree(s *rtSession) {
	e.mu.Lock()
	rec := e.endedWorktrees[s.id]
	e.mu.Unlock()
	if rec == nil || rec.SessionKey != s.key {
		return
	}
	snapshot := *rec
	if err := saveSessionRecord(e.stateDir, &snapshot); err != nil {
		e.log.Warn("failed to save ended worktree session", "session", s.id, "err", err)
		return
	}
	removeSessionSidecars(e.stateDir, s.key)
}

func endedWorktreeReport(rec *SessionRecord) *pb.DaemonSession {
	ref := rec.State.Ref
	title := rec.Title
	if title == "" {
		title = filepath.Base(rec.State.Cwd)
	}
	return &pb.DaemonSession{
		SessionId:         rec.SessionID,
		Agent:             string(ref.Agent),
		AgentSessionId:    ref.NativeID,
		Cwd:               rec.State.Cwd,
		Title:             title,
		Launcher:          rec.State.Launcher.Name,
		WorkspaceName:     rec.WorkspaceName,
		Repo:              rec.Repo,
		History:           rec.HistoryID,
		HostStatus:        pb.HostStatus_HOST_STATUS_NOT_RUNNING,
		LaunchedByBonfire: true,
		HooksAttached:     true,
		TeamRole:          pb.SessionRole(rec.Role),
		UpdatedAtMs:       rec.UpdatedAt.UnixMilli(),
		Worktree:          rec.Worktree.report(),
	}
}

// undoWorktreeRegistration restores the closed record (if any) when shutdown
// won the race with registering a newly opened runner. Caller holds worktreeMu.
func (e *Env) undoWorktreeRegistration(initialID, key string) {
	e.mu.Lock()
	rec := e.endedWorktrees[initialID]
	e.mu.Unlock()
	var err error
	if rec == nil {
		err = removeSessionRecord(e.stateDir, key)
	} else {
		snapshot := *rec
		err = saveSessionRecord(e.stateDir, &snapshot)
	}
	if err != nil {
		e.log.Warn("failed to restore worktree record after shutdown", "err", err)
	}
}

func (e *Env) removeWorktree(ctx context.Context, m *pb.RemoveWorktree) (*pb.WorktreeResult, error) {
	if m.GetEnvId() != e.id {
		return nil, protocol.Errorf(protocol.CodeForbidden, "工作树不属于此环境")
	}
	e.worktreeMu.Lock()
	defer e.worktreeMu.Unlock()

	e.mu.Lock()
	var rec *SessionRecord
	for _, candidate := range e.endedWorktrees {
		if candidate.Worktree.matches(m) {
			rec = candidate
			break
		}
	}
	busy := rec != nil && e.activeNative[rec.SessionID] != ""
	for _, s := range e.sessions {
		if s.worktree.matches(m) && !s.worktree.Removed {
			busy = true
			break
		}
		rel, err := filepath.Rel(m.GetDir(), s.cwd)
		if rec != nil && !rec.Worktree.Removed && !s.closed && err == nil && filepath.IsLocal(rel) {
			busy = true
			break
		}
	}
	e.mu.Unlock()
	if busy {
		return nil, refused(pb.Refusal_REFUSAL_BUSY, "会话仍在运行，暂时不能删除工作树")
	}
	if rec == nil || !e.policy.DirAllowed(rec.Worktree.Dir) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "当前环境没有记录这个工作树")
	}
	if rec.Worktree.Removed {
		return &pb.WorktreeResult{Done: true, BranchKept: rec.Worktree.BranchKept}, nil
	}
	result, err := rec.Worktree.Remove(ctx, m.GetForce())
	if err != nil {
		return nil, e.worktreeError(err, "无法删除工作树")
	}
	if result.Done {
		worktree := *rec.Worktree
		worktree.Removed = true
		worktree.BranchKept = result.BranchKept
		removed := *rec
		removed.Worktree = &worktree
		if err := saveSessionRecord(e.stateDir, &removed); err != nil {
			return nil, e.worktreeError(err, "无法保存工作树删除结果")
		}
		e.mu.Lock()
		e.endedWorktrees[rec.SessionID] = &removed
		e.mu.Unlock()
	}
	return &pb.WorktreeResult{Done: result.Done, BranchKept: result.BranchKept,
		UncommittedFiles: result.UncommittedFiles, UnmergedCommits: result.UnmergedCommits}, nil
}
