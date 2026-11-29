package protocol

import (
	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// MergeToolItem applies the metadata in an update or result, keeping the
// call's original sequence and timestamp. It returns call itself if nothing
// changed. Line counts travel with the diff so either count can become zero.
func MergeToolItem(call, update *pb.Item) *pb.Item {
	name, input, size := call.ToolName, call.ToolInput, call.FullSize
	kind, summary := call.ToolKind, call.ToolSummary
	path, diff, added, removed := call.FilePath, call.Diff, call.LinesAdded, call.LinesRemoved
	if update.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
		if update.ToolName != "" {
			name = update.ToolName
		}
		if update.ToolInput != "" {
			input, size = update.ToolInput, update.FullSize
		}
		if update.ToolKind != pb.ToolKind_TOOL_KIND_UNSPECIFIED {
			kind = update.ToolKind
		}
		if update.ToolSummary != "" {
			summary = update.ToolSummary
		}
	}
	if update.FilePath != "" {
		path = update.FilePath
	}
	if update.Diff != "" || update.LinesAdded != 0 || update.LinesRemoved != 0 {
		diff, added, removed = update.Diff, update.LinesAdded, update.LinesRemoved
	}
	if name == call.ToolName && input == call.ToolInput && size == call.FullSize &&
		kind == call.ToolKind && summary == call.ToolSummary && path == call.FilePath &&
		diff == call.Diff && added == call.LinesAdded && removed == call.LinesRemoved {
		return call
	}
	out := proto.Clone(call).(*pb.Item)
	out.ToolName, out.ToolInput, out.FullSize = name, input, size
	out.ToolKind, out.ToolSummary, out.FilePath = kind, summary, path
	out.Diff, out.LinesAdded, out.LinesRemoved = diff, added, removed
	return out
}
