package daemon

import (
	"slices"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestDigestToolUpdates(t *testing.T) {
	d, _, _ := newDigestRig(t, "")
	d.Observe("s1", 1, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "edit a file", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolKind: pb.ToolKind_TOOL_KIND_EDIT, ToolUseId: "edit", FilePath: "draft.txt"},
	}, false)
	d.Observe("s1", 3, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolUseId: "edit", FilePath: "saved.txt"},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, ToolUseId: "edit", FilePath: "final.txt"},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "done", TurnEnd: true},
	}, false)
	turn, _, ok := d.next()
	if !ok || !slices.Equal(turn.files, []string{"final.txt"}) {
		t.Fatalf("expected one final file in the brief, got %v", turn)
	}
}
