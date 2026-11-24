package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"a1","task_type":"local_agent","tool_use_id":"toolu_agent","description":"look around"}`)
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
