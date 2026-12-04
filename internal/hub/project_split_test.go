package hub

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func oldLocation(dir string) *pb.ProjectLocation {
	return &pb.ProjectLocation{MachineId: "machine", EnvId: "native", Dir: dir}
}

func legacyProjectStore(t *testing.T) (*Store, string, []*pb.Project) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "hub.db")
	s, err := OpenStore(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	projects := []*pb.Project{
		{Id: "old", Name: "Renamed", Pinned: true, Keys: []string{"forge.example.com/team/app", "forge.example.com/older/app"}, Locations: []*pb.ProjectLocation{oldLocation("/one"), oldLocation("/two")}},
		{Id: "single", Name: "Single", Keys: []string{"local:machine:/local"}, Locations: []*pb.ProjectLocation{oldLocation("/local")}},
		{Id: "no-smith", Name: "No Smith", Keys: []string{"forge.example.com/other/app"}, Locations: []*pb.ProjectLocation{oldLocation("/first"), oldLocation("/last")}},
	}
	var changes []Change
	for _, p := range projects {
		changes = append(changes, Change{kindProject, p.Id, p})
	}
	for _, r := range []struct {
		id, cwd, project string
		role             pb.SessionRole
		at               int64
	}{
		{"smith1", "/one/src", "old", pb.SessionRole_SESSION_ROLE_KEEPER, 2},
		{"smith2", "/two/src", "old", pb.SessionRole_SESSION_ROLE_KEEPER, 4},
		{"leader", "/two", "old", pb.SessionRole_SESSION_ROLE_LEADER, 3},
		{"writer", "/one/src", "old", 0, 0},
		{"orphan", "/else", "old", 0, 0},
		{"fire", "/one", "", fireKeeperRole, 0},
	} {
		ref := &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: r.id}
		sum := &pb.SessionSummary{Ref: ref, Cwd: r.cwd, ProjectId: r.project, Role: r.role, UpdatedAtMs: r.at}
		changes = append(changes, Change{kindSession, sessionKey(ref), sum})
	}
	for _, task := range []*pb.Task{
		{Id: "task", ProjectId: "old", Dir: "/one/task", LeaderSessionId: "machine/native/leader"},
		{Id: "fallback", ProjectId: "old", LeaderSessionId: "machine/native/smith1"},
	} {
		changes = append(changes, Change{kindTask, task.Id, task})
	}
	if _, err = s.Put(changes); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i, r := range []struct {
		id, ref string
		source  pb.LedgerSource
	}{
		{"session", "machine/native/writer", pb.LedgerSource_LEDGER_SOURCE_SESSION},
		{"task-entry", "task", pb.LedgerSource_LEDGER_SOURCE_TASK},
		{"unresolved", "machine/native/gone", pb.LedgerSource_LEDGER_SOURCE_SESSION},
		{"unresolved-task", "gone", pb.LedgerSource_LEDGER_SOURCE_TASK},
		{"user", "user", pb.LedgerSource_LEDGER_SOURCE_USER},
		{"git", "commit", pb.LedgerSource_LEDGER_SOURCE_GIT},
		{"plugin", "plugin", pb.LedgerSource_LEDGER_SOURCE_PLUGIN},
	} {
		if _, err := insertLedgerEntry(tx, &pb.LedgerEntry{Id: r.id, ProjectId: "old", Source: r.source, Ref: r.ref, Text: r.id, AtMs: int64(i)}, r.id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec("INSERT INTO ledger_notes VALUES ('note','old',1,'title','note',1,1,1,0)"); err != nil {
		t.Fatal(err)
	}
	handoff, err := proto.Marshal(&pb.Handoff{Id: "draft", ProjectId: "old", State: pb.HandoffState_HANDOFF_STATE_DRAFT})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO ledger_handoffs VALUES ('draft','machine/native/fire','old',?,?)", pb.HandoffState_HANDOFF_STATE_DRAFT, handoff); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return s, file, projects
}

func projectSQLValue(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestProjectSplitMigration(t *testing.T) {
	s, file, originals := legacyProjectStore(t)
	beforeRev, err := s.Rev()
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ledger.projects) != 5 {
		t.Fatalf("got %d projects, want 5 locations", len(h.ledger.projects))
	}
	check := func(ok bool, msg string) {
		t.Helper()
		if !ok {
			t.Fatal(msg)
		}
	}
	updates, err := s.Since(beforeRev)
	if err != nil {
		t.Fatal(err)
	}
	published := map[string]bool{}
	for _, object := range updates {
		if object.Kind == kindProject {
			project := new(pb.Project)
			if err := proto.Unmarshal(object.Data, project); err != nil {
				t.Fatal(err)
			}
			check(!object.Deleted && object.Rev == beforeRev+1 && project.Rev == object.Rev, "project not published at migration revision")
			published[object.Key] = true
		}
	}
	check(len(published) == 5, "reconnecting client misses migrated folders")
	old := h.ledger.projects["old"]
	check(old.Name == "Renamed" && old.Pinned && old.Locations[0].Dir == "/two" && len(old.Locations) == 1, "most recent Smith did not keep original")
	check(slices.Equal(old.Keys, []string{"dir:machine:native:/two"}) && old.Remote == originals[0].Keys[0], "wrong migrated keys/remote")
	check(h.ledger.projects["no-smith"].Locations[0].Dir == "/first" && h.ledger.projects["single"].Remote == "", "wrong fallback or local remote")
	child := h.sessions["machine/native/writer"].sum.ProjectId
	check(child != "" && child != "old" && h.ledger.projects[child].Name == "one" && h.ledger.projects[child].Pinned, "session split")
	check(h.sessions["machine/native/orphan"].sum.ProjectId == "" && h.sessions["machine/native/fire"].sum.ProjectId == "", "unmatched or Fire Keeper attached")
	check(h.ledger.tasks["task"].ProjectId == child && h.ledger.tasks["fallback"].ProjectId == child, "task placement")
	for _, id := range []string{"session", "task-entry", "unresolved", "unresolved-task", "user", "git", "plugin"} {
		want := "old"
		if id == "session" || id == "task-entry" {
			want = child
		}
		check(projectSQLValue(t, s, "SELECT project_id FROM ledger_entries WHERE id=?", id) == want, "entry "+id)
	}
	page, err := s.ledgerPage(&pb.LedgerPage{ProjectId: "old", SinceId: "session", Limit: 10})
	if err != nil || len(page.GetEntries()) != 5 {
		t.Fatalf("Smith's pre-split cursor lost its position: %v, %v", page, err)
	}
	check(projectSQLValue(t, s, "SELECT project_id FROM ledger_notes WHERE id='note'") == "old", "note moved")
	check(projectSQLValue(t, s, "SELECT project_id FROM ledger_handoffs WHERE id='draft'") == "old", "handoff moved")
	check(projectSQLValue(t, s, "SELECT count(*) FROM project_splits WHERE original_id='old'") == "2", "missing original/split records")
	check(projectSQLValue(t, s, "SELECT count(*) FROM project_split_moves WHERE original_id='old' AND project_id=?", child) == "6", "missing split moves")
	backups, err := filepath.Glob(file + ".before-project-split-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups %v, %v", backups, err)
	}
	backup, err := sql.Open("sqlite", "file:"+backups[0]+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	var n int
	if err := backup.QueryRow("SELECT count(*) FROM projects").Scan(&n); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	var before []byte
	if err := backup.QueryRow("SELECT data FROM projects WHERE id='old'").Scan(&before); err != nil {
		t.Fatal(err)
	}
	prior := new(pb.Project)
	if err := proto.Unmarshal(before, prior); err != nil || !proto.Equal(prior, originals[0]) {
		t.Fatal("backup changed", prior, err)
	}
	rev, err := s.Rev()
	if err != nil {
		t.Fatal(err)
	}
	again, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(again.ledger.projects[child] != nil, "migration ran twice")
	if after, _ := s.Rev(); after != rev {
		t.Fatal("unchanged startup advanced revision", rev, after)
	}
	if files, _ := filepath.Glob(file + ".before-project-split-*"); len(files) != 1 {
		t.Fatal("repeat backup", files)
	}
}

func TestProjectSplitRollsBackOnFailure(t *testing.T) {
	s, file, old := legacyProjectStore(t)
	before := projectSQLValue(t, s, "SELECT value FROM meta WHERE key='rev'")
	_, err := s.db.Exec("CREATE TRIGGER fail_split BEFORE UPDATE OF project_id ON ledger_entries BEGIN SELECT RAISE(ABORT,'injected split failure'); END")
	if err != nil {
		t.Fatal(err)
	}
	// A pending, unrelated schema upgrade must also roll back on the
	// production serve path. Only this test's synthetic old DB is changed.
	if _, err := s.db.Exec("DROP TABLE plugin_audit"); err != nil {
		t.Fatal(err)
	}
	if started, err := OpenServerStore(file); err == nil {
		started.Close()
		t.Fatal("hub started after injected migration failure")
	}
	if got := projectSQLValue(t, s, "SELECT count(*) FROM sqlite_schema WHERE name='plugin_audit'"); got != "0" {
		t.Fatal("partial schema upgrade")
	}
	if got := projectSQLValue(t, s, "SELECT value FROM meta WHERE key='rev'"); got != before {
		t.Fatal("revision changed", got)
	}
	if got := projectSQLValue(t, s, "SELECT count(*) FROM projects"); got != "3" {
		t.Fatal("partial projects", got)
	}
	if got := projectSQLValue(t, s, "SELECT count(*) FROM ledger_entries WHERE project_id='old'"); got != "7" {
		t.Fatal("partial entries", got)
	}
	if got := projectSQLValue(t, s, "SELECT count(*) FROM sqlite_master WHERE name IN ('project_splits','project_split_moves')"); got != "0" {
		t.Fatal("partial migration tables")
	}
	if got := projectSQLValue(t, s, "SELECT count(*) FROM meta WHERE key='hub_id'"); got != "0" {
		t.Fatal("initialized hub despite failure")
	}
	var data []byte
	if err := s.db.QueryRow("SELECT data FROM projects WHERE id='old'").Scan(&data); err != nil {
		t.Fatal(err)
	}
	p := new(pb.Project)
	if err := proto.Unmarshal(data, p); err != nil || !proto.Equal(p, old[0]) {
		t.Fatal("project changed", p, err)
	}
	if files, _ := filepath.Glob(file + ".before-project-split-*"); len(files) != 1 {
		t.Fatal("missing backup", files)
	}
}

func TestProjectSplitConflictingLocations(t *testing.T) {
	s := openTestStore(t)
	for _, id := range []string{"first", "second"} {
		p := &pb.Project{Id: id, Keys: []string{"forge.example.com/team/" + id}, Locations: []*pb.ProjectLocation{oldLocation("/same")}}
		if _, err := s.Put([]Change{{kindProject, id, p}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := New(s, nil); err == nil {
		t.Fatal("started with two original owners of the same folder")
	}
	if projectSQLValue(t, s, "SELECT count(*) FROM project_keys WHERE project_id IN ('first','second')") != "2" ||
		projectSQLValue(t, s, "SELECT count(*) FROM meta WHERE key=?", splitMarker) != "0" {
		t.Fatal("changed conflicting projects")
	}
}
