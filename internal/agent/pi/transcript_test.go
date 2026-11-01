package pi

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"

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

// An image Pi's read tool looked at: the tool's result carries it.
func TestToolResultImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 5, 2))
	var buf bytes.Buffer
	png.Encode(&buf, img)
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	lines := []string{
		`{"type":"session","version":3,"id":"s1","timestamp":"2026-11-01T10:00:00Z","cwd":"/home/me/proj"}`,
		`{"type":"message","id":"a","parentId":null,"timestamp":"2026-11-01T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"What color?"}]}}`,
		`{"type":"message","id":"b","parentId":"a","timestamp":"2026-11-01T10:00:01Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"/home/me/red.png"}}],"stopReason":"toolUse"}}`,
		`{"type":"message","id":"c","parentId":"b","timestamp":"2026-11-01T10:00:01Z","message":{"role":"toolResult","toolCallId":"c1","toolName":"read","content":[{"type":"text","text":"Read image file [image/png]"},{"type":"image","data":"` + data + `","mimeType":"image/png"}],"isError":false}}`,
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var im *pb.Image
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_IMAGE {
			if it.ToolUseId != "c1" {
				t.Fatalf("image of tool %q", it.ToolUseId)
			}
			im = it.GetImage()
		}
	}
	if im.GetWidth() != 5 || im.GetHeight() != 2 || im.GetBlobId() != agent.BlobID(buf.Bytes()) {
		t.Fatalf("image %v", im)
	}
	if blob, ok := b.Blobs[im.GetBlobId()]; !ok || !bytes.Equal(blob.Data, buf.Bytes()) || blob.Mime != "image/png" {
		t.Fatalf("blobs %v", b.Blobs)
	}
}
