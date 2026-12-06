package hub

import (
	"database/sql"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProjectResplitDryRun(t *testing.T) {
	source := os.Getenv("BONFIRE_RESPLIT_DB")
	if source == "" {
		t.Skip("set BONFIRE_RESPLIT_DB to a hub.db to inspect its migration on a temporary copy")
	}
	dryRunProjectResplit(t, source)
}

func dryRunProjectResplit(t *testing.T, source string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "hub.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := copyResplitFile(source+suffix, file+suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// Inspect the copy without applying any schema updates before startup.
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	beforeStore := &Store{db: db}
	beforeMarker, err := beforeStore.Meta(splitMarker)
	if err != nil {
		t.Fatal(err)
	}
	beforeRev, err := beforeStore.Rev()
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	before, err := readProjectFleet(tx)
	if err != nil {
		t.Fatal(err)
	}
	var added []string
	if beforeMarker != "" {
		rows, err := tx.Query(`SELECT id FROM projects WHERE NOT EXISTS
			(SELECT 1 FROM project_splits WHERE project_id=projects.id) ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			added = append(added, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenServerStore(file)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	afterMarker, err := s.Meta(splitMarker)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("marker %q -> %q; projects %d -> %d", beforeMarker, afterMarker, len(before.projects), len(h.ledger.projects))
	for _, id := range slices.Sorted(maps.Keys(h.ledger.projects)) {
		p := h.ledger.projects[id]
		for _, loc := range p.Locations {
			t.Logf("project id=%q name=%q machine=%q env=%q dir=%q", id, p.Name, loc.MachineId, loc.EnvId, loc.Dir)
		}
	}
	var rehomed, unassigned int
	for key, session := range h.sessions {
		sum := session.sum
		if before.sessions[key].GetProjectId() != sum.ProjectId {
			rehomed++
		}
		if sum.Role != fireKeeperRole && sum.ProjectId == "" {
			unassigned++
		}
	}
	var folded, tombstones int
	if beforeMarker != afterMarker {
		if err := s.db.QueryRow("SELECT count(*) FROM project_split_moves WHERE kind='project'").Scan(&folded); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.QueryRow("SELECT count(*) FROM objects WHERE kind='project' AND deleted=1 AND rev>?", beforeRev).Scan(&tombstones); err != nil {
		t.Fatal(err)
	}
	t.Logf("sessions re-homed=%d, unassigned (non-Fire Keeper)=%d, originals folded=%d, project tombstones published=%d", rehomed, unassigned, folded, tombstones)
	t.Logf("user-added projects before migration=%d", len(added))
	for _, id := range added {
		survived := h.ledger.projects[id] != nil
		t.Logf("user-added id=%q name=%q survived=%t", id, before.projects[id].GetName(), survived)
		if !survived {
			t.Errorf("user-added project %q lost its ID", id)
		}
	}
}

func copyResplitFile(source, dest string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func TestProjectResplitDryRunPreservesSource(t *testing.T) {
	s := splitV1Store(t)
	// Keep the fixture connection open so uncheckpointed data is in its WAL.
	t.Setenv("BONFIRE_RESPLIT_DB", s.path)
	t.Run("copy", TestProjectResplitDryRun)
	if got, err := s.Meta(splitMarker); err != nil || got != "split" {
		t.Fatal("dry run changed source marker", got, err)
	}
	checkProjectOwner(t, s, "ledger_entries", "after-entry", "child")
	if files, err := filepath.Glob(s.path + ".before-project-resplit-*"); err != nil || len(files) != 0 {
		t.Fatal("unexpected backup beside source", files, err)
	}
}
