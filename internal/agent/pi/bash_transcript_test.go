package pi

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestPiUserBashExecutionPairsTranscriptResults(t *testing.T) {
	const path = "testdata/bash-execution.jsonl"
	items := readAll(t, OpenTranscript(path, "", ""))
	if len(items) != 4 {
		t.Fatalf("got %d items, want two command/result pairs", len(items))
	}
	for _, tt := range []struct {
		call, result *pb.Item
		cmd, output  string
		failed       bool
	}{
		{items[0], items[1], "printf hello", "hello", false},
		{items[2], items[3], "exit 3", "", true},
	} {
		if tt.call.Kind != pb.ItemKind_ITEM_KIND_TOOL_USE || tt.call.ToolUseId == "" || tt.call.ToolSummary != tt.cmd ||
			tt.result.Kind != pb.ItemKind_ITEM_KIND_TOOL_RESULT || tt.result.ToolUseId != tt.call.ToolUseId || tt.result.Text != tt.output || tt.result.IsError != tt.failed {
			t.Errorf("command %q: call %v, result %v", tt.cmd, tt.call, tt.result)
		}
		full, err := ReadItemAt(path, tt.result.Source)
		if err != nil || !proto.Equal(full, tt.result) {
			t.Errorf("full result = %v, err = %v", full, err)
		}
	}
	if items[0].ToolUseId == items[2].ToolUseId {
		t.Error("different commands use the same id")
	}
}
