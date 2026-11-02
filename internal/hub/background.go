package hub

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Background tasks (docs/protocol.md §6.7): a tool call that starts one
// answers in words like these, and its end comes as a task notification
// naming the call.
var backgroundStarts = []string{
	"Command running in background with ID:",
	"moved to the background (ID:",
	"Monitor started (task",
	"Async agent launched successfully",
}

const maxBackground = 20

// backgroundStart reads a tool call's result for a task it left running.
func backgroundStart(call, result *pb.Item) *pb.BackgroundTask {
	if result.IsError || !slices.ContainsFunc(backgroundStarts, func(p string) bool { return strings.Contains(result.Text, p) }) {
		return nil
	}
	var in struct {
		Description string `json:"description"`
		Command     string `json:"command"`
	}
	json.Unmarshal([]byte(call.ToolInput), &in)
	d := in.Description
	if d == "" {
		d = in.Command
	}
	if d == "" {
		d = call.ToolSummary
	}
	kind := strings.ToLower(call.ToolName)
	switch call.ToolName {
	case "Bash", "PowerShell":
		kind = "shell"
	case "Agent", "Task":
		kind = "agent"
	}
	return &pb.BackgroundTask{ToolUseId: result.ToolUseId, Kind: kind, Description: d, StartedAtMs: result.TsMs, State: "running"}
}

// backgroundMarker is a task an agent says it left running, with no tool
// result to read it from (Codex's background terminals): ToolUseId names
// it, ToolName is its kind, Text is what it runs.
func backgroundMarker(it *pb.Item) bool {
	return it.Kind == pb.ItemKind_ITEM_KIND_MARKER && it.NoticeKind == "background_start"
}

// applyBackground adds the tasks started and ends the ones whose
// notification came, keeping the latest few (running ones first).
func applyBackground(tasks, started []*pb.BackgroundTask, items []*pb.Item) []*pb.BackgroundTask {
	out := slices.Clone(tasks)
	find := func(id string) int {
		return slices.IndexFunc(out, func(t *pb.BackgroundTask) bool { return t.ToolUseId == id })
	}
	for _, it := range items {
		if backgroundMarker(it) && it.ToolUseId != "" {
			started = append(started, &pb.BackgroundTask{ToolUseId: it.ToolUseId, Kind: cmp.Or(it.ToolName, "shell"),
				Description: it.Text, StartedAtMs: it.TsMs, State: "running"})
		}
	}
	for _, t := range started {
		if i := find(t.ToolUseId); i >= 0 {
			out[i] = t
		} else {
			out = append(out, t)
		}
	}
	for _, it := range items {
		if it.NoticeKind != "task_notification" || it.ToolUseId == "" {
			continue
		}
		i := find(it.ToolUseId)
		if i < 0 {
			continue // started before the hub followed this session
		}
		t := proto.Clone(out[i]).(*pb.BackgroundTask)
		switch low := strings.ToLower(it.Text); {
		case it.IsError:
			t.State = "failed"
		case strings.Contains(low, "killed") || strings.Contains(low, "stopped"):
			t.State = "stopped"
		default:
			t.State = "completed"
		}
		t.EndedAtMs, t.Summary = it.TsMs, it.Text
		out[i] = t
	}
	for len(out) > maxBackground {
		i := slices.IndexFunc(out, func(t *pb.BackgroundTask) bool { return t.State != "running" })
		if i < 0 {
			i = 0
		}
		out = slices.Delete(out, i, i+1)
	}
	return out
}
