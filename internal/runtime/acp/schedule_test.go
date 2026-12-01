package acp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Frame shapes below are copied from real agy 1.5.16 recordings (testdata/agy/14-wake-live.jsonl,
// 15-sched-recurring-live.jsonl): the schedule tool call stays in_progress while runs remain,
// each run's output arrives as idle agent text followed by usage_update, and
// tool_call_update status=completed arrives when the last run starts.

const agySchedSID = "agy-sess-1"

func agySchedToolCall(id string, maxIterations string) string {
	args := `{"CronExpression":"* * * * *","ExactTiming":true,"IsDaemon":true,` + maxIterations + `"Prompt":"Say exactly WAKE_<n>"}`
	if maxIterations == "" {
		args = `{"CronExpression":"* * * * *","ExactTiming":true,"IsDaemon":true,"Prompt":"Say exactly WAKE_<n>"}`
	}
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"tool_call","toolCallId":"` + id + `","name":"schedule","args":` + args + `,"status":"in_progress","kind":"other","title":"Run schedule","rawInput":` + args + `}}}`
}

func agySchedStatus(id, status string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"` + id + `","name":"schedule","status":"` + status + `","kind":"other","title":"Run schedule"}}}`
}

func agyIdleWake(tr *runtimetest.ReplayTransport, text string) {
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n\n` + text + `"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"usage_update","used":11874,"size":1048576}}}`)
}

// agyScheduleTurn opens an Agy runner and runs one turn that creates schedule tc-sched.
func agyScheduleTurn(t *testing.T, ctx context.Context, maxIterations string) (*runtimetest.ReplayTransport, runtime.Runner) {
	t.Helper()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-agy-sched")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "schedule it"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(agySchedToolCall("tc-sched", maxIterations))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"CRON_SET_OK"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	var running bool
	for _, ev := range evs {
		if bt, ok := ev.(runtime.BackgroundTaskEvent); ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == "running" && bt.Task.ToolUseID == "tc-sched" {
			running = true
			if !strings.Contains(bt.Task.Description, "* * * * *") {
				t.Errorf("schedule task description = %q, want the cron expression", bt.Task.Description)
			}
		}
	}
	if !running {
		t.Fatalf("no running BgSchedule task after the schedule tool call: %v", evs)
	}
	return tr, r
}

// waitScheduleTaskState waits for the schedule's task to reach state and, when
// the schedule tool's own update ended it, for that tool to close too: the
// runner reports the task before it drops the tool from its open tools.
func waitScheduleTaskState(t *testing.T, ctx context.Context, r runtime.Runner, state string) {
	t.Helper()
	var toolID string
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		bt, ok := ev.(runtime.BackgroundTaskEvent)
		if ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == state {
			toolID = bt.Task.ToolUseID
			return true
		}
		return false
	})
	if toolID == "" {
		return
	}
	for {
		if _, reason := pendingWork(r); reason != "open tool" {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("schedule %s: tool %s still open", state, toolID)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func waitWakeNotice(t *testing.T, ctx context.Context, r runtime.Runner) {
	t.Helper()
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		n, ok := ev.(runtime.NoticeEvent)
		return ok && n.NoticeKind == "wakeup"
	})
}

func wantIdleRelease(t *testing.T, r runtime.Runner, want bool, step string) {
	t.Helper()
	ok, reason := pendingWork(r)
	if ok != want {
		t.Fatalf("%s: CanIdleRelease() = %v (%q), want %v", step, ok, reason, want)
	}
	if !want && !strings.Contains(reason, "scheduled task") {
		t.Fatalf("%s: reason = %q, want it to name the scheduled task", step, reason)
	}
}

// A schedule with runs left keeps the process; it is released only after the agent
// marked the last run started AND that run's output arrived.
func TestAgyScheduleBlocksIdleReleaseUntilLastRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, `"MaxIterations":2,`)
	wantIdleRelease(t, r, false, "after the schedule turn")

	agyIdleWake(tr, "WAKE_1")
	waitWakeNotice(t, ctx, r)
	wantIdleRelease(t, r, false, "after run 1")

	// Recorded order: completed arrives when the last run starts, before its output.
	tr.PushStdoutLine(agySchedStatus("tc-sched", "completed"))
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	for _, ev := range evs {
		if bt, ok := ev.(runtime.BackgroundTaskEvent); ok && bt.Task.State != "running" {
			t.Fatalf("schedule ended before its last run's output: %+v", bt.Task)
		}
	}
	wantIdleRelease(t, r, false, "after completed, before the last run's output")

	agyIdleWake(tr, "WAKE_2")
	waitScheduleTaskState(t, ctx, r, "completed")
	wantIdleRelease(t, r, true, "after the last run")
}

