package pi

import (
	"encoding/json"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// describeTool says what one of Pi's tool calls is about (its built-in
// tools in Pi 1.4: read, bash, edit, write, grep, find, ls). Tools from
// extensions count as other.
func describeTool(name string, input json.RawMessage) agent.Tool {
	var in struct {
		Path    string `json:"path"`
		Command string `json:"command"`
		Content string `json:"content"`
		Pattern string `json:"pattern"`
		Edits   []struct {
			OldText string `json:"oldText"`
			NewText string `json:"newText"`
		} `json:"edits"`
		// One edit, as earlier versions took it.
		OldText string `json:"oldText"`
		NewText string `json:"newText"`
	}
	_ = json.Unmarshal(input, &in)
	switch name {
	case "read":
		return agent.Tool{Kind: pb.ToolKind_TOOL_KIND_READ, Summary: in.Path, Path: in.Path}
	case "bash":
		return agent.Tool{Kind: pb.ToolKind_TOOL_KIND_RUN, Summary: in.Command}
	case "edit":
		t := agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: in.Path, Path: in.Path}
		var diffs []string
		if in.OldText != "" || in.NewText != "" {
			t.Added, t.Removed = agent.LineDelta(in.OldText, in.NewText)
			diffs = append(diffs, agent.EditDiff(in.OldText, in.NewText))
		}
		for _, e := range in.Edits {
			a, r := agent.LineDelta(e.OldText, e.NewText)
			t.Added, t.Removed = t.Added+a, t.Removed+r
			diffs = append(diffs, agent.EditDiff(e.OldText, e.NewText))
		}
		t.Diff = agent.JoinDiffs(diffs...)
		return t
	case "write":
		return agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: in.Path, Path: in.Path, Added: agent.Lines(in.Content),
			Diff: agent.AddedDiff(in.Content)}
	case "grep", "find":
		return agent.Tool{Kind: pb.ToolKind_TOOL_KIND_SEARCH, Summary: in.Pattern}
	case "ls":
		return agent.Tool{Kind: pb.ToolKind_TOOL_KIND_SEARCH, Summary: "ls " + in.Path}
	}
	return agent.Tool{Kind: pb.ToolKind_TOOL_KIND_OTHER, Summary: name}
}
