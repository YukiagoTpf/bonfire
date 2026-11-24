package claude

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regression tests for the behaviours measured on Claude Code 2.1.325 that differ from
// what reference implementations assumed (spike report §6).

func send(t *testing.T, ctx context.Context, r runtime.Runner, in runtime.TurnInput) *runtime.SendResult {
	t.Helper()
	res, err := r.Send(ctx, in)
	if err != nil {
		t.Fatalf("Send(%q, %s): %v", in.Text, in.EffectiveWhen(), err)
	}
	return res
}

func lastWrite(t *testing.T, tr *runtimetest.ReplayTransport) string {
	t.Helper()
	ws := tr.WriteLines()
	if len(ws) == 0 {
		t.Fatal("nothing written")
	}
	return ws[len(ws)-1]
}

// §6.1, §6.2: a message without priority is read at the next tool boundary (steer);
// "later" waits for the turn to end and the CLI opens a turn for it; "now" is never sent.
func TestBusyDeliveryMatchesCLI(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "queue_parts.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())

	// 1. steer
	send(t, ctx, r, runtime.TurnInput{Text: "用 Bash 运行 sleep 8", ClientMsgID: "c1"})
	until[runtime.ToolStartedEvent](t, ctx, r, nil)
	res := send(t, ctx, r, runtime.TurnInput{Text: "只回复 B", When: runtime.WhenSteer, ClientMsgID: "c2"})
	if res.Disposition != runtime.DispositionSteered {
		t.Errorf("steer disposition = %s", res.Disposition)
	}
	if w := lastWrite(t, tr); strings.Contains(w, "priority") {
		t.Errorf("steer must be written without priority: %s", w)
	}
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	inter := find[runtime.MessageEvent](evs)
	if !slices.ContainsFunc(inter, func(m runtime.MessageEvent) bool {
		return m.Role == runtime.RoleUser && m.Interjection && m.Text == "只回复 B" && m.ClientMsgID == "c2"
	}) {
		t.Errorf("steered message not reported as interjection: %+v", inter)
	}

	// 2. after_turn
	send(t, ctx, r, runtime.TurnInput{Text: "用 Bash 运行 sleep 8 again"})
	until[runtime.ToolStartedEvent](t, ctx, r, nil)
	res = send(t, ctx, r, runtime.TurnInput{Text: "只回复 L", When: runtime.WhenAfterTurn})
	if res.Disposition != runtime.DispositionQueued || !strings.Contains(lastWrite(t, tr), `"priority":"later"`) {
		t.Errorf("after_turn: disposition %s, write %s", res.Disposition, lastWrite(t, tr))
	}
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
	starts := find[runtime.TurnStartedEvent](evs)
	if len(starts) != 1 || !starts[0].AgentInitiated || starts[0].Trigger != runtime.TriggerQueuedMessage || starts[0].TriggerMessageID != res.MessageID {
		t.Errorf("queued message should open an agent-initiated turn: %+v", starts)
	}

	// 3. a steer that arrives after the last tool boundary gets a turn of its own
	send(t, ctx, r, runtime.TurnInput{Text: "用 Bash 运行 sleep 25"})
	until[runtime.ToolStartedEvent](t, ctx, r, nil)
	res = send(t, ctx, r, runtime.TurnInput{Text: "停下，只回复 NOW", When: runtime.WhenSteer})
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
	if st := find[runtime.TurnStartedEvent](evs); len(st) != 1 || st[0].TriggerMessageID != res.MessageID {
		t.Errorf("late steer should open its own turn: %+v", st)
	}

	// 4. interrupt with a queued message: it stays queued and runs next
	send(t, ctx, r, runtime.TurnInput{Text: "用 Bash 运行 sleep 15"})
	until[runtime.ToolStartedEvent](t, ctx, r, nil)
	q := send(t, ctx, r, runtime.TurnInput{Text: "只回复 D", When: runtime.WhenAfterTurn})
	ir, err := r.Interrupt(ctx)
	if err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	if !slices.Contains(ir.StillQueued, q.MessageID) || ir.Unconfirmed {
		t.Errorf("interrupt result %+v, want still_queued %s", ir, q.MessageID)
	}
	evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
	if end := find[runtime.TurnEndedEvent](evs); end[0].Status != runtime.TurnInterrupted {
		t.Errorf("interrupted turn ended %s", end[0].Status)
	}
	evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
	if st := find[runtime.TurnStartedEvent](evs); len(st) != 1 || st[0].TriggerMessageID != q.MessageID {
		t.Errorf("queued message should run after the interrupt: %+v", st)
	}
	for _, w := range tr.WriteLines() {
		if strings.Contains(w, `"priority":"now"`) {
			t.Errorf("priority now must never be written: %s", w)
		}
	}
}