// If the last run's output arrives before completed, MaxIterations runs have been seen
// and completed finishes the schedule at once.
func TestAgyScheduleCompletedAfterLastOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, `"MaxIterations":1,`)
	agyIdleWake(tr, "WAKE_1")
	waitWakeNotice(t, ctx, r)
	wantIdleRelease(t, r, false, "after the run, before completed")
	tr.PushStdoutLine(agySchedStatus("tc-sched", "completed"))
	waitScheduleTaskState(t, ctx, r, "completed")
	wantIdleRelease(t, r, true, "after completed")
}

// A recurring schedule with no run limit never reports completed: it keeps the process
// however many times it fires (until the session closes).
func TestAgyScheduleWithoutLimitStaysPinned(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, "")
	for _, w := range []string{"WAKE_1", "WAKE_2", "WAKE_3"} {
		agyIdleWake(tr, w)
		waitWakeNotice(t, ctx, r)
		wantIdleRelease(t, r, false, "after "+w)
	}
	tasks, err := r.BackgroundTasks(ctx)
	if err != nil || len(tasks) != 1 || tasks[0].Kind != runtime.BgSchedule || tasks[0].State != "running" {
		t.Fatalf("BackgroundTasks = %+v, %v; want one running schedule", tasks, err)
	}
}

// A schedule tool call that failed scheduled nothing.
func TestAgyScheduleFailedReleases(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, `"MaxIterations":3,`)
	tr.PushStdoutLine(agySchedStatus("tc-sched", "failed"))
	waitScheduleTaskState(t, ctx, r, "failed")
	wantIdleRelease(t, r, true, "after the schedule failed")
}

// The schedule lives in the same agent process across a daemon Detach/Attach, so the
// tracking must survive in AdapterState.
func TestAgyScheduleSurvivesAttach(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, `"MaxIterations":1,`)
	st := r.State()
	_ = tr.Detach()
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := NewAgyAdapter().Attach(ctx, runtimetest.NewFakeHost(t), tr2, st)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { rev6StopRunner(tr2, r2) })
	wantIdleRelease(t, r2, false, "after Attach")

	tr2.PushStdoutLine(agySchedStatus("tc-sched", "completed"))
	agyIdleWake(tr2, "WAKE_1")
	waitScheduleTaskState(t, ctx, r2, "completed")
	wantIdleRelease(t, r2, true, "after the last run")
}

// completed inside a turn (the user had the agent kill the schedule) finishes it when
// that turn ends, with no further run expected.
func TestAgyScheduleCancelledInTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, "")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "cancel it"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"tool_call","toolCallId":"tc-kill","name":"manage_task","args":{"Action":"kill","TaskId":"` + agySchedSID + `/task-2"},"status":"in_progress","kind":"other","title":"Run manage_task"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-kill","name":"manage_task","status":"completed","kind":"other","title":"Run manage_task"}}}`)
	tr.PushStdoutLine(agySchedStatus("tc-sched", "completed"))
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	for _, ev := range evs {
		if bt, ok := ev.(runtime.BackgroundTaskEvent); ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State != "running" {
			t.Fatalf("schedule ended before the cancelling turn did: %+v", bt.Task)
		}
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	waitScheduleTaskState(t, ctx, r, "completed")
	wantIdleRelease(t, r, true, "after the cancelling turn")
}

// A schedule can finish outside a frame: a user Send flushes the last run's pending
// idle output. A checkpoint must follow, or an Attach from the last checkpoint would
// bring the finished schedule back and pin the process for good.
func TestAgyScheduleFinishedOffFrameIsCheckpointed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, "")
	tr.PushStdoutLine(agySchedStatus("tc-sched", "completed"))
	// The last run's text, with no usage_update yet: it stays buffered as idle output.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + agySchedSID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n\nWAKE_LAST"}}}}`)
	collectForWindow(r.Events(), 100*time.Millisecond)

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "next"}); err != nil {
		t.Fatal(err)
	}
	evs := collectForWindow(r.Events(), 150*time.Millisecond)
	ended := -1
	for i, ev := range evs {
		if bt, ok := ev.(runtime.BackgroundTaskEvent); ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == "completed" {
			ended = i
		}
	}
	if ended < 0 {
		t.Fatalf("schedule did not finish when the Send flushed its last output: %v", evs)
	}
	for _, ev := range evs[ended+1:] {
		if cp, ok := ev.(runtime.CheckpointEvent); ok && !strings.Contains(string(cp.State.AdapterState), `"schedules"`) {
			return
		}
	}
	t.Fatalf("no checkpoint without the schedule after it finished: %v", evs[ended:])
}

