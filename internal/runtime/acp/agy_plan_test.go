package acp

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestAgyPlanFromTitleOnlyToolCall(t *testing.T) {
	tr := basicTurnTransport(agyInitResp, agyNewResp, func(id string) []string {
		return []string{
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"steps","kind":"other","title":"Run update_steps","rawInput":{"steps":[{"title":" Check output ","status":"done"},{"title":"Report","status":"in_progress"}]}}}}`,
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"steps","status":"completed"}}}`,
			`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`,
		}
	})
	r, ctx := openAgyQuestionTest(t, tr)
	events := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	count := 0
	for _, ev := range events {
		if e, ok := ev.(runtime.TodoUpdatedEvent); ok {
			count++
			if len(e.Items) != 2 || e.Items[0].Text != "Check output" || e.Items[0].Status != runtime.TodoDone ||
				e.Items[1].Status != runtime.TodoInProgress {
				t.Fatalf("unexpected checklist: %+v", e.Items)
			}
		}
	}
	if count != 1 {
		t.Fatalf("got %d checklist events, want 1", count)
	}
}
