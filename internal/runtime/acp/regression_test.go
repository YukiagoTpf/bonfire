package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func loadFixtureTransport(t *testing.T, relPath string) *runtimetest.ReplayTransport {
	t.Helper()
	entries, err := runtimetest.LoadRecording(filepath.Join("testdata", relPath))
	if err != nil {
		t.Fatalf("LoadRecording(%s): %v", relPath, err)
	}
	return runtimetest.NewReplayTransport(entries...)
}

func makePNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	for y := range h {
		for x := range w {
			img.Set(x, y, red)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// --- Agy regression tests (REPORT.md §6 + A-ACP-*) ---

func TestAgyLaunchCapsAndSystemPromptAppend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
	host := runtimetest.NewFakeHost(t)
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-agy-1"}, nil
	}

	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "s1",
		Cwd:        "/home/me/proj",
		Launcher: runtime.LauncherConfig{
			Agent:   runtime.KindAgy,
			Command: []string{"agy", "acp", "--process-per-session"},
		},
		AppendSystemPrompt: "Bonfire brief",
		ExtraReadDirs:      []string{"/home/me/.bonfire/inbox/s1"},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	spawn, ok := host.LastSpawn()
	if !ok {
		t.Fatalf("expected Host.Spawn call")
	}
	if slices.Contains(spawn.Spec.Argv, "--process-per-session") {
		t.Fatalf("Agy must strip --process-per-session (A-ACP-1), got argv=%v", spawn.Spec.Argv)
	}
	if !slices.Contains(spawn.Spec.Argv, "--add-dir") {
		t.Errorf("expected --add-dir in argv=%v", spawn.Spec.Argv)
	}

	writes := tr.WriteLines()
	if len(writes) < 2 {
		t.Fatalf("expected initialize + session/new writes, got %d", len(writes))
	}
	// Verify initialize never advertises fs or terminal, and advertises elicitation.form (A-ACP-2).
	if strings.Contains(writes[0], `"fs"`) || strings.Contains(writes[0], `"terminal"`) {
		t.Errorf("initialize must not declare fs or terminal: %s", writes[0])
	}
	if !strings.Contains(writes[0], `"elicitation"`) {
		t.Errorf("initialize must declare elicitation.form: %s", writes[0])
	}
	// Verify session/new carries _meta.antigravity.systemPrompt.append (A-ACP-5).
	if !strings.Contains(writes[1], `"Bonfire brief"`) || !strings.Contains(writes[1], `"antigravity"`) {
		t.Errorf("session/new missing antigravity systemPrompt.append: %s", writes[1])
	}
	if !r.Caps().AppendSystemPrompt {
		t.Errorf("expected Runner.Caps().AppendSystemPrompt=true after handshake")
	}
}

func TestAgySessionListClientSideCwdFilter(t *testing.T) {
	ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
	raw := []runtime.NativeSession{
		{Ref: runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "s1"}, Cwd: "/home/me/proj", Title: "Mine"},
		{Ref: runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "s2"}, Cwd: "/home/me/other", Title: "Other"},
		{Ref: runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "s3"}, Cwd: "/home/me/proj/", Title: "Mine trailing slash"},
	}
	got := ad.FilterSessions(raw, runtime.SessionFilter{Cwd: "/home/me/proj", Limit: 1})
	if len(got) != 1 || got[0].Ref.NativeID != "s1" {
		t.Fatalf("FilterSessions = %+v, want [s1]", got)
	}
	gotAll := ad.FilterSessions(raw, runtime.SessionFilter{Cwd: "/home/me/proj"})
	if len(gotAll) != 2 {
		t.Fatalf("FilterSessions len = %d, want 2", len(gotAll))
	}
}

func TestAgyCancelHasNoIDAndSteerNeverCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
	host := runtimetest.NewFakeHost(t)
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-agy-steer"}, nil
	}

	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s1", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", When: runtime.WhenNowIfIdle}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	tr.ResetWrites()

	// Mid-turn steer must send session/prompt directly WITHOUT session/cancel (A-ACP-6).
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("Send(WhenSteer) = (%+v, %v)", res, err)
	}
	writes := tr.WriteLines()
	if len(writes) != 1 || !strings.Contains(writes[0], `"session/prompt"`) || strings.Contains(writes[0], `"session/cancel"`) {
		t.Fatalf("Agy steer must write only session/prompt without cancel: %v", writes)
	}

	// Interrupt must emit JSON-RPC notification strictly WITHOUT "id" (A-ACP-3).
	tr.ResetWrites()
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	cancelWrites := tr.WriteLines()
	if len(cancelWrites) != 1 {
		t.Fatalf("expected 1 cancel write, got %v", cancelWrites)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(cancelWrites[0]), &m); err != nil {
		t.Fatalf("invalid cancel JSON: %v", err)
	}
	if _, hasID := m["id"]; hasID {
		t.Fatalf("session/cancel notification MUST NOT include id: %s", cancelWrites[0])
	}
	if m["method"] != "session/cancel" {
		t.Fatalf("unexpected cancel method: %v", m["method"])
	}
}

func TestAgyFixtureReplayElicitationAndDiffAndBgCmd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Replay sanitized Agy elicitation form fixture (05-question-elicit.jsonl).
	t.Run("elicitation_form_fixture", func(t *testing.T) {
		tr := loadFixtureTransport(t, "agy/05-question-elicit.jsonl")
		ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-fix-elicit"}, nil
		}
		r, err := ad.Open(ctx, host, runtime.OpenReq{
			SessionKey: "s1",
			Cwd:        "/home/me/proj",
			Options:    runtime.SessionOptions{Model: "gemini-3.8-flash"},
		})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "ask", When: runtime.WhenNowIfIdle}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ix, ok := ev.(runtime.InteractionOpenedEvent)
			return ok && ix.Kind == runtime.InteractionForm
		})
		opened := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
		if opened.Form == nil || len(opened.Form.RequestedSchema) == 0 {
			t.Fatalf("expected FormReq with RequestedSchema, got %+v", opened)
		}
		if err := r.Respond(ctx, opened.ID, runtime.Resolution{
			Kind: runtime.InteractionForm,
			Form: &runtime.FormDecision{Action: runtime.FormAccept, Content: map[string]any{"q1": "1"}},
		}); err != nil {
			t.Fatalf("Respond(FormAccept): %v", err)
		}
		rest := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		var sawA bool
		for _, ev := range rest {
			if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleAssistant && strings.Contains(m.Text, "A") {
				sawA = true
			}
		}
		if !sawA {
			t.Errorf("expected assistant reply containing A after form acceptance")
		}
	})

	// 2. Replay sanitized Agy 8s background command fixture (10-bg-cmd.jsonl).
	t.Run("bg_cmd_long_fixture", func(t *testing.T) {
		tr := loadFixtureTransport(t, "agy/10-bg-cmd.jsonl")
		ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-fix-bg"}, nil
		}
		r, err := ad.Open(ctx, host, runtime.OpenReq{
			SessionKey: "s2",
			Cwd:        "/home/me/proj",
			Options:    runtime.SessionOptions{Model: "gemini-3.8-flash"},
		})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "bg", When: runtime.WhenNowIfIdle}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		var sawWakeText bool
		for _, ev := range evs {
			if m, ok := ev.(runtime.MessageEvent); ok && strings.Contains(m.Text, "AGY_BG_LONG_WAKE") {
				sawWakeText = true
			}
		}
		if !sawWakeText {
			t.Errorf("expected AGY_BG_LONG_WAKE in replayed 10-bg-cmd.jsonl messages")
		}
	})
}

func TestAgyUpdateStepsAndScheduleIdleBlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
	host := runtimetest.NewFakeHost(t)
	tr := handshakeEntries(agyInitResp, agyNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-agy-steps"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s1", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "plan", When: runtime.WhenNowIfIdle}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-steps","name":"update_steps","kind":"other","status":"in_progress","rawInput":{"steps":[{"title":"Step A","status":"done"},{"title":"Step B","status":"in_progress"}]}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-steps","status":"completed"}}}`)
	// A daemon cron schedule stays in_progress after its turn (agy 1.5.16 recordings); a
	// completed status inside the creating turn would mean it already ended (acp-fix6).
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-sched","name":"schedule","kind":"other","status":"in_progress","title":"Run schedule","rawInput":{"CronExpression":"0 9 * * *","IsDaemon":true,"Prompt":"daily check"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)

	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	var sawTodo bool
	for _, ev := range evs {
		if td, ok := ev.(runtime.TodoUpdatedEvent); ok && len(td.Items) == 2 && td.Items[0].Status == runtime.TodoDone && td.Items[1].Status == runtime.TodoInProgress {
			sawTodo = true
		}
	}
	if !sawTodo {
		t.Errorf("expected TodoUpdatedEvent from Agy update_steps")
	}
	// After observing schedule tool, CanIdleRelease must conservatively return false (Rule 5).
	if ok, _ := r.CanIdleRelease(); ok {
		t.Errorf("CanIdleRelease() = true after Agy schedule tool, want false")
	}
}

func TestAgyVersionGateRejectsOldCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
	host := runtimetest.NewFakeHost(t)
	oldInit := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{},"agentInfo":{"name":"Antigravity ACP Server","version":"1.4.0"}}}`
	tr := handshakeEntries(oldInit, agyNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-old"}, nil
	}
	if _, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s1", Cwd: "/home/me/proj"}); !errors.Is(err, runtime.ErrVersionTooOld) {
		t.Fatalf("Open(1.4.0) err = %v, want ErrVersionTooOld", err)
	}
}

// --- Grok regression tests (REPORT.md §6 + A-ACP-*) ---

func TestGrokLaunchNoLeaderAndClientTypeExtension(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewGrokAdapter()
	host := runtimetest.NewFakeHost(t)
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-grok-1"}, nil
	}

	_, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "g1",
		Cwd:        "/home/me/proj",
		Launcher: runtime.LauncherConfig{
			Agent:   runtime.KindGrok,
			Command: []string{"grok", "agent", "--leader", "stdio"},
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	spawn, ok := host.LastSpawn()
	if !ok {
		t.Fatalf("expected Host.Spawn")
	}
	if slices.Contains(spawn.Spec.Argv, "--leader") || !slices.Contains(spawn.Spec.Argv, "--no-leader") {
		t.Fatalf("Grok must always enforce --no-leader (A-ACP-1), got argv=%v", spawn.Spec.Argv)
	}
	if spawn.Spec.Env["GROK_DISABLE_AUTOUPDATER"] != "1" {
		t.Errorf("expected GROK_DISABLE_AUTOUPDATER=1 in launch env, got %v", spawn.Spec.Env)
	}
	writes := tr.WriteLines()
	if len(writes) == 0 || !strings.Contains(writes[0], `"clientType":"extension"`) {
		t.Errorf("Grok initialize missing _meta.clientType=extension: %v", writes)
	}
	if strings.Contains(writes[0], `"fs"`) || strings.Contains(writes[0], `"terminal"`) {
		t.Errorf("Grok initialize must not declare fs or terminal: %s", writes[0])
	}
}