// When the agent process exits, a pending schedule is reported lost.
func TestAgyScheduleLostOnExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, r := agyScheduleTurn(t, ctx, `"MaxIterations":3,`)
	tr.PushExit(0, "")
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	closed := evs[len(evs)-1].(runtime.SessionClosedEvent)
	if len(closed.LostTasks) != 1 || closed.LostTasks[0].Kind != runtime.BgSchedule {
		t.Fatalf("LostTasks = %+v, want the pending schedule", closed.LostTasks)
	}
}

// Real agy recordings end to end.
func TestAgyScheduleRecorded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	t.Run("one_run", func(t *testing.T) {
		// MaxIterations=1: completed, then the run's output; then a user turn.
		rr := rev6StartRecorded(t, ctx, NewAgyAdapter(), "agy/14-wake-live.jsonl")
		rr.send(runtime.TurnInput{Text: "schedule a one-shot wake"})
		rr.untilTurnEnds(1)
		rr.until(func(ev runtime.Event) bool {
			bt, ok := ev.(runtime.BackgroundTaskEvent)
			return ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == "completed"
		})
		wantIdleRelease(t, rr.r, true, "after the only run")
	})

	t.Run("two_runs", func(t *testing.T) {
		// MaxIterations=2: WAKE_1, then completed (last run starts), then WAKE_2. The task
		// may end only after the second run's output.
		rr := rev6StartRecorded(t, ctx, NewAgyAdapter(), "agy/16-sched-two-runs-live.jsonl")
		rr.send(runtime.TurnInput{Text: "schedule two runs"})
		rr.untilTurnEnds(1)
		evs := rr.until(func(ev runtime.Event) bool {
			bt, ok := ev.(runtime.BackgroundTaskEvent)
			return ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == "completed"
		})
		wakes := 0
		for _, ev := range evs {
			if n, ok := ev.(runtime.NoticeEvent); ok && n.NoticeKind == "wakeup" {
				wakes++
			}
		}
		if wakes != 2 {
			t.Fatalf("schedule ended after %d wake outputs, want 2", wakes)
		}
		wantIdleRelease(t, rr.r, true, "after the second run")
	})

	t.Run("cancel", func(t *testing.T) {
		// Recurring cron with no limit, one run, then the user has agy cancel it:
		// manage_task kill, then completed for the schedule inside that turn.
		rr := rev6StartRecorded(t, ctx, NewAgyAdapter(), "agy/17-sched-cancel-live.jsonl")
		rr.send(runtime.TurnInput{Text: "schedule a recurring cron"})
		rr.untilTurnEnds(1)
		rr.until(func(ev runtime.Event) bool {
			n, ok := ev.(runtime.NoticeEvent)
			return ok && n.NoticeKind == "wakeup"
		})
		wantIdleRelease(t, rr.r, false, "recurring schedule after one run")
		rr.send(runtime.TurnInput{Text: "cancel the schedule"})
		evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		evs = append(evs, collectForWindow(rr.r.Events(), 100*time.Millisecond)...)
		var ended bool
		for _, ev := range evs {
			if bt, ok := ev.(runtime.BackgroundTaskEvent); ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == "completed" {
				ended = true
			}
		}
		if !ended {
			t.Fatalf("cancelled schedule still running: %v", evs)
		}
		wantIdleRelease(t, rr.r, true, "after the cancel turn")
	})

	t.Run("one_shot", func(t *testing.T) {
		// DurationSeconds=30 without IsDaemon: the creating turn stays open until the timer
		// fires; completed and the output both land inside it.
		rr := rev6StartRecorded(t, ctx, NewAgyAdapter(), "agy/18-sched-oneshot-live.jsonl")
		rr.send(runtime.TurnInput{Text: "wake once in 30 seconds"})
		evs := rr.until(func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		evs = append(evs, collectForWindow(rr.r.Events(), 100*time.Millisecond)...)
		var started, ended bool
		for _, ev := range evs {
			bt, ok := ev.(runtime.BackgroundTaskEvent)
			if !ok || bt.Task.Kind != runtime.BgSchedule {
				continue
			}
			switch bt.Task.State {
			case "running":
				started = true
				if !strings.Contains(bt.Task.Description, "in 30s") {
					t.Errorf("one-shot description = %q, want the delay", bt.Task.Description)
				}
			case "completed":
				ended = true
			}
		}
		if !started || !ended {
			t.Fatalf("one-shot schedule task started=%v ended=%v", started, ended)
		}
		wantIdleRelease(t, rr.r, true, "after the one-shot fired")
	})

	t.Run("runs_left", func(t *testing.T) {
		// MaxIterations=3, two runs recorded, no completed: still pinned.
		rr := rev6StartRecorded(t, ctx, NewAgyAdapter(), "agy/15-sched-recurring-live.jsonl")
		rr.send(runtime.TurnInput{Text: "schedule three runs"})
		rr.untilTurnEnds(1)
		for range 2 {
			rr.until(func(ev runtime.Event) bool {
				n, ok := ev.(runtime.NoticeEvent)
				return ok && n.NoticeKind == "wakeup"
			})
		}
		wantIdleRelease(t, rr.r, false, "after two of three runs")
	})
}

