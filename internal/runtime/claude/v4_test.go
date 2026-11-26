package claude

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Contract v4: after_turn queueing belongs to RuntimeEnv; the adapter steers or refuses.

// A slash command cannot be read at a tool boundary; sent as a steer it would become a
// later turn in disguise. It is refused unwritten, with nothing recorded.
func TestSteerSlashCommandRefused(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	seq := tr.PushStdoutLine(`{"type":"keep_alive"}`)
	until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq })
	before := r.State()
	tr.ResetWrites()
	res, err := r.Send(ctx, runtime.TurnInput{Text: " /compact", When: runtime.WhenSteer, ClientMsgID: "c9"})
	if !errors.Is(err, runtime.ErrTurnBusy) || res != nil {
		t.Errorf("slash steer: %+v %v, want ErrTurnBusy", res, err)
	}
	if n := len(tr.Writes()); n != 0 {
		t.Errorf("slash steer wrote %d lines", n)
	}
	if s := adapterState(t, r.State()); len(s.Sent) != 1 || string(r.State().AdapterState) != string(before.AdapterState) {
		t.Errorf("slash steer changed the state: sent %v", s.Sent)
	}
}

// A steer with an attachment while a turn runs: written once with the image, checkpointed
// after the write, echoed with its ClientMsgID and attachment. Not read before the turn
// ends, it is still pending at the interrupt (still_queued) and the CLI then runs it as a
// turn of its own.
func TestSteerWithAttachmentThenOwnTurn(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(map[string]func(map[string]any) []string{})
	_, host, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	host.SeedBlob(r.Ref().SessionID(), "blob1", "image/png", []byte("\x89PNG fake"))
	pushTurn(t, ctx, r, tr, "go")
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	att := []runtime.Attachment{{BlobID: "blob1", Name: "red.png", Mime: "image/png"}}
	tr.ResetWrites()
	res, err := r.Send(ctx, runtime.TurnInput{Text: "看这张", When: runtime.WhenSteer, ClientMsgID: "c2", Attachments: att})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer: %+v %v", res, err)
	}
	ws := tr.WriteLines()
	if len(ws) != 1 || !strings.Contains(ws[0], `"type":"image"`) || strings.Contains(ws[0], "priority") {
		t.Errorf("steer write %q", ws)
	}
	if m := adapterState(t, r.State()).Sent[res.MessageID]; m == nil || m.When != runtime.WhenSteer || m.ClientMsgID != "c2" {
		t.Errorf("checkpoint after the steer's write: %+v", m)
	}
	tr.PushStdoutLine(lifecycle(res.MessageID, "queued"))
	q := find[runtime.QueueEvent](until[runtime.QueueEvent](t, ctx, r, nil))[0]
	if q.MessageID != res.MessageID || q.When != runtime.WhenSteer || q.State != runtime.QueueQueued || q.ClientMsgID != "c2" || len(q.Attachments) != 1 {
		t.Errorf("queue event %+v", q)
	}

	// The CLI answers the interrupt, listing the unread steer, and ends the turn.
	sc.Transport.SetOnWrite(responder(map[string]func(map[string]any) []string{
		"interrupt": func(m map[string]any) []string {
			return append(success(`{"still_queued":["`+res.MessageID+`"]}`)(m),
				`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_streaming","session_id":"`+fixtureSession+`"}`)
		},
	}))
	ir, err := r.Interrupt(ctx)
	if err != nil || ir.Unconfirmed || !slices.Contains(ir.StillQueued, res.MessageID) {
		t.Errorf("interrupt %+v %v, want the steer still queued", ir, err)
	}
	if end := find[runtime.TurnEndedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil)); end[0].Status != runtime.TurnInterrupted {
		t.Errorf("interrupted turn ended %s", end[0].Status)
	}

	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	st := find[runtime.TurnStartedEvent](evs)
	if len(st) != 1 || st[0].TurnID != res.MessageID || st[0].NativeAnchor != res.MessageID || st[0].Trigger != runtime.TriggerUser ||
		!st[0].AgentInitiated || st[0].ClientMsgID != "c2" || st[0].Prompt != "看这张" || len(st[0].Attachments) != 1 {
		t.Errorf("the steer's own turn: %+v", st)
	}
	if qs := find[runtime.QueueEvent](evs); len(qs) != 1 || qs[0].State != runtime.QueueStarted {
		t.Errorf("queue events for the steer's turn: %+v", qs)
	}
}

