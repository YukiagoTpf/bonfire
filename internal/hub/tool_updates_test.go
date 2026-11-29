package hub

import (
	"slices"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestToolUpdatesAcrossReports(t *testing.T) {
	f := &folder{}
	s := &session{sum: &pb.SessionSummary{}}
	f.apply([]*pb.Item{{Seq: 1, TsMs: 1000, Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolUseId: "call", ToolName: "Edit", ToolKind: pb.ToolKind_TOOL_KIND_OTHER}})
	s.applyRecent(f.recent)
	f.apply([]*pb.Item{{Seq: 2, TsMs: 2000, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "Editing"}})
	s.applyRecent(f.recent)
	f = f.clone()
	f.apply([]*pb.Item{{Seq: 3, TsMs: 3000, Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolUseId: "call", ToolKind: pb.ToolKind_TOOL_KIND_EDIT, ToolSummary: "Update file", FilePath: "a.txt", Diff: "-old\n+new", LinesAdded: 1, LinesRemoved: 1}})
	s.applyRecent(f.recent)
	if !slices.Equal(s.sum.Recent, []string{"Edit Update file", "Editing"}) {
		t.Fatalf("expected the recent line to update in place, got %q", s.sum.Recent)
	}
	if f.cur.Stats.Tools != 1 || f.cur.Steps[0].Count != 1 || f.cur.Steps[0].Tools[0].Kind != pb.ToolKind_TOOL_KIND_EDIT {
		t.Fatalf("expected one edit at its original step, got %v", f.cur)
	}
	if f.cur.Activity != "Update file" || f.cur.ActivitySinceMs != 1000 {
		t.Fatalf("unexpected activity: %v", f.cur)
	}
	f.apply([]*pb.Item{{Seq: 4, TsMs: 4000, Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, ToolUseId: "call", FilePath: "a.txt", Diff: "+final", LinesAdded: 1}})
	if f.cur.Activity != "" || len(f.cur.Edits) != 1 || f.cur.Edits[0].LinesAdded != 1 || f.cur.Edits[0].LinesRemoved != 0 {
		t.Fatalf("expected one completed edit with final line counts, got %v", f.cur)
	}
}
