package hub

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The migration folds projects that are one folder on one filesystem into
// the oldest of them, and leaves their ids resolvable.
func TestMigrationMergesProjectsByFilesystem(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs = []*pb.EnvInfo{
			{EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: herdrHostKind},
			{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: runtimeHostKind},
		}
	})
	const root = "/home/me/proj"
	oldest := &pb.Project{Id: "oldest", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":native:" + root},
		Locations: []*pb.ProjectLocation{{MachineId: h.dev.ID, EnvId: "native", Dir: root}}, CreatedAtMs: 100}
	newer := &pb.Project{Id: "newer", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:" + root}, Pinned: true,
		Locations: []*pb.ProjectLocation{{MachineId: h.dev.ID, EnvId: "runtime", Dir: root}}, CreatedAtMs: 200}
	elsewhere := &pb.Project{Id: "elsewhere", Name: "other", Keys: []string{"dir:" + h.dev.ID + ":runtime:/home/me/other"},
		Locations: []*pb.ProjectLocation{{MachineId: h.dev.ID, EnvId: "runtime", Dir: "/home/me/other"}}, CreatedAtMs: 300}
	archived := &pb.Project{Id: "archived", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:" + root},
		Locations: []*pb.ProjectLocation{{MachineId: h.dev.ID, EnvId: "runtime", Dir: root}}, CreatedAtMs: 50}
	task := &pb.Task{Id: "task", ProjectId: newer.Id, LeaderSessionId: h.dev.ID + "/runtime/claude:l", Goal: "ship", State: pb.TaskState_TASK_STATE_WORKING}
	h.mu.Lock()
	if err := h.publishWithLocked([]proto.Message{oldest, newer, elsewhere, task}, nil, func(tx *sql.Tx) error {
		if err := archiveProject(tx, archived); err != nil {
			return err
		}
		for _, e := range []*pb.LedgerEntry{
			{Id: "e-old", ProjectId: oldest.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "from the terminal", AtMs: 1},
			{Id: "e-new", ProjectId: newer.Id, Source: pb.LedgerSource_LEDGER_SOURCE_SESSION, Text: "from the runtime", AtMs: 2},
			{Id: "e-git-old", ProjectId: oldest.Id, Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "ship (me)", Ref: strings.Repeat("a", 40), AtMs: 3},
			{Id: "e-git-new", ProjectId: newer.Id, Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "ship (me)", Ref: strings.Repeat("a", 40), AtMs: 4},
			{Id: "e-archived", ProjectId: archived.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "from before it was removed", AtMs: 5},
		} {
			if _, err := insertLedgerEntry(tx, e, ""); err != nil {
				return err
			}
		}
		for _, n := range []*pb.LedgerNote{
			{Id: "n-old", ProjectId: oldest.Id, Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "old", Body: "b", Rev: 1},
			{Id: "n-new", ProjectId: newer.Id, Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_CONVENTION, Title: "new", Body: "b", Rev: 1},
		} {
			if _, err := tx.Exec("INSERT INTO ledger_notes ("+noteFields+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
				n.Id, n.ProjectId, n.Kind, n.Title, n.Body, n.Reviewed, n.UpdatedAtMs, n.Rev, n.Deleted); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		h.mu.Unlock()
		t.Fatal(err)
	}
	for _, p := range []*pb.Project{oldest, newer, elsewhere} {
		h.retainProject(&h.ledger.projectIndex, p)
	}
	h.retainProject(&h.ledger.archived, archived)
	h.ledger.retainTask(task)
	h.mu.Unlock()
	d.send(t, reportIn("native", &pb.DaemonSession{SessionId: "claude:t", Cwd: root, HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING}))
	d.send(t, reportIn("runtime", &pb.DaemonSession{SessionId: "claude:l", Cwd: root, HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "sessions in a project", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		term, leader := h.sessions[h.dev.ID+"/native/claude:t"], h.sessions[h.dev.ID+"/runtime/claude:l"]
		return term != nil && leader != nil && term.sum.ProjectId != "" && leader.sum.ProjectId != ""
	})

	// A hub from before the migration: the marker is not set yet.
	if _, err := h.store.db.Exec("DELETE FROM meta WHERE key=?", filesMergeMarker); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "hub.db")
	if _, err := h.store.db.Exec("VACUUM INTO " + sqliteString(dst)); err != nil {
		t.Fatal(err)
	}
	store, err := OpenServerStore(dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if marker, err := store.Meta(filesMergeMarker); err != nil || marker != filesMergedV1 {
		t.Fatalf("marker %q, %v", marker, err)
	}
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(dst), "hub.db.before-project-files-env-*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup of the database before the migration: %v, %v", backups, err)
	}
	migrated, err := New(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	migrated.mu.Lock()
	defer migrated.mu.Unlock()
	if len(migrated.ledger.projects) != 2 || migrated.ledger.projects[oldest.Id] == nil || migrated.ledger.projects[elsewhere.Id] == nil {
		t.Fatalf("projects after the migration: %v", migrated.ledger.projects)
	}
	if p := migrated.ledger.projects[oldest.Id]; !p.Pinned || p.Locations[0].EnvId != "native" ||
		!slices.Equal(p.Keys, []string{"dir:" + h.dev.ID + ":native:" + root}) {
		t.Fatalf("the oldest project took the folder: %v", p)
	}
	if len(migrated.ledger.archived.projects) != 0 {
		t.Fatalf("archived projects left: %v", migrated.ledger.archived.projects)
	}
	for id, want := range map[string]string{newer.Id: oldest.Id, archived.Id: oldest.Id} {
		if migrated.ledger.aliases[id] != want {
			t.Errorf("alias of %s: %q", id, migrated.ledger.aliases[id])
		}
		p, err := migrated.projectLocked(id)
		if err != nil || p.Id != want {
			t.Errorf("%s resolves to %v, %v", id, p, err)
		}
	}
	if got := migrated.ledger.tasks[task.Id].ProjectId; got != oldest.Id {
		t.Errorf("task in project %q", got)
	}
	for key, want := range map[string]string{h.dev.ID + "/native/claude:t": oldest.Id, h.dev.ID + "/runtime/claude:l": oldest.Id} {
		if got := migrated.sessions[key].sum.ProjectId; got != want {
			t.Errorf("%s in project %q", key, got)
		}
	}
	// Everything both ledgers held is in the one, a commit reported to
	// both once.
	page, err := migrated.store.ledgerPage(&pb.LedgerPage{ProjectId: oldest.Id, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range page.Entries {
		texts = append(texts, e.Text)
	}
	slices.Sort(texts)
	if want := []string{"from before it was removed", "from the runtime", "from the terminal", "ship (me)"}; !slices.Equal(texts, want) {
		t.Errorf("merged ledger: %v", texts)
	}
	notes, err := migrated.store.ledgerNotes(oldest.Id)
	if err != nil || len(notes.Notes) != 2 {
		t.Errorf("merged notes: %v, %v", notes, err)
	}
	// A second start leaves it alone.
	again, err := OpenServerStore(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if objs, err := again.Load(kindProject); err != nil || len(objs) != 2 {
		t.Fatalf("second start: %v, %v", objs, err)
	}
}
