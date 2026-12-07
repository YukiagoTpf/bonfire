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

// storeProjects publishes projects and tasks, archives the given projects
// and writes ledger entries and notes, as a hub before the migration has
// them.
func storeProjects(t *testing.T, h *testHub, active []*pb.Project, tasks []*pb.Task, archived []*pb.Project, entries []*pb.LedgerEntry, notes []*pb.LedgerNote) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	var msgs []proto.Message
	for _, p := range active {
		msgs = append(msgs, p)
	}
	for _, task := range tasks {
		msgs = append(msgs, task)
	}
	if err := h.publishWithLocked(msgs, nil, func(tx *sql.Tx) error {
		for _, p := range archived {
			if err := archiveProject(tx, p); err != nil {
				return err
			}
		}
		for _, e := range entries {
			if _, err := insertLedgerEntry(tx, e, ""); err != nil {
				return err
			}
		}
		for _, n := range notes {
			if _, err := tx.Exec("INSERT INTO ledger_notes ("+noteFields+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
				n.Id, n.ProjectId, n.Kind, n.Title, n.Body, n.Reviewed, n.UpdatedAtMs, n.Rev, n.Deleted); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, p := range active {
		h.retainProject(&h.ledger.projectIndex, p)
	}
	for _, p := range archived {
		h.retainProject(&h.ledger.archived, p)
	}
	for _, task := range tasks {
		h.ledger.retainTask(task)
	}
}

// migrateCopy copies the hub's database as a hub from before the migration
// (marker unset; splitMarker set when given) and opens it as a server
// store, which runs the migration. It returns the migrated hub and the
// directory of the copy.
func migrateCopy(t *testing.T, h *testHub, marker string) (*Hub, string) {
	t.Helper()
	if _, err := h.store.db.Exec("DELETE FROM meta WHERE key=?", filesMergeMarker); err != nil {
		t.Fatal(err)
	}
	if marker != "" {
		if err := h.store.SetMeta(splitMarker, marker); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dst := filepath.Join(dir, "hub.db")
	if _, err := h.store.db.Exec("VACUUM INTO " + sqliteString(dst)); err != nil {
		t.Fatal(err)
	}
	store, err := OpenServerStore(dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if got, err := store.Meta(filesMergeMarker); err != nil || got != filesMergedV1 {
		t.Fatalf("marker %q, %v", got, err)
	}
	migrated, err := New(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	return migrated, dir
}

// reopen opens the migrated copy again: nothing may change.
func reopen(t *testing.T, migrated *Hub, dir string) {
	t.Helper()
	before, err := migrated.store.Meta("rev")
	if err != nil {
		t.Fatal(err)
	}
	again, err := OpenServerStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got, err := again.Meta("rev"); err != nil || got != before {
		t.Fatalf("a second start changed rev %s to %s (%v)", before, got, err)
	}
}

func oldDaemon(t *testing.T, h *testHub) *fakeDaemon {
	t.Helper()
	return h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs = []*pb.EnvInfo{
			{EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: herdrHostKind},
			{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: runtimeHostKind},
		}
	})
}

func ledgerTexts(t *testing.T, h *Hub, project string) []string {
	t.Helper()
	page, err := h.store.ledgerPage(&pb.LedgerPage{ProjectId: project, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range page.Entries {
		texts = append(texts, e.Text)
	}
	slices.Sort(texts)
	return texts
}

func at(machine, env, dir string) *pb.ProjectLocation {
	return &pb.ProjectLocation{MachineId: machine, EnvId: env, Dir: dir}
}

// The migration folds projects that are one folder on one filesystem into
// the oldest of them, and leaves their ids resolvable.
func TestMigrationMergesProjectsByFilesystem(t *testing.T) {
	h := newTestHub(t)
	d := oldDaemon(t, h)
	const root = "/home/me/proj"
	oldest := &pb.Project{Id: "oldest", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":native:" + root},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "native", root)}, CreatedAtMs: 100}
	newer := &pb.Project{Id: "newer", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:" + root}, Pinned: true,
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "runtime", root)}, CreatedAtMs: 200}
	elsewhere := &pb.Project{Id: "elsewhere", Name: "other", Keys: []string{"dir:" + h.dev.ID + ":runtime:/home/me/other"},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "runtime", "/home/me/other")}, CreatedAtMs: 300}
	archived := &pb.Project{Id: "archived", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:" + root},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "runtime", root)}, CreatedAtMs: 50}
	task := &pb.Task{Id: "task", ProjectId: newer.Id, LeaderSessionId: h.dev.ID + "/runtime/claude:l", Goal: "ship", State: pb.TaskState_TASK_STATE_WORKING}
	storeProjects(t, h, []*pb.Project{oldest, newer, elsewhere}, []*pb.Task{task}, []*pb.Project{archived},
		[]*pb.LedgerEntry{
			{Id: "e-old", ProjectId: oldest.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "from the terminal", AtMs: 1},
			{Id: "e-new", ProjectId: newer.Id, Source: pb.LedgerSource_LEDGER_SOURCE_SESSION, Text: "from the runtime", AtMs: 2},
			{Id: "e-git-old", ProjectId: oldest.Id, Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "ship (me)", Ref: strings.Repeat("a", 40), AtMs: 3},
			{Id: "e-git-new", ProjectId: newer.Id, Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "ship (me)", Ref: strings.Repeat("a", 40), AtMs: 4},
			{Id: "e-archived", ProjectId: archived.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "from before it was removed", AtMs: 5},
		},
		[]*pb.LedgerNote{
			{Id: "n-old", ProjectId: oldest.Id, Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "old", Body: "b", Rev: 1},
			{Id: "n-new", ProjectId: newer.Id, Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_CONVENTION, Title: "new", Body: "b", Rev: 1},
		})
	d.send(t, reportIn("native", &pb.DaemonSession{SessionId: "claude:t", Cwd: root, HostStatus: pb.HostStatus_HOST_STATUS_NOT_RUNNING}))
	d.send(t, reportIn("runtime", &pb.DaemonSession{SessionId: "claude:l", Cwd: root, HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "sessions in a project", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		term, leader := h.sessions[h.dev.ID+"/native/claude:t"], h.sessions[h.dev.ID+"/runtime/claude:l"]
		return term != nil && leader != nil && term.sum.ProjectId != "" && leader.sum.ProjectId != ""
	})

	migrated, dir := migrateCopy(t, h, "")
	if backups, err := filepath.Glob(filepath.Join(dir, "hub.db.before-project-files-env-*")); err != nil || len(backups) != 1 {
		t.Fatalf("backup of the database before the migration: %v, %v", backups, err)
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
	if want := []string{"from before it was removed", "from the runtime", "from the terminal", "ship (me)"}; !slices.Equal(ledgerTexts(t, migrated, oldest.Id), want) {
		t.Errorf("merged ledger: %v", ledgerTexts(t, migrated, oldest.Id))
	}
	notes, err := migrated.store.ledgerNotes(oldest.Id)
	if err != nil || len(notes.Notes) != 2 {
		t.Errorf("merged notes: %v, %v", notes, err)
	}
	reopen(t, migrated, dir)
}

// A folder whose projects are all archived folds into the oldest of them,
// which stays archived with everything it had.
func TestMigrationKeepsArchivedOnlyGroup(t *testing.T) {
	h := newTestHub(t)
	oldDaemon(t, h)
	const root = "/home/me/proj"
	oldest := &pb.Project{Id: "oldest", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":native:" + root},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "native", root)}, CreatedAtMs: 100}
	newer := &pb.Project{Id: "newer", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:" + root}, Pinned: true,
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "runtime", root)}, CreatedAtMs: 200}
	task := &pb.Task{Id: "task", ProjectId: newer.Id, LeaderSessionId: h.dev.ID + "/runtime/claude:l", Goal: "ship", State: pb.TaskState_TASK_STATE_WORKING}
	storeProjects(t, h, nil, []*pb.Task{task}, []*pb.Project{oldest, newer},
		[]*pb.LedgerEntry{
			{Id: "e-old", ProjectId: oldest.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "kept", AtMs: 1},
			{Id: "e-new", ProjectId: newer.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "moved", AtMs: 2},
			{Id: "e-git-old", ProjectId: oldest.Id, Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "ship (me)", Ref: strings.Repeat("a", 40), AtMs: 3},
			{Id: "e-git-new", ProjectId: newer.Id, Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "ship (me)", Ref: strings.Repeat("a", 40), AtMs: 4},
		},
		[]*pb.LedgerNote{{Id: "n-old", ProjectId: oldest.Id, Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "old", Body: "b", Rev: 1}})

	migrated, dir := migrateCopy(t, h, "")
	if backups, err := filepath.Glob(filepath.Join(dir, "hub.db.before-project-files-env-*")); err != nil || len(backups) != 1 {
		t.Fatalf("backup of a database with only archived projects: %v, %v", backups, err)
	}
	migrated.mu.Lock()
	defer migrated.mu.Unlock()
	if len(migrated.ledger.projects) != 0 || len(migrated.ledger.archived.projects) != 1 {
		t.Fatalf("projects after the migration: %v, archived %v", migrated.ledger.projects, migrated.ledger.archived.projects)
	}
	kept := migrated.ledger.archived.projects[oldest.Id]
	if kept == nil || !kept.Pinned || kept.Locations[0].EnvId != "native" || !slices.Equal(kept.Keys, []string{"dir:" + h.dev.ID + ":native:" + root}) {
		t.Fatalf("the oldest archived project: %v", kept)
	}
	if got := migrated.ledger.aliases[newer.Id]; got != oldest.Id {
		t.Errorf("the folded id resolves to %q", got)
	}
	if got := migrated.ledger.tasks[task.Id].ProjectId; got != oldest.Id {
		t.Errorf("task in project %q", got)
	}
	if want := []string{"kept", "moved", "ship (me)"}; !slices.Equal(ledgerTexts(t, migrated, oldest.Id), want) {
		t.Errorf("merged ledger: %v", ledgerTexts(t, migrated, oldest.Id))
	}
	notes, err := migrated.store.ledgerNotes(oldest.Id)
	if err != nil || len(notes.Notes) != 1 {
		t.Errorf("merged notes: %v, %v", notes, err)
	}
	reopen(t, migrated, dir)
}

