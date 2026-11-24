package claude

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regressions for the third review round (TestR3* are the reviewer's reproductions).

// A workflow's agent (agent_id is not a task this runner tracks) asks while the main
// turn runs: the CLI keeps waiting after the main turn ends, so the card and the agent's
// running tool call stay open.
func TestR3WorkflowAgentCardExpiresAtTurnEnd(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_w","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_wf","name":"Workflow","input":{}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"wgt7boe38","task_type":"local_workflow","tool_use_id":"toolu_wf"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_wf","content":"Workflow launched"}]}}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_wfagent","message":{"id":"msg_wa","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_wfsub","name":"Bash","input":{"command":"rm -r build"}}]}}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-w","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -r build"},"tool_use_id":"toolu_wfsub","agent_id":"abae0aecd913aed3e"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if !op.SurvivesTurnEnd {
		t.Errorf("workflow agent card not marked as surviving the turn")
	}
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		if cl.ID == op.ID {
			t.Errorf("workflow agent card closed at main turn end (%s) though the workflow still runs; retained=%v", cl.Reason, end.RetainedInteractionIDs)
		}
	}
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_wfsub" {
			t.Error("the workflow agent's running tool call was settled with the main turn")
		}
	}
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Errorf("Respond to the workflow agent's card after the main turn: %v (CLI is still waiting on cr-w)", err)
	}
}

// rejectingWrites mimics the holder client: a holder-side queue rejection returns nil
// from Write and shows up later as a stderr frame.
type rejectingWrites struct {
	*runtimetest.ReplayTransport
	reject atomic.Bool
}

func (f *rejectingWrites) Write(ctx context.Context, p []byte) error {
	if f.reject.Load() && bytes.Contains(p, []byte(`"type":"user"`)) {
		f.ReplayTransport.PushStderr([]byte("holder: input rejected: holder input queue is full\n"))
		return nil
	}
	return f.ReplayTransport.Write(ctx, p)
}

// The holder reports an input rejection asynchronously. Fixed in the holder (wt/holder2:
// Write waits for input_result and returns the error), not by reading stderr here.
func TestR3HolderRejectedInputStuckBusy(t *testing.T) {
	t.Skip("fixed by wt/holder2's synchronous input_result; rerun on the real holder client once it is in wt/next")
	ctx := ctx5(t)
	rw := &rejectingWrites{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, rw)
	_ = drainReady(r.Events())
	rw.reject.Store(true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "big photo"}); err != nil {
		t.Fatal(err)
	}
	until[runtime.RawEvent](t, ctx, r, nil)
	rw.reject.Store(false)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "again"}); err != nil {
		t.Errorf("next Send after a rejected input: %v", err)
	}
}

// A failed interrupt write does not mark the turn as stopped by the user; a later API
// error of that turn is reported as failed, with the error.
func TestR3FailedInterruptStillMarksTurn(t *testing.T) {
	ctx := ctx5(t)
	fw := &failingWrites{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, fw)
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	fw.ReplayTransport.PushStdoutLine(lifecycle(res.MessageID, "started"))
	fw.ReplayTransport.PushStdoutLine(initLine)
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	fw.fail.Store(true)
	if _, err := r.Interrupt(ctx); err == nil {
		t.Fatal("Interrupt succeeded over a broken pipe")
	}
	fw.fail.Store(false)
	seq := fw.ReplayTransport.PushStdoutLine(`{"type":"system","subtype":"status","status":null}`)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	if s := adapterState(t, cps[len(cps)-1].State); s.Turn != nil && s.Turn.InterruptRequested {
		t.Errorf("checkpoint after a failed Interrupt records interrupt_requested=true")
	}
	fw.ReplayTransport.PushStdoutLine(`{"type":"result","subtype":"success","is_error":true,"api_error_status":500,"result":"API Error: 500 internal server error","terminal_reason":"completed","session_id":"` + fixtureSession + `"}`)
	end := find[runtime.TurnEndedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))[0]
	if end.Status != runtime.TurnFailed || end.Error == nil {
		t.Errorf("API error after a failed Interrupt reported as %s (error %+v), want failed with the API error", end.Status, end.Error)
	}
}

