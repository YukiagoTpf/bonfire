package claude

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regressions for the fourth review round (TestR4* are the reviewer's reproductions).

// pushTurn starts a turn for a new message and returns its id.
func pushTurn(t *testing.T, ctx context.Context, r runtime.Runner, tr *runtimetest.ReplayTransport, text string) string {
	t.Helper()
	res := send(t, ctx, r, runtime.TurnInput{Text: text})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	return res.MessageID
}

// A background agent is stopped while its command runs: the command ends with the
// agent's notification, and a result that comes later is not a second completion.
func TestR4StoppedBackgroundAgentToolNeverSettles(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_b","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"prompt":"x","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"b1","task_type":"local_agent","is_backgrounded":true,"tool_use_id":"toolu_bg"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":"Async agent launched"}]}}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_bg","message":{"id":"msg_s","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_sub","name":"Bash","input":{"command":"sleep 100"}}]}}`)
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_sub" {
			t.Fatal("the background agent's command was settled with the main turn")
		}
	}
	tr.PushStdoutLine(`{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"status":"killed"}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"b1","status":"stopped","tool_use_id":"toolu_bg"}`)
	evs = until[runtime.BackgroundTaskEvent](t, ctx, r, func(e runtime.BackgroundTaskEvent) bool { return e.Task.State == "stopped" && e.NotifyInConversation })
	var ended []runtime.ToolCompletedEvent
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_sub" {
			ended = append(ended, c)
		}
	}
	if len(ended) != 1 || !ended[0].IsError || ended[0].ParentToolUseID != "toolu_bg" {
		t.Fatalf("command of the stopped agent: %+v", ended)
	}
	// A late result for it, then the next turn.
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_bg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_sub","content":"late"}]}}`)
	pushTurn(t, ctx, r, tr, "next")
	tr.PushStdoutLine(resultLine)
	evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_sub" {
			t.Errorf("second completion for the stopped agent's command: %+v", c)
		}
	}
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, nil))
	if s := adapterState(t, cps[len(cps)-1].State); len(s.Tools) != 0 {
		t.Errorf("open tool calls after the next turn: %v", s.Tools)
	}
}

// Interrupted with a foreground subagent mid-command: the Agent call's result comes
// first, the command still ends with the turn.
func TestR4InterruptedForegroundSubagentToolLeft(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_fg","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"prompt":"look"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"f1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_fg","message":{"id":"msg_fs","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fgsub","name":"Bash","input":{"command":"sleep 100"}}]}}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg","is_error":true,"content":"[Request interrupted by user for tool use]"}]}}`)
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	if !slices.ContainsFunc(find[runtime.ToolCompletedEvent](evs), func(c runtime.ToolCompletedEvent) bool { return c.ToolUseID == "toolu_fgsub" }) {
		t.Error("the interrupted foreground subagent's command was left open at the turn end")
	}
}

// A foreground subagent started inside a background agent outlives the main turn, with
// its card, even once its own Agent call has returned.
func TestNestedSubagentInBackgroundWork(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_b","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"prompt":"x","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"b1","task_type":"local_agent","is_backgrounded":true,"tool_use_id":"toolu_bg"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":"Async agent launched"}]}}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_bg","message":{"id":"msg_n","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_nested","name":"Agent","input":{"prompt":"y"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"n1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_nested"}`)
	tr.PushStdoutLine(`{"type":"user","parent_tool_use_id":"toolu_bg","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_nested","is_error":true,"content":"stopped"}]}}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-n","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_nsub","agent_id":"n1"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(resultLine)
	end := find[runtime.TurnEndedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))[0]
	if !op.SurvivesTurnEnd || !slices.Contains(end.RetainedInteractionIDs, op.ID) {
		t.Errorf("card of a subagent inside background work closed with the main turn: %+v / %v", op, end.RetainedInteractionIDs)
	}
}

// A foreground subagent's card ends with the main turn (decided before the turn's own
// tool calls are settled).
func TestForegroundSubagentCardExpiresAtTurnEnd(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_fg","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"prompt":"look"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"f1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-f","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_fgsub","agent_id":"f1"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"` + fixtureSession + `"}`)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	cl := find[runtime.InteractionClosedEvent](evs)
	if len(cl) != 1 || cl[0].ID != op.ID || cl[0].Reason != runtime.IxExpired {
		t.Errorf("foreground subagent card at the turn end: %+v (retained %v)", cl, find[runtime.TurnEndedEvent](evs)[0].RetainedInteractionIDs)
	}
}

