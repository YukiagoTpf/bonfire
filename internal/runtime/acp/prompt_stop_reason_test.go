package acp

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestACPPromptUnfinishedStopReasonsFailTurn(t *testing.T) {
	for _, reason := range []string{"refusal", "max_tokens", "max_turn_requests"} {
		t.Run(reason, func(t *testing.T) {
			tr := basicTurnTransport(agyInitResp, agyNewResp, func(id string) []string {
				return []string{`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"` + reason + `"}}`}
			})
			r, ctx := openAgyQuestionTest(t, tr)
			evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.TurnEndedEvent)
				return ok
			})
			ended := evs[len(evs)-1].(runtime.TurnEndedEvent)
			if ended.Status != runtime.TurnFailed || ended.Error == nil || ended.Error.Message == "" {
				t.Fatalf("stop reason %s produced %+v, want a failed turn with a message", reason, ended)
			}
		})
	}
}
