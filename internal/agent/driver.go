package agent

import (
	"context"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// How long a Driver's user waits for the screen to show what a key or
// command should have done, and how often it looks.
const (
	ScreenWait = 3 * time.Second
	ScreenPoll = 150 * time.Millisecond
)

// ScreenTexts reads the screen as lines of text.
func ScreenTexts(ctx context.Context, d Driver) ([]string, error) {
	ansi, err := d.Screen(ctx)
	if err != nil {
		return nil, err
	}
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	return texts, nil
}

// Await reads the screen until ok holds, for a few seconds at most.
func Await(ctx context.Context, d Driver, ok func([]string) bool) ([]string, bool) {
	deadline := time.Now().Add(ScreenWait)
	for {
		texts, err := ScreenTexts(ctx, d)
		if err == nil && ok(texts) {
			return texts, true
		}
		if time.Now().After(deadline) {
			return texts, false
		}
		select {
		case <-ctx.Done():
			return texts, false
		case <-time.After(ScreenPoll):
		}
	}
}