func TestGrokImageSizeValidation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewGrokAdapter()
	host := runtimetest.NewFakeHost(t)
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-grok-img"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "g-img", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	sid := r.Ref().SessionID()
	host.SeedBlob(sid, "img16", "image/png", makePNG(16, 16))
	host.SeedBlob(sid, "img32", "image/png", makePNG(32, 32))

	// 16x16 (= 256 px < 512 px) must be rejected with ErrInvalidAttachment without writing!
	tr.ResetWrites()
	if _, err := r.Send(ctx, runtime.TurnInput{
		Text: "color?",
		Attachments: []runtime.Attachment{{
			BlobID: "img16",
			Mime:   "image/png",
		}},
	}); !errors.Is(err, runtime.ErrInvalidAttachment) {
		t.Fatalf("16x16 image err = %v, want ErrInvalidAttachment", err)
	}
	if len(tr.Writes()) != 0 {
		t.Fatalf("rejected small image wrote %d frames to transport", len(tr.Writes()))
	}

	// 32x32 (= 1024 px >= 512 px) must succeed.
	if _, err := r.Send(ctx, runtime.TurnInput{
		Text: "color?",
		Attachments: []runtime.Attachment{{
			BlobID: "img32",
			Mime:   "image/png",
		}},
	}); err != nil {
		t.Fatalf("32x32 image Send failed: %v", err)
	}
	if !strings.Contains(strings.Join(tr.WriteLines(), "\n"), `"type":"image"`) {
		t.Errorf("expected image content block in prompt write")
	}

	// image_dropped notification must surface as warning NoticeEvent.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"image_dropped","notes":["too small"]}}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		n, ok := ev.(runtime.NoticeEvent)
		return ok && n.NoticeKind == "warning"
	})
	n := evs[len(evs)-1].(runtime.NoticeEvent)
	if !n.IsError || !strings.Contains(n.Text, "too small") {
		t.Errorf("unexpected image_dropped notice: %+v", n)
	}
}

func TestGrokSubagentMultiplexingAndAttachPersistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Replay real sanitized subagent fixture (13-subagent.jsonl).
	tr := loadFixtureTransport(t, "grok/13-subagent.jsonl")
	ad := NewGrokAdapter()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-grok-sub"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "g-sub", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "spawn", When: runtime.WhenNowIfIdle}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})

	var sawSubagentSpawn, sawSubagentFinished, sawChildAttributedDelta bool
	var turnEndCount int
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.BackgroundTaskEvent:
			if e.Task.Kind == runtime.BgAgent && e.Task.State == "running" {
				sawSubagentSpawn = true
			}
			if e.Task.Kind == runtime.BgAgent && e.Task.State == "completed" {
				sawSubagentFinished = true
			}
		case runtime.TextDeltaEvent:
			if e.ChildSessionID != "" && e.ParentToolUseID != "" {
				sawChildAttributedDelta = true
			}
		case runtime.TurnEndedEvent:
			turnEndCount++
		}
	}
	if !sawSubagentSpawn || !sawSubagentFinished {
		t.Errorf("missing subagent lifecycle events (spawn=%v finish=%v)", sawSubagentSpawn, sawSubagentFinished)
	}
	if !sawChildAttributedDelta {
		t.Errorf("expected child subagent TextDeltaEvent with both ChildSessionID and ParentToolUseID (A-ACP-7)")
	}
	if turnEndCount != 1 {
		t.Errorf("expected exactly 1 TurnEndedEvent (child turn_completed must not settle parent), got %d", turnEndCount)
	}
}

func TestGrokPlanThreeStatesAndPermissionsAndUnauth(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Plan revise & abandon wire formats.
	t.Run("plan_revise_and_abandon", func(t *testing.T) {
		ad := NewGrokAdapter()
		host := runtimetest.NewFakeHost(t)
		tr := handshakeEntries(grokInitResp, grokNewResp,
			runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":0,"method":"_x.ai/exit_plan_mode","params":{"sessionId":"grok-sess-1","toolCallId":"call-p1","planContent":"step 1"}}`},
		)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-plan"}, nil
		}
		r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "gp", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ix, ok := ev.(runtime.InteractionOpenedEvent)
			return ok && ix.Kind == runtime.InteractionPlan
		})
		ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
		if ix.Plan == nil || ix.Plan.AllowModeSwitch {
			t.Fatalf("Grok PlanReview must have AllowModeSwitch=false, got %+v", ix.Plan)
		}
		tr.ResetWrites()
		if err := r.Respond(ctx, ix.ID, runtime.Resolution{
			Kind: runtime.InteractionPlan,
			Plan: &runtime.PlanDecision{Action: runtime.PlanRevise, Feedback: "add tests"},
		}); err != nil {
			t.Fatalf("Respond(PlanRevise): %v", err)
		}
		w := tr.WriteLines()
		if len(w) != 1 || !strings.Contains(w[0], `"outcome":"request_changes"`) || !strings.Contains(w[0], `"feedback":"add tests"`) {
			t.Fatalf("unexpected PlanRevise write: %v", w)
		}
	})

	// 2. Replay real Grok 4-option permission fixture (04-perm-reject.jsonl).
	t.Run("permission_4_options_fixture", func(t *testing.T) {
		tr := loadFixtureTransport(t, "grok/04-perm-reject.jsonl")
		ad := NewGrokAdapter()
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-perm4"}, nil
		}
		r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "g-perm", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "curl", When: runtime.WhenNowIfIdle}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ix, ok := ev.(runtime.InteractionOpenedEvent)
			return ok && ix.Kind == runtime.InteractionPermission
		})
		ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
		if ix.Permission == nil || len(ix.Permission.Options) != 4 || ix.Permission.AllowRejectMessage {
			t.Fatalf("expected 4 options and AllowRejectMessage=false, got %+v", ix.Permission)
		}
		if ix.Permission.Options[3].Kind != runtime.PermDenyAlways {
			t.Errorf("expected 4th option kind PermDenyAlways, got %q", ix.Permission.Options[3].Kind)
		}
	})

	// 3. Replay real Grok unauthenticated fixture (15-unauth.jsonl) -> ErrAuthRequired.
	t.Run("unauth_fixture", func(t *testing.T) {
		tr := loadFixtureTransport(t, "grok/15-unauth.jsonl")
		ad := NewGrokAdapter()
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-unauth"}, nil
		}
		if _, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "g-unauth", Cwd: "/home/me/proj"}); !errors.Is(err, runtime.ErrAuthRequired) {
			t.Fatalf("Open(unauth) err = %v, want ErrAuthRequired", err)
		}
	})

	// 4. Reconfigure permission mode on Grok returns RequiresRestart=true.
	t.Run("reconfigure_permission_requires_restart", func(t *testing.T) {
		ad := NewGrokAdapter()
		host := runtimetest.NewFakeHost(t)
		tr := handshakeEntries(grokInitResp, grokNewResp)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-reconf"}, nil
		}
		r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "gr", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()
		res, err := r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "auto"})
		if err != nil || !res.RequiresRestart {
			t.Fatalf("Reconfigure(PermissionMode) = (%+v, %v), want RequiresRestart=true", res, err)
		}
	})
}

func TestGrokFixtureReplayToolsDiffAndNoSpuriousExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := loadFixtureTransport(t, "grok/03-tools-diff.jsonl")
	ad := NewGrokAdapter()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-gdiff"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "gd", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "edit and cat", When: runtime.WhenNowIfIdle}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})

	var completedCount, diffCount, deltaCount, exitZeroCount int
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolCompletedEvent:
			completedCount++
			if e.IsError {
				t.Errorf("unexpected IsError on ToolCompletedEvent %s: %+v", e.ToolUseID, e)
			}
			if e.Diff != "" {
				diffCount++
			}
			if e.ExitCode != nil {
				if *e.ExitCode != 0 {
					t.Errorf("ToolCompletedEvent %s ExitCode = %d, want 0", e.ToolUseID, *e.ExitCode)
				}
				exitZeroCount++
			}
		case runtime.ToolOutputDeltaEvent:
			deltaCount++
		}
	}
	if completedCount != 3 {
		t.Errorf("expected 3 ToolCompletedEvents (write, search_replace, bash), got %d", completedCount)
	}
	if diffCount < 2 {
		t.Errorf("expected at least 2 diff ToolCompletedEvents, got %d", diffCount)
	}
	if exitZeroCount != 1 {
		t.Errorf("expected exactly 1 completed bash tool with ExitCode=0, got %d", exitZeroCount)
	}
	if deltaCount == 0 {
		t.Errorf("expected streaming ToolOutputDeltaEvent from Grok Bash tool")
	}
}

// --- Review fix regressions (items 1-14) ---

func collectForWindow(ch <-chan runtime.Event, d time.Duration) []runtime.Event {
	var out []runtime.Event
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-timer.C:
			return out
		}
	}
}

func TestNoSelfAckAndAttachSplitLine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-split"}, nil
	}
	ad := NewGrokAdapter()
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-split", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if tr.AckedSeq() != 0 {
		t.Fatalf("adapter called Transport.Ack during Open (acked=%d), want 0", tr.AckedSeq())
	}

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	// Split a session/request_permission JSON line across two holder frames with Detach/Attach in between.
	line := `{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"grok-sess-1","toolCall":{"toolCallId":"tc-split","title":"rm"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}` + "\n"
	half := len(line) / 2
	seq := tr.PushStdout([]byte(line[:half]))

	deadline := time.Now().Add(2 * time.Second)
	for r.State().LastSeq < seq && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	st := r.State()
	if st.LastSeq < seq {
		t.Fatalf("LastSeq = %d, want >= %d", st.LastSeq, seq)
	}
	if tr.AckedSeq() != 0 {
		t.Fatalf("adapter called Transport.Ack during readLoop (acked=%d), want 0", tr.AckedSeq())
	}

	_ = tr.Detach()
	tr2 := tr.ResumeFrom(st.LastSeq)
	tr2.PushStdout([]byte(line[half:]))

	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer tr2.Detach()

	evs := runtimetest.CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
		ix, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && ix.Kind == runtime.InteractionPermission
	})
	// Drain for a window after the first card so duplicate InteractionOpenedEvent would be caught.
	evs = append(evs, collectForWindow(r2.Events(), 150*time.Millisecond)...)
	var openedCount int
	for _, ev := range evs {
		if ix, ok := ev.(runtime.InteractionOpenedEvent); ok && ix.Kind == runtime.InteractionPermission {
			openedCount++
			if ix.ToolUseID != "tc-split" {
				t.Errorf("unexpected ToolUseID = %q, want tc-split", ix.ToolUseID)
			}
		}
	}
	if openedCount != 1 {
		t.Fatalf("expected exactly 1 InteractionOpenedEvent after split-line Attach, got %d", openedCount)
	}
	if tr2.AckedSeq() != 0 {
		t.Fatalf("attached runner called Transport.Ack (acked=%d), want 0", tr2.AckedSeq())
	}
}

func TestAgySteerReplaySingleTurnAndErrorIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Replay sanitized Agy 08-busy-steer.jsonl: must stay ONE single turn.
	t.Run("replay_08_busy_steer", func(t *testing.T) {
		tr := loadFixtureTransport(t, "agy/08-busy-steer.jsonl")
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-agy-steer-replay"}, nil
		}
		r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{
			SessionKey: "s-steer",
			Cwd:        "/home/me/proj",
			Options:    runtime.SessionOptions{Model: "gemini-3.8-flash"},
		})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", ClientMsgID: "c1"}); err != nil {
			t.Fatalf("Send(first): %v", err)
		}
		time.Sleep(50 * time.Millisecond)
		res, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"})
		if err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("Send(steer) = (%+v, %v)", res, err)
		}

		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		// Drain briefly to ensure no spurious follow-up turns appear.
		evs = append(evs, collectForWindow(r.Events(), 150*time.Millisecond)...)

		var starts, ends, tools int
		var sawSteerOK bool
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				starts++
				if e.AgentInitiated {
					t.Errorf("unexpected agent-initiated TurnStartedEvent during steer: %+v", e)
				}
			case runtime.TurnEndedEvent:
				ends++
				if e.Status != runtime.TurnCompleted {
					t.Errorf("TurnEndedEvent status = %q, want completed", e.Status)
				}
			case runtime.ToolCompletedEvent:
				tools++
			case runtime.MessageEvent:
				if strings.Contains(e.Text, "DONE1") && strings.Contains(e.Text, "STEER_OK") {
					sawSteerOK = true
				}
			}
		}
		if starts != 1 || ends != 1 {
			t.Fatalf("expected exactly 1 turn (starts=%d ends=%d)", starts, ends)
		}
		if tools != 1 || !sawSteerOK {
			t.Errorf("expected 1 completed tool and DONE1+STEER_OK message (tools=%d sawSteerOK=%v)", tools, sawSteerOK)
		}
	})

	// 2. Steer RPC error must NOT fail the running main turn; idle WhenSteer/WhenAfterTurn -> DispositionNotThisTurn.
	t.Run("steer_error_isolation_and_idle_not_this_turn", func(t *testing.T) {
		tr := handshakeEntries(agyInitResp, agyNewResp)
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-agy-iso"}, nil
		}
		r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-iso", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		// Idle steer must return DispositionNotThisTurn without writing anything.
		tr.ResetWrites()
		idleRes, err := r.Send(ctx, runtime.TurnInput{Text: "late steer", When: runtime.WhenSteer, ClientMsgID: "c-idle"})
		if err != nil || idleRes.Disposition != runtime.DispositionNotThisTurn {
			t.Fatalf("idle WhenSteer = (%+v, %v), want DispositionNotThisTurn", idleRes, err)
		}
		if len(tr.Writes()) != 0 {
			t.Fatalf("idle WhenSteer wrote %d frames, want 0", len(tr.Writes()))
		}

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
			t.Fatalf("Send(main): %v", err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "bad steer", When: runtime.WhenSteer, ClientMsgID: "c2"}); err != nil {
			t.Fatalf("Send(steer): %v", err)
		}
		// Steer RPC (id=4) fails, while primary prompt (id=3) succeeds later.
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"steer rejected"}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"main ok"}}}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"usage_update","used":500,"size":1048576}}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)

		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		var sawNotice bool
		var endStatus runtime.TurnStatus
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.NoticeEvent:
				if e.IsError && strings.Contains(e.Text, "steer rejected") {
					sawNotice = true
				}
			case runtime.TurnEndedEvent:
				endStatus = e.Status
			}
		}
		if !sawNotice {
			t.Errorf("expected error NoticeEvent for failed steer RPC")
		}
		if endStatus != runtime.TurnCompleted {
			t.Errorf("main turn ended with %q after steer error, want completed", endStatus)
		}
	})
}

func TestEmitAfterCloseNoPanicAndWatchdogNoRace(t *testing.T) {
	for i := 0; i < 40; i++ {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: fmt.Sprintf("h-close-%d", i)}, nil
			}
			r, err := NewGrokAdapter(WithWatchdogTimeout(10*time.Millisecond)).Open(ctx, host, runtime.OpenReq{
				SessionKey: "s-close",
				Cwd:        "/home/me/proj",
			})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			closed := make(chan struct{})
			go func() {
				for range r.Events() {
				}
				close(closed)
			}()
			tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
				if strings.Contains(string(p), `"session/prompt"`) {
					rt.PushExit(1, "crash")
					<-closed
				}
			})
			_, _ = r.Send(ctx, runtime.TurnInput{Text: "hi"})
			<-closed
		}()
	}
}

func TestSessionLoadLargeReplayNoDeadlockAndCoalesced(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	initResp := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`
	entries := []runtimetest.RecordingEntry{
		{Dir: "out", Line: `{"method":"initialize"}`},
		{Dir: "in", Line: initResp},
		{Dir: "out", Line: `{"method":"session/load"}`},
	}
	for i := 0; i < 300; i++ {
		entries = append(entries, runtimetest.RecordingEntry{
			Dir:  "in",
			Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"old","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"w%d "}}}}`, i),
		})
	}
	entries = append(entries, runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{}}`})

	tr := runtimetest.NewReplayTransport(entries...)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-load-big"}, nil
	}

	r, err := NewGenericAdapter("").Open(ctx, host, runtime.OpenReq{
		SessionKey:     "s-load",
		Cwd:            "/home/me/proj",
		ResumeNativeID: "old",
		Launcher:       runtime.LauncherConfig{Command: []string{"my-acp"}},
	})
	if err != nil {
		t.Fatalf("Open(session/load 300 chunks): %v", err)
	}
	defer tr.Detach()

	// Replayed session/load chunks must NOT deadlock Open AND must NOT be emitted as new live
	// MessageEvents (rev5 #1: replay is counted for TurnID alignment; history belongs to ReadHistory).
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.CheckpointEvent)
		return ok
	})
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok {
			t.Fatalf("session/load replay unexpectedly emitted live MessageEvent: %+v", m)
		}
	}
}

func TestGrokQueueAndInterjectReplaysNoGhostQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Replay grok/09-busy-queue.jsonl: no ghost queue for Turn 1; Turn 2 opens with TriggerQueuedMessage + Prompt.
	t.Run("replay_09_busy_queue", func(t *testing.T) {
		tr := loadFixtureTransport(t, "grok/09-busy-queue.jsonl")
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-gq"}, nil
		}
		r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-gq", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		// Idle WhenAfterTurn must return DispositionNotThisTurn without writing.
		tr.ResetWrites()
		if idleRes, err := r.Send(ctx, runtime.TurnInput{Text: "idle q", When: runtime.WhenAfterTurn}); err != nil || idleRes.Disposition != runtime.DispositionNotThisTurn {
			t.Fatalf("idle WhenAfterTurn = (%+v, %v), want DispositionNotThisTurn", idleRes, err)
		}
		if len(tr.Writes()) != 0 {
			t.Fatalf("idle WhenAfterTurn wrote bytes")
		}

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", ClientMsgID: "c1"}); err != nil {
			t.Fatalf("Send(first): %v", err)
		}
		time.Sleep(50 * time.Millisecond)
		qRes, err := r.Send(ctx, runtime.TurnInput{Text: "second", When: runtime.WhenAfterTurn, ClientMsgID: "c2"})
		if err != nil || qRes.Disposition != runtime.DispositionQueued || qRes.MessageID != "c2" {
			t.Fatalf("Send(WhenAfterTurn) = (%+v, %v)", qRes, err)
		}

		var evs []runtime.Event
		var endCount int
		for endCount < 2 {
			chunk := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			evs = append(evs, chunk...)
			endCount++
		}
		evs = append(evs, collectForWindow(r.Events(), 150*time.Millisecond)...)

		var starts []runtime.TurnStartedEvent
		var queues []runtime.QueueEvent
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				starts = append(starts, e)
			case runtime.QueueEvent:
				queues = append(queues, e)
			}
		}
		if len(starts) != 2 {
			t.Fatalf("expected 2 TurnStartedEvents, got %d: %+v", len(starts), starts)
		}
		if starts[0].Trigger != runtime.TriggerUser || starts[0].AgentInitiated {
			t.Errorf("turn 1 start = %+v, want user non-agent-initiated", starts[0])
		}
		if starts[1].Trigger != runtime.TriggerQueuedMessage || !starts[1].AgentInitiated || starts[1].Prompt == "" {
			t.Errorf("turn 2 start = %+v, want TriggerQueuedMessage agentInitiated with prompt", starts[1])
		}
		// Expect exact lifecycle for queued item c2: queued -> started -> completed (NO ghost for turn 1!).
		if len(queues) != 3 {
			t.Fatalf("expected 3 QueueEvents (queued, started, completed), got %d: %+v", len(queues), queues)
		}
		if queues[0].State != runtime.QueueQueued || queues[1].State != runtime.QueueStarted || queues[2].State != runtime.QueueCompleted {
			t.Errorf("unexpected QueueEvent state sequence: %+v", queues)
		}
		for i, qe := range queues {
			if qe.ClientMsgID != qRes.MessageID {
				t.Errorf("QueueEvent[%d].ClientMsgID = %q, want %q", i, qe.ClientMsgID, qRes.MessageID)
			}
		}
	})

	// 2. Replay grok/10-busy-interject.jsonl: single turn, zero ghost QueueEvents, interjection message preserved.
	t.Run("replay_10_busy_interject", func(t *testing.T) {
		tr := loadFixtureTransport(t, "grok/10-busy-interject.jsonl")
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-gi"}, nil
		}
		r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-gi", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", ClientMsgID: "c1"}); err != nil {
			t.Fatalf("Send(first): %v", err)
		}
		time.Sleep(50 * time.Millisecond)
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"}); err != nil {
			t.Fatalf("Send(WhenSteer): %v", err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)

		var starts, ends, queueCount int
		var sawInterjection bool
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				starts++
			case runtime.TurnEndedEvent:
				ends++
			case runtime.QueueEvent:
				queueCount++
			case runtime.MessageEvent:
				if e.Role == runtime.RoleUser && e.Interjection {
					sawInterjection = true
				}
			}
		}
		if starts != 1 || ends != 1 || queueCount != 0 || !sawInterjection {
			t.Fatalf("10-busy-interject mismatch: starts=%d ends=%d queues=%d interjection=%v", starts, ends, queueCount, sawInterjection)
		}
	})
}

func TestTurnStartedPrecedesTurnEndedOnFastError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-order"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-ord", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
		if strings.Contains(string(p), `"session/prompt"`) {
			rt.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"boom"}}`)
			time.Sleep(40 * time.Millisecond)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})

	var startIdx, endIdx = -1, -1
	var prevSeq uint64
	for i, ev := range evs {
		seq := ev.Meta().Seq
		if seq <= prevSeq {
			t.Fatalf("non-monotonic Seq at index %d: %d <= %d", i, seq, prevSeq)
		}
		prevSeq = seq
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			startIdx = i
		case runtime.TurnEndedEvent:
			endIdx = i
		}
	}
	if startIdx < 0 || endIdx < 0 || startIdx >= endIdx {
		t.Fatalf("TurnStarted (%d) must strictly precede TurnEnded (%d)", startIdx, endIdx)
	}
}

