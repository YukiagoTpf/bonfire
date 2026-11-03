package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// The form_* screens were recorded from Claude Code 2.1.308 answering
// AskUserQuestion calls by hand; testdata/asks.jsonl has the calls (three
// questions with previews on the first, one multiple choice, one single
// choice with previews), each followed by its result.

func readFormFixture(t *testing.T, name string) *form {
	t.Helper()
	lines := screen.Parse(screenFixture(t, name, "ansi"))
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	return readForm(lines, texts, findInputBox(texts))
}

func TestReadForm(t *testing.T) {
	cases := []struct {
		name     string
		headers  string // "骨架 项目 hub", "*" marks answered
		active   int
		question string
		labels   string // "|" between, the free-text row as "_" or its words
		cursor   int
		multi    bool
		preview  bool
		checks   string // "x" on, "." off
	}{
		// Previews on the right of the option rows are cut off; their lines,
		// the notes line and "Chat about this" are not options.
		{"form_three_q1", "骨架 项目 hub", 0, "首页的骨架选哪种？", "三个标签页|一页，按项目分|保持按电脑分", 0, false, true, ""},
		{"form_three_q1_down", "骨架 项目 hub", 0, "首页的骨架选哪种？", "三个标签页|一页，按项目分|保持按电脑分", 1, false, true, ""},
		{"form_preview_tall", "骨架 项目 hub", 0, "首页的骨架选哪种？", "三个标签页|一页，按项目分|保持按电脑分", 0, false, true, ""},
		{"form_three_q2", "骨架* 项目 hub", 1, "项目按什么认？", "按 git 仓库|按目录名|手动指定|_", 0, false, false, ""},
		{"form_three_q3_other", "骨架* 项目* hub", 2, "hub 露多少？", "完全隐藏|角落一个状态点|设置里单独一页|_", 3, false, false, ""},
		{"form_three_q3_typed", "骨架* 项目* hub", 2, "hub 露多少？", "完全隐藏|角落一个状态点|设置里单独一页|只在出错时露出来", 3, false, false, ""},
		{"form_multi", "插件", 0, "先接哪些外部信息？", "CI 状态|GitHub PR|服务器监控|日历|_", 0, true, false, "....."},
		{"form_multi_c13", "插件*", 0, "先接哪些外部信息？", "CI 状态|GitHub PR|服务器监控|日历|_", 2, true, false, "x.x.."},
		{"form_multi_submit", "插件*", 0, "先接哪些外部信息？", "CI 状态|GitHub PR|服务器监控|日历|_", cursorSubmit, true, false, "x.x.."},
		{"form_multi_revisit", "颜色* 配料*", 1, "加哪些配料？", "芝士|橄榄|罗勒|火腿", 0, true, false, "x..x"},
		{"form_single", "入口", 0, "插件的信息放哪？", "跟在项目旁|页面底部一栏|出错时顶部提醒", 0, false, true, ""},
		{"form_lone", "语言", 0, "用哪种语言？", "Go|Rust|_", 0, false, false, ""},
		{"form_answered", "颜色* 大小", 0, "选哪个颜色？", "红|蓝", 0, false, true, ""},
		{"dialog_question", "Color Toppings", 0, "Pick a color", "Red|Blue|_", 0, false, false, ""},
	}
	for _, c := range cases {
		f := readFormFixture(t, c.name)
		if f == nil {
			t.Errorf("%s: no form", c.name)
			continue
		}
		var hs []string
		for _, tb := range f.tabs {
			h := tb.header
			if tb.answered {
				h += "*"
			}
			hs = append(hs, h)
		}
		var labels, checks []string
		for i, o := range f.options {
			l := o.label
			if f.other && i == len(f.options)-1 && l == "" {
				l = "_"
			}
			labels = append(labels, l)
			switch o.check {
			case "on":
				checks = append(checks, "x")
			case "off":
				checks = append(checks, ".")
			}
		}
		got := []any{strings.Join(hs, " "), f.active, f.question, strings.Join(labels, "|"), f.cursor, f.multi, f.preview, strings.Join(checks, "")}
		want := []any{c.headers, c.active, c.question, c.labels, c.cursor, c.multi, c.preview, c.checks}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, want)
				break
			}
		}
		if f.review != nil {
			t.Errorf("%s: a question tab read as the review", c.name)
		}
	}
}

