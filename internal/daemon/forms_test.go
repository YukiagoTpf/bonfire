package daemon

import (
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Claude's AskUserQuestion in a session without hooks: one card for the
// whole call, from the transcript, answered a question at a time
// (docs/protocol.md §7.4, docs/ui-polish.md F17). The screens and calls
// were recorded from Claude Code 2.1.308 (internal/agent/claude/testdata).

type formRig struct {
	*actionRig
	up  *fakeUplink
	dlg *ScreenDialogs

	mu     sync.Mutex
	cur    string            // the screen showing
	script map[string]string // "screen key" → next screen
}

// newFormRig starts a session whose transcript has the recorded call on
// line call of asks.jsonl, with screen showing.
func newFormRig(t *testing.T, call int, screen string) *formRig {
	t.Helper()
	r := &formRig{actionRig: newActionRig(t), up: &fakeUplink{}}
	r.dlg = NewScreenDialogs(r.env, r.ix, r.act, nil)
	r.dlg.SetUplink(r.ctx, r.up)
	if call >= 0 {
		r.appendTranscript(t, "asks", call)
	}
	r.show(t, screen)
	r.host.onKeys = func(_ string, keys []string) {
		for _, k := range keys {
			r.step(t, k)
		}
	}
	r.host.onInput = func(_, text string) { r.step(t, "type:"+text) }
	r.host.setStatus("w1:p1", herdr.StatusBlocked)
	r.env.Kick()
	waitFor(t, "blocked", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusBlocked })
	return r
}

func (r *formRig) appendTranscript(t *testing.T, fixture string, line int) {
	t.Helper()
	b, err := os.ReadFile("../agent/claude/testdata/" + fixture + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	_, _, ident, _ := r.env.lookup("claude:s1")
	f, err := os.OpenFile(ident.Transcript, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Split(string(b), "\n")[line] + "\n"); err != nil {
		t.Fatal(err)
	}
}

func (r *formRig) show(t *testing.T, name string) {
	r.mu.Lock()
	r.cur = name
	r.mu.Unlock()
	r.host.setScreen("w1:p1", screenOf(t, name))
}

func (r *formRig) step(t *testing.T, what string) {
	r.mu.Lock()
	next, ok := r.script[r.cur+" "+what]
	cur := r.cur
	r.mu.Unlock()
	if !ok {
		t.Errorf("%q pressed on %s", what, cur)
		return
	}
	r.show(t, next)
}

func (r *formRig) events() (opened, closed []string) {
	for _, ev := range r.up.snapshot() {
		if o := ev.GetInteractionOpened(); o != nil {
			opened = append(opened, o.Interaction.Id)
		}
		if c := ev.GetInteractionClosed(); c != nil {
			closed = append(closed, c.InteractionId)
		}
	}
	return opened, closed
}

func TestQuestionFormOneCard(t *testing.T) {
	r := newFormRig(t, 0, "form_three_q1")
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	qs := ix.GetQuestion().GetQuestions()
	if ix == nil || ix.Via != pb.InteractionVia_INTERACTION_VIA_SCREEN || !strings.HasPrefix(ix.Id, "ix_q") || len(qs) != 3 {
		t.Fatalf("card %v", ix)
	}
	if qs[0].GetHeader() != "骨架" || !strings.Contains(qs[0].GetOptions()[0].GetPreview(), "[会话]") || qs[2].GetOptions()[0].GetDescription() == "" {
		t.Fatalf("questions %v", qs)
	}
	if ix.Title != "首页的骨架选哪种？" {
		t.Fatalf("title %q", ix.Title)
	}
	// Answered on the computer a question at a time, the form stays the
	// same card; herdr may say the session works meanwhile.
	r.show(t, "form_three_q2")
	r.dlg.scan(r.ctx)
	r.host.setStatus("w1:p1", herdr.StatusWorking)
	r.env.Kick()
	waitFor(t, "working", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusWorking })
	r.show(t, "form_three_review")
	r.dlg.scan(r.ctx)
	if opened, closed := r.events(); len(opened) != 1 || len(closed) != 0 {
		t.Fatalf("opened %v, closed %v: want one card, still open", opened, closed)
	}
	// Submitted (or cancelled) on the computer: the card goes.
	r.show(t, "idle_done")
	r.dlg.scan(r.ctx)
	if closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("the form went away, its card did not")
	}
}

