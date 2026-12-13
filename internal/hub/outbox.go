package hub

import (
	"context"
	"errors"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const effectParallelism = 32

type outboxState struct {
	active       map[string]bool
	keeperStarts map[string]bool
	waiters      map[string]*commandWait
	ctx          context.Context
}

func newOutbox() outboxState {
	return outboxState{keeperStarts: make(map[string]bool), active: make(map[string]bool), waiters: make(map[string]*commandWait), ctx: context.Background()}
}

// Restore launch guards before serving any fresh commands. Do not wait
// for a machine connection here, since the hub is still starting.
func (h *Hub) restoreOutboxLocked() error {
	rows, err := h.store.db.Query("SELECT id FROM outbox WHERE kind='start'")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		e, err := h.store.readEffect(id)
		if err != nil {
			return err
		}
		if e.Kind == "keeper" {
			h.outbox.keeperStarts[e.plan.Project] = true
		}
		h.reserveStartLocked(e.plan)
	}
	return nil
}

// Dispatch on admission as well as on startup. The tick also picks up
// delayed retries and environments which just came back online.
func (h *Hub) runOutbox(ctx context.Context) {
	h.mu.Lock()
	h.outbox.ctx = ctx
	h.mu.Unlock()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		h.mu.Lock()
		h.dispatchLocked()
		h.dispatchEndsLocked()
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Check the head *before* filtering by available_at. A backed-off first
// message must never be overtaken by a later one for the same session.
func (h *Hub) dispatchLocked() {
	if len(h.outbox.active) >= effectParallelism || h.outbox.ctx.Err() != nil {
		return
	}
	if err := h.dispatchAutoFinishLocked(); err != nil {
		h.log.Error("finishing idle Workers", "err", err)
	}
	if err := h.flushWakesLocked(); err != nil {
		h.log.Error("preparing wakes", "err", err)
	}
	rows, err := h.store.db.Query(`SELECT id,session_key FROM outbox o WHERE o.kind IN ('start','send','stop') AND available_at<=?
 AND NOT EXISTS (SELECT 1 FROM outbox p WHERE p.session_key=o.session_key AND p.kind IN ('start','send','stop') AND p.ordinal<o.ordinal)
 ORDER BY ordinal LIMIT ?`, time.Now().UnixMilli(), effectParallelism)
	if err != nil {
		h.log.Error("reading outbox", "err", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			h.log.Error("scanning outbox", "err", err)
			return
		}
		if h.outbox.active[key] {
			continue
		}
		h.outbox.active[key] = true
		go h.runEffect(h.outbox.ctx, key, id)
		if len(h.outbox.active) >= effectParallelism {
			break
		}
	}
}

func (h *Hub) runEffect(ctx context.Context, key, id string) {
	e, err := h.store.readEffect(id)
	if err == nil {
		err = h.attemptEffect(ctx, e)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.outbox.active, key)
	if err != nil {
		h.log.Error("processing outbox effect", "id", id, "err", err)
		if e != nil {
			h.completeCommandLocked(e.ID, nil, err)
		}
		return // Leave the row for the next scan, without spinning on a DB failure.
	}
	h.dispatchLocked()
}

func (e *effect) target() (string, string, time.Duration) {
	if m := e.req.GetStartSession(); m != nil {
		return m.MachineId, m.EnvId, startSessionTimeout(m)
	}
	ref := e.req.GetSendMessage().GetSession()
	if e.plan.Stop != nil {
		ref = splitKey(e.Key)
	}
	return ref.GetMachineId(), ref.GetEnvId(), callTimeout
}

func (h *Hub) delayEffect(e *effect, reason string) error {
	delay := time.Second << min(e.attempts, 5)
	_, err := h.store.db.Exec("UPDATE outbox SET available_at=?,last_error=? WHERE id=?", time.Now().Add(delay).UnixMilli(), reason, e.id)
	return err
}

func unknownEffect() error {
	return &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, Message: "the operation may have gone through; check the session", InFlight: true, Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: pb.Delivery_DELIVERY_UNKNOWN}}}}
}

