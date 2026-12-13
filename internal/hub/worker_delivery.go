package hub

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// One current row per Worker. Keep immutable event identities separately:
// a second turn may end before the first wake reaches the parent's queue.
const workerSchema = `
CREATE TABLE IF NOT EXISTS worker_tasks (
 worker TEXT PRIMARY KEY, parent TEXT NOT NULL, launch TEXT NOT NULL, latest TEXT
);
CREATE INDEX IF NOT EXISTS worker_parent ON worker_tasks(parent,launch);
CREATE TABLE IF NOT EXISTS worker_events (
 id TEXT PRIMARY KEY, worker TEXT NOT NULL, parent TEXT NOT NULL, outcome INTEGER NOT NULL,
 at_ms INTEGER NOT NULL, result TEXT NOT NULL, delivery TEXT NOT NULL,
 batch TEXT, card TEXT NOT NULL, launch TEXT NOT NULL, preview INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS worker_pending ON worker_events(parent,delivery,batch);
CREATE INDEX IF NOT EXISTS worker_batch ON worker_events(batch);
CREATE INDEX IF NOT EXISTS worker_card ON worker_events(card) WHERE card!='';
CREATE TABLE IF NOT EXISTS worker_wakes (
 id TEXT PRIMARY KEY, parent TEXT NOT NULL, digest TEXT NOT NULL, turn_id TEXT
);
CREATE INDEX IF NOT EXISTS worker_prompt ON worker_wakes(parent,digest,turn_id);
CREATE TABLE IF NOT EXISTS worker_stops (parent TEXT PRIMARY KEY);
CREATE VIEW IF NOT EXISTS worker_delivery AS
 SELECT w.worker,w.parent,w.launch,w.latest,e.outcome,e.at_ms,e.result,e.delivery
 FROM worker_tasks w LEFT JOIN worker_events e ON w.latest=e.id;
`

const (
	workerDone    = pb.WorkerOutcome_WORKER_OUTCOME_DONE
	workerFailed  = pb.WorkerOutcome_WORKER_OUTCOME_FAILED
	workerNeeds   = pb.WorkerOutcome_WORKER_OUTCOME_NEEDS_YOU
	workerStopped = pb.WorkerOutcome_WORKER_OUTCOME_STOPPED
	wakeHead      = 800
)

func workerTask(tx *sql.Tx, worker, parent, launch string) error {
	_, err := tx.Exec(`INSERT INTO worker_tasks(worker,parent,launch) VALUES(?,?,?)
 ON CONFLICT(worker) DO UPDATE SET parent=excluded.parent,launch=excluded.launch,latest=NULL
 WHERE worker_tasks.parent!=excluded.parent`, worker, parent, launch)
	return err
}

func wakeParentClosed(p *session) bool {
	return p == nil || !running(p.sum) || p.sum.DoneAtMs != 0 || p.sum.FinishedAtMs != 0
}