// §6.3: an API failure ends with result.subtype "success" and is_error true.
func TestAPIErrorFailsTurn(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "api_error.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	send(t, ctx, r, runtime.TurnInput{Text: "只回复 ok"})
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	if end.Status != runtime.TurnFailed || end.Error == nil || end.Error.Kind != "network" || !strings.Contains(end.Error.Message, "ECONNREFUSED") {
		t.Errorf("turn end = %+v / %+v", end, end.Error)
	}
	for _, m := range find[runtime.MessageEvent](evs) {
		if strings.Contains(m.Text, "API Error") {
			t.Errorf("CLI error text surfaced as an assistant message: %q", m.Text)
		}
	}
	if n := find[runtime.NoticeEvent](evs); len(n) == 0 || n[0].NoticeKind != "api_error" || n[0].APIError == nil || !n[0].APIError.Temporary {
		t.Errorf("api_retry should be a temporary api_error notice: %+v", n)
	}
}

// §6.4: system/init comes once per turn and never before the first message, so Open
// relies on the initialize answer alone.
func TestOpenNeedsOnlyInitializeAnswer(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, host, r := openOn(t, sc.Transport, defaultReq())
	if r.Ref().NativeID != fixtureSession {
		t.Errorf("Ref = %+v, want the --session-id the adapter chose", r.Ref())
	}
	if c := r.Caps(); !c.Steer || !c.Approval || c.RewindFiles {
		t.Errorf("caps after handshake: %+v", c)
	}
	models, _ := r.Models(ctx)
	cmds, _ := r.Commands(ctx)
	if len(models) != 2 || len(cmds) != 2 {
		t.Errorf("models %v commands %v", models, cmds)
	}
	evs := until[runtime.CommandsUpdatedEvent](t, ctx, r, nil)
	if b := find[runtime.SessionBoundEvent](evs); len(b) != 1 || b[0].Ref.NativeID != fixtureSession {
		t.Errorf("bound events %+v", b)
	}
	if m := find[runtime.SessionMetaEvent](evs); len(m) != 1 || m[0].PermissionMode != "default" {
		t.Errorf("meta events %+v", m)
	}
	call, _ := host.LastSpawn()
	argv := strings.Join(call.Spec.Argv, " ")
	for _, want := range []string{"-p", "--input-format stream-json", "--output-format stream-json", "--verbose",
		"--include-partial-messages", "--replay-user-messages", "--permission-prompt-tool=stdio",
		"--session-id " + fixtureSession, "--thinking-display summarized"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	// Decisions A-Cl-1, B-2: user configuration stays on, no hooks are registered, and
	// bypass is only offered when asked for. Prompt suggestions were never emitted (§6.16).
	for _, bad := range []string{"--bare", "--prompt-suggestions", "--allow-dangerously-skip-permissions", "--dangerously-skip-permissions"} {
		if strings.Contains(argv, bad) {
			t.Errorf("argv %q contains %q", argv, bad)
		}
	}
	if w := sc.Transport.WriteLines()[0]; strings.Contains(w, "hooks") || !strings.Contains(w, `"perTaskStopAffordance":true`) {
		t.Errorf("initialize = %s", w)
	}
	if r.Caps().PromptSuggestion {
		t.Error("PromptSuggestion declared but never observed")
	}
}

// §6.5: set_model accepts any string, so Reconfigure checks names first.
func TestReconfigureValidates(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "controls.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	tr.ResetWrites()
	for _, bad := range []runtime.SessionOptions{{Model: "no-such-model-xyz"}, {Effort: "turbo"}, {PermissionMode: "bogus"}} {
		if _, err := r.Reconfigure(ctx, bad); !errors.Is(err, runtime.ErrInvalidOption) {
			t.Errorf("Reconfigure(%+v) err = %v, want ErrInvalidOption", bad, err)
		}
	}
	if res, err := r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "bypassPermissions"}); err != nil || !res.RequiresRestart {
		t.Errorf("bypass without the launch flag: %+v %v", res, err)
	}
	if n := len(tr.Writes()); n != 0 {
		t.Fatalf("rejected options wrote %d lines", n)
	}
	res, err := r.Reconfigure(ctx, runtime.SessionOptions{Model: "sonnet"})
	if err != nil || res.Applied.Model == "" || res.EffectiveNextTurn {
		t.Fatalf("set_model: %+v %v", res, err)
	}
	if res, err = r.Reconfigure(ctx, runtime.SessionOptions{Effort: "low"}); err != nil || res.Applied.Effort != "low" {
		t.Fatalf("effort: %+v %v", res, err)
	}
	if res, err = r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "acceptEdits"}); err != nil || res.Applied.PermissionMode != "acceptEdits" {
		t.Fatalf("permission mode: %+v %v", res, err)
	}
	ws := strings.Join(tr.WriteLines(), "\n")
	for _, want := range []string{`"subtype":"set_model"`, `"effortLevel":"low"`, `"mode":"acceptEdits"`} {
		if !strings.Contains(ws, want) {
			t.Errorf("writes lack %s:\n%s", want, ws)
		}
	}
}

