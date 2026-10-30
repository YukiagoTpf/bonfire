package pi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// testdata/session.jsonl: three turns recorded from Pi 1.4 with DeepSeek
// (a command blocked by a permission extension, a normal command, an
// interrupt), paths replaced and large fields dropped.
func readAll(t *testing.T, tr *Transcript) []*pb.Item {
	t.Helper()
	var out []*pb.Item
	for i := 0; i < 20; i++ {
		b, err := tr.Read(1 << 30)
		if err != nil {
			t.Fatal(err)
		}
		if b.Reset {
			out = nil
		}
		out = append(out, b.Items...)
		if len(b.Items) == 0 {
			return out
		}
	}
	return out
}

func TestTranscriptFixture(t *testing.T) {
	tr := OpenTranscript("testdata/session.jsonl", "", "")
	b, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if b.Title != "Run this exact bash command and nothing else: sudo -n true" {
		t.Fatalf("title %q", b.Title)
	}
	var starts, ends, interrupted, failed int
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
		if it.IsError {
			failed++
		}
	}
	if len(b.Items) != 15 || starts != 3 || ends != 3 || interrupted != 1 || failed != 2 {
		t.Fatalf("%d items, starts %d ends %d interrupted %d failed %d", len(b.Items), starts, ends, interrupted, failed)
	}
	if in := b.Items[2].ToolInput; in != `{"command":"sudo -n true","timeout":30}` {
		t.Fatalf("tool input %q", in)
	}
	full, err := ReadItemAt("testdata/session.jsonl", b.Items[4].Source)
	if err != nil || !strings.HasPrefix(full.Text, "The command `sudo -n true` was blocked") {
		t.Fatalf("read again: %v %v", full, err)
	}
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(line + "\n")
	f.Close()
}

func copyFixture(t *testing.T) string {
	t.Helper()
	data, _ := os.ReadFile("testdata/session.jsonl")
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, data, 0o644)
	return path
}

const (
	userOnMain   = `{"type":"message","id":"aa000001","parentId":"024c746b","timestamp":"2026-10-30T16:47:00Z","message":{"role":"user","content":"main branch","timestamp":1}}`
	userOnBranch = `{"type":"message","id":"bb000001","parentId":"3942f06e","timestamp":"2026-10-30T16:48:00Z","message":{"role":"user","content":"try again from turn two","timestamp":2}}`
)

func TestTranscriptFollowsTheBranch(t *testing.T) {
	path := copyFixture(t)
	tr := OpenTranscript(path, "", "")
	if n := len(readAll(t, tr)); n != 15 {
		t.Fatalf("%d items", n)
	}
	// Continuing the branch: only the new entry.
	appendLine(t, path, userOnMain)
	b, _ := tr.Read(1 << 30)
	if b.Reset || len(b.Items) != 1 || b.Items[0].Text != "main branch" {
		t.Fatalf("continuation: reset=%v %v", b.Reset, b.Items)
	}
	// Branching from the end of turn two drops turn three and the entry
	// above from the view.
	appendLine(t, path, userOnBranch)
	b, _ = tr.Read(1 << 30)
	if !b.Reset {
		t.Fatal("a new branch must start over")
	}
	var texts []string
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
			texts = append(texts, it.Text)
		}
	}
	if len(texts) != 3 || texts[2] != "try again from turn two" {
		t.Fatalf("prompts on the new branch: %q", texts)
	}
}

func TestTranscriptResume(t *testing.T) {
	path := copyFixture(t)
	tr := OpenTranscript(path, "", "")
	readAll(t, tr)
	hist, cursor := tr.History(), tr.Cursor()

	// Resumed after a restart: nothing new.
	if b, _ := OpenTranscript(path, hist, cursor).Read(1 << 30); b.Reset || len(b.Items) != 0 {
		t.Fatalf("resume: reset=%v items=%d", b.Reset, len(b.Items))
	}
	// The user switched branches while the daemon was away.
	appendLine(t, path, userOnBranch)
	b, _ := OpenTranscript(path, hist, cursor).Read(1 << 30)
	if !b.Reset || len(b.Items) == 0 {
		t.Fatalf("branch while away: reset=%v items=%d", b.Reset, len(b.Items))
	}
}
