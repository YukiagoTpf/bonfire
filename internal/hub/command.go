package hub

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A transition is prepared under Hub.mu. Only the SQL callback can advance
// its receipt. The daemon never runs under the lock or inside the transaction.
type transition struct {
	command
	write    func(*sql.Tx) error
	childKey string
	group    string
	objects  []proto.Message
	task     *pb.Task
	next     *effect
	reply    *pb.Envelope
	failure  error
	after    func()
	undo     func()
}

func commandID(kind, scope, id string) string {
	if id == "" {
		id = ledgerID()
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(kind+"\x00"+scope+"\x00"+id)))
}

func (t *transition) enqueue(key, kind string, req *pb.Envelope, plan effectPlan) {
	t.Key = key
	t.next = &effect{command: t.command, id: ledgerID(), kind: kind, req: req, plan: plan}
}

func (t *transition) teamReply(reply *pb.TeamReply) {
	t.reply = &pb.Envelope{Body: &pb.Envelope_TeamReply{TeamReply: reply}}
}

func (t *transition) finishLocked(h *Hub, prev *effect, raw *pb.Envelope) error {
	status := "done"
	if t.next != nil {
		status = "pending"
	}
	if t.Kind == "message" && t.failure != nil && !remember(nil, t.failure) && !wireResult(nil, t.failure).Error.InFlight {
		status = "retryable"
	}
	committedID := t.ID
	if prev != nil {
		committedID = "result/" + prev.id
	}
	write := func(tx *sql.Tx) error {
		if t.write != nil {
			if err := t.write(tx); err != nil {
				return err
			}
		}
		if prev != nil {
			if prev.kind == "start" {
				if t.childKey == "" {
					if _, err := tx.Exec("DELETE FROM team_relations WHERE id=?", prev.id); err != nil {
						return err
					}
				} else if _, err := tx.Exec("UPDATE team_relations SET child_key=? WHERE id=?", t.childKey, prev.id); err != nil {
					return err
				}
			}
			result := command{ID: committedID, Kind: "result/" + prev.kind, Key: prev.Key}
			if err := result.save(tx, "done", raw); err != nil {
				return err
			}
			del, err := tx.Exec("DELETE FROM outbox WHERE id=?", prev.id)
			if err != nil {
				return err
			}
			if n, _ := del.RowsAffected(); n != 1 {
				return fmt.Errorf("effect already completed")
			}
		}
		if err := t.save(tx, status, wireResult(t.reply, t.failure)); err != nil {
			return err
		}
		if t.next == nil {
			if _, err := tx.Exec("DELETE FROM task_operations WHERE command_id=?", t.ID); err != nil {
				return err
			}
		} else if t.group != "" {
			if _, err := tx.Exec("INSERT INTO task_operations(command_id,task_id,finishing) VALUES(?,?,?)", t.ID, t.group, t.next.plan.Stop != nil); err != nil {
				return err
			}
		}
		if t.next != nil {
			if err := t.next.insert(tx); err != nil {
				return err
			}
		}
		if len(t.objects) > 0 || t.task != nil {
			if _, err := tx.Exec("UPDATE changes SET command_id=? WHERE rev=?", committedID, h.rev+1); err != nil {
				return err
			}
		}
		_, err := tx.Exec("INSERT INTO changes(command_id,kind,key) VALUES(?,?,?)", committedID, status, t.Key)
		return err
	}
	// Publishing can also refresh attention and team counts on related
	// sessions. Restore those projections if the SQL callback rolls back.
	var prior map[*session]*pb.SessionSummary
	if len(t.objects) > 0 {
		prior = make(map[*session]*pb.SessionSummary)
		for _, obj := range t.objects {
			var parent *pb.SessionRef
			switch v := obj.(type) {
			case *pb.SessionSummary:
				parent = v.Parent
			case *pb.Interaction:
				if s := h.sessions[sessionKey(v.Session)]; s != nil {
					prior[s] = proto.CloneOf(s.sum)
					parent = s.sum.Parent
				}
			}
			if p := h.sessions[sessionKey(parent)]; p != nil {
				prior[p] = proto.CloneOf(p.sum)
			}
		}
	}
	var err error
	if t.task != nil {
		var text, event string
		if old := h.ledger.tasks[t.task.Id]; old == nil {
			text, event = "新任务："+t.task.Goal, "created"
		} else if old.State != t.task.State {
			text, event = taskStateName(t.task.State)+"："+t.task.Goal, fmt.Sprintf("state:%d", h.rev+1)
		}
		err = h.writeTaskWithLocked(t.task, text, event, write, t.objects...)
	} else {
		err = h.publishWithLocked(t.objects, nil, write)
	}
	if err != nil {
		for s, snapshot := range prior {
			s.sum = snapshot
		}
		if t.undo != nil {
			t.undo()
		}
		return err
	}
	if t.after != nil {
		t.after()
	}
	if t.next == nil {
		h.completeCommandLocked(t.ID, t.reply, t.failure)
	}
	return nil
}

// Duplicate calls either take the persisted reply or join the same waiter.
// There is no completed-result cache in memory.
func (h *Hub) executeCommand(kind, scope, id string, prepare func(*transition) error) (*pb.Envelope, error) {
	if len(id) > 512 {
		return nil, invalidf("request id is too long")
	}
	key := commandID(kind, scope, id)
	h.mu.Lock()
	status, rep, err := h.store.receipt(key)
	if status == "done" || err != nil && status != "retryable" {
		h.mu.Unlock()
		return rep, err
	}
	if status != "pending" {
		t := &transition{command: command{ID: key, Kind: kind, Key: scope}}
		if err := prepare(t); err != nil {
			t.failure = err
			t.next = nil
		}
		if err := t.finishLocked(h, nil, nil); err != nil {
			h.mu.Unlock()
			return nil, err
		}
		if t.next == nil {
			h.mu.Unlock()
			return t.reply, t.failure
		}
	}
	w := h.outbox.waiters[key]
	if w == nil {
		w = &commandWait{done: make(chan struct{})}
		h.outbox.waiters[key] = w
	}
	w.refs++
	h.dispatchLocked()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		w.refs--
		if w.refs == 0 && h.outbox.waiters[key] == w {
			delete(h.outbox.waiters, key)
		}
	}()
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	select {
	case <-w.done:
		return proto.CloneOf(w.reply), w.err
	case <-timer.C:
		return nil, &protocol.Error{Msg: &pb.Error{Code: protocol.CodeDisconnected, Message: "command pending; retry with the same request id", InFlight: true}}
	}
}

type commandWait struct {
	refs  int
	done  chan struct{}
	reply *pb.Envelope
	err   error
}

func (h *Hub) completeCommandLocked(id string, reply *pb.Envelope, err error) {
	if w := h.outbox.waiters[id]; w != nil {
		w.reply, w.err = proto.CloneOf(reply), err
		delete(h.outbox.waiters, id)
		close(w.done)
	}
}
