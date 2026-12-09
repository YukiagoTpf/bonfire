package agy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const writeInLabel = "Write-in..."

var (
	questionHeading = regexp.MustCompile(`^Question ([1-9][0-9]*)/([1-9][0-9]*):\s*(.*)$`)
	optionLine      = regexp.MustCompile(`^(> )?([1-9][0-9]*)\.\s*(.*)$`)
)

type questionForm struct {
	step, total, cursor int
	question            string
	rows                []optionRow
	multi, editor       bool
	draft               string
}

type optionRow struct {
	label   string
	checked string // on/off for options in a multi-select question
	answer  bool   // a value already submitted on an earlier visit
}

func parseQuestionForm(body []string, width int) *questionForm {
	lines := nonempty(body)
	if len(lines) < 3 {
		return nil
	}
	m := questionHeading.FindStringSubmatch(lines[0])
	if m == nil {
		return nil
	}
	step, _ := strconv.Atoi(m[1])
	total, _ := strconv.Atoi(m[2])
	if total > maxQuestions || step > total {
		return nil
	}
	f := &questionForm{step: step - 1, total: total, cursor: -1}
	lines = lines[1:]
	start := 0
	for start < len(lines) && !optionLine.MatchString(lines[start]) {
		start++
	}
	f.question = strings.TrimSpace(strings.Join(append([]string{m[3]}, lines[:start]...), " "))
	if !validLabel(f.question) {
		return nil
	}
	lines = lines[start:]
	for i, line := range lines {
		switch {
		case line == "Your answer:":
			return f.finishEditor(lines[i+1:])
		case strings.HasPrefix(line, "↑/↓ Navigate"):
			return f.finishMenu(strings.Join(lines[i:], " "), width)
		}
		if !appendOption(&f.rows, &f.cursor, line, maxChoices+1, true) {
			return nil
		}
	}
	return nil
}

func appendOption(rows *[]optionRow, cursor *int, line string, limit int, joinCJK bool) bool {
	i := len(*rows)
	m := optionLine.FindStringSubmatch(line)
	if m == nil {
		if i == 0 || strings.HasPrefix(line, ">") {
			return false
		}
		last := &(*rows)[i-1]
		if len(last.label)+len(line)+1 > maxAnswerBytes {
			return false
		}
		separator := " "
		if joinCJK && cjkWrap(last.label, line) {
			separator = ""
		}
		last.label = strings.TrimSpace(last.label + separator + line)
		return true
	}
	if i >= limit || m[2] != strconv.Itoa(i+1) || m[1] != "" && *cursor >= 0 {
		return false
	}
	if m[1] != "" {
		*cursor = i
	}
	row := optionRow{label: m[3]}
	switch {
	case strings.HasPrefix(row.label, "[x] "):
		row.checked, row.label = "on", row.label[4:]
	case strings.HasPrefix(row.label, "[ ] "):
		row.checked, row.label = "off", row.label[4:]
	case strings.HasPrefix(row.label, "✓ "):
		row.answer, row.label = true, strings.TrimPrefix(row.label, "✓ ")
	}
	*rows = append(*rows, row)
	return true
}

// Agy wraps CJK labels between adjacent characters. A Latin marker such
// as "(Recommended)" still takes a space before the continuation.
func cjkWrap(before, after string) bool {
	last, _ := utf8.DecodeLastRuneInString(before)
	first, _ := utf8.DecodeRuneInString(after)
	isCJK := func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana) ||
			screen.IsWide(r) && unicode.IsPunct(r)
	}
	return isCJK(last) && isCJK(first)
}

func (f *questionForm) finishEditor(lines []string) *questionForm {
	want := "enter Submit · esc Back"
	last := f.total > 1 && f.step == f.total-1
	footer := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.HasPrefix(lines[i], "enter Submit") {
			continue
		}
		shown := strings.Join(lines[i:], " ")
		if screen.SameWords(shown, want) || last && screen.SameWords(shown, "enter Submit All · esc Back") {
			footer = i
		}
		break
	}
	if footer == len(lines) || f.cursor != len(f.rows)-1 {
		return nil
	}
	f.editor = true
	f.draft = strings.Join(lines[:footer], " ")
	f.multi = len(f.rows) > 1 && f.rows[0].checked != ""
	return f.valid()
}

func (f *questionForm) finishMenu(footer string, width int) *questionForm {
	f.multi = len(f.rows) > 1 && f.rows[0].checked != "" || strings.Contains(footer, "space Toggle")
	if strings.HasSuffix(footer, "esc Skip") && strings.Contains(footer, "enter ") {
		return f.valid()
	}
	// On narrow panes Agy clips the footer at the right edge, e.g.
	// "space Toggle · enter". Only recognize a clipped prefix of the
	// footer for the observed question, cursor and checkbox state.
	if screen.Width(footer)+4 < width {
		return nil
	}
	parts := []string{"↑/↓ Navigate"}
	if f.step > 0 {
		parts = append(parts, "← Back")
	}
	if f.step+1 < f.total {
		parts = append(parts, "→ Next")
	}
	if f.multi {
		parts = append(parts, "space Toggle")
	}
	enter := "enter Select"
	switch {
	case f.multi && f.cursor == len(f.rows)-1:
		enter = "enter Write-in"
	case f.total > 1 && f.step == f.total-1:
		enter = "enter Submit All"
	case f.multi:
		enter = "enter Submit"
	}
	parts = append(parts, enter, "esc Skip")
	if strings.HasPrefix(strings.Join(parts, " · "), footer) {
		return f.valid()
	}
	return nil
}

func (f *questionForm) valid() *questionForm {
	if f.cursor < 0 || len(f.rows) == 0 {
		return nil
	}
	last := f.rows[len(f.rows)-1]
	if last.checked != "" || !last.answer && !screen.SameWords(last.label, writeInLabel) {
		return nil
	}
	marked := 0
	for i, r := range f.rows {
		if r.answer {
			marked++
		}
		if !validLabel(r.label) || i < len(f.rows)-1 && (r.checked != "") != f.multi {
			return nil
		}
	}
	if marked > 1 || f.editor && last.answer {
		return nil
	}
	return f
}

func (f *questionForm) dialog() *screen.Dialog {
	headers := make([]string, f.total)
	for i := range headers {
		headers[i] = fmt.Sprintf("Question %d/%d", i+1, f.total)
	}
	d := &screen.Dialog{
		Header: headers[f.step], Question: f.question, Cursor: f.cursor, Numbered: true,
		Form: &screen.Form{Headers: headers, Step: f.step, Multi: f.multi},
	}
	for i, r := range f.rows {
		if i == len(f.rows)-1 {
			d.Options = append(d.Options, screen.DialogOption{Key: strconv.Itoa(i + 1), Label: writeInLabel, Kind: "type_something"})
			continue
		}
		d.Options = append(d.Options, screen.DialogOption{Key: strconv.Itoa(i + 1), Label: r.label})
	}
	d.Rev = d.ComputeRev()
	for i := range d.Options {
		d.Options[i].Check = f.rows[i].checked
	}
	return d
}

func nonempty(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}
