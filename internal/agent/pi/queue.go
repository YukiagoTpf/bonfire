package pi

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Pi's input queue, worked from the phone (docs/protocol.md §6.5). Pi 1.4
// (recorded in a test pane, 2026-11-03) shows it above the editor, each
// message's first line cut to the screen:
//
//	Steering: steer one: also say hi
//	Follow-up: followup two: then list files
//	↳ Option+Up to edit all queued messages
//
// Enter while it works steers (the message goes in after the current
// tool calls); Alt+Enter queues a follow-up for the end of the task.
// Alt+Up (Alt+Q on Windows and WSL) puts them all back in the editor,
// steering first, "\n\n" between; Esc stops the task and does the same.
// Pi writes none of this to its session file.

// WindowsKeys tells whether Pi here uses its Windows key bindings: on
// Windows and in WSL, Pi 1.4 binds Alt+Q where it binds Alt+Up elsewhere.
func WindowsKeys() bool {
	return runtime.GOOS == "windows" || (runtime.GOOS == "linux" && (os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != ""))
}

// PullQueueKeys puts every queued message back in the editor.
func (a *Adapter) PullQueueKeys() []string {
	if a.WindowsKeys {
		return []string{"alt+q"}
	}
	return []string{"alt+up"}
}

// ClearLineKeys deletes the line before the cursor; an empty line joins
// the one above. In an empty editor it does nothing.
func (a *Adapter) ClearLineKeys() []string { return []string{"ctrl+u"} }

func (a *Adapter) QueueReady(st *screen.State, ansi string) bool {
	return st.Dialog == nil && st.InputVisible && st.Draft == "" && len(queueShown(ansi)) > 0
}

// errQueueUnknown: a queued message was not typed by Bonfire, and the
// screen shows only its first line.
var errQueueUnknown = errors.New("a queued message was typed on the computer; taking one back would lose it")

// Queued tells the queue in full: the messages Bonfire typed, matched to
// what the screen shows of them. A follow-up, or a message typed on the
// computer, cannot be told in full.
func (a *Adapter) Queued(src agent.QueueSource) ([]string, error) {
	var out []string
	for _, q := range queueShown(src.Screen) {
		if q.followUp {
			return nil, errQueueUnknown
		}
		full := ""
		for i := len(src.Typed) - 1; i >= 0; i-- {
			if previewOf(src.Typed[i], q.text) {
				full = src.Typed[i]
				break
			}
		}
		if full == "" {
			return nil, errQueueUnknown
		}
		out = append(out, full)
	}
	return out, nil
}

type queued struct {
	followUp bool
	text     string // the first line, maybe cut short ("...")
}

// queueShown reads the queue above the editor.
func queueShown(ansi string) []queued {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimSpace(l.Text())
	}
	top, _ := editorArea(texts)
	hint := -1
	for i := top - 1; i >= 0 && i >= top-6; i-- {
		if strings.HasPrefix(texts[i], "↳ ") && strings.Contains(texts[i], "to edit all queued messages") {
			hint = i
			break
		}
	}
	if hint < 0 {
		return nil
	}
	var out []queued
	for i := hint - 1; i >= 0; i-- {
		t := texts[i]
		var q queued
		if s, ok := strings.CutPrefix(t, "Steering: "); ok {
			q.text = s
		} else if s, ok := strings.CutPrefix(t, "Follow-up: "); ok {
			q.followUp, q.text = true, s
		} else {
			break
		}
		out = append([]queued{q}, out...)
	}
	return out
}

// previewOf tells whether a line on screen shows the message: its first
// line, or the start of it cut with "...".
func previewOf(msg, shown string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	first = strings.TrimSpace(first)
	if first == shown {
		return true
	}
	cut, ok := strings.CutSuffix(shown, "...")
	return ok && len(cut) >= 4 && strings.HasPrefix(first, cut)
}

// SendQueued sends the queue now: Esc stops the task and puts the queue in
// the editor, Enter sends it as one message. Pi has no key that hands the
// queue over without stopping.
func (a *Adapter) SendQueued(ctx context.Context, d agent.Driver) error {
	ansi, err := d.Screen(ctx)
	if err != nil {
		return err
	}
	st := ParseScreen(ansi)
	if len(queueShown(ansi)) == 0 {
		return agent.ErrNothingQueued
	}
	if st.Draft != "" {
		// Esc would send it along.
		return &agent.InputDraft{Draft: st.Draft, Lines: st.DraftLines}
	}
	if err := d.Keys(ctx, "esc"); err != nil {
		return err
	}
	// Stopped, the queue in the editor.
	if !awaitScreen(ctx, d, func(ansi string) bool {
		st := ParseScreen(ansi)
		return st.Draft != "" && len(queueShown(ansi)) == 0 && !working(ansi)
	}) {
		return agent.ErrNotConfirmed
	}
	if err := d.Keys(ctx, "enter"); err != nil {
		return err
	}
	if !awaitScreen(ctx, d, func(ansi string) bool { return ParseScreen(ansi).Draft == "" }) {
		return agent.ErrNotConfirmed
	}
	return nil
}

// working tells a Pi at work: its editor's upper rule says "Working".
func working(ansi string) bool {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.Text()
	}
	top, _ := editorArea(texts)
	return top >= 0 && strings.Contains(texts[top], "Working")
}

// awaitScreen reads the screen (ANSI) until ok holds, for a few seconds.
func awaitScreen(ctx context.Context, d agent.Driver, ok func(string) bool) bool {
	_, done := agent.Await(ctx, d, func([]string) bool {
		ansi, err := d.Screen(ctx)
		return err == nil && ok(ansi)
	})
	return done
}