func TestReadFormDetails(t *testing.T) {
	q2 := readFormFixture(t, "form_three_q2")
	if q2.options[1].detail != "按工作目录最后一级的名字认，简单直接；同名目录可能被误并。" {
		t.Errorf("description %q", q2.options[1].detail)
	}
	if !q2.other || !q2.submitTab {
		t.Errorf("free-text row %v, Submit tab %v", q2.other, q2.submitTab)
	}
	// Revisited: the answer given has a ✔, the note stays, written and closed.
	a := readFormFixture(t, "form_answered")
	if !a.options[1].chosen || a.options[0].chosen || a.notes != (formNotes{text: "深一点的蓝"}) {
		t.Errorf("revisited %+v, notes %+v", a.options, a.notes)
	}
	for name, want := range map[string]formNotes{
		"form_single":       {},
		"form_single_notes": {open: true},
		"form_single_noted": {open: true, text: "放在底部要能收起"},
	} {
		if f := readFormFixture(t, name); f.notes != want {
			t.Errorf("%s: notes %+v, want %+v", name, f.notes, want)
		}
	}
	if f := readFormFixture(t, "form_single"); f.submitTab || len(f.tabs) != 1 {
		t.Errorf("one single choice has no Submit tab: %+v", f)
	}
	for _, name := range []string{"idle_done", "idle_fresh", "dialog_permission", "dialog_plan", "dialog_trust", "working"} {
		if f := readFormFixture(t, name); f != nil {
			t.Errorf("%s: read as a form", name)
		}
	}
}

func TestReadFormReview(t *testing.T) {
	cases := []struct {
		name       string
		answers    []reviewAnswer
		incomplete bool
	}{
		{"form_three_review", []reviewAnswer{{"首页的骨架选哪种？", "一页，按项目分"}, {"项目按什么认？", "按目录名"}, {"hub 露多少？", "只在出错时露出来"}}, false},
		{"form_multi_review", []reviewAnswer{{"先接哪些外部信息？", "CI 状态, 服务器监控"}}, false},
		{"form_review_incomplete", nil, true},
		{"dialog_question_submit", []reviewAnswer{{"Pick a color", "Red"}, {"Which toppings?", "Olives"}}, false},
	}
	for _, c := range cases {
		f := readFormFixture(t, c.name)
		if f == nil || f.review == nil {
			t.Errorf("%s: no review", c.name)
			continue
		}
		if f.active != len(f.tabs) || !slices.Equal(f.review.answers, c.answers) || f.review.incomplete != c.incomplete || f.review.cursor != 0 {
			t.Errorf("%s: active %d of %d, review %+v", c.name, f.active, len(f.tabs), f.review)
		}
	}
}