// --- Grok scheduler tasks (/loop, scheduler_create) ---

// Recorded (grok 1.0.77, testdata/grok/20-loop-*.jsonl).
const grokLoopCreated = `{"jsonrpc":"2.0","method":"_x.ai/scheduled_task_created","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"scheduled_task_created","task_id":"sched-1","prompt":"Report exactly one line: LOOP_TICK\n\nNo early stop condition.","human_schedule":"every 1 minute","next_fire_at":"2026-11-24T21:16:47.506026+00:00"},"_meta":{"x.ai/schedulerRevision":1}}}`

// A Grok scheduler task fires only while a grok process runs the session, so it keeps
// the process.
func TestGrokScheduledTaskBlocksIdleRelease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-grok-sched")
	wantIdleReleaseOK := func(step string) {
		t.Helper()
		if ok, reason := pendingWork(r); !ok {
			t.Fatalf("%s: CanIdleRelease() = false (%q)", step, reason)
		}
	}
	wantIdleReleaseOK("before any schedule")

	tr.PushStdoutLine(grokLoopCreated)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		e, ok := ev.(runtime.BackgroundTaskEvent)
		if !ok || e.Task.Kind != runtime.BgSchedule || e.Task.State != "running" {
			return false
		}
		if e.Task.Description != "every 1 minute: Report exactly one line: LOOP_TICK" {
			t.Errorf("description = %q", e.Task.Description)
		}
		return true
	})
	wantIdleRelease(t, r, false, "with a scheduler task")

	// A re-announce of the same task (grok does this on reopen) is not a second task.
	tr.PushStdoutLine(grokLoopCreated)
	time.Sleep(50 * time.Millisecond)
	tasks, _ := r.BackgroundTasks(ctx)
	if len(tasks) != 1 {
		t.Fatalf("BackgroundTasks = %+v, want one schedule", tasks)
	}

	// scheduler_delete (recorded): the task ends and the process may be released.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/scheduled_task_deleted","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"scheduled_task_deleted","task_id":"sched-1","reason":"deleted"}}}`)
	waitScheduleTaskState(t, ctx, r, "stopped")
	wantIdleReleaseOK("after scheduler_delete")
}

// A subagent's scheduler notification (child session) does not pin the main session.
func TestGrokScheduledTaskOtherSessionIgnored(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-grok-sched-child")
	tr.PushStdoutLine(strings.Replace(grokLoopCreated, `"sessionId":"grok-sess-1"`, `"sessionId":"child-1"`, 1))
	collectForWindow(r.Events(), 100*time.Millisecond)
	if ok, reason := pendingWork(r); !ok {
		t.Fatalf("CanIdleRelease() = false (%q) for another session's schedule", reason)
	}
}