// A session whose own file is gone (aged out while idle) falls back to the launcher's
// machine cache, and Reconfigure no longer refuses a model the handshake listed.
func TestR3StaticCleanupHitsLiveSession(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	var trs []*runtimetest.ReplayTransport
	holders := []string{"holder-a", "holder-b"}
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		sc := manualScenario(nil)
		trs = append(trs, sc.Transport)
		return runtime.SpawnResult{Transport: sc.Transport, HolderID: holders[len(trs)-1]}, nil
	}
	ra, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	until[runtime.CommandsUpdatedEvent](t, ctx, ra, nil)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, ra, nil))
	st := cps[len(cps)-1].State
	pathA := staticPath(host, adapterState(t, st).StaticKey)
	old := host.Now().Add(-91 * 24 * time.Hour)
	if err := os.Chtimes(pathA, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := ad.Open(ctx, host, defaultReq()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[1].Detach() })
	if _, err := os.Stat(pathA); err == nil {
		t.Fatal("a file untouched for 91 days was kept")
	}
	_ = trs[0].Detach()
	runtimetest.DrainAll(t, ctx, ra.Events())
	tr2 := trs[0].ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := r2.Models(ctx); len(m) == 0 {
		t.Error("no models from the launcher's machine cache")
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err := r2.Reconfigure(short, runtime.SessionOptions{Model: "claude-opus-5-5"}); errors.Is(err, runtime.ErrInvalidOption) {
		t.Errorf("after Attach with the static file gone, a model the handshake listed is refused: %v", err)
	}
}

// A live session touches its file at each turn end and on Attach, so another session's
// age-out never removes it.
func TestStaticFileKeptWhileLive(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	var trs []*runtimetest.ReplayTransport
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		sc := manualScenario(nil)
		trs = append(trs, sc.Transport)
		return runtime.SpawnResult{Transport: sc.Transport, HolderID: []string{"holder-a", "holder-b"}[len(trs)-1]}, nil
	}
	ra, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[0].Detach() })
	until[runtime.CommandsUpdatedEvent](t, ctx, ra, nil) // the handshake set the session key
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, ra, nil))
	pathA := staticPath(host, adapterState(t, cps[len(cps)-1].State).StaticKey)
	old := host.Now().Add(-91 * 24 * time.Hour)
	if err := os.Chtimes(pathA, old, old); err != nil {
		t.Fatal(err)
	}
	res := send(t, ctx, ra, runtime.TurnInput{Text: "go"})
	trs[0].PushStdoutLine(lifecycle(res.MessageID, "started"))
	trs[0].PushStdoutLine(initLine)
	trs[0].PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, ra, nil)
	if _, err := ad.Open(ctx, host, defaultReq()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[1].Detach() })
	if _, err := os.Stat(pathA); err != nil {
		t.Errorf("a live session's file was removed: %v", err)
	}
	if strings.Contains(pathA, "holder-a") {
		t.Errorf("holder id used as a file name: %s", pathA)
	}
}

// Send wrote the message; the daemon stopped before its checkpoint was saved. After an
// Attach from the previous checkpoint the CLI's turn for it is still reported and ends.
func TestR3SendCrashWindow(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	ad, host, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	until[runtime.CommandsUpdatedEvent](t, ctx, r, nil)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, nil))
	before := cps[len(cps)-1].State
	res := send(t, ctx, r, runtime.TurnInput{Text: "hello", ClientMsgID: "c-1"})
	_ = tr.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())
	tr2 := tr.ResumeFrom(before.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, before)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushStdoutLine(lifecycle(res.MessageID, "queued"))
	tr2.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr2.PushStdoutLine(initLine)
	tr2.PushStdoutLine(`{"type":"user","isReplay":true,"uuid":"` + res.MessageID + `","message":{"role":"user","content":"hello"}}`)
	tr2.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r2, nil)
	if st := find[runtime.TurnStartedEvent](evs); len(st) != 1 || st[0].Prompt != "hello" {
		t.Errorf("turn after the crash window: %+v", st)
	}
	if ok, why := r2.CanIdleRelease(); !ok {
		t.Errorf("busy after the turn: %s", why)
	}
}

