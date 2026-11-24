package claude

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regressions for the fifth review round (TestR5* are the reviewer's reproductions).

// lastState returns the adapter state at a checkpoint taken after everything pushed so far.
func lastState(t *testing.T, ctx context.Context, r runtime.Runner, tr *runtimetest.ReplayTransport) sessState {
	t.Helper()
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	return adapterState(t, cps[len(cps)-1].State)
}

// bgWithNested: main turn launches background agent b1; b1 runs a foreground nested
// agent n1, which runs Bash toolu_nsub. Returns after the main turn ended.
func bgWithNested(t *testing.T, ctx context.Context) (runtime.Runner, *runtimetest.ReplayTransport) {
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_b","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"prompt":"x","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"b1","task_type":"local_agent","is_backgrounded":true,"tool_use_id":"toolu_bg"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":"Async agent launched"}]}}`)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_bg","message":{"id":"msg_n","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_nested","name":"Agent","input":{"prompt":"y"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"n1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_nested"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_nested","message":{"id":"msg_ns","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_nsub","name":"Bash","input":{"command":"sleep 100"}}]}}`)
	return r, tr
}

// The user stops background agent b1. The nested Agent call returns first (aborted),
// then b1's notification. n1 sends no notification of its own: toolu_nsub is two levels
// below b1's root through a closed call, so b1's notification does not reach it, and
// no later turn end does either.
func TestR5StoppedBgAgentNestedToolLeftOpen(t *testing.T) {
	ctx := ctx5(t)
	r, tr := bgWithNested(t, ctx)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_bg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_nested","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"status":"killed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"b1","status":"stopped","tool_use_id":"toolu_bg"}`)
	evs := until[runtime.BackgroundTaskEvent](t, ctx, r, func(e runtime.BackgroundTaskEvent) bool { return e.Task.State == "stopped" })
	settled := false
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		settled = settled || c.ToolUseID == "toolu_nsub"
	}
	// Two more main turns.
	for i := 0; i < 2; i++ {
		pushTurn(t, ctx, r, tr, fmt.Sprintf("next %d", i))
		tr.PushStdoutLine(resultLine)
		for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
			settled = settled || c.ToolUseID == "toolu_nsub"
		}
	}
	s := lastState(t, ctx, r, tr)
	t.Logf("settled=%v open tools=%v tasks=%v", settled, s.Tools, s.TaskOrder)
	if !settled || s.Tools["toolu_nsub"] != nil {
		t.Errorf("stopped background agent's nested command never ends (settled=%v, open=%v)", settled, s.Tools)
	}
}