func TestQuestionFormAnswered(t *testing.T) {
	r := newFormRig(t, 0, "form_three_q1")
	r.script = map[string]string{
		"form_three_q1 down":                "form_three_q1_down",
		"form_three_q1_down enter":          "form_three_q2",
		"form_three_q2 down":                "form_three_q2_down",
		"form_three_q2_down enter":          "form_three_q3",
		"form_three_q3 down":                "form_three_q3_d1",
		"form_three_q3_d1 down":             "form_three_q3_d2",
		"form_three_q3_d2 down":             "form_three_q3_other",
		"form_three_q3_other type:只在出错时露出来": "form_three_q3_typed",
		"form_three_q3_typed enter":         "form_three_review",
		"form_three_review enter":           "idle_done",
	}
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	handled, err := r.dlg.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
		{Question: "首页的骨架选哪种？", Selected: []string{"一页，按项目分"}},
		{Question: "项目按什么认？", Selected: []string{"按目录名"}},
		{Question: "hub 露多少？", Text: "只在出错时露出来"},
	}}}})
	if !handled || err != nil {
		t.Fatalf("resolve: %v, %v", handled, err)
	}
	var sent []string
	for _, l := range r.host.sentLog() {
		sent = append(sent, strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(l, "keys w1:p1 "), "input w1:p1 "), " "))
	}
	want := []string{"down", "enter", "down", "enter", "down", "down", "down", "只在出错时露出来", "enter", "enter"}
	if !slices.Equal(sent, want) {
		t.Fatalf("sent %q\nwant %q", sent, want)
	}
	if closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED {
		t.Fatal("card not closed as resolved")
	}
	r.dlg.scan(r.ctx)
	if opened, _ := r.events(); len(opened) != 1 {
		t.Fatalf("opened again: %v", opened)
	}
}

func TestQuestionFormMultipleChoice(t *testing.T) {
	r := newFormRig(t, 2, "form_multi")
	r.script = map[string]string{
		"form_multi enter":        "form_multi_c1",
		"form_multi_c1 down":      "form_multi_c1_d1",
		"form_multi_c1_d1 down":   "form_multi_c1_d2",
		"form_multi_c1_d2 enter":  "form_multi_c13",
		"form_multi_c13 down":     "form_multi_c13_d3",
		"form_multi_c13_d3 down":  "form_multi_c13_d4",
		"form_multi_c13_d4 down":  "form_multi_submit",
		"form_multi_submit enter": "form_multi_review",
		"form_multi_review enter": "idle_done",
	}
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	if q := ix.GetQuestion().GetQuestions(); len(q) != 1 || !q[0].GetMultiSelect() {
		t.Fatalf("card %v", ix)
	}
	if _, err := r.dlg.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
		{Question: "先接哪些外部信息？", Selected: []string{"CI 状态", "服务器监控"}},
	}}}}); err != nil {
		t.Fatal(err)
	}
	if n := countPrefix(r.host.sentLog(), "keys"); n != 9 {
		t.Fatalf("pressed %v", r.host.sentLog())
	}
}

func TestQuestionFormPreviewNote(t *testing.T) {
	r := newFormRig(t, 4, "form_single")
	r.script = map[string]string{
		"form_single down":   "form_single_down",
		"form_single_down n": "form_single_notes",
		"form_single_notes type:放在底部要能收起": "form_single_noted",
		"form_single_noted enter":         "idle_done",
	}
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	if _, err := r.dlg.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
		{Question: "插件的信息放哪？", Selected: []string{"页面底部一栏"}, Text: "放在底部要能收起"},
	}}}}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog(); !slices.Equal(got, []string{"keys w1:p1 down", "keys w1:p1 n", "input w1:p1 放在底部要能收起 ", "keys w1:p1 enter"}) {
		t.Fatalf("sent %q", got)
	}
}

func TestQuestionFormPreviewLabelMismatch(t *testing.T) {
	r := newFormRig(t, 4, "form_single")
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	if ix.GetQuestion() == nil {
		t.Fatalf("no question card: %v", ix)
	}
	r.host.onKeys = func(_ string, keys []string) {
		if slices.Equal(keys, []string{"down"}) {
			s := strings.ReplaceAll(screenOf(t, "form_single_down"), "页面底部一栏", "标签已变更")
			r.host.setScreen("w1:p1", s)
		}
	}
	res := &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
		{Question: "插件的信息放哪？", Selected: []string{"页面底部一栏"}},
	}}}}
	for range 2 {
		handled, err := r.dlg.Resolve(r.ctx, ix.Id, res)
		if !handled || refusalOf(err) != pb.Refusal_REFUSAL_NOT_CONFIRMED || !strings.Contains(err.Error(), "标签已变更") || !r.dlg.Pending(ix.Id) {
			t.Fatalf("mismatched label: handled %v, err %v, pending %v, sent %v", handled, err, r.dlg.Pending(ix.Id), r.host.sentLog())
		}
		if got := r.host.sentLog(); !slices.Equal(got, []string{"keys w1:p1 down"}) {
			t.Fatalf("sent %v", got)
		}
	}
}

