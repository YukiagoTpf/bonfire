package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regressions for the independent review of the first adapter version.

const initLine = `{"type":"system","subtype":"init","session_id":"` + fixtureSession + `","capabilities":["msg_lifecycle_v1"]}`

func lifecycle(uuid, state string) string {
	return `{"type":"command_lifecycle","command_uuid":"` + uuid + `","state":"` + state + `"}`
}

const resultLine = `{"type":"result","subtype":"success","is_error":false,"terminal_reason":"completed","session_id":"` + fixtureSession + `"}`

// A turn the CLI opens by itself while our message waits is its own turn; ours starts
// only when the CLI begins reading our message.
func TestCLITurnBeforeOurOpener(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "mine", ClientMsgID: "c1"})
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"user","isReplay":true,"uuid":"aaaaaaaa-0000-4000-8000-000000000001","message":{"role":"user","content":"<task-notification><task-id>bx</task-id><summary>done</summary></task-notification>"}}`)
	tr.PushStdoutLine(lifecycle(res.MessageID, "queued"))
	tr.PushStdoutLine(resultLine)
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	evs = append(evs, until[runtime.TurnEndedEvent](t, ctx, r, nil)...)
	st := find[runtime.TurnStartedEvent](evs)
	if len(st) != 2 {
		t.Fatalf("turns %+v", st)
	}
	if w := st[0]; !w.AgentInitiated || w.Trigger != runtime.TriggerBackgroundWake || w.TriggerTaskID != "bx" || w.ClientMsgID != "" {
		t.Errorf("wake turn %+v", w)
	}
	if m := st[1]; m.AgentInitiated || m.Trigger != runtime.TriggerUser || m.ClientMsgID != "c1" || m.TurnID == st[0].TurnID {
		t.Errorf("our turn %+v", m)
	}
}

// A withdraw naming a message that already settled never takes another one.
func TestWithdrawUnknownMessage(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(map[string]func(map[string]any) []string{"cancel_async_message": success(`{"cancelled":true}`)})
	_, _, r := openOn(t, sc.Transport, defaultReq())
	res := send(t, ctx, r, runtime.TurnInput{Text: "first"})
	sc.Transport.PushStdoutLine(lifecycle(res.MessageID, "started"))
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	q := send(t, ctx, r, runtime.TurnInput{Text: "queued B", When: runtime.WhenAfterTurn})
	sc.Transport.ResetWrites()
	_, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueWithdraw, MessageID: uuidN(255)})
	if !errors.Is(err, runtime.ErrNotFound) || len(sc.Transport.Writes()) != 0 {
		t.Errorf("unknown id: %v, %d writes", err, len(sc.Transport.Writes()))
	}
	if _, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueWithdraw, MessageID: q.MessageID}); err != nil {
		t.Errorf("withdraw the queued message: %v", err)
	}
}

// Foreground commands that became tasks are forgotten when they finish, and one still
// running does not hold the process.
func TestForegroundTasks(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	for _, id := range []string{"ta", "tb", "tc"} {
		tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"` + id + `","task_type":"local_bash","is_backgrounded":false,"tool_use_id":"tu` + id + `"}`)
		tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"` + id + `","status":"completed","summary":"sleep"}`)
	}
	seq := tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"td","task_type":"local_bash","is_backgrounded":false,"tool_use_id":"tutd"}`)
	waitLastSeq(t, r, seq)
	if s := adapterState(t, r.State()); len(s.Tasks) != 1 || s.TaskOrder[0] != "td" {
		t.Errorf("tasks kept: %v", s.TaskOrder)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("a foreground command blocks idle release: %s", why)
	}

	// At the end of a turn an unshown task is dropped.
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	until[runtime.CheckpointEvent](t, ctx, r, nil)
	if s := adapterState(t, r.State()); len(s.Tasks) != 0 {
		t.Errorf("tasks after the turn: %v", s.TaskOrder)
	}
}

// A background subagent's card and tools outlive the main turn: the CLI still waits.
func TestBackgroundAgentOutlivesTurn(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"a1","task_type":"local_agent","is_backgrounded":true,"tool_use_id":"toolu_agent","description":"look around"}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_agent","message":{"id":"msg_s","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_sub","name":"Bash","input":{"command":"rm -r build"}}]}}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -r build"},"tool_use_id":"toolu_sub","agent_id":"a1"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if !op.SurvivesTurnEnd {
		t.Errorf("subagent card not marked as surviving: %+v", op)
	}
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	if !slices.Contains(end.RetainedInteractionIDs, op.ID) || len(find[runtime.InteractionClosedEvent](evs)) != 0 {
		t.Errorf("card closed with the turn: %+v", end)
	}
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_sub" {
			t.Error("the subagent's running tool was settled with the main turn")
		}
	}
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Fatalf("Respond after the turn: %v", err)
	}
	if w := lastWrite(t, tr); !strings.Contains(w, `"request_id":"cr-1"`) {
		t.Errorf("answer %s", w)
	}
}