func TestGrokScheduledTaskRecorded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	t.Run("live", func(t *testing.T) {
		// /loop 1m: scheduler_create, scheduled_task_created, two ticks (each a subagent,
		// then a subagent-completed- wake turn).
		rr := rev6StartRecorded(t, ctx, NewGrokAdapter(), "grok/20-loop-live.jsonl")
		rr.send(runtime.TurnInput{Text: "/loop 1m say LOOP_TICK"})
		evs := rr.until(func(ev runtime.Event) bool {
			te, ok := ev.(runtime.TurnEndedEvent)
			return ok && strings.Contains(te.NativeAnchor, "subagent-completed-01a20f6c-0675")
		})
		for _, ev := range evs {
			if raw, ok := ev.(runtime.RawEvent); ok && raw.Visible && strings.Contains(raw.RawType, "scheduled_task_") {
				t.Errorf("scheduler metadata reached the transcript: %s", raw.RawType)
			}
		}
		rr.drain(100 * time.Millisecond)
		wantIdleRelease(t, rr.r, false, "between ticks")
	})

	t.Run("reopen_load", func(t *testing.T) {
		// A new process loading the session: grok replays the creation (isReplay, skipped)
		// and re-announces the task live; it is tracked once and keeps the process.
		const sid = "01a20f6a-f723-7442-b290-35f687fd0f9c"
		tr := loadFixtureTransport(t, "grok/20-loop-load.jsonl")
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-loop-load"}, nil
		}
		r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-loop", Cwd: "/home/me/proj", ResumeNativeID: sid})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { rev6StopRunner(tr, r) })
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			bt, ok := ev.(runtime.BackgroundTaskEvent)
			return ok && bt.Task.Kind == runtime.BgSchedule && bt.Task.State == "running"
		})
		// The recording goes on with the ticks the process ran after the load; wait for
		// the last one to end instead of a fixed window, which a slow machine outruns.
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			te, ok := ev.(runtime.TurnEndedEvent)
			return ok && strings.Contains(te.NativeAnchor, "subagent-completed-01a20f6d-f9ce")
		})
		collectForWindow(r.Events(), 100*time.Millisecond)
		tasks, _ := r.BackgroundTasks(ctx)
		var schedules int
		for _, task := range tasks {
			if task.Kind == runtime.BgSchedule {
				schedules++
			}
		}
		if schedules != 1 {
			t.Fatalf("BackgroundTasks = %+v, want exactly one schedule", tasks)
		}
		wantIdleRelease(t, r, false, "after reopen")
	})
}

// A background command killed with its grok process is reported by the next process
// as completed with signal "session_restart": it ended, it did not finish.
func TestGrokBackgroundTaskKilledByRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const sid = "01a20f6a-f723-7f82-af6c-4df23f5b4aa4"
	tr := loadFixtureTransport(t, "grok/21-bg-after-resume.jsonl")
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-bg-restart"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-bg", Cwd: "/home/me/proj", ResumeNativeID: sid})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		bt, ok := ev.(runtime.BackgroundTaskEvent)
		return ok && bt.Task.Kind == runtime.BgShell
	})
	bt := evs[len(evs)-1].(runtime.BackgroundTaskEvent)
	if bt.Task.State != "stopped" || !bt.Task.IsError || !strings.Contains(bt.Task.Summary, "session_restart") {
		t.Fatalf("killed background task = %+v, want stopped/IsError with the signal", bt.Task)
	}
}

// Round-7 low 17: the schedule's tool call is not failed as "interrupted" when the
// creating turn ends (history shows it completed): it stays open, detached from the
// turn, until the agent's own completed status.
func TestAgyScheduleToolOutlivesItsTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-agy-sched-tool")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "schedule it"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(agySchedToolCall("tc-sched", `"MaxIterations":1,`))
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, collectForWindow(r.Events(), 50*time.Millisecond)...)
	for _, ev := range evs {
		if tc, ok := ev.(runtime.ToolCompletedEvent); ok && tc.ToolUseID == "tc-sched" {
			t.Fatalf("schedule tool closed with its turn: %+v", tc)
		}
	}
	tr.PushStdoutLine(agySchedStatus("tc-sched", "completed"))
	var done runtime.ToolCompletedEvent
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		tc, ok := ev.(runtime.ToolCompletedEvent)
		if ok && tc.ToolUseID == "tc-sched" {
			done = tc
		}
		return ok && tc.ToolUseID == "tc-sched"
	})
	if done.IsError || done.TurnID != "" {
		t.Fatalf("schedule tool completion = %+v, want a success outside any turn", done)
	}
}