// §6.6, decision A-Cl-3: the lasting option passes the CLI's suggestions back unchanged,
// including a project-file destination.
func TestAllowAlwaysKeepsAgentSuggestions(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(without(load(t, "permission_bash.jsonl"), isUserWrite)...)
	_, _, r := openOn(t, tr, defaultReq())
	evs := until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	op := find[runtime.InteractionOpenedEvent](evs)[0]
	if op.Permission == nil || len(op.Permission.Options) != 3 {
		t.Fatalf("permission card %+v", op.Permission)
	}
	always := op.Permission.Options[1]
	if always.ID != optAllowAlways || always.Kind != runtime.PermAllowAlways || !strings.Contains(always.ScopeNote, "settings.local.json") {
		t.Errorf("always option %+v", always)
	}
	tr.ResetWrites()
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllowAlways}}); err != nil {
		t.Fatal(err)
	}
	w := lastWrite(t, tr)
	if !strings.Contains(w, `"updatedPermissions":[{"type":"addRules","rules":[{"toolName":"Bash"`) || !strings.Contains(w, `"destination":"localSettings"}]`) {
		t.Errorf("always write %s", w)
	}

	// Write/Edit suggest a session mode switch instead.
	tr2 := runtimetest.NewReplayTransport(without(load(t, "permission_write.jsonl"), isUserWrite)...)
	_, _, r2 := openOn(t, tr2, defaultReq())
	op2 := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r2, nil))[0]
	if o := op2.Permission.Options[1]; o.Kind != runtime.PermAllowSession || !strings.Contains(o.ScopeNote, "acceptEdits") {
		t.Errorf("Write always option %+v", o)
	}
	tr2.ResetWrites()
	if err := r2.Respond(ctx, op2.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optDeny, Message: "不要写这个文件"}}); err != nil {
		t.Fatal(err)
	}
	if w := lastWrite(t, tr2); !strings.Contains(w, `"behavior":"deny"`) || !strings.Contains(w, "不要写这个文件") || !strings.Contains(w, `"interrupt":false`) {
		t.Errorf("deny write %s", w)
	}
}

// §6.10: tool sets change between releases; kinds fall back, diffs come from tool_use_result.
func TestToolKindsAndDiff(t *testing.T) {
	if toolKind("Grep") != runtime.ToolSearch || toolKind("SomeFutureTool") != runtime.ToolOther || toolKind("Workflow") != runtime.ToolAgent {
		t.Error("tool kind mapping")
	}
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "tools_write_edit.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	send(t, ctx, r, runtime.TurnInput{Text: "write"})
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	send(t, ctx, r, runtime.TurnInput{Text: "edit"})
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	var edit *runtime.ToolCompletedEvent
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.Diff != "" {
			edit = &c
		}
	}
	if edit == nil || edit.Diff != "@@ -1,1 +1,1 @@\n-one\n+two\n" || edit.LinesAdded != 1 || edit.LinesRemoved != 1 || !strings.HasSuffix(edit.FilePath, "r.txt") {
		t.Errorf("edit completion %+v", edit)
	}
}

