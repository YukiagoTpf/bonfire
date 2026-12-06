package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const nudgeWait = 15 * time.Second

// Keep acknowledgements and automatic attempts across reports, including
// the idle report between Esc and the continuation, and across hub restarts.
type stallActions struct {
	Since     int64
	Attempted bool
	NudgedAt  int64
	Dismissed bool
}

func stallActionKey(skey string, since int64) string {
	return "stall_actions:" + skey + "/" + strconv.FormatInt(since, 10)
}

func (h *Hub) stallActionsLocked(s *session, since int64) *stallActions {
	if cached := s.trouble.stall; cached != nil && cached.Since == since {
		return cached
	}
	saved := &stallActions{Since: since}
	v, err := h.store.Meta(stallActionKey(sessionKey(s.sum.Ref), since))
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), saved)
	}
	if err != nil {
		h.log.Error("reading stall actions failed", "err", err)
		return nil
	}
	s.trouble.stall = saved
	return saved
}

func (h *Hub) saveStallActionsLocked(s *session, next stallActions) error {
	data, err := json.Marshal(next)
	if err == nil {
		err = h.store.SetMeta(stallActionKey(sessionKey(s.sum.Ref), next.Since), string(data))
	}
	if err == nil {
		s.trouble.stall = &next
	}
	return err
}

// Both owner entry points use the source hub, even when its agent is
// offline. Settling a task changes the ledger on the hub that owns it.
func (h *Hub) troubleRequest(req *pb.Envelope) (*pb.Envelope, error) {
	ref := req.GetResolveTrouble().GetSession()
	if n := req.GetNudgeSession(); n != nil {
		ref = n.GetSession()
	}
	h.mu.Lock()
	chained := h.machines[ref.GetMachineId()].GetHubId() != ""
	d := h.daemons[ref.GetMachineId()]
	h.mu.Unlock()
	if chained {
		if d == nil || d.link == nil {
			return nil, protocol.Errorf(protocol.CodeEnvOffline, "the session's hub is not linked")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*callTimeout+nudgeWait)
		defer cancel()
		return d.callCtx(ctx, req)
	}
	if req.GetNudgeSession() != nil {
		return okReply(h.nudge(ref, "继续", 0))
	}
	return okReply(h.resolveTrouble(req.GetResolveTrouble()))
}

