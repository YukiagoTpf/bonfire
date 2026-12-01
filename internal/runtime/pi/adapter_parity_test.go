package pi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestRecordedWriteHasDiff(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/03_tools.jsonl", "create a.txt with hi")
	seq := collectTurns(t, r.Events())
	for _, event := range seq.all {
		if tool, ok := event.(runtime.ToolStartedEvent); ok && tool.ToolName == "write" {
			if tool.Diff != "+hi" || tool.LinesAdded != 1 || tool.LinesRemoved != 0 {
				t.Fatalf("write diff = %q, +%d -%d", tool.Diff, tool.LinesAdded, tool.LinesRemoved)
			}
			return
		}
	}
	t.Fatal("missing write tool start")
}

func TestPiEditMetadataMatchesHistory(t *testing.T) {
	for _, tc := range []struct {
		name, args, diff string
		added, removed   uint32
	}{
		{"legacy", `{"path":"a.txt","oldText":"same\nold","newText":"same\nnew"}`, " same\n-old\n+new", 1, 1},
		{"multiple", `{"path":"a.txt","edits":[{"oldText":"old","newText":"new"},{"oldText":"removed","newText":"added\nsecond"}]}`,
			"-old\n+new\n@@\n-removed\n+added\n+second", 3, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Runner{host: runtimetest.NewFakeHost(t), events: make(chan runtime.Event, 8), openTools: map[string]bool{}}
			raw := []byte(`{"type":"tool_execution_start","toolCallId":"edit","toolName":"edit","args":` + tc.args + `}`)
			r.handleLine(raw)
			live := (<-r.events).(runtime.ToolStartedEvent)
			msg := &piMessage{Role: "assistant", Content: json.RawMessage(`[{"type":"toolCall","id":"edit","name":"edit","arguments":` + tc.args + `}]`)}
			history, _ := messageHistoryEvents("entry", msg, func() runtime.EventMeta { return runtime.EventMeta{} })
			for _, tool := range []runtime.ToolStartedEvent{live, history[0].(runtime.ToolStartedEvent)} {
				if tool.Diff != tc.diff || tool.LinesAdded != tc.added || tool.LinesRemoved != tc.removed {
					t.Errorf("edit diff = %q, +%d -%d, want %q, +%d -%d", tool.Diff, tool.LinesAdded, tool.LinesRemoved, tc.diff, tc.added, tc.removed)
				}
			}
		})
	}
}

func TestPiBashExitIsError(t *testing.T) {
	r := &Runner{host: runtimetest.NewFakeHost(t), events: make(chan runtime.Event, 8)}
	r.handleLine([]byte(`{"type":"tool_execution_end","toolName":"bash","toolCallId":"bash","isError":false,"result":{"exitCode":3}}`))
	live := (<-r.events).(runtime.ToolCompletedEvent)
	code := 3
	msg := &piMessage{Role: "bashExecution", ExitCode: &code}
	r.endMessage(msg)
	<-r.events // bash tool start
	liveBash := (<-r.events).(runtime.ToolCompletedEvent)
	next := func() runtime.EventMeta { return runtime.EventMeta{} }
	historyBash, _ := messageHistoryEvents("entry", msg, next)
	historyTool, _ := messageHistoryEvents("entry", &piMessage{Role: "toolResult", ToolName: "bash", ExitCode: &code}, next)
	for _, result := range []runtime.ToolCompletedEvent{live, liveBash, historyBash[1].(runtime.ToolCompletedEvent), historyTool[0].(runtime.ToolCompletedEvent)} {
		if !result.IsError || result.ExitCode == nil || *result.ExitCode != code {
			t.Errorf("bash result = %+v, want exit code 3 marked as an error", result)
		}
	}
}

func TestPiRawSummaries(t *testing.T) {
	r := &Runner{host: runtimetest.NewFakeHost(t), events: make(chan runtime.Event, 8)}
	for _, tc := range []struct {
		line, want string
		visible    bool
	}{
		{`{"type":"future_record","body":"private"}`, "future_record", true},
		{"private malformed stdout", "unparsed stdout line", true},
		{`{"type":"extension_ui_response","value":"private"}`, "", false},
	} {
		r.handleLine([]byte(tc.line))
		select {
		case event := <-r.events:
			raw, ok := event.(runtime.RawEvent)
			if !ok || raw.Visible != tc.visible || raw.Summary != tc.want {
				t.Errorf("got %#v, want visibility %t and summary %q", event, tc.visible, tc.want)
			}
		case <-time.After(time.Second):
			t.Errorf("no event for %s", tc.line)
		}
	}
}
