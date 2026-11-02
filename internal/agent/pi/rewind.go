package pi

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Going back to before an earlier message with /tree (docs/protocol.md
// §6.6). Pi 1.4 (recorded in a test pane, 2026-11-03) lists the session's
// entries as a tree, the active branch marked "•", the selected one "›";
// Ctrl+U shows only the user's messages, which the count line then says:
//
//	  • user: Run the shell command `sleep 30 && echo first`, then run …
//	› • user: Reply with the word plum.
//	  • user: Reply with the word fig.
//	  (2/3) [user]
//
// Up moves to older ones (letters would search). Enter on a message asks
// "Summarize branch?" (No summary / Summarize / Summarize with custom
// prompt), then goes back to before it and puts it in the editor:
// "Navigated to selected point". Nothing is written to the session file
// until the next message, which starts a new branch; the transcript reader
// then reads the conversation again (transcript.go).

const treeCommand = "/tree"

// maxTreeKeys bounds the walk up the tree.
const maxTreeKeys = 300

var (
	treeCountRe = regexp.MustCompile(`^\((\d+)/(\d+)\)`)
	// "› • user: …": the cursor, tree lines, the active branch's mark.
	treeRowRe = regexp.MustCompile(`^(›)?[\s│├└─⊞⊟]*(• )?user: (.*)$`)
)

// treeView is what /tree shows.
type treeView struct {
	open     bool
	userOnly bool
	index    int // of the selected entry, from 1
	// The selected entry, if it is one of the user's messages.
	user   bool
	active bool
	text   string
}

func readTree(texts []string) treeView {
	var v treeView
	header := false
	for _, t := range texts {
		t = strings.TrimSpace(t)
		if t == "Session Tree" {
			header = true
		}
		if !header {
			continue
		}
		if m := treeCountRe.FindStringSubmatch(t); m != nil {
			v.open = true
			v.index, _ = strconv.Atoi(m[1])
			v.userOnly = strings.Contains(t, "[user]")
		}
		if strings.HasPrefix(t, "›") {
			if m := treeRowRe.FindStringSubmatch(t); m != nil {
				v.user, v.active, v.text = true, m[2] != "", strings.TrimSpace(m[3])
			}
		}
	}
	return v
}

func (a *Adapter) RewindTo(ctx context.Context, d agent.Driver, prompt string, skip int) error {
	if err := d.Command(ctx, treeCommand); err != nil {
		return err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { return readTree(t).open })
	if !ok {
		return agent.ErrNotConfirmed
	}
	if v := readTree(texts); !v.userOnly {
		if err := d.Keys(ctx, "ctrl+u"); err != nil {
			return err
		}
		if texts, ok = agent.Await(ctx, d, func(t []string) bool { return readTree(t).userOnly }); !ok {
			closeTree(ctx, d)
			return agent.ErrNotConfirmed
		}
	}
	v := readTree(texts)
	seen, found := 0, false
	for range maxTreeKeys {
		// Only the active branch: the others were left before.
		if v.user && v.active && treeMatches(v.text, prompt) {
			if seen == skip {
				found = true
				break
			}
			seen++
		}
		before := v.index
		if before <= 1 {
			break // the oldest
		}
		if err := d.Keys(ctx, "up"); err != nil {
			return err
		}
		texts, ok = agent.Await(ctx, d, func(t []string) bool { w := readTree(t); return w.open && w.index != before })
		v = readTree(texts)
		if !ok || v.index > before {
			break // did not move, or went round
		}
	}
	if !found {
		closeTree(ctx, d)
		return agent.ErrNoSuchMessage
	}
	if err := d.Keys(ctx, "enter"); err != nil {
		return err
	}
	// Back at the editor with the message in it ("Navigated to selected
	// point" may still show from before: not a sign), or asked first.
	back := func(t []string) bool {
		st := ParseScreen(strings.Join(t, "\n"))
		return !readTree(t).open && !summaryAsked(t) && st.Dialog == nil && st.Draft != ""
	}
	texts, ok = agent.Await(ctx, d, func(t []string) bool { return summaryAsked(t) || back(t) })
	if !ok {
		closeTree(ctx, d)
		return agent.ErrNotConfirmed
	}
	if summaryAsked(texts) {
		// "No summary" is the first choice: the closest to going back
		// without carrying anything over.
		for range 3 {
			if st := ParseScreen(strings.Join(texts, "\n")); st.Dialog != nil && st.Dialog.Cursor == 0 {
				break
			}
			d.Keys(ctx, "up")
			texts, _ = agent.ScreenTexts(ctx, d)
		}
		if err := d.Keys(ctx, "enter"); err != nil {
			return err
		}
		if _, ok := agent.Await(ctx, d, back); !ok {
			return agent.ErrNotConfirmed
		}
	}
	return nil
}

func summaryAsked(texts []string) bool {
	for _, t := range texts {
		if strings.TrimSpace(t) == "Summarize branch?" {
			return true
		}
	}
	return false
}

// closeTree leaves the tree or the summary question, if still open: Esc in
// an empty editor twice opens the tree again.
func closeTree(ctx context.Context, d agent.Driver) {
	for range 2 {
		texts, err := agent.ScreenTexts(ctx, d)
		if err != nil || (!readTree(texts).open && !summaryAsked(texts)) {
			return
		}
		d.Keys(ctx, "esc")
		agent.Await(ctx, d, func(t []string) bool { return !readTree(t).open && !summaryAsked(t) })
	}
}

// treeMatches compares an entry, its lines joined and cut to the screen,
// with the message.
func treeMatches(shown, prompt string) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	shown = strings.TrimSuffix(strings.TrimSuffix(norm(shown), "..."), "…")
	want := norm(prompt)
	if shown == "" || want == "" {
		return false
	}
	return shown == want || (len(shown) >= 8 && strings.HasPrefix(want, shown))
}