// deferredKill is a holder that stops the process only later: the exit frame arrives
// after the daemon restarted.
type deferredKill struct{ *runtimetest.ReplayTransport }

func (d *deferredKill) Terminate(context.Context, bool) error { return nil }

// A forced Close is part of the state: when the exit is only seen after a restart, it is
// still reported as killed, with the turn interrupted.
func TestCloseIntentSurvivesRestart(t *testing.T) {
	ctx := ctx5(t)
	dk := &deferredKill{ReplayTransport: manualScenario(nil).Transport}
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: dk, HolderID: "holder-k"}, nil
	}
	r, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	dk.PushStdoutLine(lifecycle(res.MessageID, "started"))
	dk.PushStdoutLine(initLine)
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_ = r.Close(short, true)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool {
		return adapterState(t, c.State).Forced
	}))
	st := cps[len(cps)-1].State
	_ = dk.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())

	tr2 := dk.ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushExit(-1, "killed")
	evs := runtimetest.DrainAll(t, ctx, r2.Events())
	end := find[runtime.TurnEndedEvent](evs)
	closed := evs[len(evs)-1].(runtime.SessionClosedEvent)
	if len(end) != 1 || end[0].Status != runtime.TurnInterrupted || closed.Reason != runtime.CloseKilled {
		t.Errorf("after restart: turn %+v, closed %s", end, closed.Reason)
	}
}

// The CLI may ask twice for one tool call: each request is its own card, answered with
// its own request id and naming the tool call; the tool result closes both.
func TestTwoCardsForOneToolCall(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	for _, id := range []string{"cr-a", "cr-b"} {
		tr.PushStdoutLine(`{"type":"control_request","request_id":"` + id + `","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"},"tool_use_id":"toolu_m"}}`)
	}
	evs := until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	evs = append(evs, until[runtime.InteractionOpenedEvent](t, ctx, r, nil)...)
	ops := find[runtime.InteractionOpenedEvent](evs)
	if len(ops) != 2 || ops[0].ID == ops[1].ID {
		t.Fatalf("cards %+v", ops)
	}
	tr.ResetWrites()
	if err := r.Respond(ctx, ops[0].ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Fatal(err)
	}
	if w := lastWrite(t, tr); !strings.Contains(w, `"request_id":"cr-a"`) || !strings.Contains(w, `"toolUseID":"toolu_m"`) {
		t.Errorf("answer %s", w)
	}
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_m","content":"ok"}]}}`)
	cl := find[runtime.InteractionClosedEvent](until[runtime.ToolCompletedEvent](t, ctx, r, nil))
	if len(cl) != 2 || cl[1].ID != ops[1].ID {
		t.Errorf("closed %+v", cl)
	}
}

// Sign-in errors: only Claude Code's own messages count at the handshake, and a turn
// that fails for want of sign-in says so in its error kind.
func TestSignInErrors(t *testing.T) {
	for _, c := range []struct {
		stderr string
		auth   bool
	}{
		{"Error: Invalid API key · Please run /login", true},
		{"OAuth token revoked · Please run /login", true},
		{"Voice mode requires a Claude.ai account. Please run /login to sign in.", false},
		{"see https://example.com/login for help", false},
	} {
		if needsLogin(c.stderr) != c.auth {
			t.Errorf("needsLogin(%q) = %v", c.stderr, !c.auth)
		}
	}
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	sc.Transport.PushStdoutLine(lifecycle(res.MessageID, "started"))
	sc.Transport.PushStdoutLine(initLine)
	sc.Transport.PushStdoutLine(`{"type":"result","subtype":"success","is_error":true,"api_error_status":401,"result":"Invalid API key · Please run /login","terminal_reason":"completed","session_id":"` + fixtureSession + `"}`)
	end := find[runtime.TurnEndedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))[0]
	if end.Status != runtime.TurnFailed || end.Error == nil || end.Error.Kind != "auth" {
		t.Errorf("turn without sign-in ended %s %+v", end.Status, end.Error)
	}
}
