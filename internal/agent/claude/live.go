package claude

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var (
	// "✶ Vibing… (12s · ↓ 300 tokens)": at work.
	spinnerRe = regexp.MustCompile(`^[✻✶✽✢✳·*]\s+\S.*…`)
	// "✻ Brewed for 10s · done 11:31 PM": the turn is over.
	doneRe = regexp.MustCompile(`^✻\s+\S+ for \d`)
)

// LiveText reads the answer Claude Code is writing: it streams the text on
// screen, but writes it to the transcript only once the block is complete.
// That is the last text block (⏺) above the prompt box, with only the
// spinner below it; a tool call, a finished turn or a prompt there means
// nothing is being written. A block taller than the screen has lost its
// head: what is left continues prev, what was read of it before.
func (Adapter) LiveText(ansi, prev string) string {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	at := findInputBox(texts)
	if at < 2 {
		return ""
	}
	// Above the rule over the prompt. Text wraps at the screen's width (the
	// rule's), or short of a side panel.
	region, width := cutSidePanel(texts[:at-1])
	if width == 0 {
		width = displayWidth(texts[at-1])
	}
	for _, t := range region {
		width = max(width, displayWidth(t))
	}

	i := len(region) - 1
	skipBlank := func() {
		for i >= 0 && strings.TrimSpace(region[i]) == "" {
			i--
		}
	}
	skipBlank()
	// The spinner, perhaps wrapped or with a tip under it.
	for k := i; k >= 0 && k >= i-2; k-- {
		if spinnerRe.MatchString(region[k]) {
			i = k - 1
			skipBlank()
			break
		}
	}
	// Up through the block to its head.
	end := i
	for ; i >= 0; i-- {
		t := region[i]
		switch {
		case strings.HasPrefix(t, "⏺"):
			head := strings.TrimSpace(strings.TrimPrefix(t, "⏺"))
			if head == "" || isToolHead(head) {
				return ""
			}
			body := append([]string{"  " + head}, region[i+1:end+1]...)
			return unwrap(body, width)
		case strings.HasPrefix(strings.TrimSpace(t), "⎿"):
			return "" // a tool call and its result
		case t == "" || strings.HasPrefix(t, "  "):
			// Part of the block: indented text, or a blank between paragraphs.
		default:
			return "" // a prompt, the end of a turn, a notice
		}
	}
	// Indented lines up to the top: the rest of a block whose head
	// scrolled off. The screen is all there is while Claude Code writes;
	// it puts the conversation back into the scrollback afterwards.
	return continueText(prev, unwrap(region[:end+1], width))
}

// isToolHead tells a tool call ("Bash(ls -la)") from words.
func isToolHead(head string) bool {
	if doneRe.MatchString(head) {
		return true
	}
	name, _, ok := strings.Cut(head, "(")
	return ok && name != "" && !strings.ContainsFunc(name, unicode.IsSpace)
}

// cutSidePanel drops a panel to the right of the conversation: a column
// of "│" (in terminal columns) that most lines share. It returns the width
// left for the conversation, or 0 when there is no panel.
func cutSidePanel(texts []string) ([]string, int) {
	cols := map[int]int{}
	n := 0
	for _, t := range texts {
		if strings.TrimSpace(t) == "" {
			continue
		}
		n++
		if c, _ := barColumn(t); c > 0 {
			cols[c]++
		}
	}
	col, most := -1, 0
	for c, k := range cols {
		if k > most {
			col, most = c, k
		}
	}
	if col < 0 || most*2 < n {
		return texts, 0
	}
	out := make([]string, len(texts))
	for i, t := range texts {
		if c, at := barColumn(t); c == col {
			t = strings.TrimRight(t[:at], "  ")
		}
		out[i] = t
	}
	return out, col - 1
}

// barColumn finds the last "│" of a line: its terminal column and byte
// offset, or -1.
func barColumn(t string) (col, at int) {
	col, at = -1, -1
	w := 0
	for i, r := range t {
		if r == '│' {
			col, at = w, i
		}
		if isWide(r) {
			w += 2
		} else {
			w++
		}
	}
	return col, at
}

func unwrap(lines []string, width int) string { return screen.Unwrap(lines, width) }

func continueText(prev, rest string) string { return screen.ContinueText(prev, rest) }

func displayWidth(s string) int { return screen.Width(s) }

func isWide(r rune) bool { return screen.IsWide(r) }
