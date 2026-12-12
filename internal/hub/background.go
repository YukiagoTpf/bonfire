package hub

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Background tasks (docs/protocol.md §6.7): a tool call that starts one
// answers in words like these. Its end is a task_notification naming the
// start's tool_use_id or native task_id, a terminal monitor event, or a
// TaskStop / KillShell / KillBash result.
var backgroundStarts = []string{
	"Command running in background with ID:",
	"moved to the background (ID:",
	"Monitor started (task",
	"Async agent launched successfully",
}

// nativeTaskIDRe pulls Claude Code's task/shell id out of a start phrase:
// "Monitor started (task abc,", "with ID: abc.", "(ID: abc)".
var nativeTaskIDRe = regexp.MustCompile(`(?i)(?:\btask |\bID:\s*)([A-Za-z0-9_-]+)`)

var stopTaskIDRe = regexp.MustCompile(`(?i)(?:Successfully stopped task:|Successfully killed (?:shell:? )?|(?:Task|Shell) )([A-Za-z0-9_-]+)`)

const maxBackground = 20

func nativeTaskID(text string) string {
	m := nativeTaskIDRe.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	return m[1]
}

func isStopTool(name string) bool {
	return name == "TaskStop" || name == "KillShell" || name == "KillBash"
}

func looksLikeStop(text string) bool {
	return strings.Contains(text, "Successfully stopped task:") ||
		strings.Contains(text, "Successfully killed") ||
		strings.Contains(text, " is not running")
}

// startsBackground is whether a tool can leave a task running. Only these
// count: a Read or Grep whose text quotes a start phrase is not a task.
func startsBackground(tool string) bool {
	switch tool {
	case "Bash", "PowerShell", "Monitor", "Agent", "Task":
		return true
	}
	return false
}

