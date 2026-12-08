package claude

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Claude Code shows AskUserQuestion as a form when no hook takes the
// question (sessions started on the computer; docs/ui-polish.md F17).
// Claude Code 2.1.308:
//
//	──────────────────────────────────────────────
//	←  ☒ 骨架  ☐ 项目  ☐ hub  ✔ Submit  →     a tab per question, the one showing on a
//	                                          colored background; ☒: answered
//	项目按什么认？
//
//	❯ 1. 按 git 仓库
//	     用 remote URL 认同一个项目……          the option's description
//	  2. 按目录名 ✔                           ✔: the answer given on an earlier visit
//	  3. 手动指定
//	  4. Type something.                      words typed here are the answer
//	──────────────────────────────────────────────
//	  5. Chat about this                      drops the question, to talk instead
//
//	Enter to select · Tab/Arrow keys to navigate · Esc to cancel
//
//   - One single-choice question has no tab bar, only " ☐ 入口", and Enter
//     answers it at once.
//   - Single choice with previews: the labels on the left, the preview of the
//     option under the cursor boxed on the right of the same rows. No
//     descriptions and no "Type something."; under the box "Notes: press n
//     to add notes" (n writes a note that goes with the answer), and "Chat
//     about this" has no number.
//   - Multiple choice: "[ ]" and "[✔]", "Type something" without the period
//     (typing checks it), then an unnumbered "Submit" row that ends the
//     question. Previews are not drawn.
//   - With a Submit tab, the last question leads to the review: "Review your
//     answers", each question and its answer ("⚠ You have not answered all
//     questions" if not), then "❯ 1. Submit answers  2. Cancel".
//
// Enter on an option answers it and goes on to the next tab; the arrows,
// left and right, move between tabs.

var (
	tabBarRe = regexp.MustCompile(`^←\s.*✔ Submit\s*→?$`)
	// The lone tab of one single-choice question.
	oneTabRe  = regexp.MustCompile(`^[☐☒] \S`)
	tabGapRe  = regexp.MustCompile(`\s{2,}`)
	previewRe = regexp.MustCompile(`\s{2,}[┌│└├]`)
)

// Where the cursor may be besides the numbered options.
const (
	cursorUnknown = -1
	cursorSubmit  = -2 // the "Submit" row of a multiple-choice question
	cursorChat    = -3 // "Chat about this"
)

const (
	reviewTitle = "Review your answers"
	submitLabel = "Submit answers"
)

// form is what the screen shows of Claude's question form.
type form struct {
	tabs []formTab
	// The tab showing: an index into tabs, len(tabs) on the review; -1 if
	// it cannot be told.
	active int
	// The tab bar ends with a Submit tab: the form ends with the review.
	submitTab bool
	review    *formReview

	question string
	// The numbered options; the free-text row is the last when the form
	// has one (other).
	options []formOption
	other   bool
	// Index into options of the row under ❯, or a cursor* constant.
	cursor  int
	multi   bool
	preview bool
	notes   formNotes
}

type formTab struct {
	header   string
	answered bool
}

type formOption struct {
	// As shown, without the check box and ✔; on the free-text row, the
	// words typed ("" if none).
	label  string
	detail string
	// "on" / "off" for multiple choice.
	check string
	// The answer given on an earlier visit to the tab.
	chosen bool
}

type formNotes struct {
	// The notes field has the keys: n opened it.
	open bool
	text string
}

type formReview struct {
	answers []reviewAnswer
	// Not every question has an answer.
	incomplete bool
	// 0 on "Submit answers", 1 on "Cancel"; -1 if unknown.
	cursor int
}

type reviewAnswer struct{ question, answer string }

// readForm reads the question form off a screen, below any prompt box at
// inputAt; nil if it is not there.
func readForm(lines []screen.Line, texts []string, inputAt int) *form {
	// The form starts right below a solid rule with its tab bar (or its lone
	// tab): the last such line on screen.
	top := -1
	for i := len(texts) - 1; i > inputAt+1 && i > 0 && i >= len(texts)-80; i-- {
		t := strings.TrimSpace(texts[i])
		if (tabBarRe.MatchString(t) || oneTabRe.MatchString(t)) && isSolidRule(texts[i-1]) {
			top = i
			break
		}
	}
	if top < 0 {
		return nil
	}
	f := &form{active: -1, cursor: cursorUnknown}
	if !f.readTabs(lines[top], texts[top]) {
		return nil
	}
	i := top + 1
	for i < len(texts) && strings.TrimSpace(texts[i]) == "" {
		i++
	}
	if i < len(texts) && strings.TrimSpace(texts[i]) == reviewTitle {
		if !f.readReview(texts, i+1) {
			return nil
		}
		f.active = len(f.tabs)
		return f
	}
	if !f.readQuestion(lines, texts, i) {
		return nil
	}
	return f
}

