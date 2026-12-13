package hub

import (
	"database/sql"
	"errors"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The tail belongs to the durable effect, never to the goroutine awaiting
// the first reply. Completing a step and admitting its successor are atomic.
type stopPlan struct {
	Remaining   []string
	Force       bool
	AwaitLeader bool
	Finish      bool
	TaskID      string
	Auto        string
}

func (p *stopPlan) enqueue(t *transition) {
	if len(p.Remaining) == 0 {
		t.reply = &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}
		return
	}
	key := p.Remaining[0]
	p.Remaining = p.Remaining[1:]
	ref := splitKey(key)
	req := &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, ClosePane: true, Force: p.Force, OnlyIfIdle: p.Finish && !p.Force}}}
	t.enqueue(key, "stop", req, effectPlan{Stop: p})
}

func markStopping(tx *sql.Tx, keys []string) error {
	for _, k := range keys {
		if _, err := tx.Exec("INSERT OR IGNORE INTO worker_stops(parent) VALUES(?)", k); err != nil {
			return err
		}
		if err := voidWakes(tx, k); err != nil {
			return err
		}
	}
	return nil
}

func prepareStop(t *transition, refs []*pb.SessionRef, p *stopPlan) {
	var keys []string
	for _, r := range refs {
		keys = append(keys, sessionKey(r))
	}
	if !p.AwaitLeader {
		t.write = func(tx *sql.Tx) error { return markStopping(tx, keys) }
	}
	p.Remaining = keys
	p.enqueue(t)
}

func (h *Hub) advanceStopLocked(t *transition, e *effect) {
	p := e.plan.Stop
	if p.AwaitLeader {
		if t.failure != nil {
			return
		}
		keys := append([]string{e.Key}, p.Remaining...)
		t.write = func(tx *sql.Tx) error { return markStopping(tx, keys) }
		p.AwaitLeader = false
	}
	if t.failure != nil {
		t.write = func(tx *sql.Tx) error {
			for _, key := range append([]string{e.Key}, p.Remaining...) {
				if _, err := tx.Exec("DELETE FROM worker_stops WHERE parent=?", key); err != nil {
					return err
				}
			}
			return nil
		}
		return
	}
	if p.Finish {
		h.finishedSessionLocked(t, e.Key)
	}
	p.enqueue(t)
	if p.Finish && t.next == nil {
		h.completeFinishLocked(t, p)
	}
}

func (h *Hub) teamStop(caller string, op *pb.TeamStop) (*pb.TeamReply, error) {
	var name string
	_, err := h.executeCommand("team-stop", caller, "", func(t *transition) error {
		s, err := h.findControlledMemberLocked(caller, op.Session)
		if err != nil {
			return err
		}
		name = memberName(s.sum)
		prepareStop(t, append(h.runningBelowLocked(sessionKey(s.sum.Ref)), s.sum.Ref), &stopPlan{Force: true})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &pb.TeamReply{Message: "stopped " + name}, nil
}

func (h *Hub) stopTeam(ref *pb.SessionRef) error {
	key := sessionKey(ref)
	_, err := h.executeCommand("stop-team", key, "", func(t *transition) error {
		s := h.sessions[key]
		if s == nil {
			return errNotFound("session")
		}
		if s.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER {
			return invalidf("only a leader's team can be stopped")
		}
		prepareStop(t, append(h.runningBelowLocked(key), ref), &stopPlan{Force: true})
		return nil
	})
	return err
}

// An interrupt targets the current turn. Never put it behind a queued send
// or replay it after a reconnect. The Leader's reply gates all side effects.
func (h *Hub) interruptFromClient(ref *pb.SessionRef, req *pb.Envelope) (*pb.Envelope, error) {
	rep, err := h.forwardSession(ref, req)
	if noActiveTurn(err) {
		rep, err = okReply(nil)
	}
	if err != nil {
		return nil, err
	}

	key := sessionKey(ref)
	h.mu.Lock()
	s := h.sessions[key]
	if s == nil || s.sum.Role != pb.SessionRole_SESSION_ROLE_LEADER {
		h.mu.Unlock()
		return rep, nil
	}
	children := h.runningBelowLocked(key)
	err = h.publishWithLocked(nil, nil, func(tx *sql.Tx) error { return markStopping(tx, []string{key}) })
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}

	var first error
	for _, child := range children {
		h.mu.Lock()
		w := h.liveLocked(child)
		busy := w != nil && w.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && w.sum.FinishedAtMs == 0 &&
			(w.sum.HostStatus == pb.HostStatus_HOST_STATUS_WORKING || w.sum.HostStatus == pb.HostStatus_HOST_STATUS_BLOCKED)
		h.mu.Unlock()
		if !busy {
			continue
		}
		_, err := h.forwardSession(child, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: child}}})
		if err != nil && first == nil && !nothingToInterrupt(err) {
			first = err
		}
	}
	if first != nil {
		return nil, first
	}
	return rep, nil
}

// The runtime maps ErrNoActiveTurn to invalid. Other invalid requests must
// still fail, even when the hub's copy of the Leader looks idle.
func noActiveTurn(err error) bool {
	var pe *protocol.Error
	return errors.As(err, &pe) && pe.Code() == protocol.CodeInvalid && pe.Msg.GetMessage() == protocol.NoActiveTurnMessage
}

func nothingToInterrupt(err error) bool {
	switch protocol.CodeOf(err) {
	case protocol.CodeEnvOffline, protocol.CodeNotFound:
		return true
	case protocol.CodeRefused:
		var pe *protocol.Error
		if errors.As(err, &pe) {
			switch pe.Msg.GetRefusal().GetRefusal() {
			case pb.Refusal_REFUSAL_ENV_OFFLINE, pb.Refusal_REFUSAL_SESSION_OFFLINE:
				return true
			}
		}
	}
	return noActiveTurn(err)
}

// Keep the original EndSession on the Leader. A refusal leaves its pending
// results intact. The acknowledged close and the remaining stops commit together.
func (h *Hub) endFromClient(ref *pb.SessionRef, req *pb.Envelope) (*pb.Envelope, error) {
	key := sessionKey(ref)
	h.mu.Lock()
	s := h.sessions[key]
	leader := s != nil && s.sum.Role == pb.SessionRole_SESSION_ROLE_LEADER
	h.mu.Unlock()
	if !leader {
		return h.forwardSession(ref, req)
	}
	return h.executeCommand("stop-leader", key, "", func(t *transition) error {
		if h.liveLocked(ref) == nil {
			return errNotFound("live Leader")
		}
		p := &stopPlan{Force: true, AwaitLeader: true}
		prepareStop(t, append([]*pb.SessionRef{ref}, h.runningBelowLocked(key)...), p)
		t.next.req = proto.CloneOf(req)
		return nil
	})
}

func (h *Hub) queueDoneChildren(tx *sql.Tx, key string, refs []*pb.SessionRef) error {
	if len(refs) == 0 {
		return nil
	}
	t := transition{command: command{ID: ledgerID(), Kind: "done-children", Key: key}}
	prepareStop(&t, refs, &stopPlan{Force: true})
	if err := t.write(tx); err != nil {
		return err
	}
	if err := t.save(tx, "pending", nil); err != nil {
		return err
	}
	return t.next.insert(tx)
}