func TestHonestCapsAndGenericListSessionsParity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	host := runtimetest.NewFakeHost(t)
	// Even if a generic agent advertises list/loadSession, Runner.Caps().Import and
	// ReadNativeHistory must remain false to match Adapter.ListSessions/ReadHistory returning ErrUnsupported.
	initWithList := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"list":{},"load":{},"resume":{},"fork":{}}}}}`
	tr := handshakeEntries(initWithList, genNewResp)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-honest"}, nil
	}
	ad := NewGenericAdapter("acp")
	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "s-honest",
		Cwd:        "/home/me/proj",
		Launcher:   runtime.LauncherConfig{Command: []string{"my-acp"}},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if r.Caps().Import || r.Caps().ReadNativeHistory || r.Caps().Fork {
		t.Fatalf("generic Runner.Caps() dishonest: Import=%v ReadNativeHistory=%v Fork=%v", r.Caps().Import, r.Caps().ReadNativeHistory, r.Caps().Fork)
	}
	if _, err := ad.ListSessions(ctx, host, runtime.SessionFilter{}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("generic ListSessions err = %v, want ErrUnsupported", err)
	}
	if _, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: "acp", NativeID: "s1"}, "", ""); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("generic ReadHistory err = %v, want ErrUnsupported", err)
	}
	// CollaborationMode is unsupported across ACP flavors and must fail without writing.
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{CollaborationMode: runtime.CollaborationPlan}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("Reconfigure(CollaborationMode) err = %v, want ErrUnsupported", err)
	}
	if len(tr.Writes()) != 0 {
		t.Errorf("Reconfigure(CollaborationMode) wrote %d frames, want 0", len(tr.Writes()))
	}
	if _, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{
		SessionKey: "s-cm",
		Cwd:        "/home/me/proj",
		Options:    runtime.SessionOptions{CollaborationMode: runtime.CollaborationPlan},
	}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("Open(CollaborationMode) err = %v, want ErrUnsupported", err)
	}
}

func TestExecListSessionsAndReadHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Agy ListSessions via Host.Exec enforces client-side Cwd filtering (A-ACP-8) and closes ExecStream.
	t.Run("agy_exec_list_and_read_history", func(t *testing.T) {
		host := runtimetest.NewFakeHost(t)
		listStream := host.QueueExec(
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: agyInitResp},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/list"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessions":[{"sessionId":"a1","cwd":"/home/me/proj","title":"Mine"},{"sessionId":"a2","cwd":"/home/me/other","title":"Other"}]}}`},
		)
		ad := NewAgyAdapter(WithInterruptConfirmTimeout(50 * time.Millisecond))
		sessions, err := ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: "/home/me/proj", Limit: 5})
		if err != nil {
			t.Fatalf("Agy ListSessions: %v", err)
		}
		if len(sessions) != 1 || sessions[0].Ref.NativeID != "a1" {
			t.Fatalf("Agy ListSessions = %+v, want [a1] after client-side Cwd filter", sessions)
		}
		if !listStream.Closed() {
			t.Errorf("Agy ListSessions did not close ExecStream")
		}
		if host.SpawnCount() != 0 {
			t.Errorf("Agy ListSessions called Host.Spawn %d times, want 0", host.SpawnCount())
		}

		// ReadHistory via Host.Exec resolves original cwd via session/list, then loads
		// and coalesces chunks into paired TurnStarted/TurnEnded + Messages/Thinking.
		loadStream := host.QueueExec(
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: agyInitResp},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/list"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessions":[{"sessionId":"a1","cwd":"/home/me/proj","title":"Mine"}]}}`},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"a1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hello "}}}}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"a1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"world"}}}}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"a1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hmm"}}}}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"a1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi!"}}}}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"sessionId":"a1"}}`},
		)
		batch, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "a1"}, "", "")
		if err != nil {
			t.Fatalf("Agy ReadHistory: %v", err)
		}
		if !loadStream.Closed() {
			t.Errorf("Agy ReadHistory did not close ExecStream")
		}
		// Expect: TurnStarted, Message(user), Thinking, Message(assistant) (4 events;
		// no synthetic trailing TurnEnded so incremental cursors stay append-stable, rev5 #4).
		gotSID, gotCwd := decodeHistoryID(batch.HistoryID, "")
		if gotSID != "a1" || gotCwd != "/home/me/proj" || batch.Cursor != "4" || len(batch.Events) != 4 {
			t.Fatalf("Agy ReadHistory batch = %+v (decoded sid=%q cwd=%q), want sid=a1 cwd=/home/me/proj 4 events cursor=4", batch, gotSID, gotCwd)
		}
		if _, ok := batch.Events[0].(runtime.TurnStartedEvent); !ok {
			t.Errorf("event[0] = %#v, want TurnStartedEvent", batch.Events[0])
		}
		if m, ok := batch.Events[1].(runtime.MessageEvent); !ok || m.Role != runtime.RoleUser || m.Text != "hello world" {
			t.Errorf("event[1] = %#v, want coalesced user message", batch.Events[1])
		}
		if _, ok := batch.Events[2].(runtime.ThinkingEvent); !ok {
			t.Errorf("event[2] = %#v, want ThinkingEvent", batch.Events[2])
		}
		if m, ok := batch.Events[3].(runtime.MessageEvent); !ok || m.Role != runtime.RoleAssistant || m.Text != "hi!" {
			t.Errorf("event[3] = %#v, want assistant message", batch.Events[3])
		}
	})

	// 2. Grok ListSessions via Host.Exec enforces --no-leader + GROK_DISABLE_AUTOUPDATER=1 and closes ExecStream.
	t.Run("grok_exec_list_and_cursor", func(t *testing.T) {
		host := runtimetest.NewFakeHost(t)
		listStream := host.QueueExec(
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/list"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessions":[{"sessionId":"g1","cwd":"/home/me/proj","title":"Grok Sess","_meta":{"modelId":"grok-4.7"}}]}}`},
		)
		ad := NewGrokAdapter()
		sessions, err := ad.ListSessions(ctx, host, runtime.SessionFilter{Cwd: "/home/me/proj", Limit: 5})
		if err != nil {
			t.Fatalf("Grok ListSessions: %v", err)
		}
		if len(sessions) != 1 || sessions[0].Ref.NativeID != "g1" || sessions[0].Model != "grok-4.7" {
			t.Fatalf("Grok ListSessions = %+v", sessions)
		}
		if !listStream.Closed() {
			t.Errorf("Grok ListSessions did not close ExecStream")
		}
		ec, ok := host.LastExec()
		if !ok || !slices.Contains(ec.Spec.Argv, "--no-leader") || ec.Spec.Env["GROK_DISABLE_AUTOUPDATER"] != "1" {
			t.Errorf("Grok Exec spec missing --no-leader or GROK_DISABLE_AUTOUPDATER: %+v", ec.Spec)
		}

		// Cursor catch-up returns only new events after cursor=2 (assistant reply; no synthetic trailing TurnEnded).
		loadStream := host.QueueExec(
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/list"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessions":[{"sessionId":"g1","cwd":"/home/me/grok-orig"}]}}`},
			runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"q1"}}}}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a1"}}}}`},
			runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"sessionId":"g1"}}`},
		)
		batch, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindGrok, NativeID: "g1"}, "g1", "2")
		if err != nil {
			t.Fatalf("Grok ReadHistory(cursor=2): %v", err)
		}
		if batch.Reset || batch.Cursor != "3" || len(batch.Events) != 1 {
			t.Fatalf("Grok ReadHistory(cursor=2) = %+v, want 1 event cursor=3", batch)
		}
		// Verify session/load received the original cwd discovered by session/list.
		joined := strings.Join(loadStream.WriteLines(), "\n")
		if !strings.Contains(joined, `"/home/me/grok-orig"`) {
			t.Errorf("session/load did not use original cwd from session/list: %s", joined)
		}
	})
}

func TestGrokBgCmdReplayNoReopenAndWakeTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := loadFixtureTransport(t, "grok/12-bg-cmd.jsonl")
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-gbg"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-gbg", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "bg", ClientMsgID: "c1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	var evs []runtime.Event
	for ends := 0; ends < 2; {
		chunk := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		evs = append(evs, chunk...)
		ends++
	}
	evs = append(evs, collectForWindow(r.Events(), 150*time.Millisecond)...)

	bgToolID := "call-78e4feea-4726-41d3-906d-d7d9c315b63e-0"
	var bgStarts, bgCompletes int
	var sawBgWakeTurn, sawBgSummary bool
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolStartedEvent:
			if e.ToolUseID == bgToolID {
				bgStarts++
			}
		case runtime.ToolCompletedEvent:
			if e.ToolUseID == bgToolID {
				bgCompletes++
				if e.IsError {
					t.Errorf("background launch tool %s misreported as error: %+v", bgToolID, e)
				}
				if e.StartedBackgroundTaskID == "" {
					t.Errorf("expected StartedBackgroundTaskID on %s ToolCompletedEvent", bgToolID)
				}
			}
		case runtime.TurnStartedEvent:
			if e.AgentInitiated && e.Trigger == runtime.TriggerBackgroundWake {
				sawBgWakeTurn = true
			}
		case runtime.BackgroundTaskEvent:
			if strings.Contains(e.Task.Summary, "GROK_BG_DONE") {
				sawBgSummary = true
			}
		}
	}
	if bgStarts != 1 || bgCompletes != 1 {
		t.Fatalf("background tool %s should start once and complete once, got starts=%d completes=%d", bgToolID, bgStarts, bgCompletes)
	}
	if !sawBgWakeTurn {
		t.Errorf("expected second turn with TriggerBackgroundWake")
	}
	if !sawBgSummary {
		t.Errorf("expected late tool_call_update output routed to BackgroundTask.Summary")
	}
}

type failFirstWriteTransport struct {
	runtime.Transport
	failNext bool
}

func (f *failFirstWriteTransport) Write(ctx context.Context, p []byte) error {
	if f.failNext {
		f.failNext = false
		return errors.New("injected write failure")
	}
	return f.Transport.Write(ctx, p)
}

func TestRespondWriteFailureRollbackAndInterruptCancelsPermission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Respond write failure rolls back so caller can retry cleanly.
	t.Run("respond_rollback_on_write_error", func(t *testing.T) {
		base := handshakeEntries(agyInitResp, agyNewResp,
			runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"call-rb","name":"run_command","title":"echo hi"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`},
		)
		ft := &failFirstWriteTransport{Transport: base}
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: ft, HolderID: "h-rb"}, nil
		}
		r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-rb", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer base.Detach()

		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.InteractionOpenedEvent)
			return ok
		})
		ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)

		ft.failNext = true
		if err := r.Respond(ctx, ix.ID, runtime.Resolution{
			Kind:       runtime.InteractionPermission,
			Permission: &runtime.PermissionDecision{OptionID: "allow"},
		}); err == nil {
			t.Fatalf("expected error on injected write failure")
		}
		// Retry must succeed because state was rolled back.
		if err := r.Respond(ctx, ix.ID, runtime.Resolution{
			Kind:       runtime.InteractionPermission,
			Permission: &runtime.PermissionDecision{OptionID: "allow"},
		}); err != nil {
			t.Fatalf("retry Respond after rollback failed: %v", err)
		}
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ic, ok := ev.(runtime.InteractionClosedEvent)
			return ok && ic.ID == ix.ID && ic.Reason == runtime.IxResolved
		})
	})

	// 2. Interrupt cancels pending request_permission with {"outcome":"cancelled"} before session/cancel.
	t.Run("interrupt_cancels_pending_permission", func(t *testing.T) {
		tr := handshakeEntries(agyInitResp, agyNewResp,
			runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
			runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","id":9,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"call-ic","name":"run_command","title":"sleep 9"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`},
		)
		host := runtimetest.NewFakeHost(t)
		host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: tr, HolderID: "h-ic"}, nil
		}
		r, err := NewAgyAdapter(WithInterruptConfirmTimeout(50*time.Millisecond)).Open(ctx, host, runtime.OpenReq{SessionKey: "s-ic", Cwd: "/home/me/proj"})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "run"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.InteractionOpenedEvent)
			return ok
		})
		ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)

		tr.ResetWrites()
		if _, err := r.Interrupt(ctx); err != nil {
			t.Fatalf("Interrupt: %v", err)
		}
		writes := tr.WriteLines()
		joined := strings.Join(writes, "\n")
		if !strings.Contains(joined, `"outcome":"cancelled"`) {
			t.Fatalf("Interrupt must reply cancelled to pending permission, got writes: %v", writes)
		}
		if !strings.Contains(joined, `"method":"session/cancel"`) {
			t.Fatalf("Interrupt missing session/cancel notification, got writes: %v", writes)
		}
		runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			ic, ok := ev.(runtime.InteractionClosedEvent)
			return ok && ic.ID == ix.ID && ic.Reason == runtime.IxCancelled
		})
	})
}

