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
		{"grok/03-tools-diff.jsonl", "Execute `cat a.txt`"},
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
					if e.ToolKind == runtime.ToolEdit && e.Diff != "" && e.FilePath != "" {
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
