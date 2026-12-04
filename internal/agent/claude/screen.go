package claude

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var (
	optionRe   = regexp.MustCompile(`^(\s*)(?:❯\s+)?(\d+)\.\s+(.*\S)\s*$`)
	checkboxRe = regexp.MustCompile(`^\[([ ✔✓x])\]\s*(.*)$`)
	// The plan picker has an editor shortcut in place of the usual footer.
	footerRe = regexp.MustCompile(`^(?:(?:Esc to cancel|Enter to confirm|Enter to select)(?:$| · )|ctrl\+g to edit in \S+ · )`)
)

// ParseScreen reads an ANSI screen (pane.read format "ansi", source
// "visible"). Plain text works too, but then every prompt-box text counts as
// a draft because gray suggestions cannot be told apart.
func ParseScreen(ansi string) *screen.State {
	lines, texts := screenRows(ansi)
	st := &screen.State{PermissionMode: readMode(texts)}
	inputAt := findInputBox(texts)
	if f := readForm(lines, texts, inputAt); f != nil {
		st.Dialog = f.dialog()
		return st
	}
	if d := findDialog(texts, inputAt); d != nil {
		st.Dialog = d
		return st
	}
	if inputAt >= 0 {
		st.InputVisible = true
		st.Draft, st.DraftLines = readDraft(lines, texts, inputAt)
		if st.Draft == "" {
			st.Suggestion = readSuggestion(lines, texts, inputAt)
		}
	}
	return st
}

// Both card discovery and the per-key form driver read the same left pane.
func screenRows(ansi string) ([]screen.Line, []string) {
	lines := screen.Parse(ansi)
	screen.ClipRightPanel(lines)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	return lines, texts
}

// readSuggestion reads the gray text in an empty prompt box: what Claude
// suggests sending next, unless it is a fresh session's example.
func readSuggestion(lines []screen.Line, texts []string, at int) string {
	var parts []string
	for i := at; i < len(texts) && !screen.IsRule(texts[i]); i++ {
		var b strings.Builder
		for _, sp := range lines[i].Spans {
			if sp.Dim {
				b.WriteString(sp.Text)
			}
		}
		if line := strings.TrimSpace(b.String()); line != "" {
			parts = append(parts, line)
		}
	}
	s := strings.Join(parts, "\n")
	if strings.HasPrefix(s, `Try "`) {
		return ""
	}
	return s
}

// findInputBox returns the index of the prompt line ("❯" + no-break space,
// or "!" in bash mode) framed by a rule above, or -1.
func findInputBox(texts []string) int {
	for i := len(texts) - 1; i > 0; i-- {
		t := texts[i]
		if (strings.HasPrefix(t, "❯ ") || t == "❯" || strings.HasPrefix(t, "! ")) && screen.IsRule(texts[i-1]) {
			return i
		}
	}
	return -1
}