// A task notification read inside a running turn does not mark a later turn as a wake.
func TestNotificationReadInTurn(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"bg1","task_type":"local_bash","is_backgrounded":true,"tool_use_id":"tu1"}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"bg1","status":"completed","summary":"build done"}`)
	tr.PushStdoutLine(`{"type":"user","isReplay":true,"uuid":"aaaaaaaa-0000-4000-8000-000000000002","message":{"role":"user","content":"<task-notification><task-id>bg1</task-id><summary>build done</summary></task-notification>"}}`)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	// Later the CLI opens a turn of its own for something else.
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_x","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":"hi"}]}}`)
	tr.PushStdoutLine(resultLine)
	st := find[runtime.TurnStartedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))
	if len(st) != 1 || st[0].Trigger == runtime.TriggerBackgroundWake {
		t.Errorf("later turn %+v", st)
	}
}

// A fork that has no transcript yet reads as empty; forks never opened are cleaned up.
func TestPendingForkHistory(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := fixtureConfigHost(t)
	id := uuidN(77)
	if err := ad.writeFork(host, id, forkRecord{Source: fixtureSession}); err != nil {
		t.Fatal(err)
	}
	b, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindClaude, NativeID: id}, "", "")
	if err != nil || b == nil || len(b.Events) != 0 || b.HistoryID != id {
		t.Errorf("pending fork history %+v %v", b, err)
	}
	_, old, _ := ad.readFork(host, id)
	stale := host.Now().Add(-8 * 24 * time.Hour) // the adapter ages records by the host clock
	if err := os.Chtimes(old, stale, stale); err != nil {
		t.Fatal(err)
	}
	if err := ad.writeFork(host, uuidN(78), forkRecord{Source: fixtureSession}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := ad.readFork(host, id); ok {
		t.Error("a fork never opened for 8 days was kept")
	}
}