// §6.11: summarized thinking needs a hidden flag; a CLI that rejects it is restarted
// without it.
func TestThinkingDisplay(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "thinking_summary.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	send(t, ctx, r, runtime.TurnInput{Text: "17*23"})
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	th := find[runtime.ThinkingEvent](evs)
	if len(th) != 1 || !strings.Contains(th[0].Text, "391") || len(find[runtime.ThinkingDeltaEvent](evs)) == 0 {
		t.Errorf("thinking events %+v", th)
	}

	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	var argvs [][]string
	host.OnSpawn = func(_ context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
		argvs = append(argvs, spec.Argv)
		if len(argvs) == 1 {
			bad := runtimetest.NewManualTransport()
			bad.SetOnWrite(func(_ []byte, tr *runtimetest.ReplayTransport) {
				tr.PushStderr([]byte("error: unknown option '--thinking-display'\n"))
				tr.PushExit(1, "")
			})
			return runtime.SpawnResult{Transport: bad, HolderID: "h1"}, nil
		}
		return runtime.SpawnResult{Transport: manualScenario(nil).Transport, HolderID: "h2"}, nil
	}
	r2, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatalf("Open with fallback: %v", err)
	}
	// The retry must not write into the first launch's argv.
	if len(argvs) != 2 || !slices.Contains(argvs[0], "--thinking-display") || slices.Contains(argvs[1], "--thinking-display") || r2.Caps().StreamThinking {
		t.Errorf("fallback argv %q caps %+v", argvs, r2.Caps())
	}
}

func fixtureConfigHost(t *testing.T) *runtimetest.FakeHost {
	host := runtimetest.NewFakeHost(t)
	cfg, err := filepath.Abs(filepath.Join("testdata", "claude-config"))
	if err != nil {
		t.Fatal(err)
	}
	env := host.AmbientEnvCopy()
	env["CLAUDE_CONFIG_DIR"] = cfg
	host.SetAmbientEnv(env)
	return host
}

