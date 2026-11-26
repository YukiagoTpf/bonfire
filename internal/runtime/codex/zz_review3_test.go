package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func openWith(t *testing.T, opts runtime.SessionOptions, threadResult string) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	if threadResult == "" {
		threadResult = `{"id":2,"result":{"thread":{"id":"thr-1"},"model":"gpt-5.6-sol","approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"}}}`
	}
	lines := []string{
		`OUT {"id":1,"method":"initialize","params":{}}`,
		`{"id":1,"result":{}}`,
		`OUT {"method":"initialized"}`,
		`OUT {"id":2,"method":"thread/start","params":{}}`,
		threadResult,
	}
	tr := runtimetest.NewReplayTransport(script(lines...)...)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-r3"}, nil
	}
	r, err := New().Open(context.Background(), host, runtime.OpenReq{
		SessionKey: "s", Cwd: "/home/me/project",
		Launcher: runtime.LauncherConfig{Command: []string{"codex"}},
		Options:  opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return r, tr
}

func paramsOf(t *testing.T, lines []string, method string) map[string]json.RawMessage {
	t.Helper()
	for _, l := range lines {
		if methodOf([]byte(l)) != method {
			continue
		}
		var m struct {
			Params map[string]json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		return m.Params
	}
	t.Fatalf("no %s in %v", method, lines)
	return nil
}

// R3-1: slimCard strips Input/Summary/Reason; Attach re-emits the stored card,
// so after a daemon restart the approval card no longer says which command.
func TestR3AttachCardLosesCommand(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr-1","turnId":"t1","itemId":"exec-1","command":"rm -rf build","reason":"cleanup","availableDecisions":["accept","cancel"]}}`)
	o := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && strings.Contains(string(c.State.AdapterState), o.ID)
	}).(runtime.CheckpointEvent)
	_ = tr.Detach()
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	re := waitEvent(t, r2, func(ev runtime.Event) bool {
		x, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && x.ID == o.ID
	}).(runtime.InteractionOpenedEvent)
	if re.Permission.Summary != o.Permission.Summary || re.Permission.Input != o.Permission.Input || re.Permission.Reason != o.Permission.Reason {
		t.Fatalf("re-announced card lost its text: before summary=%q input=%q reason=%q; after summary=%q input=%q reason=%q",
			o.Permission.Summary, o.Permission.Input, o.Permission.Reason, re.Permission.Summary, re.Permission.Input, re.Permission.Reason)
	}
}

// R3-2: PermissionModes lists "granular", and the session reports "granular",
// but Open/resume sends the bare string, which is not an AskForApproval value.
func TestR3OpenGranularSendsBareString(t *testing.T) {
	_, tr := openWith(t, runtime.SessionOptions{PermissionMode: "granular"}, "")
	p := paramsOf(t, tr.WriteLines(), "thread/start")
	if string(p["approvalPolicy"]) == `"granular"` {
		t.Fatalf(`thread/start approvalPolicy = "granular"; AskForApproval has no such string (only untrusted|on-request|never|{granular:{...}})`)
	}
}

// R3-3: Reconfigure to "granular" replaces the user's own granular flags with all-false.
func TestR3GranularReconfigureDropsFlags(t *testing.T) {
	ctx := context.Background()
	r, tr := openWith(t, runtime.SessionOptions{}, `{"id":2,"result":{"thread":{"id":"thr-1"},"model":"m","approvalPolicy":{"granular":{"sandbox_approval":true,"rules":true,"skill_approval":false,"request_permissions":true,"mcp_elicitations":true}},"sandbox":{"type":"workspaceWrite","writableRoots":[],"networkAccess":true,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false}}}`)
	if got := r.State().Options.PermissionMode; got != "granular" {
		t.Fatalf("precondition: mode %q", got)
	}
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/settings/update" {
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	})
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "granular"}); err != nil {
		t.Fatal(err)
	}
	p := paramsOf(t, tr.WriteLines(), "thread/settings/update")
	if !strings.Contains(string(p["approvalPolicy"]), `"sandbox_approval":true`) {
		t.Fatalf("re-selecting the current granular mode wrote %s (user had sandbox_approval/rules/request_permissions/mcp_elicitations = true)", p["approvalPolicy"])
	}
}

// R3-4: switching sandbox to workspace-write turns networkAccess off even when
// the session (user config) had it on.
func TestR3SandboxSwitchDropsNetwork(t *testing.T) {
	ctx := context.Background()
	r, tr := openWith(t, runtime.SessionOptions{}, `{"id":2,"result":{"thread":{"id":"thr-1"},"model":"m","approvalPolicy":"on-request","sandbox":{"type":"workspaceWrite","writableRoots":["/home/me/extra"],"networkAccess":true,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false}}}`)
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/settings/update" {
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	})
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "workspace-write"}); err != nil {
		t.Fatal(err)
	}
	p := paramsOf(t, tr.WriteLines(), "thread/settings/update")
	if !strings.Contains(string(p["sandboxPolicy"]), `"networkAccess":true`) || !strings.Contains(string(p["sandboxPolicy"]), "/home/me/extra") {
		t.Fatalf("workspace-write (already current) rewrote policy to %s; session had networkAccess=true, writableRoots=[/home/me/extra]", p["sandboxPolicy"])
	}
}