// questionCard opens an AskUserQuestion card; dismissable sets whether the CLI said it
// takes an unanswered mark.
func questionCard(t *testing.T, ctx context.Context, dismissable bool) (runtime.Runner, *runtimetest.ReplayTransport, runtime.InteractionOpenedEvent) {
	t.Helper()
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "ask me"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	caps := `["msg_lifecycle_v1"]`
	if dismissable {
		caps = `["msg_lifecycle_v1","ask_user_question_unanswered_v1"]`
	}
	tr.PushStdoutLine(`{"type":"system","subtype":"init","session_id":"` + fixtureSession + `","capabilities":` + caps + `}`)
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_q","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_q","name":"AskUserQuestion","input":{"questions":[{"question":"Which color?","header":"Color","options":[{"label":"Red"},{"label":"Blue"}],"multiSelect":false}]}}]}}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-q","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which color?","header":"Color","options":[{"label":"Red"},{"label":"Blue"}],"multiSelect":false}]},"tool_use_id":"toolu_q"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if op.Kind != runtime.InteractionQuestion {
		t.Fatalf("card kind %s", op.Kind)
	}
	tr.ResetWrites()
	return r, tr, op
}

// Resolution.Cancel closes a question the way the CLI records a dismissed card: allowed,
// each question marked unanswered "dismissed", with text the model reads.
func TestQuestionCancel(t *testing.T) {
	ctx := ctx5(t)
	r, tr, op := questionCard(t, ctx, true)
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true}); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	ws := tr.WriteLines()
	if len(ws) != 1 {
		t.Fatalf("writes %q", ws)
	}
	var m struct {
		Response struct {
			Subtype   string `json:"subtype"`
			RequestID string `json:"request_id"`
			Response  struct {
				Behavior     string `json:"behavior"`
				ToolUseID    string `json:"toolUseID"`
				UpdatedInput struct {
					Questions   []any                        `json:"questions"`
					Answers     map[string]string            `json:"answers"`
					Annotations map[string]map[string]string `json:"annotations"`
				} `json:"updatedInput"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal([]byte(ws[0]), &m); err != nil {
		t.Fatal(err)
	}
	body := m.Response.Response
	if m.Response.RequestID != "cr-q" || body.Behavior != "allow" || body.ToolUseID != "toolu_q" || len(body.UpdatedInput.Questions) != 1 ||
		body.UpdatedInput.Answers["Which color?"] != dismissedAnswer || body.UpdatedInput.Annotations["Which color?"]["unanswered"] != "dismissed" {
		t.Errorf("Cancel wrote %s", ws[0])
	}
}

// Empty Answers keep their old meaning (refuse to answer); they are never a Cancel.
func TestQuestionEmptyAnswersStillDecline(t *testing.T) {
	ctx := ctx5(t)
	r, tr, op := questionCard(t, ctx, true)
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionQuestion}); err != nil {
		t.Fatal(err)
	}
	if ws := tr.WriteLines(); len(ws) != 1 || !strings.Contains(ws[0], `"behavior":"deny"`) || !strings.Contains(ws[0], "declined to answer") || strings.Contains(ws[0], "unanswered") {
		t.Errorf("empty answers wrote %q", ws)
	}
}

// A CLI that does not take the unanswered mark has no way to close a question: Cancel is
// unsupported, nothing is written and the card stays open.
func TestQuestionCancelUnsupported(t *testing.T) {
	ctx := ctx5(t)
	r, tr, op := questionCard(t, ctx, false)
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("Cancel without the capability: %v", err)
	}
	if n := len(tr.Writes()); n != 0 {
		t.Errorf("wrote %d lines", n)
	}
	if s := adapterState(t, r.State()); s.Pending[op.ID] == nil {
		t.Error("card closed by an unsupported Cancel")
	}
}

// Permission and plan cards carry their own refusal; Cancel on them is invalid.
func TestCancelOnPermissionInvalid(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	pushTurn(t, ctx, r, tr, "go")
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-p","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_p"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	tr.ResetWrites()
	err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Cancel: true, Permission: &runtime.PermissionDecision{OptionID: optAllow}})
	if !errors.Is(err, runtime.ErrInvalidOption) || len(tr.Writes()) != 0 {
		t.Errorf("Cancel on a permission card: %v, %d writes", err, len(tr.Writes()))
	}
}

// Production ids are random: two processes never mint the same message uuid (the user
// turn's TurnID), unlike the test sequence.
func TestProductionTurnIDsRandom(t *testing.T) {
	a, b := New(), New()
	ids := map[string]bool{}
	for i := 0; i < 64; i++ {
		for _, ad := range []*Adapter{a, b} {
			id := ad.newID()
			if ids[id] || len(id) != 36 {
				t.Fatalf("id %q repeated or malformed", id)
			}
			ids[id] = true
		}
	}
}
