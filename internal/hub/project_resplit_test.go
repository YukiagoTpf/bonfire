package hub

import (
	"database/sql"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	resplitRoot = "/home/me/proj"
	worktreeDir = resplitRoot + "/.claude/worktrees/x"
)

// Model the persisted v1 journal independently of the current migration.
// The child holds both journaled work and rows written after the split.
func splitV1Store(t *testing.T) *Store {
	t.Helper()
	s := openTestStore(t)
	legacy := &pb.Project{Id: "old", Name: "Original", Keys: []string{"forge.example.com/team/proj"},
		Locations: []*pb.ProjectLocation{oldLocation(resplitRoot), oldLocation(worktreeDir)}}
	snapshot, err := proto.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var changes []Change
	for _, p := range []*pb.Project{
		{Id: "old", Name: "Renamed since v1", Remote: legacy.Keys[0], Locations: legacy.Locations[:1]},
		{Id: "child", Name: "x", Pinned: true, Remote: legacy.Keys[0], Locations: legacy.Locations[1:]},
		{Id: "added", Name: "Added by owner", Remote: "forge.example.com/team/pkg", Locations: []*pb.ProjectLocation{oldLocation(resplitRoot + "/pkg")}},
	} {
		p.Keys = []string{locationKey(p.Locations[0])}
		changes = append(changes, Change{kindProject, p.Id, p})
	}
	draft := &pb.Handoff{Id: "after-handoff", ProjectId: "child", State: pb.HandoffState_HANDOFF_STATE_DRAFT, Text: "post-v1 draft"}
	for _, row := range []struct {
		id, owner, dir string
		role           pb.SessionRole
	}{
		{"smith", "old", resplitRoot, pb.SessionRole_SESSION_ROLE_KEEPER},
		{"before", "child", worktreeDir, 0},
		{"after", "child", worktreeDir + "/src", 0},
		{"outside", "child", "/home/me/elsewhere", 0},
		{"manual", "added", resplitRoot + "/pkg/src", 0},
		{"fire", "", resplitRoot, fireKeeperRole},
	} {
		sum := &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: row.id},
			ProjectId: row.owner, Cwd: row.dir, Role: row.role}
		if row.id == "fire" {
			sum.Handoffs = []*pb.Handoff{draft}
		}
		changes = append(changes, Change{kindSession, sessionKey(sum.Ref), sum})
	}
	for _, id := range []string{"before", "after"} {
		task := &pb.Task{Id: id + "-task", ProjectId: "child", LeaderSessionId: "machine/native/" + id, Dir: worktreeDir}
		changes = append(changes, Change{kindTask, task.Id, task})
	}
	if _, err := s.Put(changes); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(splitSchema); err != nil {
		t.Fatal(err)
	}
	if err := insertProjectSplit(tx, "old", "old", legacy.Locations[0], 1, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := insertProjectSplit(tx, "child", "old", legacy.Locations[1], 1, nil); err != nil {
		t.Fatal(err)
	}
	for kind, id := range map[string]string{kindSession: "machine/native/before", kindTask: "before-task", "entry": "before-entry"} {
		if err := recordProjectMove(tx, kind, id, "old", "child"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO ledger_entries(id,project_id,at_ms,source,text,ref) VALUES
		('before-entry','child',1,1,'before','machine/native/before'),('after-entry','child',2,1,'after','machine/native/after'),
		('added-entry','added',3,1,'manual','machine/native/manual');
		INSERT INTO ledger_notes VALUES ('after-note','child',1,'title','body',0,1,1,0)`); err != nil {
		t.Fatal(err)
	}
	blob, err := proto.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO ledger_handoffs VALUES (?,?,?,?,?)", draft.Id, "machine/native/fire", draft.ProjectId, draft.State, blob); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO meta(key,value) VALUES(?, 'split')", splitMarker); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return s
}

func checkProjectOwner(t *testing.T, s *Store, table, id, want string) {
	t.Helper()
	if got := projectSQLValue(t, s, "SELECT project_id FROM "+table+" WHERE id=?", id); got != want {
		t.Fatalf("%s %s belongs to %q, want %q", table, id, got, want)
	}
}

func TestProjectResplitFromV1(t *testing.T) {
	for _, state := range []string{"split", "unsplit"} {
		t.Run(state, func(t *testing.T) {
			s := splitV1Store(t)
			if state == "unsplit" {
				if err := s.UnsplitProjects(); err != nil {
					t.Fatal(err)
				}
				if got, err := s.Meta(splitMarker); err != nil || got != state {
					t.Fatal("v1 undo marker", got, err)
				}
				if got := projectSQLValue(t, s, "SELECT count(*) FROM projects WHERE id='child'"); got != "0" {
					t.Fatal("v1 undo kept child")
				}
				checkProjectOwner(t, s, "ledger_entries", "after-entry", "old")
			}
			before, err := s.Rev()
			if err != nil {
				t.Fatal(err)
			}
			addedRev := projectSQLValue(t, s, "SELECT rev FROM projects WHERE id='added'")
			srv, err := OpenServerStore(s.path)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			if got, err := s.Meta(splitMarker); err != nil || got != "split2" {
				t.Fatalf("startup from %s: marker %q, %v", state, got, err)
			}
			if got, err := s.Rev(); err != nil || got != before+1 {
				t.Fatal("expected one migration revision", before, got, err)
			}
			h, err := New(srv, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(h.ledger.projects) != 2 || h.ledger.projects["old"].GetName() != "Renamed since v1" || !h.ledger.projects["old"].Pinned || h.ledger.projects["old"].Locations[0].Dir != resplitRoot {
				t.Fatalf("lost original or later metadata: %v", h.ledger.projects)
			}
			if projectSQLValue(t, s, "SELECT rev FROM projects WHERE id='added'") != addedRev || h.sessions["machine/native/manual"].sum.ProjectId != "added" {
				t.Fatal("user-added project changed")
			}
			for _, id := range []string{"before", "after", "smith"} {
				if got := h.sessions["machine/native/"+id].sum.ProjectId; got != "old" {
					t.Fatalf("session %s belongs to %q", id, got)
				}
			}
			if got := h.sessions["machine/native/outside"].sum.ProjectId; got != "" {
				t.Fatal("post-v1 session outside every retained root still assigned", got)
			}
			if fire := h.sessions["machine/native/fire"].sum; fire.ProjectId != "" || fire.Handoffs[0].ProjectId != "old" {
				t.Fatal("wrong Fire Keeper or handoff", fire)
			}
			for table, id := range map[string]string{"ledger_entries": "after-entry", "tasks": "after-task", "ledger_notes": "after-note", "ledger_handoffs": "after-handoff"} {
				checkProjectOwner(t, s, table, id, "old")
			}
			checkProjectOwner(t, s, "ledger_entries", "added-entry", "added")
			checkProjectOwner(t, s, "ledger_entries", "before-entry", "old")
			checkProjectOwner(t, s, "tasks", "before-task", "old")
			if state == "split" && projectSQLValue(t, s, "SELECT deleted FROM objects WHERE kind='project' AND key='child' AND rev=?", before+1) != "1" {
				t.Fatal("missing child tombstone at the migration revision")
			}
			if got := projectSQLValue(t, s, "SELECT count(*) FROM project_splits WHERE project_id IN ('added','child')"); got != "0" {
				t.Fatal("v2 journal contains an added or discarded project")
			}
			files, err := filepath.Glob(s.path + ".before-project-resplit-*")
			if err != nil || len(files) != 1 {
				t.Fatal("expected one upgrade backup", files, err)
			}
			db, err := sql.Open("sqlite", "file:"+files[0]+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if got := projectSQLValue(t, &Store{db: db}, "SELECT value FROM meta WHERE key=?", splitMarker); got != state {
				t.Fatal("backup did not preserve the prior migration", got)
			}
			entry, err := h.addLedgerLocked("old", "after v2", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.UnsplitProjects(); err != nil {
				t.Fatal(err)
			}
			restored, err := New(s, nil)
			if err != nil {
				t.Fatal(err)
			}
			old := restored.ledger.projects["old"]
			if len(restored.ledger.projects) != 2 || len(old.GetLocations()) != 2 || old.Locations[1].Dir != worktreeDir || old.Keys[0] != "forge.example.com/team/proj" {
				t.Fatal("v2 undo did not restore original and user-added projects", restored.ledger.projects)
			}
			checkProjectOwner(t, s, "ledger_entries", entry.Id, "old")
			checkProjectOwner(t, s, "ledger_entries", "after-entry", "old")
			if got, err := s.Meta(splitMarker); err != nil || got != "unsplit2" {
				t.Fatal("wrong v2 undo marker", got, err)
			}
		})
	}
}

func TestProjectResplitKeepsReaddedFolder(t *testing.T) {
	s := splitV1Store(t)
	// An old client merged the original folder into "added". AddProject
	// subsequently gave the same folder a new ID and attached its sessions.
	loc := oldLocation(resplitRoot)
	added := &pb.Project{Id: "readded", Name: "Chosen by owner", Keys: []string{locationKey(loc)},
		Locations: []*pb.ProjectLocation{loc}, CreatedAtMs: 21, Remote: "forge.example.com/new/proj"}
	smith := &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: "smith"},
		Cwd: resplitRoot, ProjectId: added.Id, Role: pb.SessionRole_SESSION_ROLE_KEEPER}
	newSession := &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: "added-later"},
		Cwd: resplitRoot + "/src", ProjectId: added.Id}
	_, err := s.Put([]Change{
		{Kind: kindProject, Key: "old"}, {kindProject, added.Id, added},
		{kindSession, sessionKey(smith.Ref), smith}, {kindSession, sessionKey(newSession.Ref), newSession},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO project_split_moves VALUES ('session','machine/native/smith','old','added');
		INSERT INTO ledger_entries(id,project_id,at_ms,source,text,ref) VALUES ('manual-entry','readded',4,1,'manual','')`); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ledger.projects) != 2 || !proto.Equal(h.ledger.projects[added.Id], added) || h.ledger.projects["added"] == nil {
		t.Fatalf("explicit folder did not win with its own identity: %v", h.ledger.projects)
	}
	for _, id := range []string{"smith", "before", "after", "added-later"} {
		if got := h.sessions["machine/native/"+id].sum.ProjectId; got != added.Id {
			t.Fatal(id, got)
		}
	}
	for _, id := range []string{"old", "child"} {
		if got := projectSQLValue(t, s, "SELECT deleted FROM objects WHERE kind='project' AND key=?", id); got != "1" {
			t.Fatal("missing tombstone", id)
		}
	}
	for table, id := range map[string]string{"tasks": "after-task", "ledger_entries": "after-entry", "ledger_notes": "after-note", "ledger_handoffs": "after-handoff"} {
		checkProjectOwner(t, s, table, id, added.Id)
	}
	if got := h.sessions["machine/native/fire"].sum.Handoffs[0].ProjectId; got != added.Id {
		t.Fatal("handoff card did not follow folded original", got)
	}
	if seq, err := s.ledgerAnchor(added.Id, "before-entry", 0); err != nil || seq != 1 {
		t.Fatal("cursor did not follow original", seq, err)
	}
	afterV2, err := h.addLedgerLocked(added.Id, "written after v2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal(err)
	}
	restored, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(restored.ledger.projects[added.Id], added) || len(restored.ledger.projects["old"].GetLocations()) != 2 {
		t.Fatal("undo lost explicit or original identity", restored.ledger.projects)
	}
	checkProjectOwner(t, s, "ledger_entries", "manual-entry", added.Id)
	checkProjectOwner(t, s, "ledger_entries", afterV2.Id, added.Id)
	checkProjectOwner(t, s, "ledger_entries", "after-entry", "old")
	if restored.sessions["machine/native/added-later"].sum.ProjectId != added.Id || restored.sessions["machine/native/fire"].sum.Handoffs[0].ProjectId != "old" {
		t.Fatal("undo lost added session or original handoff owner")
	}
}