func (h *Hub) recordWorker(tx *sql.Tx, s *pb.SessionSummary, event string, outcome pb.WorkerOutcome, at int64, result, card string) error {
	if s.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.Parent == nil || s.TakenOver {
		return nil
	}
	child, parent := sessionKey(s.Ref), sessionKey(s.Parent)
	if err := workerTask(tx, child, parent, ""); err != nil {
		return err
	}
	id := commandID("worker", child, event)
	delivery := "pending"
	if wakeParentClosed(h.sessions[parent]) {
		delivery = "void"
	}
	if at <= 0 {
		at = h.now().UnixMilli()
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO worker_events(id,worker,parent,outcome,at_ms,result,delivery,card,launch,preview)
 SELECT ?,worker,parent,?,?,?,CASE WHEN EXISTS(SELECT 1 FROM worker_stops WHERE parent=?) THEN 'void' ELSE ? END,?,launch,?
 FROM worker_tasks WHERE worker=?`, id, outcome, at, result, parent, delivery, card, clipRunes(result, wakeHead) != result, child)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err = tx.Exec("UPDATE worker_tasks SET latest=? WHERE worker=?", id, child); err != nil {
		return err
	}
	return scheduleTimer(tx, "wake", "wake/"+parent, parent, h.now())
}

func voidWakes(tx *sql.Tx, key string) error {
	if _, err := tx.Exec("UPDATE worker_events SET delivery='void' WHERE parent=? AND delivery='pending'", key); err != nil {
		return err
	}
	return cancelTimer(tx, "wake", "wake/"+key)
}

func (h *Hub) restoreWakesLocked() error {
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, s := range h.sessions {
		if s.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && s.sum.Parent != nil {
			if err := workerTask(tx, key, sessionKey(s.sum.Parent), ""); err != nil {
				return err
			}
		}
	}
	rows, err := tx.Query("SELECT DISTINCT parent FROM worker_events WHERE delivery='pending' AND batch IS NULL")
	if err != nil {
		return err
	}
	var parents []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		parents = append(parents, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range parents {
		if err := scheduleTimer(tx, "wake", "wake/"+p, p, h.now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Freeze the membership, wire text and both retry IDs together before any RPC.
func (h *Hub) flushWakesLocked() error {
	timers, err := h.store.timers("wake")
	if err != nil {
		return err
	}
	for _, timer := range timers {
		if timer.due > h.now().UnixMilli() {
			continue
		}
		if err := h.batchWakeLocked(timer); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) batchWakeLocked(timer teamTimer) error {
	parent := timer.payload
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p := h.sessions[parent]
	if wakeParentClosed(p) {
		if err := voidWakes(tx, parent); err != nil {
			return err
		}
		return tx.Commit()
	}
	if p.sum.PendingInteractions > 0 || (!idle(p.sum) && h.envs[p.sum.Ref.MachineId+"/"+p.sum.Ref.EnvId].GetHostKind() != runtimeHostKind) {
		return nil
	}
	// A sibling result can arrive before the current send replies. Leave it
	// on the parent's timer so it cannot bypass a draft refusal.
	var sending bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM worker_events WHERE parent=? AND delivery='pending' AND batch IS NOT NULL)", parent).Scan(&sending); err != nil {
		return err
	}
	if sending {
		return nil
	}
	if err := cancelTimer(tx, "wake", "wake/"+parent); err != nil {
		return err
	}
	// Read bounded heads, never a pile of full answers under the hub lock.
	rows, err := tx.Query(`SELECT id,worker,outcome,substr(result,1,?),preview,card FROM worker_events
 WHERE parent=? AND delivery='pending' AND batch IS NULL ORDER BY rowid LIMIT 128`, wakeHead, parent)
	if err != nil {
		return err
	}
	var lines, ids, stale []string
	for rows.Next() {
		var id, key, head, card string
		var outcome pb.WorkerOutcome
		var preview bool
		if err := rows.Scan(&id, &key, &outcome, &head, &preview, &card); err != nil {
			rows.Close()
			return err
		}
		s := h.sessions[key]
		if s == nil || s.sum.TakenOver || sessionKey(s.sum.Parent) != parent || !h.currentCard(parent, card) {
			stale = append(stale, id)
			continue
		}
		label := map[pb.WorkerOutcome]string{workerDone: "done", workerStopped: "stopped", workerFailed: "failed", workerNeeds: "needs you"}[outcome]
		if outcome != workerNeeds {
			head = fmt.Sprintf("Worker %s (%s) %s: %s", memberName(s.sum), s.sum.Ref.SessionId, label, head)
		}
		if preview {
			head += "… (bonfire team result " + s.sum.Ref.SessionId + " " + id + ")"
		}
		ids = append(ids, id)
		lines = append(lines, head)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range stale {
		if _, err := tx.Exec("UPDATE worker_events SET delivery='void' WHERE id=?", id); err != nil {
			return err
		}
	}
	if len(ids)+len(stale) == 128 {
		if err := scheduleTimer(tx, "wake", "wake/"+parent, parent, h.now()); err != nil {
			return err
		}
	}
	if len(ids) == 0 {
		return tx.Commit()
	}
	id := ledgerID()
	text := strings.Join(lines, "\n")
	msg := &pb.SendMessage{Session: cloneRef(p.sum.Ref), ClientMsgId: id, Text: text, Delivery: "after_turn"}
	t := transition{command: command{ID: id, Kind: "wake-send", Key: parent}}
	t.enqueue(parent, "send", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: msg}}, effectPlan{
		Team: true, Wake: id, WakeRetries: uint(timer.attempts),
	})
	if err := t.save(tx, "pending", nil); err != nil {
		return err
	}
	if err := t.next.insert(tx); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO worker_wakes(id,parent,digest) VALUES(?,?,?)", id, parent, wakeDigest(parent, text)); err != nil {
		return err
	}
	for _, event := range ids {
		if _, err := tx.Exec("UPDATE worker_events SET batch=? WHERE id=?", id, event); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h *Hub) currentCard(parent, id string) bool {
	if id == "" {
		return true
	}
	it := h.ixs[id]
	return it != nil && it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && sessionKey(it.ix.HandledBy) == parent
}

func wakeDigest(key, text string) string { return commandID("wake", key, strings.TrimSpace(text)) }

// Prefer the echoed client message ID. Older transcripts have only the exact
// prompt. Scope that fallback to this parent and consume it at most once.
func (h *Hub) bindWake(tx *sql.Tx, key string, t *pb.Turn, msgID string) error {
	if t.Prompt == "" || len(t.WorkerNotices) > 0 {
		return nil
	}
	var id string
	var err error
	if msgID != "" {
		err = tx.QueryRow("SELECT id FROM worker_wakes WHERE parent=? AND id=?", key, msgID).Scan(&id)
	} else {
		err = tx.QueryRow(`SELECT id FROM worker_wakes WHERE parent=? AND digest=? AND (turn_id=? OR turn_id IS NULL)
 ORDER BY turn_id IS NULL,rowid LIMIT 1`, key, wakeDigest(key, t.Prompt), t.TurnId).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query("SELECT worker,outcome,at_ms,launch FROM worker_events WHERE batch=? AND delivery!='void' ORDER BY rowid", id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var worker string
		notice := &pb.WorkerNotice{}
		if err := rows.Scan(&worker, &notice.Outcome, &notice.AtMs, &notice.LaunchTurnId); err != nil {
			rows.Close()
			return err
		}
		notice.Worker = splitKey(worker)
		t.WorkerNotices = append(t.WorkerNotices, notice)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(t.WorkerNotices) == 0 {
		return nil
	}
	t.FromTeam = true
	if _, err := tx.Exec("UPDATE worker_wakes SET turn_id=? WHERE id=?", t.TurnId, id); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE worker_events SET delivery=CASE WHEN preview=0 THEN 'read' ELSE 'sent' END WHERE batch=? AND delivery IN ('pending','sent')`, id)
	if err != nil {
		return err
	}
	for _, notice := range t.WorkerNotices {
		if notice.Outcome == workerDone {
			if err := h.armAutoFinish(tx, sessionKey(notice.Worker)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *Hub) workerResult(parent, query string) (*pb.TeamReply, error) {
	parts := strings.Fields(query)
	if len(parts) < 1 || len(parts) > 2 {
		return nil, invalidf("expected a Worker and optional result ID")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.findMemberLocked(parent, parts[0])
	if err != nil {
		return nil, err
	}
	if sessionKey(s.sum.Parent) != parent || s.sum.Role != pb.SessionRole_SESSION_ROLE_WORKER {
		return nil, forbiddenf("only the direct parent can read a Worker result")
	}
	tx, err := h.store.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id, text string
	if len(parts) == 2 {
		id = parts[1]
	}
	err = tx.QueryRow(`SELECT id,result FROM worker_events WHERE parent=? AND worker=? AND delivery IN ('sent','read') AND (?='' OR id=?) ORDER BY rowid DESC LIMIT 1`, parent, sessionKey(s.sum.Ref), id, id).Scan(&id, &text)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound("Worker result")
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec("UPDATE worker_events SET delivery='read' WHERE id=?", id); err != nil {
		return nil, err
	}
	if err := h.armAutoFinish(tx, sessionKey(s.sum.Ref)); err != nil {
		return nil, err
	}
	return &pb.TeamReply{Message: text}, tx.Commit()
}

// Turn IDs are sequence-based. Reusing one for a different prompt after a
// rewrite must not attach an earlier launch to unrelated work.
func restoreLaunches(tx *sql.Tx, key string, turns []*pb.Turn) error {
	rows, err := tx.Query(`SELECT t.turn_id,t.data FROM turns t JOIN
 (SELECT DISTINCT launch FROM worker_tasks WHERE parent=? AND launch!='') w
 ON w.launch=t.turn_id WHERE t.skey=?`, key, key)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := make(map[string]*pb.Turn, len(turns))
	for _, turn := range turns {
		byID[turn.TurnId] = turn
	}
	for rows.Next() {
		var id string
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		if current := byID[id]; current != nil {
			old := &pb.Turn{}
			if err := proto.Unmarshal(data, old); err != nil {
				return err
			}
			if old.Prompt == current.Prompt {
				current.LaunchedWorkers = old.LaunchedWorkers
			}
		}
	}
	return rows.Err()
}

func (h *Hub) workerTurns(tx *sql.Tx, s *pb.SessionSummary, st Stream, from uint64, items []*pb.Item, turns []*pb.Turn, reset bool) error {
	key := sessionKey(s.Ref)
	for _, t := range turns {
		if t.Abandoned {
			continue
		}
		if s.Role == pb.SessionRole_SESSION_ROLE_LEADER || s.Role == pb.SessionRole_SESSION_ROLE_WORKER {
			var msgID string
			if t.SeqFrom >= from && t.SeqFrom-from < uint64(len(items)) {
				it := items[t.SeqFrom-from]
				msgID = it.ClientMsgId
				if it.Kind == pb.ItemKind_ITEM_KIND_MARKER && t.SeqFrom-from+1 < uint64(len(items)) {
					msgID = items[t.SeqFrom-from+1].ClientMsgId
				}
			}
			if err := h.bindWake(tx, key, t, msgID); err != nil {
				return err
			}
			if !reset && s.Role == pb.SessionRole_SESSION_ROLE_WORKER && t.Prompt != "" && t.SeqFrom >= from {
				if err := cancelTimer(tx, "auto-finish", key); err != nil {
					return err
				}
				if _, err := tx.Exec("UPDATE worker_tasks SET latest=NULL WHERE worker=?", key); err != nil {
					return err
				}
			}
			// A new assignment from the owner or Keeper re-arms an interrupted
			// Leader. An already queued wake does not.
			if !reset && t.Prompt != "" && len(t.WorkerNotices) == 0 && t.SeqFrom >= from {
				if _, err := tx.Exec("DELETE FROM worker_stops WHERE parent=?", key); err != nil {
					return err
				}
			}
		}
		if s.Role != pb.SessionRole_SESSION_ROLE_WORKER || t.State == pb.TurnState_TURN_STATE_RUNNING || reset {
			continue
		}
		outcome, result := workerDone, t.Answer
		if turnFailed(t) || len(t.Steps) > 0 && t.Steps[len(t.Steps)-1].Label == "api_error" {
			outcome = workerFailed
			result = t.Steps[len(t.Steps)-1].Text
		} else if t.State == pb.TurnState_TURN_STATE_INTERRUPTED {
			outcome = workerStopped
		}
		if err := h.recordWorker(tx, s, "turn/"+st.History+"/"+t.TurnId, outcome, t.EndedAtMs, result, ""); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) registerWorker(t *transition, p effectPlan, child *pb.SessionSummary) {
	parent := h.sessions[p.Parent]
	var launch *pb.Turn
	if parent != nil && p.Launch != "" {
		if parent.fold != nil && parent.fold.cur.GetTurnId() == p.Launch {
			launch = proto.CloneOf(parent.fold.cur)
		}
	}
	t.write = func(tx *sql.Tx) error {
		if err := workerTask(tx, sessionKey(child.Ref), p.Parent, p.Launch); err != nil {
			return err
		}
		if p.Launch == "" {
			return nil
		}
		if launch == nil {
			var data []byte
			err := tx.QueryRow("SELECT data FROM turns WHERE skey=? AND turn_id=?", p.Parent, p.Launch).Scan(&data)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			launch = &pb.Turn{}
			if err := proto.Unmarshal(data, launch); err != nil {
				return err
			}
		}
		launch.LaunchedWorkers = append(launch.LaunchedWorkers, cloneRef(child.Ref))
		launch.Rev++
		if parent != nil {
			launch.StateSeq = parent.stream.NextSeq
		}
		data, err := proto.Marshal(launch)
		if err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE turns SET data=? WHERE skey=? AND turn_id=?", data, p.Parent, p.Launch)
		return err
	}
	after := t.after
	t.after = func() {
		after()
		if launch == nil || parent == nil {
			return
		}
		if parent.fold != nil && parent.fold.cur.GetTurnId() == p.Launch {
			parent.fold.cur = proto.CloneOf(launch)
		}
		parent.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{Session: cloneRef(parent.sum.Ref), Turns: []*pb.Turn{launch}}}})
	}
}

func (h *Hub) wakeReadyLocked(e *effect) (bool, error) {
	p := h.sessions[e.Key]
	if wakeParentClosed(p) {
		return false, nil
	}
	var pending bool
	err := h.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM worker_events WHERE batch=? AND delivery='pending')", e.plan.Wake).Scan(&pending)
	return pending, err
}

// Retry only when the daemon positively confirmed that no text was typed.
// An ambiguous reply can still acquire its notices when the prompt appears.
func wakeUntyped(rep *pb.Envelope, err error) bool {
	if err == nil {
		return rep.GetSendResult().GetDelivery() == pb.Delivery_DELIVERY_NONE
	}
	var pe *protocol.Error
	return errors.As(err, &pe) && pe.Code() == protocol.CodeRefused && !pe.Msg.GetInFlight() &&
		pe.Msg.GetRefusal().GetDelivery() == pb.Delivery_DELIVERY_NONE
}

func (h *Hub) finishWake(t *transition, e *effect, rep *pb.Envelope) {
	id := e.plan.Wake
	retry := wakeUntyped(rep, t.failure)
	if retry {
		t.after = func() { h.dropSaidLocked(e.Key, e.req.GetSendMessage().GetText()) }
	}
	t.write = func(tx *sql.Tx) error {
		if wakeParentClosed(h.sessions[e.Key]) {
			return voidWakes(tx, e.Key)
		}
		if !retry {
			_, err := tx.Exec("UPDATE worker_events SET delivery='sent' WHERE batch=? AND delivery='pending'", id)
			return err
		}
		// Concurrent stops, card closures and transcript echoes win. Never
		// resurrect a void event or send an already consumed result again.
		res, err := tx.Exec("UPDATE worker_events SET batch=NULL WHERE batch=? AND delivery='pending'", id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		// A rejected prompt has the same digest as its replacement.
		if _, err := tx.Exec("DELETE FROM worker_wakes WHERE id=? AND turn_id IS NULL", id); err != nil {
			return err
		}
		// The retry count travels with this parent's timer and frozen batch.
		// Only a definite refusal carries it forward to the next send.
		retries := min(e.plan.WakeRetries, 6)
		due := h.now().Add(min(time.Second<<retries, time.Minute))
		key := "wake/" + e.Key
		if err := scheduleTimer(tx, "wake", key, e.Key, due); err != nil {
			return err
		}
		// scheduleTimer preserves the deadline of an existing sibling timer.
		// All results for this parent must observe the new deadline instead.
		_, err = tx.Exec("UPDATE outbox SET attempts=?,available_at=? WHERE id=?", min(retries+1, 6), due.UnixMilli(), timerID("wake", key))
		return err
	}
}
