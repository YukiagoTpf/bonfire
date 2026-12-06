package hub

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestProjectFoldSharedLocation(t *testing.T) {
	for _, tc := range []struct {
		name, previousKey      string
		withSmith, extraFolder bool
	}{
		{"changed remote", "forge.example.com/previous/app", true, false},
		{"local then origin", "local:machine:C:/Work/App", false, false},
		{"loser also recorded another folder", "forge.example.com/previous/app", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestStore(t)
			const previous = "previous"
			const winner = "winner"
			old := &pb.Project{Id: previous, Name: "Before", Pinned: true, CreatedAtMs: 1, Keys: []string{tc.previousKey}, Locations: []*pb.ProjectLocation{oldLocation(`C:\Work\App`)}}
			current := &pb.Project{Id: winner, Name: "Current", CreatedAtMs: 2, Keys: []string{"forge.example.com/current/app"}, Locations: []*pb.ProjectLocation{oldLocation("c:/WORK/app")}}
			other := &pb.Project{Id: "other", Keys: []string{"forge.example.com/other"}, Locations: []*pb.ProjectLocation{oldLocation("C:/other")}}
			if tc.extraFolder {
				old.Locations = append(old.Locations, oldLocation("C:/else"))
			}
			draft := &pb.Handoff{Id: "draft", ProjectId: previous, State: pb.HandoffState_HANDOFF_STATE_DRAFT, Text: "keep this draft"}
			session := func(id, owner, dir string, role pb.SessionRole, at int64) *pb.SessionSummary {
				return &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: id}, ProjectId: owner, Cwd: dir, Role: role, UpdatedAtMs: at}
			}
			sessions := []*pb.SessionSummary{
				session("writer", previous, "C:/work/app/sub", 0, 20),
				session("current", winner, "C:/work/app", 0, 40),
				session("other", "other", "C:/other", 0, 500),
				session("fire", "", "C:/work/app", fireKeeperRole, 800),
			}
			sessions[3].Handoffs = []*pb.Handoff{proto.CloneOf(draft)}
			sessions = append(sessions, session("missing-dir", previous, "C:/unregistered", 0, 18))
			if tc.withSmith {
				sessions[0].UpdatedAtMs = 900 // A newer non-Smith must not override Smith activity.
				sessions = append(sessions, session("old-smith", previous, "C:/work/app", pb.SessionRole_SESSION_ROLE_KEEPER, 35), session("smith", winner, "C:/work/app/sub", pb.SessionRole_SESSION_ROLE_KEEPER, 45))
			}
			task := &pb.Task{Id: "task", ProjectId: previous, Dir: "C:/work/app/sub", LeaderSessionId: "machine/native/writer"}
			orphan := &pb.Task{Id: "orphan", ProjectId: previous, LeaderSessionId: "machine/native/gone"}
			changes := []Change{{kindProject, old.Id, old}, {kindProject, current.Id, current}, {kindProject, other.Id, other}, {kindTask, task.Id, task}, {kindTask, orphan.Id, orphan}}
			for _, sum := range sessions {
				changes = append(changes, Change{kindSession, sessionKey(sum.Ref), sum})
			}
			rev, err := s.Put(changes)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := s.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			for _, row := range []struct {
				id, ref string
				source  pb.LedgerSource
			}{
				{"cross", "machine/native/other", pb.LedgerSource_LEDGER_SOURCE_SESSION},
				{"session", "machine/native/writer", pb.LedgerSource_LEDGER_SOURCE_SESSION},
				{"task", "task", pb.LedgerSource_LEDGER_SOURCE_TASK},
				{"git", "commit", pb.LedgerSource_LEDGER_SOURCE_GIT},
				{"user", "user", pb.LedgerSource_LEDGER_SOURCE_USER},
				{"unresolved", "gone", pb.LedgerSource_LEDGER_SOURCE_TASK},
			} {
				if _, err := insertLedgerEntry(tx, &pb.LedgerEntry{Id: row.id, ProjectId: previous, Source: row.source, Ref: row.ref, Text: row.id}, row.id); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := tx.Exec("INSERT INTO ledger_notes VALUES ('note',?,1,'title','note',1,1,1,0)", previous); err != nil {
				t.Fatal(err)
			}
			// Each original is under the write limit. Folding must preserve both
			// sets even when their combined note count exceeds it.
			for _, id := range []string{previous, winner} {
				if _, err := tx.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<251)
					INSERT INTO ledger_notes SELECT ? || i,?,1,'title','body',1,1,1,0 FROM n`, id, id); err != nil {
					t.Fatal(err)
				}
			}
			blob, err := proto.Marshal(draft)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec("INSERT INTO ledger_handoffs VALUES ('draft','machine/native/fire',?,?,?)", previous, draft.State, blob); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			h, err := New(s, nil)
			if err != nil {
				t.Fatal(err)
			}
			owner := func(table, id, want string) {
				t.Helper()
				checkProjectOwner(t, s, table, id, want)
			}
			if h.ledger.dirs.deepest("machine", "native", "c:/work/app/sub") != winner || h.sessions["machine/native/writer"].sum.ProjectId != winner || h.ledger.tasks["task"].ProjectId != winner {
				t.Fatal("wrong directory, session or task owner")
			}
			if currentProject := h.ledger.projects[winner]; currentProject == nil || currentProject.Name != current.Name || currentProject.Remote != current.Keys[0] || len(currentProject.Locations) != 1 {
				t.Fatalf("winner metadata: %v", currentProject)
			}
			if h.ledger.projects[previous] != nil || h.ledger.dirs.deepest("machine", "native", "C:/else") != "" {
				t.Fatal("folded project or its abandoned location still visible")
			}
			delta, err := s.Since(rev)
			if err != nil {
				t.Fatal(err)
			}
			deleted := false
			for _, o := range delta {
				if o.Kind == kindProject && o.Key == previous && o.Deleted {
					deleted = true
				}
			}
			if !deleted {
				t.Fatal("missing fleet tombstone")
			}
			for _, id := range []string{"cross", "session", "task", "git", "user", "unresolved"} {
				owner("ledger_entries", id, winner)
			}
			owner("tasks", "orphan", winner)
			if count := projectSQLValue(t, s, "SELECT count(*) FROM ledger_notes WHERE project_id=?", winner); count != "503" {
				t.Fatal("notes lost in fold", count)
			}
			if got := h.sessions["machine/native/missing-dir"].sum.ProjectId; got != "" {
				t.Fatal("session outside all roots still assigned", got)
			}
			if tc.withSmith {
				for _, id := range []string{"old-smith", "smith"} {
					if got := h.sessions["machine/native/"+id].sum.ProjectId; got != winner {
						t.Fatal("Smith assigned to wrong project", id, got)
					}
				}
			}
			owner("ledger_notes", "note", winner)
			owner("ledger_handoffs", "draft", winner)
			if fire := h.sessions["machine/native/fire"].sum; fire.ProjectId != "" || fire.Handoffs[0].ProjectId != winner {
				t.Fatal("incorrect fleet handoff", fire)
			}
			anchor, err := s.ledgerAnchor(winner, "cross", 0)
			if err != nil || anchor != 1 {
				t.Fatalf("pre-fold cursor lost in %s: %d %v", winner, anchor, err)
			}
			if _, err := s.ledgerAnchor("unrelated", "cross", 0); err == nil {
				t.Fatal("unrelated project accepted the cursor")
			}
			after, err := h.addLedgerLocked(winner, "after fold", nil)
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
			for _, expected := range []*pb.Project{old, current, other} {
				got := proto.CloneOf(restored.ledger.projects[expected.Id])
				if got == nil {
					t.Fatal("missing restored project", expected.Id)
				}
				got.Rev = expected.Rev
				if !proto.Equal(got, expected) {
					t.Fatalf("restored %v, want %v", got, expected)
				}
				if id := projectSQLValue(t, s, "SELECT project_id FROM project_keys WHERE repo_key=?", expected.Keys[0]); id != expected.Id {
					t.Fatal("wrong original key owner", id)
				}
			}
			for _, sum := range sessions {
				got := restored.sessions[sessionKey(sum.Ref)].sum
				if got.ProjectId != sum.ProjectId {
					t.Fatalf("session %s restored to %s, want %s", sum.Ref.SessionId, got.ProjectId, sum.ProjectId)
				}
			}
			for _, id := range []string{"cross", "session", "task", "git", "user", "unresolved"} {
				owner("ledger_entries", id, previous)
			}
			for _, id := range []string{"task", "orphan"} {
				owner("tasks", id, previous)
			}
			owner("ledger_notes", "note", previous)
			owner("ledger_handoffs", "draft", previous)
			owner("ledger_entries", after.Id, winner)
			if count := projectSQLValue(t, s, "SELECT count(*) FROM ledger_notes WHERE project_id=?", previous); count != "252" {
				t.Fatal("notes lost on undo", count)
			}
			if !proto.Equal(restored.sessions["machine/native/fire"].sum.Handoffs[0], draft) {
				t.Fatal("handoff card not restored")
			}
			if seq, err := s.ledgerAnchor(previous, "cross", 0); err != nil || seq != anchor {
				t.Fatal("cursor not restored", seq, err)
			}
			if _, err := s.ledgerAnchor(winner, "cross", 0); err == nil {
				t.Fatal("cursor still shared after undo")
			}
		})
	}
}

func TestProjectFoldOldestProject(t *testing.T) {
	s := openTestStore(t)
	for i, id := range []string{"z-oldest", "a-newer"} {
		p := &pb.Project{Id: id, CreatedAtMs: int64(i + 10), Keys: []string{"forge.example.com/team/" + id}, Locations: []*pb.ProjectLocation{oldLocation("/same")}}
		if _, err := s.Put([]Change{{kindProject, id, p}}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ledger.projects) != 1 || h.ledger.projects["z-oldest"] == nil {
		t.Fatal("oldest project did not keep the unvisited location")
	}
}

func TestProjectKeptFolderActivityTies(t *testing.T) {
	for _, tc := range []struct {
		name string
		role pb.SessionRole
		want string
	}{
		{"Smiths use session key", pb.SessionRole_SESSION_ROLE_KEEPER, "/repo/child"},
		{"sessions use location order", pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "/repo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestStore(t)
			p := &pb.Project{Id: "old", Locations: []*pb.ProjectLocation{
				oldLocation("/unvisited"), oldLocation("/repo"), oldLocation("/repo/child"),
			}}
			changes := []Change{{kindProject, p.Id, p}}
			for _, row := range []struct{ id, env, dir string }{
				{"z", "native", "/repo"}, {"a", "native", "/repo/child/src"},
				{"elsewhere", "other", "/unvisited"},
			} {
				sum := &pb.SessionSummary{Ref: &pb.SessionRef{MachineId: "machine", EnvId: row.env, SessionId: row.id},
					Cwd: row.dir, ProjectId: p.Id, Role: tc.role}
				if row.env == "other" {
					sum.UpdatedAtMs = 100
				}
				changes = append(changes, Change{kindSession, sessionKey(sum.Ref), sum})
			}
			if _, err := s.Put(changes); err != nil {
				t.Fatal(err)
			}
			h, err := New(s, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := h.ledger.projects[p.Id].Locations[0].Dir; got != tc.want {
				t.Fatalf("kept %s, want %s", got, tc.want)
			}
			if got := h.sessions["machine/other/elsewhere"].sum.ProjectId; got != "" {
				t.Fatal("session matched a root in a different environment", got)
			}
		})
	}
}

func TestProjectFoldFollowsChosenRoot(t *testing.T) {
	s := openTestStore(t)
	var changes []Change
	for _, p := range []*pb.Project{
		{Id: "folded", Locations: []*pb.ProjectLocation{oldLocation("/a"), oldLocation("/b")}},
		{Id: "a", Locations: []*pb.ProjectLocation{oldLocation("/a")}},
		{Id: "b", Locations: []*pb.ProjectLocation{oldLocation("/b"), oldLocation("/home-b")}},
	} {
		p.Keys = []string{"forge.example.com/team/" + p.Id}
		changes = append(changes, Change{kindProject, p.Id, p})
	}
	for _, row := range []struct {
		id, project, cwd string
		role             pb.SessionRole
		at               int64
	}{
		{"old-a", "folded", "/a", pb.SessionRole_SESSION_ROLE_KEEPER, 4},
		{"winner-a", "a", "/a", pb.SessionRole_SESSION_ROLE_KEEPER, 8},
		{"old-b", "folded", "/b", 0, 99},
		{"winner-b", "b", "/b", pb.SessionRole_SESSION_ROLE_KEEPER, 7},
		{"home-b", "b", "/home-b", pb.SessionRole_SESSION_ROLE_KEEPER, 9},
	} {
		ref := &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: row.id}
		sum := &pb.SessionSummary{Ref: ref, ProjectId: row.project, Cwd: row.cwd, Role: row.role, UpdatedAtMs: row.at}
		changes = append(changes, Change{kindSession, sessionKey(ref), sum})
	}
	if _, err := s.Put(changes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO ledger_entries(id,project_id,at_ms,source,text,ref) VALUES
		('history','folded',1,?,'history',''), ('at-b','folded',2,?,'at b','machine/native/old-b')`, pb.LedgerSource_LEDGER_SOURCE_USER, pb.LedgerSource_LEDGER_SOURCE_SESSION); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO ledger_notes SELECT 'original-' || i,'b',1,'title','body',1,1,1,0 FROM n`, ledgerNotesMax); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ledger.projects) != 2 || h.ledger.projects["folded"] != nil || h.sessions["machine/native/old-b"].sum.ProjectId != "" {
		t.Fatal("wrong retained projects or session ownership")
	}
	if p := projectSQLValue(t, s, "SELECT project_id FROM ledger_entries WHERE id='history'"); p != "a" {
		t.Fatal("old Smith location lost its history", p)
	}
	if p := projectSQLValue(t, s, "SELECT project_id FROM ledger_entries WHERE id='at-b'"); p != "a" {
		t.Fatal("entry at discarded location lost its original project's history", p)
	}
	beforeMerge, err := h.addLedgerLocked("b", "after fold", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mergeProjectsLocked(&pb.MergeProjects{SourceId: "b", TargetId: "a"}); err != nil {
		t.Fatal(err)
	}
	readded, err := h.addProjectLocked("machine", "native", &pb.FolderCheck{Dir: "/b"})
	if err != nil {
		t.Fatal(err)
	}
	afterMerge, err := h.addLedgerLocked(readded.Id, "after adding again", nil)
	if err != nil {
		t.Fatal(err)
	}
	newNote, err := h.saveLedgerNoteLocked(readded.Id, &pb.LedgerNote{Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "after adding again"}, "owner", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal(err)
	}
	if id := projectSQLValue(t, s, "SELECT project_id FROM ledger_notes WHERE id=?", newNote.Id); id != readded.Id {
		t.Fatal("lost later note", id)
	}
	for id, want := range map[string]string{"history": "folded", "at-b": "folded", beforeMerge.Id: "b", afterMerge.Id: readded.Id} {
		if got := projectSQLValue(t, s, "SELECT project_id FROM ledger_entries WHERE id=?", id); got != want {
			t.Fatalf("%s restored to %s, want %s", id, got, want)
		}
	}
	restored, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.ledger.projects) != 4 || restored.ledger.projects[readded.Id] == nil || len(restored.ledger.projects["folded"].GetLocations()) != 2 || restored.sessions["machine/native/old-b"].sum.ProjectId != "folded" {
		t.Fatal("did not restore overlapping legacy identities")
	}
}
