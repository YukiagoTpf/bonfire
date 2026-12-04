package hub

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const splitMarker = "project_folder_migration"

const splitSchema = `
CREATE TABLE project_splits (
  project_id TEXT PRIMARY KEY, original_id TEXT NOT NULL, machine_id TEXT NOT NULL,
  env_id TEXT NOT NULL, dir TEXT NOT NULL, split_at_ms INTEGER NOT NULL,
  original_data BLOB
);
CREATE TABLE project_split_moves (
  kind TEXT NOT NULL, id TEXT NOT NULL, original_id TEXT NOT NULL, project_id TEXT NOT NULL,
  PRIMARY KEY(kind,id)
);`

// prepareProjectSplit runs before schema upgrades, hub initialization or
// recovery. An existing hub gets a complete backup outside the transaction.
func (s *Store) prepareProjectSplit() (bool, error) {
	var hasMeta bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='meta')").Scan(&hasMeta); err != nil {
		return false, err
	}
	if !hasMeta {
		return true, nil
	}
	state, err := s.Meta(splitMarker)
	if err != nil {
		return false, err
	}
	switch state {
	case "split", "unsplit":
		return false, nil
	case "":
	default:
		return false, fmt.Errorf("unknown project migration state %q", state)
	}
	// The presence of the old schema is enough. A DB can contain valid
	// devices or fleet rows even if its metadata is empty.
	if err := s.backupProjectStore(); err != nil {
		return false, fmt.Errorf("backing up projects: %w", err)
	}
	return true, nil
}

func splitProjects(tx *sql.Tx) error {
	if _, err := tx.Exec(splitSchema); err != nil {
		return err
	}
	var projects bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM objects WHERE kind='project' AND deleted=0)").Scan(&projects); err != nil {
		return err
	}
	if projects {
		f, err := readProjectFleet(tx)
		if err != nil {
			return err
		}
		if err := f.split(tx); err != nil {
			return err
		}
	}
	_, err := tx.Exec("INSERT INTO meta(key,value) VALUES(?, 'split')", splitMarker)
	return err
}

func (s *Store) backupProjectStore() error {
	name := filepath.Base(s.path) + ".before-project-split-" + time.Now().UTC().Format("20060102T150405Z") + "-*"
	file, err := os.CreateTemp(filepath.Dir(s.path), name)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if _, err := s.db.Exec("VACUUM INTO ?", file.Name()); err != nil {
		_ = os.Remove(file.Name())
		return err
	}
	return nil
}

// Both operations read the same protobuf objects that a starting hub would
// load. All changes, including the SQL ledger mirrors, use one fleet revision.
type projectFleet struct {
	projects map[string]*pb.Project
	sessions map[string]*pb.SessionSummary
	tasks    map[string]*pb.Task
	changes  []Change
}

func readProjectFleet(tx *sql.Tx) (*projectFleet, error) {
	f := &projectFleet{projects: map[string]*pb.Project{}, sessions: map[string]*pb.SessionSummary{}, tasks: map[string]*pb.Task{}}
	rows, err := tx.Query("SELECT kind,key,data FROM objects WHERE deleted=0 AND kind IN ('project','session','task')")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, key string
		var data []byte
		if err := rows.Scan(&kind, &key, &data); err != nil {
			return nil, err
		}
		var msg proto.Message
		switch kind {
		case kindProject:
			p := new(pb.Project)
			f.projects[key] = p
			msg = p
		case kindTask:
			t := new(pb.Task)
			f.tasks[key] = t
			msg = t
		case kindSession:
			s := new(pb.SessionSummary)
			f.sessions[key] = s
			msg = s
		}
		if err := proto.Unmarshal(data, msg); err != nil {
			return nil, fmt.Errorf("reading %s %q: %w", kind, key, err)
		}
		switch v := msg.(type) {
		case *pb.Project:
			if v.Id != key {
				return nil, fmt.Errorf("project id mismatch at %q", key)
			}
		case *pb.Task:
			if v.Id != key {
				return nil, fmt.Errorf("task id mismatch at %q", key)
			}
		case *pb.SessionSummary:
			if sessionKey(v.Ref) != key {
				return nil, fmt.Errorf("session reference mismatch at %q", key)
			}
		}
	}
	return f, rows.Err()
}

