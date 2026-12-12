package claude

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type messageOrigin struct {
	Kind               string `json:"kind"`
	From               string `json:"from"`
	SenderTaskID       string `json:"senderTaskId"`
	Name               string `json:"name"`
	Body               string `json:"body"`
	Handback           bool   `json:"handback"`
	HandbackReportText string `json:"handbackReportText"`
}

type userSource uint8

const (
	userHuman userSource = iota
	userInjected
	userTaskNotice
	userPeer
)

func hasHandback(raw json.RawMessage) bool {
	return string(raw) == "true" || len(raw) > 2 && raw[0] == '"'
}

func classifyUser(text string, origin *messageOrigin, handback, injected bool, knownTask func(string) bool) (userSource, string) {
	text = strings.TrimSpace(text)
	if origin != nil {
		id := firstNonEmpty(origin.SenderTaskID, origin.From)
		switch {
		case origin.Kind == "human" && !injected && !handback:
			return userHuman, ""
		case origin.Kind == "task-notification":
			return userTaskNotice, xmlTag(text, "task-id")
		case (origin.Kind == "peer" || origin.Handback || handback) && id != "":
			return userPeer, id
		default:
			return userInjected, ""
		}
	}
	if strings.HasPrefix(text, "<task-notification>") {
		return userTaskNotice, xmlTag(text, "task-id")
	}
	if tail, ok := strings.CutPrefix(text, `<agent-message from="`); ok {
		if id, _, found := strings.Cut(tail, `">`); found && id != "" && (handback || knownTask(id)) {
			return userPeer, id
		}
	}
	for rest := text; strings.HasPrefix(rest, "<system-reminder>"); {
		_, tail, found := strings.Cut(rest, "</system-reminder>")
		if !found || strings.TrimSpace(tail) == "" {
			return userInjected, ""
		}
		rest = strings.TrimSpace(tail)
	}
	if injected || handback || strings.HasPrefix(text, "<local-command-") {
		return userInjected, ""
	}
	return userHuman, ""
}

func localCommandOutput(text string) string {
	if strings.HasPrefix(strings.TrimSpace(text), "<local-command-stdout>") {
		return xmlTag(text, "local-command-stdout")
	}
	return ""
}

func peerReport(text, report string, origin *messageOrigin) string {
	if origin != nil {
		report = firstNonEmpty(report, origin.HandbackReportText)
		text = firstNonEmpty(origin.Body, text)
	}
	if report != "" {
		return strings.TrimSpace(report)
	}
	if head, body, ok := strings.Cut(strings.TrimSpace(text), ">"); ok && strings.HasPrefix(head, "<agent-message from=") {
		text = strings.TrimSuffix(body, "</agent-message>")
	}
	if _, report, ok := strings.Cut(text, "The report follows:"); ok && strings.HasPrefix(strings.TrimSpace(text), "[Subagent hand-back]") {
		text = report
	}
	return strings.TrimSpace(text)
}