// Same, but n1 does send its own notification: then the command ends.
func TestR5StoppedBgAgentNestedToolWithOwnNotification(t *testing.T) {
	ctx := ctx5(t)
	r, tr := bgWithNested(t, ctx)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_bg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_nested","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"b1","status":"stopped","tool_use_id":"toolu_bg"}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"n1","status":"stopped","tool_use_id":"toolu_nested"}`)
	s := lastState(t, ctx, r, tr)
	if s.Tools["toolu_nsub"] != nil {
		t.Errorf("nested command open after its own agent's notification: %v", s.Tools)
	}
}

// More than maxSettled calls ended by the runner at one turn end: a late result for the
// oldest is reported as a second completion.
func TestR5SettledOverflowSecondCompletion(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	var blocks []string
	for i := 0; i < maxSettled+2; i++ {
		blocks = append(blocks, fmt.Sprintf(`{"type":"tool_use","id":"toolu_p%02d","name":"Read","input":{"file_path":"/home/me/project/f%d"}}`, i, i))
	}
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_p","role":"assistant","model":"claude-haiku-5-5","content":[` + strings.Join(blocks, ",") + `]}}`)
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	first := 0
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		if c.ToolUseID == "toolu_p00" {
			first++
		}
	}
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_p00","is_error":true,"content":"interrupted"}]}}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_p33","is_error":true,"content":"interrupted"}]}}`)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	evs := until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })
	late := map[string]int{}
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		late[c.ToolUseID]++
	}
	t.Logf("first completions of p00 at turn end: %d; late completions: %v", first, late)
	if late["toolu_p00"] != 0 {
		t.Errorf("a late result for a call the runner already ended (oldest of %d) became a second completion", maxSettled+2)
	}
}

// --- Close ---

// busyForClose opens a session with a running turn and keeps its events drained.
func busyForClose(t *testing.T, extra map[string]func(map[string]any) []string) (context.Context, runtime.Runner, *runtimetest.ReplayTransport) {
	ctx := ctx5(t)
	sc := manualScenario(extra)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	go func() {
		for range r.Events() {
		}
	}()
	return ctx, r, tr
}

// Detach while Close waits for the interrupt: Close returns, never closes input or
// terminates.
func TestR5CloseDetachDuringInterrupt(t *testing.T) {
	ctx, r, tr := busyForClose(t, nil)
	done := make(chan error, 1)
	go func() { done <- r.Close(ctx, false) }()
	time.Sleep(100 * time.Millisecond)
	_ = tr.Detach()
	select {
	case err := <-done:
		term, _ := tr.Terminated()
		t.Logf("Close after detach: %v; stdin closed %v; terminated %v", err, tr.StdinClosed(), term)
		if tr.StdinClosed() || term {
			t.Error("Close touched a process it no longer owns")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return after detach")
	}
}

// The caller's context ends while Close waits for the interrupt.
func TestR5CloseCtxEndsDuringInterrupt(t *testing.T) {
	ctx, r, tr := busyForClose(t, nil)
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- r.Close(cctx, false) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	err := <-done
	term, _ := tr.Terminated()
	t.Logf("Close with ended ctx: %v; stdin closed %v; terminated %v; state closing %v", err, tr.StdinClosed(), term, adapterState(t, r.State()).Closing)
	// ctx only bounds the waits: the input is closed and the intent saved all the same.
	if !errors.Is(err, context.Canceled) || !tr.StdinClosed() || term || !adapterState(t, r.State()).Closing {
		t.Errorf("Close with a cancelled ctx: err %v, stdin closed %v, terminated %v", err, tr.StdinClosed(), term)
	}
}

// The interrupt is taken, but the turn takes longer to settle than the caller's
// deadline: Close returns the deadline error without ever closing stdin, so the CLI
// (idle once the turn settles) keeps running.
func TestR5CloseShortDeadlineNeverClosesStdin(t *testing.T) {
	ctx, r, tr := busyForClose(t, map[string]func(map[string]any) []string{"interrupt": success(`{}`)})
	cctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	err := r.Close(cctx, false)
	// The turn does settle a moment later.
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_streaming","session_id":"` + fixtureSession + `"}`)
	time.Sleep(200 * time.Millisecond)
	term, _ := tr.Terminated()
	t.Logf("Close: %v; stdin closed %v; terminated %v", err, tr.StdinClosed(), term)
	if !tr.StdinClosed() && !term {
		t.Errorf("graceful Close with a %v deadline left the process running with its input open (err %v)", 300*time.Millisecond, err)
	}
}

// The process exits on its own while Close waits for the interrupt.
func TestR5CloseExitDuringInterrupt(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	evc := make(chan []runtime.Event, 1)
	go func() { evc <- runtimetest.DrainAll(t, ctx, r.Events()) }()
	done := make(chan error, 1)
	go func() { done <- r.Close(ctx, false) }()
	time.Sleep(100 * time.Millisecond)
	tr.PushExit(1, "")
	err := <-done
	evs := <-evc
	closed := evs[len(evs)-1].(runtime.SessionClosedEvent)
	te := find[runtime.TurnEndedEvent](evs)
	t.Logf("Close: %v; stdin closed %v; reason %s; turn %v", err, tr.StdinClosed(), closed.Reason, te[len(te)-1].Status)
	// The exit is the close asked for; nothing is left to close.
	if err != nil || tr.StdinClosed() || closed.Reason != runtime.CloseNormal {
		t.Errorf("exit during Close: err %v, stdin closed %v, reason %s", err, tr.StdinClosed(), closed.Reason)
	}
}

// --- cache key and token ---

