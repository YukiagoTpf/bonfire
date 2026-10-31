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

// continueKey is how much of the screen's part of a block must be found
// in what was read before.
const continueKey = 24

// continueText joins the rest of a block, as the screen shows it, to what
// was read of the block before, from where the screen's part starts in
// it; "" if they do not overlap (say, the output of a tool).
func continueText(prev, rest string) string {
	if prev == "" || rest == "" {
		return ""
	}
	key := rest
	if r := []rune(rest); len(r) > continueKey {
		key = string(r[:continueKey])
	}
	at := strings.LastIndex(prev, key)
	if at < 0 {
		return ""
	}
	return prev[:at] + rest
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

// unwrap joins lines the terminal wrapped, keeping the breaks that were in
// the text. Claude Code wraps at spaces, so a line was wrapped if the next
// line's first word would not have fit on it; only a word longer than a
// line is cut where the line ends.
func unwrap(lines []string, width int) string {
	var b strings.Builder
	for i, l := range lines {
		t := strings.TrimPrefix(l, "  ")
		if i > 0 {
			prev := lines[i-1]
			rest := strings.TrimLeft(t, " ")
			first := firstWord(rest)
			last := lastWord(prev)
			switch {
			case strings.TrimSpace(prev) == "" || rest == "":
				b.WriteString("\n")
			case displayWidth(prev)+1+displayWidth(first) <= width:
				b.WriteString("\n")
			case cut(prev, last, rest, width):
				t = rest
			case isWide(lastRune(prev)) && isWide(firstRune(rest)) && !strings.HasPrefix(t, " "):
				// Moved down whole, but no space would have been between
				// the two: a break in the text. Unless the line hangs under
				// a list item's: it goes on with the item.
				b.WriteString("\n")
			default:
				// Moved down whole: the break took a space.
				b.WriteString(" ")
				t = rest
			}
		}
		b.WriteString(t)
	}
	return strings.TrimSpace(b.String())
}

// cut reports whether a wrapped line ends in a word cut where the line
// ends, rather than before a word moved down whole. A word longer than a
// line fills it, short of a wide character that did not fit and a space
// left at the start, and runs on.
func cut(prev, last, rest string, width int) bool {
	first := firstWord(rest)
	if displayWidth(prev) < width-2 || displayWidth(last)+displayWidth(first) <= width-2 {
		return false
	}
	// A word as wide as the line may just have fit it. Chinese puts spaces
	// around Latin words, so a word in the other script is a new one.
	whole := displayWidth(last) >= width-3
	return !whole || isWide(lastRune(prev)) == isWide(firstRune(rest))
}

func firstWord(s string) string {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i]
	}
	return s
}

func lastWord(s string) string {
	s = strings.TrimRight(s, " ")
	return s[strings.LastIndexByte(s, ' ')+1:]
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	rs := []rune(strings.TrimRight(s, " "))
	if len(rs) == 0 {
		return 0
	}
	return rs[len(rs)-1]
}

// displayWidth counts terminal columns: East Asian wide characters take two.
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if isWide(r) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func isWide(r rune) bool {
	return r >= 0x1100 && (r <= 0x115F || // Hangul Jamo
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) || // CJK … Yi
		(r >= 0xAC00 && r <= 0xD7A3) || // Hangul syllables
		(r >= 0xF900 && r <= 0xFAFF) || // CJK compatibility ideographs
		(r >= 0xFE30 && r <= 0xFE4F) || // CJK compatibility forms
		(r >= 0xFF00 && r <= 0xFF60) || // fullwidth forms
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) || // emoji
		(r >= 0x20000 && r <= 0x3FFFD))
}
