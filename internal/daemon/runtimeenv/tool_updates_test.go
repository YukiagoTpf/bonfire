package runtimeenv

import (
	"context"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestToolUpdatesLiveAndHistory(t *testing.T) {
	ctx := context.Background()
	meta := runtime.EventMeta{TurnID: "turn"}
	start := runtime.ToolStartedEvent{EventMeta: meta, ToolUseID: "call", ToolName: "Bash", ToolKind: runtime.ToolRun, Summary: "run test"}
	update := runtime.ToolUpdatedEvent{EventMeta: meta, ToolUseID: "call", ToolKind: runtime.ToolRun, Summary: "run test"}
	changed := update
	changed.Summary = "make test"
	events := []runtime.Event{start, update, changed, changed, runtime.ToolCompletedEvent{EventMeta: meta, ToolUseID: "call"}}
	for _, mode := range []string{"live", "history"} {
		t.Run(mode, func(t *testing.T) {
			e, _, s := endingEnv(t, &endingAdapter{})
			s.holderID = ""
			if mode == "live" {
				for _, ev := range events {
					e.handleEvent(ctx, s, nil, nil, ev)
				}
			} else {
				e.ingestHistory(ctx, s, &runtime.HistoryBatch{Events: events}, true)
			}
			if len(s.items) != 3 || s.itemCursor != 3 {
				t.Fatalf("got %d items at cursor %d, want start, changed update and result", len(s.items), s.itemCursor)
			}
			it, err := decodeBufferedItem(s.items[1])
			if err != nil || it.GetKind() != pb.ItemKind_ITEM_KIND_TOOL_USE || it.GetToolSummary() != "make test" {
				t.Fatalf("updated item = %v, err = %v", it, err)
			}
		})
	}
}
