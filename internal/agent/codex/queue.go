package codex

import (
	"context"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Codex's input queue, worked from the phone (docs/protocol.md §6.5).
// Codex 0.166 keeps two (recorded in a test pane, 2026-11-03):
//
//	• Messages to be submitted after next tool call (press esc to interrupt and send immediately)
//	  ↳ steer one: also say hi
//	• Queued follow-up inputs
//	  ↳ queued two: then list files
//	    ⇧← edit last queued message
//
// Enter while it works "steers": the message goes to Codex at once and the
// model reads it after its next tool call. Bonfire sends that way. Tab
// queues a follow-up for the end of the turn; Shift+Left (or Alt+Up) takes
// the last one back into the box. A steer cannot be taken back, so
// withdrawing is not offered; Esc sends the steers now, stopping the turn
// ("Model interrupted to submit steer instructions.").

const pendingSteers = "Messages to be submitted after next tool call"

// SendQueued presses Esc, only while steers wait: otherwise Esc would just
// stop the turn.
func (a *Adapter) SendQueued(ctx context.Context, d agent.Driver) error {
	texts, err := agent.ScreenTexts(ctx, d)
	if err != nil {
		return err
	}
	if !steersWaiting(texts) {
		return agent.ErrNothingQueued
	}
	if err := d.Keys(ctx, "esc"); err != nil {
		return err
	}
	if _, ok := agent.Await(ctx, d, func(t []string) bool { return !steersWaiting(t) }); !ok {
		return agent.ErrNotConfirmed
	}
	return nil
}

func steersWaiting(texts []string) bool {
	for _, t := range texts {
		if strings.Contains(t, pendingSteers) {
			return true
		}
	}
	return false
}

// ClearLineKeys deletes the line before the cursor; in an empty box it
// does nothing.
func (a *Adapter) ClearLineKeys() []string { return []string{"ctrl+u"} }
