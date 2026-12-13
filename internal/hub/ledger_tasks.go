package hub

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) findTaskLocked(leader string) *pb.Task {
	return h.ledger.tasks[h.ledger.byLeader[leader]]
}

// A task stays keyed to its project while its Leader continues or ends.
// Clients that last saw it before archival need a tombstone on catch-up.
func (l *ledgerState) appendFleetTask(fleet *pb.FleetUpdate, t *pb.Task) {
	if l.archived.projects[t.ProjectId] == nil {
		fleet.Tasks = append(fleet.Tasks, t)
	} else if !fleet.Full {
		fleet.Deleted = append(fleet.Deleted, &pb.Deleted{Kind: kindTask, Key: t.Id})
	}
}

func (h *Hub) writeTaskLocked(t *pb.Task, text, event string, objects ...proto.Message) error {
	return h.writeTaskWithLocked(t, text, event, nil, objects...)
}

func (h *Hub) writeTaskWithLocked(t *pb.Task, text, event string, also func(*sql.Tx) error, objects ...proto.Message) error {
	var entry *pb.LedgerEntry
	write := also
	var inserted bool
	if t.ProjectId != "" && text != "" {
		entry = h.entry(t.ProjectId, pb.LedgerSource_LEDGER_SOURCE_TASK, ledgerText(text), t.Id)
		write = func(tx *sql.Tx) (err error) {
			inserted, err = insertLedgerEntry(tx, entry, "task:"+t.Id+":"+event)
			if err == nil && also != nil {
				return also(tx)
			}
			return err
		}
	}
	if err := h.publishWithLocked(append(objects, t), nil, write); err != nil {
		return err
	}
	h.ledger.retainTask(t)
	if inserted {
		h.pushLedgerLocked(&pb.LedgerUpdate{ProjectId: entry.ProjectId, Entries: []*pb.LedgerEntry{entry}})
	}
	return nil
}

func (h *Hub) createTaskLocked(s *pb.SessionSummary, goal string) error {
	leader := sessionKey(s.Ref)
	if existing := h.findTaskLocked(leader); existing != nil {
		s.TaskId = existing.Id
		return h.publishWithLocked([]proto.Message{s}, nil, nil)
	}
	t := h.newTaskLocked(s, goal)
	return h.writeTaskLocked(t, "新任务："+t.Goal, "created", s)
}

func (h *Hub) newTaskLocked(s *pb.SessionSummary, goal string) *pb.Task {
	leader := sessionKey(s.Ref)
	now := h.now().UnixMilli()
	s.TaskId = ledgerID()
	return &pb.Task{
		Id: s.TaskId, ProjectId: s.ProjectId, LeaderSessionId: leader, LeaderSessionIds: []string{leader}, Goal: clipTo(strings.TrimSpace(goal), 4000), Dir: s.Cwd,
		State: pb.TaskState_TASK_STATE_PLANNING, CreatedAtMs: now, UpdatedAtMs: now, Acceptance: &pb.TaskAcceptance{},
		Branch: s.GetWorktree().GetBranch(),
	}
}

// Interrupted tasks can still resume or be settled by the owner.
func taskFinished(state pb.TaskState) bool {
	return state == pb.TaskState_TASK_STATE_DONE || state == pb.TaskState_TASK_STATE_FAILED
}

func taskStateName(state pb.TaskState) string {
	switch state {
	case pb.TaskState_TASK_STATE_PLANNING:
		return "规划中"
	case pb.TaskState_TASK_STATE_WORKING:
		return "进行中"
	case pb.TaskState_TASK_STATE_WAITING:
		return "等待"
	case pb.TaskState_TASK_STATE_REVIEW:
		return "待验收"
	case pb.TaskState_TASK_STATE_DONE:
		return "已完成"
	case pb.TaskState_TASK_STATE_FAILED:
		return "失败"
	case pb.TaskState_TASK_STATE_INTERRUPTED:
		return "中断"
	}
	return ""
}

func (h *Hub) taskAfterReportLocked(s *pb.SessionSummary) {
	if moveInProgress(s.HeadlessMove) {
		return
	}
	old := h.findTaskLocked(sessionKey(s.Ref))
	if old == nil {
		return
	}
	projectKnown := old.ProjectId == "" && s.ProjectId != ""
	branch := ""
	if old.LeaderSessionId == sessionKey(s.Ref) {
		branch = s.GetWorktree().GetBranch()
	}
	if projectKnown || (branch != "" && old.Branch != branch) {
		t := proto.CloneOf(old)
		text := ""
		if projectKnown {
			t.ProjectId = s.ProjectId
			text = "新任务：" + t.Goal
		}
		t.Branch = orElse(branch, t.Branch)
		t.UpdatedAtMs = h.now().UnixMilli()
		if err := h.writeTaskLocked(t, text, "created"); err != nil {
			h.log.Error("updating task project or branch failed", "err", err)
			return
		}
		old = t
	}
	if s.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		if err := h.finishTaskLocked(s); err != nil {
			h.log.Error("finishing task failed", "err", err)
		}
	} else if old.State == pb.TaskState_TASK_STATE_INTERRUPTED {
		if err := h.setTaskStateLocked(old, pb.TaskState_TASK_STATE_WORKING, "继续"); err != nil {
			h.log.Error("resuming task failed", "err", err)
		}
	}
}