// A launcher env with a token: no file the adapter writes carries the value, in its
// name or contents.
func TestR5TokenNotInAdapterFiles(t *testing.T) {
	const secret = "sk-ant-SECRET-0123456789abcdef"
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	sc := manualScenario(nil)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: sc.Transport, HolderID: "holder-x"}, nil
	}
	req := defaultReq()
	req.Launcher.Env = map[string]string{"ANTHROPIC_AUTH_TOKEN": secret, "ANTHROPIC_BASE_URL": "https://gw.example.com"}
	r, err := ad.Open(ctx, host, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sc.Transport.Detach() })
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"system","subtype":"init","session_id":"` + fixtureSession + `","capabilities":["msg_lifecycle_v1"],"slash_commands":["compact","x"]}`)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	n := 0
	_ = filepath.WalkDir(host.StateDir(), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		n++
		b, _ := os.ReadFile(p)
		if strings.Contains(p, secret) || strings.Contains(string(b), secret) || strings.Contains(p, "gw.example") || strings.Contains(string(b), "gw.example") {
			t.Errorf("token or gateway in %s", p)
		}
		return nil
	})
	t.Logf("%d files checked under the state dir", n)
	if strings.Contains(string(r.State().AdapterState), secret) {
		t.Error("token in AdapterState")
	}
	if r.State().Launcher.Env["ANTHROPIC_AUTH_TOKEN"] == secret {
		t.Log("note: RunnerState.Launcher.Env carries the token (persisted by RuntimeEnv, per contract)")
	}
}

// Main turn: foreground subagent f1 runs a nested foreground subagent g1, which runs
// Bash. The user stops f1 alone (per-task stop): g1's Agent call returns first, then
// f1's notification; g1 sends none. The main turn goes on and ends. The Bash call is
// below f1's root through g1's closed call, and f1's task record is gone after its
// notification, so neither the notification nor any turn end reaches it.
func TestR5StoppedFgSubagentNestedToolLeftOpen(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_f","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"prompt":"a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"f1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_fg","message":{"id":"msg_g","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_g","name":"Agent","input":{"prompt":"b"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"g1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_g"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_g","message":{"id":"msg_gs","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_gsub","name":"Bash","input":{"command":"sleep 100"}}]}}`)
	// stop_task f1
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_fg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_g","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"f1","patch":{"status":"killed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"f1","status":"stopped","tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg","is_error":true,"content":"Agent stopped by the user"}]}}`)
	tr.PushStdoutLine(resultLine)
	settled := false
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		settled = settled || c.ToolUseID == "toolu_gsub"
	}
	pushTurn(t, ctx, r, tr, "next")
	tr.PushStdoutLine(resultLine)
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		settled = settled || c.ToolUseID == "toolu_gsub"
	}
	s := lastState(t, ctx, r, tr)
	t.Logf("settled=%v open=%v tasks=%v", settled, s.Tools, s.TaskOrder)
	if !settled || s.Tools["toolu_gsub"] != nil {
		t.Errorf("nested command of a stopped foreground subagent never ends (settled=%v, open=%v)", settled, s.Tools)
	}
}

// Control: the same nesting interrupted as a whole (no per-task stop): the turn end
// settles the nested command through both closed Agent calls.
func TestR5InterruptedNestedFgSubagentSettles(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_f","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"prompt":"a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"f1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_fg","message":{"id":"msg_g","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_g","name":"Agent","input":{"prompt":"b"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"g1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_g"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_g","message":{"id":"msg_gs","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_gsub","name":"Bash","input":{"command":"sleep 100"}}]}}`)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_fg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_g","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	settled := false
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		settled = settled || c.ToolUseID == "toolu_gsub"
	}
	if !settled {
		t.Error("nested command left open at the interrupted turn's end")
	}
}

// Across Attach: the Settled list and a task's parent come back from the checkpoint.
func TestR5SettledAndTaskParentAcrossAttach(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	ad, host, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_f","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"prompt":"a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"f1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_fg","message":{"id":"msg_fs","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fsub","name":"Bash","input":{"command":"sleep 100"}}]}}`)
	seq := tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	st := cps[len(cps)-1].State
	_ = tr.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())
	tr2 := tr.ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	n := 0
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r2, nil)) {
		if c.ToolUseID == "toolu_fsub" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("subagent command at the turn end after Attach: %d completions", n)
	}
	seq = tr2.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_fg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fsub","is_error":true,"content":"late"}]}}`)
	cps = find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r2, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	st2 := cps[len(cps)-1].State
	_ = tr2.Detach()
	evs := runtimetest.DrainAll(t, ctx, r2.Events())
	tr3 := tr2.ResumeFrom(st2.LastSeq)
	t.Cleanup(func() { _ = tr3.Detach() })
	r3, err := ad.Attach(ctx, host, tr3, st2)
	if err != nil {
		t.Fatal(err)
	}
	tr3.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_fg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fsub","is_error":true,"content":"late again"}]}}`)
	seq = tr3.PushStdoutLine(`{"type":"keep_alive"}`)
	evs = append(evs, until[runtime.CheckpointEvent](t, ctx, r3, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })...)
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_fsub" {
			t.Errorf("late result after Attach reported again: %+v", c)
		}
	}
}

