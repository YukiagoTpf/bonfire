package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestLedgerCommandArguments(t *testing.T) {
	build := func(command string, args ...string) *pb.AgentLedgerRequest {
		t.Helper()
		r, _, err := buildLedger(command, args)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	page := build("project", "log", "repo", "-n", "10", "-since", "old").GetPage()
	if page.ProjectId != "repo" || page.Limit != 10 || page.SinceId != "old" {
		t.Fatal(page)
	}
	if notes := build("project", "notes", "repo").GetNotes(); notes.ProjectId != "repo" {
		t.Fatal(notes)
	}
	if add := build("project", "add", "record", "this").GetAdd(); add.Text != "record this" {
		t.Fatal(add)
	}
	added := build("project", "note", "add", "open", "Question", "Who owns this?").GetSave().GetNote()
	if added.GetId() != "" || added.GetTitle() != "Question" || added.GetKind() != pb.LedgerNoteKind_LEDGER_NOTE_KIND_OPEN {
		t.Fatal(added)
	}
	edited := build("project", "note", "edit", "note", "2", "decision", "Outcome", "Use SQL").GetSave().GetNote()
	if edited.GetId() != "note" || edited.GetRev() != 2 || edited.GetBody() != "Use SQL" {
		t.Fatal(edited)
	}
	if state := build("task", "state", "review").GetTask().GetState(); state != pb.TaskState_TASK_STATE_REVIEW {
		t.Fatal(state)
	}
	if criterion := build("task", "criteria", "add", "tests", "pass").GetTask().GetCriterion(); criterion != "tests pass" {
		t.Fatal(criterion)
	}
	if met := build("task", "criteria", "met", "2").GetTask().GetMet(); met != 2 {
		t.Fatal(met)
	}
	if d := build("handoff", "repo", "an", "idea").GetDraft(); d.Project != "repo" || d.Text != "an idea" {
		t.Fatal(d)
	}
	t.Setenv("BONFIRE_HOME", t.TempDir())
	file := filepath.Join(t.TempDir(), "test.txt")
	if err := os.WriteFile(file, []byte("passed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e := build("task", "evidence", file, "tests passed").GetTask().GetEvidence(); e.GetBlob().GetBlobId() == "" || e.GetNote() != "tests passed" {
		t.Fatal(e)
	}
}

func TestLedgerCommandRejectsMissingTokenAndBadArguments(t *testing.T) {
	t.Setenv("BONFIRE_SESSION_TOKEN", "")
	if err := ledgerCmd("project", []string{"log"}); err == nil || !strings.Contains(err.Error(), "session token") {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"project", "log", "-n", "101"},
		{"project", "note", "edit", "id", "0", "open", "title", "body"},
		{"task", "state", "unknown"},
		{"task", "criteria", "met", "-1"},
		{"handoff", "repo"},
	} {
		if _, _, err := buildLedger(args[0], args[1:]); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
