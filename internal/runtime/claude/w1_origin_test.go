package claude

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestW1HandbackAfterParent(t *testing.T) {
	fixture, err := os.ReadFile("testdata/w1-handback.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(fixture)), "\n")
	for _, tc := range []struct {
		name        string
		noticeFirst bool
		replay      bool
		longReport  bool
	}{
		{name: "replay first", replay: true},
		{name: "live after notification", noticeFirst: true, longReport: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := slices.Clone(lines)
			if !tc.replay {
				frames[5] = strings.Replace(frames[5], `"isReplay":true`, `"isReplay":false`, 1)
			}
			if tc.noticeFirst {
				frames[5], frames[6] = frames[6], frames[5]
			}
			report := "The project has one test."
			if tc.longReport {
				body := report + "\n\n" + strings.Repeat("x", 20<<10)
				wire, _ := json.Marshal(body)
				for i, frame := range frames {
					frames[i] = strings.ReplaceAll(frame, report, string(wire[1:len(wire)-1]))
				}
				report = body
			}
			testW1LiveHandback(t, frames, report)
		})
	}
}

func testW1LiveHandback(t *testing.T, frames []string, report string) {
	t.Helper()
	tr := manualScenario(nil).Transport
	_, _, r := openOn(t, tr, defaultReq())
	tr.PushStdoutLine(`{"type":"system","subtype":"init"}`)
	for _, line := range frames {
		tr.PushStdoutLine(line)
	}
	tr.PushStdoutLine(`{"type":"system","subtype":"session_title_changed","title":"Barrier"}`)
	evs := until[runtime.SessionMetaEvent](t, ctx5(t), r, func(e runtime.SessionMetaEvent) bool { return e.Title == "Barrier" })
	if slices.ContainsFunc(find[runtime.MessageEvent](evs), func(e runtime.MessageEvent) bool { return e.Role == runtime.RoleUser }) {
		t.Error("provider hand-back became a user message")
	}
	tasks := find[runtime.BackgroundTaskEvent](evs)
	if len(tasks) == 0 {
		t.Fatal("no task updates")
	}
	last := tasks[len(tasks)-1].Task
	if last.State != "completed" || last.TaskID != "child-task" || last.ToolUseID != "agent-call" ||
		last.Description != "Inspect the project" || last.AgentType != "Explore" || last.Progress != "Running Read" ||
		last.TotalTokens != 101 || last.ToolUses != 2 || last.Report != "The project has one test." {
		t.Errorf("last task = %+v", last)
	}
	reports := 0
	for _, event := range tasks {
		if event.Task.Report != "" {
			reports++
		}
	}
	if reports != 1 {
		t.Errorf("report updates = %d", reports)
	}
	results := find[runtime.ToolCompletedEvent](evs)
	if len(results) != 1 || results[0].ToolUseID != "agent-call" || results[0].Output != report {
		t.Errorf("Agent results = %d, want one report of %d bytes", len(results), len(report))
	}
	starts := find[runtime.TurnStartedEvent](evs)
	if len(starts) != 1 {
		t.Errorf("turns after hand-back = %+v", starts)
	}
}

