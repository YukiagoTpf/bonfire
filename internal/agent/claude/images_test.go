package claude

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTranscriptImages(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	data := buf.Bytes()
	b64 := base64.StdEncoding.EncodeToString(data)
	// As Claude Code 2.1 writes a pasted image: the image after the
	// prompt, then a meta record naming the file.
	lines := fmt.Sprintf(`{"type":"user","promptSource":"typed","turnOrigin":"human","timestamp":"2026-11-01T06:13:17Z","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":%q}},{"type":"text","text":"[Image #1]这张图是什么颜色？"}]}}
{"type":"user","isMeta":true,"message":{"role":"user","content":[{"type":"text","text":"[Image: source: /home/me/.bonfire/inbox/x/red.png]"}]}}
{"type":"user","timestamp":"2026-11-01T06:13:20Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"ok"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":%q}}]}]}}
`, b64, b64)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(lines), 0o600)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	id := agent.BlobID(data)
	if len(b.Items) != 4 {
		t.Fatalf("items: %s", render(b.Items))
	}
	prompt, img, result, shot := b.Items[0], b.Items[1], b.Items[2], b.Items[3]
	if prompt.Kind != pb.ItemKind_ITEM_KIND_TEXT || prompt.Text != "这张图是什么颜色？" || !prompt.TurnStart {
		t.Fatalf("the prompt comes first, without the placeholder: %v", prompt)
	}
	if img.Kind != pb.ItemKind_ITEM_KIND_IMAGE || img.Image.BlobId != id || img.Image.Width != 4 || img.Image.Height != 3 || img.Image.Size != uint64(len(data)) {
		t.Fatalf("image: %v", img.Image)
	}
	if result.Kind != pb.ItemKind_ITEM_KIND_TOOL_RESULT || shot.ToolUseId != "t1" || shot.Image.BlobId != id {
		t.Fatalf("tool result image: %v %v", result, shot)
	}
	if got := b.Blobs[id]; len(b.Blobs) != 1 || !bytes.Equal(got.Data, data) || got.Mime != "image/png" {
		t.Fatalf("blobs: %d, %v", len(b.Blobs), got.Mime)
	}
}

func TestUnwrapPasted(t *testing.T) {
	// As Claude Code 2.1.308 wrote a multi-line message pasted after an
	// image.
	in := "[Image #1]\n\n<pasted_content id=\"d87e\">\n图是什么颜色？\n\n附件：\n- /home/me/.bonfire/inbox/x/y/notes.txt（text/plain，18 B）\n</pasted_content id=\"d87e\">\n"
	want := "[Image #1]\n\n图是什么颜色？\n\n附件：\n- /home/me/.bonfire/inbox/x/y/notes.txt（text/plain，18 B）"
	if got := unwrapPasted(in); got != want {
		t.Fatalf("got %q", got)
	}
	if got := unwrapPasted("plain"); got != "plain" {
		t.Fatalf("plain: %q", got)
	}
}

// A message sent while Claude worked waits in its queue, then is taken in
// mid-turn as a queued_command attachment, its image in the prompt's
// blocks (as Claude Code 2.1.308 writes it).
func TestQueuedMessageImages(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	data := buf.Bytes()
	lines := fmt.Sprintf(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-03T16:32:30Z","content":"[Image #1]如图所示"}
{"type":"queue-operation","operation":"remove","timestamp":"2026-11-03T16:32:40Z","content":"[Image #1]如图所示"}
{"type":"attachment","timestamp":"2026-11-03T16:32:40Z","attachment":{"type":"queued_command","prompt":[{"type":"text","text":"[Image #1]如图所示"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":%q}}],"imagePasteIds":[1],"commandMode":"prompt","origin":{"kind":"human"}}}
`, base64.StdEncoding.EncodeToString(data))
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(lines), 0o600)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 3 {
		t.Fatalf("items: %s", render(b.Items))
	}
	add, take, msg := b.Items[0], b.Items[1], b.Items[2]
	if add.NoticeKind != "queue_add" || add.Text != "[图片]如图所示" || take.NoticeKind != "queue_take" || take.Text != add.Text {
		t.Fatalf("the queue shows the image as [图片], the same both ways: %v / %v", add, take)
	}
	id := agent.BlobID(data)
	if !msg.Queued || msg.Text != "如图所示" || len(msg.Attachments) != 1 {
		t.Fatalf("taken in with its image, without the placeholder: %v", msg)
	}
	if a := msg.Attachments[0]; a.BlobId != id || a.Mime != "image/png" || a.Width != 4 || a.Height != 3 {
		t.Fatalf("attachment %v", a)
	}
	if got := b.Blobs[id]; !bytes.Equal(got.Data, data) {
		t.Fatal("the image's bytes are kept for the hub to fetch")
	}
}