// §6.12, decision A-Cl-4: files rewind in-process; the conversation continues under a new
// id that the next Open creates with --resume-session-at and --fork-session.
func TestRewindAndFork(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "rewind_files.jsonl")...)
	ad := newTestAdapter()
	host := fixtureConfigHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h1"}, nil
	}
	req := defaultReq()
	req.EnableFileCheckpointing = true
	r, err := ad.Open(ctx, host, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Detach() })
	if call, _ := host.LastSpawn(); call.Spec.Env["CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"] != "true" || !r.Caps().RewindFiles {
		t.Fatalf("checkpointing not enabled: %+v", call.Spec.Env)
	}
	for _, p := range []string{"U1", "U2", "U3", "U4"} {
		send(t, ctx, r, runtime.TurnInput{Text: p})
		until[runtime.TurnEndedEvent](t, ctx, r, nil)
	}
	u2 := runtime.TurnRef{Anchor: uuidN(3)}
	dry, err := r.Rewind(ctx, runtime.RewindReq{Target: u2, RestoreCode: true, DryRun: true})
	if err != nil || dry.NewRef != nil || dry.CodeRestored || len(dry.FilesChanged) != 1 || dry.Insertions != 1 {
		t.Fatalf("dry run %+v %v", dry, err)
	}
	res, err := r.Rewind(ctx, runtime.RewindReq{Target: u2, RestoreCode: true})
	if err != nil || !res.CodeRestored || res.NewRef == nil {
		t.Fatalf("rewind %+v %v", res, err)
	}
	if !strings.Contains(lastWrite(t, tr), `"user_message_id":"`+uuidN(3)+`"`) {
		t.Errorf("rewind_files write %s", lastWrite(t, tr))
	}
	rec, _, ok := ad.readFork(host, res.NewRef.NativeID)
	// The conversation is cut after U1's final answer.
	if !ok || rec.Source != fixtureSession || rec.ResumeAt != "799d9498-80cc-4b99-9e67-277a09d52df4" {
		t.Fatalf("fork record %+v", rec)
	}

	// Opening the new id launches the fork.
	open2 := manualScenario(nil)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: open2.Transport, HolderID: "h2"}, nil
	}
	req2 := defaultReq()
	req2.ResumeNativeID = res.NewRef.NativeID
	r2, err := ad.Open(ctx, host, req2)
	if err != nil {
		t.Fatal(err)
	}
	call, _ := host.LastSpawn()
	argv := strings.Join(call.Spec.Argv, " ")
	if !strings.Contains(argv, "--resume "+fixtureSession+" --resume-session-at 799d9498-80cc-4b99-9e67-277a09d52df4 --fork-session --session-id "+res.NewRef.NativeID) {
		t.Errorf("fork argv %q", argv)
	}
	b := find[runtime.SessionBoundEvent](until[runtime.SessionBoundEvent](t, ctx, r2, nil))[0]
	if b.Ref != *res.NewRef || b.ContinuedFrom != "claude:"+fixtureSession {
		t.Errorf("bound %+v", b)
	}

	// Fork through the end of U1, and from the latest point.
	ref, err := r.Fork(ctx, runtime.TurnRef{Anchor: uuidN(2)})
	if err != nil {
		t.Fatal(err)
	}
	if rec, _, _ := ad.readFork(host, ref.NativeID); rec.ResumeAt != "799d9498-80cc-4b99-9e67-277a09d52df4" {
		t.Errorf("fork-from-turn record %+v", rec)
	}
	ref, err = r.Fork(ctx, runtime.TurnRef{})
	if rec, _, _ := ad.readFork(host, ref.NativeID); err != nil || rec.ResumeAt != "" || rec.Source != fixtureSession {
		t.Errorf("fork-latest record %+v %v", rec, err)
	}
}

// §6.13: when a background task ends the CLI opens a turn without any message from us.
func TestBackgroundWakeTurn(t *testing.T) {
	ctx := ctx5(t)
	es := load(t, "background_wake.jsonl")
	_, tail := cut(es, func(e runtimetest.RecordingEntry) bool {
		return e.Dir == "out" && strings.Contains(e.Line, `"subtype":"stop_task"`)
	})
	tr := runtimetest.NewReplayTransport(initEntries(t)...)
	_, _, r := openOn(t, tr, defaultReq())
	pushIn(tr, tail)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	st := find[runtime.TurnStartedEvent](evs)
	if len(st) != 1 || st[0].Trigger != runtime.TriggerBackgroundWake || st[0].TriggerTaskID != "bdtlvoct0" || strings.Contains(st[0].Prompt, "<task-notification>") {
		t.Errorf("wake turn %+v", st)
	}
}

// §6.14: a card the CLI withdraws (another answerer, or the turn stopped) closes here too.
func TestCancelledCardCloses(t *testing.T) {
	ctx := ctx5(t)
	first, _ := cut(without(load(t, "permission_bash.jsonl"), isUserWrite), func(e runtimetest.RecordingEntry) bool {
		return e.Dir == "in" && strings.Contains(e.Line, `"subtype":"can_use_tool"`)
	})
	tr := runtimetest.NewReplayTransport(first...)
	_, _, r := openOn(t, tr, defaultReq())
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.PushStdoutLine(`{"type":"control_cancel_request","request_id":"` + op.NativeRequestID + `"}`)
	cl := find[runtime.InteractionClosedEvent](until[runtime.InteractionClosedEvent](t, ctx, r, nil))[0]
	if cl.ID != op.ID || cl.Reason != runtime.IxCancelled {
		t.Errorf("closed %+v", cl)
	}
	err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}})
	if !errors.Is(err, runtime.ErrInteractionExpired) {
		t.Errorf("Respond after cancel: %v", err)
	}
}