func TestW1HistoryHandback(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	cfg := t.TempDir()
	host.SetAmbientEnv(map[string]string{"CLAUDE_CONFIG_DIR": cfg})
	ref := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: uuidN(90)}
	dir := filepath.Join(cfg, "projects", "project")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ref.NativeID+".jsonl")
	fixture, err := os.ReadFile("testdata/w1-agent-history.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	report := "The project has one test.\n\n" + strings.Repeat("x", 20<<10)
	wire, _ := json.Marshal(report)
	fixture = bytes.ReplaceAll(fixture, []byte("The project has one test."), wire[1:len(wire)-1])
	ad := newTestAdapter()
	check := func(evs []runtime.Event) {
		t.Helper()
		starts := find[runtime.TurnStartedEvent](evs)
		if len(starts) != 3 || starts[1].TriggerTaskID != "child-task" ||
			starts[1].Trigger != runtime.TriggerBackgroundWake || starts[1].Prompt != "Inspect the project" ||
			starts[2].Trigger != runtime.TriggerUser || !strings.Contains(starts[2].Prompt, "pasted by hand") {
			t.Errorf("starts = %+v", starts)
		}
		results := find[runtime.ToolCompletedEvent](evs)
		if len(results) != 1 || results[0].ToolUseID != "agent-call" || results[0].Output != report {
			t.Errorf("Agent results = %d, want one report of %d bytes", len(results), len(report))
		}
		var prior uint64
		for _, ev := range evs {
			if ev.Meta().Seq <= prior {
				t.Fatal("history sequence out of order")
			}
			prior = ev.Meta().Seq
		}
	}
	write := func(content []byte) {
		t.Helper()
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(cursor string) *runtime.HistoryBatch {
		t.Helper()
		batch, err := ad.ReadHistory(t.Context(), host, ref, ref.NativeID, cursor)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	write(fixture)
	full := read("")
	check(full.Events)

	lines := bytes.SplitAfter(fixture, []byte("\n"))
	write(bytes.Join(lines[:5], nil))
	first := read("")
	write(fixture)
	second := read(first.Cursor)
	if second.Reset {
		t.Fatal("appending a hand-back after a closed turn reset history")
	}
	check(append(first.Events, second.Events...))
}

func TestW1SentPasteAndBackgroundWake(t *testing.T) {
	ctx := ctx5(t)
	tr := manualScenario(nil).Transport
	_, _, r := openOn(t, tr, defaultReq())
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"assistant","uuid":"launch","message":{"role":"assistant","content":[{"type":"tool_use","id":"agent-call","name":"Agent","input":{"description":"Inspect the project","run_in_background":true}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"child-task","tool_use_id":"agent-call","task_type":"local_agent","is_backgrounded":true}`)
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"user","uuid":"meta","isReplay":true,"isMeta":true,"message":{"role":"user","content":"metadata"}}`)
	tr.PushStdoutLine(`{"type":"user","uuid":"reminder","isReplay":true,"message":{"role":"user","content":"<system-reminder>context</system-reminder>"}}`)
	tr.PushStdoutLine(`{"type":"user","uuid":"command","isReplay":true,"message":{"role":"user","content":"<local-command-stdout>output</local-command-stdout>"}}`)
	tr.PushStdoutLine(`{"type":"user","uuid":"wake","isReplay":true,"message":{"role":"user","content":"<agent-message from=\"child-task\">The project has one test.</agent-message>"}}`)
	evs := until[runtime.TurnStartedEvent](t, ctx, r, nil)
	wake := find[runtime.TurnStartedEvent](evs)[0]
	if wake.Trigger != runtime.TriggerBackgroundWake || wake.TriggerTaskID != "child-task" || wake.Prompt != "Inspect the project" {
		t.Fatalf("wake = %+v", wake)
	}
	if msgs := find[runtime.MessageEvent](evs); len(msgs) != 0 {
		t.Fatalf("injected messages = %+v", msgs)
	}
	tr.PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, r, nil)
	paste := `<agent-message from="child-task">I pasted this example</agent-message>`
	res := send(t, ctx, r, runtime.TurnInput{Text: paste})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	body, err := json.Marshal(map[string]any{
		"type": "user", "uuid": res.MessageID, "isReplay": true,
		"message": map[string]string{"role": "user", "content": paste},
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(string(body))
	tr.PushStdoutLine(resultLine)
	evs = until[runtime.TurnEndedEvent](t, ctx, r, nil)
	starts := find[runtime.TurnStartedEvent](evs)
	if len(starts) != 1 || starts[0].Trigger != runtime.TriggerUser || starts[0].Prompt != paste {
		t.Fatalf("pasted input starts = %+v", starts)
	}
}