// The card read off the screen when the call is not to be had: the
// question showing, clean.
func TestFormDialog(t *testing.T) {
	d := ParseScreen(screenFixture(t, "form_preview_tall", "ansi")).Dialog
	if d == nil || d.Form == nil {
		t.Fatal("no form")
	}
	if d.Header != "骨架" || d.Question != "首页的骨架选哪种？" || !slices.Equal(d.Form.Headers, []string{"骨架", "项目", "hub"}) || d.Form.Step != 0 || !d.Form.Preview {
		t.Fatalf("dialog %+v, form %+v", d, d.Form)
	}
	q := d.Questions().GetQuestions()[0]
	var labels []string
	for _, o := range q.GetOptions() {
		labels = append(labels, o.GetLabel())
		if o.GetDescription() != "" {
			t.Errorf("preview lines taken for a description: %q", o.GetDescription())
		}
	}
	if !slices.Equal(labels, []string{"三个标签页", "一页，按项目分", "保持按电脑分"}) {
		t.Fatalf("labels %q", labels)
	}
	m := ParseScreen(screenFixture(t, "form_multi", "ansi")).Dialog
	if q := m.Questions().GetQuestions()[0]; !q.GetMultiSelect() || len(q.GetOptions()) != 4 || q.GetHeader() != "插件" {
		t.Fatalf("multiple choice %v", q)
	}
	r := ParseScreen(screenFixture(t, "form_three_review", "ansi")).Dialog
	if !r.Form.Review() || r.Options[0].Label != submitLabel || !strings.Contains(r.Detail, "hub 露多少？ → 只在出错时露出来") {
		t.Fatalf("review %+v", r)
	}
	// The cursor moving changes nothing; the question showing does.
	if ParseScreen(screenFixture(t, "form_three_q1_down", "ansi")).Dialog.Rev != d.Rev {
		t.Error("the cursor changed the rev")
	}
}

// asksFixture returns the recorded calls and results, a line each.
func asksFixture(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/asks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestWatchForms(t *testing.T) {
	lines := asksFixture(t)
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(`{"type":"user","message":{"role":"user","content":"ask me"}}`+"\n"), 0o644)
	w := (&Adapter{}).WatchForms(p)
	add := func(l string) {
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString(l + "\n")
		f.Close()
	}
	if c, err := w.Waiting(); c != nil || err != nil {
		t.Fatalf("nothing asked: %v, %v", c, err)
	}
	add(lines[0])
	c, err := w.Waiting()
	if err != nil || c == nil || c.ID != "toolu_01TWHRSTyM6jd4y2KGxJwKRD" {
		t.Fatalf("waiting %v, %v", c, err)
	}
	qs := c.Questions.GetQuestions()
	if len(qs) != 3 || qs[0].GetHeader() != "骨架" || qs[1].GetMultiSelect() || !strings.HasPrefix(qs[0].GetOptions()[0].GetPreview(), "┌") || qs[1].GetOptions()[0].GetPreview() != "" {
		t.Fatalf("questions %v", qs)
	}
	add(lines[1])
	if c, _ := w.Waiting(); c != nil {
		t.Fatalf("answered, still waiting: %v", c)
	}
	add(lines[2])
	add(lines[4])
	if c, _ := w.Waiting(); c == nil || c.ID != "toolu_01VzcoJAxorfGL76FTJhX6xT" {
		t.Fatalf("the latest waits: %v", c)
	}
	add(lines[5])
	if c, _ := w.Waiting(); c == nil || c.ID != "toolu_019Npmqkv5rL5hxxRr362JCi" {
		t.Fatalf("the one left: %v", c)
	}
}

// formDriver plays recorded screens: each key or typed text moves from one
// screen to the next as the script says; anything else is a mistake.
type formDriver struct {
	t      *testing.T
	mu     sync.Mutex
	cur    string
	script map[string]string // "screen key" → next screen
	sent   []string
}

func (d *formDriver) step(what string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, what)
	next, ok := d.script[d.cur+" "+what]
	if !ok {
		d.t.Errorf("%q pressed on %s", what, d.cur)
		return
	}
	d.cur = next
}

func (d *formDriver) Command(_ context.Context, text string) error {
	d.t.Errorf("command %q", text)
	return nil
}

func (d *formDriver) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		d.step(k)
	}
	return nil
}

func (d *formDriver) Type(_ context.Context, text string) error {
	d.step("type:" + text)
	return nil
}

func (d *formDriver) Screen(context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, err := os.ReadFile("testdata/screens/" + d.cur + ".ansi.txt")
	return string(b), err
}

func callOf(t *testing.T, line int) *pb.Questions {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(asksFixture(t)[line]+"\n"), 0o644)
	c, err := (&Adapter{}).WatchForms(p).Waiting()
	if err != nil || c == nil {
		t.Fatalf("call: %v, %v", c, err)
	}
	return c.Questions
}

