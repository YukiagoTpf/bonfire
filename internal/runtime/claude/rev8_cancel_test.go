package claude

import (
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Review round 8: Resolution.Cancel with an answer is
// ErrInvalidOption (Resolution.CheckCancel), and a card closed by a native cancel
// closes with IxCancelled. The suite now also calls Respond; this pins the
// Claude side directly.
func TestR8ClaudeCancelContract(t *testing.T) {
	ctx := ctx5(t)
	r, tr, op := questionCard(t, ctx, true)
	err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true,
		Answers: []runtime.QuestionAnswer{{QuestionID: "q0", Selected: []string{"Red"}}}})
	if !errors.Is(err, runtime.ErrInvalidOption) {
		t.Errorf("Cancel+Answers: err=%v writes=%q, want ErrInvalidOption and nothing written", err, tr.WriteLines())
	}
	r, _, op = questionCard(t, ctx, true)
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true}); err != nil {
		t.Fatal(err)
	}
	cl := find[runtime.InteractionClosedEvent](until[runtime.InteractionClosedEvent](t, ctx, r, nil))
	if len(cl) == 0 || cl[len(cl)-1].Reason != runtime.IxCancelled {
		t.Errorf("cancelled question closed with %+v, want IxCancelled", cl)
	}
}