func TestProjectResplitRollsBackV1Restore(t *testing.T) {
	s := splitV1Store(t)
	before, err := s.Rev()
	if err != nil {
		t.Fatal(err)
	}
	// Fail after the old journal has been cleared and the v2 fleet written.
	if _, err := s.db.Exec(`CREATE TRIGGER fail_resplit BEFORE UPDATE OF value ON meta
		WHEN NEW.key='project_folder_migration' AND NEW.value='split2'
		BEGIN SELECT RAISE(ABORT,'injected resplit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if started, err := OpenServerStore(s.path); err == nil {
		started.Close()
		t.Fatal("server started with a partially migrated fleet")
	}
	if got, err := s.Meta(splitMarker); err != nil || got != "split" {
		t.Fatal("v1 marker lost", got, err)
	}
	if got, err := s.Rev(); err != nil || got != before {
		t.Fatal("revision advanced on failure", got, err)
	}
	if got := projectSQLValue(t, s, "SELECT original_id FROM project_splits WHERE project_id='child'"); got != "old" {
		t.Fatal("v1 journal lost", got)
	}
	if got := projectSQLValue(t, s, "SELECT deleted FROM objects WHERE kind='project' AND key='child'"); got != "0" {
		t.Fatal("partial tombstone", got)
	}
	checkProjectOwner(t, s, "ledger_entries", "after-entry", "child")
	checkProjectOwner(t, s, "tasks", "before-task", "child")
	if _, err := s.db.Exec("DROP TRIGGER fail_resplit"); err != nil {
		t.Fatal(err)
	}
	if _, err := New(s, nil); err != nil {
		t.Fatal("retry failed", err)
	}
	checkProjectOwner(t, s, "ledger_entries", "after-entry", "old")
}

func TestProjectMigrationRejectsUnknownMarker(t *testing.T) {
	s := splitV1Store(t)
	if err := s.SetMeta(splitMarker, "future"); err != nil {
		t.Fatal(err)
	}
	if _, err := New(s, nil); err == nil {
		t.Fatal("accepted unknown migration state")
	}
	if err := s.UnsplitProjects(); err == nil {
		t.Fatal("undid unknown migration state")
	}
	if got, err := s.Meta(splitMarker); err != nil || got != "future" {
		t.Fatal("unexpected state change", got, err)
	}
}

// An owner may remove a migrated project before the operator undoes the
// migration. The undo brings the pre-split project back as an active one.
func TestProjectUnsplitAfterRemove(t *testing.T) {
	s := openTestStore(t)
	var changes []Change
	for _, p := range []*pb.Project{
		{Id: "p", Locations: []*pb.ProjectLocation{oldLocation("/a"), oldLocation("/a-wt")}},
		{Id: "q", Locations: []*pb.ProjectLocation{oldLocation("/q")}},
	} {
		p.Keys = []string{"forge.example.com/team/" + p.Id}
		changes = append(changes, Change{kindProject, p.Id, p})
	}
	ref := &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: "smith"}
	changes = append(changes, Change{kindSession, sessionKey(ref), &pb.SessionSummary{Ref: ref, ProjectId: "p", Cwd: "/a", Role: pb.SessionRole_SESSION_ROLE_KEEPER, UpdatedAtMs: 5}})
	if _, err := s.Put(changes); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.removeProjectLocked("p"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal(err)
	}
	if n := projectSQLValue(t, s, "SELECT count(*) FROM archived_projects"); n != "0" {
		t.Fatal("undo kept the archive row", n)
	}
	restored, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := restored.ledger.projects["p"]; len(p.GetLocations()) != 2 || restored.ledger.archived.projects["p"] != nil {
		t.Fatal("undo did not restore the removed pre-split project", p)
	}
}