func answer(q string, text string, selected ...string) *pb.Answer {
	return &pb.Answer{Question: q, Selected: selected, Text: text}
}

func TestAnswerFormThreeQuestions(t *testing.T) {
	d := &formDriver{t: t, cur: "form_three_q1", script: map[string]string{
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
	}}
	err := (&Adapter{}).AnswerForm(context.Background(), d, callOf(t, 0), []*pb.Answer{
		answer("首页的骨架选哪种？", "", "一页，按项目分"),
		answer("项目按什么认？", "", "按目录名"),
		answer("hub 露多少？", "只在出错时露出来"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "down enter down enter down down down type:只在出错时露出来 enter enter"
	if got := strings.Join(d.sent, " "); got != want {
		t.Fatalf("pressed %s\nwant    %s", got, want)
	}
}

func TestAnswerFormMultipleChoice(t *testing.T) {
	d := &formDriver{t: t, cur: "form_multi", script: map[string]string{
		"form_multi enter":        "form_multi_c1",
		"form_multi_c1 down":      "form_multi_c1_d1",
		"form_multi_c1_d1 down":   "form_multi_c1_d2",
		"form_multi_c1_d2 enter":  "form_multi_c13",
		"form_multi_c13 down":     "form_multi_c13_d3",
		"form_multi_c13_d3 down":  "form_multi_c13_d4",
		"form_multi_c13_d4 down":  "form_multi_submit",
		"form_multi_submit enter": "form_multi_review",
		"form_multi_review enter": "idle_done",
	}}
	err := (&Adapter{}).AnswerForm(context.Background(), d, callOf(t, 2), []*pb.Answer{answer("先接哪些外部信息？", "", "服务器监控", "CI 状态")})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(d.sent, " "), "enter down down enter down down down enter enter"; got != want {
		t.Fatalf("pressed %s\nwant    %s", got, want)
	}
}

func TestAnswerFormPreviewNote(t *testing.T) {
	// The pick with words: the words are its note.
	d := &formDriver{t: t, cur: "form_single", script: map[string]string{
		"form_single down":   "form_single_down",
		"form_single_down n": "form_single_notes",
		"form_single_notes type:放在底部要能收起": "form_single_noted",
		"form_single_noted enter":         "idle_done",
	}}
	qs := callOf(t, 4)
	if err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{answer("插件的信息放哪？", "放在底部要能收起", "页面底部一栏")}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.sent, " "); got != "down n type:放在底部要能收起 enter" {
		t.Fatalf("pressed %s", got)
	}

	// The pick alone: Enter answers the only question.
	d = &formDriver{t: t, cur: "form_single", script: map[string]string{"form_single enter": "idle_done"}}
	if err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{answer("插件的信息放哪？", "", "跟在项目旁")}); err != nil {
		t.Fatal(err)
	}

	// Words alone do not fit: nothing pressed.
	d = &formDriver{t: t, cur: "form_single"}
	err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{answer("插件的信息放哪？", "都不要")})
	if !errors.Is(err, agent.ErrNoSuchOption) || len(d.sent) != 0 {
		t.Fatalf("words alone: %v, pressed %v", err, d.sent)
	}
}