// readTabs reads the tab bar, or the lone tab.
func (f *form) readTabs(l screen.Line, text string) bool {
	t := strings.TrimSpace(text)
	f.submitTab = tabBarRe.MatchString(t)
	// The tab showing is on a colored background.
	showing := ""
	for _, sp := range l.Spans {
		if sp.BG != "" && strings.TrimSpace(sp.Text) != "" {
			showing = strings.TrimSpace(sp.Text)
		}
	}
	for _, tok := range tabGapRe.Split(t, -1) {
		tok = strings.TrimSpace(tok)
		switch {
		case strings.HasPrefix(tok, "☐ "), strings.HasPrefix(tok, "☒ "):
			if tok == showing {
				f.active = len(f.tabs)
			}
			f.tabs = append(f.tabs, formTab{header: strings.TrimSpace(tok[len("☐ "):]), answered: strings.HasPrefix(tok, "☒")})
		case tok == "✔ Submit" && tok == showing:
			f.active = -2 // set below, once the tabs are counted
		}
	}
	if f.active == -2 {
		f.active = len(f.tabs)
	}
	if !f.submitTab {
		if len(f.tabs) != 1 {
			return false
		}
		f.active = 0
	}
	return len(f.tabs) > 0
}

// readQuestion reads a question tab from its first line on: the question,
// the options, and what lies below the rule.
func (f *form) readQuestion(lines []screen.Line, texts []string, i int) bool {
	for ; i < len(texts) && !optionRe.MatchString(clipPreview(texts[i])); i++ {
		if t := strings.TrimSpace(texts[i]); t != "" {
			if isSolidRule(t) {
				return false
			}
			f.question = joinFormLine(f.question, formQuestionText(t))
		}
	}
	indent, notesAt := 0, -1
	for ; i < len(texts) && !isSolidRule(texts[i]); i++ {
		raw := texts[i]
		left := clipPreview(raw)
		if left != raw {
			f.preview = true
		}
		t := strings.TrimSpace(left)
		if t == "" {
			continue
		}
		if notesAt >= 0 {
			if leadingSpaces(left) <= notesAt {
				return false
			}
			f.notes.text = joinFormLine(f.notes.text, t)
			continue
		}
		if m := optionRe.FindStringSubmatch(left); m != nil && (len(f.options) == 0 || numberColumn(left) == indent) {
			n, err := strconv.Atoi(m[2])
			if err != nil || n != len(f.options)+1 {
				return false
			}
			o := formOption{}
			label := m[3]
			if c := checkboxRe.FindStringSubmatch(label); c != nil {
				f.multi = true
				o.check, label = "off", c[2]
				if c[1] != " " {
					o.check = "on"
				}
			}
			o.label = strings.TrimSpace(label)
			if strings.HasPrefix(t, "❯") {
				if f.cursor != cursorUnknown {
					return false
				}
				f.cursor = len(f.options)
			}
			f.options = append(f.options, o)
			indent = numberColumn(left)
			continue
		}
		if rest, ok := strings.CutPrefix(t, "Notes:"); ok && f.preview && leadingSpaces(left) > indent {
			f.notes = readNotes(lines[i], strings.TrimSpace(rest))
			notesAt = leadingSpaces(left)
			continue
		}
		if strings.TrimSpace(strings.TrimPrefix(t, "❯")) == "Submit" && f.multi {
			if strings.HasPrefix(t, "❯") {
				f.cursor = cursorSubmit
			}
			continue
		}
		if len(f.options) > 0 && leadingSpaces(left) > indent {
			o := &f.options[len(f.options)-1]
			o.detail = joinFormLine(o.detail, t)
		}
	}
	// Below the rule: "Chat about this", then the footer.
	footer := false
	for ; i < len(texts); i++ {
		t := strings.TrimSpace(texts[i])
		if strings.Contains(t, "Chat about this") && strings.HasPrefix(t, "❯") {
			f.cursor = cursorChat
		}
		if strings.Contains(t, "Esc to cancel") {
			footer = true
		}
	}
	if !footer || len(f.options) == 0 || f.preview && f.multi {
		return false
	}
	for i := range f.options {
		o := &f.options[i]
		if f.preview && o.detail != "" {
			// The preview replaces descriptions, so indented rows belong to
			// the label. Join them before looking for the answered mark.
			o.label = joinFormLine(o.label, o.detail)
			o.detail = ""
		}
		if l, ok := strings.CutSuffix(o.label, " ✔"); ok {
			o.label, o.chosen = l, true
		}
	}
	// Without previews the last option takes typed words.
	if !f.preview {
		f.other = true
		o := &f.options[len(f.options)-1]
		if isTypeSomething(o.label) {
			o.label = ""
		}
	}
	return true
}

