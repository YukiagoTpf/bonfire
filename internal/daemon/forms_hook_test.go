package daemon

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

func (r *formRig) startFormHook(t *testing.T, ctx context.Context) (*pb.Interaction, chan hookResult) {
	t.Helper()
	input, err := os.ReadFile("../agent/claude/testdata/askcard_cleanup_hook.json")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan hookResult, 1)
	t.Cleanup(func() {
		cancel()
		waitHook(t, done)
	})
	r.ix.SetUplink(ctx, r.up)
	go func() {
		defer close(done)
		res := r.ix.HandleHook(ctx, &HookRequest{Kind: "hook", Agent: "claude", Event: "PreToolUse", Launch: rigLaunch, Attempt: "a1", Input: input})
		done <- hookResult{res.ExitCode, string(res.Output)}
	}()
	var ix *pb.Interaction
	waitFor(t, "question hook opened", func() bool {
		for _, ev := range r.up.snapshot() {
			if card := ev.GetInteractionOpened().GetInteraction(); card.GetVia() == pb.InteractionVia_INTERACTION_VIA_HOOK {
				ix = card
				return true
			}
		}
		return false
	})
	return ix, done
}

func TestQuestionFormWaitsForHook(t *testing.T) {
	r := newFormRig(t, -1, "askcard_hook_wait")
	r.appendTranscript(t, "askcard_cleanup", 0)
	r.dlg.scan(r.ctx) // The transcript is visible before the hook process connects.
	if opened, _ := r.events(); len(opened) != 0 {
		t.Fatalf("spinner opened a card before hook registration: %v", opened)
	}
	hook, _ := r.startFormHook(t, r.ctx)
	qs := hook.GetQuestion().GetQuestions()
	if len(qs) != 1 || qs[0].Header != "清理方式" || qs[0].MultiSelect || len(qs[0].Options) != 3 {
		t.Fatalf("hook questions: %v", qs)
	}
	setFormCallWait(t, 0)
	for _, name := range []string{"askcard_hook_wait", "askcard_cleanup", "dialog_trust"} {
		r.show(t, name)
		r.dlg.scan(r.ctx)
	}
	if opened, closed := r.events(); !slices.Equal(opened, []string{hook.Id}) || len(closed) != 0 {
		t.Fatalf("opened %v, closed %v, want only the pending hook", opened, closed)
	}
}

func TestQuestionFormHookTakesOver(t *testing.T) {
	setFormCallWait(t, 0)
	for _, name := range []string{"askcard_hook_wait", "dialog_trust"} {
		t.Run(name, func(t *testing.T) {
			r := newFormRig(t, -1, name)
			if name == "askcard_hook_wait" {
				r.appendTranscript(t, "askcard_cleanup", 0)
			}
			r.dlg.scan(r.ctx)
			screen := openedIx(r.up)
			if screen.GetVia() != pb.InteractionVia_INTERACTION_VIA_SCREEN {
				t.Fatalf("missing screen card: %v", screen)
			}
			hook, _ := r.startFormHook(t, r.ctx)
			// The hub must see the old card expire before it sees the hook.
			events := r.up.snapshot()
			if len(events) != 3 || events[1].GetInteractionClosed().GetInteractionId() != screen.Id ||
				closeReason(r.up, screen.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED {
				opened, closed := r.events()
				t.Fatalf("takeover opened %v, closed %v, screen close reason %v", opened, closed, closeReason(r.up, screen.Id))
			}
			r.dlg.scan(r.ctx)
			if r.dlg.Pending(screen.Id) || !r.ix.Pending(hook.Id) || len(r.up.snapshot()) != 3 {
				t.Fatal("the hook must be the only pending card")
			}
			// A reply to the old card must never reach the terminal.
			q := hook.GetQuestion().GetQuestions()[0]
			res := &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
				{Question: q.Question, Selected: []string{q.Options[0].Label}},
			}}}}
			if handled, err := r.dlg.Resolve(r.ctx, screen.Id, res); handled || err != nil || len(r.host.sentLog()) != 0 {
				t.Fatalf("stale screen reply: handled %v, err %v, terminal writes %v", handled, err, r.host.sentLog())
			}
		})
	}
}

