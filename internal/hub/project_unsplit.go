package hub

import (
	"database/sql"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// UnsplitProjects restores legacy identities and folds subsequent work on each
// split folder back into its original project. The caller holds the server lock.
func (s *Store) UnsplitProjects() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	err = tx.QueryRow("SELECT value FROM meta WHERE key=?", splitMarker).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("no project migration to undo")
	}
	if err != nil {
		return err
	}
	var undone string
	switch state {
	case unsplitV1, unsplitV2:
		return nil
	case splitV1:
		undone = unsplitV1
	case splitV2:
		undone = unsplitV2
	default:
		return fmt.Errorf("unknown project migration state %q", state)
	}
	u, err := readProjectSplits(tx)
	if err != nil {
		return err
	}
	f, err := readProjectFleet(tx)
	if err != nil {
		return err
	}
	if state == splitV1 {
		u.includeReaddedFolders(f)
	}
	if err := u.restore(tx, f); err != nil {
		return err
	}
	if err := u.unarchive(tx); err != nil {
		return err
	}
	if err := f.write(tx); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE meta SET value=? WHERE key=?", undone, splitMarker); err != nil {
		return err
	}
	return tx.Commit()
}

type projectSplits struct {
	parent    map[string]string
	originals map[string]*pb.Project
	dirs      projectDirs // Only the elected original owner of each migrated location.
	// Recorded owners also restore moves to/from an unassigned session or task.
	sessions, tasks, handoffs, cards map[string]string
}

func readProjectSplits(tx *sql.Tx) (*projectSplits, error) {
	u := &projectSplits{
		parent: map[string]string{}, originals: map[string]*pb.Project{}, dirs: projectDirs{},
		sessions: map[string]string{}, tasks: map[string]string{}, handoffs: map[string]string{}, cards: map[string]string{},
	}
	rows, err := tx.Query("SELECT project_id,original_id,original_data,machine_id,env_id,dir FROM project_splits")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, old string
		var data []byte
		var loc pb.ProjectLocation
		if err := rows.Scan(&id, &old, &data, &loc.MachineId, &loc.EnvId, &loc.Dir); err != nil {
			return nil, err
		}
		u.parent[id] = old
		if loc.Dir != "" {
			u.dirs[place(&loc)] = old
		}
		if id == old {
			p := new(pb.Project)
			if err := proto.Unmarshal(data, p); err != nil {
				return nil, err
			}
			if p.Id != id || len(p.Locations) == 0 {
				return nil, fmt.Errorf("incomplete migration record for %q", id)
			}
			u.originals[id] = p
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, original := range u.parent {
		if u.originals[original] == nil {
			return nil, fmt.Errorf("missing migration record for %q", original)
		}
	}
	moves, err := tx.Query("SELECT kind,id,original_id FROM project_split_moves WHERE kind IN ('session','task','handoff','handoff_card')")
	if err != nil {
		return nil, err
	}
	defer moves.Close()
	for moves.Next() {
		var kind, id, old string
		if err := moves.Scan(&kind, &id, &old); err != nil {
			return nil, err
		}
		switch kind {
		case kindSession:
			u.sessions[id] = old
		case kindTask:
			u.tasks[id] = old
		case "handoff":
			u.handoffs[id] = old
		case "handoff_card":
			u.cards[id] = old
		}
	}
	return u, moves.Err()
}

func (u *projectSplits) owner(recorded map[string]string, key, current string) string {
	if old, ok := recorded[key]; ok {
		return old
	}
	if old, ok := u.parent[current]; ok {
		return old
	}
	return current
}

// A standalone v1 undo historically folded re-added folders by location.
// The v2 upgrade keeps these explicit additions, even at an old location.
func (u *projectSplits) includeReaddedFolders(f *projectFleet) {
	for id, p := range f.projects {
		if _, known := u.parent[id]; !known && len(p.Locations) == 1 {
			if original := u.dirs[place(p.Locations[0])]; original != "" {
				u.parent[id] = original
			}
		}
	}
}

// The undo restores every pre-split project, including one an owner removed
// after the migration: restore recreates it from its snapshot, so its archive
// row must go or the hub would load the same ID as active and archived.
func (u *projectSplits) unarchive(tx *sql.Tx) error {
	var archive bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='archived_projects')").Scan(&archive); err != nil || !archive {
		return err
	}
	for id := range u.originals {
		if _, err := tx.Exec("DELETE FROM archived_projects WHERE id=?", id); err != nil {
			return err
		}
	}
	return nil
}

