package screen

import "strings"

// Reading words off a terminal: agents stream an answer on screen before
// their transcript has it (docs/protocol.md §6.4).

// continueKey is how much of the screen's part of a block must be found
// in what was read before.
const continueKey = 24

// ContinueText joins the rest of a block, as the screen shows it, to what
// was read of the block before, from where the screen's part starts in
// it; "" if they do not overlap (say, the output of a tool).
func ContinueText(prev, rest string) string {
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

// Unwrap joins lines the terminal wrapped, keeping the breaks that were in
// the text; each line's two-space indent goes. Agents wrap at spaces, so a
// line was wrapped if the next line's first word would not have fit on
// it; only a word longer than a line is cut where the line ends.
func Unwrap(lines []string, width int) string {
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
			case Width(prev)+1+Width(first) <= width:
				b.WriteString("\n")
			case cut(prev, last, rest, width):
				t = rest
			case IsWide(lastRune(prev)) && IsWide(firstRune(rest)) && !strings.HasPrefix(t, " "):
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
	if Width(prev) < width-2 || Width(last)+Width(first) <= width-2 {
		return false
	}
	// A word as wide as the line may just have fit it. Chinese puts spaces
	// around Latin words, so a word in the other script is a new one.
	whole := Width(last) >= width-3
	return !whole || IsWide(lastRune(prev)) == IsWide(firstRune(rest))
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

// Width counts terminal columns: East Asian wide characters take two.
func Width(s string) int {
	w := 0
	for _, r := range s {
		if IsWide(r) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func IsWide(r rune) bool {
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
