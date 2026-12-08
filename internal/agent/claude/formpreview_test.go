package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func recordedPreviewQuestions(t *testing.T) *pb.Questions {
	t.Helper()
	b, err := os.ReadFile("testdata/askpreview_input.json")
	if err != nil {
		t.Fatal(err)
	}
	return askQuestions(b)
}

func TestPreviewRecordedForms(t *testing.T) {
	q := recordedPreviewQuestions(t).GetQuestions()[0]
	for _, c := range []struct {
		name   string
		cursor int
		notes  formNotes
	}{
		{"wide_c1", 0, formNotes{}},
		{"wide_c2", 1, formNotes{}},
		{"wide_c3", 2, formNotes{}},
		{"wide_notes_open", 0, formNotes{open: true}},
		{"wide_notes_typed", 0, formNotes{open: true, text: "备注 test"}},
		{"panel_c1", 0, formNotes{}},
		{"narrow_c1", 0, formNotes{}},
		{"narrow_c2", 1, formNotes{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := readFormFixture(t, "askpreview_"+c.name)
			if f == nil || !f.preview || f.other || f.cursor != c.cursor || f.notes != c.notes {
				t.Fatalf("form %+v", f)
			}
			if err := checkRecordedQuestion(f, q); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPreviewRecordedMultiSelect(t *testing.T) {
	input, err := os.ReadFile("testdata/askpreview_multi_input.json")
	if err != nil {
		t.Fatal(err)
	}
	q := askQuestions(input).GetQuestions()[0]
	if !q.GetMultiSelect() {
		t.Fatal("recorded input is not multi-select")
	}
	for _, o := range q.GetOptions() {
		if o.GetPreview() != "" || o.GetDescription() == "" {
			t.Errorf("multi-select option %v", o)
		}
	}
	for i, name := range []string{"askpreview_multi_c1", "askpreview_multi_checked"} {
		f := readFormFixture(t, name)
		if f == nil || !f.multi || f.preview || !f.other || f.cursor != 0 || len(f.options) != len(q.GetOptions())+1 {
			t.Fatalf("%s: form %+v", name, f)
		}
		if f.options[0].label != q.GetOptions()[0].GetLabel() || f.options[0].check != []string{"off", "on"}[i] {
			t.Fatalf("%s: first option %+v", name, f.options[0])
		}
	}
}

func checkRecordedQuestion(f *form, q *pb.Question) error {
	if !sameText(f.question, q.GetQuestion()) || len(f.options) != len(q.GetOptions()) {
		return errors.New("the recorded question or option count differs from the input")
	}
	for i, o := range f.options {
		if !sameLabel(o.label, q.GetOptions()[i].GetLabel()) || o.detail != "" {
			return errors.New("not a complete preview label: " + o.label + " / " + o.detail)
		}
	}
	return nil
}

func TestPreviewAnswerRecordedForms(t *testing.T) {
	qs := recordedPreviewQuestions(t)
	q := qs.GetQuestions()[0]
	const first = "askpreview_wide_c1"
	const second = "askpreview_wide_c2"
	const third = "askpreview_wide_c3"
	const empty = "askpreview_wide_notes_open"
	const typed = "askpreview_wide_notes_typed"
	const done = "askpreview_wide_answered"
	const note = "备注 test"
	for _, c := range []struct {
		name string
		pick int
		text string
		keys []string
	}{
		{"first", 0, "", []string{"enter"}},
		{"second", 1, "", []string{"down", "enter"}},
		{"third", 2, "", []string{"down", "down", "enter"}},
		{"note", 0, note, []string{"down", "up", "n", "type:" + note, "enter"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := &formDriver{t: t, cur: first, script: map[string]string{
				first + " enter": done, second + " enter": done, third + " enter": done,
				first + " down": second, second + " down": third, second + " up": first,
				first + " n": empty, empty + " type:" + note: typed, typed + " enter": done,
			}}
			err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{answer(q.Question, c.text, q.Options[c.pick].Label)})
			if err != nil || d.cur != done || !slices.Equal(d.sent, c.keys) {
				t.Fatalf("answer: %v, screen %s, pressed %v", err, d.cur, d.sent)
			}
		})
	}
}

func TestPreviewRecordedTwoQuestions(t *testing.T) {
	const secondQuestion = "就按上面选的改？"
	qs := recordedPreviewQuestions(t)
	q := qs.GetQuestions()[0]
	qs.Questions = append(qs.Questions, &pb.Question{Question: secondQuestion, Header: "确认", Options: []*pb.QuestionOption{
		{Label: "就这样"}, {Label: "再想想"},
	}})
	for i, name := range []string{"askpreview_two_q1", "askpreview_two_q2", "askpreview_two_review"} {
		f := readFormFixture(t, name)
		if f == nil || f.active != i || f.preview != (i == 0) || !f.submitTab {
			t.Fatalf("%s: form %+v", name, f)
		}
		if i < 2 && f.cursor != 0 || i == 2 && (f.review == nil || f.review.cursor != 0) {
			t.Fatalf("%s: form cursor %d, review %+v", name, f.cursor, f.review)
		}
	}
	d := &formDriver{t: t, cur: "askpreview_two_q1", script: map[string]string{
		"askpreview_two_q1 enter":     "askpreview_two_q2",
		"askpreview_two_q2 enter":     "askpreview_two_review",
		"askpreview_two_review enter": "askpreview_wide_answered",
	}}
	err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{
		answer(q.Question, "", q.Options[0].Label), answer(secondQuestion, "", "就这样"),
	})
	if err != nil || !slices.Equal(d.sent, []string{"enter", "enter", "enter"}) {
		t.Fatalf("two questions: %v, sent %v", err, d.sent)
	}
}

func TestPreviewHookMatchesRecordedResult(t *testing.T) {
	input, err := os.ReadFile("testdata/askpreview_input.json")
	if err != nil {
		t.Fatal(err)
	}
	result, err := os.ReadFile("testdata/askpreview_result.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(result, &want); err != nil {
		t.Fatal(err)
	}
	in := &HookInput{Event: EventPreToolUse, ToolName: toolAskUserQuestion, ToolInput: input}
	q := askQuestions(input).GetQuestions()[0]
	out, err := in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{
		Answers: []*pb.Answer{answer(q.Question, "备注 test", q.Options[0].Label)},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	got := output(t, out)["updatedInput"].(map[string]any)
	for _, k := range []string{"answers", "annotations"} {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Errorf("%s: got %v, terminal returned %v", k, got[k], want[k])
		}
	}
}

// A preview label can wrap even when the terminal itself has plenty of room.
func TestPreviewLabelWrap(t *testing.T) {
	rows := []string{
		"─────────────────────────────────────────────────────────────────────────",
		" ☐ 位置",
		"│ 放哪？",
		"❯ 1. 留在电脑下，样子改成一行     ┌─────────┐",
		"     (Recommended)             │ preview │",
		"  2. 独行提到                   │         │",
		"     顶层                       └─────────┘",
		"  3. 保留 ❯ 标记…",
		"                                Notes: press n to add notes",
		"─────────────────────────────────────────────────────────────────────────",
		"  Chat about this",
		"Enter to select · ↑/↓ to navigate · n to add notes · Esc to cancel",
	}
	lines, texts := screenRows(strings.Join(rows, "\n"))
	f := readForm(lines, texts, -1)
	if f == nil || !f.preview || f.cursor != 0 || len(f.options) != 3 {
		t.Fatalf("form %+v", f)
	}
	for i, want := range []string{"留在电脑下，样子改成一行 (Recommended)", "独行提到顶层", "保留 ❯ 标记和原来的样式"} {
		if o := f.options[i]; !sameLabel(o.label, want) || o.detail != "" {
			t.Errorf("option %d = %+v, want label %q", i+1, o, want)
		}
	}
}

func TestPreviewNoteMayEqualPlaceholder(t *testing.T) {
	ansi := strings.ReplaceAll(screenFixture(t, "askpreview_wide_notes_typed", "ansi"), "备注 test", "Add notes on this design…")
	lines, texts := screenRows(ansi)
	f := readForm(lines, texts, findInputBox(texts))
	if f == nil || f.notes != (formNotes{open: true, text: "Add notes on this design…"}) {
		t.Fatalf("form %+v", f)
	}
}

func TestReadFormRecordedNotesEditor(t *testing.T) {
	for _, c := range []struct {
		name  string
		notes *formNotes // nil when the form has gone
	}{
		{"notes_k0_typed", &formNotes{open: true, text: "备注 test"}},
		{"notes_k1_ctrl_e", &formNotes{open: true, text: "备注 test"}},
		{"notes_k2_ctrl_u", &formNotes{open: true}},
		{"notes_k3_esc", &formNotes{}},
		{"notes_k4_esc_closed", nil},
		{"plain_enter_initial", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := readFormFixture(t, "askpreview_"+c.name)
			if c.notes == nil {
				if f != nil {
					t.Fatalf("expected the form to be gone, got %+v", f)
				}
				return
			}
			if f == nil || !f.preview || f.cursor != 0 || f.notes != *c.notes {
				t.Fatalf("expected preview on option 1 with notes %+v, got %+v", *c.notes, f)
			}
		})
	}
}

func TestClearPreviewNoteRecorded(t *testing.T) {
	const typed = "askpreview_notes_k0_typed"
	const atEnd = "askpreview_notes_k1_ctrl_e"
	const empty = "askpreview_notes_k2_ctrl_u"
	const closed = "askpreview_notes_k3_esc"
	const cancelled = "askpreview_notes_k4_esc_closed"
	q := recordedPreviewQuestions(t).GetQuestions()[0]
	matches := func(f *form) bool {
		return f != nil && f.preview && f.cursor == 0 && checkQuestion(f, 0, q) == nil
	}
	for _, c := range []struct {
		start string
		end   string
		keys  []string
		err   error
	}{
		{typed, closed, []string{"ctrl+e", "ctrl+u", "esc"}, nil},
		{closed, closed, nil, nil},
		{cancelled, cancelled, nil, agent.ErrNotConfirmed},
	} {
		t.Run(c.start, func(t *testing.T) {
			d := &formDriver{t: t, cur: c.start, script: map[string]string{
				typed + " ctrl+e": atEnd,
				atEnd + " ctrl+u": empty,
				empty + " esc":    closed,
				closed + " esc":   cancelled,
			}}
			err := clearPreviewNote(context.Background(), d, matches, "备注 test")
			if !errors.Is(err, c.err) || d.cur != c.end || !slices.Equal(d.sent, c.keys) {
				t.Fatalf("cleanup: err %v, screen %s, keys %v, want err %v, screen %s, keys %v", err, d.cur, d.sent, c.err, c.end, c.keys)
			}
		})
	}
}

type changedFormDriver struct {
	*formDriver
	replace func(string) string
}

func (d changedFormDriver) Screen(ctx context.Context) (string, error) {
	s, err := d.formDriver.Screen(ctx)
	return d.replace(s), err
}

func TestPreviewAnswerRechecksLabelsAfterMoving(t *testing.T) {
	d := changedFormDriver{
		formDriver: &formDriver{t: t, cur: "form_single", script: map[string]string{
			"form_single down":       "form_single_down",
			"form_single_down enter": "idle_done",
		}},
	}
	d.replace = func(s string) string {
		if d.cur == "form_single_down" {
			return strings.ReplaceAll(s, "页面底部一栏", "标签已变更")
		}
		return s
	}
	qs := callOf(t, 4)
	a := []*pb.Answer{answer("插件的信息放哪？", "", "页面底部一栏")}
	for range 2 {
		err := (&Adapter{}).AnswerForm(context.Background(), d, qs, a)
		if !errors.Is(err, agent.ErrNotConfirmed) || !slices.Equal(d.sent, []string{"down"}) {
			t.Fatalf("answer with a changed label: %v, sent %v", err, d.sent)
		}
	}
}

type interruptedNoteDriver struct {
	changedFormDriver
	interrupted bool
}

func (d *interruptedNoteDriver) Type(ctx context.Context, s string) error {
	if d.interrupted {
		return d.formDriver.Type(ctx, s)
	}
	d.interrupted = true
	d.step("partial paste")
	return errors.New("paste interrupted")
}

func TestPreviewAnswerClearsInterruptedPaste(t *testing.T) {
	const note = "放在底部要能收起"
	d := &interruptedNoteDriver{changedFormDriver: changedFormDriver{
		formDriver: &formDriver{t: t, cur: "form_single", script: map[string]string{
			"form_single down":                "form_single_down",
			"form_single_down n":              "form_single_notes",
			"form_single_notes partial paste": "form_single_noted",
			"form_single_noted ctrl+e":        "form_single_noted",
			"form_single_noted ctrl+u":        "form_single_notes",
			"form_single_notes esc":           "form_single_down",
			"form_single_down up":             "form_single",
			"form_single_notes type:" + note:  "form_single_noted",
			"form_single_noted enter":         "idle_done",
		}},
	}}
	d.replace = func(s string) string {
		if slices.Contains(d.sent, "partial paste") && !slices.Contains(d.sent, "ctrl+u") {
			return strings.ReplaceAll(s, note, "放在底部")
		}
		return s
	}
	qs := callOf(t, 4)
	a := []*pb.Answer{answer("插件的信息放哪？", note, "页面底部一栏")}
	ad := &Adapter{}
	err := ad.AnswerForm(context.Background(), d, qs, a)
	if !errors.Is(err, agent.ErrNotConfirmed) || d.cur != "form_single_down" || slices.Contains(d.sent, "enter") {
		t.Fatalf("interrupted paste: err %v, screen %s, sent %v", err, d.cur, d.sent)
	}
	if err := ad.AnswerForm(context.Background(), d, qs, a); err != nil || d.cur != "idle_done" {
		t.Fatalf("retry: err %v, screen %s, sent %v", err, d.cur, d.sent)
	}
}