func TestAnswerFormRefuses(t *testing.T) {
	ad := &Adapter{}
	ctx := context.Background()
	three := []*pb.Answer{
		answer("首页的骨架选哪种？", "", "三个标签页"),
		answer("项目按什么认？", "", "按目录名"),
		answer("hub 露多少？", "", "完全隐藏"),
	}
	cases := []struct {
		name    string
		screen  string
		qs      *pb.Questions
		answers []*pb.Answer
		want    error
	}{
		// Another form is on screen.
		{"other form", "form_multi", callOf(t, 0), three, agent.ErrNotConfirmed},
		// Someone is typing into the form on the computer.
		{"words typed", "form_three_q3_typed", callOf(t, 0), three, screen.ErrTyping},
		{"note open", "form_single_noted", callOf(t, 4), []*pb.Answer{answer("插件的信息放哪？", "", "跟在项目旁")}, screen.ErrTyping},
		// Answers that do not fit the questions.
		{"no such option", "form_three_q1", callOf(t, 0), []*pb.Answer{answer("首页的骨架选哪种？", "", "四个标签页"), three[1], three[2]}, agent.ErrNoSuchOption},
		{"one missing", "form_three_q1", callOf(t, 0), three[:2], agent.ErrNoSuchOption},
		{"two picks for one", "form_three_q1", callOf(t, 0), []*pb.Answer{answer("首页的骨架选哪种？", "", "三个标签页", "保持按电脑分"), three[1], three[2]}, agent.ErrNoSuchOption},
	}
	for _, c := range cases {
		d := &formDriver{t: t, cur: c.screen}
		if err := ad.AnswerForm(ctx, d, c.qs, c.answers); !errors.Is(err, c.want) || len(d.sent) != 0 {
			t.Errorf("%s: %v, pressed %v; want %v and nothing pressed", c.name, err, d.sent, c.want)
		}
	}

	// The review must show what was chosen: on a mismatch nothing is pressed.
	d := &formDriver{t: t, cur: "form_three_review"}
	plan, _ := planAnswers(callOf(t, 0), three)
	if err := submitForm(ctx, d, 3, plan); !errors.Is(err, agent.ErrNotConfirmed) || len(d.sent) != 0 {
		t.Fatalf("review mismatch: %v, pressed %v", err, d.sent)
	}
	// Not every question answered: no submit.
	d = &formDriver{t: t, cur: "form_review_incomplete"}
	if err := submitForm(ctx, d, 2, nil); !errors.Is(err, agent.ErrNotConfirmed) || len(d.sent) != 0 {
		t.Fatalf("incomplete: %v, pressed %v", err, d.sent)
	}
}

// A key that does nothing stops it, without Esc.
func TestAnswerFormStopsWhenTheScreenStays(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the screen")
	}
	d := &formDriver{t: t, cur: "form_three_q2", script: map[string]string{"form_three_q2 down": "form_three_q2"}}
	// The card read off the screen: the one question showing.
	qs := ParseScreen(screenFixture(t, "form_three_q2", "ansi")).Dialog.Questions()
	err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{answer("项目按什么认？", "", "按目录名")})
	if !errors.Is(err, agent.ErrNotConfirmed) || strings.Join(d.sent, " ") != "down" {
		t.Fatalf("%v, pressed %v", err, d.sent)
	}
}

// The card read off the screen answers its question and leaves the rest
// of the form alone.
func TestAnswerFormOneQuestionOfSeveral(t *testing.T) {
	d := &formDriver{t: t, cur: "form_three_q2", script: map[string]string{
		"form_three_q2 down":       "form_three_q2_down",
		"form_three_q2_down enter": "form_three_q3",
	}}
	qs := ParseScreen(screenFixture(t, "form_three_q2", "ansi")).Dialog.Questions()
	if err := (&Adapter{}).AnswerForm(context.Background(), d, qs, []*pb.Answer{answer("项目按什么认？", "", "按目录名")}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.sent, " "); got != "down enter" {
		t.Fatalf("pressed %s", got)
	}
}

func TestHookCardHasPreviews(t *testing.T) {
	line := asksFixture(t)[4]
	i := strings.Index(line, `"input":`)
	input := strings.TrimSuffix(line[i+len(`"input":`):], "}]}}")
	in := &HookInput{Event: EventPreToolUse, ToolName: toolAskUserQuestion, SessionID: "s1", ToolUseID: "toolu_1", ToolInput: []byte(input)}
	q := in.Interaction(&pb.SessionRef{SessionId: "claude:s1"}, "a1").GetQuestion().GetQuestions()
	if len(q) != 1 || !strings.Contains(q[0].GetOptions()[1].GetPreview(), "│") {
		t.Fatalf("hook card %v", q)
	}
}
