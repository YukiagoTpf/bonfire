package codex

import (
	"regexp"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var (
	// "• Working (2s • esc to interrupt)": at work.
	workingRe = regexp.MustCompile(`esc to interrupt\)\s*$`)
	// "Worked for 7s • 18:21", "└ Tip: …": the turn is over.
	turnOverRe = regexp.MustCompile(`^\s*(?:─+\s*)?Worked for \d|^\s*└ `)
)

// LiveText reads the answer Codex is writing: it streams the text on
// screen, and writes it to its rollout once the message is complete. That
// is the last block above the prompt box whose bullet is dim, with plain
// words after it; a tool call has a bold verb ("• Ran …", "• Searched the
// web …"), and Codex's own notes ("• Model changed …") are plain too, so
// they are told by their words. A block taller than the screen has lost its head: what
// is left continues prev, what was read of it before.
func (*Adapter) LiveText(ansi, prev string) string {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	at := findInput(lines, texts)
	if at < 1 {
		return ""
	}
	// The prompt box is shaded across the screen: its width is the text's.
	width := screen.Width(strings.TrimRight(lines[at].Text(), "\n"))

	i := at - 1
	skipBlank := func() {
		for i >= 0 && strings.TrimSpace(texts[i]) == "" {
			i--
		}
	}
	skipBlank()
	if i >= 0 && strings.HasPrefix(texts[i], "•") && workingRe.MatchString(texts[i]) {
		i--
		skipBlank()
	}
	end := i
	for ; i >= 0; i-- {
		t := texts[i]
		switch {
		case turnOverRe.MatchString(t):
			return ""
		case strings.HasPrefix(t, "•"):
			head := strings.TrimSpace(strings.TrimPrefix(t, "•"))
			if !answerHead(lines[i]) || head == "" || changedRe.MatchString(t) || requestedRe.MatchString(t) {
				return ""
			}
			body := append([]string{"  " + head}, texts[i+1:end+1]...)
			return screen.Unwrap(body, width)
		case t == "" || strings.HasPrefix(t, "  "):
			// Part of the block: indented text, or a blank between paragraphs.
		default:
			return "" // a prompt, an error, a notice
		}
	}
	return screen.ContinueText(prev, screen.Unwrap(texts[:end+1], width))
}

// answerHead tells an answer's first line (a dim bullet, plain words)
// from a tool call's (a bold bullet, or a bold verb).
func answerHead(l screen.Line) bool {
	if len(l.Spans) == 0 || !l.Spans[0].Dim || l.Spans[0].Bold {
		return false
	}
	for _, s := range l.Spans[1:] {
		if strings.TrimSpace(s.Text) != "" {
			return !s.Bold
		}
	}
	return false
}
