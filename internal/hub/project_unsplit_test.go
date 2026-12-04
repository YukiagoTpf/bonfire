package hub

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestProjectUnsplitRestoresHistoryAndLaterWork(t *testing.T) {
	s, _, originals := legacyProjectStore(t)
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	child := h.sessions["machine/native/writer"].sum.ProjectId
	check := func(ok bool, msg string) {
		t.Helper()
		if !ok {
			t.Fatal(msg)
		}
	}
	h.mu.Lock()
	e, err := h.addLedgerLocked(child, "after migration", nil)
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	task := &pb.Task{Id: "later-task", ProjectId: child, LeaderSessionId: "machine/native/later"}
	if _, err := s.Put([]Change{{kindTask, task.Id, task}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal(err)
	}
	h, err = New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(len(h.ledger.projects) == 3, "wrong restored project set")
	for _, want := range originals {
		p := proto.CloneOf(h.ledger.projects[want.Id])
		p.Rev = want.Rev
		check(proto.Equal(p, want), "did not restore original keys and locations for "+want.Id)
	}
	check(h.sessions["machine/native/writer"].sum.ProjectId == "old" && h.sessions["machine/native/orphan"].sum.ProjectId == "old", "original session owners not restored")
	check(h.ledger.tasks["task"].ProjectId == "old" && h.ledger.tasks["later-task"].ProjectId == "old", "lost or misplaced task")
	check(projectSQLValue(t, s, "SELECT count(*) FROM ledger_entries WHERE project_id='old'") == "8", "lost or misplaced entries")
	check(projectSQLValue(t, s, "SELECT project_id FROM ledger_entries WHERE id=?", e.Id) == "old", "new entry not merged")
	check(projectSQLValue(t, s, "SELECT count(*) FROM project_keys WHERE project_id='old'") == "2", "original keys not indexed")
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal("unsplit retry", err)
	}
}

func TestProjectSplitWindowsLocationAliases(t *testing.T) {
	s := openTestStore(t)
	p := &pb.Project{Id: "win", Keys: []string{"example.com/group/repo"}, Locations: []*pb.ProjectLocation{oldLocation("C:\\Work\\PROJECT"), oldLocation("c:/work/project")}}
	if _, err := s.Put([]Change{{kindProject, p.Id, p}}); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ledger.projects) != 1 || len(h.ledger.projects["win"].Locations) != 1 {
		t.Fatal("split aliases for the same physical folder")
	}
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal(err)
	}
	h, err = New(s, nil)
	if err != nil || len(h.ledger.projects["win"].Locations) != 2 {
		t.Fatal("lost original spellings", err)
	}
}

func TestProjectUnsplitAfterClientMerge(t *testing.T) {
	s, _, _ := legacyProjectStore(t)
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	child := h.sessions["machine/native/writer"].sum.ProjectId
	if child == "" || child == "old" {
		t.Fatal("missing split folder")
	}
	e, err := h.addLedgerLocked(child, "created after split", nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := h.saveLedgerNoteLocked(child, &pb.LedgerNote{Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "split note"}, "owner", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{child, "old"} {
		if _, err := h.mergeProjectsLocked(&pb.MergeProjects{SourceId: id, TargetId: "single"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UnsplitProjects(); err != nil {
		t.Fatal(err)
	}
	if p := projectSQLValue(t, s, "SELECT project_id FROM ledger_entries WHERE id=?", e.Id); p != "old" {
		t.Fatal(p)
	}
	if p := projectSQLValue(t, s, "SELECT project_id FROM ledger_notes WHERE id=?", n.Id); p != "old" {
		t.Fatal(p)
	}
	if p := projectSQLValue(t, s, "SELECT project_id FROM ledger_handoffs WHERE id='draft'"); p != "old" {
		t.Fatal(p)
	}
	h, err = New(s, nil)
	if err != nil || len(h.ledger.projects) != 3 || h.ledger.tasks["task"].ProjectId != "old" || h.sessions["machine/native/smith2"].sum.ProjectId != "old" {
		t.Fatal("did not restore merged owners", err)
	}
}
