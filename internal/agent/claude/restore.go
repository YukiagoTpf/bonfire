package claude

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

var _ agent.PromptRestorer = (*Adapter)(nil)

var pastedPrompt = regexp.MustCompile(`^\[Pasted text #[0-9]+ \+([0-9]+) lines\]$`)

// RestoredPrompt recognizes the last sent message or a suffix of several
// messages. The prompt box may wrap any of them across screen lines.
func (a *Adapter) RestoredPrompt(draft string, typed []string) (string, bool) {
	if len(typed) == 0 {
		return "", false
	}
	if m := pastedPrompt.FindStringSubmatch(draft); m != nil {
		last := typed[len(typed)-1]
		newlines, err := strconv.Atoi(m[1])
		if err == nil && strings.Count(last, "\n") == newlines {
			return last, true
		}
		return "", false
	}
	remaining := strings.Join(strings.Fields(draft), "")
	if remaining == "" {
		return "", false
	}
	for i := len(typed) - 1; i >= 0; i-- {
		var ok bool
		remaining, ok = strings.CutSuffix(remaining, strings.Join(strings.Fields(typed[i]), ""))
		if !ok {
			return "", false
		}
		if remaining == "" {
			return strings.Join(typed[i:], "\n"), true
		}
	}
	return "", false
}
