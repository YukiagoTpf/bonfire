package acp

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestAgyAskQuestionReplay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers []runtime.QuestionAnswer
		want    string
	}{
		{"picks", []runtime.QuestionAnswer{
			{QuestionID: "q1", Selected: []string{"2"}},
			{QuestionID: "q2", Selected: []string{"1", "3"}},
			{QuestionID: "q3", Selected: []string{"2"}},
		}, `{"action":"accept","content":{"q1":"2","q2":["1","3"],"q3":"2"}}`},
		{"text", []runtime.QuestionAnswer{
			{QuestionID: "q1", Text: "Canary"},
			{QuestionID: "q2", Selected: []string{"1", "3"}, Text: "Integration checks"},
			{QuestionID: "q3", Selected: []string{"2"}},
		}, `{"action":"accept","content":{"q1_other":"Canary","q2":["1","3"],"q2_other":"Integration checks","q3":"2"}}`},
		{"text-only-multi", []runtime.QuestionAnswer{
			{QuestionID: "q2", Text: "Integration checks"},
		}, `{"action":"accept","content":{"q2_other":"Integration checks"}}`},
		{"multi-extra", []runtime.QuestionAnswer{
			{QuestionID: "q2", Selected: []string{"1", "3", `Attached file "spec.txt": "/home/me/project/spec.txt"`}},
		}, `{"action":"accept","content":{"q2":["1","3"],"q2_other":"Attached file \"spec.txt\": \"/home/me/project/spec.txt\""}}`},
		{"cancel", nil, `{"action":"cancel"}`},
		{"order", []runtime.QuestionAnswer{
			{QuestionID: "q1", Selected: []string{"2"}},
			{QuestionID: "q2", Selected: []string{"1", "3"}},
			{QuestionID: "q10", Selected: []string{"1"}},
		}, `{"action":"accept","content":{"q1":"2","q2":["1","3"],"q10":"1"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := tc.name
			if fixture == "text-only-multi" || fixture == "multi-extra" {
				fixture = "text"
			}
			tr := loadFixtureTransport(t, "agy/21-question-"+fixture+".jsonl")
			r, ctx := openAgyQuestionTest(t, tr)
			opened := receiveAgyInteraction(t, ctx, r)
			ids := make([]string, 0, len(opened.Questions))
			for _, q := range opened.Questions {
				ids = append(ids, q.ID)
			}
			wantIDs := []string{"q1", "q2", "q3"}
			wantTitle := "Choose checks"
			wantLastCustom := true
			if tc.name == "order" {
				wantIDs[2] = "q10"
				wantTitle = "Which checks?"
				wantLastCustom = false
			}
			if opened.Kind != runtime.InteractionQuestion || !slices.Equal(ids, wantIDs) {
				t.Fatalf("got %s with question IDs %v, want question card with %v", opened.Kind, ids, wantIDs)
			}
			q := opened.Questions[1]
			if !q.MultiSelect || !q.AllowCustom || q.Question != wantTitle ||
				len(q.Options) != 3 || q.Options[2].Value != "3" || q.Options[2].Label != "Smoke tests" ||
				opened.Questions[2].AllowCustom != wantLastCustom || opened.Questions[0].MultiSelect {
				t.Fatalf("unexpected questions: %+v", opened.Questions)
			}
			if err := r.Respond(ctx, opened.ID, runtime.Resolution{
				Kind: runtime.InteractionQuestion, Answers: tc.answers, Cancel: tc.answers == nil,
			}); err != nil {
				t.Fatal(err)
			}
			assertAgyReply(t, tr, `"request-1"`, tc.want)
		})
	}
}

func TestAgyInteractionPermissionReplay(t *testing.T) {
	for _, tc := range []struct {
		name, pick, want string
	}{
		{"id", "1", `{"outcome":{"outcome":"selected","optionId":"1"}}`},
		{"label", "Needs review", `{"outcome":{"outcome":"selected","optionId":"2"}}`},
		{"cancel", "", `{"outcome":{"outcome":"cancelled"}}`},
		{"stop", "", `{"outcome":{"outcome":"cancelled"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := loadFixtureTransport(t, "agy/22-interaction-question.jsonl")
			r, ctx := openAgyQuestionTest(t, tr)
			opened := receiveAgyInteraction(t, ctx, r)
			if opened.Kind != runtime.InteractionQuestion || len(opened.Questions) != 1 {
				t.Fatalf("got %s, want single question card", opened.Kind)
			}
			q := opened.Questions[0]
			if q.ID != "interaction_example" || q.Question != "How was the check?" || q.MultiSelect ||
				q.AllowCustom || len(q.Options) != 2 || q.Options[1].Value != "2" {
				t.Fatalf("unexpected question: %+v", q)
			}
			if tc.name == "stop" {
				if _, err := r.Interrupt(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				res := runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: tc.pick == ""}
				if !res.Cancel {
					res.Answers = []runtime.QuestionAnswer{{QuestionID: q.ID, Selected: []string{tc.pick}}}
				}
				if err := r.Respond(ctx, opened.ID, res); err != nil {
					t.Fatal(err)
				}
			}
			assertAgyReply(t, tr, `"request-1"`, tc.want)
		})
	}
}