func readDraft(lines []screen.Line, texts []string, at int) (string, int) {
	var parts []string
	for i := at; i < len(texts) && !screen.IsRule(texts[i]); i++ {
		var b strings.Builder
		for k, sp := range lines[i].Spans {
			text := sp.Text
			if i == at && k == 0 {
				// Drop the prompt glyph, keep "!" so bash mode shows as a draft.
				text = strings.TrimPrefix(text, "❯")
				text = strings.TrimPrefix(text, " ")
			}
			if !sp.Dim {
				b.WriteString(text)
			}
		}
		line := strings.TrimRight(b.String(), "  ")
		if i > at {
			line = strings.TrimPrefix(line, "  ")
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

// findDialog looks for a selection dialog below any prompt box.
func findDialog(texts []string, inputAt int) *screen.Dialog {
	// A draft can include a cursor glyph, numbered lines and even a footer.
	// A real picker below an editor starts after its closing rule.
	if inputAt >= 0 {
		inputAt++
		for inputAt < len(texts) && !screen.IsRule(texts[inputAt]) {
			inputAt++
		}
	}
	end := previousRow(texts, len(texts))
	if end <= inputAt || !footerRe.MatchString(strings.TrimSpace(texts[end])) {
		return nil
	}
	end = previousRow(texts, end)
	if end <= inputAt {
		return nil
	}
	texts = texts[:end+1]
	if d := findNumbered(texts, inputAt); d != nil {
		return d
	}
	return findList(texts, inputAt)
}

// previousRow finds the previous nonblank row, or -1.
func previousRow(texts []string, before int) int {
	i := before - 1
	for i >= 0 && strings.TrimSpace(texts[i]) == "" {
		i--
	}
	return i
}

func findNumbered(texts []string, inputAt int) *screen.Dialog {
	// Only a single indented hint can separate the last option and footer
	// (the plan picker's "shift+tab to approve with this feedback").
	last := len(texts) - 1
	if !optionRe.MatchString(texts[last]) {
		hint := texts[last]
		last = previousRow(texts, last)
		if last <= inputAt || !optionRe.MatchString(texts[last]) || leadingSpaces(hint) <= numberColumn(texts[last]) {
			return nil
		}
	}
	indent := numberColumn(texts[last])
	// Walk up over options, their indented details, blanks and rules.
	first := last
	for i := last; i > inputAt; i-- {
		t := texts[i]
		if optionRe.MatchString(t) {
			first = i
			continue
		}
		if strings.TrimSpace(t) == "" || screen.IsRule(t) || leadingSpaces(t) > indent {
			continue
		}
		break
	}
	d := &screen.Dialog{Numbered: true, Cursor: -1}
	for i := first; i < len(texts); i++ {
		t := texts[i]
		if m := optionRe.FindStringSubmatch(t); m != nil {
			opt := screen.DialogOption{Key: m[2]}
			opt.Label, opt.Detail = splitDetail(m[3])
			if c := checkboxRe.FindStringSubmatch(opt.Label); c != nil {
				opt.Check, opt.Label = "off", c[2]
				if c[1] != " " {
					opt.Check = "on"
				}
			}
			opt.Kind = optionKind(opt.Label)
			if opt.Kind == "chat" {
				return nil // an incomplete question form
			}
			if strings.HasPrefix(strings.TrimSpace(t), "❯") {
				d.Cursor = len(d.Options)
			}
			d.Options = append(d.Options, opt)
			continue
		}
		isDetail := leadingSpaces(t) > indent && strings.TrimSpace(t) != "" && !screen.IsRule(t)
		if i > last && !isDetail {
			break
		}
		if len(d.Options) > 0 && isDetail {
			o := &d.Options[len(d.Options)-1]
			o.Detail = joinLine(o.Detail, strings.TrimSpace(t))
		}
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil // a numbered list in the output, not a dialog
	}
	d.Question, d.Header, d.Detail = describe(texts, first, inputAt)
	d.Rev = d.ComputeRev()
	return d
}

// findList handles dialogs whose options carry no numbers (the folder trust
// prompt): a block of lines right above a footer, one marked with ❯.
func findList(texts []string, inputAt int) *screen.Dialog {
	end := len(texts) - 1
	first := end
	for first-1 > inputAt && strings.TrimSpace(texts[first-1]) != "" && !screen.IsRule(texts[first-1]) {
		first--
		if end-first >= 10 {
			return nil
		}
	}
	d := &screen.Dialog{Cursor: -1}
	labelCol := -1
	// A continuation can align with the labels on a narrow terminal.
	// The opening rule gives its width even in a plain-text recording.
	width := 0
	for i := first - 1; i > inputAt; i-- {
		if isSolidRule(texts[i]) {
			width = screen.Width(texts[i])
			break
		}
	}
	for i := first; i <= end; i++ {
		row := texts[i]
		t := strings.TrimSpace(row)
		if screen.Width(t) > 80 || optionRe.MatchString(row) || screen.IsRule(t) {
			return nil
		}
		col := leadingSpaces(row)
		if rest, ok := strings.CutPrefix(t, "❯ "); ok {
			if d.Cursor >= 0 {
				return nil
			}
			d.Cursor = len(d.Options)
			col += 2 + leadingSpaces(rest)
			t = strings.TrimSpace(rest)
		} else if i > first && width > 0 {
			word, _, _ := strings.Cut(t, " ")
			if screen.Width(texts[i-1])+1+screen.Width(word) > width {
				return nil
			}
		}
		if t == "" || labelCol >= 0 && col != labelCol {
			return nil // a wrapped description, not another option
		}
		labelCol = col
		label, detail := splitDetail(t)
		kind := optionKind(label)
		if kind == "chat" {
			return nil
		}
		d.Options = append(d.Options, screen.DialogOption{Key: fmt.Sprintf("o%d", len(d.Options)+1), Label: label, Detail: detail, Kind: kind})
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil
	}
	d.Question, d.Header, d.Detail = describe(texts, first, inputAt)
	d.Rev = d.ComputeRev()
	return d
}

// describe finds the question (nearest line above the options, preferring
// one with a question mark), the header (first line after the solid rule
// that opens the dialog) and the detail in between.
func describe(texts []string, optionsStart, inputAt int) (question, header, detail string) {
	// The dialog opens at the nearest solid rule above the options. If only
	// the question sits below it (the plan dialog splits its box in two),
	// the header is above the rule before that.
	top := inputAt + 1
	for i, seen := optionsStart-1, 0; i > inputAt; i-- {
		if isSolidRule(texts[i]) {
			top = i + 1
			if seen > 1 {
				break
			}
			seen = 0
			continue
		}
		if strings.TrimSpace(texts[i]) != "" && !screen.IsRule(texts[i]) {
			seen++
		}
	}
	// Lines without a blank line between them are one paragraph: a sentence
	// too long for one row wraps onto the next.
	var body []string
	var paras []int // where each paragraph starts in body
	for i := top; i < optionsStart; i++ {
		t := strings.TrimSpace(texts[i])
		if t == "" || screen.IsRule(t) {
			continue
		}
		if i == top || strings.TrimSpace(texts[i-1]) == "" || screen.IsRule(texts[i-1]) {
			paras = append(paras, len(body))
		}
		body = append(body, t)
	}
	if len(body) == 0 {
		return "", "", ""
	}
	text := func(p int) string {
		end := len(body)
		if p+1 < len(paras) {
			end = paras[p+1]
		}
		return strings.Join(body[paras[p]:end], " ")
	}
	q := len(paras) - 1
	for p := len(paras) - 1; p >= 0 && p >= len(paras)-4; p-- {
		if strings.Contains(text(p), "?") {
			q = p
			break
		}
	}
	question = text(q)
	if at := paras[q]; at > 0 {
		header = body[0]
		detail = strings.Join(body[1:at], "\n")
	}
	if utf8.RuneCountInString(detail) > 2000 {
		detail = string([]rune(detail)[:2000]) + "…"
	}
	return question, header, detail
}

func optionKind(label string) string {
	l := strings.ToLower(strings.TrimSuffix(label, "."))
	switch {
	case l == "type something" || strings.HasPrefix(l, "type something"):
		return "type_something"
	case l == "chat about this":
		return "chat"
	}
	return ""
}

// splitDetail separates "Label · gray explanation".
func splitDetail(s string) (string, string) {
	if i := strings.Index(s, " · "); i > 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+len(" · "):])
	}
	return strings.TrimSpace(s), ""
}

func numberColumn(s string) int {
	m := optionRe.FindStringSubmatchIndex(s)
	if m == nil {
		return 0
	}
	return utf8.RuneCountInString(s[:m[4]])
}

func leadingSpaces(s string) int {
	return utf8.RuneCountInString(s) - utf8.RuneCountInString(strings.TrimLeft(s, "  "))
}

func isSolidRule(s string) bool {
	return screen.IsRule(s) && !strings.Contains(s, "╌")
}

func joinLine(a, b string) string {
	if a == "" {
		return b
	}
	return a + "\n" + b
}