func (h *Hub) resolveTrouble(r *pb.ResolveTrouble) error {
	state := r.GetTaskState()
	if state != pb.TaskState_TASK_STATE_UNSPECIFIED && !taskFinished(state) {
		return invalidf("task state must be done or failed")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	key := sessionKey(r.GetSession())
	s := h.sessions[key]
	if s == nil || s.sum.Trouble == nil {
		return nil
	}
	tr := s.sum.Trouble
	sum := proto.CloneOf(s.sum)
	sum.Trouble = nil
	task := h.findTaskLocked(key)
	if tr.Kind == interruptedTrouble && task.GetState() == pb.TaskState_TASK_STATE_INTERRUPTED && taskFinished(state) {
		verb := taskStateName(state)
		if state == pb.TaskState_TASK_STATE_FAILED {
			verb = "放弃"
		}
		if err := h.setTaskStateLocked(task, state, verb, sum); err != nil {
			return err
		}
	} else {
		var write func(*sql.Tx) error
		var actions *stallActions
		if tr.Kind == stalledTrouble {
			saved := h.stallActionsLocked(s, tr.SinceMs)
			if saved == nil {
				return protocol.Errorf(protocol.CodeInternal, "could not read the stall acknowledgement")
			}
			next := *saved
			next.Dismissed = true
			actions = &next
			data, err := json.Marshal(actions)
			if err != nil {
				return err
			}
			write = func(tx *sql.Tx) error {
				_, err := tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES(?,?)", stallActionKey(key, next.Since), string(data))
				return err
			}
		}
		if err := h.publishWithLocked([]proto.Message{sum}, nil, write); err != nil {
			return err
		}
		if actions != nil {
			s.trouble.stall = actions
		}
	}
	s.sum = sum
	return nil
}

func (h *Hub) nudgeKeeper(ref *pb.SessionRef, since, minutes int64) {
	line := fmt.Sprintf("继续（Bonfire：%d 分钟没有进展，已自动打断）", minutes)
	if err := h.nudge(ref, line, since); err != nil {
		h.log.Info("nudging stalled keeper failed", "session", sessionKey(ref), "err", err)
	}
}

// Hold the normal typing lock across Esc, confirmation from the daemon
// and SendMessage. An acknowledged Esc alone does not prove it stopped.
func (h *Hub) nudge(ref *pb.SessionRef, line string, autoSince int64) error {
	key := sessionKey(ref)
	lock := h.sendLock(key)
	if lock == nil {
		return invalidf("the session is not running")
	}
	lock.Lock()
	defer lock.Unlock()
	h.mu.Lock()
	s := h.sessions[key]
	if s == nil || !running(s.sum) || !h.envOnlineLocked(ref.MachineId, ref.EnvId) {
		h.mu.Unlock()
		return invalidf("the session is not running")
	}
	d, pane := h.daemons[ref.MachineId], s.sum.PaneId
	tr := s.sum.Trouble
	if autoSince != 0 && (tr.GetKind() != stalledTrouble || tr.SinceMs != autoSince || tr.Step != 1 ||
		s.sum.Role != pb.SessionRole_SESSION_ROLE_KEEPER || s.sum.State != pb.SessionState_SESSION_STATE_WORKING) {
		h.mu.Unlock()
		return nil // progress, a card, or a new stall overtook the automatic attempt
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), nudgeWait)
	defer cancel()
	if _, err := d.callCtx(ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}}); err != nil {
		if ctx.Err() != nil {
			return protocol.Errorf(protocol.CodeInternal, "the session did not stop in time")
		}
		return err
	}

	for {
		if ctx.Err() != nil {
			return protocol.Errorf(protocol.CodeInternal, "the session did not stop in time")
		}
		h.mu.Lock()
		if h.sessions[key] != s || h.daemons[ref.MachineId] != d || !h.envOnlineLocked(ref.MachineId, ref.EnvId) ||
			!running(s.sum) || s.sum.PaneId != pane {
			h.mu.Unlock()
			return protocol.Errorf(protocol.CodeInternal, "the session cannot take a continuation")
		}
		if canSwapHandoff(s.sum) {
			if autoSince != 0 {
				h.noteSaidLocked(key, line)
			}
			h.mu.Unlock()
			break
		}
		changed := h.team.changed
		h.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return protocol.Errorf(protocol.CodeInternal, "the session did not stop in time")
		}
	}
	msg := &pb.SendMessage{Session: ref, Text: line, ClientMsgId: ledgerID(), Delivery: "now_if_idle"}
	result, err := h.sendUnderLock(msg, false, d)
	delivery := result.GetDelivery()
	if err != nil {
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
			return err
		}
		delivery = pb.Delivery_DELIVERY_UNKNOWN
	}
	if delivery == pb.Delivery_DELIVERY_NONE {
		return protocol.Errorf(protocol.CodeInternal, "the continuation was not sent")
	}
	if delivery != pb.Delivery_DELIVERY_YES {
		// An unknown or missing delivery status can follow a partial send.
		h.log.Info("continuation delivery unknown", "session", key, "client_msg_id", msg.ClientMsgId, "delivery", delivery)
		return nil
	}
	if autoSince == 0 {
		h.answeredEscalation(key)
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if actions := s.trouble.stall; h.sessions[key] == s && actions != nil && actions.Since == autoSince {
		next := *actions
		next.NudgedAt = h.now().UnixMilli()
		if err := h.saveStallActionsLocked(s, next); err != nil {
			return err
		}
		if tr := s.sum.Trouble; tr.GetKind() == stalledTrouble && tr.SinceMs == autoSince {
			tr.NudgedAtMs = next.NudgedAt
			h.publishLocked([]proto.Message{s.sum}, nil)
		}
	}
	return nil
}