func (h *Hub) finishTaskLocked(s *pb.SessionSummary) error {
	old := h.findTaskLocked(sessionKey(s.Ref))
	if old == nil || taskFinished(old.State) {
		return nil
	}
	for _, key := range old.LeaderSessionIds {
		if peer := h.sessions[key]; peer != nil && key != sessionKey(s.Ref) && running(peer.sum) && peer.sum.FinishedAtMs == 0 && peer.sum.DoneAtMs == 0 {
			return nil
		}
	}
	state := pb.TaskState_TASK_STATE_DONE
	if s.DoneAtMs == 0 {
		if old.State == pb.TaskState_TASK_STATE_INTERRUPTED {
			return nil // acknowledgement alone leaves the task open
		}
		if s.Trouble.GetKind() == interruptedTrouble {
			state = pb.TaskState_TASK_STATE_INTERRUPTED
		}
	}
	return h.setTaskStateLocked(old, state, taskStateName(state))
}

func (h *Hub) setTaskStateLocked(old *pb.Task, state pb.TaskState, verb string, objects ...proto.Message) error {
	t := proto.CloneOf(old)
	t.State, t.UpdatedAtMs = state, h.now().UnixMilli()
	return h.writeTaskLocked(t, verb+"："+t.Goal, fmt.Sprintf("state:%d", h.rev+1), objects...)
}

func (h *Hub) moveTaskLocked(from, to string) {
	if t := h.movedTaskLocked(from, to); t != nil {
		if err := h.writeTaskLocked(t, "", ""); err != nil {
			h.log.Error("moving task to continued session failed", "err", err)
		}
	}
}

func (h *Hub) movedTaskLocked(from, to string) *pb.Task {
	old := h.findTaskLocked(from)
	if old == nil || h.findTaskLocked(to) != nil {
		return nil
	}
	t := proto.CloneOf(old)
	for i, key := range t.LeaderSessionIds {
		if key == from {
			t.LeaderSessionIds[i] = to
		}
	}
	if t.LeaderSessionId == from {
		t.LeaderSessionId = to
	}
	return t
}

func (h *Hub) editTaskLocked(s *pb.SessionSummary, op *pb.EditTask) (*pb.Task, error) {
	if s.Role != pb.SessionRole_SESSION_ROLE_LEADER {
		return nil, forbiddenf("only a Leader may edit its task")
	}
	old := h.findTaskLocked(sessionKey(s.Ref))
	if old == nil || h.ledger.archived.projects[old.ProjectId] != nil {
		return nil, errNotFound("your task")
	}
	t := proto.CloneOf(old)
	t.UpdatedAtMs = h.now().UnixMilli()
	if t.Acceptance == nil {
		t.Acceptance = &pb.TaskAcceptance{}
	}
	var text, event string
	switch change := op.GetChange().(type) {
	case *pb.EditTask_State:
		name := taskStateName(change.State)
		if name == "" || change.State == pb.TaskState_TASK_STATE_INTERRUPTED {
			return nil, invalidf("unknown task state")
		}
		if old.State == change.State {
			return old, nil
		}
		t.State = change.State
		text, event = name+"："+t.Goal, fmt.Sprintf("state:%d", h.rev+1)
	case *pb.EditTask_Criterion:
		criterion := strings.TrimSpace(change.Criterion)
		if criterion == "" || !boundedText(criterion, 500) || len(t.Acceptance.Criteria) >= 100 {
			return nil, invalidf("invalid criterion or too many criteria")
		}
		for _, existing := range t.Acceptance.Criteria {
			if existing.Text == criterion {
				return old, nil
			}
		}
		t.Acceptance.Criteria = append(t.Acceptance.Criteria, &pb.TaskCriterion{Text: criterion})
	case *pb.EditTask_Met:
		if change.Met < 1 || int(change.Met) > len(t.Acceptance.Criteria) {
			return nil, invalidf("criterion number is out of range")
		}
		criterion := t.Acceptance.Criteria[change.Met-1]
		if criterion.Met {
			return old, nil
		}
		criterion.Met = true
		text, event = "已验收："+criterion.Text, fmt.Sprintf("criterion:%d", change.Met)
	case *pb.EditTask_Evidence:
		e := change.Evidence
		id := e.GetBlob().GetBlobId()
		if !protocol.ValidBlobID(id) || !boundedText(e.GetNote(), 500) || !boundedText(e.GetKind(), 40) ||
			!boundedText(e.GetBlob().GetName(), 256) || !boundedText(e.GetBlob().GetMime(), 128) || len(t.Acceptance.Evidence) >= 100 {
			return nil, invalidf("invalid evidence or too much evidence")
		}
		for _, prior := range t.Acceptance.Evidence {
			if prior.GetBlob().GetBlobId() == id {
				return old, nil
			}
		}
		e = proto.CloneOf(e)
		e.Reviewed = false
		t.Acceptance.Evidence = append(t.Acceptance.Evidence, e)
		text, event = "新证据："+orElse(e.Note, e.Blob.Name), "evidence:"+id
	case *pb.EditTask_Tools:
		tools := change.Tools.GetTools()
		if len(tools) > 20 {
			return nil, invalidf("too many verification tools")
		}
		for _, tool := range tools {
			if !boundedText(tool, 128) || strings.TrimSpace(tool) == "" {
				return nil, invalidf("invalid verification tool")
			}
		}
		if slices.Equal(t.Acceptance.Tools, tools) {
			return old, nil
		}
		t.Acceptance.Tools = slices.Clone(tools)
	default:
		return nil, invalidf("missing task edit")
	}
	if err := h.writeTaskLocked(t, text, event); err != nil {
		return nil, err
	}
	return t, nil
}
