package pi

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// ParseScreen reads a Pi screen in ANSI format (pane.read "ansi",
// "visible"). Pi's editor sits between two rules above the footer; a
// dialog from an extension takes the editor's place:
//
//	────────────
//	 ⚠️ Dangerous command:
//
//	   sudo -n true
//
//	 Allow?
//
//	 → Yes
//	   No
//
//	 ↑↓ navigate  enter select  escape/ctrl+c cancel
//	────────────
//	~/project
func ParseScreen(ansi string) *screen.State {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	st := &screen.State{}
	top, bottom := editorArea(texts)
	if bottom < 0 {
		return st
	}
	if d := findDialog(texts[top+1 : bottom]); d != nil {
		st.Dialog = d
		return st
	}
	st.InputVisible = true
	st.Draft, st.DraftLines = readDraft(lines[top+1 : bottom])
	return st
}

// editorArea finds the last two rules on screen. The footer below them is
// a few lines (directory, usage), so the lower rule is near the bottom.
func editorArea(texts []string) (top, bottom int) {
	bottom = -1
	end := len(texts) - 1
	for end >= 0 && strings.TrimSpace(texts[end]) == "" {
		end--
	}
	for i := end; i >= 0 && i >= end-6; i-- {
		if screen.IsRule(texts[i]) {
			bottom = i
			break
		}
	}
	if bottom < 0 {
		return -1, -1
	}
	for i := bottom - 1; i >= 0 && i >= bottom-60; i-- {
		// While Pi works, the upper rule says so: "── ⠼ Working ───".
		if t := strings.TrimSpace(texts[i]); screen.IsRule(t) || (strings.HasPrefix(t, "── ") && strings.HasSuffix(t, "──")) {
			return i, bottom
		}
	}
	return -1, -1
}

// findDialog reads a select dialog: a run of options, one marked with "→",
// with the prompt in paragraphs above and a key hint below.
func findDialog(area []string) *screen.Dialog {
	cursor := -1
	for i, t := range area {
		if strings.HasPrefix(strings.TrimSpace(t), "→ ") {
			cursor = i
			break
		}
	}
	if cursor < 0 {
		return nil
	}
	first, last := cursor, cursor
	for first-1 >= 0 && strings.TrimSpace(area[first-1]) != "" {
		first--
	}
	for last+1 < len(area) && strings.TrimSpace(area[last+1]) != "" && !isHint(area[last+1]) {
		last++
	}
	d := &screen.Dialog{Cursor: -1}
	for i := first; i <= last; i++ {
		t := strings.TrimSpace(area[i])
		if l, ok := strings.CutPrefix(t, "→ "); ok {
			d.Cursor, t = len(d.Options), strings.TrimSpace(l)
		}
		d.Options = append(d.Options, screen.DialogOption{Key: fmt.Sprintf("o%d", len(d.Options)+1), Label: t})
	}
	if len(d.Options) < 2 {
		return nil
	}
	d.Question, d.Header, d.Detail = describe(area[:first])
	d.Rev = d.ComputeRev()
	return d
}

func isHint(s string) bool {
	return strings.Contains(s, "navigate") && strings.Contains(s, "select")
}

// describe splits the prompt into paragraphs: the question is the last one
// asking something (else the last), the first one is the header.
func describe(body []string) (question, header, detail string) {
	var paras []string
	var cur []string
	for _, t := range append(body, "") {
		t = strings.TrimSpace(t)
		if t == "" {
			if len(cur) > 0 {
				paras = append(paras, strings.Join(cur, "\n"))
				cur = nil
			}
			continue
		}
		cur = append(cur, t)
	}
	if len(paras) == 0 {
		return "", "", ""
	}
	q := len(paras) - 1
	for i := len(paras) - 1; i >= 0; i-- {
		if strings.Contains(paras[i], "?") {
			q = i
			break
		}
	}
	question = paras[q]
	var rest []string
	for i, p := range paras {
		switch {
		case i == q:
		case i == 0:
			header = p
		default:
			rest = append(rest, p)
		}
	}
	detail = strings.Join(rest, "\n")
	if utf8.RuneCountInString(detail) > 2000 {
		detail = string([]rune(detail)[:2000]) + "…"
	}
	return question, header, detail
}

// readDraft returns the editor's text, without the cursor block.
func readDraft(lines []screen.Line) (string, int) {
	var parts []string
	for _, l := range lines {
		var b strings.Builder
		for _, sp := range l.Spans {
			if !sp.Dim {
				b.WriteString(sp.Text)
			}
		}
		parts = append(parts, strings.TrimRight(b.String(), "  "))
	}
	for len(parts) > 0 && strings.TrimSpace(parts[0]) == "" {
		parts = parts[1:]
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
