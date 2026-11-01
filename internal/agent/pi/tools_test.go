package pi

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestDescribeTool(t *testing.T) {
	for _, c := range []struct {
		name, input string
		want        agent.Tool
	}{
		{"read", `{"path":"src/a.go","limit":20}`, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_READ, Summary: "src/a.go", Path: "src/a.go"}},
		{"bash", `{"command":"go test ./..."}`, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_RUN, Summary: "go test ./..."}},
		{"edit", `{"path":"a.go","edits":[{"oldText":"x\ny\n","newText":"x\nz\nw\n"},{"oldText":"a","newText":""}]}`,
			agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: "a.go", Path: "a.go", Added: 2, Removed: 2,
				Diff: " x\n-y\n+z\n+w\n@@\n-a"}},
		{"write", `{"path":"b.txt","content":"1\n2\n3\n"}`, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: "b.txt", Path: "b.txt", Added: 3,
			Diff: "+1\n+2\n+3"}},
		{"grep", `{"pattern":"TODO","path":"src"}`, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_SEARCH, Summary: "TODO"}},
		{"ls", `{"path":"src"}`, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_SEARCH, Summary: "ls src"}},
		{"permission_gate", `{}`, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_OTHER, Summary: "permission_gate"}},
	} {
		if got := describeTool(c.name, []byte(c.input)); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
