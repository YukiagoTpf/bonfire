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
		file    string
		updates int
	}{
		{"grok/03-tools-diff.jsonl", 3},
		{"agy/03-tools-perm.jsonl", 2},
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
			var starts, updates, diffs, results int
			for _, e := range events {
				switch e := e.(type) {
				case runtime.ToolStartedEvent:
					starts++
				case runtime.ToolUpdatedEvent:
					updates++
					if e.ToolKind == runtime.ToolEdit && e.Diff != "" && e.FilePath != "" {
						diffs++
					}
				case runtime.ToolCompletedEvent:
					results++
				}
			}
			if starts != 3 || updates != tt.updates || diffs != 2 || results != 3 {
				t.Fatalf("starts=%d updates=%d with edit metadata=%d results=%d", starts, updates, diffs, results)
			}
		})
	}
}
