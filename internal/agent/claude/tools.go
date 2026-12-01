package claude

import (
	"encoding/json"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// ToolKind classifies Claude Code tools for both transcripts and stream-json.
func ToolKind(name string) pb.ToolKind {
	switch name {
	case "Bash", "PowerShell", "BashOutput", "KillShell", "KillBash", "Monitor":
		return pb.ToolKind_TOOL_KIND_RUN
	case "Read", "NotebookRead", "LSP":
		return pb.ToolKind_TOOL_KIND_READ
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return pb.ToolKind_TOOL_KIND_EDIT
	case "Grep", "Glob", "LS":
		return pb.ToolKind_TOOL_KIND_SEARCH
	case "WebFetch", "WebSearch":
		return pb.ToolKind_TOOL_KIND_WEB
	case "Task", "Agent", "Workflow":
		return pb.ToolKind_TOOL_KIND_AGENT
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet", "TaskStop", "TaskOutput",
		"CronCreate", "CronDelete", "CronList", "ScheduleWakeup":
		return pb.ToolKind_TOOL_KIND_TASKS
	default:
		return pb.ToolKind_TOOL_KIND_OTHER
	}
}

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
	t := agent.Tool{Kind: ToolKind(name), Summary: name}
	switch name {
	case "Read":
		t.Summary, t.Path = in.FilePath, in.FilePath
	case "Edit":
		t.Summary, t.Path = in.FilePath, in.FilePath
		t.Added, t.Removed = agent.LineDelta(in.OldString, in.NewString)
		t.Diff = agent.EditDiff(in.OldString, in.NewString)
	case "MultiEdit":
		t.Summary, t.Path = in.FilePath, in.FilePath
		var diffs []string
		for _, e := range in.Edits {
			a, r := agent.LineDelta(e.OldString, e.NewString)
			t.Added, t.Removed = t.Added+a, t.Removed+r
			diffs = append(diffs, agent.EditDiff(e.OldString, e.NewString))
		}
		t.Diff = agent.JoinDiffs(diffs...)
	case "Write":
		t.Summary, t.Path = in.FilePath, in.FilePath
		t.Added, t.Diff = agent.Lines(in.Content), agent.AddedDiff(in.Content)
	case "NotebookEdit":
		t.Summary, t.Path = in.NotebookPath, in.NotebookPath
	case "Bash", "PowerShell":
		t.Summary = in.Command
	case "Grep", "Glob":
		t.Summary = in.Pattern
	case "WebSearch":
		t.Summary = in.Query
	case "WebFetch":
		t.Summary = in.URL
	case "Task", "Agent":
		t.Summary = firstOf(in.Description, in.Prompt)
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet":
		t.Summary = ""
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
