package claude

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A Monitor's intermediate event is a task_notification with no status: it must
// not close the task. Expiry uses the same shape plus an event that starts
// with "[Monitor expired".
func TestMonitorEventDoesNotEndTask(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "watch")
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"bih30b9bs","task_type":"local_bash","is_backgrounded":true,"tool_use_id":"toolu_mon","description":"workers idle"}`)
	until[runtime.BackgroundTaskEvent](t, ctx, r, func(e runtime.BackgroundTaskEvent) bool {
		return e.Task.TaskID == "bih30b9bs" && e.Task.State == "running"
	})
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"bih30b9bs","summary":"Monitor event: \"workers idle\"","event":"STATUS pane-a working -> done"}`)
	s := lastState(t, ctx, r, tr)
	if tsk := s.Tasks["bih30b9bs"]; tsk == nil || !tsk.Running || tsk.Task.State != "running" {
		t.Fatalf("monitor event ended the task: %+v", tsk)
	}

	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"bih30b9bs","summary":"Monitor event: \"workers idle\"","event":"[Monitor expired after 30m with 3 events delivered. Re-arm it if you still need the watch.]"}`)
	evs := until[runtime.BackgroundTaskEvent](t, ctx, r, func(e runtime.BackgroundTaskEvent) bool {
		return e.Task.TaskID == "bih30b9bs" && e.Task.State == "completed"
	})
	last := find[runtime.BackgroundTaskEvent](evs)
	got := last[len(last)-1]
	if got.Task.State != "completed" || got.Task.IsError {
		t.Fatalf("expiry %+v", got.Task)
	}
	s = lastState(t, ctx, r, tr)
	if _, ok := s.Tasks["bih30b9bs"]; ok {
		t.Fatalf("expired task still in the table: %v", s.TaskOrder)
	}
}
