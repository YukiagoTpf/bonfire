package main

import (
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestWatchToolUpdates(t *testing.T) {
	var printed []*pb.Item
	w := watchItems{print: func(it *pb.Item) { printed = append(printed, it) }}
	w.add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Seq: 1, ToolUseId: "a", ToolName: "Bash"})
	w.add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Seq: 2, ToolUseId: "b", ToolName: "Read"})
	w.add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Seq: 3, ToolUseId: "a", ToolSummary: "make test", ToolKind: pb.ToolKind_TOOL_KIND_RUN})
	w.add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Seq: 4, ToolUseId: "a", Text: "ok"})
	w.add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Seq: 5, TurnEnd: true})
	w.flush()
	if len(printed) != 4 || printed[0].Seq != 1 || printed[0].ToolSummary != "make test" ||
		printed[0].ToolKind != pb.ToolKind_TOOL_KIND_RUN || printed[1].Seq != 4 || printed[2].Seq != 2 || printed[3].Seq != 5 {
		t.Fatalf("unexpected watch output: %v", printed)
	}
}