// Anything unexpected: nothing more is pressed, never Esc, and the card
// stays for another try.
func TestQuestionFormRefuses(t *testing.T) {
	r := newFormRig(t, 0, "form_three_q1")
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	answers := &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{
		{Question: "首页的骨架选哪种？", Selected: []string{"三个标签页"}},
		{Question: "项目按什么认？", Selected: []string{"按目录名"}},
		{Question: "hub 露多少？", Selected: []string{"完全隐藏"}},
	}}}}
	// Another form came up meanwhile.
	r.show(t, "form_multi")
	_, err := r.dlg.Resolve(r.ctx, ix.Id, answers)
	if refusalOf(err) != pb.Refusal_REFUSAL_NOT_CONFIRMED || len(r.host.sentLog()) != 0 {
		t.Fatalf("another form: %v, sent %v", err, r.host.sentLog())
	}
	// Someone types into the form on the computer.
	r.show(t, "form_three_q3_typed")
	if _, err := r.dlg.Resolve(r.ctx, ix.Id, answers); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT || len(r.host.sentLog()) != 0 {
		t.Fatalf("typing: %v, sent %v", err, r.host.sentLog())
	}
	// An option the question does not have.
	r.show(t, "form_three_q1")
	bad := &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{{Question: "首页的骨架选哪种？", Selected: []string{"别的"}}}}}}
	if _, err := r.dlg.Resolve(r.ctx, ix.Id, bad); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("no such option: %v", err)
	}
	if _, closed := r.events(); len(closed) != 0 {
		t.Fatalf("closed %v: the card stays", closed)
	}
	// Handed back: it stays in the terminal, and does not come back.
	if _, err := r.dlg.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}}); err != nil {
		t.Fatal(err)
	}
	r.dlg.scan(r.ctx)
	if opened, _ := r.events(); len(opened) != 1 {
		t.Fatalf("opened %v after the hand-back", opened)
	}
	if countPrefix(r.host.sentLog(), "keys") != 0 {
		t.Fatalf("sent %v", r.host.sentLog())
	}
}

func setFormCallWait(t *testing.T, wait time.Duration) {
	t.Helper()
	old := formCallWait
	formCallWait = wait
	t.Cleanup(func() { formCallWait = old })
}

// No call in the transcript: after a moment the card read off the screen,
// the question showing, clean.
func TestQuestionFormWithoutCall(t *testing.T) {
	setFormCallWait(t, 50*time.Millisecond)
	r := newFormRig(t, -1, "form_preview_tall")
	r.dlg.scan(r.ctx)
	if opened, _ := r.events(); len(opened) != 0 {
		t.Fatalf("a card before the transcript had its moment: %v", opened)
	}
	scans := time.NewTicker(5 * time.Millisecond)
	defer scans.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for openedIx(r.up) == nil {
		select {
		case <-scans.C:
			r.dlg.scan(r.ctx)
		case <-deadline.C:
			opened, closed := r.events()
			t.Fatalf("screen fallback timed out: opened %v, closed %v", opened, closed)
		}
	}
	ix := openedIx(r.up)
	q := ix.GetQuestion().GetQuestions()
	if ix == nil || !strings.HasPrefix(ix.Id, "ix_s") || len(q) != 1 || q[0].GetHeader() != "骨架" || len(q[0].GetOptions()) != 3 {
		t.Fatalf("card %v", ix)
	}
	// The call shows up: its card takes over.
	r.appendTranscript(t, "asks", 0)
	r.show(t, "form_three_q1")
	r.dlg.scan(r.ctx)
	if opened, closed := r.events(); len(opened) != 2 || !strings.HasPrefix(opened[1], "ix_q") || !slices.Equal(closed, []string{ix.Id}) {
		t.Fatalf("opened %v, closed %v", opened, closed)
	}
}