func TestFramesClosedWithoutStreamExitStillEmitsSessionClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(agyInitResp, agyNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-eof"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-eof", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Open a turn, an in-progress tool, and a pending permission BEFORE detaching so we
	// verify Detach emits ONLY SessionClosedEvent{CloseDetached} with zero synthetic settlements.
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "working"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-det","name":"run_command","kind":"execute","status":"in_progress","title":"sleep"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":77,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"tc-det","name":"run_command","title":"sleep"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})

	// Detach closes Frames() without sending StreamExit.
	_ = tr.Detach()

	var afterDetach []runtime.Event
	for ev := range r.Events() {
		afterDetach = append(afterDetach, ev)
	}
	if len(afterDetach) == 0 {
		t.Fatalf("expected SessionClosedEvent before Events() close")
	}
	for _, ev := range afterDetach {
		switch ev.(type) {
		case runtime.TurnEndedEvent, runtime.ToolCompletedEvent, runtime.InteractionClosedEvent:
			t.Errorf("Detach MUST NOT emit synthetic settlement event: %T (%+v)", ev, ev)
		}
	}
	lastEv := afterDetach[len(afterDetach)-1]
	closedEv, ok := lastEv.(runtime.SessionClosedEvent)
	if !ok {
		t.Fatalf("final event before Events() close = %T, want SessionClosedEvent", lastEv)
	}
	if closedEv.Reason != runtime.CloseDetached {
		t.Fatalf("Detach without StreamExit Reason = %q, want %q", closedEv.Reason, runtime.CloseDetached)
	}
}

func TestGrokQuestionByIDAndCombinedTextAndSubagentAttribution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-qsub"}, nil
	}
	r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{SessionKey: "s-qsub", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	// Register subagent child session -> parent tool mapping.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"call-sub1","title":"spawn_subagent","_meta":{"x.ai/tool":{"name":"spawn_subagent","kind":"other"}}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"subagent_spawned","subagent_id":"child-sess-9","tool_call_id":"call-sub1"}}}`)
	// Child subagent asks a question.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":11,"method":"_x.ai/ask_user_question","params":{"sessionId":"child-sess-9","toolCallId":"call-ask9","questions":[{"id":"q-lang","question":"Which language?","options":[{"label":"Go"},{"label":"Rust"}]}]}}`)

	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		ix, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && ix.Kind == runtime.InteractionQuestion
	})
	opened := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	if opened.ChildSessionID != "child-sess-9" || opened.ParentToolUseID != "call-sub1" {
		t.Fatalf("question lost subagent attribution: child=%q parent=%q", opened.ChildSessionID, opened.ParentToolUseID)
	}

	// Answer using ONLY QuestionID (empty Question) AND both Selected + Text.
	tr.ResetWrites()
	if err := r.Respond(ctx, opened.ID, runtime.Resolution{
		Kind: runtime.InteractionQuestion,
		Answers: []runtime.QuestionAnswer{{
			QuestionID: "q-lang",
			Selected:   []string{"Go"},
			Text:       "prefer 1.27",
		}},
	}); err != nil {
		t.Fatalf("Respond(Question): %v", err)
	}
	writes := tr.WriteLines()
	if len(writes) != 1 || !strings.Contains(writes[0], `"Which language?":"Go: prefer 1.27"`) {
		t.Fatalf("expected QuestionID mapped to question text with Selected+Text preserved, got: %v", writes)
	}
}

func TestBoundedHistoryMapsAndUnknownPermissionKind(t *testing.T) {
	if got := mapPermissionOptionKind("unknown_future_kind"); got == runtime.PermAllowOnce {
		t.Fatalf("unknown permission kind must NOT default to PermAllowOnce")
	}

	r := &acpRunner{
		resolvedIxs: map[string]bool{},
		closedTools: map[string]bool{},
	}
	for i := 0; i < maxBoundedHistory+100; i++ {
		r.markIxResolvedLocked(fmt.Sprintf("ix-%d", i))
		r.markToolClosedLocked(fmt.Sprintf("tool-%d", i))
	}
	if len(r.resolvedIxs) > maxBoundedHistory || len(r.closedTools) > maxBoundedHistory {
		t.Fatalf("history maps grew unbounded: resolvedIxs=%d closedTools=%d (max=%d)", len(r.resolvedIxs), len(r.closedTools), maxBoundedHistory)
	}
}

func TestPendingInteractionSurvivesAttachAndReemits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewGrokAdapter()
	tr := handshakeEntries(grokInitResp, grokNewResp,
		runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":42,"method":"_x.ai/ask_user_question","params":{"sessionId":"grok-sess-1","toolCallId":"call-survive","questions":[{"id":"q1","question":"Keep going?","options":[{"label":"Yes"},{"label":"No"}]}]}}`},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-survive"}, nil
	}
	r1, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-survive", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	evs1 := runtimetest.CollectUntil(t, ctx, r1.Events(), func(ev runtime.Event) bool {
		ix, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && ix.Kind == runtime.InteractionQuestion
	})
	opened1 := evs1[len(evs1)-1].(runtime.InteractionOpenedEvent)

	// Snapshot state, detach, and attach without answering yet.
	st := r1.State()
	_ = tr.Detach()
	tr2 := tr.ResumeFrom(st.LastSeq)

	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer tr2.Detach()

	// Attached runner must re-emit InteractionOpenedEvent ONCE with the exact same deterministic ID.
	evs2 := runtimetest.CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
		ix, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && ix.Kind == runtime.InteractionQuestion
	})
	evs2 = append(evs2, collectForWindow(r2.Events(), 150*time.Millisecond)...)
	var openedCount int
	var opened2 runtime.InteractionOpenedEvent
	for _, ev := range evs2 {
		if ix, ok := ev.(runtime.InteractionOpenedEvent); ok && ix.Kind == runtime.InteractionQuestion {
			openedCount++
			opened2 = ix
		}
	}
	if openedCount != 1 {
		t.Fatalf("expected exactly 1 re-emitted InteractionOpenedEvent after Attach, got %d", openedCount)
	}
	if opened2.ID != opened1.ID {
		t.Fatalf("re-emitted Interaction ID = %q, want %q", opened2.ID, opened1.ID)
	}
	if len(opened2.Questions) != 1 || opened2.Questions[0].Question != "Keep going?" {
		t.Fatalf("re-emitted Questions lost payload: %+v", opened2.Questions)
	}

	// Answering via r2 using only QuestionID must succeed and write RPC id=42 with mapped question text.
	tr2.ResetWrites()
	if err := r2.Respond(ctx, opened2.ID, runtime.Resolution{
		Kind:    runtime.InteractionQuestion,
		Answers: []runtime.QuestionAnswer{{QuestionID: "q1", Selected: []string{"Yes"}}},
	}); err != nil {
		t.Fatalf("Respond after Attach failed: %v", err)
	}
	writes := tr2.WriteLines()
	if len(writes) != 1 || !strings.Contains(writes[0], `"id":42`) || !strings.Contains(writes[0], `"Keep going?":"Yes"`) {
		t.Fatalf("unexpected Respond write after Attach: %v", writes)
	}
}

// --- Round-2 review regressions (R1-R6 + H3/L6/L7/L8) ---

func rev2Open(t *testing.T, ad *Adapter, tr *runtimetest.ReplayTransport, hid string) runtime.Runner {
	t.Helper()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: hid}, nil
	}
	r, err := ad.Open(context.Background(), host, runtime.OpenReq{SessionKey: "s-" + hid, Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	return r
}

// rev6StopRunner detaches tr and waits until r's readLoop has finished, so a
// numbering-record write still in flight never races the test's TempDir cleanup
// (cleanups run last-registered first, so this runs before the host's TempDir goes).
func rev6StopRunner(tr runtime.Transport, r runtime.Runner) {
	_ = tr.Detach()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-r.Events():
			if !ok {
				return
			}
		case <-timeout:
			return
		}
	}
}

