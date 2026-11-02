package codex

import (
	"context"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Going back to before an earlier message (docs/protocol.md §6.6). Codex
// 0.166 (recorded in a test pane, 2026-11-03): in an empty box while idle,
// Esc shows "esc again to edit previous message"; a second Esc browses the
// transcript with the latest prompt in reverse video:
//
//	› Run the shell command `sleep 90 && echo ninety` …   (reversed)
//	Browsing transcript · ↑↓/jk scroll · ←→/hl prompts · ⌃t details · ↵ rewind · esc back
//
// Left and Right move between the prompts (steers too, but Codex refuses
// to go back to one: "Failed to edit the selected prompt: the selected
// prompt is a steer…"). At the oldest, Left stays. Enter goes back: "•
// Conversation reverted to this point. File changes are unchanged.", the
// prompt in the box. Codex then writes on in a new rollout file
// (forks.go). Left outside browsing opens the agent command center, so it
// is pressed only while browsing shows.

// maxRewindKeys bounds the walk back through the prompts.
const maxRewindKeys = 300

func (a *Adapter) RewindTo(ctx context.Context, d agent.Driver, prompt string, skip int) error {
	if err := d.Keys(ctx, "esc"); err != nil {
		return err
	}
	if _, ok := agent.Await(ctx, d, func(t []string) bool { return hasLine(t, "esc again to edit previous message") }); !ok {
		return agent.ErrNotConfirmed
	}
	if err := d.Keys(ctx, "esc"); err != nil {
		return err
	}
	sel, ok := awaitSelection(ctx, d, nil)
	if !ok {
		leaveBrowsing(ctx, d)
		return agent.ErrNotConfirmed
	}
	seen, found := 0, false
	for range maxRewindKeys {
		if promptMatches(sel.text, prompt) {
			if seen == skip {
				found = true
				break
			}
			seen++
		}
		if err := d.Keys(ctx, "left"); err != nil {
			return err
		}
		next, ok := awaitSelection(ctx, d, &sel)
		if !ok {
			break // the oldest
		}
		sel = next
	}
	if !found {
		leaveBrowsing(ctx, d)
		return agent.ErrNoSuchMessage
	}
	// Earlier ones may still show: count them.
	const failed = "Failed to edit the selected prompt"
	texts, err := agent.ScreenTexts(ctx, d)
	if err != nil {
		return err
	}
	failures := countLines(texts, failed)
	if err := d.Keys(ctx, "enter"); err != nil {
		return err
	}
	// Back at the box, the prompt in it ("• Conversation reverted to this
	// point"), or refused.
	refused := false
	_, ok = agent.Await(ctx, d, func([]string) bool {
		ansi, err := d.Screen(ctx)
		if err != nil {
			return false
		}
		t := plainTexts(ansi)
		if countLines(t, failed) > failures {
			refused = true
			return true
		}
		return !hasLine(t, "Browsing transcript") && ParseScreen(ansi).Draft != ""
	})
	switch {
	case !ok:
		return agent.ErrNotConfirmed
	case refused:
		return agent.ErrNoSuchMessage
	}
	return nil
}

func plainTexts(ansi string) []string {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.Text()
	}
	return texts
}

func countLines(texts []string, s string) int {
	n := 0
	for _, t := range texts {
		if strings.Contains(t, s) {
			n++
		}
	}
	return n
}

// selection is the prompt highlighted while browsing, and where.
type selection struct {
	row  int
	text string
}

// awaitSelection reads the screen until it browses with a prompt
// highlighted, other than prev if given.
func awaitSelection(ctx context.Context, d agent.Driver, prev *selection) (selection, bool) {
	var got selection
	_, ok := agent.Await(ctx, d, func([]string) bool {
		ansi, err := d.Screen(ctx)
		if err != nil {
			return false
		}
		s, ok := browsed(ansi)
		if !ok || (prev != nil && s == *prev) {
			return false
		}
		got = s
		return true
	})
	return got, ok
}

// browsed reads the highlighted prompt while Codex browses its transcript:
// the reversed text after "› ", and the lines it wraps onto.
func browsed(ansi string) (selection, bool) {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.Text()
	}
	if !hasLine(texts, "Browsing transcript") {
		return selection{}, false
	}
	at := -1
	var parts []string
	for i, l := range lines {
		var b strings.Builder
		for _, sp := range l.Spans {
			if sp.Reverse {
				b.WriteString(sp.Text)
			}
		}
		t := strings.TrimSpace(b.String())
		if t == "" {
			if at >= 0 {
				break
			}
			continue
		}
		if at < 0 {
			if !strings.HasPrefix(strings.TrimSpace(texts[i]), "›") {
				continue
			}
			at = i
		}
		parts = append(parts, t)
	}
	if at < 0 {
		return selection{}, false
	}
	return selection{row: at, text: strings.Join(parts, " ")}, true
}

// leaveBrowsing goes back to the box, if Codex still browses.
func leaveBrowsing(ctx context.Context, d agent.Driver) {
	texts, err := agent.ScreenTexts(ctx, d)
	if err != nil || !hasLine(texts, "Browsing transcript") {
		return
	}
	d.Keys(ctx, "esc")
	agent.Await(ctx, d, func(t []string) bool { return !hasLine(t, "Browsing transcript") })
}

// promptMatches compares a prompt on screen, its lines joined and maybe
// cut short, with the message.
func promptMatches(shown, prompt string) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	shown = strings.TrimSuffix(norm(shown), "…")
	want := norm(prompt)
	if shown == "" || want == "" {
		return false
	}
	return shown == want || (len(shown) >= 8 && strings.HasPrefix(want, shown))
}

func hasLine(texts []string, s string) bool {
	for _, t := range texts {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}