// backgroundStart reads a tool call's result for a task it left running.
func backgroundStart(call, result *pb.Item) *pb.BackgroundTask {
	// The start phrase is the result's first line; later lines can be
	// command output that merely quotes it.
	first, _, _ := strings.Cut(strings.TrimSpace(result.Text), "\n")
	if result.IsError || !startsBackground(call.ToolName) ||
		!slices.ContainsFunc(backgroundStarts, func(p string) bool { return strings.Contains(first, p) }) {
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
	return &pb.BackgroundTask{
		ToolUseId: result.ToolUseId, TaskId: nativeTaskID(result.Text),
		Kind: kind, Description: d, StartedAtMs: result.TsMs, State: "running",
	}
}

// backgroundStop reads a TaskStop / KillShell / KillBash result that ended a
// running task. Match is by the native task/shell id, not this call's tool_use_id.
func backgroundStop(call, result *pb.Item) *pb.BackgroundTask {
	if result == nil || (call == nil || !isStopTool(call.ToolName)) && !looksLikeStop(result.Text) {
		return nil
	}
	id, state := parseStop(call, result)
	if id == "" {
		return nil
	}
	return &pb.BackgroundTask{TaskId: id, State: state, EndedAtMs: result.TsMs, Summary: result.Text}
}

func parseStop(call, result *pb.Item) (id, state string) {
	var in struct {
		TaskID  string `json:"task_id"`
		ShellID string `json:"shell_id"`
		BashID  string `json:"bash_id"`
	}
	if call != nil {
		json.Unmarshal([]byte(call.ToolInput), &in)
	}
	id = cmp.Or(in.TaskID, in.ShellID, in.BashID)
	var out struct {
		TaskID  string `json:"task_id"`
		ShellID string `json:"shell_id"`
		BashID  string `json:"bash_id"`
		Message string `json:"message"`
	}
	text := ""
	if result != nil {
		text = result.Text
		json.Unmarshal([]byte(text), &out)
	}
	id = cmp.Or(out.TaskID, out.ShellID, out.BashID, id)
	if id == "" {
		if m := stopTaskIDRe.FindStringSubmatch(text); m != nil {
			id = m[1]
		}
	}
	state = "stopped"
	low := strings.ToLower(text)
	if result != nil && result.IsError || strings.Contains(low, "status: failed") {
		state = "failed"
	} else if strings.Contains(low, "status: completed") {
		state = "completed"
	}
	return id, state
}

// backgroundMarker is a task an agent says it left running, with no tool
// result to read it from (Codex's background terminals): ToolUseId names
// it, ToolName is its kind, Text is what it runs.
func backgroundMarker(it *pb.Item) bool {
	return it.Kind == pb.ItemKind_ITEM_KIND_MARKER && it.NoticeKind == "background_start"
}

func withReportPreview(task *pb.BackgroundTask) *pb.BackgroundTask {
	if report := runtime.SubagentReportPreview(task.GetReport()); report != task.GetReport() {
		task = proto.CloneOf(task)
		task.Report = report
	}
	return task
}

// applyBackground adds the tasks started and ends the ones whose
// notification or stop result came, keeping the latest few (running ones first).
func applyBackground(tasks, started, stopped []*pb.BackgroundTask, items []*pb.Item) []*pb.BackgroundTask {
	out := slices.Clone(tasks)
	for i, task := range out {
		out[i] = withReportPreview(task)
	}
	find := func(toolUseID, taskID string) int {
		if taskID != "" {
			if i := slices.IndexFunc(out, func(t *pb.BackgroundTask) bool { return t.TaskId == taskID }); i >= 0 {
				return i
			}
		}
		return slices.IndexFunc(out, func(t *pb.BackgroundTask) bool {
			return toolUseID != "" && t.ToolUseId == toolUseID && (taskID == "" || t.TaskId == "")
		})
	}
	merge := func(t *pb.BackgroundTask, structured bool) {
		t = withReportPreview(t)
		i := find(t.ToolUseId, t.TaskId)
		if i < 0 {
			out = append(out, t)
			return
		}
		old := out[i]
		if t.ToolUseId != "" && t.TaskId != "" && old.TaskId == t.TaskId {
			// The child can report before we learn which provisional call launched it.
			if j := slices.IndexFunc(out, func(other *pb.BackgroundTask) bool {
				return other.ToolUseId == t.ToolUseId && other.TaskId == ""
			}); j >= 0 {
				merged := proto.Clone(out[j]).(*pb.BackgroundTask)
				proto.Merge(merged, old)
				old = merged
				out = slices.Delete(out, j, j+1)
				if j < i {
					i--
				}
			}
		}
		if !structured && old.State != "running" {
			return
		}
		merged := proto.Clone(old).(*pb.BackgroundTask)
		proto.Merge(merged, t)
		if old.StartedAtMs != 0 && (t.StartedAtMs == 0 || old.StartedAtMs < t.StartedAtMs) {
			merged.StartedAtMs = old.StartedAtMs
		}
		if structured {
			merged.Foreground = t.Foreground
			if len(t.WorkflowProgress) > 0 {
				merged.WorkflowProgress = t.WorkflowProgress
			}
			if t.State == "running" {
				merged.EndedAtMs = 0
			}
		}
		out[i] = merged
	}
	calls := map[string]*pb.Item{}
	for _, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE && it.ToolUseId != "" {
			calls[it.ToolUseId] = it
		}
		if it.BackgroundTask == nil && backgroundMarker(it) && it.ToolUseId != "" {
			started = append(started, &pb.BackgroundTask{
				ToolUseId: it.ToolUseId, TaskId: it.TaskId, Kind: cmp.Or(it.ToolName, "shell"),
				Description: it.Text, StartedAtMs: it.TsMs, State: "running",
			})
		}
	}
	for _, t := range started {
		merge(t, false)
	}
	end := func(i int, state string, ts int64, summary string) {
		if i < 0 {
			return
		}
		t := proto.Clone(out[i]).(*pb.BackgroundTask)
		t.State, t.EndedAtMs, t.Summary = state, ts, summary
		out[i] = t
	}
	for _, t := range stopped {
		end(find("", t.TaskId), t.State, t.EndedAtMs, t.Summary)
	}
	for _, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT {
			call := calls[it.ToolUseId]
			if st := backgroundStop(call, it); st != nil {
				end(find("", st.TaskId), st.State, st.EndedAtMs, st.Summary)
			}
			continue
		}
		if t := it.BackgroundTask; t != nil && (t.ToolUseId != "" || t.TaskId != "") {
			merge(t, true)
			continue
		}
		if it.NoticeKind != "task_notification" {
			continue
		}
		// A notice ends the task when it says so (TaskEnded) or when an older
		// daemon left only tool_use_id, which used to mean the task was over.
		if !it.TaskEnded && it.ToolUseId == "" {
			continue
		}
		i := find(it.ToolUseId, it.TaskId)
		if i < 0 {
			continue // started before the hub followed this session
		}
		state := "completed"
		switch low := strings.ToLower(it.Text); {
		case it.IsError:
			state = "failed"
		case strings.Contains(low, "killed") || strings.Contains(low, "stopped"):
			state = "stopped"
		}
		end(i, state, it.TsMs, it.Text)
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
