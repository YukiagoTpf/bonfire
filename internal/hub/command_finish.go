package hub

import (
	"database/sql"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) checkTaskJoinLocked(id, project string) error {
	if id == "" {
		return nil
	}
	task := h.ledger.tasks[id]
	if task == nil || project == "" || task.ProjectId != project || h.ledger.projects[project] == nil {
		return errNotFound("task in this project")
	}
	if taskFinished(task.State) {
		return invalidf("resume a finished task before joining it")
	}
	return nil
}

func finishBusyError(message string) *protocol.Error {
	return &protocol.Error{Msg: &pb.Error{
		Code: protocol.CodeRefused, Message: message,
		Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
			Refusal: pb.Refusal_REFUSAL_BUSY, Delivery: pb.Delivery_DELIVERY_NONE,
		}},
	}}
}

// Starts can overlap other starts, but a finish needs a stable membership
// until the last acknowledgement, including across a hub restart.
func (h *Hub) checkGroupBusyLocked(id string, finishing bool) error {
	if id == "" {
		return nil
	}
	var busy bool
	err := h.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM task_operations WHERE task_id=? AND (finishing OR ?))", id, finishing).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return finishBusyError("the task is starting or finishing a session")
	}
	return nil
}

func finishResult(busy []*pb.SessionRef) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_FinishResult{FinishResult: &pb.FinishResult{Running: busy}}}
}

func finishBusy(s *session) bool {
	m := s.sum
	return running(m) && (!idle(m) || m.PendingInteractions > 0 || m.Compacting || len(m.Queued) > 0 ||
		m.Draft.GetText() != "" || s.hasOpenTurn() || moveInProgress(m.HeadlessMove))
}

func (h *Hub) finish(device string, m *pb.Finish) (*pb.Envelope, error) {
	if (m.Session == nil) == (m.TaskId == "") || m.RequestId == "" {
		return nil, invalidf("expected one finish target and a request ID")
	}
	return h.executeCommand("finish", device, m.RequestId, func(t *transition) error {
		group, root := m.TaskId, sessionKey(m.Session)
		if m.Session != nil {
			target := h.sessions[root]
			if target == nil {
				return errNotFound("session")
			}
			if target.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER && target.sum.Role != pb.SessionRole_SESSION_ROLE_WORKER {
				return invalidf("only a Leader or Worker can be finished")
			}
			group = target.sum.TaskId
		} else if task := h.ledger.tasks[group]; task == nil || h.ledger.archived.projects[task.ProjectId] != nil {
			return errNotFound("task")
		}
		if err := h.checkGroupBusyLocked(group, true); err != nil {
			return err
		}
		var refs, busy []*pb.SessionRef
		for key, s := range h.sessions {
			if s.sum.FinishedAtMs != 0 {
				continue
			}
			if m.Session != nil {
				if key != root && !h.descendantLocked(root, s) {
					continue
				}
			} else if s.sum.TaskId != group {
				continue
			}
			if s.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER && s.sum.Role != pb.SessionRole_SESSION_ROLE_WORKER {
				continue
			}
			refs = append(refs, cloneRef(s.sum.Ref))
		}
		slices.SortFunc(refs, func(a, b *pb.SessionRef) int {
			ka, kb := sessionKey(a), sessionKey(b)
			if d := h.depthLocked(kb) - h.depthLocked(ka); d != 0 {
				return d
			}
			return strings.Compare(ka, kb)
		})
		if !m.Confirm {
			for _, ref := range refs {
				if finishBusy(h.sessions[sessionKey(ref)]) {
					busy = append(busy, ref)
				}
			}
			if len(busy) > 0 {
				t.reply = finishResult(busy)
				return nil
			}
		}
		t.group = group
		plan := &stopPlan{Finish: true, TaskID: m.TaskId, Force: m.Confirm}
		prepareStop(t, refs, plan)
		if t.next == nil {
			h.completeFinishLocked(t, plan)
		}
		return nil
	})
}

func (h *Hub) completeFinishLocked(t *transition, p *stopPlan) {
	t.reply = finishResult(nil)
	if task := h.ledger.tasks[p.TaskID]; task != nil && task.State != pb.TaskState_TASK_STATE_DONE {
		t.task = proto.CloneOf(task)
		t.task.State, t.task.UpdatedAtMs = pb.TaskState_TASK_STATE_DONE, h.now().UnixMilli()
	}
}