// Rewind and fork points follow the parentUuid chain: a branch left by a rewind in the
// terminal is not part of the conversation.
func TestAnchorsFollowActiveBranch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	lines := []string{
		`{"type":"user","uuid":"p1","parentUuid":null,"message":{"role":"user","content":"one"},"turnPosition":{"promptIndex":0,"turnIndex":1}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"p1","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"1"}]}}`,
		`{"type":"user","uuid":"p2","parentUuid":"a1","message":{"role":"user","content":"two"},"turnPosition":{"promptIndex":0,"turnIndex":2}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"p2","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"2"}]}}`,
		// Rewound to after a1 in the terminal, then a different second prompt.
		`{"type":"user","uuid":"q2","parentUuid":"a1","message":{"role":"user","content":"two again"},"turnPosition":{"promptIndex":0,"turnIndex":2}}`,
		`{"type":"assistant","uuid":"b2","parentUuid":"q2","message":{"id":"m3","role":"assistant","content":[{"type":"text","text":"2b"}]}}`,
		`{"type":"system","subtype":"compact_boundary","uuid":"c1","parentUuid":null,"logicalParentUuid":"b2"}`,
		`{"type":"user","uuid":"q3","parentUuid":"c1","message":{"role":"user","content":"three"},"turnPosition":{"promptIndex":0,"turnIndex":3}}`,
		`{"type":"assistant","uuid":"b3","parentUuid":"q3","message":{"id":"m4","role":"assistant","content":[{"type":"text","text":"3"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if at, empty, err := cutPoint(path, runtime.TurnRef{Anchor: "q3"}); err != nil || empty || at != "b2" {
		t.Errorf("cut before q3 = %q %v %v (want b2, across the compaction)", at, empty, err)
	}
	if at, _, err := cutPoint(path, runtime.TurnRef{Anchor: "q2"}); err != nil || at != "a1" {
		t.Errorf("cut before q2 = %q %v", at, err)
	}
	if _, _, err := cutPoint(path, runtime.TurnRef{Anchor: "p2"}); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("abandoned prompt p2 resolved: %v", err)
	}
	if end, err := turnEnd(path, runtime.TurnRef{Prompt: "two again"}); err != nil || end != "b2" {
		t.Errorf("end of q2 = %q %v", end, err)
	}
	if _, empty, err := cutPoint(path, runtime.TurnRef{Prompt: "one"}); err != nil || !empty {
		t.Errorf("cut before the first prompt: empty=%v %v", empty, err)
	}
}

// Claude's plan mode is a permission mode; a collaboration mode is refused.
func TestCollaborationModeUnsupported(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, host, r := openOn(t, sc.Transport, defaultReq())
	sc.Transport.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{CollaborationMode: runtime.CollaborationPlan}); !errors.Is(err, runtime.ErrUnsupported) || len(sc.Transport.Writes()) != 0 {
		t.Errorf("Reconfigure: %v", err)
	}
	req := defaultReq()
	req.Options.CollaborationMode = runtime.CollaborationPlan
	if _, err := newTestAdapter().Open(ctx, host, req); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("Open: %v", err)
	}
}

// After a detach the runner answers at once instead of waiting out timeouts.
func TestDetachFailsFast(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	sc.Transport.PushStdoutLine(lifecycle(res.MessageID, "started"))
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	_ = sc.Transport.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())
	start := time.Now()
	if _, err := r.Interrupt(ctx); !errors.Is(err, runtime.ErrSessionClosed) {
		t.Errorf("Interrupt after detach: %v", err)
	}
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "acceptEdits"}); err == nil {
		t.Error("Reconfigure after detach succeeded")
	}
	if err := r.Close(ctx, false); err != nil {
		t.Errorf("Close after detach: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("calls after detach took %v", d)
	}
}

// The thinking-display fallback is remembered with the CLI version and tried again after
// an upgrade.
func TestThinkingFallbackFollowsVersion(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	version := "2.1.325"
	host.OnSpawn = func(_ context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
		if slices.Contains(spec.Argv, "--thinking-display") && version == "2.1.325" {
			bad := runtimetest.NewManualTransport()
			bad.SetOnWrite(func(_ []byte, tr *runtimetest.ReplayTransport) {
				tr.PushStderr([]byte("error: unknown option '--thinking-display'\n"))
				tr.PushExit(1, "")
			})
			return runtime.SpawnResult{Transport: bad, HolderID: "h"}, nil
		}
		tr := runtimetest.NewManualTransport()
		tr.SetOnWrite(responder(map[string]func(map[string]any) []string{
			"initialize": success(strings.Replace(initAnswer, "2.1.325", version, 1)),
		}))
		return runtime.SpawnResult{Transport: tr, HolderID: "h"}, nil
	}
	open := func() runtime.Runner {
		r, err := ad.Open(ctx, host, defaultReq())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		return r
	}
	open()
	if v, off := ad.noThinkingDisplay["claude"]; !off || v != "2.1.325" {
		t.Fatalf("fallback remembered as %q %v", v, off)
	}
	version = "2.1.400"
	if r := open(); r.Caps().StreamThinking {
		t.Error("the remembered fallback was not used")
	}
	if _, off := ad.noThinkingDisplay["claude"]; off {
		t.Error("the fallback outlived a CLI upgrade")
	}
	if r := open(); !r.Caps().StreamThinking {
		t.Error("the flag was not tried again after the upgrade")
	}
}

// Round 2 of the review.

// A message whose write failed leaves no trace: no checkpoint names it and the session
// is not left busy.
func TestSendCheckpointsOnlyAfterWrite(t *testing.T) {
	ctx := ctx5(t)
	fw := &failingWrites{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, fw)
	_ = drainReady(r.Events())
	fw.fail.Store(true)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hello"}); err == nil {
		t.Fatal("Send succeeded over a broken pipe")
	}
	if cps := find[runtime.CheckpointEvent](drainReady(r.Events())); len(cps) != 0 {
		t.Errorf("checkpoint for a message never written: %+v", adapterState(t, cps[0].State).Sent)
	}
	if s := adapterState(t, r.State()); s.OpenerPending != "" || len(s.Sent) != 0 {
		t.Errorf("state keeps the unwritten message: %+v", s.Sent)
	}
	fw.fail.Store(false)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "hello"})
	if err != nil {
		t.Fatalf("Send after the failed one: %v", err)
	}
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, nil))
	if s := adapterState(t, cps[len(cps)-1].State); s.OpenerPending != res.MessageID {
		t.Errorf("checkpoint after the write lacks the message: %+v", s)
	}
}

// Without message lifecycles the opener is marked started by the turn itself, so the
// next message is not refused as busy.
func TestNoLifecycleSecondMessage(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	const noLC = `{"type":"system","subtype":"init","session_id":"` + fixtureSession + `","capabilities":["something_else"]}`
	for i, text := range []string{"one", "two"} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: text}); err != nil {
			t.Fatalf("message %d: %v", i+1, err)
		}
		sc.Transport.PushStdoutLine(noLC)
		sc.Transport.PushStdoutLine(resultLine)
		st := find[runtime.TurnStartedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))
		if len(st) != 1 || st[0].Prompt != text || st[0].AgentInitiated {
			t.Errorf("turn %d: %+v", i+1, st)
		}
		until[runtime.CheckpointEvent](t, ctx, r, nil)
		if ok, why := r.CanIdleRelease(); !ok {
			t.Errorf("after turn %d not idle: %s", i+1, why)
		}
	}
	if s := adapterState(t, r.State()); len(s.Sent) != 0 {
		t.Errorf("messages kept after their turns: %v", s.SentOrder)
	}
}

// Attaching from the final checkpoint (the daemon stopped before acking the exit frame)
// closes the way the process ended, not as detached, and settles nothing again.
func TestAttachAfterExit(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	ad, host, r := openOn(t, sc.Transport, defaultReq())
	sc.Transport.PushStderr([]byte("boom\n"))
	exitSeq := sc.Transport.PushExit(3, "")
	evs := runtimetest.DrainAll(t, ctx, r.Events())
	first := evs[len(evs)-1].(runtime.SessionClosedEvent)
	cps := find[runtime.CheckpointEvent](evs)
	final := cps[len(cps)-1]
	if final.State.LastSeq != exitSeq || first.Reason != runtime.CloseCrashed {
		t.Fatalf("final checkpoint %d (exit %d), closed %+v", final.State.LastSeq, exitSeq, first)
	}
	for _, from := range []uint64{final.State.LastSeq, final.State.LastSeq - 1} {
		tr2 := sc.Transport.ResumeFrom(from)
		r2, err := ad.Attach(ctx, host, tr2, final.State)
		if err != nil {
			t.Fatal(err)
		}
		evs2 := runtimetest.DrainAll(t, ctx, r2.Events())
		_ = tr2.Detach()
		if got := eventTypesOf(evs2); !slices.Equal(got, []string{"CheckpointEvent", "SessionClosedEvent"}) {
			t.Fatalf("after attach from %d: %v", from, got)
		}
		again := evs2[1].(runtime.SessionClosedEvent)
		if again.Reason != first.Reason || again.ExitCode != 3 || again.Err != first.Err || again.Seq <= final.Seq {
			t.Errorf("closed again as %+v, first %+v", again, first)
		}
		if _, err := r2.Send(ctx, runtime.TurnInput{Text: "x"}); !errors.Is(err, runtime.ErrSessionClosed) {
			t.Errorf("Send on an exited session: %v", err)
		}
	}
}

// Checkpoints leave models and commands out; Attach brings them back from the state
// directory.
func TestCheckpointsAreSmall(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "basic_turn.jsonl")...)
	ad, host, r := openOn(t, tr, defaultReq())
	send(t, ctx, r, runtime.TurnInput{Text: "hi"})
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	evs = append(evs, until[runtime.CheckpointEvent](t, ctx, r, nil)...)
	// The turn's system/init rebuilt the command list; compare with that one.
	models, _ := r.Models(ctx)
	cmds, _ := r.Commands(ctx)
	cps := find[runtime.CheckpointEvent](evs)
	for _, cp := range cps {
		if n := len(cp.State.AdapterState); n > 4<<10 {
			t.Errorf("checkpoint state is %d bytes", n)
		}
	}
	if strings.Contains(string(cps[0].State.AdapterState), `"models"`) || len(models) == 0 || len(cmds) < 50 {
		t.Fatalf("models in the checkpoint, or nothing to compare (%d models, %d commands)", len(models), len(cmds))
	}
	_ = tr.Detach()
	last := cps[len(cps)-1].State
	tr2 := tr.ResumeFrom(last.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, last)
	if err != nil {
		t.Fatal(err)
	}
	m2, _ := r2.Models(ctx)
	c2, _ := r2.Commands(ctx)
	if !reflect.DeepEqual(m2, models) || !reflect.DeepEqual(c2, cmds) {
		t.Errorf("after Attach: %d models, %d commands (want %d, %d)", len(m2), len(c2), len(models), len(cmds))
	}
}

// A subagent run in the foreground is part of its turn: its card does not outlive the
// turn, and it closes when the subagent finishes.
func TestForegroundSubagentCard(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_fg","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"prompt":"look"}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"f1","task_type":"local_agent","is_backgrounded":false,"tool_use_id":"toolu_fg"}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-2","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_fgsub","agent_id":"f1"}}`)
	evs := until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	op := find[runtime.InteractionOpenedEvent](evs)[0]
	if op.SurvivesTurnEnd || len(find[runtime.BackgroundTaskEvent](evs)) != 0 {
		t.Errorf("foreground subagent treated as background work: %+v", op)
	}
	tr.PushStdoutLine(`{"type":"system","subtype":"task_notification","task_id":"f1","status":"completed","summary":"done"}`)
	cl := find[runtime.InteractionClosedEvent](until[runtime.InteractionClosedEvent](t, ctx, r, nil))
	if len(cl) != 1 || cl[0].ID != op.ID {
		t.Errorf("card after the subagent finished: %+v", cl)
	}
}