// Close keeps its intent on the runner until the step that ends the process went
// through: a checkpoint taken while it waits for the interrupt does not claim it, so a
// later crash after a restart is a crash.
func TestR4CloseIntentSavedBeforeStdinClosed(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	ad, host, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	cctx, ccancel := context.WithCancel(ctx)
	defer ccancel()
	go func() { _ = r.Close(cctx, false) }() // waits for the interrupt answer, which never comes
	time.Sleep(100 * time.Millisecond)
	seq := tr.PushStdoutLine(`{"type":"system","subtype":"status","status":null}`)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	st := cps[len(cps)-1].State
	if s := adapterState(t, st); s.Closing || s.Forced {
		t.Fatalf("checkpoint claims a Close whose ending step has not happened: closing=%v forced=%v", s.Closing, s.Forced)
	}
	_ = tr.Detach()
	ccancel()
	runtimetest.DrainAll(t, ctx, r.Events())
	tr2 := tr.ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r2, nil)
	tr2.PushExit(1, "")
	evs := runtimetest.DrainAll(t, ctx, r2.Events())
	if closed := evs[len(evs)-1].(runtime.SessionClosedEvent); closed.Reason != runtime.CloseCrashed {
		t.Errorf("a crash after an unfinished Close (daemon restarted meanwhile) reported as %s", closed.Reason)
	}
}

// failingTerminate is a holder whose Terminate fails.
type failingTerminate struct{ *runtimetest.ReplayTransport }

func (f *failingTerminate) Terminate(context.Context, bool) error { return errors.New("holder gone") }

// A Close whose Terminate failed leaves no intent behind: a later exit is reported as it
// happened.
func TestCloseUndoneWhenTerminateFails(t *testing.T) {
	ctx := ctx5(t)
	ft := &failingTerminate{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, ft)
	if err := r.Close(ctx, true); err == nil {
		t.Fatal("Close succeeded although Terminate failed")
	}
	if s := adapterState(t, r.State()); s.Closing || s.Forced {
		t.Errorf("state after a failed Close: closing=%v forced=%v", s.Closing, s.Forced)
	}
	ft.PushExit(1, "")
	evs := runtimetest.DrainAll(t, ctx, r.Events())
	if closed := evs[len(evs)-1].(runtime.SessionClosedEvent); closed.Reason != runtime.CloseCrashed {
		t.Errorf("exit after a failed Close reported as %s", closed.Reason)
	}
}

// Machine caches are separate for launchers with another command line, config
// directory or environment; the key holds no environment value.
func TestR4LauncherEnvSharesModelsCache(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	base := runtime.LauncherConfig{Name: "a", Agent: runtime.KindClaude, Command: []string{"claude"}, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw-a.example.com"}}
	otherEnv := base
	otherEnv.Env = map[string]string{"ANTHROPIC_BASE_URL": "https://gw-b.example.com"}
	otherDir := base
	otherDir.Env = map[string]string{"ANTHROPIC_BASE_URL": "https://gw-a.example.com", "CLAUDE_CONFIG_DIR": "/home/me/.claude-work"}
	otherCmd := base
	otherCmd.Command = []string{"claude-wrapper", "claude"}
	paths := map[string]bool{}
	for i, l := range []runtime.LauncherConfig{base, otherEnv, otherDir, otherCmd} {
		p := modelsCachePath(host, l)
		if paths[p] {
			t.Errorf("launchers share %s", p)
		}
		paths[p] = true
		if i > 0 && commandsCachePath(host, l, "/home/me/project") == commandsCachePath(host, base, "/home/me/project") {
			t.Errorf("launcher %d shares the command cache", i)
		}
		if containsAny(p, "gw-a", "gw-b", "example.com", ".claude-work") {
			t.Errorf("cache name exposes an environment value: %s", p)
		}
	}
	if modelsCachePath(host, base) != modelsCachePath(host, base) {
		t.Error("launcher key not stable")
	}
	// The daemon's own CLAUDE_CONFIG_DIR picks the config directory too.
	before := launcherKey(host, base)
	amb := host.AmbientEnvCopy()
	amb["CLAUDE_CONFIG_DIR"] = "/home/me/.claude-other"
	host.SetAmbientEnv(amb)
	if launcherKey(host, base) == before {
		t.Error("a config directory from the environment is not in the key")
	}
}

func containsAny(s string, subs ...string) bool {
	return slices.ContainsFunc(subs, func(x string) bool { return strings.Contains(s, x) })
}

// More of Claude Code's sign-in messages, also as the error of a turn without a status.
func TestMoreSignInErrors(t *testing.T) {
	for _, s := range []string{
		"Login reached its time limit · Please run /login",
		"Authentication required · Sign in again to continue",
		"Invalid auth token · Fix external auth token",
		"Please run /login · your token was rotated",
	} {
		if !needsLogin(s) {
			t.Errorf("needsLogin(%q) = false", s)
		}
	}
	e := classifyAPIError(line{Result: "Invalid API key · Fix external API key", IsError: true})
	if e.Kind != "auth" {
		t.Errorf("turn error without a status: kind %q", e.Kind)
	}
}

// openTwoHolders returns an adapter and host whose spawns get holders holder-a, holder-b...
func openTwoHolders(t *testing.T) (*Adapter, *runtimetest.FakeHost, *[]*runtimetest.ReplayTransport) {
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	trs := &[]*runtimetest.ReplayTransport{}
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		sc := manualScenario(nil)
		*trs = append(*trs, sc.Transport)
		return runtime.SpawnResult{Transport: sc.Transport, HolderID: []string{"holder-a", "holder-b", "holder-c"}[len(*trs)-1]}, nil
	}
	return ad, host, trs
}

