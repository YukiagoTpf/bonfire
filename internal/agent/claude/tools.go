package claude

import (
	"encoding/json"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// describeTool says what one of Claude Code's tool calls is about.
func describeTool(name string, input json.RawMessage) agent.Tool {
	var in struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		OldString    string `json:"old_string"`
		NewString    string `json:"new_string"`
		Content      string `json:"content"`
		Edits        []struct {
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		} `json:"edits"`
		Command     string `json:"command"`
		Description string `json:"description"`
		Pattern     string `json:"pattern"`
		Query       string `json:"query"`
		URL         string `json:"url"`
		Prompt      string `json:"prompt"`
	}
	_ = json.Unmarshal(input, &in)
	t := agent.Tool{Kind: pb.ToolKind_TOOL_KIND_OTHER, Summary: name}
	switch name {
	case "Read":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_READ, Summary: in.FilePath, Path: in.FilePath}
	case "Edit":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: in.FilePath, Path: in.FilePath}
		t.Added, t.Removed = agent.LineDelta(in.OldString, in.NewString)
		t.Diff = agent.EditDiff(in.OldString, in.NewString)
	case "MultiEdit":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: in.FilePath, Path: in.FilePath}
		var diffs []string
		for _, e := range in.Edits {
			a, r := agent.LineDelta(e.OldString, e.NewString)
			t.Added, t.Removed = t.Added+a, t.Removed+r
			diffs = append(diffs, agent.EditDiff(e.OldString, e.NewString))
		}
		t.Diff = agent.JoinDiffs(diffs...)
	case "Write":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: in.FilePath, Path: in.FilePath, Added: agent.Lines(in.Content),
			Diff: agent.AddedDiff(in.Content)}
	case "NotebookEdit":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: in.NotebookPath, Path: in.NotebookPath}
	case "Bash", "PowerShell":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_RUN, Summary: in.Command}
	case "BashOutput", "KillShell", "KillBash", "Monitor":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_RUN, Summary: name}
	case "Grep", "Glob":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_SEARCH, Summary: in.Pattern}
	case "WebSearch":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_WEB, Summary: in.Query}
	case "WebFetch":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_WEB, Summary: in.URL}
	case "Task", "Agent":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_AGENT, Summary: firstOf(in.Description, in.Prompt)}
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet":
		t = agent.Tool{Kind: pb.ToolKind_TOOL_KIND_TASKS}
	default:
		if strings.HasPrefix(name, "mcp__") {
			// mcp__server__tool → server.tool
			t.Summary = strings.Replace(strings.TrimPrefix(name, "mcp__"), "__", ".", 1)
		}
	}
	return t
}

func firstOf(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
