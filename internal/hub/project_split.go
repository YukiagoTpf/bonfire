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

const (
	splitMarker = "project_folder_migration"
	splitV1     = "split"
	unsplitV1   = "unsplit"
	splitV2     = "split2"
	unsplitV2   = "unsplit2"
)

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
	case splitV2, unsplitV2:
		return false, nil
	case "", splitV1, unsplitV1:
	default:
		return false, fmt.Errorf("unknown project migration state %q", state)
	}
	// The presence of the old schema is enough. A DB can contain valid
	// devices or fleet rows even if its metadata is empty.
	if err := s.backupProjectStore("before-project-resplit"); err != nil {
		return false, fmt.Errorf("backing up projects: %w", err)
	}
	return true, nil
}

func splitProjects(tx *sql.Tx) error {
	var state string
	if err := tx.QueryRow("SELECT COALESCE((SELECT value FROM meta WHERE key=?), '')", splitMarker).Scan(&state); err != nil {
		return err
	}
	if state == splitV2 || state == unsplitV2 {
		return nil
	}
	f, err := readProjectFleet(tx)
	if err != nil {
		return err
	}
	// Before v1 every project was a legacy project. After v1 the journal
	// identifies them, including originals which v1 folded or a client merged.
	var originals map[string]*pb.Project
	switch state {
	case "":
		if _, err := tx.Exec(splitSchema); err != nil {
			return err
		}
	case splitV1, unsplitV1:
		u, err := readProjectSplits(tx)
		if err != nil {
			return err
		}
		originals = u.originals
		if state == splitV1 {
			if err := u.restore(tx, f); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM project_split_moves; DELETE FROM project_splits"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unexpected project migration state %q", state)
	}
	if err := f.split(tx, originals); err != nil {
		return err
	}
	if err := f.write(tx); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO meta(key,value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", splitMarker, splitV2)
	return err
}

func (s *Store) backupProjectStore(label string) error {
	name := filepath.Base(s.path) + "." + label + "-" + time.Now().UTC().Format("20060102T150405Z") + "-*"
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
	changes  map[[2]string]Change
}

func readProjectFleet(tx *sql.Tx) (*projectFleet, error) {
	f := &projectFleet{
		projects: map[string]*pb.Project{}, sessions: map[string]*pb.SessionSummary{},
		tasks: map[string]*pb.Task{}, changes: map[[2]string]Change{},
	}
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

// Restoring v1 and applying v2 can touch the same object. Publish only its
// final value (or tombstone), including in the SQL mirrors.
func (f *projectFleet) change(kind, key string, msg proto.Message) {
	f.changes[[2]string{kind, key}] = Change{kind, key, msg}
}

func (f *projectFleet) write(tx *sql.Tx) error {
	if len(f.changes) == 0 {
		return nil
	}
	rev, err := nextFleetRevision(tx)
	if err != nil {
		return err
	}
	changes := make([]Change, 0, len(f.changes))
	for _, c := range f.changes {
		switch v := c.Msg.(type) {
		case *pb.Project:
			v.Rev = rev
		case *pb.Task:
			v.Rev = rev
		case *pb.SessionSummary:
			v.Rev = rev
		}
		changes = append(changes, c)
	}
	return storeFleetChanges(tx, changes, rev)
}

func (f *projectFleet) split(tx *sql.Tx, originals map[string]*pb.Project) error {
	plan, err := planFolderSplit(f, originals)
	if err != nil {
		return err
	}
	if err := f.writeSplitProjects(tx, plan); err != nil {
		return err
	}
	for key, s := range f.sessions {
		id := ""
		if s.Role != fireKeeperRole {
			id = plan.dirs.deepest(s.Ref.GetMachineId(), s.Ref.GetEnvId(), s.Cwd)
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
			f.change(kindSession, key, s)
		}
	}
	for key, t := range f.tasks {
		if id := plan.folded[t.ProjectId]; id != "" {
			if err := recordProjectMove(tx, kindTask, key, t.ProjectId, id); err != nil {
				return err
			}
			t.ProjectId = id
			f.change(kindTask, key, t)
		}
	}
	for _, row := range splitLedgerTables {
		journal := `INSERT INTO project_split_moves(kind,id,original_id,project_id)
			SELECT ?,r.id,r.project_id,p.project_id
			FROM ` + row.table + ` AS r JOIN project_split_moves AS p ON p.id=r.project_id
			WHERE p.kind='project'`
		if _, err := tx.Exec(journal, row.kind); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE "+row.table+" SET project_id=m.project_id FROM project_split_moves m WHERE m.kind=? AND m.id="+row.table+".id", row.kind); err != nil {
			return err
		}
	}
	return nil
}

func recordProjectMove(tx *sql.Tx, kind, key, old, next string) error {
	_, err := tx.Exec("INSERT INTO project_split_moves(kind,id,original_id,project_id) VALUES(?,?,?,?)", kind, key, old, next)
	return err
}