func TestQuestionFormAfterHook(t *testing.T) {
	setFormCallWait(t, 0) // A delayed tool_result can outlast the grace period.
	for _, reason := range []pb.InteractionCloseReason{
		pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED,
		pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK,
		pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HOOK_EXITED,
	} {
		t.Run(reason.String(), func(t *testing.T) {
			r := newFormRig(t, -1, "askcard_hook_wait")
			r.appendTranscript(t, "askcard_cleanup", 0)
			ctx, cancel := context.WithCancel(r.ctx)
			defer cancel()
			hook, done := r.startFormHook(t, ctx)
			// The hook may finish between two scans.
			var res *pb.Resolution
			switch reason {
			case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED:
				q := hook.GetQuestion().GetQuestions()[0]
				res = &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{{Question: q.Question, Selected: []string{q.Options[0].Label}}}}}}
			case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK:
				res = &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}}
			case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HOOK_EXITED:
				cancel()
			}
			if res != nil {
				if err := r.ix.Resolve(r.ctx, hook.Id, res); err != nil {
					t.Fatal(err)
				}
			}
			got := waitHook(t, done)
			if closeReason(r.up, hook.Id) != reason {
				t.Fatalf("hook ended with %v, output %q", closeReason(r.up, hook.Id), got.out)
			}
			if res.GetAnswers() != nil {
				var out struct {
					HookSpecificOutput struct {
						UpdatedInput struct{ Answers map[string]string }
					}
				}
				answer := res.GetAnswers().GetAnswers()[0]
				if err := json.Unmarshal([]byte(got.out), &out); err != nil || out.HookSpecificOutput.UpdatedInput.Answers[answer.Question] != answer.Selected[0] {
					t.Fatalf("hook did not return the selected answer: %q", got.out)
				}
			}
			r.dlg.scan(r.ctx)
			r.show(t, "askcard_cleanup")
			r.dlg.scan(r.ctx)
			r.show(t, "idle_done")
			r.dlg.scan(r.ctx) // The hook has finished, but the call still has no result.
			r.appendTranscript(t, "askcard_cleanup", 1)
			r.show(t, "askcard_cleanup")
			r.dlg.scan(r.ctx) // Last form frame, now with its tool_result.
			r.show(t, "idle_done")
			r.dlg.scan(r.ctx)
			if opened, closed := r.events(); !slices.Equal(opened, []string{hook.Id}) || !slices.Equal(closed, opened) {
				t.Fatalf("finished hook acquired a screen card: opened %v, closed %v", opened, closed)
			}
			r.appendTranscript(t, "asks", 4)
			r.show(t, "form_single")
			r.dlg.scan(r.ctx)
			if opened, _ := r.events(); len(opened) != 2 || !r.dlg.Pending(opened[1]) {
				t.Fatalf("the next call lost its screen card: %v", opened)
			}
		})
	}
}

func TestQuestionFormAfterHookExpiry(t *testing.T) {
	setFormCallWait(t, 0)
	r := newFormRig(t, -1, "askcard_hook_wait")
	r.appendTranscript(t, "askcard_cleanup", 0)
	r.ix.wait = 50 * time.Millisecond
	hook, done := r.startFormHook(t, r.ctx)
	waitHook(t, done)
	if closeReason(r.up, hook.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED {
		t.Fatal("hook did not time out")
	}
	for _, name := range []string{"askcard_hook_wait", "form_single"} {
		r.show(t, name)
		r.dlg.scan(r.ctx)
		if opened, _ := r.events(); len(opened) != 1 {
			t.Fatalf("%s opened a card after hook timeout: %v", name, opened)
		}
	}
	for _, name := range []string{"askcard_cleanup", "askcard_hook_wait", "askcard_cleanup"} {
		r.show(t, name)
		r.dlg.scan(r.ctx)
	}
	id := formCardID("claude:s1", "toolu_cleanup")
	if opened, closed := r.events(); !slices.Equal(opened, []string{hook.Id, id}) || !slices.Equal(closed, []string{hook.Id}) || !r.dlg.Pending(id) {
		t.Fatalf("matching form: opened %v, closed %v", opened, closed)
	}
}

type pausedFormScreen struct {
	agent.Adapter
	reading chan struct{}
	resume  <-chan struct{}
}

func (a *pausedFormScreen) ParseScreen(ansi string) *screen.State {
	close(a.reading)
	<-a.resume
	return a.Adapter.ParseScreen(ansi)
}

func TestQuestionFormHookDuringScreenRead(t *testing.T) {
	r := newFormRig(t, -1, "askcard_cleanup")
	r.appendTranscript(t, "askcard_cleanup", 0)
	c := r.env.dialogCandidates()[0]
	reading, resume := context.WithCancel(r.ctx)
	screen := &pausedFormScreen{Adapter: c.adapter, reading: make(chan struct{}), resume: reading.Done()}
	c.adapter = screen
	scanned := make(chan struct{})
	t.Cleanup(func() {
		resume()
		<-scanned
	})
	go func() {
		defer close(scanned)
		r.dlg.scanSession(r.ctx, c)
	}()
	select {
	case <-screen.reading:
	case <-scanned:
		t.Fatal("scan finished before reading the form")
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	hook, done := r.startFormHook(t, ctx)
	cancel()
	waitHook(t, done)
	resume()
	<-scanned
	if opened, closed := r.events(); !slices.Equal(opened, []string{hook.Id}) || !slices.Equal(closed, opened) {
		t.Fatalf("stale screen read: opened %v, closed %v", opened, closed)
	}
}
