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
	check := func(ok bool, msg string) {
		t.Helper()
		if !ok {
			t.Fatal(msg)
		}
	}
	h.mu.Lock()
	e, err := h.addLedgerLocked("old", "after migration", nil)
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	task := &pb.Task{Id: "later-task", ProjectId: "old", LeaderSessionId: "machine/native/later"}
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
	check(len(h.ledger.projects) == len(originals), "wrong restored project set")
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
	s, _, originals := legacyProjectStore(t)
	h, err := New(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := h.addLedgerLocked("old", "created after migration", nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := h.saveLedgerNoteLocked("old", &pb.LedgerNote{Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Title: "split note"}, "owner", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mergeProjectsLocked(&pb.MergeProjects{SourceId: "old", TargetId: "single"}); err != nil {
		t.Fatal(err)
	}
	for _, card := range h.sessions["machine/native/fire"].sum.Handoffs {
		if card.ProjectId != "single" {
			t.Fatal("merge left the handoff card behind", card)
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
	if err != nil || len(h.ledger.projects) != len(originals) || h.ledger.tasks["task"].ProjectId != "old" || h.sessions["machine/native/smith2"].sum.ProjectId != "old" {
		t.Fatal("did not restore merged owners", err)
	}
	cards := h.sessions["machine/native/fire"].sum.Handoffs
	if len(cards) != 2 || cards[0].ProjectId != "old" || cards[1].ProjectId != "old" {
		t.Fatal("did not restore handoff cards after merge", cards)
	}
}