// A plan sent back for revision keeps the turn going and comes back as a new card;
// abandoning it stops the turn. Modes the session was not launched for are refused.
func TestPlanReviseAndAbandon(t *testing.T) {
	ctx := ctx5(t)
	es := load(t, "plan_revise.jsonl")
	n, end := 0, len(es)
	for i, e := range es {
		if e.Dir == "in" && strings.Contains(e.Line, `"subtype":"can_use_tool"`) {
			if n++; n == 2 {
				end = i + 1
				break
			}
		}
	}
	tr := runtimetest.NewReplayTransport(es[:end]...)
	req := defaultReq()
	req.Options.PermissionMode = "plan"
	_, _, r := openOn(t, tr, req)
	send(t, ctx, r, runtime.TurnInput{Text: "plan"})
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if op.Kind != runtime.InteractionPlan || op.Plan == nil || !strings.Contains(op.Plan.Markdown, "plan.txt") || !op.Plan.AllowModeSwitch ||
		slices.Contains(op.Plan.AllowedModes, "plan") || slices.Contains(op.Plan.AllowedModes, "bypassPermissions") || !slices.Contains(op.Plan.AllowedModes, "acceptEdits") {
		t.Fatalf("plan card %+v / %+v", op, op.Plan)
	}
	tr.ResetWrites()
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPlan, Plan: &runtime.PlanDecision{Action: runtime.PlanRevise, Feedback: "再加一步"}}); err != nil {
		t.Fatal(err)
	}
	if w := lastWrite(t, tr); !strings.Contains(w, `"behavior":"deny"`) || !strings.Contains(w, `"interrupt":false`) || !strings.Contains(w, "再加一步") {
		t.Errorf("revise write %s", w)
	}
	evs := until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	if cl := find[runtime.InteractionClosedEvent](evs); len(cl) != 1 || cl[0].ID != op.ID || cl[0].Reason != runtime.IxResolved {
		t.Errorf("first card closed %+v", cl)
	}
	op2 := find[runtime.InteractionOpenedEvent](evs)[0]
	if op2.ID == op.ID || !strings.Contains(op2.Plan.Markdown, "plan2.txt") {
		t.Errorf("revised plan card %+v", op2.Plan)
	}
	tr.ResetWrites()
	bad := runtime.Resolution{Kind: runtime.InteractionPlan, Plan: &runtime.PlanDecision{Action: runtime.PlanApprove, Mode: "bypassPermissions"}}
	if err := r.Respond(ctx, op2.ID, bad); !errors.Is(err, runtime.ErrInvalidOption) || len(tr.Writes()) != 0 {
		t.Errorf("approve into bypass: %v, %d writes", err, len(tr.Writes()))
	}
	if err := r.Respond(ctx, op2.ID, runtime.Resolution{Kind: runtime.InteractionPlan, Plan: &runtime.PlanDecision{Action: runtime.PlanAbandon}}); err != nil {
		t.Fatal(err)
	}
	if w := lastWrite(t, tr); !strings.Contains(w, `"behavior":"deny"`) || !strings.Contains(w, `"interrupt":true`) {
		t.Errorf("abandon write %s", w)
	}
}

// Pitfall 14: a card opened before a daemon restart is shown again after Attach, with
// the same id and content, and can be answered there.
func TestAttachKeepsOpenCard(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(without(load(t, "permission_bash.jsonl"), isUserWrite)...)
	ad, host, r := openOn(t, tr, defaultReq())
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	// Restart from the checkpoint that follows the card, as runtimeenv would.
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, nil))
	st := cps[len(cps)-1].State
	if st.ActiveTurnID == "" || st.LastSeq == 0 {
		t.Fatalf("state %+v", st)
	}
	_ = tr.Detach()
	tr2 := tr.ResumeFrom(0) // the holder replays everything; the runner skips Seq <= LastSeq
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	again := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r2, nil))[0]
	if again.Seq <= op.Seq {
		t.Errorf("re-shown card Seq %d does not continue after %d", again.Seq, op.Seq)
	}
	again.EventMeta, op.EventMeta = runtime.EventMeta{}, runtime.EventMeta{}
	if !reflect.DeepEqual(again, op) {
		t.Errorf("re-shown card differs:\n got %+v\nwant %+v", again, op)
	}
	if err := r2.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Fatalf("Respond after Attach: %v", err)
	}
	evs := until[runtime.TurnEndedEvent](t, ctx, r2, nil)
	if len(find[runtime.InteractionOpenedEvent](evs)) != 0 {
		t.Error("replayed frames opened the card once more")
	}
	if cl := find[runtime.InteractionClosedEvent](evs); len(cl) != 1 || cl[0].Reason != runtime.IxResolved {
		t.Errorf("closed %+v", cl)
	}
}

