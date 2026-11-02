package claude

import (
	"regexp"
	"strings"
)

// Going back to before an earlier message with /rewind (docs/protocol.md
// §6.6). Claude Code 2.1.308 shows a list of the messages, the newest at
// the bottom above "(current)", then a confirmation with numbered options.

func (a *Adapter) RewindCommand() string { return "/rewind" }

func (a *Adapter) RewindSelected(text string) (string, bool) {
	in := false
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "Restore the code and/or conversation"):
			in = true
		case !in:
		case strings.HasPrefix(t, "Enter to continue"):
			return "", true
		default:
			if s, ok := strings.CutPrefix(t, "❯ "); ok {
				return strings.TrimSpace(s), true
			}
		}
	}
	return "", false
}

// RewindMatches compares an entry, the message's first line and cut to
// the screen ("…"), with the message.
func (a *Adapter) RewindMatches(selected, prompt string) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	first, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	sel, want := norm(selected), norm(first)
	if sel == want {
		return true
	}
	cut, ok := strings.CutSuffix(sel, "…")
	return ok && len(cut) >= 8 && strings.HasPrefix(want, strings.TrimSpace(cut))
}

var rewindOptionRe = regexp.MustCompile(`^\s*(?:[↑↓]\s+)?(❯\s+)?(\d+)\.\s+(.+?)\s*$`)

func (a *Adapter) RewindChoice(text string, restoreCode bool) (int, bool, bool) {
	if !strings.Contains(text, "Confirm you want to restore") {
		return 0, false, false
	}
	cursor, both, conv := -1, -1, -1
	for _, l := range strings.Split(text, "\n") {
		m := rewindOptionRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		n := 0
		for _, c := range m[2] {
			n = n*10 + int(c-'0')
		}
		if m[1] != "" {
			cursor = n
		}
		switch m[3] {
		case "Restore code and conversation":
			both = n
		case "Restore conversation":
			conv = n
		}
	}
	if cursor < 0 || conv < 0 {
		return 0, false, false
	}
	if restoreCode && both > 0 {
		return both - cursor, true, true
	}
	return conv - cursor, false, true
}