// A foreground subagent whose own Agent call this runner never saw (started by work
// whose messages are not in the stream, e.g. a background agent) asks while a main
// turn runs. Its Agent call is "never seen here", so its card should outlive the main
// turn; the task path in ownedByTurnLocked finds the task by that very call and, with
// no parent recorded, takes it for a top-level subagent of the main turn.
func TestR5UnseenAgentCallCardExpires(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"n9","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_unseen"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-u","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_usub","agent_id":"n9"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	t.Logf("opened SurvivesTurnEnd=%v; closed=%v; retained=%v", op.SurvivesTurnEnd, find[runtime.InteractionClosedEvent](evs), end.RetainedInteractionIDs)
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		if cl.ID == op.ID {
			t.Errorf("card of a subagent whose Agent call was never seen closed at the main turn end (%s); the CLI still waits on cr-u", cl.Reason)
		}
	}
}

// nestedAgents starts the shapes Claude Code 2.1.325 sends for nested foreground
// subagents (recorded): A is a top-level subagent whose messages are forwarded, so its
// Agent call to B is seen; B's own calls are not, and show only as tasks naming their
// launcher (parent_task_id) and as permission requests naming B.
func nestedAgents(t *testing.T, ctx context.Context) (runtime.Runner, *runtimetest.ReplayTransport, runtime.InteractionOpenedEvent) {
	t.Helper()
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_a","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"prompt":"a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"ta","task_type":"local_agent","is_backgrounded":false,"spawn_depth":1,"subagent_type":"general-purpose","tool_use_id":"toolu_a"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_a","message":{"id":"msg_b","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_b","name":"Agent","input":{"prompt":"b"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"tb","task_type":"local_agent","is_backgrounded":false,"spawn_depth":2,"parent_task_id":"ta","subagent_type":"general-purpose","tool_use_id":"toolu_b"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-b","request":{"subtype":"can_use_tool","tool_name":"Bash","display_name":"Bash","input":{"command":"sleep 90"},"tool_use_id":"toolu_bsh","agent_id":"tb"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"bsh","task_type":"local_bash","is_backgrounded":false,"owned_by_subagent":true,"parent_task_id":"tb","tool_use_id":"toolu_bsh"}`)
	return r, tr, op
}

// A subagent launched by a nested one (its Agent call never forwarded) is placed through
// parent_task_id: its card ends with the main turn it belongs to.
func TestNestedSubagentPlacedByParentTask(t *testing.T) {
	ctx := ctx5(t)
	r, tr, _ := nestedAgents(t, ctx)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"tc","task_type":"local_agent","is_backgrounded":false,"spawn_depth":3,"parent_task_id":"tb","tool_use_id":"toolu_c"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-c","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_csub","agent_id":"tc"}}`)
	opc := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if opc.SurvivesTurnEnd {
		t.Error("card of a subagent under the main turn marked as outliving it")
	}
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	closed := false
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		closed = closed || cl.ID == opc.ID && cl.Reason == runtime.IxExpired
	}
	if end := find[runtime.TurnEndedEvent](evs)[0]; !closed || slices.Contains(end.RetainedInteractionIDs, opc.ID) {
		t.Errorf("card of the depth-3 subagent not expired with the main turn (retained %v)", end.RetainedInteractionIDs)
	}
	if s := lastState(t, ctx, r, tr); len(s.Tools) != 0 || len(s.Tasks) != 0 {
		t.Errorf("left after the turn: tools %v, tasks %v", s.Tools, s.TaskOrder)
	}
}

// Stopping A alone, in the order 2.1.325 sends it (recorded): A's notification, the
// nested command's and B's notifications, then the results of B's and A's Agent calls.
// B's card and call end once, at A's notification; the later lines change nothing.
func TestStoppedNestedSubagentAsRecorded(t *testing.T) {
	ctx := ctx5(t)
	r, tr, op := nestedAgents(t, ctx)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"ta","patch":{"status":"killed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"ta","status":"stopped","summary":"a","tool_use_id":"toolu_a"}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"bsh","status":"stopped","summary":"sleep","tool_use_id":"toolu_bsh"}`)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_a","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_b","is_error":true,"content":"The user doesn't want to proceed with this tool use."}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"tb","patch":{"status":"killed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"tb","status":"stopped","summary":"b","tool_use_id":"toolu_b"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_a","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	done := map[string]int{}
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		done[c.ToolUseID]++
	}
	cards := 0
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		if cl.ID == op.ID {
			cards++
		}
	}
	if done["toolu_a"] != 1 || done["toolu_b"] != 1 || cards != 1 {
		t.Errorf("completions %v, B's card closed %d times", done, cards)
	}
	if s := lastState(t, ctx, r, tr); len(s.Tools) != 0 || len(s.Tasks) != 0 || len(s.Pending) != 0 {
		t.Errorf("left after the turn: tools %v, tasks %v, cards %d", s.Tools, s.TaskOrder, len(s.Pending))
	}
}