func (u *projectSplits) restore(tx *sql.Tx, f *projectFleet) error {
	for id, snapshot := range u.originals {
		if f.projects[id] == nil {
			f.projects[id] = proto.CloneOf(snapshot)
		}
	}
	// Restore recorded ownership first. Any later rows still belonging to a
	// split-off project follow it through the same merge as an old client.
	for _, row := range splitLedgerTables {
		if _, err := tx.Exec("UPDATE "+row.table+" SET project_id=m.original_id FROM project_split_moves AS m WHERE m.kind=? AND "+row.table+".id=m.id", row.kind); err != nil {
			return err
		}
	}
	for id, original := range u.parent {
		if id == original {
			continue
		}
		// Offline restoration retains every note written since the split.
		if err := moveLedgerRows(tx, id, original); err != nil {
			return err
		}
		if f.projects[id].GetPinned() {
			f.projects[original].Pinned = true
		}
		if f.projects[id] != nil {
			delete(f.projects, id)
			f.change(kindProject, id, nil)
		}
	}
	for id, snapshot := range u.originals {
		p := f.projects[id]
		p.Keys, p.Locations, p.Remote = snapshot.Keys, snapshot.Locations, snapshot.Remote
		f.change(kindProject, id, p)
	}
	for key, s := range f.sessions {
		id := u.owner(u.sessions, key, s.ProjectId)
		changed := id != s.ProjectId
		s.ProjectId = id
		for _, d := range s.Handoffs {
			original, ok := u.cards[key+"/"+d.Id]
			if !ok {
				original = u.owner(u.handoffs, d.Id, d.ProjectId)
			}
			if original != d.ProjectId {
				d.ProjectId = original
				changed = true
			}
		}
		if changed {
			f.change(kindSession, key, s)
		}
	}
	for key, t := range f.tasks {
		if id := u.owner(u.tasks, key, t.ProjectId); id != t.ProjectId {
			t.ProjectId = id
			f.change(kindTask, key, t)
		}
	}
	return nil
}

var splitLedgerTables = []struct{ kind, table string }{
	{"entry", "ledger_entries"}, {"note", "ledger_notes"}, {"handoff", "ledger_handoffs"},
}

// An old client may merge a migrated folder before the operator runs
// unsplit. Keep the first owner of its rows, including work added since
// migration. This journal is committed with the merge.
func (h *Hub) recordSplitMerge(tx *sql.Tx, source, target string, tasks []*pb.Task, sessions []*pb.SessionSummary) error {
	var original string
	err := tx.QueryRow("SELECT original_id FROM project_splits WHERE project_id=? AND (SELECT value FROM meta WHERE key=?) IN (?,?)", source, splitMarker, splitV1, splitV2).Scan(&original)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, row := range splitLedgerTables {
		_, err := tx.Exec("INSERT INTO project_split_moves(kind,id,original_id,project_id) SELECT ?,id,?,? FROM "+row.table+" WHERE project_id=? ON CONFLICT(kind,id) DO NOTHING", row.kind, original, target, source)
		if err != nil {
			return err
		}
	}
	record := func(kind, key string) error {
		_, err := tx.Exec("INSERT INTO project_split_moves(kind,id,original_id,project_id) VALUES(?,?,?,?) ON CONFLICT(kind,id) DO NOTHING", kind, key, original, target)
		return err
	}
	for _, t := range tasks {
		if err := record(kindTask, t.Id); err != nil {
			return err
		}
	}
	for _, s := range sessions {
		key := sessionKey(s.Ref)
		before := h.sessions[key].sum
		if before.ProjectId == source {
			if err := record(kindSession, key); err != nil {
				return err
			}
		}
		for _, card := range before.Handoffs {
			if card.ProjectId == source {
				// Cards normally inherit the journaled handoff row. A card
				// without such a row still needs its own original owner.
				_, err := tx.Exec(`INSERT INTO project_split_moves(kind,id,original_id,project_id)
					SELECT 'handoff_card',?,?,? WHERE NOT EXISTS
					(SELECT 1 FROM project_split_moves WHERE kind='handoff' AND id=?)
					ON CONFLICT(kind,id) DO NOTHING`, key+"/"+card.Id, original, target, card.Id)
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}
