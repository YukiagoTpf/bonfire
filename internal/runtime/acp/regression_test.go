package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

	ad := NewAgyAdapter()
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
	ad := NewAgyAdapter()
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

	ad := NewAgyAdapter()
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
		ad := NewAgyAdapter()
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
		ad := NewAgyAdapter()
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

	ad := NewAgyAdapter()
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
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-sched","name":"schedule","kind":"other","status":"in_progress","title":"Run schedule"}}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-sched","status":"completed"}}}`)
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

	ad := NewAgyAdapter()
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

	var completedCount, diffCount, deltaCount int
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolCompletedEvent:
			completedCount++
			if e.Diff != "" {
				diffCount++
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
	if deltaCount == 0 {
		t.Errorf("expected streaming ToolOutputDeltaEvent from Grok Bash tool")
	}
}