// Attach touches the session's static file; an exited Attach removes it; a session that
// lost it keeps the Partial mark through a command change and Reconfigure accepts any
// model name then.
func TestStaticFileLifecycle(t *testing.T) {
	ctx := ctx5(t)
	ad, host, trs := openTwoHolders(t)
	r, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	until[runtime.CommandsUpdatedEvent](t, ctx, r, nil)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, nil))
	st := cps[len(cps)-1].State
	path := staticPath(host, adapterState(t, st).StaticKey)
	old := host.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	tr0 := (*trs)[0]
	_ = tr0.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())

	// Attach touches it.
	tr1 := tr0.ResumeFrom(st.LastSeq)
	r1, err := ad.Attach(ctx, host, tr1, st)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(host.Now()) {
		t.Errorf("Attach did not touch the static file: %v %v", info.ModTime(), err)
	}
	// The process exits; an Attach from the final checkpoint removes the file.
	tr1.PushExit(0, "")
	evs := runtimetest.DrainAll(t, ctx, r1.Events())
	cpx := find[runtime.CheckpointEvent](evs)
	final := cpx[len(cpx)-1].State
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil { // as if the exit had not removed it
		t.Fatal(err)
	}
	tr2 := tr1.ResumeFrom(final.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, final)
	if err != nil {
		t.Fatal(err)
	}
	runtimetest.DrainAll(t, ctx, r2.Events())
	_ = tr2.Detach()
	if _, err := os.Stat(path); err == nil {
		t.Error("exited Attach kept the static file")
	}

	// Another session loses its file: Partial survives a command change, any model passes.
	rb, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	until[runtime.CommandsUpdatedEvent](t, ctx, rb, nil)
	cpb := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, rb, nil))
	stb := cpb[len(cpb)-1].State
	path = staticPath(host, adapterState(t, stb).StaticKey)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	trb := (*trs)[1]
	_ = trb.Detach()
	runtimetest.DrainAll(t, ctx, rb.Events())
	tr3 := trb.ResumeFrom(stb.LastSeq)
	t.Cleanup(func() { _ = tr3.Detach() })
	r3, err := ad.Attach(ctx, host, tr3, stb)
	if err != nil {
		t.Fatal(err)
	}
	tr3.PushStdoutLine(`{"type":"system","subtype":"init","session_id":"` + fixtureSession + `","capabilities":["msg_lifecycle_v1"],"slash_commands":["compact","brand-new"]}`)
	until[runtime.CommandsUpdatedEvent](t, ctx, r3, nil)
	b, err := os.ReadFile(path)
	if err != nil || !containsAny(string(b), `"partial":true`) {
		t.Errorf("rewritten static file lost the partial mark: %s %v", b, err)
	}
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := r3.Reconfigure(short, runtime.SessionOptions{Model: "claude-model-from-the-future"}); errors.Is(err, runtime.ErrInvalidOption) {
		t.Errorf("partial lists refused a model name: %v", err)
	}
}