// readNotes reads the notes line of a question with previews.
func readNotes(l screen.Line, text string) formNotes {
	for _, sp := range l.Spans {
		part := strings.TrimSpace(sp.Text)
		if part == "" || !strings.Contains(text, part) {
			continue
		}
		if sp.Dim && part == text && text == "Add notes on this design…" {
			return formNotes{open: true}
		}
		// Claude shows both the idle hint and closed notes in italics.
		if sp.Italic {
			if text == "press n to add notes" {
				return formNotes{}
			}
			return formNotes{text: text}
		}
	}
	return formNotes{open: true, text: text}
}

func (f *form) readReview(texts []string, i int) bool {
	r := &formReview{cursor: -1}
	// Long questions and answers wrap onto indented lines.
	in := ""
	submit := false
	for ; i < len(texts); i++ {
		t := formQuestionText(texts[i])
		switch {
		case t == "":
			in = ""
		case strings.HasPrefix(t, "⚠"):
			r.incomplete = true
		case strings.HasPrefix(t, "● "):
			r.answers = append(r.answers, reviewAnswer{question: strings.TrimSpace(strings.TrimPrefix(t, "● "))})
			in = "q"
		case strings.HasPrefix(t, "→ ") && len(r.answers) > 0:
			r.answers[len(r.answers)-1].answer = strings.TrimSpace(strings.TrimPrefix(t, "→ "))
			in = "a"
		case optionRe.MatchString(t):
			m := optionRe.FindStringSubmatch(t)
			n, _ := strconv.Atoi(m[2])
			if m[3] == submitLabel {
				submit = true
			}
			if strings.HasPrefix(t, "❯") {
				r.cursor = n - 1
			}
			in = ""
		case in == "q":
			a := &r.answers[len(r.answers)-1]
			a.question = joinFormLine(a.question, t)
		case in == "a":
			a := &r.answers[len(r.answers)-1]
			a.answer = joinFormLine(a.answer, t)
		}
	}
	if !submit {
		return false
	}
	f.review = r
	return true
}

// Claude 2.1.325 marks each row of the question with a left quote bar,
// including the question in a review. Older forms print the text directly.
func formQuestionText(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "│ "))
}

// These are already known to be rows of the same field. A soft wrap
// between two CJK characters does not stand for a space.
func joinFormLine(prev, next string) string {
	if prev == "" {
		return next
	}
	last, _ := utf8.DecodeLastRuneInString(prev)
	first, _ := utf8.DecodeRuneInString(next)
	if screen.IsWide(last) && screen.IsWide(first) {
		return prev + next
	}
	return prev + " " + next
}

// clipPreview cuts a row where the preview box on its right starts.
func clipPreview(s string) string {
	if loc := previewRe.FindStringIndex(s); loc != nil {
		return strings.TrimRight(s[:loc[0]], " ")
	}
	if t := strings.TrimSpace(s); t != "" && strings.ContainsRune("┌│└├", []rune(t)[0]) {
		return "" // a row of the box only
	}
	return s
}

func isTypeSomething(label string) bool {
	return strings.TrimSuffix(label, ".") == "Type something"
}

// dialog describes the form for a card read off the screen: the tab
// showing, or the review.
func (f *form) dialog() *screen.Dialog {
	d := &screen.Dialog{Numbered: true, Cursor: -1, Form: &screen.Form{Step: f.active, Multi: f.multi, Preview: f.preview}}
	for _, t := range f.tabs {
		d.Form.Headers = append(d.Form.Headers, t.header)
	}
	if f.review != nil {
		d.Question = "Ready to submit your answers?"
		var lines []string
		for _, a := range f.review.answers {
			lines = append(lines, a.question+" → "+a.answer)
		}
		d.Detail = strings.Join(lines, "\n")
		d.Options = []screen.DialogOption{{Key: "1", Label: submitLabel}, {Key: "2", Label: "Cancel"}}
		d.Cursor = f.review.cursor
		d.Rev = d.ComputeRev()
		return d
	}
	if f.active >= 0 && f.active < len(f.tabs) {
		d.Header = f.tabs[f.active].header
	}
	d.Question = f.question
	for i, o := range f.options {
		opt := screen.DialogOption{Key: strconv.Itoa(i + 1), Label: o.label, Detail: o.detail, Check: o.check}
		if f.other && i == len(f.options)-1 {
			opt.Kind = "type_something"
			if opt.Label == "" {
				opt.Label = "Type something."
			}
		}
		d.Options = append(d.Options, opt)
	}
	if f.cursor >= 0 {
		d.Cursor = f.cursor
	}
	d.Rev = d.ComputeRev()
	return d
}
