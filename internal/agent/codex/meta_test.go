package codex

import (
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTranscriptMeta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, []byte(`{"timestamp":"2026-10-31T00:00:00Z","type":"turn_context","payload":{"model":"gpt-6","effort":"xhigh","approval_policy":"on-request","sandbox_policy":{"type":"workspace-write"}}}
{"timestamp":"2026-10-31T00:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":23448,"total_tokens":23707},"model_context_window":258400},"rate_limits":{"primary":{"used_percent":32.0,"window_minutes":10080,"resets_at":1793775339},"secondary":null,"plan_type":"pro"}}}
{"timestamp":"2026-10-31T00:00:09Z","type":"compacted","payload":{"message":""}}
`), 0o644)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.SessionMeta{Model: "gpt-6", Effort: "xhigh", PermissionMode: "on-request:workspace-write", ContextTokens: 23707, ContextWindow: 258400,
		Quotas: []*pb.Quota{{Agent: "codex", WindowMinutes: 10080, UsedPercent: 32, ResetsAtMs: 1793775339000, Plan: "pro", UpdatedAtMs: 1793404805000}}}
	if !proto.Equal(b.Meta, want) {
		t.Fatalf("meta %v\nwant %v", b.Meta, want)
	}
	if len(b.Items) != 1 || b.Items[0].NoticeKind != "compacted" {
		t.Fatalf("items %v", b.Items)
	}
}

// Since 0.166 the approval policy may be an object; the efforts come from
// the models cache.
func TestTranscriptMetaGranular(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, []byte(`{"timestamp":"2026-11-01T00:00:00Z","type":"turn_context","payload":{"model":"gpt-6-luna","effort":"medium","approval_policy":{"granular":{"sandbox_approval":false,"request_permissions":true}},"sandbox_policy":{"type":"workspace-write"}}}
`), 0o644)
	b, err := (&Adapter{Home: "testdata/home"}).OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.SessionMeta{Model: "gpt-6-luna", Effort: "medium", PermissionMode: "granular:workspace-write",
		Efforts: []string{"low", "medium", "high", "xhigh", "max"}}
	if !proto.Equal(b.Meta, want) {
		t.Fatalf("meta %v\nwant %v", b.Meta, want)
	}
}

// Approve for me: Codex reviews the approvals itself.
func TestTranscriptMetaAutoReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, []byte(`{"timestamp":"2026-11-01T00:00:00Z","type":"turn_context","payload":{"model":"gpt-6-luna","effort":"xhigh","approval_policy":"on-request","sandbox_policy":{"type":"workspace-write","network_access":false},"approvals_reviewer":"auto_review"}}
`), 0o644)
	b, err := (&Adapter{Home: "testdata/home"}).OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Meta.GetPermissionMode(); got != "on-request:workspace-write:auto_review" {
		t.Fatalf("mode %q", got)
	}
}