// Only the daemon can report NOT_RUNNING. Archive on the acknowledged close
// without guessing the process state or changing the agent's resume ID.
func (h *Hub) finishedSessionLocked(t *transition, key string) {
	s := h.sessions[key]
	if s == nil || s.sum.FinishedAtMs != 0 {
		return
	}
	old := proto.CloneOf(s.sum)
	t.undo = func() { s.sum = old }
	now := h.now().UnixMilli()
	s.sum.FinishedAtMs, s.sum.ArchivedAtMs = now, now
	s.sum.Trouble = nil
	t.objects = append(t.objects, s.sum)
	t.write = func(tx *sql.Tx) error {
		if err := cancelTimer(tx, "auto-finish", key); err != nil {
			return err
		}
		return cancelTimer(tx, "end-idle", key)
	}
}

func clearFinish(s *pb.SessionSummary) {
	s.FinishedAtMs, s.ArchivedAtMs, s.DoneAtMs = 0, 0, 0
}

func (h *Hub) reopenFinishedLocked(t *transition, s *session) {
	old := proto.CloneOf(s.sum)
	t.undo = func() { s.sum = old }
	clearFinish(s.sum)
	t.objects = append(t.objects, s.sum)
	if task := h.ledger.tasks[s.sum.TaskId]; task != nil && taskFinished(task.State) {
		t.task = proto.CloneOf(task)
		t.task.State, t.task.UpdatedAtMs = pb.TaskState_TASK_STATE_WORKING, h.now().UnixMilli()
	}
	t.write = func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM worker_stops WHERE parent=?", sessionKey(s.sum.Ref))
		return err
	}
}

const autoFinishDelay = 5 * time.Minute

// Only the latest complete, consumed result can arm the timer. Replaying
// a transcript never extends its deadline.
func (h *Hub) armAutoFinish(tx *sql.Tx, worker string) error {
	var id string
	err := tx.QueryRow(`SELECT e.id FROM worker_tasks w JOIN worker_events e ON e.id=w.latest
 WHERE w.worker=? AND e.outcome=? AND e.delivery='read' AND e.batch IS NOT NULL`, worker, workerDone).Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return scheduleTimer(tx, "auto-finish", worker, id, h.now().Add(autoFinishDelay))
}

func (h *Hub) autoEligibleLocked(key, id string) (bool, error) {
	s := h.sessions[key]
	if s == nil || s.sum.TakenOver || s.sum.FinishedAtMs != 0 || s.sum.Role != pb.SessionRole_SESSION_ROLE_WORKER {
		return false, nil
	}
	var valid bool
	err := h.store.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM worker_delivery
 WHERE worker=? AND latest=? AND delivery='read' AND outcome=?)`, key, id, workerDone).Scan(&valid)
	return valid, err
}

func (h *Hub) dispatchAutoFinishLocked() error {
	timers, err := h.store.timers("auto-finish")
	if err != nil {
		return err
	}
	for _, timer := range timers {
		key := timer.key
		if timer.due > h.now().UnixMilli() {
			continue
		}
		eligible, err := h.autoEligibleLocked(key, timer.payload)
		if err != nil {
			return err
		}
		s := h.sessions[key]
		if !eligible || !running(s.sum) {
			if err := h.store.consumeTimer("auto-finish", key); err != nil {
				return err
			}
			continue
		}
		if !h.envOnlineLocked(s.sum.Ref.MachineId, s.sum.Ref.EnvId) || finishBusy(s) || len(h.runningBelowLocked(key)) != 0 {
			continue
		}
		if err := h.checkGroupBusyLocked(s.sum.TaskId, true); err != nil {
			if pe, ok := err.(*protocol.Error); ok && pe.Msg.GetRefusal().GetRefusal() == pb.Refusal_REFUSAL_BUSY {
				continue
			}
			return err
		}
		t := &transition{command: command{ID: ledgerID(), Kind: "auto-finish-worker", Key: key}, group: s.sum.TaskId}
		prepareStop(t, []*pb.SessionRef{s.sum.Ref}, &stopPlan{Finish: true, Auto: timer.payload})
		write := t.write
		t.write = func(tx *sql.Tx) error {
			if err := cancelTimer(tx, "auto-finish", key); err != nil {
				return err
			}
			return write(tx)
		}
		if err := t.finishLocked(h, nil, nil); err != nil {
			return err
		}
	}
	return nil
}