// A project that is not one folder (a legacy one, back after the folder
// migration was undone) is left as it is.
func TestMigrationLeavesMultiLocationProjects(t *testing.T) {
	h := newTestHub(t)
	oldDaemon(t, h)
	legacy := &pb.Project{Id: "legacy", Name: "repo", Keys: []string{"example.com/me/repo", "local:" + h.dev.ID + ":/home/me/checkout"},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "native", "/home/me/checkout"), at(h.dev.ID, "runtime", "/home/me/checkout-2")}, CreatedAtMs: 100}
	first := &pb.Project{Id: "first", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":native:/home/me/proj"},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "native", "/home/me/proj")}, CreatedAtMs: 200}
	second := &pb.Project{Id: "second", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:/home/me/proj"},
		Locations: []*pb.ProjectLocation{at(h.dev.ID, "runtime", "/home/me/proj")}, CreatedAtMs: 300}
	storeProjects(t, h, []*pb.Project{legacy, first, second}, nil, nil,
		[]*pb.LedgerEntry{{Id: "e-legacy", ProjectId: legacy.Id, Source: pb.LedgerSource_LEDGER_SOURCE_USER, Text: "kept", AtMs: 1}}, nil)

	migrated, dir := migrateCopy(t, h, unsplitV2)
	migrated.mu.Lock()
	defer migrated.mu.Unlock()
	if len(migrated.ledger.projects) != 2 || migrated.ledger.projects[legacy.Id] == nil || migrated.ledger.projects[first.Id] == nil {
		t.Fatalf("projects after the migration: %v", migrated.ledger.projects)
	}
	if got := migrated.ledger.projects[legacy.Id]; !proto.Equal(got, legacy) {
		t.Errorf("the legacy project changed: %v", got)
	}
	if got := migrated.ledger.projects[first.Id]; got.Locations[0].EnvId != "native" {
		t.Errorf("the single-folder project: %v", got)
	}
	if got := ledgerTexts(t, migrated, legacy.Id); !slices.Equal(got, []string{"kept"}) {
		t.Errorf("the legacy ledger: %v", got)
	}
	reopen(t, migrated, dir)
}
