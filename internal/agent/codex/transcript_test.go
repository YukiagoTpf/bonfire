package codex

import (
	"os"
	"path/filepath"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// testdata/session.jsonl: three turns recorded from Codex (approval,
// interrupt) with paths replaced, plus one hand-written turn shaped like
// real records with the other item kinds.
func TestTranscriptFixture(t *testing.T) {
	b, err := OpenTranscript("testdata/session.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if b.Title != "Run this exact shell command and nothing else: touch /tmp/b…" {
		t.Fatalf("title %q", b.Title)
	}
	var starts, ends, interrupted, failed int
	tools := map[string]bool{}
	for _, it := range b.Items {
		if it.TurnStart {
			starts++
		}
		if it.TurnEnd {
			ends++
		}
		if it.NoticeKind == "interrupted" {
			interrupted++
		}
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
			tools[it.ToolName] = true
		}
		if it.IsError {
			failed++
		}
		if it.Source == "" || it.TsMs == 0 {
			t.Fatalf("item without source or time: %v", it)
		}
	}
	if starts != 4 || ends != 4 || interrupted != 1 || failed != 2 {
		t.Fatalf("starts %d ends %d interrupted %d failed %d", starts, ends, interrupted, failed)
	}
	for _, name := range []string{"exec", "view_image", "docs.search", "web.search"} {
		if !tools[name] {
			t.Errorf("no %s call in %v", name, tools)
		}
	}
	// The model-level copies (response_item) are not doubled. Two markers:
	// the interrupt left a command running, and it ended later.
	if len(b.Items) != 33 {
		t.Fatalf("%d items", len(b.Items))
	}
	var bg []string
	for _, it := range b.Items {
		if it.NoticeKind == "background_start" || it.NoticeKind == "task_notification" {
			bg = append(bg, it.NoticeKind+" "+it.ToolUseId+" "+it.Text)
		}
	}
	if len(bg) != 2 || bg[0] != "background_start proc-57544 sleep 30 && echo finished" ||
		bg[1] != `task_notification proc-57544 Background terminal "sleep 30 && echo finished" completed (exit code 0)` {
		t.Fatalf("background %q", bg)
	}
	last := b.Items[len(b.Items)-2]
	if last.Text != "The logo is 256x256, which matches the guidelines." {
		t.Fatalf("answer %q", last.Text)
	}
	full, err := ReadItemAt("testdata/session.jsonl", last.Source)
	if err != nil || full.Text != last.Text {
		t.Fatalf("read again: %v %v", full, err)
	}
}

func TestTranscriptIncremental(t *testing.T) {
	data, _ := os.ReadFile("testdata/session.jsonl")
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	half := len(data) / 2
	os.WriteFile(path, data[:half], 0o644)
	tr := OpenTranscript(path, "", "")
	b1, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, data, 0o644)
	// Resume from the cursor in a new reader, as after a daemon restart.
	b2, err := OpenTranscript(path, tr.History(), b1.Cursor).Read(1 << 30)
	if err != nil || b2.Reset {
		t.Fatalf("resume: %v reset=%v", err, b2.Reset)
	}
	if len(b1.Items)+len(b2.Items) != 33 {
		t.Fatalf("%d + %d items", len(b1.Items), len(b2.Items))
	}
}

func TestFileChangeDiffs(t *testing.T) {
	line := `{"timestamp":"2026-11-01T14:00:00.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"fc1","status":"completed","changes":{` +
		`"a.go":{"type":"update","unified_diff":"--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n x\n-y\n+z\n"},` +
		`"b.txt":{"type":"add","content":"one\ntwo\n"}}}}}` + "\n"
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, []byte(line), 0o644)
	b, err := OpenTranscript(path, "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	diffs := map[string]string{}
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
			diffs[it.FilePath] = it.Diff
		}
	}
	if diffs["a.go"] != "@@ -1,2 +1,2 @@\n x\n-y\n+z" || diffs["b.txt"] != "+one\n+two" {
		t.Fatalf("diffs %q", diffs)
	}
}