func rev2Dump(t *testing.T, evs []runtime.Event) {
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			t.Logf("seq=%d TurnStarted turn=%s trigger=%s", e.Seq, e.TurnID, e.Trigger)
		case runtime.TurnEndedEvent:
			t.Logf("seq=%d TurnEnded turn=%s status=%s err=%v", e.Seq, e.TurnID, e.Status, e.Error)
		case runtime.MessageEvent:
			t.Logf("seq=%d Message turn=%s %q", e.Seq, e.TurnID, e.Text)
		case runtime.InteractionOpenedEvent:
			t.Logf("seq=%d IxOpened %s", e.Seq, e.ID)
		case runtime.InteractionClosedEvent:
			t.Logf("seq=%d IxClosed %s reason=%s", e.Seq, e.ID, e.Reason)
		case runtime.QueueEvent:
			t.Logf("seq=%d Queue %s client=%s state=%s", e.Seq, e.MessageID, e.ClientMsgID, e.State)
		case runtime.NoticeEvent:
			t.Logf("seq=%d Notice %s", e.Seq, e.Text)
		}
	}
}

func countTurns(evs []runtime.Event) (starts, ends int) {
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		}
	}
	return
}

const gsid = "grok-sess-1"

// R1: prompt_complete of wake A arrives after wake B started (grok order:
// turn_completed -> queue/changed(running next) -> prompt_complete) and must NOT end B.
func TestRev2GrokPromptCompleteEndsWrongWakeTurn(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r1")
	defer tr.Detach()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-A","runningText":"wake A"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"A out"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-A","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-B","runningText":"wake B"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"task-completed-A","stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"B out"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-B","stop_reason":"end_turn"}}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	if s, e := countTurns(evs); s != 2 || e != 2 {
		t.Errorf("want 2 wake turns, got starts=%d ends=%d", s, e)
	}
}

// R2: a queued (after_turn) prompt whose RPC errors must NOT end the still-running main turn,
// and must pop its pendingQueuedSends entry so the next queued item keeps its own ClientMsgID.
func TestRev2GrokQueuedPromptErrorFailsMainTurn(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r2")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(30 * time.Millisecond)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "q1", When: runtime.WhenAfterTurn, ClientMsgID: "c2"})
	if err != nil || res.Disposition != runtime.DispositionQueued {
		t.Fatalf("queue send: %+v %v", res, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32602,"message":"queued prompt rejected"}}`)
	// Follow up with a second queued send to verify pendingQueuedSends didn't leak "c2".
	time.Sleep(20 * time.Millisecond)
	res2, err := r.Send(ctx, runtime.TurnInput{Text: "q2", When: runtime.WhenAfterTurn, ClientMsgID: "c3"})
	if err != nil || res2.Disposition != runtime.DispositionQueued {
		t.Fatalf("queue send 2: %+v %v", res2, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-q2","text":"q2"}],"runningPromptId":"p-main","runningText":"main"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"main still running"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	if s, e := countTurns(evs); s != 1 || e != 1 {
		t.Errorf("want 1 turn, got starts=%d ends=%d", s, e)
	}
	var sawC2Discarded, sawC3Queued bool
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok {
			if qe.ClientMsgID == "c2" && qe.State == runtime.QueueDiscarded {
				sawC2Discarded = true
			}
			if qe.ClientMsgID == "c3" && qe.State == runtime.QueueQueued {
				sawC3Queued = true
			}
		}
	}
	if !sawC2Discarded || !sawC3Queued {
		t.Errorf("queue client ID tracking mismatch: sawC2Discarded=%v sawC3Queued=%v", sawC2Discarded, sawC3Queued)
	}
}

// R3: agy output while idle emits a NoticeEvent without opening an unclosable turn,
// so now_if_idle succeeds immediately and the turn ends cleanly.
func TestRev2AgyIdleOutputTurnNeverEnds(t *testing.T) {
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r3")
	defer tr.Detach()
	ctx := context.Background()
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"late output"}}}}`)
	time.Sleep(50 * time.Millisecond)
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease after Agy idle output = false (%s), want true", why)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hello"}); err != nil {
		t.Fatalf("now_if_idle should succeed after idle output notice, got: %v", err)
	}
	lines := tr.WriteLines()
	last := lines[len(lines)-1]
	var id int
	_, _ = fmt.Sscanf(last[strings.Index(last, `"id":`)+5:], "%d", &id)
	tr.PushStdoutLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, id))
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	var sawNotice bool
	for _, ev := range evs {
		if n, ok := ev.(runtime.NoticeEvent); ok && strings.Contains(n.Text, "late output") {
			sawNotice = true
		}
	}
	if !sawNotice {
		t.Errorf("expected NoticeEvent for Agy idle output")
	}
	if s, e := countTurns(evs); s != 1 || e != 1 {
		t.Errorf("want 1 clean user turn, got starts=%d ends=%d", s, e)
	}
	if ok, reason := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s), want true", reason)
	}
}

// R4: a late error reply to a timed-out Reconfigure (waiter gone) must NOT fail the running turn.
func TestRev2LateRPCErrorFailsTurn(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-r4")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main"}); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	_, err := r.Reconfigure(short, runtime.SessionOptions{Model: "grok-4.6"})
	cancel()
	t.Logf("reconfigure: %v", err)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"model switch failed"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	if _, e := countTurns(evs); e != 0 {
		t.Errorf("late reply to a non-prompt RPC ended the turn")
	}
}

// R5: Respond racing turn end must emit exactly ONE InteractionClosedEvent, never a duplicate after TurnEnded.
func TestRev2RespondRaceDuplicateClose(t *testing.T) {
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r := rev2Open(t, NewAgyAdapter(), tr, "h-r5")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"agy-sess-1","toolCall":{"toolCallId":"call-x","name":"run_command","title":"rm"},"options":[{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})
	ix := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
		if strings.Contains(string(p), `"id":7`) {
			rt.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
			time.Sleep(80 * time.Millisecond)
		}
	})
	if err := r.Respond(ctx, ix.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "deny"}}); err != nil {
		t.Fatal(err)
	}
	evs = collectForWindow(r.Events(), 200*time.Millisecond)
	rev2Dump(t, evs)
	closes := 0
	var closeReason runtime.InteractionCloseReason
	for _, ev := range evs {
		if c, ok := ev.(runtime.InteractionClosedEvent); ok && c.ID == ix.ID {
			closes++
			closeReason = c.Reason
		}
	}
	if closes != 1 {
		t.Errorf("want 1 InteractionClosed, got %d", closes)
	}
	// Because Respond was already writing the user's decision when settleTurn raced it,
	// the interaction must close as IxResolved rather than IxExpired (rev3 #8).
	if closeReason != runtime.IxResolved {
		t.Errorf("Respond race close reason = %q, want %q", closeReason, runtime.IxResolved)
	}
}

// R6: State() taken while a frame is half-dispatched (events channel full) must return the
// last frame-boundary snapshot so Attach never duplicates the interaction.
func TestRev2MidFrameStateDuplicatesInteraction(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	ad := NewGrokAdapter()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-r6"}, nil
	}
	r, err := ad.Open(context.Background(), host, runtime.OpenReq{SessionKey: "s-r6", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"grok-sess-1","toolCall":{"toolCallId":"tc-6","title":"rm"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}` + "\n")
	for i := 0; i < 400; i++ {
		b.WriteString(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"x"}}}}` + "\n")
	}
	seq := tr.PushStdout([]byte(b.String()))
	time.Sleep(200 * time.Millisecond) // readLoop now blocked on the full channel mid-frame
	st := r.State()
	t.Logf("frame seq=%d state.LastSeq=%d open_ixs_in_state=%v", seq, st.LastSeq, strings.Contains(string(st.AdapterState), "tc-6"))
	_ = tr.Detach()
	go func() {
		for range r.Events() {
		}
	}()
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := ad.Attach(context.Background(), host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	evs := collectForWindow(r2.Events(), 300*time.Millisecond)
	n := 0
	for _, ev := range evs {
		if ix, ok := ev.(runtime.InteractionOpenedEvent); ok && ix.ToolUseID == "tc-6" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("InteractionOpened for tc-6 after Attach = %d, want 1", n)
	}
}

func TestRev2AgySteerTransferErrorsAndPrimaryErrorNotice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// (a) After ownership transfers to steer, steer returning an RPC error fails the turn.
	t.Run("steer_error_after_ownership_transfer", func(t *testing.T) {
		tr := handshakeEntries(agyInitResp, agyNewResp)
		r := rev2Open(t, NewAgyAdapter(), tr, "h-transfer-err")
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"}); err != nil {
			t.Fatal(err)
		}
		// Primary prompt (id=3) replies end_turn -> transfers ownership to steer (id=4).
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
		// Steer (id=4) now owns the turn and fails with an RPC error -> must end the turn as failed.
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"steer exec failed"}}`)

		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		endEv := evs[len(evs)-1].(runtime.TurnEndedEvent)
		if endEv.Status != runtime.TurnFailed || endEv.Error == nil || !strings.Contains(endEv.Error.Message, "steer exec failed") {
			t.Fatalf("unexpected TurnEndedEvent after transferred steer error: %+v", endEv)
		}
	})

	// (b) L6: Primary prompt returns an error while steer is in flight -> emits error NoticeEvent,
	// transfers ownership to steer, and steer finishes the turn as completed.
	t.Run("primary_error_while_steer_in_flight_emits_notice", func(t *testing.T) {
		tr := handshakeEntries(agyInitResp, agyNewResp)
		r := rev2Open(t, NewAgyAdapter(), tr, "h-primary-err")
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"primary superseded err"}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"steer ok"}}}}`)
		tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)

		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		var sawNotice bool
		var endStatus runtime.TurnStatus
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.NoticeEvent:
				if e.IsError && strings.Contains(e.Text, "primary superseded err") {
					sawNotice = true
				}
			case runtime.TurnEndedEvent:
				endStatus = e.Status
			}
		}
		if !sawNotice {
			t.Errorf("expected error NoticeEvent for primary prompt error while steer is in flight (L6)")
		}
		if endStatus != runtime.TurnCompleted {
			t.Errorf("expected turn to complete via steer, got status=%q", endStatus)
		}
	})
}