// The CLI runs or rejects a tool only after its card is settled, so a tool result closes
// a card still shown (answered before a restart, or by a hook).
func TestToolResultClosesCard(t *testing.T) {
	ctx := ctx5(t)
	first, _ := cut(without(load(t, "permission_bash.jsonl"), isUserWrite), func(e runtimetest.RecordingEntry) bool {
		return e.Dir == "in" && strings.Contains(e.Line, `"subtype":"can_use_tool"`)
	})
	tr := runtimetest.NewReplayTransport(first...)
	_, _, r := openOn(t, tr, defaultReq())
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + op.ToolUseID + `","content":"ok"}]}}`)
	evs := until[runtime.ToolCompletedEvent](t, ctx, r, nil)
	cl := find[runtime.InteractionClosedEvent](evs)
	if len(cl) != 1 || cl[0].ID != op.ID || cl[0].Reason != runtime.IxResolved {
		t.Errorf("card after its tool result: %+v", cl)
	}
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); !errors.Is(err, runtime.ErrInteractionExpired) {
		t.Errorf("Respond to a settled card: %v", err)
	}
}

// Contract v3.

// Turn ids stay unique within a session across processes: a resumed or reopened session
// (new holder) and an Attach to the same holder never reuse an earlier id.
func TestTurnIDsUniqueAcrossProcesses(t *testing.T) {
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
	// The CLI opens a turn by itself with no prompt line (e.g. a scheduled wake-up).
	selfTurn := func(tr *runtimetest.ReplayTransport, r runtime.Runner) string {
		tr.PushStdoutLine(initLine)
		tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_` + strings.ReplaceAll(t.Name(), "/", "_") + `","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":"tick"}]}}`)
		tr.PushStdoutLine(resultLine)
		st := find[runtime.TurnStartedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))
		if len(st) != 1 || !st[0].AgentInitiated {
			t.Fatalf("self-opened turn %+v", st)
		}
		return st[0].TurnID
	}
	seen := map[string]bool{}
	record := func(id string) {
		if seen[id] {
			t.Errorf("turn id %q reused", id)
		}
		seen[id] = true
	}

	ra, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	record(selfTurn(trs[0], ra))
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, ra, nil))
	st := cps[len(cps)-1].State
	_ = trs[0].Detach()
	runtimetest.DrainAll(t, ctx, ra.Events())

	// The daemon restarts and attaches to the same holder.
	tr1b := trs[0].ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr1b.Detach() })
	rb, err := ad.Attach(ctx, host, tr1b, st)
	if err != nil {
		t.Fatal(err)
	}
	record(selfTurn(tr1b, rb))

	// The session is resumed in a new process.
	req := defaultReq()
	req.ResumeNativeID = fixtureSession
	rc, err := ad.Open(ctx, host, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[1].Detach() })
	record(selfTurn(trs[1], rc))
}

// A sign-in failure during the handshake is reported as ErrAuthRequired.
func TestHandshakeNeedsLogin(t *testing.T) {
	ctx := ctx5(t)
	for _, c := range []struct {
		stderr string
		auth   bool
	}{
		{"Error: Invalid API key · Please run /login\n", true},
		{"Not logged in · Please run /login\n", true},
		{"Error: unknown option '--frobnicate'\n", false},
	} {
		tr := runtimetest.NewManualTransport()
		tr.SetOnWrite(func(_ []byte, tr *runtimetest.ReplayTransport) {
			tr.PushStderr([]byte(c.stderr))
			tr.PushExit(1, "")
		})
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h"}, nil
		}
		_, err := newTestAdapter().Open(ctx, host, defaultReq())
		if !errors.Is(err, ErrHandshake) || errors.Is(err, runtime.ErrAuthRequired) != c.auth {
			t.Errorf("%q: %v", strings.TrimSpace(c.stderr), err)
		}
	}
}
