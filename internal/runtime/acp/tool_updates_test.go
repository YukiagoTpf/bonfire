package acp

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestRecordedToolMetadataUpdates(t *testing.T) {
	for _, tt := range []struct {
		file, command string
	}{
		{"grok/03-tools-diff.jsonl", "cat a.txt"},
		{"agy/03-tools-perm.jsonl", "cat a.txt"},
	} {
		t.Run(tt.file, func(t *testing.T) {
			entries, err := runtimetest.LoadRecording(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			var frames []rpcMessage
			for _, e := range entries {
				if e.Dir != "in" {
					continue
				}
				var message rpcMessage
				if json.Unmarshal([]byte(e.Line), &message) == nil && message.Method == "session/update" {
					frames = append(frames, message)
				}
			}
			events, _ := coalesceReplayHistory(frames, time.Unix(1, 0))
			var starts, diffs, results int
			var command string
			for _, e := range events {
				switch e := e.(type) {
				case runtime.ToolStartedEvent:
					starts++
					if e.ToolKind == runtime.ToolEdit && e.Diff != "" && e.FilePath != "" && e.Summary == e.FilePath {
						diffs++
					}
					if e.ToolKind == runtime.ToolRun {
						command = e.Summary
					}
				case runtime.ToolUpdatedEvent:
					t.Fatal("history amendment shifted the event offsets")
				case runtime.ToolCompletedEvent:
					results++
				}
			}
			if starts != 3 || diffs != 2 || results != 3 || command != tt.command {
				t.Fatalf("starts=%d with edit metadata=%d results=%d command=%q", starts, diffs, results, command)
			}
		})
	}
}

func TestACPConcreteToolSubjects(t *testing.T) {
	for _, tt := range []struct {
		name, kind, title, fields, summary, reason string
		toolKind                                   runtime.ToolKind
	}{
		{"write_file", "edit", "File a.txt", `"rawInput":{"Path":"/home/me/a.txt"}`, "/home/me/a.txt", "File a.txt", runtime.ToolEdit},
		{"run_command", "execute", "touch ask-me.txt", `"rawInput":{"CommandLine":"touch ask-me.txt"}`, "touch ask-me.txt", "", runtime.ToolRun},
		{"run_terminal_command", "execute", "Run command", `"rawInput":{"command":"cat a.txt"},"args":{"CommandLine":"pwd"},"_meta":{"x.ai/tool":{"kind":"other"}}`, "cat a.txt", "Run command", runtime.ToolRun},
		{"read_file", "read", "File a.txt", `"locations":[{"path":"/home/me/a.txt"}]`, "/home/me/a.txt", "File a.txt", runtime.ToolRead},
		{"edit_file", "edit", "Edit file", `"content":[{"type":"diff","path":"/home/me/a.txt","oldText":"old","newText":"new"}]`, "/home/me/a.txt", "Edit file", runtime.ToolEdit},
		{"schedule", "other", "Run schedule", `"args":{"CronExpression":"*/5 * * * *","Prompt":"Check the report"}`, "*/5 * * * *: Check the report", "Run schedule", runtime.ToolOther},
		{"new_tool", "other", "Generic title", `"rawInput":{}`, "", "Generic title", runtime.ToolOther},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &acpRunner{
				flavor:    &genericFlavor{},
				host:      runtimetest.NewFakeHost(t),
				events:    make(chan runtime.Event, 8),
				openTools: map[string]openToolState{},
				openIxs:   map[string]pendingInteraction{},
			}
			call := `{"toolCallId":"tool","name":"` + tt.name + `","kind":"` + tt.kind + `","title":"` + tt.title + `",` + tt.fields + `}`
			var tool toolCallPayload
			if err := json.Unmarshal([]byte(call), &tool); err != nil {
				t.Fatal(err)
			}
			r.handleToolCallStart("", tool)
			start := (<-r.events).(runtime.ToolStartedEvent)
			if start.Summary != tt.summary || start.ToolKind != tt.toolKind {
				t.Errorf("start = %q (%s), want %q (%s)", start.Summary, start.ToolKind, tt.summary, tt.toolKind)
			}
			r.handleToolCallUpdate("", toolCallPayload{ToolCallID: "tool", Title: "Updated title"})
			if got := r.openTools["tool"].Summary; got != tt.summary {
				t.Errorf("title-only update changed summary to %q", got)
			}
			r.handleIncomingRequest(rpcMessage{
				ID: json.RawMessage("1"), Method: "session/request_permission",
				Params: json.RawMessage(`{"toolCall":` + call + `}`),
			}, nil)
			ev := (<-r.events)
			if _, ok := ev.(runtime.ToolUpdatedEvent); ok {
				ev = <-r.events
			}
			opened := ev.(runtime.InteractionOpenedEvent)
			card := opened.Permission
			if opened.Title != tt.title || card.Summary != tt.summary || card.Reason != tt.reason || card.ToolKind != tt.kind {
				t.Errorf("title %q permission = %+v, want title %q, summary %q, reason %q and kind %q", opened.Title, card, tt.title, tt.summary, tt.reason, tt.kind)
			}
		})
	}
}

func TestACPUnknownRawSummary(t *testing.T) {
	r := &acpRunner{
		flavor: &grokFlavor{},
		host:   runtimetest.NewFakeHost(t),
		events: make(chan runtime.Event, 8),
	}
	for _, tc := range []struct{ method, update, want string }{
		{"session/update", "future_update", "future_update"},
		{"_x.ai/session_notification", "future_detail", "future_detail"},
		{"_x.ai/future_method", "future_detail", "_x.ai/future_method"},
	} {
		r.handleIncomingNotification(rpcMessage{
			Method: tc.method, Params: json.RawMessage(`{"update":{"sessionUpdate":"` + tc.update + `","detail":"private"}}`),
		}, nil)
		select {
		case event := <-r.events:
			raw, ok := event.(runtime.RawEvent)
			if !ok || !raw.Visible || raw.Summary != tc.want {
				t.Errorf("%s produced %#v, want visible raw summary %q", tc.method, event, tc.want)
			}
		default:
			t.Errorf("%s produced no event", tc.method)
		}
	}
}
