package claude

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// TestPlanModeUsesOpusUntilApproved records Claude Code 2.1.325's own behaviour:
// a session started with --model haiku --permission-mode plan still has the
// planning turn's assistant messages tagged claude-opus-5-5. SessionMeta follows
// those messages, then returns to haiku after ExitPlanMode is approved.
func TestPlanModeUsesOpusUntilApproved(t *testing.T) {
	ctx := ctx5(t)
	req := defaultReq()
	req.Options.Model = "haiku"
	req.Options.PermissionMode = "plan"
	tr := runtimetest.NewReplayTransport(without(load(t, "plan_approve.jsonl"), isUserWrite)...)
	_, _, r := openOn(t, tr, req)

	evs := until[runtime.InteractionOpenedEvent](t, ctx, r, func(e runtime.InteractionOpenedEvent) bool {
		return e.Kind == runtime.InteractionPlan
	})
	models := metaModels(evs)
	if len(models) == 0 || models[len(models)-1] != "claude-opus-5-5" {
		t.Fatalf("model while the plan card is open = %v, want last claude-opus-5-5 (CLI uses opus for the plan turn)", models)
	}

	opened := find[runtime.InteractionOpenedEvent](evs)
	if err := r.Respond(ctx, opened[0].ID, runtime.Resolution{
		Kind: runtime.InteractionPlan,
		Plan: &runtime.PlanDecision{Action: runtime.PlanApprove, Mode: "acceptEdits"},
	}); err != nil {
		t.Fatal(err)
	}
	after := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	done := metaModels(after)
	if len(done) == 0 || done[len(done)-1] != "claude-haiku-5-5" {
		t.Fatalf("model after the plan was approved = %v, want last claude-haiku-5-5", done)
	}
}

func metaModels(evs []runtime.Event) []string {
	var out []string
	for _, m := range find[runtime.SessionMetaEvent](evs) {
		if m.Model != "" {
			out = append(out, m.Model)
		}
	}
	return out
}
