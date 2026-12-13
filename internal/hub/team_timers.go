package hub

import (
	"database/sql"
	"fmt"
	"math"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Timers have separate keys from the session's send FIFO. Their pending
// commands live exactly as long as the corresponding outbox rows.
type teamTimer struct {
	key, payload string
	due          int64
	attempts     int
}

func timerID(kind, key string) string { return "timer/" + kind + "/" + key }

// Re-publishing a card for the same handler must not reset its deadline
// or the record of having told that handler.
func scheduleTimer(tx *sql.Tx, kind, key, payload string, at time.Time) error {
	id := timerID(kind, key)
	_, err := tx.Exec(`INSERT OR IGNORE INTO commands(id,kind,session_key,status,created_at)
 VALUES(?,?,?,'pending',?)`, id, kind, key, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO outbox(id,command_id,session_key,kind,payload,available_at) VALUES(?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET payload=excluded.payload,available_at=excluded.available_at,attempts=0
 WHERE outbox.payload!=excluded.payload`, id, id, id, kind, payload, at.UnixMilli())
	return err
}

func cancelTimer(tx *sql.Tx, kind, key string) error {
	id := timerID(kind, key)
	if _, err := tx.Exec("DELETE FROM outbox WHERE id=?", id); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM commands WHERE id=?", id)
	return err
}

func (s *Store) timers(kind string) ([]teamTimer, error) {
	rows, err := s.db.Query(`SELECT c.session_key,o.payload,o.available_at,o.attempts
 FROM outbox o JOIN commands c ON c.id=o.command_id WHERE o.kind=? ORDER BY o.ordinal`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []teamTimer
	for rows.Next() {
		var t teamTimer
		if err := rows.Scan(&t.key, &t.payload, &t.due, &t.attempts); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (s *Store) claimPush(kind string, t teamTimer) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	id := timerID(kind, t.key)
	res, err := tx.Exec("DELETE FROM outbox WHERE id=? AND payload=? AND available_at=?", id, t.payload, t.due)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.Exec("DELETE FROM commands WHERE id=?", id); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) consumeTimer(kind, key string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cancelTimer(tx, kind, key); err != nil {
		return err
	}
	return tx.Commit()
}

// Pre-outbox hubs persisted the card creation and Leader completion times
// only. Seed these clocks once. An old handler may already have received
// its notice, so don't type it a second time.
func (h *Hub) upgradeTeamTimersLocked() error {
	if version, err := h.store.Meta("team_timers_v1"); err != nil || version != "" {
		return err
	}
	after := h.escalateAfterLocked()
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, s := range h.sessions {
		if s.sum.DoneAtMs > 0 && running(s.sum) && s.sum.Role == pb.SessionRole_SESSION_ROLE_LEADER {
			if err := scheduleTimer(tx, "end-idle", key, fmt.Sprint(s.sum.DoneAtMs), time.UnixMilli(s.sum.DoneAtMs).Add(doneEndDelay)); err != nil {
				return err
			}
		}
	}
	for _, it := range h.ixs {
		ix := it.ix
		if ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || ix.HandledBy == nil {
			continue
		}
		at := handoffDeadline(time.UnixMilli(ix.CreatedAtMs), after)
		if err := scheduleTimer(tx, "handoff", ix.Id, sessionKey(ix.HandledBy), at); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE outbox SET attempts=1 WHERE id=?", timerID("handoff", ix.Id)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("INSERT INTO meta(key,value) VALUES('team_timers_v1','1')"); err != nil {
		return err
	}
	return tx.Commit()
}

func handoffDeadline(start time.Time, after time.Duration) time.Time {
	if after == 0 {
		return time.UnixMilli(math.MaxInt64)
	}
	return start.Add(after)
}

func (h *Hub) storeCardTimersLocked(tx *sql.Tx, ix *pb.Interaction, after time.Duration) error {
	pending := ix.State == pb.InteractionState_INTERACTION_STATE_PENDING
	if pending && ix.HandledBy == nil {
		if err := cancelTimer(tx, "handoff", ix.Id); err != nil {
			return err
		}
		return h.schedulePushLocked(tx, ix)
	}
	if err := cancelTimer(tx, "push-card", ix.Id); err != nil {
		return err
	}
	if !pending {
		if _, err := tx.Exec("DELETE FROM team_wait WHERE item=?", "card/"+ix.Id); err != nil {
			return err
		}
		return cancelTimer(tx, "handoff", ix.Id)
	}
	handler := sessionKey(ix.HandledBy)
	at := handoffDeadline(h.now(), after)
	if err := scheduleTimer(tx, "handoff", ix.Id, handler, at); err != nil {
		return err
	}
	hd := h.liveLocked(ix.HandledBy)
	if s := h.sessions[sessionKey(ix.Session)]; s != nil && s.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && sessionKey(s.sum.Parent) == handler {
		if _, err := tx.Exec("UPDATE outbox SET attempts=1 WHERE id=?", timerID("handoff", ix.Id)); err != nil {
			return err
		}
		text := fmt.Sprintf("Worker %s 问：%s（bonfire team answer %s …）", memberName(s.sum), clipTo(plain(cardText(ix)), 200), ix.Id)
		return h.recordWorker(tx, s.sum, "card/"+ix.Id, workerNeeds, ix.CreatedAtMs, text, ix.Id)
	}
	if hd == nil || !idle(hd.sum) {
		return nil
	}
	// Reserve the one idle notice and queue its actual send atomically.
	res, err := tx.Exec("UPDATE outbox SET attempts=1 WHERE id=? AND attempts=0", timerID("handoff", ix.Id))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	who := ix.Session.GetSessionId()
	if s := h.sessions[sessionKey(ix.Session)]; s != nil {
		who = memberName(s.sum)
	}
	text := fmt.Sprintf("Worker %s 问：%s（bonfire team answer %s …）", who, clipTo(plain(cardText(ix)), 200), ix.Id)
	t := transition{command: command{ID: ledgerID(), Kind: "card-tell", Key: handler}}
	msg := &pb.SendMessage{Session: cloneRef(ix.HandledBy), Text: text, ClientMsgId: t.ID}
	t.enqueue(handler, "send", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: msg}}, effectPlan{Team: true, Card: ix.Id})
	if err := t.save(tx, "pending", nil); err != nil {
		return err
	}
	return t.next.insert(tx)
}

func (h *Hub) dispatchEndsLocked() {
	timers, err := h.store.timers("end-idle")
	if err != nil {
		h.log.Error("reading Leader deadlines", "err", err)
		return
	}
	now := h.now()
	for _, t := range timers {
		id := timerID("end-idle", t.key)
		if t.due > now.UnixMilli() || h.outbox.active[id] {
			continue
		}
		s := h.sessions[t.key]
		switch {
		case s == nil || !running(s.sum) || fmt.Sprint(s.sum.DoneAtMs) != t.payload:
			err = h.store.consumeTimer("end-idle", t.key)
		case !h.envOnlineLocked(s.sum.Ref.MachineId, s.sum.Ref.EnvId):
			continue
		case s.sum.State == pb.SessionState_SESSION_STATE_WORKING:
			if now.Sub(time.UnixMilli(s.sum.DoneAtMs)) >= doneEndWait {
				h.log.Info("a done leader is still at work; left running", "session", t.key)
				err = h.store.consumeTimer("end-idle", t.key)
			} else {
				_, err = h.store.db.Exec("UPDATE outbox SET available_at=? WHERE id=?", now.Add(doneEndPoll).UnixMilli(), id)
			}
		default:
			h.outbox.active[id] = true
			go h.endDoneLeader(t, cloneRef(s.sum.Ref))
		}
		if err != nil {
			h.log.Error("updating Leader deadline", "err", err)
		}
	}
}

// Keep the timer through the RPC. After a crash a stale end is harmless:
// it targets the original session only and never forces a busy agent.
func (h *Hub) endDoneLeader(t teamTimer, ref *pb.SessionRef) {
	err := h.endSession(ref, false)
	h.mu.Lock()
	defer h.mu.Unlock()
	id := timerID("end-idle", t.key)
	delete(h.outbox.active, id)
	if s := h.sessions[t.key]; s != nil && fmt.Sprint(s.sum.DoneAtMs) != t.payload {
		return
	}
	if err == nil {
		err = h.store.consumeTimer("end-idle", t.key)
	} else {
		_, err = h.store.db.Exec("UPDATE outbox SET available_at=?,attempts=attempts+1,last_error=? WHERE id=?",
			h.now().Add(doneEndPoll).UnixMilli(), err.Error(), id)
	}
	if err != nil {
		h.log.Error("recording Leader end", "err", err)
	}
}
