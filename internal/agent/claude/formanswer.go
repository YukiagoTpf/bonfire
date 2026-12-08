package claude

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

// Answering the question form from the phone (docs/protocol.md §7.4), as
// one would at the keyboard: for each question, its tab, the arrows to the
// option, Enter. Multiple choice toggles each option that differs, then
// takes the Submit row. Words go into "Type something." (with an option
// too: "label, words", as a hook's answer would be), or into the notes
// when the options have previews. Once every question has its answer the
// review must list exactly them before "Submit answers".
//
// The screen is read after every key. On an unexpected screen, stop before
// submitting. Only an editor opened by this attempt can be rolled back.

// tabAnswer is what to do on one question's tab.
type tabAnswer struct {
	q *pb.Question
	// Indexes into q.Options of the options to choose.
	picks []int
	// Words to type, or to note with the pick.
	text string
}

// planAnswers checks the answers against the questions before a key is
// pressed: one each, with options the question has.
func planAnswers(qs *pb.Questions, answers []*pb.Answer) ([]tabAnswer, error) {
	var plan []tabAnswer
	for _, q := range qs.GetQuestions() {
		i := slices.IndexFunc(answers, func(a *pb.Answer) bool { return a.GetQuestion() == q.GetQuestion() })
		if i < 0 {
			return nil, fmt.Errorf("%w: %q has no answer", agent.ErrNoSuchOption, q.GetQuestion())
		}
		a := answers[i]
		p := tabAnswer{q: q, text: oneLine(a.GetText())}
		for _, label := range a.GetSelected() {
			k := slices.IndexFunc(q.GetOptions(), func(o *pb.QuestionOption) bool { return o.GetLabel() == label })
			if k < 0 {
				return nil, fmt.Errorf("%w: %q has no option %q", agent.ErrNoSuchOption, q.GetQuestion(), label)
			}
			if !slices.Contains(p.picks, k) {
				p.picks = append(p.picks, k)
			}
		}
		switch {
		case len(p.picks) == 0 && p.text == "":
			return nil, fmt.Errorf("%w: %q has no answer", agent.ErrNoSuchOption, q.GetQuestion())
		case !q.GetMultiSelect() && len(p.picks) > 1:
			return nil, fmt.Errorf("%w: %q takes one option", agent.ErrNoSuchOption, q.GetQuestion())
		case !q.GetMultiSelect() && len(p.picks) == 0 && hasPreviews(q):
			return nil, errWordsAlone(q)
		}
		slices.Sort(p.picks)
		plan = append(plan, p)
	}
	return plan, nil
}

// Options with previews take no typed answer, only a note with an option.
func errWordsAlone(q *pb.Question) error {
	return fmt.Errorf("%w: %q takes one of its options; words go with it as a note", agent.ErrNoSuchOption, q.GetQuestion())
}

func hasPreviews(q *pb.Question) bool {
	return slices.ContainsFunc(q.GetOptions(), func(o *pb.QuestionOption) bool { return o.GetPreview() != "" })
}

// review is the answer the review shows for a question.
func (p tabAnswer) review() string {
	var parts []string
	for _, k := range p.picks {
		parts = append(parts, p.q.GetOptions()[k].GetLabel())
	}
	if !p.q.GetMultiSelect() {
		if p.text != "" && (len(parts) == 0 || !hasPreviews(p.q)) {
			return p.typed()
		}
		return strings.Join(parts, ", ")
	}
	if p.text != "" {
		parts = append(parts, p.text)
	}
	return strings.Join(parts, ", ")
}

// typed is what a single choice types into "Type something.".
func (p tabAnswer) typed() string {
	if len(p.picks) == 1 {
		return p.q.GetOptions()[p.picks[0]].GetLabel() + ", " + p.text
	}
	return p.text
}

// AnswerForm answers the form on screen (agent.QuestionForms).
func (a *Adapter) AnswerForm(ctx context.Context, d agent.TypingDriver, qs *pb.Questions, answers []*pb.Answer) error {
	plan, err := planAnswers(qs, answers)
	if err != nil {
		return err
	}
	f, err := readFormNow(ctx, d)
	if err != nil {
		return err
	}
	if f == nil {
		return notConfirmed("the question form is not on screen")
	}
	tabs, err := tabsOf(f, plan)
	if err != nil {
		return err
	}
	for k, p := range plan {
		if err := answerTab(ctx, d, tabs[k], p); err != nil {
			return err
		}
	}
	if len(plan) < len(f.tabs) || !f.submitTab {
		// The rest of the form is someone else's; one single choice was
		// sent with its answer.
		return nil
	}
	return submitForm(ctx, d, len(f.tabs), plan)
}