func agentTask(b block, at time.Time) (runtime.BackgroundTask, bool) {
	if b.Name != "Agent" && b.Name != "Task" {
		return runtime.BackgroundTask{}, false
	}
	var input struct {
		Description string `json:"description"`
		AgentType   string `json:"subagent_type"`
		Name        string `json:"name"`
		Background  bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(b.Input, &input)
	return runtime.BackgroundTask{
		ToolUseID: b.ID, Kind: runtime.BgAgent, State: "running", StartedAt: at,
		Description: input.Description, AgentType: input.AgentType, AgentName: input.Name,
		Foreground: !input.Background,
	}, b.ID != ""
}

func asyncAgentReceipt(event runtime.ToolCompletedEvent, isAgent bool) bool {
	return isAgent && !event.IsError && (event.StartedBackgroundTaskID != "" ||
		strings.HasPrefix(strings.TrimSpace(event.Output), "Async agent launched"))
}

func (r *runner) agentOrTask(id string) *taskState {
	if t := r.s.Tasks[id]; t != nil {
		return t
	}
	for _, t := range r.s.FinishedAgents {
		if t.Task.TaskID == id {
			return t
		}
	}
	return nil
}

func (t *taskState) captureReport(report string) {
	if t.Task.Report != "" || strings.TrimSpace(report) == "" {
		return
	}
	t.ReportText = clip(report, maxToolOutput)
	t.Task.Report = runtime.SubagentReportPreview(t.ReportText)
}

// taskUpdate carries the report preview on its first terminal update. Later state
// snapshots can omit it because the hub merges updates by task identity.
func (t *taskState) taskUpdate() runtime.BackgroundTask {
	task := t.Task
	if t.Running || t.ReportPublished {
		task.Report = ""
	} else if task.Report != "" {
		t.ReportPublished = true
	}
	return task
}

func (r *runner) agentResult(t *taskState, at time.Time) []runtime.Event {
	task := t.Task
	if t.ResultEmitted || t.Running || task.ToolUseID == "" {
		return nil
	}
	out := firstNonEmpty(t.ReportText, task.Report)
	if out == "" && task.State != "completed" {
		out = firstNonEmpty(task.Summary, "Subagent "+task.State)
	}
	if out == "" {
		return nil
	}
	t.ResultEmitted = true
	t.ReportText = ""
	delete(r.s.Tools, task.ToolUseID)
	r.s.Settled = append(r.s.Settled, task.ToolUseID)
	return []runtime.Event{runtime.ToolCompletedEvent{
		EventMeta: r.meta(at, t.Parent), ToolUseID: task.ToolUseID, Output: out,
		IsError: task.State != "completed", SubagentReport: task.Report != "",
	}}
}

func (r *runner) finishForegroundAgent(t *taskState, at time.Time, report string, failed bool) runtime.Event {
	t.Task.State, t.Running, t.Task.EndedAt = "completed", false, &at
	if failed {
		t.Task.State, t.Task.IsError = "failed", true
	}
	t.captureReport(report)
	t.ReportText = ""
	return runtime.BackgroundTaskEvent{EventMeta: r.meta(at, t.Parent), Task: t.taskUpdate()}
}

func (r *runner) handleHandback(l line, id, text string, at time.Time) []runtime.Event {
	t := r.agentOrTask(id)
	if t == nil {
		t = &taskState{Task: runtime.BackgroundTask{TaskID: id, Kind: runtime.BgAgent, State: "running"}, Running: true, Shown: true, TaskType: "local_agent"}
		r.s.Tasks[id] = t
		r.s.TaskOrder = append(r.s.TaskOrder, id)
		r.trimTasksLocked()
	}
	var evs []runtime.Event
	if !t.HandbackSeen {
		t.HandbackSeen = true
		if r.s.Turn == nil {
			r.s.WakeTaskID, r.s.WakeSummary = id, t.Task.Description
			evs = r.ensureAutoTurnLocked(at, "", l.UUID)
		} else if r.s.WakeTaskID == id {
			r.s.WakeTaskID, r.s.WakeSummary = "", ""
		}
	}
	if t.Task.Report != "" {
		return evs
	}
	report := peerReport(text, "", l.Origin)
	if report == "" {
		return evs
	}
	t.captureReport(report)
	if l.Origin != nil {
		t.Task.AgentName = firstNonEmpty(t.Task.AgentName, l.Origin.Name)
	}
	evs = append(evs, r.agentResult(t, at)...)
	return append(evs, runtime.BackgroundTaskEvent{EventMeta: r.meta(at, t.Parent), Task: t.taskUpdate()})
}

func (h *historyMapper) findAgent(id string) *taskState {
	if t := h.agents[id]; t != nil {
		return t
	}
	if h.loadAgents == nil {
		return nil
	}
	load := h.loadAgents
	h.loadAgents = nil
	prior := load()
	for _, id := range prior.agentOrder {
		if h.agents[id] == nil {
			h.saveAgent(id, prior.agents[id])
		}
	}
	return h.agents[id]
}

func (h *historyMapper) saveAgent(id string, t *taskState) {
	if h.agents == nil {
		h.agents = map[string]*taskState{}
	}
	if h.agents[id] == nil {
		h.agentOrder = append(h.agentOrder, id)
	}
	h.agents[id] = t
	if len(h.agentOrder) > maxTasks {
		delete(h.agents, h.agentOrder[0])
		h.agentOrder = h.agentOrder[1:]
	}
}

func (h *historyMapper) agentUpdate(e *entry, t *taskState) {
	if !t.Running && t.Task.Report != "" && t.Task.ToolUseID != "" && !t.ResultEmitted {
		t.ResultEmitted = true
		h.evs = append(h.evs, runtime.ToolCompletedEvent{
			EventMeta: h.meta(e), ToolUseID: t.Task.ToolUseID, Output: firstNonEmpty(t.ReportText, t.Task.Report),
			IsError: t.Task.IsError, SubagentReport: true,
		})
		t.ReportText = ""
	}
	h.evs = append(h.evs, runtime.BackgroundTaskEvent{EventMeta: h.meta(e), Task: t.taskUpdate()})
}

func (h *historyMapper) agentPeer(e *entry, id, text, report string, origin *messageOrigin) *taskState {
	t := h.findAgent(id)
	if t == nil {
		t = &taskState{Task: runtime.BackgroundTask{TaskID: id, Kind: runtime.BgAgent, State: "running"}, Running: true}
		h.saveAgent(id, t)
	}
	if t.Task.Report == "" {
		if report := peerReport(text, report, origin); report != "" {
			t.captureReport(report)
			if origin != nil {
				t.Task.AgentName = firstNonEmpty(t.Task.AgentName, origin.Name)
			}
			h.agentUpdate(e, t)
		}
	}
	return t
}

func (h *historyMapper) agentNotification(e *entry, id, call, status, summary, report string) {
	if id == "" || status == "" {
		return
	}
	t := h.findAgent(id)
	if t == nil && call != "" {
		t = h.findAgent(call)
	}
	if t == nil {
		return
	}
	if t.Notified && (report == "" || t.Task.Report != "") {
		return
	}
	t.Notified = true
	t.Task.TaskID = id
	h.saveAgent(id, t)
	t.Task.State, _ = taskStatus(status)
	if t.Task.State == "running" {
		t.Task.State = "completed"
	}
	t.Running = false
	t.Task.Summary = firstNonEmpty(summary, t.Task.Summary)
	t.captureReport(report)
	t.Task.IsError = t.Task.State == "failed"
	at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
	t.Task.EndedAt = &at
	h.agentUpdate(e, t)
}

func (h *historyMapper) agentLifecycle(e *entry) {
	if e.TaskID == "" {
		return
	}
	t := h.agents[e.TaskID]
	if t == nil && e.ToolUseID != "" {
		t = h.agents[e.ToolUseID]
	}
	if t == nil {
		t = h.findAgent(e.TaskID)
		if t == nil && e.ToolUseID != "" {
			t = h.findAgent(e.ToolUseID)
		}
	}
	if t == nil {
		if e.TaskType != "local_agent" {
			return
		}
		at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
		t = &taskState{Task: runtime.BackgroundTask{Kind: runtime.BgAgent, State: "running", StartedAt: at}, Running: true}
	}
	if t.Notified {
		return
	}
	t.Task.TaskID = e.TaskID
	t.Task.ToolUseID = firstNonEmpty(e.ToolUseID, t.Task.ToolUseID)
	t.Task.AgentType = firstNonEmpty(e.AgentType, t.Task.AgentType)
	if e.IsBackgrounded != nil {
		t.Task.Foreground = !*e.IsBackgrounded
	}
	if e.Subtype == "task_progress" {
		t.Task.Progress = clip(e.Description, 512)
	} else {
		t.Task.Description = firstNonEmpty(e.Description, t.Task.Description)
	}
	if e.Usage != nil {
		t.Task.ToolUses = max(t.Task.ToolUses, e.Usage.ToolUses)
		t.Task.TotalTokens = max(t.Task.TotalTokens, e.Usage.TotalTokens)
	}
	if e.Patch != nil {
		if e.Patch.IsBackgrounded != nil {
			t.Task.Foreground = !*e.Patch.IsBackgrounded
		}
		if state, done := taskStatus(e.Patch.Status); done {
			t.Task.State, t.Running = state, false
			if e.Patch.EndTime > 0 {
				at := time.UnixMilli(e.Patch.EndTime)
				t.Task.EndedAt = &at
			}
		}
	}
	h.saveAgent(e.TaskID, t)
	if !t.Task.Foreground {
		delete(h.tools, t.Task.ToolUseID)
	}
	h.agentUpdate(e, t)
}
