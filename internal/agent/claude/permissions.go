package claude

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Claude Code cycles a session's permission modes with Shift+Tab and names
// the one in force at the foot of the screen ("⏵⏵ accept edits on"). The
// cycle holds only the modes this session may use, so one round finds any
// of them, and a round without it ends where it began.

// modeIndicators are the footer's words for each mode, by the name the
// transcript uses (permissionMode).
var modeIndicators = map[string]string{
	"default":           "manual mode",
	"plan":              "plan mode",
	"acceptEdits":       "accept edits",
	"auto":              "auto mode",
	"bypassPermissions": "bypass permissions",
	"dontAsk":           "don't ask",
}

var modeLineRe = regexp.MustCompile(`^\s*(?:⏸|⏵⏵)\s+(.+?) on(?:\s|$)`)

// readMode finds the mode in force in the footer, its last few lines; ""
// if none shows.
func readMode(texts []string) string {
	seen := 0
	for i := len(texts) - 1; i >= 0 && seen < 6; i-- {
		if strings.TrimSpace(texts[i]) == "" {
			continue
		}
		seen++
		if m := modeLineRe.FindStringSubmatch(texts[i]); m != nil {
			for mode, words := range modeIndicators {
				if m[1] == words {
					return mode
				}
			}
		}
	}
	return ""
}

// SetPermissionMode presses Shift+Tab until the footer shows mode.
func (Adapter) SetPermissionMode(ctx context.Context, d agent.Driver, mode string) error {
	if _, ok := modeIndicators[mode]; !ok {
		return fmt.Errorf("%w: permission mode %q", agent.ErrNoSuchOption, mode)
	}
	texts, err := agent.ScreenTexts(ctx, d)
	if err != nil {
		return err
	}
	at := readMode(texts)
	if at == "" {
		return fmt.Errorf("%w: no permission mode at the foot of the screen", agent.ErrNotConfirmed)
	}
	seen := map[string]bool{}
	for at != mode {
		if seen[at] {
			return fmt.Errorf("%w: %s is not among this session's modes", agent.ErrNoSuchOption, mode)
		}
		seen[at] = true
		from := at
		if err := d.Keys(ctx, "shift+tab"); err != nil {
			return err
		}
		texts, ok := agent.Await(ctx, d, func(t []string) bool { m := readMode(t); return m != "" && m != from })
		if !ok {
			return fmt.Errorf("%w: the mode stayed %s", agent.ErrNotConfirmed, from)
		}
		at = readMode(texts)
	}
	return nil
}