func TestRev3AgyCronWakeFixtureEmitsNoticeNoStuckTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Replay real sanitized Agy IsDaemon=true cron wake recording (12-schedule-cron-wake.jsonl):
	// Turn 1 ends at id=4; 40s later the cron fires tool_call_update + agent_message_chunk("CRON_WAKE_OK")
	// + usage_update with ZERO turn-end signal. The wake output must surface as NoticeEvent
	// without opening a second unclosable turn.
	tr := loadFixtureTransport(t, "agy/12-schedule-cron-wake.jsonl")
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-agy-cron"}, nil
	}
	r, err := NewAgyAdapter().Open(ctx, host, runtime.OpenReq{
		SessionKey: "s-cron",
		Cwd:        "/home/me/proj",
		Options:    runtime.SessionOptions{Model: "gemini-3.8-flash"},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "schedule cron"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	var starts, ends int
	var sawCronNotice bool
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		case runtime.NoticeEvent:
			if e.NoticeKind == "wakeup" && strings.Contains(e.Text, "CRON_WAKE_OK") {
				sawCronNotice = true
			}
		}
	}
	if starts != 1 || ends != 1 {
		t.Fatalf("cron wake opened an unclosable turn: starts=%d ends=%d", starts, ends)
	}
	if !sawCronNotice {
		t.Errorf("expected NoticeEvent{NoticeKind:wakeup} carrying CRON_WAKE_OK from idle cron wake")
	}
}

func TestRev3GrokWakeInterruptSettlesLocally(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(WithInterruptConfirmTimeout(50*time.Millisecond)), tr, "h-grok-int")
	defer tr.Detach()

	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-stuck","runningText":"wake"}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnStartedEvent)
		return ok
	})
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	endEv := evs[len(evs)-1].(runtime.TurnEndedEvent)
	if endEv.Status != runtime.TurnCancelled {
		t.Fatalf("Interrupt on RPC-less Grok wake turn status = %q, want cancelled", endEv.Status)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease = false (%s) after local interrupt settle, want true", why)
	}
}

// --- Round-3 review regressions (X1-X7 + pagination/history/exit-discard) ---

// X1: queued prompt's RPC error arrives after queue/changed made it pendingNext,
// before the main turn's reply. The queued turn must NOT open stuck expecting id 4.
func TestRev3QueuedErrorWhilePendingNext(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-x1")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(30 * time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "q1", When: runtime.WhenAfterTurn, ClientMsgID: "c2"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-q1","text":"q1"}],"runningPromptId":"p-main","runningText":"main"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"p-main","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-q1","runningText":"q1"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"rate limited"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	s, e := countTurns(evs)
	t.Logf("starts=%d ends=%d", s, e)
	if ok, why := r.CanIdleRelease(); !ok || s != e {
		t.Errorf("stuck: starts=%d ends=%d CanIdleRelease=%v (%s)", s, e, ok, why)
	}
}

// X2: interject RPC error removes its pendingInterjects entry so the next interjection
// echo is tagged with the succeeding steer's ClientMsgID.
func TestRev3InterjectErrorStaleClientMsgID(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-x2")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "bad", When: runtime.WhenSteer, ClientMsgID: "c-bad"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"interject rejected"}}`)
	time.Sleep(30 * time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "good", When: runtime.WhenSteer, ClientMsgID: "c-good"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":5,"result":{"result":{"status":"queued"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"good"}}`)
	evs := collectForWindow(r.Events(), 200*time.Millisecond)
	var sawGood bool
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Interjection {
			t.Logf("interjection text=%q client=%q", m.Text, m.ClientMsgID)
			if m.ClientMsgID != "c-good" {
				t.Errorf("echo of %q tagged %q, want c-good", m.Text, m.ClientMsgID)
			}
			sawGood = true
		}
	}
	if !sawGood {
		t.Errorf("expected interjection MessageEvent for good")
	}
}

func lastCheckpoint(t *testing.T, evs []runtime.Event) (runtime.RunnerState, bool) {
	t.Helper()
	var st runtime.RunnerState
	ok := false
	for _, ev := range evs {
		if cp, isCP := ev.(runtime.CheckpointEvent); isCP {
			st = cp.State
			ok = true
		}
	}
	return st, ok
}

// X3: Send (out-of-frame state change) then Detach before any new frame; Attach from the
// last CheckpointEvent preserves the active turn and NextRPCID.
func TestRev3SendThenDetachLosesTurn(t *testing.T) {
	ctx := context.Background()
	ad := NewGrokAdapter()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-x3"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-x3", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	evs := collectForWindow(r.Events(), 100*time.Millisecond) // initial checkpoint persisted
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	st, ok := lastCheckpoint(t, evs)
	if !ok {
		t.Fatal("no checkpoint")
	}
	var sawStart bool
	for _, ev := range evs {
		if _, ok := ev.(runtime.TurnStartedEvent); ok {
			sawStart = true
		}
	}
	t.Logf("host saw TurnStarted=%v; persisted checkpoint ActiveTurnID=%q", sawStart, st.ActiveTurnID)
	_ = tr.Detach()
	for range r.Events() {
	}
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	tr2.ResetWrites()
	go func() {
		short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		_, _ = r2.Reconfigure(short, runtime.SessionOptions{Model: "grok-4.6"})
	}()
	time.Sleep(20 * time.Millisecond)
	for _, w := range tr2.WriteLines() {
		t.Logf("write after attach: %s", w)
		if strings.Contains(w, `"id":3`) {
			t.Errorf("RPC id 3 reused after Attach (still in flight for the prompt)")
		}
	}
	tr2.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs2 := collectForWindow(r2.Events(), 200*time.Millisecond)
	rev2Dump(t, evs2)
	_, e := countTurns(evs2)
	if sawStart && e == 0 {
		t.Errorf("TurnStarted was delivered to host but the attached runner never ends it")
	}
}

// X4: Respond (out-of-frame) then Detach before the next frame; Attach must NOT re-open the answered card.
func TestRev3RespondThenDetachReopensCard(t *testing.T) {
	ctx := context.Background()
	ad := NewGrokAdapter()
	tr := handshakeEntries(grokInitResp, grokNewResp,
		runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":42,"method":"_x.ai/ask_user_question","params":{"sessionId":"grok-sess-1","toolCallId":"call-q","questions":[{"id":"q1","question":"Go?","options":[{"label":"Yes"}]}]}}`},
	)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-x4"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-x4", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	evs := collectForWindow(r.Events(), 100*time.Millisecond)
	var ixID string
	for _, ev := range evs {
		if ix, ok := ev.(runtime.InteractionOpenedEvent); ok {
			ixID = ix.ID
		}
	}
	if err := r.Respond(ctx, ixID, runtime.Resolution{Kind: runtime.InteractionQuestion, Answers: []runtime.QuestionAnswer{{QuestionID: "q1", Selected: []string{"Yes"}}}}); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, collectForWindow(r.Events(), 100*time.Millisecond)...)
	st, _ := lastCheckpoint(t, evs)
	_ = tr.Detach()
	for range r.Events() {
	}
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	evs2 := collectForWindow(r2.Events(), 150*time.Millisecond)
	for _, ev := range evs2 {
		if ix, ok := ev.(runtime.InteractionOpenedEvent); ok && ix.ID == ixID {
			t.Errorf("answered interaction %s re-opened after Attach", ixID)
		}
	}
}

// X5: user Send wins the race with a background wake: wake id must NOT bind to user turn,
// no ghost queue item, and session settles cleanly.
func TestRev3SendRacesWake(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-x5")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "user msg", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	// grok had already started wake W; the user prompt U is queued behind it.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"U","text":"user msg"}],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"U","text":"user msg"}]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-W","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"U","runningText":"user msg"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"task-completed-W","stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"answer to user"}}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[]}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"U","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"U","stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	s, e := countTurns(evs)
	if ok, why := r.CanIdleRelease(); !ok || s != e {
		t.Errorf("stuck after Send/wake race: starts=%d ends=%d CanIdleRelease=%v (%s)", s, e, ok, why)
	}
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok {
			t.Errorf("unexpected ghost QueueEvent during Send/wake race: %+v", qe)
		}
	}
}

// X6: ReadHistory with a ctx that has no deadline and an agent that never answers
// must time out on its own adapter-side deadline and close the ExecStream.
func TestRev3ReadHistoryNoDeadline(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	stream := host.QueueExec(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"q1"}}}}`},
	)
	done := make(chan error, 1)
	go func() {
		_, err := NewGrokAdapter(WithExecTimeout(200*time.Millisecond)).ReadHistory(context.Background(), host, runtime.SessionRef{Agent: runtime.KindGrok, NativeID: "g1"}, "g1", "")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("ReadHistory err = %v, want DeadlineExceeded", err)
		}
		if !stream.Closed() {
			t.Errorf("ReadHistory timeout did not close ExecStream")
		}
	case <-time.After(1 * time.Second):
		t.Errorf("ReadHistory with background ctx still blocked after 1s (no adapter-side timeout)")
	}
}

// X7: a wake that starts and completes before the previous user turn's RPC reply arrives
// must settle immediately instead of staying stuck open.
func TestRev3FastWakeBeforeReply(t *testing.T) {
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-x7")
	defer tr.Detach()
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"A","runningText":"main"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"A","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"task-completed-W","runningText":"wake"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":{"sessionId":"` + gsid + `","promptId":"A","stopReason":"end_turn"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-W","stop_reason":"end_turn"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	rev2Dump(t, evs)
	s, e := countTurns(evs)
	if ok, why := r.CanIdleRelease(); !ok || s != e {
		t.Errorf("stuck: starts=%d ends=%d CanIdleRelease=%v (%s)", s, e, ok, why)
	}
}

func TestRev3ListSessionsPaginationAndExecClientRequestReject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	host := runtimetest.NewFakeHost(t)
	stream := host.QueueExec(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: agyInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/list"}`},
		// Agent sends an incoming client request mid-Exec; adapter must reply -32601 so it never deadlocks.
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":99,"method":"fs/read_text_file","params":{"path":"/etc/hosts"}}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessions":[{"sessionId":"other1","cwd":"/home/me/other"},{"sessionId":"mine1","cwd":"/home/me/proj"}],"nextCursor":"page-2"}}`},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/list"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"sessions":[{"sessionId":"mine2","cwd":"/home/me/proj"}]}}`},
	)
	sessions, err := NewAgyAdapter().ListSessions(ctx, host, runtime.SessionFilter{Cwd: "/home/me/proj", Limit: 5})
	if err != nil {
		t.Fatalf("ListSessions paginated: %v", err)
	}
	if len(sessions) != 2 || sessions[0].Ref.NativeID != "mine1" || sessions[1].Ref.NativeID != "mine2" {
		t.Fatalf("ListSessions paginated = %+v, want [mine1 mine2]", sessions)
	}
	joined := strings.Join(stream.WriteLines(), "\n")
	if !strings.Contains(joined, `"cursor":"page-2"`) {
		t.Errorf("second session/list missing cursor=page-2: %s", joined)
	}
	if !strings.Contains(joined, `"id":99`) || !strings.Contains(joined, `-32601`) {
		t.Errorf("Exec did not reply -32601 to incoming client request id=99: %s", joined)
	}
}