// herdr says "working" a moment after the form comes up: the call waiting
// in the transcript is enough to look, and the card is there at once.
func TestQuestionFormWhileHerdrSaysWorking(t *testing.T) {
	r := newFormRig(t, 0, "form_three_q1")
	r.host.setStatus("w1:p1", herdr.StatusWorking)
	r.env.Kick()
	waitFor(t, "working", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusWorking })
	r.dlg.scan(r.ctx)
	if ix := openedIx(r.up); ix == nil || !strings.HasPrefix(ix.Id, "ix_q") {
		t.Fatalf("card %v", ix)
	}
	// Answered on the computer: the result is in, the form gone.
	r.appendTranscript(t, "asks", 1)
	r.show(t, "working")
	r.dlg.scan(r.ctx)
	if _, closed := r.events(); len(closed) != 1 {
		t.Fatalf("closed %v", closed)
	}
}

// herdr has also said "done" with the form up (2026-11-03, a session whose
// last turn had ended): the call in the transcript still brings the card.
func TestQuestionFormWhileHerdrSaysDone(t *testing.T) {
	r := newFormRig(t, 0, "form_three_q1")
	r.host.setStatus("w1:p1", herdr.StatusDone)
	r.env.Kick()
	waitFor(t, "done", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusDone })
	r.dlg.scan(r.ctx)
	if ix := openedIx(r.up); ix == nil || !strings.HasPrefix(ix.Id, "ix_q") {
		t.Fatalf("card %v", ix)
	}
}

func TestQuestionFormPanelRejection(t *testing.T) {
	setFormCallWait(t, 0) // even an immediate screen fallback must not reopen the finished form
	r := newFormRig(t, -1, "askcard_panel_q1")
	r.appendTranscript(t, "askcard_rejection", 0)
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	qs := ix.GetQuestion().GetQuestions()
	if len(qs) != 2 || qs[0].Header != "发布放哪" || qs[1].Header != "hub 自更新" ||
		len(qs[0].Options) != 3 || len(qs[1].Options) != 2 || !strings.HasSuffix(qs[0].Options[0].Description, "签名照旧验。") {
		t.Fatalf("whole call missing: %v", ix)
	}
	r.show(t, "askcard_panel_q2")
	r.dlg.scan(r.ctx)
	r.appendTranscript(t, "askcard_rejection", 1)
	// The transcript gets the rejection before the terminal redraws.
	r.dlg.scan(r.ctx)
	if r.dlg.Pending(ix.Id) || closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("rejected call stayed pending on the last form screen")
	}
	for _, name := range []string{"askcard_panel_q2", "askcard_panel_review", "askcard_panel_rejected", "askcard_panel_stream", "askcard_panel_idle"} {
		r.show(t, name)
		r.dlg.scan(r.ctx)
	}
	if opened, closed := r.events(); !slices.Equal(opened, []string{ix.Id}) || !slices.Equal(closed, opened) {
		t.Fatalf("opened %v, closed %v", opened, closed)
	}
}

func TestQuestionFormUnreadableWhileWaiting(t *testing.T) {
	for _, next := range []string{"unreadable", "dialog_trust"} {
		t.Run(next, func(t *testing.T) {
			setFormCallWait(t, time.Hour)
			r := newFormRig(t, -1, "askcard_panel_idle")
			r.appendTranscript(t, "askcard_rejection", 0)
			r.dlg.scan(r.ctx)
			if opened, _ := r.events(); len(opened) != 0 {
				t.Fatalf("call at an idle prompt opened %v", opened)
			}
			if next == "unreadable" {
				r.host.setScreen("w1:p1", "redrawing a form")
			} else {
				r.show(t, next)
			}
			r.dlg.scan(r.ctx)
			if opened, _ := r.events(); len(opened) != 0 {
				t.Fatalf("call opened before the hook wait elapsed: %v", opened)
			}
			formCallWait = 50 * time.Millisecond
			waitFor(t, "transcript fallback", func() bool {
				r.dlg.scan(r.ctx)
				return openedIx(r.up) != nil
			})
			ix := openedIx(r.up)
			if len(ix.GetQuestion().GetQuestions()) != 2 {
				t.Fatalf("unreadable screen lost the call: %v", ix)
			}
			r.appendTranscript(t, "askcard_rejection", 2) // later assistant message, without a result
			r.dlg.scan(r.ctx)
			if closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
				t.Fatal("later assistant message did not close the call")
			}
		})
	}
}

func TestScreenDialogClosesAtPromptWhileBlocked(t *testing.T) {
	r := newFormRig(t, -1, "dialog_trust")
	r.dlg.scan(r.ctx)
	ix := openedIx(r.up)
	if ix == nil {
		t.Fatal("trust dialog missing")
	}
	r.show(t, "askcard_panel_idle")
	r.dlg.scan(r.ctx)
	if r.dlg.Pending(ix.Id) || closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("prompt returned but dialog stayed pending")
	}
}
