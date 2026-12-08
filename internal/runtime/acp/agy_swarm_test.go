package acp

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestAgySwarmAddToolLifecycle(t *testing.T) {
	tr := basicTurnTransport(agyInitResp, agyNewResp, func(id string) []string {
		return []string{
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"swarm-add","kind":"other","title":"Start worker","_meta":{"antigravity":{"swarm":{"tool":"swarm","action":"add"}}}}}}`,
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"swarm-add","status":"cancelled","rawOutput":"Worker launch cancelled"}}}`,
			`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`,
		}
	})
	r, ctx := openAgyQuestionTest(t, tr)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	var started, completed bool
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolStartedEvent:
			started = e.ToolUseID == "swarm-add" && e.ToolKind == runtime.ToolAgent
		case runtime.ToolCompletedEvent:
			completed = e.ToolUseID == "swarm-add" && e.IsError && e.Output == "Worker launch cancelled"
		}
	}
	if !started || !completed {
		t.Fatalf("swarm add lifecycle: worker started=%v, cancellation with output=%v", started, completed)
	}
}