// R3-5: the holder client returns ctx.Err() after the input went out on the
// socket (outcome unknown, like ErrAnswerBehindOutput). The id is still recycled.
func TestR3RPCIDReuseAfterCtxError(t *testing.T) {
	ctx := context.Background()
	_, r, tr, transport := openScript(t, ctx, nil)
	tr.FailNextWrite(context.DeadlineExceeded)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err == nil {
		t.Fatal("precondition: write should fail")
	}
	var id int
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "model/list" {
			id = rpcIDOf(p)
			tr.PushStdoutLine(`{"id":` + itoa(id) + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"id":` + itoa(id) + `,"result":{"data":[{"id":"gpt-x","displayName":"X","isDefault":true}]}}`)
		}
	})
	models, err := r.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if id == 3 && len(models) == 0 {
		t.Fatalf("model/list reused id %d of a turn/start whose write ended with ctx error; got its late reply", id)
	}
}

// R3-6: turn/start's result makes the turn active (6f8760a) before turn/started
// is read. If the process exits in that gap, onExit ends a turn that never started.
func TestR3ExitBeforeTurnStartedOrphanEnd(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	transport.PushExit(1, "boom")
	evs := drainClosed(t, r, 2*time.Second)
	starts, ends := countTurns(evs)
	if starts != ends {
		t.Fatalf("starts=%d ends=%d (%s)", starts, ends, eventBrief(evs))
	}
}

// R3-7: Close(force) mid-turn. CloseKilled is never produced, so the
// TurnInterrupted branch in onExit is dead; the user-killed turn reads as failed/crashed.
func TestR3ForceCloseReadsAsCrash(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if err := r.Close(ctx, true); err != nil {
		t.Fatal(err)
	}
	evs := drainClosed(t, r, 2*time.Second)
	var end runtime.TurnEndedEvent
	var closed runtime.SessionClosedEvent
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			end = e
		case runtime.SessionClosedEvent:
			closed = e
		}
	}
	if closed.Reason != runtime.CloseKilled || end.Status != runtime.TurnInterrupted {
		t.Fatalf("Close(force) mid-turn: SessionClosed=%s TurnEnded=%s", closed.Reason, end.Status)
	}
}

// R3-8: the last ReadHistory page returns the last turn id as Cursor. The
// server's cursor is an opaque JSON token (rolloutOrdinal...); a turn id is not one.
func TestR3LastPageCursorIsTurnID(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	host.QueueExec(
		runtimetest.RecordingEntry{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`},
		runtimetest.RecordingEntry{T: 2, Dir: "in", Line: `{"id":1,"result":{}}`},
		runtimetest.RecordingEntry{T: 3, Dir: "out", Line: `{"method":"initialized"}`},
		runtimetest.RecordingEntry{T: 4, Dir: "out", Line: `{"id":2,"method":"thread/resume"}`},
		runtimetest.RecordingEntry{T: 5, Dir: "in", Line: `{"id":2,"result":{"thread":{"id":"thr-1"}}}`},
		runtimetest.RecordingEntry{T: 6, Dir: "out", Line: `{"id":3,"method":"thread/turns/list"}`},
		runtimetest.RecordingEntry{T: 7, Dir: "in", Line: `{"id":3,"result":{"data":[{"id":"turn-9","items":[]}],"nextCursor":null,"backwardsCursor":"{\"requestedThreadId\":\"thr-1\",\"rolloutOrdinal\":9,\"includeAnchor\":true,\"scope\":{\"kind\":\"turns\"}}"}}`},
	)
	b, err := New().ReadHistory(context.Background(), host, runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "thr-1"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Cursor == "turn-9" {
		t.Fatalf("last-page Cursor = %q (a turn id); the next ReadHistory sends it as thread/turns/list cursor, which only takes server-issued tokens", b.Cursor)
	}
}

// R3-9: every turn/diff/updated becomes a visible NoticeEvent carrying the
// whole cumulative diff; "turn_diff" is not a documented NoticeKind.
func TestR3TurnDiffNoticeSpam(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	diff := "--- a/x\n+++ b/x\n+1\n"
	for i := 0; i < 3; i++ {
		transport.PushStdoutLine(`{"method":"turn/diff/updated","params":{"threadId":"thr-1","turnId":"turn-1","diff":` + jsonStr(diff) + `}}`)
		diff += "+" + itoa(i) + "\n"
	}
	n := 0
	for _, ev := range collectFor(t, r, 200*time.Millisecond) {
		if e, ok := ev.(runtime.NoticeEvent); ok && e.NoticeKind == "turn_diff" {
			n++
		}
	}
	if n > 1 {
		t.Fatalf("%d timeline notices for one turn's diff", n)
	}
}

func jsonStr(s string) string { b, _ := json.Marshal(s); return string(b) }

