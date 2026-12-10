package codex

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var (
	// "› 1. Yes, proceed (y)", "  › 2. hello   Use hello.": "›" marks the
	// cursor.
	optionRe = regexp.MustCompile(`^\s*(›\s*)?(\d+)\.\s+(.*\S)\s*$`)
	// Shortcut hints after option labels: "Yes, proceed (y)".
	hotkeyRe = regexp.MustCompile(`\s+\((?:[a-z]|esc)\)$`)
	// A wide gap before an option's description column.
	gapRe = regexp.MustCompile(`\S(\s{2,})\S`)
)

// ParseScreen reads a Codex screen in ANSI format (pane.read "ansi",
// "visible"). Codex draws dialogs and the input box on a shaded
// background, which tells them apart from the conversation above.
func ParseScreen(ansi string) *screen.State {
	return parseScreen(ansi, false)
}

func parseScreen(ansi string, footerMode bool) *screen.State {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	st := &screen.State{PermissionMode: shownPreset(texts)}
	d, editor := findDialog(lines, texts, footerMode)
	if d != nil {
		st.Dialog = d
		return st
	}
	if editor {
		// Codex's editor for its async questions holds the keyboard; the
		// questions are cards from the transcript (asks.go).
		return st
	}
	if at := findInput(lines, texts); at >= 0 {
		st.InputVisible = true
		st.Draft, st.DraftLines = readDraft(lines, texts, at)
	}
	return st
}

func shaded(l screen.Line) bool {
	return len(l.Spans) > 0 && l.Spans[0].BG != ""
}

// findDialog looks for numbered options on the shaded panel at the bottom
// of the screen, one marked with "›", or for a question that takes typed
// words only. editor is true for the editor of Codex's async questions,
// which is not a dialog.
func findDialog(lines []screen.Line, texts []string, footerMode bool) (d *screen.Dialog, editor bool) {
	// The panel sits at the bottom of what is drawn; rows below may be empty.
	end := len(texts) - 1
	for end >= 0 && strings.TrimSpace(texts[end]) == "" && !shaded(lines[end]) {
		end--
	}
	option := func(i int) bool { return shaded(lines[i]) && optionRe.MatchString(texts[i]) }
	// A long option wraps onto lines indented under its label.
	wrapped := func(i int) bool {
		t := texts[i]
		return shaded(lines[i]) && !optionRe.MatchString(t) && strings.TrimSpace(t) != "" &&
			len(t)-len(strings.TrimLeft(t, " ")) >= 4
	}
	last := -1
	for i := end; i >= 0 && i >= end-16; i-- {
		if option(i) {
			last = i
			break
		}
	}
	if last < 0 {
		if footerMode {
			if approval := unshadedApproval(lines, texts, end); approval != nil {
				return approval, false
			}
		}
		return findFreeform(lines, texts, end), false
	}
	first := last
	for first-1 >= 0 && (option(first-1) || wrapped(first-1)) {
		first--
	}
	for !option(first) {
		first++
	}
	bottom := last
	for bottom+1 <= end && wrapped(bottom+1) {
		bottom++
	}
	d = &screen.Dialog{Numbered: true, Cursor: -1}
	var firsts []string
	var more [][]string
	for i := first; i <= bottom; i++ {
		m := optionRe.FindStringSubmatch(texts[i])
		if m == nil || !shaded(lines[i]) {
			more[len(more)-1] = append(more[len(more)-1], strings.TrimSpace(texts[i]))
			continue
		}
		if m[1] != "" {
			d.Cursor = len(d.Options)
		}
		d.Options = append(d.Options, screen.DialogOption{Key: m[2], Label: m[3]})
		firsts = append(firsts, texts[i])
		more = append(more, nil)
	}
	splitColumns(d.Options, firsts)
	for i := range d.Options {
		o := &d.Options[i]
		if len(more[i]) > 0 {
			if rest := strings.Join(more[i], " "); o.Detail != "" {
				o.Detail += " " + rest
			} else {
				o.Label += " " + rest
			}
		}
		o.Label = hotkeyRe.ReplaceAllString(o.Label, "")
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil, false
	}
	top := first
	for top-1 >= 0 && shaded(lines[top-1]) {
		top--
	}
	body := texts[top:first]
	if asyncEditor(body) {
		return nil, true
	}
	d.Question, d.Header, d.Detail = describe(body)
	if !readAsk(d, body, lines[bottom+1:end+1], texts[bottom+1:end+1]) {
		d.Approval = readApproval(d, body, editsAbove(lines, texts, top))
	}
	d.Rev = d.ComputeRev()
	return d, false
}

