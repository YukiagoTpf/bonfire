package claude

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regressions for the sixth review round (TestR6* are the reviewer's reproductions).

// bgChild: main turn runs foreground subagent X; X launches background agent Y; Y runs
// Read ysub (forwarded? no: Y is depth 2, so its calls are never forwarded in 2.1.325; it
// is kept as in the author's test), a foreground command ysh and asks for a card.
// X ends. Then Y ends later, after the main turn: does everything under Y end with it?
func TestR6BgChildEndsLater(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_x","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_x","name":"Agent","input":{"prompt":"x"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"tx","task_type":"local_agent","is_backgrounded":false,"spawn_depth":1,"tool_use_id":"toolu_x"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_x","message":{"id":"msg_y","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_y","name":"Agent","input":{"prompt":"y","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"ty","task_type":"local_agent","is_backgrounded":true,"spawn_depth":2,"parent_task_id":"tx","tool_use_id":"toolu_y"}`)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_x","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_y","content":"Async agent launched"}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"ysh","task_type":"local_bash","is_backgrounded":false,"owned_by_subagent":true,"parent_task_id":"ty","tool_use_id":"toolu_ysh"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-y","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_ysh2","agent_id":"ty"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	t.Logf("Y's card SurvivesTurnEnd=%v", op.SurvivesTurnEnd)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"tx","status":"completed","summary":"x","tool_use_id":"toolu_x"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_x","content":"done"}]}}`)
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	if len(end.RetainedInteractionIDs) != 1 {
		t.Errorf("Y's card not retained at the main turn end: %v", end.RetainedInteractionIDs)
	}
	if ok, why := r.CanIdleRelease(); ok {
		t.Error("idle release allowed while Y runs")
	} else {
		t.Logf("not idle: %s", why)
	}
	// Y ends.
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"ty","patch":{"status":"completed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"ty","status":"completed","summary":"y","tool_use_id":"toolu_y"}`)
	s := lastState(t, ctx, r, tr)
	if len(s.Pending) != 0 || len(s.Tasks) != 0 || len(s.Tools) != 0 {
		t.Errorf("after Y's notification: cards %d tasks %v tools %v", len(s.Pending), s.TaskOrder, s.Tools)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("not idle after everything ended: %s", why)
	}
}

// A subagent whose place is unknown (task_started names a call never seen and no
// parent_task_id) asks; the main turn ends; the CLI is no longer waiting on that agent
// (it ended with the turn), but its own task_notification never comes. Nothing closes
// the card, and the process can never be idle-released.
func TestR6UnknownPlaceCardWithoutNotification(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"n9","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_unseen"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-u","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_usub","agent_id":"n9"}}`)
	until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	for i := 0; i < 3; i++ {
		pushTurn(t, ctx, r, tr, fmt.Sprintf("next %d", i))
		tr.PushStdoutLine(resultLine)
		until[runtime.TurnEndedEvent](t, ctx, r, nil)
	}
	s := lastState(t, ctx, r, tr)
	ok, why := r.CanIdleRelease()
	t.Logf("after 3 more turns: cards %d tasks %v idle %v %s", len(s.Pending), s.TaskOrder, ok, why)
	if !ok {
		t.Errorf("card of an agent with unknown place blocks idle release forever (%s)", why)
	}
}

// Same, but the agent's own notification arrives after the turn: the card closes.
func TestR6UnknownPlaceCardClosedByOwnNotification(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"n9","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_unseen"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-u","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_usub","agent_id":"n9"}}`)
	until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"n9","status":"stopped","tool_use_id":"toolu_unseen"}`)
	s := lastState(t, ctx, r, tr)
	if ok, why := r.CanIdleRelease(); !ok || len(s.Pending) != 0 {
		t.Errorf("own notification did not close the card: %s, %d cards, tasks %v", why, len(s.Pending), s.TaskOrder)
	}
}

// Settled across Attach: turn 1 ends 40 calls; Attach; during turn 2 a late result for
// turn 1's oldest is still dropped; after turn 2 the list is bounded.
func TestR6SettledPrevAcrossAttach(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	ad, host, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "turn 1")
	var blocks []string
	for i := 0; i < maxSettled+8; i++ {
		blocks = append(blocks, fmt.Sprintf(`{"type":"tool_use","id":"toolu_1_%02d","name":"Read","input":{"file_path":"/home/me/project/f%d"}}`, i, i))
	}
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_1","role":"assistant","model":"claude-haiku-5-5","content":[` + strings.Join(blocks, ",") + `]}}`)
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	st := cps[len(cps)-1].State
	t.Logf("before Attach: settled %d prev %d", len(adapterState(t, st).Settled), adapterState(t, st).SettledPrev)
	_ = tr.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())
	tr2 := tr.ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	pushTurn(t, ctx, r2, tr2, "turn 2")
	tr2.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1_00","is_error":true,"content":"interrupted"}]}}`)
	tr2.PushStdoutLine(resultLine)
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r2, nil)) {
		if c.ToolUseID == "toolu_1_00" {
			t.Error("late result after Attach completed a call again")
		}
	}
	s := lastState(t, ctx, r2, tr2)
	t.Logf("after turn 2: settled %d prev %d", len(s.Settled), s.SettledPrev)
	if len(s.Settled) > maxSettled {
		t.Errorf("settled list not bounded after Attach: %d", len(s.Settled))
	}
}