// If the nested subagent's own notification never comes, its card still ends with the
// subagent that launched it.
func TestStoppedSubagentEndsNestedCard(t *testing.T) {
	ctx := ctx5(t)
	r, tr, op := nestedAgents(t, ctx)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"ta","status":"stopped","summary":"a","tool_use_id":"toolu_a"}`)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	evs := until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })
	closed := find[runtime.InteractionClosedEvent](evs)
	if len(closed) != 1 || closed[0].ID != op.ID || closed[0].Reason != runtime.IxExpired {
		t.Errorf("nested subagent's card at its launcher's notification: %+v", closed)
	}
	if s := lastState(t, ctx, r, tr); s.Tasks["tb"] != nil || s.Tasks["bsh"] != nil {
		t.Errorf("nested tasks kept after their launcher ended: %v", s.TaskOrder)
	}
}

// Calls ended by the runner are remembered through the next turn, then only the last
// maxSettled: a late result within a turn is dropped, and the list stays bounded.
func TestSettledKeptThroughNextTurn(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	turn := func(n int) {
		pushTurn(t, ctx, r, tr, fmt.Sprintf("turn %d", n))
		var blocks []string
		for i := 0; i < maxSettled+8; i++ {
			blocks = append(blocks, fmt.Sprintf(`{"type":"tool_use","id":"toolu_%d_%02d","name":"Read","input":{"file_path":"/home/me/project/f%d"}}`, n, i, i))
		}
		tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_` + fmt.Sprint(n) + `","role":"assistant","model":"claude-haiku-5-5","content":[` + strings.Join(blocks, ",") + `]}}`)
		tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
		until[runtime.TurnEndedEvent](t, ctx, r, nil)
	}
	turn(1)
	turn(2)
	// During turn 3, a late result for turn 2's oldest call is still recognised.
	pushTurn(t, ctx, r, tr, "turn 3")
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2_00","is_error":true,"content":"interrupted"}]}}`)
	tr.PushStdoutLine(resultLine)
	for _, c := range find[runtime.ToolCompletedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)) {
		if c.ToolUseID == "toolu_2_00" {
			t.Error("late result for a call ended in the previous turn completed it again")
		}
	}
	if s := lastState(t, ctx, r, tr); len(s.Settled) > maxSettled+8 {
		t.Errorf("settled list grows: %d entries after three turns", len(s.Settled))
	}
}

// A foreground subagent that launched a background agent ends: the background agent
// goes on, with its calls, its commands and its cards.
func TestStoppedSubagentLeavesItsBackgroundChild(t *testing.T) {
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
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_y","message":{"id":"msg_ys","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_ysub","name":"Read","input":{"file_path":"/home/me/project/a"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"ysh","task_type":"local_bash","is_backgrounded":false,"owned_by_subagent":true,"parent_task_id":"ty","tool_use_id":"toolu_ysh"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-y","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_ysh2","agent_id":"ty"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"tx","status":"stopped","summary":"x","tool_use_id":"toolu_x"}`)
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	evs := until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_ysub" {
			t.Error("the background agent's call ended with the subagent that launched it")
		}
	}
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		if cl.ID == op.ID {
			t.Error("the background agent's card closed with the subagent that launched it")
		}
	}
	if s := lastState(t, ctx, r, tr); s.Tools["toolu_ysub"] == nil || s.Tasks["ty"] == nil || s.Tasks["ysh"] == nil {
		t.Errorf("background agent's work dropped: tools %v, tasks %v", s.Tools, s.TaskOrder)
	}
}
