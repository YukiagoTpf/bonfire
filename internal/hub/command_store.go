package hub

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const commandSchema = `
CREATE TABLE IF NOT EXISTS commands (
 id TEXT PRIMARY KEY, kind TEXT NOT NULL, session_key TEXT NOT NULL,
 status TEXT NOT NULL, result BLOB, created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS task_operations (
 command_id TEXT PRIMARY KEY REFERENCES commands(id) ON DELETE CASCADE,
 task_id TEXT NOT NULL, finishing INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS task_busy ON task_operations(task_id,finishing);
CREATE INDEX IF NOT EXISTS commands_age ON commands(created_at) WHERE status!='pending';
CREATE TABLE IF NOT EXISTS changes (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, command_id TEXT, rev INTEGER,
 kind TEXT NOT NULL, key TEXT NOT NULL, deleted INTEGER NOT NULL DEFAULT 0, data BLOB
);
CREATE INDEX IF NOT EXISTS changes_rev ON changes(rev);
-- Each checkpoint survives a restart, but a restored database that reuses
-- a sequence number assigns it a different identity. Keep the checkpoint
-- just before the oldest retained change as a valid resume point.
CREATE TABLE IF NOT EXISTS fleet_marks (
 seq INTEGER PRIMARY KEY, epoch TEXT NOT NULL
);
INSERT OR IGNORE INTO fleet_marks SELECT COALESCE(MAX(seq),0), hex(randomblob(16)) FROM changes;
CREATE TRIGGER IF NOT EXISTS fleet_mark_insert AFTER INSERT ON changes BEGIN
 INSERT INTO fleet_marks VALUES (NEW.seq, hex(randomblob(16)));
END;
CREATE TRIGGER IF NOT EXISTS fleet_mark_delete AFTER DELETE ON changes BEGIN
 DELETE FROM fleet_marks WHERE seq = OLD.seq - 1;
END;
CREATE TABLE IF NOT EXISTS outbox (
 ordinal INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE,
 command_id TEXT NOT NULL REFERENCES commands(id),
 session_key TEXT NOT NULL, kind TEXT NOT NULL, payload BLOB NOT NULL,
 available_at INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
 last_error TEXT NOT NULL DEFAULT '', replayable INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS outbox_session ON outbox(session_key,ordinal);
CREATE INDEX IF NOT EXISTS outbox_command ON outbox(command_id);
CREATE INDEX IF NOT EXISTS outbox_due ON outbox(available_at);
`

func (s *Store) prepareCommands() error {
	var upgrading bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='meta')
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='commands')`).Scan(&upgrading)
	if err != nil {
		return err
	}
	if upgrading {
		return s.backupProjectStore("before-commands")
	}
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='commands') AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='team_relations')`).Scan(&upgrading)
	if err != nil {
		return err
	}
	if !upgrading {
		err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='team_relations') AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='worker_tasks')").Scan(&upgrading)
		if err != nil {
			return err
		}
		if upgrading {
			return s.backupProjectStore("before-worker-tasks")
		}
		err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='worker_tasks') AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='fleet_marks')").Scan(&upgrading)
		if err != nil || !upgrading {
			return err
		}
		return s.backupProjectStore("before-fleet-resume")
	}
	return s.backupProjectStore("before-team-relations")

}

type command struct {
	ID, Kind, Key string
}

func (s *Store) receipt(id string) (status string, reply *pb.Envelope, err error) {
	var data []byte
	err = s.db.QueryRow("SELECT status,result FROM commands WHERE id=?", id).Scan(&status, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil || status == "pending" {
		return status, nil, err
	}
	reply = &pb.Envelope{}
	if err = proto.Unmarshal(data, reply); err != nil {
		return "", nil, err
	}
	if reply.Error != nil {
		return status, nil, &protocol.Error{Msg: reply.Error}
	}
	return status, reply, nil
}

func wireResult(rep *pb.Envelope, err error) *pb.Envelope {
	out := &pb.Envelope{Body: rep.GetBody()}
	if err != nil {
		var pe *protocol.Error
		if !errors.As(err, &pe) {
			pe = protocol.Errorf(protocol.CodeInternal, "command failed")
		}
		out.Error = pe.Msg
	}
	return out
}

func (c command) save(tx *sql.Tx, status string, result *pb.Envelope) error {
	var data []byte
	if result != nil {
		var err error
		data, err = proto.Marshal(result)
		if err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO commands(id,kind,session_key,status,result,created_at) VALUES(?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET status=excluded.status,result=excluded.result,session_key=excluded.session_key,created_at=excluded.created_at
 WHERE commands.status IN ('pending','retryable')`, c.ID, c.Kind, c.Key, status, data, time.Now().UnixMilli())
	return err
}

// effectPlan captures the routing decision. Recovery must not resolve a
// title again or turn a Keeper start into a different send.
type effectPlan struct {
	Wake        string    `json:",omitempty"`
	WakeRetries uint      `json:",omitempty"`
	Launch      string    `json:",omitempty"`
	Stop        *stopPlan `json:",omitempty"`
	Wire        []byte
	Parent      string `json:",omitempty"`
	Project     string `json:",omitempty"`
	Prompt      string `json:",omitempty"`
	Card        string `json:",omitempty"`
	Caller      string `json:",omitempty"`
	Message     string `json:",omitempty"`
	UserWorker  bool   `json:",omitempty"`
	UserLeader  bool   `json:",omitempty"`
	Fire        bool   `json:",omitempty"`
	Resume      string `json:",omitempty"`
	Answer      bool   `json:",omitempty"`
	Team        bool   `json:",omitempty"`
	First       bool   `json:",omitempty"`
}

type effect struct {
	command
	id, kind   string
	plan       effectPlan
	req        *pb.Envelope
	attempts   int
	replayable bool
	created    int64
}

func (e *effect) insert(tx *sql.Tx) error {
	var err error
	e.plan.Wire, err = proto.Marshal(e.req)
	if err != nil {
		return err
	}
	data, err := json.Marshal(e.plan)
	if err != nil {
		return err
	}
	if err := e.recordRelation(tx); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO outbox(id,command_id,session_key,kind,payload,available_at) VALUES(?,?,?,?,?,?)`,
		e.id, e.ID, e.Key, e.kind, data, time.Now().UnixMilli())
	return err
}

func (s *Store) readEffect(id string) (*effect, error) {
	var data []byte
	e := &effect{id: id, req: &pb.Envelope{}}
	err := s.db.QueryRow(`SELECT o.command_id,c.kind,o.session_key,o.kind,o.payload,o.attempts,o.replayable,c.created_at
 FROM outbox o JOIN commands c ON o.command_id=c.id WHERE o.id=?`, id).Scan(&e.ID, &e.Kind, &e.Key, &e.kind, &data, &e.attempts, &e.replayable, &e.created)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &e.plan); err != nil {
		return nil, err
	}
	if err := proto.Unmarshal(e.plan.Wire, e.req); err != nil {
		return nil, err
	}
	if e.req.GetStartSession() == nil && e.req.GetSendMessage() == nil && e.req.GetEndSession() == nil && e.req.GetInterrupt() == nil {
		return nil, fmt.Errorf("invalid %s effect", e.kind)
	}
	if err := s.readRelation(e); err != nil {
		return nil, err
	}
	return e, nil
}
