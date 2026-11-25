package acp

import (
	"fmt"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Agent-side schedules live with the agent process. Agy's schedule tool: a new
// process does not get them back through session/load or session/resume (agy
// 1.5.16, recorded). Grok's scheduler tasks (/loop): restored on reopen but they
// only fire while a grok process runs the session (grok 1.0.77, recorded; see
// handleScheduledTaskCreated). Either way releasing the process would silently
// drop or stall the user's scheduled work. Since runtime contract v4 Grok and Agy
// declare IdleRelease=false and never release an idle process; the runner still
// tracks each schedule, to report it as a BgSchedule background task until it has
// finished (and so Agy output while one is pending is not taken for a prompt's
// answer, see outputMayAnswerPendingLocked).
//
// The rest of this comment is about Agy; Grok tasks end with scheduled_task_deleted.
//
// When a schedule counts as finished (agy 1.5.16 recordings):
//   - the schedule tool call stays in_progress while runs remain. For a daemon
//     schedule (IsDaemon, cron) the agent sends tool_call_update status=completed
//     while idle when the last run starts (MaxIterations=1 and =2 recorded), and
//     that run's output arrives as idle agent text a few seconds later. So it is
//     finished once completed has arrived AND the last run's output has been seen:
//     an idle wake burst after completed, or, with MaxIterations known, as many
//     wake bursts as MaxIterations by the time completed arrives;
//   - completed can also arrive inside a turn: when the user has the agent cancel
//     it (manage_task Action=kill, then completed for the schedule, same turn), or
//     for a one-shot DurationSeconds timer that is not a daemon (the creating turn
//     stays open until the timer fires and its output is part of that turn). Then
//     it is finished when that turn ends;
//   - status=failed means nothing is scheduled;
//   - without a completed status (recurring schedules with no limit, never
//     cancelled) it never finishes: it is shown until the session closes.
//
// Wake bursts cannot be attributed to one schedule (two schedules, or a daemon
// command's completion, also wake the agent while idle), so a burst counts for
// every pending schedule but never finishes one on its own: the agent's own
// completed status is required. Miscounting can then only show a schedule longer.

// scheduleSpec is a schedule a flavor recognized in a tool call's input.
type scheduleSpec struct {
	Cron            string
	DurationSeconds int64
	Daemon          bool
	MaxIterations   int
	Prompt          string
}

// scheduleState tracks one agent-side schedule (persisted in AdapterState so an
// Attach to the same live process keeps it).
type scheduleState struct {
	ID            string `json:"id"` // Agy: the schedule tool call id; Grok: the scheduler task_id
	MaxIterations int    `json:"max_iterations,omitempty"`
	Runs          int    `json:"runs,omitempty"`      // idle wake bursts seen while pending
	Exhausted     bool   `json:"exhausted,omitempty"` // the agent reported the tool completed
	// EndTurnID is the turn that was running when completed arrived; the schedule
	// finishes when that turn ends.
	EndTurnID string `json:"end_turn_id,omitempty"`
	// PendingTask: keyed by a Grok scheduler_create tool call whose task_id is not
	// known yet (linkScheduleTask re-keys it).
	PendingTask bool `json:"pending_task,omitempty"`
	// BgTaskID is the BackgroundTask reporting this schedule (kept when re-keyed).
	BgTaskID string `json:"bg_task_id,omitempty"`
}

// scheduleDescription is the BackgroundTask description of a schedule.
func scheduleDescription(s scheduleSpec) string {
	var parts []string
	switch {
	case s.Cron != "":
		parts = append(parts, "cron "+s.Cron)
	case s.DurationSeconds > 0:
		parts = append(parts, fmt.Sprintf("in %ds", s.DurationSeconds))
	}
	if s.MaxIterations > 0 {
		parts = append(parts, fmt.Sprintf("max %d runs", s.MaxIterations))
	}
	if p := strings.TrimSpace(s.Prompt); p != "" {
		parts = append(parts, p)
	}
	return boundString(strings.Join(parts, ": "), maxToolOutputBytes)
}

// observeScheduleTool updates schedule tracking from a main-session tool_call or
// tool_call_update. Callers hold no locks.
func (r *acpRunner) observeScheduleTool(sessionID string, u toolCallPayload) {
	if u.ToolCallID == "" || (sessionID != "" && sessionID != r.ref.NativeID) {
		return
	}
	if r.flavor.ObserveSchedulerTool(r, u) {
		return
	}
	r.mu.Lock()
	_, tracked := r.schedules[u.ToolCallID]
	r.mu.Unlock()
	if !tracked {
		spec, ok := r.flavor.ScheduleFromTool(u)
		if !ok || u.Status == "failed" {
			return
		}
		r.trackSchedule(u.ToolCallID, u.ToolCallID, spec.MaxIterations, scheduleDescription(spec))
	}
	switch u.Status {
	case "failed":
		r.finishSchedule(u.ToolCallID, "failed")
	case "completed":
		r.mu.Lock()
		st, tracked := r.schedules[u.ToolCallID]
		if !tracked {
			r.mu.Unlock()
			return
		}
		st.Exhausted = true
		if r.inTurn {
			st.EndTurnID = r.activeTurnID
		}
		r.schedules[u.ToolCallID] = st
		done := st.EndTurnID == "" && st.MaxIterations > 0 && st.Runs >= st.MaxIterations
		r.mu.Unlock()
		if done {
			r.finishSchedule(u.ToolCallID, "completed")
		}
	}
}

// trackSchedule starts tracking schedule id (idempotent) and reports it as a
// running BgSchedule task. Callers hold no locks.
func (r *acpRunner) trackSchedule(id, toolUseID string, maxIterations int, desc string) {
	r.trackScheduleEntry(scheduleState{ID: id, MaxIterations: maxIterations}, toolUseID, desc)
}

// trackScheduleEntry starts tracking st (idempotent per st.ID). Callers hold no locks.
func (r *acpRunner) trackScheduleEntry(st scheduleState, toolUseID, desc string) {
	id := st.ID
	r.mu.Lock()
	if _, ok := r.schedules[id]; ok {
		r.mu.Unlock()
		return
	}
	st.BgTaskID = scheduleTaskID(id)
	r.schedules[id] = st
	r.mu.Unlock()
	r.upsertBackgroundTask(runtime.BackgroundTask{
		TaskID:      st.BgTaskID,
		ToolUseID:   toolUseID,
		Kind:        runtime.BgSchedule,
		State:       "running",
		Description: desc,
		StartedAt:   r.host.Now(),
	}, false)
}

// noteIdleWake records one idle wake burst (agent output with no turn open).
// Callers hold no locks.
func (r *acpRunner) noteIdleWake() {
	r.mu.Lock()
	var done []string
	for id, st := range r.schedules {
		st.Runs++
		r.schedules[id] = st
		if st.Exhausted && st.EndTurnID == "" {
			done = append(done, id)
		}
	}
	r.mu.Unlock()
	slices.Sort(done)
	for _, id := range done {
		r.finishSchedule(id, "completed")
	}
}

// finishSchedulesEndedInTurn finishes the schedules whose completed status arrived
// during turnID, now that it has ended. Callers hold no locks.
func (r *acpRunner) finishSchedulesEndedInTurn(turnID string) {
	if turnID == "" {
		return
	}
	r.mu.Lock()
	var done []string
	for id, st := range r.schedules {
		if st.Exhausted && st.EndTurnID == turnID {
			done = append(done, id)
		}
	}
	r.mu.Unlock()
	slices.Sort(done)
	for _, id := range done {
		r.finishSchedule(id, "completed")
	}
}

// finishSchedule stops tracking a schedule and reports its task as ended. Callers
// hold no locks. In a frame, finishFrame checkpoints the change; the off-frame
// paths that can get here (Send flushing idle output, Interrupt settling a turn)
// emit their own checkpoint afterwards.
func (r *acpRunner) finishSchedule(id, state string) {
	r.mu.Lock()
	st, tracked := r.schedules[id]
	if !tracked {
		r.mu.Unlock()
		return
	}
	delete(r.schedules, id)
	bgID := st.BgTaskID
	if bgID == "" {
		bgID = scheduleTaskID(id)
	}
	task, ok := r.bgTasks[bgID]
	r.mu.Unlock()
	if ok {
		now := r.host.Now()
		task.State = state
		task.IsError = state == "failed"
		task.EndedAt = &now
		if st.Runs > 0 {
			task.Summary = fmt.Sprintf("%d runs", st.Runs)
		}
		r.upsertBackgroundTask(task, false)
	}
}

func scheduleTaskID(id string) string { return "schedule-" + id }

// linkScheduleTask re-keys the schedule tracked under a Grok scheduler_create
// tool call (toolKey) to the scheduler task it created. If that task is already
// tracked on its own, the tool-keyed entry is ended instead. Callers hold no locks.
func (r *acpRunner) linkScheduleTask(toolKey, taskID string) {
	r.mu.Lock()
	st, ok := r.schedules[toolKey]
	if !ok || !st.PendingTask || taskID == "" || taskID == toolKey {
		r.mu.Unlock()
		return
	}
	if _, dup := r.schedules[taskID]; !dup {
		delete(r.schedules, toolKey)
		st.ID = taskID
		st.PendingTask = false
		r.schedules[taskID] = st
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	r.finishSchedule(toolKey, "completed")
}

// pendingSchedulerCreateLocked returns the only Grok scheduler_create entry still
// waiting for its task_id, if exactly one exists (r.mu held).
func (r *acpRunner) pendingSchedulerCreateLocked() (string, bool) {
	found := ""
	for id, st := range r.schedules {
		if st.PendingTask {
			if found != "" {
				return "", false
			}
			found = id
		}
	}
	return found, found != ""
}

// pendingSchedulesLocked reports how many agent-side schedules may still fire (r.mu held).
func (r *acpRunner) pendingSchedulesLocked() int { return len(r.schedules) }