// Decision A-Cl-2: /btw is the side_question control request.
func TestSideQuestion(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "side_question.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	send(t, ctx, r, runtime.TurnInput{Text: "记住暗号是 maple"})
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	res, err := r.SideQuestion(ctx, runtime.SideQuestionReq{Question: "暗号是什么？只回复它"})
	if err != nil || res.Answer != "maple" {
		t.Fatalf("side question %+v %v", res, err)
	}
}

func TestImageAttachment(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "image.jsonl")...)
	_, host, r := openOn(t, tr, defaultReq())
	host.SeedBlob(r.Ref().SessionID(), "blob1", "image/png", []byte("\x89PNG fake"))
	send(t, ctx, r, runtime.TurnInput{Text: "这张图是什么颜色？", Attachments: []runtime.Attachment{{BlobID: "blob1", Name: "red.png", Mime: "image/png"}}})
	if w := lastWrite(t, tr); !strings.Contains(w, `"type":"image"`) || !strings.Contains(w, `"media_type":"image/png"`) {
		t.Errorf("image write %s", w)
	}
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	if m := find[runtime.MessageEvent](evs); len(m) == 0 || m[len(m)-1].Text != "红色" {
		t.Errorf("answer %+v", m)
	}
}

func TestSubagentAndWorkflow(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "subagent_background.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	send(t, ctx, r, runtime.TurnInput{Text: "subagent"})
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	var agentTool string
	for _, s := range find[runtime.ToolStartedEvent](evs) {
		if s.ToolName == "Agent" && s.ToolKind == runtime.ToolAgent {
			agentTool = s.ToolUseID
		}
	}
	sub := slices.ContainsFunc(find[runtime.MessageEvent](evs), func(m runtime.MessageEvent) bool {
		return m.Role == runtime.RoleAssistant && m.ParentToolUseID == agentTool && m.Text == "sub-ok"
	})
	if agentTool == "" || !sub {
		t.Errorf("subagent output not attributed to its Agent call (%q)", agentTool)
	}
	// This subagent ran in the foreground (is_backgrounded false): part of the turn, not
	// background work.
	if bt := find[runtime.BackgroundTaskEvent](evs); len(bt) != 0 {
		t.Errorf("foreground subagent shown as background work: %+v", bt)
	}

	tr2 := runtimetest.NewReplayTransport(load(t, "workflow.jsonl")...)
	_, _, r2 := openOn(t, tr2, defaultReq())
	send(t, ctx, r2, runtime.TurnInput{Text: "workflow"})
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r2, nil))[0]
	if err := r2.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Fatal(err)
	}
	evs = until[runtime.BackgroundTaskEvent](t, ctx, r2, func(e runtime.BackgroundTaskEvent) bool { return e.Task.State == "completed" })
	last := find[runtime.BackgroundTaskEvent](evs)
	done := last[len(last)-1].Task
	if done.Kind != runtime.BgWorkflow || len(done.WorkflowProgress) != 1 || done.WorkflowProgress[0].Status != "completed" || done.WorkflowProgress[0].Detail != "wf-ok" {
		t.Errorf("workflow task %+v", done)
	}
}

// /clear switches the process to a new session id.
func TestClearContinuesUnderNewID(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "clear_reset.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	for _, p := range []string{"记住暗号 alpha", "暗号是什么"} {
		send(t, ctx, r, runtime.TurnInput{Text: p})
		until[runtime.TurnEndedEvent](t, ctx, r, nil)
	}
	send(t, ctx, r, runtime.TurnInput{Text: "/clear"})
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	b := find[runtime.SessionBoundEvent](evs)
	if len(b) != 1 || b[0].ContinuedFrom != "claude:"+fixtureSession || b[0].Ref.NativeID == fixtureSession || r.Ref() != b[0].Ref {
		t.Errorf("bound after /clear %+v (ref %v)", b, r.Ref())
	}
}