// Some Codex themes draw an approval with reverse video on the selected
// option and no panel background. Require both the approval title and the
// key hint before reading those unshaded rows.
func unshadedApproval(lines []screen.Line, texts []string, end int) *screen.Dialog {
	if end < 0 || strings.TrimSpace(texts[end]) != "Press enter to confirm or esc to cancel" {
		return nil
	}
	top := -1
	for i := end - 1; i >= 0 && end-i <= 40 && top < 0; i-- {
		for _, title := range approvalTitles {
			if title.re.MatchString(strings.TrimSpace(texts[i])) && slices.ContainsFunc(lines[i].Spans, func(span screen.Span) bool {
				return span.Bold && strings.TrimSpace(span.Text) != ""
			}) {
				top = i
				break
			}
		}
	}
	if top < 0 || len(lines[top].Spans) == 0 {
		return nil
	}
	d := &screen.Dialog{Numbered: true, Cursor: -1}
	first := -1
	for i := top + 1; i < end; i++ {
		match := optionRe.FindStringSubmatch(texts[i])
		if match == nil {
			continue
		}
		if first < 0 {
			first = i
		}
		if match[1] != "" {
			if d.Cursor >= 0 || len(lines[i].Spans) == 0 || !lines[i].Spans[0].Reverse {
				return nil
			}
			d.Cursor = len(d.Options)
		}
		d.Options = append(d.Options, screen.DialogOption{Key: match[2], Label: hotkeyRe.ReplaceAllString(match[3], "")})
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil
	}
	body := texts[top:first]
	d.Question, d.Header, d.Detail = describe(body)
	d.Approval = readApproval(d, body, editsAbove(lines, texts, top))
	if d.Approval == nil {
		return nil
	}
	d.Rev = d.ComputeRev()
	return d
}

// splitColumns splits option texts into label and description where the
// options have a description column, as Codex's pickers and questions do:
// every option with a wide gap has it at the same column, and at least two
// have one.
func splitColumns(opts []screen.DialogOption, lines []string) {
	col, n := -1, 0
	for i, o := range opts {
		loc := gapRe.FindStringSubmatchIndex(o.Label)
		if loc == nil {
			continue
		}
		at := strings.Index(lines[i], o.Label)
		c := utf8.RuneCountInString(lines[i][:at]) + utf8.RuneCountInString(o.Label[:loc[3]])
		if col >= 0 && c != col {
			return
		}
		col, n = c, n+1
	}
	if n < 2 {
		return
	}
	for i := range opts {
		o := &opts[i]
		if loc := gapRe.FindStringSubmatchIndex(o.Label); loc != nil {
			o.Label, o.Detail = o.Label[:loc[2]], o.Label[loc[3]:]
		}
	}
}

// describe splits the panel text above the options into paragraphs and
// picks the question: the first paragraph if it asks one, otherwise the
// first later paragraph with a question mark, with the first as header.
func describe(body []string) (question, header, detail string) {
	paras := paragraphs(body)
	if len(paras) == 0 {
		return "", "", ""
	}
	if strings.Contains(paras[0], "?") {
		return paras[0], "", strings.Join(paras[1:], "\n")
	}
	header = firstLine(paras[0])
	q := len(paras) - 1
	for i := 1; i < len(paras); i++ {
		if strings.Contains(paras[i], "?") {
			q = i
			break
		}
	}
	var rest []string
	if extra := strings.TrimPrefix(paras[0], header); strings.TrimSpace(extra) != "" {
		rest = append(rest, strings.TrimSpace(extra))
	}
	for i := 1; i < len(paras); i++ {
		if i != q {
			rest = append(rest, paras[i])
		}
	}
	if q == 0 {
		return header, "", strings.Join(rest, "\n")
	}
	return paras[q], header, strings.Join(rest, "\n")
}

// paragraphs splits panel text into paragraphs: blank lines between them,
// long lines wrapped into the next.
func paragraphs(body []string) []string {
	width := 0
	for _, t := range body {
		width = max(width, utf8.RuneCountInString(strings.TrimSpace(t)))
	}
	var paras []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			paras = append(paras, strings.Join(cur, "\n"))
			cur = nil
		}
	}
	wrapped := false
	for _, t := range body {
		t = strings.TrimSpace(t)
		if t == "" {
			flush()
			wrapped = false
			continue
		}
		if wrapped && len(cur) > 0 {
			cur[len(cur)-1] += " " + t
		} else {
			cur = append(cur, t)
		}
		wrapped = width > 40 && utf8.RuneCountInString(t) >= width-12
	}
	flush()
	return paras
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// findInput returns the input box: the last shaded line starting with a
// bold "›" (earlier prompts in the conversation show it dimmed).
func findInput(lines []screen.Line, texts []string) int {
	for i := len(texts) - 1; i >= 0; i-- {
		if !strings.HasPrefix(texts[i], "›") || !shaded(lines[i]) {
			continue
		}
		g := lines[i].Spans[0]
		if g.Bold && !g.Dim {
			return i
		}
	}
	return -1
}

// readDraft returns the typed text: the input line and the shaded lines
// under it, without the dimmed placeholder.
func readDraft(lines []screen.Line, texts []string, at int) (string, int) {
	var parts []string
	for i := at; i < len(lines) && shaded(lines[i]); i++ {
		var b strings.Builder
		for k, sp := range lines[i].Spans {
			text := sp.Text
			if i == at && k == 0 {
				text = strings.TrimPrefix(text, "›")
			}
			if !sp.Dim {
				b.WriteString(text)
			}
		}
		line := strings.TrimRight(b.String(), "  ")
		line = strings.TrimPrefix(line, " ")
		if i > at {
			line = strings.TrimPrefix(line, " ")
		}
		parts = append(parts, line)
	}
	for len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == "" {
		parts = parts[:len(parts)-1]
	}
	draft := strings.Join(parts, "\n")
	if strings.TrimSpace(draft) == "" {
		return "", 0
	}
	return draft, len(parts)
}
