package pi

import (
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTranscriptMeta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(`{"type":"session","version":3,"id":"s1","cwd":"/home/me/proj"}
{"type":"model_change","id":"a1","parentId":null,"provider":"deepseek","modelId":"deepseek-v4-pro"}
{"type":"thinking_level_change","id":"a2","parentId":"a1","thinkingLevel":"high"}
{"type":"message","id":"a3","parentId":"a2","message":{"role":"user","content":"hi"}}
{"type":"message","id":"a4","parentId":"a3","message":{"role":"assistant","model":"deepseek-v4-pro","content":[{"type":"text","text":"Hi."}],"stopReason":"stop","usage":{"input":52,"output":9,"cacheRead":1664,"cacheWrite":0,"cost":{"total":0.25}}}}
{"type":"message","id":"a5","parentId":"a4","message":{"role":"user","content":"again"}}
{"type":"message","id":"a6","parentId":"a5","message":{"role":"assistant","model":"deepseek-v4-pro","content":[{"type":"text","text":"Hi again."}],"stopReason":"stop","usage":{"input":60,"output":9,"cacheRead":1700,"cacheWrite":0,"cost":{"total":0.5}}}}
{"type":"compaction","id":"a7","parentId":"a6","summary":"...","tokensBefore":1760}
`), 0o644)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.SessionMeta{Model: "deepseek-v4-pro", Effort: "high", ContextTokens: 1760, CostUsd: 0.75}
	if !proto.Equal(b.Meta, want) {
		t.Fatalf("meta %v, want %v", b.Meta, want)
	}
	last := b.Items[len(b.Items)-1]
	if last.NoticeKind != "compacted" || last.GetCompaction().GetTokensBefore() != 1760 {
		t.Fatalf("compaction %v", last)
	}
}

// Resumed after a restart, the settings come back but the cost, counted
// already, does not.
func TestTranscriptMetaResumed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(`{"type":"session","version":3,"id":"s1","cwd":"/home/me/proj"}
{"type":"model_change","id":"a1","parentId":null,"provider":"deepseek","modelId":"deepseek-v4-pro"}
{"type":"message","id":"a2","parentId":"a1","message":{"role":"user","content":"hi"}}
{"type":"message","id":"a3","parentId":"a2","message":{"role":"assistant","model":"deepseek-v4-pro","content":[{"type":"text","text":"Hi."}],"stopReason":"stop","usage":{"input":52,"cacheRead":100,"cost":{"total":0.25}}}}
`), 0o644)
	first := OpenTranscript(path, "", "")
	b, _ := first.Read(1 << 20)
	b, err := OpenTranscript(path, first.History(), b.Cursor).Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.SessionMeta{Model: "deepseek-v4-pro", ContextTokens: 152}
	if len(b.Items) != 0 || !proto.Equal(b.Meta, want) {
		t.Fatalf("items %d, meta %v", len(b.Items), b.Meta)
	}
}
