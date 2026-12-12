package codex

import (
	"cmp"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type agentStatus struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type threadSource json.RawMessage

func (s threadSource) isChild() bool {
	var source struct {
		SubAgent json.RawMessage `json:"subAgent"`
	}
	return json.Unmarshal(s, &source) == nil && len(source.SubAgent) > 0 && string(source.SubAgent) != "null"
}

func (s *threadSource) UnmarshalJSON(raw []byte) error {
	*s = slices.Clone(raw)
	return nil
}

func (item threadItem) humanInput(child bool) bool {
	return item.Type == "userMessage" && item.SenderThreadID == "" && !child
}

func collabDetails(item threadItem) string {
	data, _ := json.Marshal(struct {
		Tool              string                 `json:"tool"`
		Prompt            string                 `json:"prompt,omitempty"`
		ReceiverThreadIDs []string               `json:"receiverThreadIds"`
		AgentsStates      map[string]agentStatus `json:"agentsStates"`
	}{item.Tool, item.Prompt, item.ReceiverThreadIDs, item.AgentsStates})
	return string(data)
}

// subagentEvents is shared by app-server notifications and native history.
func subagentEvents(tasks map[string]runtime.BackgroundTask, meta runtime.EventMeta, item threadItem, done bool) []runtime.BackgroundTaskEvent {
	var ids []string
	switch item.Type {
	case "subAgentActivity":
		if !done && (item.Kind == "completed" || item.Kind == "interrupted") {
			return nil
		}
		ids = []string{cmp.Or(item.AgentThreadID, item.ID)}
	case "collabAgentToolCall":
		seen := map[string]bool{}
		for _, id := range item.ReceiverThreadIDs {
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		for _, id := range slices.Sorted(maps.Keys(item.AgentsStates)) {
			if !seen[id] {
				ids = append(ids, id)
			}
		}
	default:
		return nil
	}
	var out []runtime.BackgroundTaskEvent
	for _, id := range ids {
		if id == "" {
			continue
		}
		old := tasks[id]
		task := old
		task.TaskID, task.Kind = id, runtime.BgAgent
		var native agentStatus
		if item.Type == "subAgentActivity" {
			task.ChildSessionID = cmp.Or(item.AgentThreadID, task.ChildSessionID)
			task.AgentPath = cmp.Or(item.AgentPath, task.AgentPath)
			task.AgentName = cmp.Or(item.AgentNickname, task.AgentName)
			task.AgentType = cmp.Or(item.AgentRole, task.AgentType)
			task.Description = cmp.Or(task.Description, item.AgentPath)
			switch item.Kind {
			case "started":
				task.ToolUseID = cmp.Or(task.ToolUseID, item.ID)
				native.Status = "running"
			case "completed", "interrupted":
				if done {
					native.Status = item.Kind
				}
			}
		} else {
			task.ChildSessionID = id
			if item.Tool == "spawnAgent" || item.Tool == "spawn_agent" {
				task.ToolUseID = item.ID
				task.Description = cmp.Or(item.Prompt, task.Description)
			}
			native = item.AgentsStates[id]
			if native.Status == "" && old.State == "" && item.Status == "failed" {
				native.Status = "failed"
			}
		}
		if task.State == "" {
			task.State = "running"
		}
		// Completed launch receipts and delayed start frames can follow a
		// terminal status. Only a native resume can reopen that child.
		if native.Status != "" && (old.EndedAt == nil || native.Status != "running" || item.Tool == "resumeAgent") {
			task.NativeState = native.Status
			switch native.Status {
			case "completed":
				task.State = "completed"
				task.Report = cmp.Or(task.Report, cutText(native.Message, 4<<10))
			case "errored", "failed", "notFound":
				task.State, task.Summary = "failed", native.Message
			case "interrupted", "shutdown":
				task.State = "stopped"
			case "running", "pendingInit":
				task.State, task.EndedAt = "running", nil
			}
		}
		if task.StartedAt.IsZero() && task.ToolUseID != "" {
			task.StartedAt = meta.At
		}
		if item.Kind == "started" && item.StartedAtMS > 0 {
			task.StartedAt = time.UnixMilli(item.StartedAtMS)
		}
		if task.State != "running" && task.EndedAt == nil {
			at := meta.At
			if item.CompletedAtMS > 0 {
				at = time.UnixMilli(item.CompletedAtMS)
			}
			task.EndedAt = &at
		}
		task.IsError = task.State == "failed"
		if reflect.DeepEqual(task, old) {
			continue
		}
		storeSubagent(tasks, task)
		m := meta
		m.ChildSessionID = task.ChildSessionID
		out = append(out, runtime.BackgroundTaskEvent{EventMeta: m, Task: task})
	}
	return out
}

func storeSubagent(tasks map[string]runtime.BackgroundTask, task runtime.BackgroundTask) {
	tasks[task.TaskID] = task
	if len(tasks) <= 256 {
		return
	}
	oldest := ""
	for id, other := range tasks {
		if id == task.TaskID {
			continue
		}
		prev := tasks[oldest]
		if oldest == "" || other.State != "running" && prev.State == "running" ||
			(other.State == "running") == (prev.State == "running") && other.StartedAt.Before(prev.StartedAt) {
			oldest = id
		}
	}
	if oldest != "" {
		delete(tasks, oldest)
	}
}

// Child output may arrive after the parent's turn or the terminal activity item.
// Route only already linked child threads, before the generic foreign-thread filter.
func (r *runner) onChildItem(method string, params json.RawMessage) bool {
	if method != "item/started" && method != "item/completed" && method != "thread/tokenUsage/updated" {
		return false
	}
	var env itemEnvelope
	_ = json.Unmarshal(params, &env)
	r.mu.Lock()
	task, ok := r.bgTasks[env.ThreadID]
	if !ok || task.ChildSessionID != env.ThreadID || env.ThreadID == "" {
		r.mu.Unlock()
		return false
	}
	oldReport, oldProgress, oldUses, oldTokens := task.Report, task.Progress, task.ToolUses, task.TotalTokens
	if method == "thread/tokenUsage/updated" {
		var usage struct {
			TokenUsage struct {
				Total struct {
					TotalTokens uint64 `json:"totalTokens"`
				} `json:"total"`
			} `json:"tokenUsage"`
		}
		_ = json.Unmarshal(params, &usage)
		task.TotalTokens = max(task.TotalTokens, usage.TokenUsage.Total.TotalTokens)
	} else if item, ok := parseItem(env.Item); ok {
		switch item.Type {
		case "agentMessage":
			if method == "item/completed" && (item.Phase == "final_answer" || item.Phase == "finalAnswer") {
				task.Report = cmp.Or(task.Report, cutText(item.Text, 4<<10))
			}
		case "commandExecution", "fileChange", "mcpToolCall", "dynamicToolCall", "webSearch", "collabAgentToolCall":
			key := env.ThreadID + "/" + item.ID
			if item.ID != "" && !slices.Contains(r.childTools, key) {
				if len(r.childTools) >= 256 {
					r.childTools = r.childTools[1:]
				}
				r.childTools = append(r.childTools, key)
				task.ToolUses++
				if rows := toolRows(r.meta(""), item, env.Item); len(rows) != 0 {
					task.Progress = cutText(cmp.Or(rows[0].Summary, rows[0].ToolName), 512)
				}
			}
		}
	}
	changed := task.Report != oldReport || task.Progress != oldProgress || task.ToolUses != oldUses || task.TotalTokens != oldTokens
	if changed {
		r.bgTasks[env.ThreadID] = task
	}
	r.mu.Unlock()
	if changed {
		meta := r.meta("")
		meta.ChildSessionID = task.ChildSessionID
		r.emit(runtime.BackgroundTaskEvent{EventMeta: meta, Task: task})
	}
	return true
}
