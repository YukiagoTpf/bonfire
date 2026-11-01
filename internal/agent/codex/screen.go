package codex

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var (
	optionRe = regexp.MustCompile(`^(›|\s)\s*(\d+)\.\s+(.*\S)\s*$`)
	// Shortcut hints after option labels: "Yes, proceed (y)".
	hotkeyRe = regexp.MustCompile(`\s+\((?:[a-z]|esc)\)$`)
)

// ParseScreen reads a Codex screen in ANSI format (pane.read "ansi",
// "visible"). Codex draws dialogs and the input box on a shaded
// background, which tells them apart from the conversation above.
func ParseScreen(ansi string) *screen.State {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	st := &screen.State{PermissionMode: shownPreset(texts)}
	if d := findDialog(lines, texts); d != nil {
		st.Dialog = d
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
// of the screen, one marked with "›".
func findDialog(lines []screen.Line, texts []string) *screen.Dialog {
	// The panel sits at the bottom of what is drawn; rows below may be empty.
	end := len(texts) - 1
	for end >= 0 && strings.TrimSpace(texts[end]) == "" && !shaded(lines[end]) {
		end--
	}
	last := -1
	for i := end; i >= 0 && i >= end-12; i-- {
		if optionRe.MatchString(texts[i]) && shaded(lines[i]) {
			last = i
			break
		}
	}
	if last < 0 {
		return nil
	}
	first := last
	for first-1 >= 0 && optionRe.MatchString(texts[first-1]) && shaded(lines[first-1]) {
		first--
	}
	d := &screen.Dialog{Numbered: true, Cursor: -1}
	for i := first; i <= last; i++ {
		m := optionRe.FindStringSubmatch(texts[i])
		if m[1] == "›" {
			d.Cursor = len(d.Options)
		}
		d.Options = append(d.Options, screen.DialogOption{Key: m[2], Label: hotkeyRe.ReplaceAllString(m[3], "")})
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil
	}
	top := first
	for top-1 >= 0 && shaded(lines[top-1]) {
		top--
	}
	d.Question, d.Header, d.Detail = describe(texts[top:first])
	d.Rev = d.ComputeRev()
	return d
}

// describe splits the panel text above the options into paragraphs (blank
// lines between them; long lines wrapped into the next) and picks the
// question: the first paragraph if it asks one, otherwise the first later
// paragraph with a question mark, with the first as header.
func describe(body []string) (question, header, detail string) {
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
