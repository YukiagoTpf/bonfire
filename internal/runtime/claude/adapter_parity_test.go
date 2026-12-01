package claude

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestClaudeToolClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind runtime.ToolKind
	}{
		{"Monitor", runtime.ToolRun}, {"SendMessage", runtime.ToolOther}, {"Workflow", runtime.ToolAgent},
		{"NotebookRead", runtime.ToolRead}, {"LSP", runtime.ToolRead}, {"LS", runtime.ToolSearch},
		{"ToolSearch", runtime.ToolOther}, {"TaskStop", runtime.ToolTasks}, {"CronList", runtime.ToolTasks},
		{"mcp__example__lookup", runtime.ToolOther},
	} {
		if got := toolKind(tc.name); got != tc.kind {
			t.Errorf("%s kind = %s, want %s", tc.name, got, tc.kind)
		}
	}
}

func TestClaudeMultiEditStartsWithDiff(t *testing.T) {
	input := json.RawMessage(`{"file_path":"/home/me/a.txt","edits":[
		{"old_string":"same\nold","new_string":"same\nnew"},
		{"old_string":"removed","new_string":"added\nsecond"}
	]}`)
	got := toolStarted(runtime.EventMeta{}, block{ID: "tool", Name: "MultiEdit", Input: input}, "/home/me")
	want := " same\n-old\n+new\n@@\n-removed\n+added\n+second"
	if got.Diff != want || got.LinesAdded != 3 || got.LinesRemoved != 2 {
		t.Fatalf("MultiEdit start diff = %q, +%d -%d, want %q, +3 -2", got.Diff, got.LinesAdded, got.LinesRemoved, want)
	}
}

func TestClaudeUnknownRawSummaries(t *testing.T) {
	r := &runner{s: sessState{Blocks: map[string]int{}}}
	for _, tc := range []struct{ line, want string }{
		{`{"type":"future_line","body":"private"}`, "future_line"},
		{`{"type":"system","subtype":"future_system","body":"private"}`, "future_system"},
		{`{"type":"assistant"}`, "assistant"},
		{`{"type":"assistant","message":{"id":"msg","model":"<synthetic>","content":[]}}`, ""},
		{`{"type":"assistant","message":{"id":"msg","content":[{"type":"future_block","text":"private"}]}}`, "future_block"},
		{`{"type":"system","subtype":"thinking_tokens"}`, ""},
		{`{"type":"tool_use_summary","summary":"Read one file","preceding_tool_use_ids":["tool"]}`, ""},
	} {
		evs, _ := r.handleLine([]byte(tc.line), runtime.Frame{At: time.Unix(1, 0)})
		var summaries []string
		for _, ev := range evs {
			if raw, ok := ev.(runtime.RawEvent); ok && raw.Visible {
				summaries = append(summaries, raw.Summary)
			}
		}
		if tc.want == "" && len(summaries) == 0 {
			continue
		}
		if len(summaries) != 1 || summaries[0] != tc.want {
			t.Errorf("raw summaries = %q, want %q", summaries, tc.want)
		}
	}
}

func TestClaudeQuestionOptionKeepsPreview(t *testing.T) {
	r := &runner{}
	event := r.openedEventLocked(&pendingIx{
		Kind:  runtime.InteractionQuestion,
		Input: json.RawMessage(`{"questions":[{"question":"Choose a layout","options":[{"label":"Card","preview":"+---+\n| A |\n+---+"}]}]}`),
	}, time.Unix(1, 0))
	if got := event.Questions[0].Options[0].Preview; got != "+---+\n| A |\n+---+" {
		t.Fatalf("preview = %q", got)
	}
}