// Local commands and /compact sent as messages.
func TestSlashCommandsAndCompact(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(load(t, "slash_commands.jsonl")...)
	_, _, r := openOn(t, tr, defaultReq())
	var all []runtime.Event
	for _, p := range []string{"只回复 ok", "/context", "/model sonnet", "/effort low", "/spike-cmd 参数1", "/btw 1+1"} {
		send(t, ctx, r, runtime.TurnInput{Text: p})
		all = append(all, until[runtime.TurnEndedEvent](t, ctx, r, nil)...)
	}
	if !slices.ContainsFunc(find[runtime.NoticeEvent](all), func(n runtime.NoticeEvent) bool {
		return n.NoticeKind == "local_command" && strings.Contains(n.Text, "Context Usage")
	}) {
		t.Error("/context output missing")
	}
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	if st := find[runtime.TurnStartedEvent](evs); len(st) != 1 || st[0].Trigger != runtime.TriggerCompaction {
		t.Errorf("compaction turn %+v", st)
	}
	n := find[runtime.NoticeEvent](evs)
	if !slices.ContainsFunc(n, func(n runtime.NoticeEvent) bool {
		return n.NoticeKind == "compacted" && n.Compaction != nil && n.Compaction.Manual && n.Compaction.TokensBefore == 22485
	}) {
		t.Errorf("compaction notice %+v", n)
	}
	var on, off bool
	for _, m := range find[runtime.SessionMetaEvent](evs) {
		if m.Compacting != nil {
			on, off = on || *m.Compacting, off || !*m.Compacting
		}
	}
	if !on || !off {
		t.Error("compacting indicator not toggled")
	}
}

func TestImportFromTranscripts(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := fixtureConfigHost(t)
	list, err := ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: "/home/me/project", Limit: 5})
	if err != nil || len(list) != 1 || list[0].Ref.NativeID != fixtureSession || !strings.HasPrefix(list[0].Title, "用 Write 新建 r.txt") || list[0].Cwd != "/home/me/project" {
		t.Fatalf("ListSessions %+v %v", list, err)
	}
	b, err := ad.ReadHistory(ctx, host, list[0].Ref, "", "")
	if err != nil {
		t.Fatal(err)
	}
	starts := find[runtime.TurnStartedEvent](b.Events)
	ends := find[runtime.TurnEndedEvent](b.Events)
	if len(starts) < 4 || starts[0].NativeAnchor != uuidN(2) || len(ends) != len(starts) || strings.HasSuffix(b.Cursor, ":open") {
		t.Errorf("history: %d starts, %d ends, cursor %q", len(starts), len(ends), b.Cursor)
	}
	var diff bool
	for _, c := range find[runtime.ToolCompletedEvent](b.Events) {
		diff = diff || c.Diff != ""
	}
	if !diff {
		t.Error("history lost the Edit diff")
	}
	again, err := ad.ReadHistory(ctx, host, list[0].Ref, b.HistoryID, b.Cursor)
	if err != nil || len(again.Events) != 0 || again.Reset {
		t.Errorf("read after cursor %+v %v", again, err)
	}
	if _, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindClaude, NativeID: uuidN(99)}, "", ""); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("missing session err = %v", err)
	}
}

// Probe reads `claude --version` only.
func TestProbe(t *testing.T) {
	ctx := ctx5(t)
	host := runtimetest.NewFakeHost(t)
	host.OnRunOnce = func(_ context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
		if strings.Join(spec.Argv, " ") != "claude --version" {
			t.Errorf("probe argv %q", spec.Argv)
		}
		return []byte("2.1.324 (Claude Code)\n"), nil, 0, nil
	}
	res, err := newTestAdapter().Probe(ctx, host, runtime.LauncherConfig{Command: []string{"claude"}})
	if err != nil || !res.Found || res.OK || res.Version != "2.1.324" || len(res.Notes) == 0 {
		t.Errorf("probe %+v %v", res, err)
	}
	if compareVersions("2.1.325", MinVersion) != 0 || compareVersions("2.2.0", MinVersion) != 1 || compareVersions("2.1.99", MinVersion) != -1 {
		t.Error("version compare")
	}
}
