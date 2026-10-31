package claude

import (
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func writeLines(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	var b []byte
	for _, l := range lines {
		b = append(b, l+"\n"...)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTranscriptMeta(t *testing.T) {
	path := writeLines(t,
		`{"type":"user","permissionMode":"default","message":{"role":"user","content":"hi"},"turnOrigin":"human"}`,
		`{"type":"assistant","requestedModel":"claude-opus-5-5[1m]","effort":"high","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"Hi."}],"usage":{"input_tokens":2,"cache_creation_input_tokens":3000,"cache_read_input_tokens":16000,"output_tokens":4}}}`,
		`{"type":"user","permissionMode":"plan","message":{"role":"user","content":"plan it"},"turnOrigin":"human"}`,
		// Claude's own messages say nothing of the model.
		`{"type":"assistant","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"API Error"}],"usage":{"input_tokens":0}}}`,
		`{"type":"system","subtype":"compact_boundary","content":"Conversation compacted","compactMetadata":{"trigger":"manual","preTokens":633756,"postTokens":14959,"durationMs":111885}}`,
	)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.SessionMeta{Model: "claude-opus-5-5[1m]", Effort: "high", PermissionMode: "plan", ContextTokens: 14959, ContextWindow: 1_000_000}
	if !proto.Equal(b.Meta, want) {
		t.Fatalf("meta %v, want %v", b.Meta, want)
	}
	last := b.Items[len(b.Items)-1]
	if c := last.GetCompaction(); last.NoticeKind != "compacted" || !c.Manual || c.TokensBefore != 633756 || c.TokensAfter != 14959 || c.DurationMs != 111885 {
		t.Fatalf("compaction %v", last)
	}

	// Without "[1m]", the usual window; nothing to say, no meta.
	path = writeLines(t, `{"type":"assistant","effort":"low","message":{"role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"text","text":"Hi."}],"usage":{"input_tokens":10}}}`)
	b, _ = OpenTranscript(path, "", "").Read(1 << 20)
	if m := b.Meta; m.GetModel() != "claude-sonnet-5-5" || m.GetContextWindow() != 200_000 || m.GetContextTokens() != 10 {
		t.Fatalf("meta %v", m)
	}
	path = writeLines(t, `{"type":"ai-title","aiTitle":"x"}`)
	if b, _ = OpenTranscript(path, "", "").Read(1 << 20); b.Meta != nil {
		t.Fatalf("meta %v from a title", b.Meta)
	}
}

// Resumed at the hub's cursor after a restart, the reader looks back for
// the settings it has not seen.
func TestTranscriptMetaResumed(t *testing.T) {
	path := writeLines(t,
		`{"type":"user","permissionMode":"acceptEdits","message":{"role":"user","content":"hi"},"turnOrigin":"human"}`,
		`{"type":"assistant","effort":"high","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"Hi."}],"usage":{"input_tokens":500}}}`,
	)
	first := OpenTranscript(path, "", "")
	b, _ := first.Read(1 << 20)
	again := OpenTranscript(path, first.History(), b.Cursor)
	b, err := again.Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 0 || b.Meta.GetModel() != "claude-opus-5-5" || b.Meta.GetPermissionMode() != "acceptEdits" || b.Meta.GetContextTokens() != 500 {
		t.Fatalf("items %d, meta %v", len(b.Items), b.Meta)
	}
	if b, _ = again.Read(1 << 20); b.Meta != nil {
		t.Fatalf("looked back twice: %v", b.Meta)
	}
}

// /effort and /model say what they set for the session.
func TestTranscriptMetaSetByCommands(t *testing.T) {
	path := writeLines(t,
		`{"type":"user","message":{"role":"user","content":"<local-command-stdout>Set effort level to high (this session only): Comprehensive implementation</local-command-stdout>"}}`,
		"{\"type\":\"user\",\"message\":{\"role\":\"user\",\"content\":\"<local-command-stdout>Set model to `Opus 5.5 (1M context) (default)` for this session only</local-command-stdout>\"}}",
	)
	b, _ := OpenTranscript(path, "", "").Read(1 << 20)
	if m := b.Meta; m.GetEffort() != "high" || m.GetModel() != "Opus 5.5[1m]" || m.GetContextWindow() != 1_000_000 {
		t.Fatalf("meta %v", m)
	}
	path = writeLines(t, "{\"type\":\"user\",\"message\":{\"role\":\"user\",\"content\":\"<local-command-stdout>Set model to `Sonnet 5.5` for this session only</local-command-stdout>\"}}")
	b, _ = OpenTranscript(path, "", "").Read(1 << 20)
	if m := b.Meta; m.GetModel() != "Sonnet 5.5" || m.GetContextWindow() != 200_000 {
		t.Fatalf("meta %v", m)
	}
}
