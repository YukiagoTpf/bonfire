package acp

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestAgyGroupedConfigModelCatalog(t *testing.T) {
	tr := handshakeEntries(agyInitResp, `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"agy-sess-1","configOptions":[{"id":"model","category":"model","type":"select","currentValue":"preview","options":[{"group":"choices","name":"Choices","options":[{"value":"preview","name":"Preview"},{"value":"stable","name":"Stable"}]}]}]}}`)
	r, ctx := openAgyQuestionTest(t, tr)
	models, err := r.Models(ctx)
	if err != nil || len(models) != 2 || models[0].ID != "preview" || !models[0].Current || models[1].Label != "Stable" {
		t.Fatalf("model catalog from setup = %+v, %v", models, err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","category":"model","type":"select","currentValue":"stable","options":[{"value":"stable","name":"Stable"}]}]}}}`)
	runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.SessionMetaEvent)
		return ok && m.Model == "stable"
	})
	models, err = r.Models(ctx)
	if err != nil || len(models) != 1 || models[0].ID != "stable" || !models[0].Current {
		t.Fatalf("model catalog after update = %+v, %v", models, err)
	}
}