func (f *projectFleet) write(tx *sql.Tx) error {
	if len(f.changes) == 0 {
		return nil
	}
	rev, err := nextFleetRevision(tx)
	if err != nil {
		return err
	}
	for _, c := range f.changes {
		switch v := c.Msg.(type) {
		case *pb.Project:
			v.Rev = rev
		case *pb.Task:
			v.Rev = rev
		case *pb.SessionSummary:
			v.Rev = rev
		}
	}
	return storeFleetChanges(tx, f.changes, rev)
}

func (f *projectFleet) split(tx *sql.Tx) error {
	plan, err := planFolderSplit(f)
	if err != nil {
		return err
	}
	if err := f.writeSplitProjects(tx, plan); err != nil {
		return err
	}
	for key, s := range f.sessions {
		id := ""
		if s.Role != fireKeeperRole {
			id = plan.destination(s.ProjectId, s.Ref.MachineId, s.Ref.EnvId, s.Cwd)
		}
		changed := false
		for _, card := range s.Handoffs {
			if target := plan.folded[card.ProjectId]; target != "" {
				if err := recordProjectMove(tx, "handoff_card", key+"/"+card.Id, card.ProjectId, target); err != nil {
					return err
				}
				card.ProjectId = target
				changed = true
			}
		}
		if id != s.ProjectId {
			if err := recordProjectMove(tx, kindSession, key, s.ProjectId, id); err != nil {
				return err
			}
			s.ProjectId = id
			changed = true
		}
		if changed {
			f.changes = append(f.changes, Change{kindSession, key, s})
		}
	}
	for key, t := range f.tasks {
		leader := splitKey(t.LeaderSessionId)
		cwd := orElse(t.Dir, f.sessions[t.LeaderSessionId].GetCwd())
		id := plan.destination(t.ProjectId, leader.MachineId, leader.EnvId, cwd)
		if id != "" && id != t.ProjectId {
			if err := recordProjectMove(tx, kindTask, key, t.ProjectId, id); err != nil {
				return err
			}
			t.ProjectId = id
			f.changes = append(f.changes, Change{kindTask, key, t})
		}
	}
	if err := f.recordEntryMoves(tx); err != nil {
		return err
	}
	for _, row := range splitLedgerTables {
		// An attributable entry already has its precise destination. All
		// remaining rows of a folded original follow its recorded owner.
		journal := `INSERT INTO project_split_moves(kind,id,original_id,project_id)
			SELECT ?,r.id,r.project_id,p.project_id
			FROM ` + row.table + ` AS r JOIN project_split_moves AS p ON p.id=r.project_id
			WHERE p.kind='project' ON CONFLICT(kind,id) DO NOTHING`
		if _, err := tx.Exec(journal, row.kind); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE "+row.table+" SET project_id=m.project_id FROM project_split_moves m WHERE m.kind=? AND m.id="+row.table+".id", row.kind); err != nil {
			return err
		}
	}
	return f.write(tx)
}

func recordProjectMove(tx *sql.Tx, kind, key, old, next string) error {
	_, err := tx.Exec("INSERT INTO project_split_moves(kind,id,original_id,project_id) VALUES(?,?,?,?)", kind, key, old, next)
	return err
}

func (f *projectFleet) recordEntryMoves(tx *sql.Tx) error {
	rows, err := tx.Query("SELECT id,project_id,source,ref FROM ledger_entries WHERE source IN (?,?)", pb.LedgerSource_LEDGER_SOURCE_SESSION, pb.LedgerSource_LEDGER_SOURCE_TASK)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, old, ref string
		var source pb.LedgerSource
		if err := rows.Scan(&id, &old, &source, &ref); err != nil {
			return err
		}
		next := f.sessions[ref].GetProjectId()
		if source == pb.LedgerSource_LEDGER_SOURCE_TASK {
			next = f.tasks[ref].GetProjectId()
		}
		if next != "" && next != old {
			if err := recordProjectMove(tx, "entry", id, old, next); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}
