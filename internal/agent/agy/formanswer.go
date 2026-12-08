package agy

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

type questionAnswer struct {
	question *pb.Question
	picks    []bool
	text     string // the final write-in text, including the label for a single choice
}

func planAnswers(qs *pb.Questions, answers []*pb.Answer) ([]questionAnswer, error) {
	questions := qs.GetQuestions()
	if len(questions) == 0 || len(questions) > maxQuestions || len(answers) != len(questions) {
		return nil, fmt.Errorf("%w: each question needs one answer", agent.ErrNoSuchOption)
	}
	byQuestion := make(map[string]*pb.Answer, len(answers))
	for _, a := range answers {
		byQuestion[a.GetQuestion()] = a
	}
	plan := make([]questionAnswer, 0, len(questions))
	for _, q := range questions {
		a := byQuestion[q.GetQuestion()]
		delete(byQuestion, q.GetQuestion())
		if a == nil || !validLabel(q.GetQuestion()) || len(q.GetOptions()) > maxChoices || len(a.GetSelected()) > len(q.GetOptions()) {
			return nil, fmt.Errorf("%w: invalid answer to %q", agent.ErrNoSuchOption, q.GetQuestion())
		}
		p := questionAnswer{question: q, picks: make([]bool, len(q.GetOptions()))}
		for _, label := range a.GetSelected() {
			i := slices.IndexFunc(q.GetOptions(), func(o *pb.QuestionOption) bool { return o.GetLabel() == label })
			if i < 0 || p.picks[i] {
				return nil, fmt.Errorf("%w: invalid option %q", agent.ErrNoSuchOption, label)
			}
			p.picks[i] = true
		}
		p.text = answerLine(a.GetText())
		if !q.GetMultiSelect() && len(a.GetSelected()) == 1 && p.text != "" {
			p.text = answerLine(a.GetSelected()[0]) + ", " + p.text
		}
		if len(a.GetText()) > maxAnswerBytes || len(p.text) > maxAnswerBytes || strings.IndexFunc(p.text, unicode.IsControl) >= 0 ||
			len(a.GetSelected()) == 0 && p.text == "" || !q.GetMultiSelect() && len(a.GetSelected()) > 1 {
			return nil, fmt.Errorf("%w: invalid answer to %q", agent.ErrNoSuchOption, q.GetQuestion())
		}
		plan = append(plan, p)
	}
	return plan, nil
}

func answerLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
}

func (p questionAnswer) matches(f *questionForm) bool {
	q := p.question
	if f.multi != q.GetMultiSelect() || len(f.rows) != len(p.picks)+1 || !screen.SameWords(f.question, q.GetQuestion()) {
		return false
	}
	for i, o := range q.GetOptions() {
		if !screen.SameWords(o.GetLabel(), f.rows[i].label) {
			return false
		}
	}
	return true
}

func (*Adapter) AnswerForm(ctx context.Context, d agent.TypingDriver, qs *pb.Questions, answers []*pb.Answer) error {
	plan, err := planAnswers(qs, answers)
	if err != nil {
		return err
	}
	_, f, _, err := readForm(ctx, d)
	if err != nil {
		return err
	}
	if f == nil {
		return formNotConfirmed("the question form is not on screen")
	}
	if f.draft != "" {
		return screen.ErrTyping
	}
	// Screen-only cards carry the visible step's generated header. They
	// cannot authorize submission of the other questions on the last step.
	if h := plan[0].question.GetHeader(); len(plan) == 1 && h != "" {
		if h != f.dialog().Header || !plan[0].matches(f) || f.total > 1 && f.step == f.total-1 {
			return formNotConfirmed("the visible question cannot be answered on its own")
		}
		_, err := answerQuestion(ctx, d, f, plan[0], nil)
		return err
	}
	if f.total != len(plan) || !plan[f.step].matches(f) || f.hasAnswerOutside(plan[f.step]) {
		return formNotConfirmed("the visible question does not match the form")
	}
	for f.step > 0 {
		if f.editor {
			return formNotConfirmed("the write-in editor is open")
		}
		p := plan[f.step-1]
		f, err = changeForm(ctx, d, f, "left", func(g *questionForm) bool { return p.matches(g) && !g.editor && !g.hasAnswerOutside(p) }, f.step-1)
		if err != nil {
			return err
		}
	}
	for i, p := range plan {
		var next *questionAnswer
		if i+1 < len(plan) {
			next = &plan[i+1]
		}
		f, err = answerQuestion(ctx, d, f, p, next)
		if err != nil {
			return err
		}
	}
	return nil
}

// A check mark denotes a committed answer. Plain checkboxes can still be
// prepared for submission, so only a marked answer protects all its picks.
func (f *questionForm) hasAnswerOutside(p questionAnswer) bool {
	for i, r := range f.rows {
		if !r.answer {
			continue
		}
		if i == len(p.picks) {
			if p.text == "" || r.label != p.text {
				return true
			}
			for j, pick := range p.picks {
				if f.multi && (f.rows[j].checked == "on") != pick {
					return true
				}
			}
			return false
		}
		return p.text != "" || !p.picks[i]
	}
	return false
}

