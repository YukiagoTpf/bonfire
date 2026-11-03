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
	footerRe   = regexp.MustCompile(`Esc to cancel|Enter to confirm|Enter to select`)
)

// ParseScreen reads an ANSI screen (pane.read format "ansi", source
// "visible"). Plain text works too, but then every prompt-box text counts as
// a draft because gray suggestions cannot be told apart.
func ParseScreen(ansi string) *screen.State {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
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
	if d := findNumbered(texts, inputAt); d != nil {
		return d
	}
	return findList(texts, inputAt)
}

func findNumbered(texts []string, inputAt int) *screen.Dialog {
	// The last numbered option on screen, below the prompt box.
	last := -1
	for i := len(texts) - 1; i > inputAt && i >= len(texts)-40; i-- {
		if optionRe.MatchString(texts[i]) {
			last = i
			break
		}
	}
	if last < 0 {
		return nil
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
	for i := first; i <= last+3 && i < len(texts); i++ {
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
			if strings.Contains(t, "❯") {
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
	footer := -1
	for i := len(texts) - 1; i > inputAt && i >= len(texts)-6; i-- {
		if footerRe.MatchString(texts[i]) {
			footer = i
			break
		}
	}
	if footer < 0 {
		return nil
	}
	end := footer - 1
	for end > inputAt && strings.TrimSpace(texts[end]) == "" {
		end--
	}
	first := end
	for first-1 > inputAt && strings.TrimSpace(texts[first-1]) != "" && !screen.IsRule(texts[first-1]) {
		first--
	}
	d := &screen.Dialog{Cursor: -1}
	for i := first; i <= end; i++ {
		t := strings.TrimSpace(texts[i])
		if strings.HasPrefix(t, "❯") {
			d.Cursor = len(d.Options)
			t = strings.TrimSpace(strings.TrimPrefix(t, "❯"))
		}
		label, detail := splitDetail(t)
		d.Options = append(d.Options, screen.DialogOption{Key: fmt.Sprintf("o%d", len(d.Options)+1), Label: label, Detail: detail, Kind: optionKind(label)})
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
