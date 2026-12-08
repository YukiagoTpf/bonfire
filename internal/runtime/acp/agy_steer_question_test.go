package acp

import (
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestAgyDoesNotWriteSteerWhileQuestionOpen(t *testing.T) {
	tr := loadFixtureTransport(t, "agy/21-question-picks.jsonl")
	r, ctx := openAgyQuestionTest(t, tr)
	opened := receiveAgyInteraction(t, ctx, r)
	tr.ResetWrites()
	in := runtime.TurnInput{Text: "Add one more check", When: runtime.WhenSteer}
	if _, err := r.Send(ctx, in); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("steer = %v, want ErrTurnBusy so runtimeenv can queue it", err)
	}
	if len(tr.WriteLines()) != 0 {
		t.Fatalf("steer wrote while question was pending: %v", tr.WriteLines())
	}
	if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true}); err != nil {
		t.Fatal(err)
	}
	assertAgyReply(t, tr, `"request-1"`, `{"action":"cancel"}`)
}