// Close with a ctx that is already over while a turn runs: the interrupt cannot be
// written, but the input is closed all the same; the turn runs on with no input.
func TestR6CloseExpiredCtxBeforeInterrupt(t *testing.T) {
	ctx, r, tr := busyForClose(t, map[string]func(map[string]any) []string{"interrupt": success(`{"still_queued":[]}`)})
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	n0 := len(tr.Writes())
	err := r.Close(cctx, false)
	var ints int
	for _, w := range tr.Writes()[n0:] {
		if strings.Contains(string(w), `"interrupt"`) {
			ints++
		}
	}
	t.Logf("Close(expired ctx): err %v; interrupt writes %d; stdin closed %v", err, ints, tr.StdinClosed())
	if ints == 0 && tr.StdinClosed() {
		t.Log("input closed although the interrupt never reached the CLI: the turn goes on to its end without input (pending permission requests fail)")
	}
	_ = time.Second
	// A ctx already ended does nothing.
	if !errors.Is(err, context.Canceled) || ints != 0 || tr.StdinClosed() || adapterState(t, r.State()).Closing {
		t.Errorf("Close with an expired ctx: err %v, interrupts %d, stdin closed %v", err, ints, tr.StdinClosed())
	}
}

// A foreground subagent's notification comes before its own Agent call's result
// (recorded: 13-tasks lines 57-58, testdata subagent_background). The result, the
// subagent's final report, must reach the stream unchanged.
func TestR6SubagentReportAfterNotification(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_a","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"prompt":"a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"ta","task_type":"local_agent","is_backgrounded":false,"spawn_depth":1,"tool_use_id":"toolu_a"}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"ta","status":"completed","summary":"a","tool_use_id":"toolu_a"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_a","content":"[Subagent hand-back] final report"}]}}`)
	tr.PushStdoutLine(resultLine)
	var got []string
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		if c.ToolUseID == "toolu_a" {
			got = append(got, c.Output)
		}
	}
	if len(got) != 1 || !strings.Contains(got[0], "final report") {
		t.Errorf("subagent's report: %q", got)
	}
}

// A background child that already finished (task_updated) when its launcher's
// notification comes still gets its own notification reported afterwards.
func TestR6FinishedBgChildNotificationKept(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_x","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_x","name":"Agent","input":{"prompt":"x"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"tx","task_type":"local_agent","is_backgrounded":false,"spawn_depth":1,"tool_use_id":"toolu_x"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_x","message":{"id":"msg_y","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_y","name":"Agent","input":{"prompt":"y","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"ty","task_type":"local_agent","is_backgrounded":true,"spawn_depth":2,"parent_task_id":"tx","tool_use_id":"toolu_y"}`)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_x","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_y","content":"Async agent launched"}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"ty","patch":{"status":"completed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"tx","status":"completed","summary":"x","tool_use_id":"toolu_x"}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"ty","status":"completed","summary":"y done","tool_use_id":"toolu_y"}`)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	evs := until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })
	ok := false
	for _, b := range find[runtime.BackgroundTaskEvent](evs) {
		ok = ok || b.Task.TaskID == "ty" && b.Task.State == "completed" && b.Task.Summary == "y done"
	}
	if !ok {
		t.Error("background child's own notification not reported")
	}
}

// Close with an expired ctx does nothing, a forced one included.
func TestForcedCloseExpiredCtx(t *testing.T) {
	ctx, r, tr := busyForClose(t, nil)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.Close(cctx, true); !errors.Is(err, context.Canceled) {
		t.Errorf("forced Close with an expired ctx: %v", err)
	}
	if term, _ := tr.Terminated(); term || adapterState(t, r.State()).Forced {
		t.Error("forced Close with an expired ctx stopped the process")
	}
}

// The interrupt could not be written: the input stays open (the turn would run on
// without it) and Close fails, leaving no intent behind.
func TestCloseKeepsInputWhenInterruptFails(t *testing.T) {
	ctx := ctx5(t)
	fw := &failingWrites{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, fw)
	pushTurn(t, ctx, r, fw.ReplayTransport, "go")
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	fw.fail.Store(true)
	if err := r.Close(ctx, false); err == nil {
		t.Error("Close succeeded although the interrupt was not written")
	}
	fw.fail.Store(false)
	if fw.StdinClosed() {
		t.Error("input closed while the turn runs on")
	}
	if term, _ := fw.Terminated(); term {
		t.Error("process stopped after a failed interrupt")
	}
	fw.PushStdoutLine(resultLine)
	fw.PushExit(1, "")
	evs := runtimetest.DrainAll(t, ctx, r.Events())
	if closed := evs[len(evs)-1].(runtime.SessionClosedEvent); closed.Reason != runtime.CloseCrashed {
		t.Errorf("exit after a failed Close reported as %s", closed.Reason)
	}
}

// A card of a subagent whose place is unknown stays while background work runs (a
// workflow may be its launcher), however many turns end.
func TestUnknownPlaceCardKeptWhileBackgroundWorkRuns(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_w","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_wf","name":"Workflow","input":{}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"wf1","task_type":"local_workflow","tool_use_id":"toolu_wf"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_wf","content":"Workflow launched"}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"n9","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_unseen"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-u","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_usub","agent_id":"n9"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	for i := 0; i < 2; i++ {
		pushTurn(t, ctx, r, tr, fmt.Sprintf("next %d", i))
		tr.PushStdoutLine(resultLine)
		evs = append(evs, until[runtime.TurnEndedEvent](t, ctx, r, nil)...)
	}
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		if cl.ID == op.ID {
			t.Errorf("card closed (%s) while the workflow still runs", cl.Reason)
		}
	}
	// The workflow ends; the next turn end lets the card go.
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"wf1","status":"completed","summary":"w","tool_use_id":"toolu_wf"}`)
	pushTurn(t, ctx, r, tr, "last")
	tr.PushStdoutLine(resultLine)
	closed := false
	for _, cl := range find[runtime.InteractionClosedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		closed = closed || cl.ID == op.ID && cl.Reason == runtime.IxExpired
	}
	if ok, why := r.CanIdleRelease(); !closed || !ok {
		t.Errorf("card after the workflow ended: closed %v, idle %v (%s)", closed, ok, why)
	}
}

