package codex

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A prompt with an image: the model's copy carries the image, the user's
// message "[Image #1]" where it went (recorded by Codex 0.166).
func TestPromptImages(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	png.Encode(&buf, img)
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	lines := []string{
		`{"timestamp":"2026-11-01T10:00:00Z","type":"event_msg","payload":{"type":"task_started"}}`,
		`{"timestamp":"2026-11-01T10:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<image name=[Image #1] path=\"/home/me/red.png\">"},{"type":"input_image","image_url":"` + url + `","detail":"high"},{"type":"input_text","text":"</image>"},{"type":"input_text","text":"[Image #1] What color is this?"}]}}`,
		`{"timestamp":"2026-11-01T10:00:00Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"local_image","path":"/home/me/red.png"},{"type":"text","text":"[Image #1] What color is this?"}]}}}`,
		`{"timestamp":"2026-11-01T10:00:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a1","content":[{"type":"Text","text":"Red"}]}}}`,
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, it := range b.Items {
		kinds = append(kinds, it.Kind.String()+":"+it.Text)
	}
	if len(b.Items) != 4 || b.Items[1].Text != "What color is this?" || b.Items[2].Kind != pb.ItemKind_ITEM_KIND_IMAGE ||
		b.Items[2].Role != pb.Role_ROLE_USER || b.Items[3].Text != "Red" {
		t.Fatalf("items %q", kinds)
	}
	im := b.Items[2].GetImage()
	if im.GetWidth() != 4 || im.GetHeight() != 3 || im.GetMime() != "image/png" || im.GetBlobId() != agent.BlobID(buf.Bytes()) {
		t.Fatalf("image %v", im)
	}
	if blob, ok := b.Blobs[im.GetBlobId()]; !ok || !bytes.Equal(blob.Data, buf.Bytes()) {
		t.Fatalf("blobs %v", b.Blobs)
	}
}