func TestRev3ReadHistoryToolsTimestampsAndPagination(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Build a history stream with explicit timestamps, tool_call + tool_call_update,
	// and > maxHistoryBatchEvents events to exercise batch capping & cursor pagination.
	ts1 := "2026-11-20T10:00:00Z"
	entries := []runtimetest.RecordingEntry{
		{Dir: "out", Line: `{"method":"initialize"}`},
		{Dir: "in", Line: grokInitResp},
		{Dir: "out", Line: `{"method":"session/list"}`},
		{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessions":[{"sessionId":"g-hist","cwd":"/home/me/orig"}]}}`},
		{Dir: "out", Line: `{"method":"session/load"}`},
		{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-hist","update":{"sessionUpdate":"user_message_chunk","timestamp":"` + ts1 + `","content":{"type":"text","text":"edit file"}}}}`},
		{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-hist","update":{"sessionUpdate":"tool_call","toolCallId":"tc-h1","name":"edit_file","kind":"edit","status":"in_progress","title":"a.txt"}}}`},
		{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-hist","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-h1","status":"completed","content":[{"type":"diff","path":"/home/me/orig/a.txt","oldText":"old","newText":"new"}]}}}`},
		{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-hist","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"}}}}`},
	}
	for i := 0; i < 70; i++ {
		entries = append(entries,
			runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-hist","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"u%d"}}}}`, i)},
			runtimetest.RecordingEntry{Dir: "in", Line: fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"g-hist","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"a%d"}}}}`, i)},
		)
	}
	entries = append(entries, runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"sessionId":"g-hist"}}`})

	host := runtimetest.NewFakeHost(t)
	host.QueueExec(entries...)
	ad := NewGrokAdapter()
	b1, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindGrok, NativeID: "g-hist"}, "g-hist", "")
	if err != nil {
		t.Fatalf("ReadHistory page 1: %v", err)
	}
	if len(b1.Events) != maxHistoryBatchEvents {
		t.Fatalf("page 1 len = %d, want maxHistoryBatchEvents=%d", len(b1.Events), maxHistoryBatchEvents)
	}
	if gotAt := b1.Events[0].Meta().At.UTC().Format(time.RFC3339); gotAt != ts1 {
		t.Errorf("page 1 event[0].At = %s, want %s", gotAt, ts1)
	}
	var sawToolStart, sawToolComplete bool
	for _, ev := range b1.Events {
		switch e := ev.(type) {
		case runtime.ToolStartedEvent:
			if e.ToolUseID == "tc-h1" {
				sawToolStart = true
			}
		case runtime.ToolCompletedEvent:
			if e.ToolUseID == "tc-h1" && e.Diff != "" {
				sawToolComplete = true
			}
		}
	}
	if !sawToolStart || !sawToolComplete {
		t.Errorf("history missing preserved tool call (start=%v complete=%v)", sawToolStart, sawToolComplete)
	}

	// Page 2 resumes cleanly from b1.Cursor and reaches the end.
	host.QueueExec(entries...)
	b2, err := ad.ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindGrok, NativeID: "g-hist"}, "g-hist", b1.Cursor)
	if err != nil {
		t.Fatalf("ReadHistory page 2: %v", err)
	}
	if len(b2.Events) == 0 {
		t.Fatalf("expected remaining events on page 2")
	}
	all := append(append([]runtime.Event(nil), b1.Events...), b2.Events...)
	s, e := countTurns(all)
	// Turns 1..70 are closed by the following user_message_chunk; trailing turn 71 has no
	// explicit turn_completed so no synthetic TurnEnded is emitted (rev5 #4).
	if s != 71 || e != 70 {
		t.Errorf("turns across paginated history = starts:%d ends:%d, want 71/70", s, e)
	}
}

func TestRev3HandleExitDiscardsQueuedItems(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-exit-q")

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "main", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(20 * time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "queued-1", When: runtime.WhenAfterTurn, ClientMsgID: "c-q1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[{"id":"p-q1","text":"queued-1"}],"runningPromptId":"p-main","runningText":"main"}}`)
	time.Sleep(20 * time.Millisecond)
	tr.PushExit(1, "boom")

	var evs []runtime.Event
	for ev := range r.Events() {
		evs = append(evs, ev)
	}
	var sawDiscarded bool
	for _, ev := range evs {
		if qe, ok := ev.(runtime.QueueEvent); ok && qe.ClientMsgID == "c-q1" && qe.State == runtime.QueueDiscarded {
			sawDiscarded = true
		}
	}
	if !sawDiscarded {
		t.Errorf("expected QueueDiscarded for c-q1 on process exit")
	}
}

func TestContractV3TurnIDUniqueAcrossResumeAndAttach(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewGrokAdapter()
	seen := map[string]bool{}

	// Process 1: run Turn 1, then Attach from checkpoint and run Turn 2.
	tr1 := handshakeEntries(grokInitResp, grokNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr1, HolderID: "h-same"}, nil
	}
	r1, err := ad.Open(ctx, host, runtime.OpenReq{SessionKey: "s-tid", Cwd: "/home/me/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r1.Send(ctx, runtime.TurnInput{Text: "t1"}); err != nil {
		t.Fatal(err)
	}
	tr1.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs1 := runtimetest.CollectUntil(t, ctx, r1.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	evs1 = append(evs1, collectForWindow(r1.Events(), 50*time.Millisecond)...)
	for _, ev := range evs1 {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			if seen[ts.TurnID] {
				t.Fatalf("duplicate TurnID %q in process 1", ts.TurnID)
			}
			seen[ts.TurnID] = true
		}
	}
	st, ok := lastCheckpoint(t, evs1)
	if !ok {
		t.Fatal("missing checkpoint after turn 1")
	}
	_ = tr1.Detach()
	for range r1.Events() {
	}

	// Daemon restart -> Attach to surviving holder -> Turn 2 must have a distinct TurnID.
	tr1b := tr1.ResumeFrom(st.LastSeq)
	r1b, err := ad.Attach(ctx, host, tr1b, st)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r1b.Send(ctx, runtime.TurnInput{Text: "t2"}); err != nil {
		t.Fatal(err)
	}
	tr1b.PushStdoutLine(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	evs2 := runtimetest.CollectUntil(t, ctx, r1b.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	for _, ev := range evs2 {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			if seen[ts.TurnID] {
				t.Fatalf("duplicate TurnID %q after Attach", ts.TurnID)
			}
			seen[ts.TurnID] = true
		}
	}
	_ = tr1b.Detach()

	// Process 2: Open(ResumeNativeID) in a NEW holder process -> Turn 3 must NOT collide.
	// Grok resumes with session/load, which replays the two user messages first
	// (rev6 #11: the replay count is where numbering continues).
	replayed := func(kind, text string) runtimetest.RecordingEntry {
		return runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + gsid + `","update":{"sessionUpdate":"` + kind + `","content":{"type":"text","text":"` + text + `"}},"_meta":{"isReplay":true}}}`}
	}
	tr2 := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: grokInitResp},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"session/load"}`},
		replayed("user_message_chunk", "t1"),
		replayed("agent_message_chunk", "a1"),
		replayed("user_message_chunk", "t2"),
		replayed("agent_message_chunk", "a2"),
		runtimetest.RecordingEntry{Dir: "in", Line: grokNewResp},
	)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr2, HolderID: "h-resumed-2"}, nil
	}
	r2, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey:     "s-tid",
		Cwd:            "/home/me/proj",
		ResumeNativeID: gsid,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr2.Detach()
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "t3"}); err != nil {
		t.Fatal(err)
	}
	tr2.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	evs3 := runtimetest.CollectUntil(t, ctx, r2.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	for _, ev := range evs3 {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			if seen[ts.TurnID] {
				t.Fatalf("TurnID %q collided across resumed process!", ts.TurnID)
			}
			seen[ts.TurnID] = true
		}
	}
	if len(seen) != 3 {
		t.Fatalf("expected 3 unique TurnIDs across process 1 + attach + resumed process 2, got %d (%v)", len(seen), seen)
	}
}

func TestRev2InterjectionMessagesCarryClientMsgID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Agy steer emits MessageEvent{RoleUser, Interjection: true, ClientMsgID}.
	t.Run("agy_interjection_client_msg_id", func(t *testing.T) {
		tr := handshakeEntries(agyInitResp, agyNewResp)
		r := rev2Open(t, NewAgyAdapter(), tr, "h-agy-ij")
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", ClientMsgID: "c1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "nudge agy", When: runtime.WhenSteer, ClientMsgID: "c-steer-agy"}); err != nil {
			t.Fatal(err)
		}
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			m, ok := ev.(runtime.MessageEvent)
			return ok && m.Role == runtime.RoleUser && m.Interjection
		})
		m := evs[len(evs)-1].(runtime.MessageEvent)
		if m.ClientMsgID != "c-steer-agy" || m.Text != "nudge agy" {
			t.Fatalf("Agy interjection message = %+v, want ClientMsgID=c-steer-agy Text=nudge agy", m)
		}
	})

	// Grok _x.ai/session/interjection carries ClientMsgID from SendSteer.
	t.Run("grok_interjection_client_msg_id", func(t *testing.T) {
		tr := handshakeEntries(grokInitResp, grokNewResp)
		r := rev2Open(t, NewGrokAdapter(), tr, "h-grok-ij")
		defer tr.Detach()

		if _, err := r.Send(ctx, runtime.TurnInput{Text: "first", ClientMsgID: "c1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "nudge grok", When: runtime.WhenSteer, ClientMsgID: "c-steer-grok"}); err != nil {
			t.Fatal(err)
		}
		tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session/interjection","params":{"sessionId":"` + gsid + `","text":"nudge grok"}}`)
		evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			m, ok := ev.(runtime.MessageEvent)
			return ok && m.Role == runtime.RoleUser && m.Interjection
		})
		m := evs[len(evs)-1].(runtime.MessageEvent)
		if m.ClientMsgID != "c-steer-grok" || m.Text != "nudge grok" {
			t.Fatalf("Grok interjection message = %+v, want ClientMsgID=c-steer-grok Text=nudge grok", m)
		}
	})
}

func TestRev2GenericLiveModelSwitchHonest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewGenericAdapter("acp")
	if ad.Caps().LiveModelSwitch {
		t.Fatalf("generic StaticCaps().LiveModelSwitch = true, want false")
	}
	noModelsNewResp := `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"gen-no-model"}}`
	tr := handshakeEntries(genInitResp, noModelsNewResp)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h-gen-nomodel"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "s-gen-nm",
		Cwd:        "/home/me/proj",
		Launcher:   runtime.LauncherConfig{Command: []string{"my-acp"}},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer tr.Detach()
	if r.Caps().LiveModelSwitch {
		t.Fatalf("generic Runner.Caps().LiveModelSwitch = true when agent exposes no models, want false")
	}
}