// A background agent that finished (task_updated) but whose notification has not come
// yet when the main turn ends: its calls are background work, ended by that
// notification, not by the main turn.
func TestFinishedBackgroundAgentCallsWaitForItsNotification(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_b","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"prompt":"x","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"b1","task_type":"local_agent","is_backgrounded":true,"spawn_depth":1,"tool_use_id":"toolu_bg"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":"Async agent launched"}]}}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_bg","message":{"id":"msg_bs","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_bsub","name":"Read","input":{"file_path":"/home/me/project/a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"status":"completed"}}`)
	tr.PushStdoutLine(resultLine)
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		if c.ToolUseID == "toolu_bsub" {
			t.Error("a background agent's call ended with the main turn")
		}
	}
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"b1","status":"completed","summary":"x","tool_use_id":"toolu_bg"}`)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	n := 0
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })) {
		if c.ToolUseID == "toolu_bsub" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("background agent's call at its notification: %d completions", n)
	}
}

// Fewer than maxSettled calls ended: they are kept past the next turn too, so a result
// that comes two turns later is still not a second completion.
func TestSettledKeepsLastFew(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "turn 1")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_1","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_f1","name":"Read","input":{"file_path":"/home/me/project/a"}}]}}`)
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	for i := 2; i <= 3; i++ {
		pushTurn(t, ctx, r, tr, fmt.Sprintf("turn %d", i))
		tr.PushStdoutLine(resultLine)
		until[runtime.TurnEndedEvent](t, ctx, r, nil)
	}
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_f1","is_error":true,"content":"interrupted"}]}}`)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })) {
		if c.ToolUseID == "toolu_f1" {
			t.Error("late result two turns on completed the call again")
		}
	}
}