func answerQuestion(ctx context.Context, d agent.TypingDriver, f *questionForm, p questionAnswer, next *questionAnswer) (*questionForm, error) {
	if !p.matches(f) || f.hasAnswerOutside(p) {
		return nil, formNotConfirmed("question %d or its existing answer changed", f.step+1)
	}
	checkNext := func(g *questionForm) bool { return !g.editor && (next == nil || next.matches(g)) }
	if saved := slices.IndexFunc(f.rows, func(r optionRow) bool { return r.answer }); saved >= 0 {
		if f.step == f.total-1 {
			// A saved write-in opens its editor on Enter. Never re-enter it
			// to force submission of a form that the terminal has staged.
			return nil, formNotConfirmed("the final question already has an answer")
		}
		return changeForm(ctx, d, f, "right", checkNext, f.step+1)
	}
	target := slices.Index(p.picks, true)
	var err error
	if f.multi {
		for i, pick := range p.picks {
			if (f.rows[i].checked == "on") == pick {
				continue
			}
			if f, err = moveCursor(ctx, d, f, i); err != nil {
				return nil, err
			}
			want := f.copy()
			want.rows[i].checked = "off"
			if pick {
				want.rows[i].checked = "on"
			}
			if f, err = changeForm(ctx, d, f, "space", want.same, f.step); err != nil {
				return nil, err
			}
		}
	}
	if p.text != "" {
		if f, err = enterWriteIn(ctx, d, f, p.text); err != nil {
			return nil, err
		}
	} else if f, err = moveCursor(ctx, d, f, target); err != nil {
		return nil, err
	}
	return changeForm(ctx, d, f, "enter", checkNext, f.step+1)
}

func moveCursor(ctx context.Context, d agent.TypingDriver, f *questionForm, target int) (*questionForm, error) {
	if f.editor || target < 0 || target >= len(f.rows) {
		return nil, formNotConfirmed("cannot move to the option")
	}
	for f.cursor != target {
		want := *f
		key := "down"
		want.cursor++
		if f.cursor > target {
			key = "up"
			want.cursor = f.cursor - 1
		}
		var err error
		f, err = changeForm(ctx, d, f, key, want.same, f.step)
		if err != nil {
			return nil, err
		}
	}
	return f, nil
}

func enterWriteIn(ctx context.Context, d agent.TypingDriver, f *questionForm, text string) (*questionForm, error) {
	var err error
	if !f.editor {
		if f, err = moveCursor(ctx, d, f, len(f.rows)-1); err != nil {
			return nil, err
		}
		want := *f
		want.editor = true
		if f, err = changeForm(ctx, d, f, "enter", want.same, f.step); err != nil {
			return nil, err
		}
	}
	if f.draft != "" {
		return nil, screen.ErrTyping
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.Type(ctx, text); err != nil {
		return nil, err
	}
	want := *f
	want.draft = text
	return awaitForm(ctx, d, f, want.same, f.step, text)
}

func readForm(ctx context.Context, d agent.Driver) (*screen.State, *questionForm, bool, error) {
	ansi, err := d.Screen(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	s, f, prompt := parseScreen(ansi)
	return s, f, prompt, nil
}

func changeForm(ctx context.Context, d agent.TypingDriver, old *questionForm, key string, check func(*questionForm) bool, step int) (*questionForm, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.Keys(ctx, key); err != nil {
		return nil, err
	}
	return awaitForm(ctx, d, old, check, step, "")
}

func awaitForm(ctx context.Context, d agent.Driver, old *questionForm, check func(*questionForm) bool, step int, pasting string) (*questionForm, error) {
	ctx, cancel := context.WithTimeout(ctx, agent.ScreenWait)
	defer cancel()
	gone := 0
	for {
		s, f, prompt, err := readForm(ctx, d)
		if err != nil {
			return nil, err
		}
		if f != nil && f.total == old.total && f.step == step && check(f) {
			return f, nil
		}
		switch {
		case f != nil && step == old.total && old.sameQuestion(f) && (f.draft == "" || f.draft == old.draft):
			// The final option can show its saved answer for a frame before
			// the form leaves. Wait for the editor without pressing more keys.
			gone = 0
		case f != nil && !old.same(f):
			// Some herdr snapshots catch only the prefix of a paste. A
			// matching prefix can settle on its own; it must never submit.
			if pasting != "" && strings.HasPrefix(pasting, f.draft) {
				partial := *old
				partial.draft = f.draft
				if partial.same(f) {
					break
				}
			}
			if f.draft != "" {
				return nil, screen.ErrTyping
			}
			return nil, formNotConfirmed("the form changed unexpectedly after a key")
		case f == nil && s.Dialog != nil:
			return nil, formNotConfirmed("another dialog replaced the form")
		case f == nil && (s.InputVisible || prompt):
			if step != old.total {
				return nil, formNotConfirmed("the form closed before its final question")
			}
			gone++
			if gone == 2 {
				return nil, nil
			}
		default:
			gone = 0
		}
		select {
		case <-ctx.Done():
			return nil, formNotConfirmed("the form did not change as expected")
		case <-time.After(agent.ScreenPoll):
		}
	}
}

func (f *questionForm) copy() questionForm {
	g := *f
	g.rows = slices.Clone(f.rows)
	return g
}

func (f questionForm) same(g *questionForm) bool {
	if !f.sameQuestion(g) || f.cursor != g.cursor || f.editor != g.editor || f.draft != g.draft {
		return false
	}
	for i, r := range f.rows {
		s := g.rows[i]
		if r.checked != s.checked || r.answer != s.answer || i == len(f.rows)-1 && !screen.SameWords(r.label, s.label) {
			return false
		}
	}
	return true
}

func (f questionForm) sameQuestion(g *questionForm) bool {
	if f.step != g.step || f.total != g.total || f.multi != g.multi || len(f.rows) != len(g.rows) || !screen.SameWords(f.question, g.question) {
		return false
	}
	// The last row can replace its Write-in label with the saved text.
	for i, r := range f.rows[:len(f.rows)-1] {
		if !screen.SameWords(r.label, g.rows[i].label) {
			return false
		}
	}
	return true
}

func formNotConfirmed(reason string, args ...any) error {
	return fmt.Errorf("%w: %s", agent.ErrNotConfirmed, fmt.Sprintf(reason, args...))
}
