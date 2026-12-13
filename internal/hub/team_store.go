package hub

import (
	"database/sql"
	"errors"
	"strconv"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Before the reply the effect ID names the child. Once attached, the
// fleet summary carries the relation. Keep the row until the first
// report, so an older snapshot cannot end an unseen session.
const teamSchema = `
CREATE TABLE IF NOT EXISTS team_relations (
 id TEXT PRIMARY KEY, role INTEGER NOT NULL, parent_key TEXT NOT NULL,
 user_driven INTEGER NOT NULL, child_key TEXT UNIQUE, env_key TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS team_wait (
 caller TEXT NOT NULL, item TEXT NOT NULL, value INTEGER NOT NULL,
 PRIMARY KEY(caller,item)
);
`

func (e *effect) recordRelation(tx *sql.Tx) error {
	m := e.req.GetStartSession()
	if m == nil || e.plan.Resume != "" {
		return nil
	}
	role := m.Role
	if e.plan.Fire {
		role = fireKeeperRole
	}
	if role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		return nil
	}
	_, err := tx.Exec("INSERT INTO team_relations(id,role,parent_key,user_driven,env_key) VALUES(?,?,?,?,?)", e.id, role, e.plan.Parent, e.plan.UserLeader || e.plan.UserWorker, m.MachineId+"/"+m.EnvId)
	return err
}

func (s *Store) readRelation(e *effect) error {
	m := e.req.GetStartSession()
	if m == nil || e.plan.Resume != "" {
		return nil
	}
	var role pb.SessionRole
	var parent string
	var user bool
	err := s.db.QueryRow("SELECT role,parent_key,user_driven FROM team_relations WHERE id=?", e.id).Scan(&role, &parent, &user)
	// Ordinary starts and effects queued by a step 1 hub have only their frozen plan.
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	e.plan.Parent = parent
	e.plan.UserLeader = user && role == pb.SessionRole_SESSION_ROLE_LEADER
	e.plan.UserWorker = user && role == pb.SessionRole_SESSION_ROLE_WORKER
	if !e.plan.Fire {
		m.Role = role
	}
	return nil
}

func (h *Hub) loadUnreported() error {
	rows, err := h.store.db.Query("SELECT child_key FROM team_relations WHERE child_key IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return err
		}
		if s := h.sessions[key]; s != nil {
			s.awaitingReport = true
		}
	}
	return rows.Err()
}

func (h *Hub) storeTeamLocked(tx *sql.Tx, u *pb.FleetUpdate, after time.Duration) error {
	for _, ix := range u.Interactions {
		if ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || ix.HandledBy == nil {
			if _, err := tx.Exec("UPDATE worker_events SET delivery='void' WHERE card=? AND delivery='pending'", ix.Id); err != nil {
				return err
			}
		}
		if err := h.storeCardTimersLocked(tx, ix, after); err != nil {
			return err
		}
	}
	for _, d := range u.Deleted {
		if d.Kind == kindInteraction {
			if err := cancelTimer(tx, "handoff", d.Key); err != nil {
				return err
			}
			if err := cancelTimer(tx, "push-card", d.Key); err != nil {
				return err
			}
		}
		if d.Kind == kindSession {
			if err := voidWakes(tx, d.Key); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM worker_tasks WHERE worker=?", d.Key); err != nil {
				return err
			}
			if err := cancelTimer(tx, "push-turn", d.Key); err != nil {
				return err
			}
			if err := cancelTimer(tx, "end-idle", d.Key); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM team_relations WHERE child_key=?", d.Key); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM team_wait WHERE caller=?", d.Key); err != nil {
				return err
			}
		}
	}
	for _, sum := range u.Sessions {
		key := sessionKey(sum.Ref)
		s := h.sessions[key]
		if sum.Role == pb.SessionRole_SESSION_ROLE_WORKER {
			if sum.Parent != nil {
				if err := workerTask(tx, key, sessionKey(sum.Parent), ""); err != nil {
					return err
				}
			}
			if sum.Trouble.GetParentTold() && sum.Trouble.Kind == interruptedTrouble {
				if err := h.recordWorker(tx, sum, "trouble/"+strconv.FormatInt(sum.Trouble.SinceMs, 10), workerFailed, sum.Trouble.SinceMs, troubleLine(sum, h.now()), ""); err != nil {
					return err
				}
			}
		}
		if (!running(sum) || sum.DoneAtMs != 0) && (sum.Role == pb.SessionRole_SESSION_ROLE_LEADER || sum.Role == pb.SessionRole_SESSION_ROLE_WORKER) {
			if err := voidWakes(tx, key); err != nil {
				return err
			}
		}
		if s != nil && s.queueTurnPush {
			if err := scheduleTimer(tx, "push-turn", key, strconv.FormatInt(sum.LastTurnEndedAtMs, 10), time.Now().Add(turnDoneDelay)); err != nil {
				return err
			}
		}
		if s != nil && s.awaitingReport {
			// Moves and swaps may attach a session without a start command.
			if _, err := tx.Exec(`INSERT INTO team_relations(id,role,parent_key,user_driven,child_key) VALUES(?,?,?,?,?)
 ON CONFLICT(child_key) DO UPDATE SET parent_key=excluded.parent_key,role=excluded.role,user_driven=excluded.user_driven`,
				"session/"+key, sum.Role, sessionKey(sum.Parent), sum.UserDriven, key); err != nil {
				return err
			}
		} else if sum.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED || sum.HeadlessMove != nil {
			if _, err := tx.Exec("DELETE FROM team_relations WHERE child_key=?", key); err != nil {
				return err
			}
		}
	}
	return nil
}