func (h *Hub) attemptEffect(ctx context.Context, e *effect) error {
	// Older hubs could persist Interrupt. Expire those steps on upgrade
	// instead of interrupting an unrelated turn hours later.
	if e.req.GetInterrupt() != nil {
		return h.resolveEffect(e, nil, protocol.Errorf(protocol.CodeExpired, "interrupt expired"))
	}
	mid, env, timeout := e.target()
	if e.req.GetSendMessage() != nil || e.plan.Stop != nil && e.plan.Stop.Finish {
		if lock := h.sendLock(e.Key); lock != nil {
			if !lock.TryLock() {
				return h.delayEffect(e, "typing in progress")
			}
			defer lock.Unlock()
		}
	}
	h.mu.Lock()
	if e.plan.Card != "" {
		it := h.ixs[e.plan.Card]
		if it == nil || it.ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || sessionKey(it.ix.HandledBy) != e.Key {
			h.mu.Unlock()
			return h.resolveEffect(e, &pb.Envelope{}, nil)
		}
	}
	if e.plan.Wake != "" {
		send, err := h.wakeReadyLocked(e)
		if err != nil {
			h.mu.Unlock()
			return err
		}
		if !send {
			h.mu.Unlock()
			return h.resolveEffect(e, nil, nil)
		}
		if h.sessions[e.Key].sum.PendingInteractions > 0 {
			h.mu.Unlock()
			return h.delayEffect(e, "waiting for decision")
		}
	}
	if e.plan.Stop != nil {
		s := h.sessions[e.Key]
		p := e.plan.Stop
		if p.Auto != "" {
			ok, err := h.autoEligibleLocked(e.Key, p.Auto)
			if err != nil {
				h.mu.Unlock()
				return err
			}
			if !ok || len(h.runningBelowLocked(e.Key)) != 0 {
				h.mu.Unlock()
				return h.resolveEffect(e, nil, finishBusyError("Worker changed before auto-finish"))
			}
		}
		if s != nil && p.Finish && !p.Force && finishBusy(s) {
			h.mu.Unlock()
			return h.resolveEffect(e, nil, finishBusyError("session became busy before finish"))
		}
		if s == nil || !running(s.sum) {
			h.mu.Unlock()
			return h.resolveEffect(e, &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil)
		}
	}
	d := h.daemons[mid]
	online := d != nil && h.canForwardLocked(mid, env, e.req)
	// An admitted start can wait in the FIFO through a restart. Recheck
	// before first dispatch only. A replay may already have a result.
	if online && e.plan.UserWorker && e.attempts == 0 {
		err := h.checkWorkerParentLocked(splitKey(e.plan.Parent))
		if err == nil {
			err = workerRuntime(h.envs[mid+"/"+env])
		}
		if err != nil {
			h.mu.Unlock()
			return h.resolveEffect(e, nil, err)
		}
	}
	capable := d != nil && d.link == nil && protocol.HasCap(d.caps, protocol.CapEffectIDs)
	h.mu.Unlock()
	if e.plan.Stop != nil {
		if !online {
			return h.delayEffect(e, "environment offline")
		}
		call, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		rep, err := d.callCtx(call, e.req)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if protocol.CodeOf(err) == protocol.CodeDisconnected || errors.Is(err, context.DeadlineExceeded) {
			return h.delayEffect(e, "waiting for stop acknowledgement")
		}
		return h.resolveEffect(e, rep, err)
	}
	if e.attempts > 0 && (!e.replayable || time.Since(time.UnixMilli(e.created)) >= protocol.EffectReplayWindow) {
		return h.resolveEffect(e, nil, unknownEffect())
	}
	if !online {
		return h.delayEffect(e, "environment offline")
	}
	if e.attempts > 0 && !capable {
		return h.resolveEffect(e, nil, unknownEffect())
	}
	if capable {
		if m := e.req.GetStartSession(); m != nil {
			m.EffectId = e.id
		} else {
			e.req.GetSendMessage().EffectId = e.id
		}
	}
	// A legacy call may have gone through even if we crashed before its
	// response. Mark the attempt before handing the request to the transport.
	if _, err := h.store.db.Exec("UPDATE outbox SET attempts=attempts+1,replayable=? WHERE id=?", capable, e.id); err != nil {
		return err
	}
	if e.plan.Team && e.attempts == 0 {
		h.mu.Lock()
		h.noteSaidLocked(e.Key, e.req.GetSendMessage().GetText())
		h.mu.Unlock()
	}
	call, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	rep, err := d.callCtx(call, e.req)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if protocol.CodeOf(err) == protocol.CodeDisconnected || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		if capable && e.attempts < 2 {
			return h.delayEffect(e, "no daemon reply")
		}
		err = unknownEffect()
	}
	return h.resolveEffect(e, rep, err)
}

func (h *Hub) resolveEffect(e *effect, rep *pb.Envelope, err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	status, _, lookupErr := h.store.receipt("result/" + e.id)
	if status == "done" {
		return nil
	}
	if lookupErr != nil {
		return lookupErr
	}
	t := &transition{command: e.command, failure: err}
	raw := wireResult(rep, err)
	if e.plan.Stop != nil {
		h.advanceStopLocked(t, e)
	} else if e.kind == "start" {
		h.finishStartLocked(t, e, rep)
	} else {
		h.finishSendLocked(t, e, rep)
	}
	if e.plan.Wake != "" {
		h.finishWake(t, e, rep)
	}
	return t.finishLocked(h, e, raw)
}
