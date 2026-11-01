package codex

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Codex switches a session's permissions from /permissions, for that
// session only (its config file stays as it was): four presets, picked
// with the arrows, which wrap around, and Enter. It answers on screen:
//
//	• Permission selection requested: Read Only
//
// Full Access asks once more; like Claude's bypass mode it is chosen only
// when a session starts (docs/features.md §3.10).

// presets are the presets by the mode the transcript writes:
// "<approval>:<sandbox>", with ":auto_review" when Codex reviews the
// approvals itself.
var presets = map[string]string{
	"on-request:workspace-write":             "Ask for approval",
	"on-request:workspace-write:auto_review": "Approve for me",
	"on-request:read-only":                   "Read Only",
}

var (
	presetRe    = regexp.MustCompile(`^\s*(›\s+)?(\d+)\.\s+(.+?)(?:\s{2,}|$)`)
	requestedRe = regexp.MustCompile(`^\s*• Permission selection requested: (.+?)\s*$`)
)

func (a *Adapter) SetPermissionMode(ctx context.Context, d agent.Driver, mode string) error {
	want, ok := presets[mode]
	if !ok {
		return fmt.Errorf("%w: permissions %q", agent.ErrNoSuchOption, mode)
	}
	before, err := agent.ScreenTexts(ctx, d)
	if err != nil {
		return err
	}
	was := requested(before)
	if err := d.Command(ctx, "/permissions"); err != nil {
		return err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { _, ok := readPresets(t); return ok })
	if !ok {
		return fmt.Errorf("%w: the permissions list did not open", agent.ErrNotConfirmed)
	}
	opts, _ := readPresets(texts)
	target := -1
	for i, o := range opts {
		if o.label == want {
			target = i
		}
	}
	if target < 0 {
		d.Keys(ctx, "esc")
		return fmt.Errorf("%w: Codex offers no %q", agent.ErrNoSuchOption, want)
	}
	for range 2 * len(opts) {
		at := presetCursor(opts)
		if at == target {
			break
		}
		key := "down"
		if target < at {
			key = "up"
		}
		if err := d.Keys(ctx, key); err != nil {
			return err
		}
		texts, ok = agent.Await(ctx, d, func(t []string) bool { o, ok := readPresets(t); return ok && presetCursor(o) != at })
		if !ok {
			break
		}
		opts, _ = readPresets(texts)
	}
	if presetCursor(opts) != target {
		d.Keys(ctx, "esc")
		return fmt.Errorf("%w: the list did not reach %s", agent.ErrNotConfirmed, want)
	}
	if err := d.Keys(ctx, "enter"); err != nil {
		return err
	}
	if _, ok := agent.Await(ctx, d, func(t []string) bool { r := requested(t); return len(r) > len(was) && r[len(r)-1] == want }); !ok {
		return fmt.Errorf("%w: Codex did not say %s", agent.ErrNotConfirmed, want)
	}
	return nil
}

type preset struct {
	label  string
	cursor bool
}

// readPresets finds the /permissions list under its title: numbered
// presets, the cursor (›) on one, "(current)" after the one in use.
func readPresets(texts []string) ([]preset, bool) {
	start := -1
	for i, t := range texts {
		if strings.Contains(t, "Update Model Permissions") {
			start = i
		}
	}
	if start < 0 {
		return nil, false
	}
	var out []preset
	for _, t := range texts[start+1:] {
		m := presetRe.FindStringSubmatch(t)
		if m == nil {
			if len(out) > 0 {
				break
			}
			continue
		}
		out = append(out, preset{label: strings.TrimSuffix(m[3], " (current)"), cursor: m[1] != ""})
	}
	return out, len(out) > 0
}

func presetCursor(opts []preset) int {
	for i, o := range opts {
		if o.cursor {
			return i
		}
	}
	return -1
}

// shownPreset is the mode of the last preset Codex said it switched to on
// screen, "" if none shows.
func shownPreset(texts []string) string {
	r := requested(texts)
	if len(r) == 0 {
		return ""
	}
	if r[len(r)-1] == "Full Access" {
		return "never:danger-full-access"
	}
	for mode, name := range presets {
		if name == r[len(r)-1] {
			return mode
		}
	}
	return ""
}

// requested are the presets Codex said it switched to, oldest first.
func requested(texts []string) []string {
	var out []string
	for _, t := range texts {
		if m := requestedRe.FindStringSubmatch(t); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}