// R3-10: thread/unsubscribe failing makes Fork return an error after the fork
// thread was already created (the caller never learns its id).
func TestR3ForkUnsubscribeFailureLosesChild(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"thread/fork"}`,
		`{"id":3,"result":{"thread":{"id":"thr-fork"}}}`,
		`OUT {"id":4,"method":"thread/unsubscribe"}`,
		`{"id":4,"error":{"code":-32603,"message":"internal"}}`,
	)
	_, r, tr, _ := openScript(t, ctx, lines)
	ref, err := r.Fork(ctx, runtime.TurnRef{})
	if err != nil || ref.NativeID != "thr-fork" {
		t.Fatalf("fork created thr-fork on disk but Fork returned ref=%+v err=%v; writes=%v", ref, err, tr.WriteLines())
	}
}

// R3-11: Fork(latest) dropped excludeTurns, so thread/fork returns the full history.
func TestR3ForkLatestHydratesTurns(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"thread/fork"}`,
		`{"id":3,"result":{"thread":{"id":"thr-fork"}}}`,
		`OUT {"id":4,"method":"thread/unsubscribe"}`,
		`{"id":4,"result":{"status":"unsubscribed"}}`,
	)
	_, r, tr, _ := openScript(t, ctx, lines)
	tr.ResetWrites()
	if _, err := r.Fork(ctx, runtime.TurnRef{}); err != nil {
		t.Fatal(err)
	}
	p := paramsOf(t, tr.WriteLines(), "thread/fork")
	if string(p["excludeTurns"]) != "true" {
		t.Fatalf("thread/fork params = %v; without excludeTurns the response carries every turn", p)
	}
}

// R3-12: mcpToolCall output comes from result live, but not in history/rewind replay.
func TestR3HistoryMcpOutputEmpty(t *testing.T) {
	item := `{"type":"mcpToolCall","id":"m1","server":"docs","tool":"search","status":"completed","result":{"content":[{"type":"text","text":"found it"}]}}`
	evs := historyEvents("turn-1", []json.RawMessage{json.RawMessage(item)}, time.Unix(0, 0))
	for _, ev := range evs {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.Output == "" {
			t.Fatalf("history mcpToolCall output empty; live path yields %q", mcpResultText(json.RawMessage(`{"content":[{"type":"text","text":"found it"}]}`)))
		}
	}
}

// R3-13: Interrupt after the holder detaches waits the full 10 s.
func TestR3InterruptWaitsAfterDetach(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	ctx := context.Background()
	_, r, tr, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		id := itoa(rpcIDOf(p))
		switch methodOf(p) {
		case "turn/start":
			x.PushStdoutLine(`{"id":` + id + `,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`)
			x.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
		case "turn/interrupt":
			x.PushStdoutLine(`{"id":` + id + `,"result":{}}`)
			go func() { time.Sleep(100 * time.Millisecond); _ = tr.Detach() }()
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	go func() {
		for range r.Events() {
		}
	}()
	start := time.Now()
	_, _ = r.Interrupt(ctx)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Interrupt kept waiting %v after the holder detached", took)
	}
}

// R3-14: Reconfigure accepts a display label and then sends it as the model id.
func TestR3ModelLabelSentAsID(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"model/list"}`,
		`{"id":3,"result":{"data":[{"id":"gpt-a","displayName":"GPT A","isDefault":true}]}}`,
		`OUT {"id":4,"method":"thread/settings/update"}`,
		`{"id":4,"result":{}}`,
	)
	_, r, tr, _ := openScript(t, ctx, lines)
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{Model: "GPT A"}); err != nil {
		t.Fatalf("err = %v", err)
	}
	p := paramsOf(t, tr.WriteLines(), "thread/settings/update")
	if string(p["model"]) != `"gpt-a"` {
		t.Fatalf("label accepted but sent model=%s", p["model"])
	}
}

// R3-15: after Attach the MCP table is empty; the next status replaces the list with one entry.
func TestR3McpTableLostOnAttach(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.PushStdoutLine(`{"method":"mcpServer/startupStatus/updated","params":{"threadId":"thr-1","name":"docs","status":"ready"}}`)
	seq := tr.PushStdoutLine(`{"method":"mcpServer/startupStatus/updated","params":{"threadId":"thr-1","name":"github","status":"ready"}}`)
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && c.State.LastSeq >= seq
	}).(runtime.CheckpointEvent)
	_ = tr.Detach()
	tr2 := tr.ResumeFrom(cp.State.LastSeq)
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, cp.State)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushStdoutLine(`{"method":"mcpServer/startupStatus/updated","params":{"threadId":"thr-1","name":"github","status":"failed","error":"x"}}`)
	m := waitEvent(t, r2, func(ev runtime.Event) bool { x, ok := ev.(runtime.SessionMetaEvent); return ok && x.McpServers != nil }).(runtime.SessionMetaEvent)
	if len(m.McpServers) != 2 {
		t.Fatalf("after Attach McpServers = %+v (docs dropped)", m.McpServers)
	}
}

var _ = errors.New