func TestAgyQuestionCancelClosesAsCancelledDuringWrite(t *testing.T) {
	tr := loadFixtureTransport(t, "agy/21-question-cancel.jsonl")
	r, ctx := openAgyQuestionTest(t, tr)
	opened := receiveAgyInteraction(t, ctx, r)
	var closed runtime.InteractionClosedEvent
	tr.SetOnWrite(func(_ []byte, _ *runtimetest.ReplayTransport) {
		events := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
			_, ok := ev.(runtime.InteractionClosedEvent)
			return ok
		})
		closed = events[len(events)-1].(runtime.InteractionClosedEvent)
	})
	if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true}); err != nil {
		t.Fatal(err)
	}
	if closed.ID != opened.ID || closed.Reason != runtime.IxCancelled {
		t.Fatalf("card closed as %q, want %q", closed.Reason, runtime.IxCancelled)
	}
}

func TestAgyAttachWithOldQuestionCapability(t *testing.T) {
	tr := handshakeEntries(agyInitResp, agyNewResp)
	r, ctx := openAgyQuestionTest(t, tr)
	state := r.State()
	var persisted adapterState
	if err := json.Unmarshal(state.AdapterState, &persisted); err != nil {
		t.Fatal(err)
	}
	persisted.EffectiveCaps.Questions = false
	state.AdapterState, _ = json.Marshal(persisted)
	rev6StopRunner(tr, r)
	attachedTransport := tr.ResumeFrom(state.LastSeq)
	attached, err := NewAgyAdapter().Attach(ctx, runtimetest.NewFakeHost(t), attachedTransport, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(attachedTransport, attached) })
	if !attached.Caps().Questions {
		t.Fatal("runner attached with question support disabled")
	}
}

func openAgyQuestionTest(t *testing.T, tr *runtimetest.ReplayTransport) (runtime.Runner, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "agy-question-fixture"}, nil
	}
	r, err := NewAgyAdapter(WithInterruptConfirmTimeout(100*time.Millisecond)).Open(ctx, host, runtime.OpenReq{
		SessionKey: "agy-question", Cwd: "/home/me/project",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rev6StopRunner(tr, r) })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Ask a question", When: runtime.WhenNowIfIdle}); err != nil {
		t.Fatal(err)
	}
	return r, ctx
}

func receiveAgyInteraction(t *testing.T, ctx context.Context, r runtime.Runner) runtime.InteractionOpenedEvent {
	t.Helper()
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})
	return evs[len(evs)-1].(runtime.InteractionOpenedEvent)
}

func assertAgyReply(t *testing.T, tr *runtimetest.ReplayTransport, id, want string) {
	t.Helper()
	for _, line := range tr.WriteLines() {
		var msg rpcMessage
		if json.Unmarshal([]byte(line), &msg) != nil || strings.TrimSpace(string(msg.ID)) != id || msg.Method != "" {
			continue
		}
		var gotValue, wantValue any
		if json.Unmarshal(msg.Result, &gotValue) != nil || json.Unmarshal([]byte(want), &wantValue) != nil ||
			!reflect.DeepEqual(gotValue, wantValue) {
			t.Fatalf("response = %s, want %s", msg.Result, want)
		}
		return
	}
	t.Fatalf("no response for %s", id)
}
