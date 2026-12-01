package claude

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	nativeclaude "github.com/YukiagoTpf/bonfire/internal/agent/claude"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// maxToolOutput bounds what one ToolCompletedEvent carries; RuntimeEnv truncates further
// for the wire and keeps the full text reachable through EventMeta.Source.
const maxToolOutput = 256 << 10

// maxDiff bounds a reconstructed diff.
const maxDiff = 24 << 10

// toolKind converts the shared Claude classification to a runtime kind.
func toolKind(name string) runtime.ToolKind {
	switch nativeclaude.ToolKind(name) {
	case pb.ToolKind_TOOL_KIND_RUN:
		return runtime.ToolRun
	case pb.ToolKind_TOOL_KIND_READ:
		return runtime.ToolRead
	case pb.ToolKind_TOOL_KIND_EDIT:
		return runtime.ToolEdit
	case pb.ToolKind_TOOL_KIND_SEARCH:
		return runtime.ToolSearch
	case pb.ToolKind_TOOL_KIND_WEB:
		return runtime.ToolWeb
	case pb.ToolKind_TOOL_KIND_AGENT:
		return runtime.ToolAgent
	case pb.ToolKind_TOOL_KIND_TASKS:
		return runtime.ToolTasks
	}
	return runtime.ToolOther
}

type toolInput struct {
	Command      string `json:"command"`
	Description  string `json:"description"`
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Path         string `json:"path"`
	Pattern      string `json:"pattern"`
	URL          string `json:"url"`
	Query        string `json:"query"`
	Prompt       string `json:"prompt"`
	Skill        string `json:"skill"`
	Content      string `json:"content"`
	OldString    string `json:"old_string"`
	NewString    string `json:"new_string"`
	Edits        []struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	} `json:"edits"`
	Plan  string `json:"plan"`
	Todos []struct {
		Content    string `json:"content"`
		Status     string `json:"status"`
		ActiveForm string `json:"activeForm"`
	} `json:"todos"`
	Questions []struct {
		Question string `json:"question"`
	} `json:"questions"`
}

func parseToolInput(raw json.RawMessage) toolInput {
	var in toolInput
	_ = json.Unmarshal(raw, &in)
	return in
}

// toolStarted builds the canonical start event for a tool_use block.
func toolStarted(meta runtime.EventMeta, b block, cwd string) runtime.ToolStartedEvent {
	in := parseToolInput(b.Input)
	ev := runtime.ToolStartedEvent{
		EventMeta: meta,
		ToolUseID: b.ID,
		ToolName:  b.Name,
		ToolKind:  toolKind(b.Name),
		Summary:   toolSummary(b.Name, in, cwd),
		InputJSON: string(b.Input),
		FilePath:  firstNonEmpty(in.FilePath, in.NotebookPath),
	}
	switch b.Name {
	case "Write":
		ev.LinesAdded = countLines(in.Content)
	case "Edit":
		ev.LinesRemoved = countLines(in.OldString)
		ev.LinesAdded = countLines(in.NewString)
	case "MultiEdit":
		diffs := make([]string, 0, len(in.Edits))
		for _, edit := range in.Edits {
			added, removed := agent.LineDelta(edit.OldString, edit.NewString)
			ev.LinesAdded += added
			ev.LinesRemoved += removed
			diffs = append(diffs, agent.EditDiff(edit.OldString, edit.NewString))
		}
		ev.Diff = clip(agent.JoinDiffs(diffs...), maxDiff)
	}
	return ev
}

func toolSummary(name string, in toolInput, cwd string) string {
	rel := func(p string) string {
		if p == "" || cwd == "" {
			return p
		}
		if r, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
		return p
	}
	switch name {
	case "Bash", "PowerShell":
		if c := firstLine(in.Command); c != "" {
			return clip(c, 160)
		}
		return clip(in.Description, 160)
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit", "NotebookRead":
		return rel(firstNonEmpty(in.FilePath, in.NotebookPath))
	case "Grep", "Glob":
		return clip(in.Pattern, 160)
	case "LS":
		return rel(in.Path)
	case "WebFetch":
		return clip(in.URL, 200)
	case "WebSearch":
		return clip(in.Query, 160)
	case "Task", "Agent", "Workflow":
		return clip(firstNonEmpty(in.Description, firstLine(in.Prompt)), 160)
	case "Skill":
		return in.Skill
	case "AskUserQuestion":
		if len(in.Questions) > 0 {
			return clip(in.Questions[0].Question, 160)
		}
	case "ExitPlanMode":
		return clip(firstLine(in.Plan), 160)
	}
	return clip(in.Description, 160)
}

// todoItems converts TodoWrite input into the canonical checklist, or nil when absent.
func todoItems(raw json.RawMessage) []runtime.TodoItem {
	in := parseToolInput(raw)
	if in.Todos == nil {
		return nil
	}
	items := make([]runtime.TodoItem, 0, len(in.Todos))
	for i, t := range in.Todos {
		st := runtime.TodoPending
		switch t.Status {
		case "in_progress":
			st = runtime.TodoInProgress
		case "completed":
			st = runtime.TodoDone
		}
		items = append(items, runtime.TodoItem{ID: fmt.Sprintf("%d", i+1), Text: t.Content, Status: st})
	}
	return items
}

// toolResultInfo is the part of tool_use_result (structured tool output) the adapter reads.
type toolResultInfo struct {
	FilePath         string `json:"filePath"`
	StructuredPatch  []hunk `json:"structuredPatch"`
	Type             string `json:"type"`
	Content          any    `json:"content"`
	BackgroundTaskID string `json:"backgroundTaskId"`
	TaskID           string `json:"taskId"`
	Status           string `json:"status"`
	AgentID          string `json:"agentId"`
}

type hunk struct {
	OldStart int      `json:"oldStart"`
	OldLines int      `json:"oldLines"`
	NewStart int      `json:"newStart"`
	NewLines int      `json:"newLines"`
	Lines    []string `json:"lines"`
}

// applyToolResult fills file/diff/background fields of a completion from tool_use_result.
func applyToolResult(ev *runtime.ToolCompletedEvent, raw json.RawMessage) {
	if len(raw) == 0 || raw[0] != '{' {
		return
	}
	var info toolResultInfo
	if json.Unmarshal(raw, &info) != nil {
		return
	}
	ev.FilePath = info.FilePath
	if len(info.StructuredPatch) > 0 {
		var sb strings.Builder
		for _, h := range info.StructuredPatch {
			fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
			for _, l := range h.Lines {
				switch {
				case strings.HasPrefix(l, "+"):
					ev.LinesAdded++
				case strings.HasPrefix(l, "-"):
					ev.LinesRemoved++
				}
				sb.WriteString(l)
				sb.WriteByte('\n')
			}
		}
		ev.Diff = clip(sb.String(), maxDiff)
	} else if info.Type == "create" {
		if s, ok := info.Content.(string); ok {
			ev.LinesAdded = countLines(s)
		}
	}
	switch {
	case info.BackgroundTaskID != "":
		ev.StartedBackgroundTaskID = info.BackgroundTaskID
	case info.Status == "async_launched" && info.TaskID != "":
		ev.StartedBackgroundTaskID = info.TaskID
	case info.Status == "async_launched" && info.AgentID != "":
		ev.StartedBackgroundTaskID = info.AgentID
	}
}

func countLines(s string) uint32 {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return uint32(n)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// clip shortens s to at most n bytes without splitting a UTF-8 sequence.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