// tabsOf finds each question's tab: all of them in order, or the ones
// with its header.
func tabsOf(f *form, plan []tabAnswer) ([]int, error) {
	var out []int
	next := 0
	for _, p := range plan {
		t := -1
		for i := next; i < len(f.tabs); i++ {
			if h := strings.TrimSpace(p.q.GetHeader()); h == "" || sameText(f.tabs[i].header, h) {
				t = i
				break
			}
		}
		if t < 0 {
			return nil, notConfirmed("the form has no question %q", p.q.GetHeader())
		}
		out = append(out, t)
		next = t + 1
	}
	if len(plan) == len(f.tabs) && !slices.Equal(out, seq(len(f.tabs))) {
		return nil, notConfirmed("the form's questions are not these")
	}
	return out, nil
}

func seq(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func answerTab(ctx context.Context, d agent.TypingDriver, t int, p tabAnswer) error {
	f, err := goToTab(ctx, d, t)
	if err != nil {
		return err
	}
	if err := checkQuestion(f, t, p.q); err != nil {
		return err
	}
	if f.multi {
		return answerMulti(ctx, d, f, t, p)
	}
	if f.preview {
		return answerPreview(ctx, d, f, t, p)
	}
	other := len(f.options) - 1
	switch {
	case len(p.picks) == 1 && p.text == "":
		if f, err = moveTo(ctx, d, f, p.picks[0]); err != nil {
			return err
		}
	case !f.other:
		return errWordsAlone(p.q)
	default:
		words := p.typed()
		have := f.options[other]
		if have.label != "" && !sameText(have.label+have.detail, words) {
			return notConfirmed("other words are typed in question %d already", t+1)
		}
		if f, err = moveTo(ctx, d, f, other); err != nil {
			return err
		}
		if err := checkQuestion(f, t, p.q); err != nil {
			return err
		}
		if f.options[other].label != "" && !sameText(lastLabel(f), words) {
			return notConfirmed("other words are typed in question %d already", t+1)
		}
		if f.options[other].label == "" {
			if err := d.Type(ctx, words); err != nil {
				return err
			}
			if f, err = awaitForm(ctx, d, func(g *form) bool {
				return g != nil && g.other && g.cursor == other && checkQuestion(g, t, p.q) == nil && sameText(lastLabel(g), words)
			}); err != nil {
				return err
			}
		}
	}
	if err := checkQuestion(f, t, p.q); err != nil {
		return err
	}
	return enterAndLeave(ctx, d, t)
}

func checkQuestion(f *form, t int, q *pb.Question) error {
	if f.active != t || f.review != nil || !sameText(f.question, q.GetQuestion()) {
		return notConfirmed("question %d on screen is %q", t+1, f.question)
	}
	if f.multi != q.GetMultiSelect() {
		return notConfirmed("question %d is not the kind of question it was", t+1)
	}
	choices := f.options
	if f.other {
		choices = choices[:len(choices)-1]
	}
	if len(choices) != len(q.GetOptions()) {
		return notConfirmed("question %d shows %d options, expected %d", t+1, len(choices), len(q.GetOptions()))
	}
	for i, o := range choices {
		label := q.GetOptions()[i].GetLabel()
		if !sameLabel(o.label, label) {
			return notConfirmed("option %d on screen is %q", i+1, o.label)
		}
		if strings.HasSuffix(o.label, "…") {
			for j, other := range q.GetOptions() {
				if j != i && sameLabel(o.label, other.GetLabel()) {
					return notConfirmed("option %d on screen is ambiguous: %q", i+1, o.label)
				}
			}
		}
	}
	return nil
}

func answerPreview(ctx context.Context, d agent.TypingDriver, f *form, t int, p tabAnswer) error {
	if len(p.picks) != 1 {
		return errWordsAlone(p.q)
	}
	pick := p.picks[0]
	if p.text != "" && f.notes.text == "" && f.cursor == pick {
		// Claude can show the cursor on the initial option before it has
		// selected it internally. Approach it from the neighbouring row.
		near := pick - 1
		if near < 0 {
			near = pick + 1
		}
		if near >= len(f.options) {
			return notConfirmed("there is no adjacent option to move from before adding a note")
		}
		var err error
		if f, err = moveTo(ctx, d, f, near); err != nil {
			return err
		}
		if err := checkQuestion(f, t, p.q); err != nil {
			return err
		}
	}
	f, err := moveTo(ctx, d, f, pick)
	if err != nil {
		return err
	}
	if err := checkQuestion(f, t, p.q); err != nil {
		return err
	}
	if !f.preview || f.notes.open {
		return notConfirmed("question %d changed while moving to option %d", t+1, pick+1)
	}
	if f.notes.text != "" && !sameText(f.notes.text, p.text) {
		return notConfirmed("question %d has another note already", t+1)
	}
	if p.text != "" && f.notes.text == "" {
		if err := writePreviewNote(ctx, d, t, p); err != nil {
			return err
		}
	}
	return enterAndLeave(ctx, d, t)
}

func writePreviewNote(ctx context.Context, d agent.TypingDriver, t int, p tabAnswer) error {
	matches := func(f *form) bool {
		return f != nil && f.preview && f.cursor == p.picks[0] && checkQuestion(f, t, p.q) == nil
	}
	pasted := ""
	write := func() error {
		if err := d.Keys(ctx, "n"); err != nil {
			return err
		}
		if _, err := awaitForm(ctx, d, func(f *form) bool { return matches(f) && f.notes.open && f.notes.text == "" }); err != nil {
			return err
		}
		pasted = p.text
		if err := d.Type(ctx, p.text); err != nil {
			return err
		}
		_, err := awaitForm(ctx, d, func(f *form) bool { return matches(f) && f.notes.open && f.notes.text == p.text })
		return err
	}
	if err := write(); err != nil {
		// Do not leave a partially pasted remote note when we can still
		// identify its editor and the observed text came from this attempt.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), agent.ScreenWait)
		defer cancel()
		if undoErr := clearPreviewNote(cleanup, d, matches, pasted); undoErr != nil {
			return notConfirmed("could not write the note: %v; could not confirm the note was cleared: %v", err, undoErr)
		}
		return notConfirmed("could not write the note: %v", err)
	}
	return nil
}

func clearPreviewNote(ctx context.Context, d agent.TypingDriver, matches func(*form) bool, text string) error {
	f, err := readFormNow(ctx, d)
	if err != nil {
		return err
	}
	if !matches(f) || !strings.HasPrefix(text, f.notes.text) {
		return notConfirmed("the original notes editor is no longer identifiable")
	}
	if !f.notes.open && f.notes.text == "" {
		return nil
	}
	if !f.notes.open {
		return notConfirmed("the notes editor was closed with text still in it")
	}
	editing := func(g *form) bool { return matches(g) && g.notes.open }
	if f.notes.text != "" {
		if err := d.Keys(ctx, "ctrl+e"); err != nil {
			return err
		}
		before := f.notes.text
		if _, err := awaitForm(ctx, d, func(g *form) bool { return editing(g) && g.notes.text == before }); err != nil {
			return err
		}
		if err := d.Keys(ctx, "ctrl+u"); err != nil {
			return err
		}
		if _, err := awaitForm(ctx, d, func(g *form) bool { return editing(g) && g.notes.text == "" }); err != nil {
			return err
		}
	}
	// Claude routes Esc to the editor while it has focus. Only send it
	// with the same editor confirmed open and empty.
	if err := d.Keys(ctx, "esc"); err != nil {
		return err
	}
	_, err = awaitForm(ctx, d, func(g *form) bool { return matches(g) && !g.notes.open && g.notes.text == "" })
	return err
}

// answerMulti makes each box what the answer says, then takes Submit.
func answerMulti(ctx context.Context, d agent.TypingDriver, f *form, t int, p tabAnswer) error {
	n := len(p.q.GetOptions())
	var err error
	for i := range n {
		if (f.options[i].check == "on") == slices.Contains(p.picks, i) {
			continue
		}
		if f, err = moveTo(ctx, d, f, i); err != nil {
			return err
		}
		if err := checkQuestion(f, t, p.q); err != nil {
			return err
		}
		was := f.options[i].check
		if err := d.Keys(ctx, "enter"); err != nil {
			return err
		}
		if f, err = awaitForm(ctx, d, func(g *form) bool {
			return g != nil && g.cursor == i && checkQuestion(g, t, p.q) == nil && g.options[i].check != was
		}); err != nil {
			return err
		}
	}
	if f.other {
		o := f.options[n]
		switch {
		case p.text == "" && (o.label != "" || o.check == "on"):
			return notConfirmed("words are typed in question %d on the computer", t+1)
		case p.text != "" && o.label == "":
			if f, err = moveTo(ctx, d, f, n); err != nil {
				return err
			}
			if err := checkQuestion(f, t, p.q); err != nil {
				return err
			}
			if !f.other || f.options[n].label != "" {
				return notConfirmed("the free-text field changed in question %d", t+1)
			}
			if err := d.Type(ctx, p.text); err != nil {
				return err
			}
			// Typing checks the box.
			if f, err = awaitForm(ctx, d, func(g *form) bool {
				return g != nil && g.other && g.cursor == n && checkQuestion(g, t, p.q) == nil && g.options[n].check == "on" && sameText(lastLabel(g), p.text)
			}); err != nil {
				return err
			}
		case p.text != "" && (!sameText(o.label+o.detail, p.text) || o.check != "on"):
			return notConfirmed("other words are typed in question %d already", t+1)
		}
	} else if p.text != "" {
		return errWordsAlone(p.q)
	}
	if f, err = moveTo(ctx, d, f, cursorSubmit); err != nil {
		return err
	}
	if err := checkQuestion(f, t, p.q); err != nil {
		return err
	}
	for i := range n {
		if (f.options[i].check == "on") != slices.Contains(p.picks, i) {
			return notConfirmed("option %d changed in question %d", i+1, t+1)
		}
	}
	return enterAndLeave(ctx, d, t)
}

// enterAndLeave presses Enter on tab t and waits for the form to go on:
// to another tab, to the review, or away.
func enterAndLeave(ctx context.Context, d agent.TypingDriver, t int) error {
	if err := d.Keys(ctx, "enter"); err != nil {
		return err
	}
	_, err := awaitForm(ctx, d, func(g *form) bool { return g == nil || (g.active >= 0 && g.active != t) })
	return err
}

// submitForm checks the review against the answers and submits it.
func submitForm(ctx context.Context, d agent.TypingDriver, tabs int, plan []tabAnswer) error {
	f, err := goToTab(ctx, d, tabs)
	if err != nil {
		return err
	}
	r := f.review
	if r == nil {
		return notConfirmed("the review is not on screen")
	}
	if r.incomplete {
		return notConfirmed("the review says not every question has its answer")
	}
	for _, p := range plan {
		i := slices.IndexFunc(r.answers, func(a reviewAnswer) bool { return sameText(a.question, p.q.GetQuestion()) })
		if i < 0 {
			return notConfirmed("the review leaves out %q", p.q.GetQuestion())
		}
		// A pane too narrow for previews offers "Type something." instead,
		// where a pick's note went as "label, words".
		shown := r.answers[i].answer
		if !sameAnswer(shown, p.review()) && !(p.text != "" && !p.q.GetMultiSelect() && sameAnswer(shown, p.typed())) {
			return notConfirmed("the review shows %q for %q", shown, p.q.GetQuestion())
		}
	}
	switch r.cursor {
	case 0:
	case 1:
		if err := d.Keys(ctx, "up"); err != nil {
			return err
		}
		if _, err := awaitForm(ctx, d, func(g *form) bool { return g != nil && g.review != nil && g.review.cursor == 0 }); err != nil {
			return err
		}
	default:
		return notConfirmed("cannot tell where the cursor is on the review")
	}
	if err := d.Keys(ctx, "enter"); err != nil {
		return err
	}
	_, err = awaitForm(ctx, d, func(g *form) bool { return g == nil })
	return err
}

// goToTab shows tab t (len(tabs): the review) with the arrows.
func goToTab(ctx context.Context, d agent.TypingDriver, t int) (*form, error) {
	f, err := readFormNow(ctx, d)
	if err != nil {
		return nil, err
	}
	for n := 0; ; n++ {
		switch {
		case f == nil:
			return nil, notConfirmed("the question form went away")
		case f.active < 0:
			return nil, notConfirmed("cannot tell which question shows")
		case f.typing():
			return nil, screen.ErrTyping
		case f.active == t:
			return f, nil
		case n > len(f.tabs)+2:
			return nil, notConfirmed("question %d does not come up", t+1)
		}
		if f.other && f.cursor == len(f.options)-1 {
			// The arrows would move in the words: off the row first.
			if f, err = moveTo(ctx, d, f, len(f.options)-2); err != nil {
				return nil, err
			}
			continue
		}
		key, was := "right", f.active
		if f.active > t {
			key = "left"
		}
		if err := d.Keys(ctx, key); err != nil {
			return nil, err
		}
		if f, err = awaitForm(ctx, d, func(g *form) bool { return g != nil && g.active >= 0 && g.active != was }); err != nil {
			return nil, err
		}
	}
}

// lastLabel is what the free-text row holds, wrapped lines and all.
func lastLabel(f *form) string {
	o := f.options[len(f.options)-1]
	return o.label + o.detail
}

// typing reports someone writing in the form on the computer: notes open,
// or words in "Type something." under the cursor.
func (f *form) typing() bool {
	if f.notes.open {
		return true
	}
	return f.other && f.cursor == len(f.options)-1 && f.options[f.cursor].label != ""
}

// row places a cursor among the rows top to bottom: the options, the
// Submit row of multiple choice, "Chat about this".
func (f *form) row(c int) int {
	switch c {
	case cursorSubmit:
		return len(f.options)
	case cursorChat:
		if f.multi {
			return len(f.options) + 1
		}
		return len(f.options)
	}
	return c
}

// moveTo moves the cursor to an option (or cursorSubmit) a row at a time.
func moveTo(ctx context.Context, d agent.TypingDriver, f *form, target int) (*form, error) {
	var err error
	for n := 0; ; n++ {
		if f.cursor == cursorUnknown {
			return nil, notConfirmed("cannot tell where the cursor is")
		}
		if f.notes.open {
			return nil, screen.ErrTyping
		}
		at, want := f.row(f.cursor), f.row(target)
		if at == want {
			return f, nil
		}
		if n > 2*len(f.options)+4 {
			return nil, notConfirmed("the cursor does not get to option %d", target+1)
		}
		key, was, tab := "down", f.cursor, f.active
		if at > want {
			key = "up"
		}
		if err := d.Keys(ctx, key); err != nil {
			return nil, err
		}
		if f, err = awaitForm(ctx, d, func(g *form) bool { return g != nil && g.active == tab && g.cursor != was }); err != nil {
			return nil, err
		}
	}
}

// readFormNow reads the form off the screen once; nil if it is not there.
func readFormNow(ctx context.Context, d agent.Driver) (*form, error) {
	ansi, err := d.Screen(ctx)
	if err != nil {
		return nil, err
	}
	lines, texts := screenRows(ansi)
	return readForm(lines, texts, findInputBox(texts)), nil
}

// awaitForm reads the screen until ok holds (ok gets nil when the form is
// gone), for a few seconds at most. A form gone must stay gone on a second
// read: a screen caught mid-redraw does not count.
func awaitForm(ctx context.Context, d agent.Driver, ok func(*form) bool) (*form, error) {
	deadline := time.Now().Add(agent.ScreenWait)
	gone := 0
	for {
		f, err := readFormNow(ctx, d)
		if err != nil {
			return nil, err
		}
		if ok(f) {
			if f != nil {
				return f, nil
			}
			if gone++; gone >= 2 {
				return nil, nil
			}
		} else {
			gone = 0
		}
		if time.Now().After(deadline) {
			return nil, notConfirmed("the form did not change as it should")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(agent.ScreenPoll):
		}
	}
}

func notConfirmed(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{agent.ErrNotConfirmed}, args...)...)
}

func sameText(a, b string) bool { return screen.SameWords(a, b) }

// sameLabel also takes a label the screen cut short.
func sameLabel(shown, label string) bool {
	if sameText(shown, label) {
		return true
	}
	cut, ok := strings.CutSuffix(shown, "…")
	return ok && squash(cut) != "" && strings.HasPrefix(squash(label), squash(cut))
}

// sameAnswer compares a review's answer with the expected one; the parts
// of a multiple choice in any order.
func sameAnswer(shown, want string) bool {
	if sameText(shown, want) {
		return true
	}
	split := func(s string) []string {
		var out []string
		for _, p := range strings.Split(s, ",") {
			out = append(out, squash(p))
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(split(shown), split(want))
}

// squash keeps what sameText compares.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '*' || r == '`' {
			return -1
		}
		return r
	}, s)
}

// oneLine keeps words on one line: Enter in the form would answer.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
