package pi

import (
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// LiveText reads the answer Pi is writing: it streams the text on screen,
// and writes the message to its session file once it is complete. The
// answer is plain text, indented a column, between the prompt it answers
// (shaded) and the editor, whose upper rule says "⠼ Working" meanwhile.
// A tool's box is shaded too, and thinking is in italics: below either,
// the answer has not begun. An answer taller than the screen has lost its
// head: what is left continues prev, what was read of it before.
func (*Adapter) LiveText(ansi, prev string) string {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	top, bottom := editorRules(texts)
	if top < 1 {
		return ""
	}
	width := screen.Width(strings.TrimSpace(texts[bottom]))

	i := top - 1
	for i >= 0 && strings.TrimSpace(texts[i]) == "" {
		i--
	}
	end := i
	for ; i >= 0; i-- {
		t := texts[i]
		if strings.TrimSpace(t) == "" {
			continue // a blank between paragraphs
		}
		if shadedLine(lines[i]) || thinkingLine(lines[i]) {
			break // the prompt, a tool, thinking: the answer starts below
		}
		if !strings.HasPrefix(t, " ") {
			return ""
		}
	}
	start := i + 1
	for start <= end && strings.TrimSpace(texts[start]) == "" {
		start++
	}
	if start > end {
		return ""
	}
	// Pi indents a column; Unwrap takes two.
	body := make([]string, 0, end-start+1)
	for _, t := range texts[start : end+1] {
		if t != "" {
			t = " " + t
		}
		body = append(body, t)
	}
	text := screen.Unwrap(body, width+1)
	if i < 0 {
		return screen.ContinueText(prev, text)
	}
	return text
}

// editorRules finds the editor's rules: the lower one near the bottom, and
// the upper one, which says what Pi is doing while it works
// ("── ⠼ Working ───").
func editorRules(texts []string) (top, bottom int) {
	_, bottom = editorArea(texts)
	if bottom < 0 {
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
	}
	if bottom < 1 {
		return -1, -1
	}
	for i := bottom - 1; i >= 0 && i >= bottom-60; i-- {
		t := strings.TrimSpace(texts[i])
		if strings.HasPrefix(t, "──") && strings.HasSuffix(t, "──") {
			return i, bottom
		}
	}
	return -1, -1
}

func shadedLine(l screen.Line) bool {
	return len(l.Spans) > 0 && l.Spans[0].BG != ""
}

// thinkingLine tells thinking, in italics throughout.
func thinkingLine(l screen.Line) bool {
	words := false
	for _, s := range l.Spans {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		if !s.Italic {
			return false
		}
		words = true
	}
	return words
}
