package agy

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const amendDenialLabel = "No, and tell Antigravity CLI what to do differently"

func (*Adapter) DenyWithReason(ctx context.Context, d agent.TypingDriver, expected *screen.Dialog, reason string) error {
	text := answerLine(reason)
	if text == "" || len(reason) > maxAnswerBytes || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: invalid denial reason", agent.ErrNoSuchOption)
	}
	ansi, err := d.Screen(ctx)
	if err != nil {
		return err
	}
	current := ParseScreen(ansi).Dialog
	if current == nil || current.Rev != expected.Rev || current.Approval == nil || !current.Approval.AllowRejectMessage {
		return fmt.Errorf("%w: the command approval changed", agent.ErrNotConfirmed)
	}
	keys, err := current.MoveTo(current.Approval.Deny)
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		if err := d.Keys(ctx, keys...); err != nil {
			return err
		}
		if err := waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
			dialog := ParseScreen(ansi).Dialog
			return dialog != nil && dialog.Rev == expected.Rev && dialog.Cursor == len(dialog.Options)-1, nil
		}); err != nil {
			return err
		}
	}
	if err := d.Keys(ctx, "tab"); err != nil {
		return err
	}
	if err := waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
		draft, ok := denialEditor(ansi, current)
		if ok && draft != "" {
			return false, screen.ErrTyping
		}
		return ok, nil
	}); err != nil {
		return err
	}
	if err := d.Type(ctx, text); err != nil {
		return err
	}
	if err := waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
		draft, ok := denialEditor(ansi, current)
		if ok && !strings.HasPrefix(text, draft) {
			return false, screen.ErrTyping
		}
		return ok && draft == text, nil
	}); err != nil {
		return err
	}
	return d.Keys(ctx, "enter")
}

func waitDenialScreen(ctx context.Context, d agent.TypingDriver, ready func(string) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, agent.ScreenWait)
	defer cancel()
	for {
		ansi, err := d.Screen(ctx)
		if err != nil {
			return err
		}
		ok, err := ready(ansi)
		if ok || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: the command denial editor did not change as expected", agent.ErrNotConfirmed)
		case <-time.After(agent.ScreenPoll):
		}
	}
}

// Restore the deny row and footer in the captured editor so the ordinary
// approval parser can verify the entire prompt and its original revision.
func denialEditor(ansi string, original *screen.Dialog) (string, bool) {
	if len(ansi) > maxScreenBytes {
		return "", false
	}
	rows := screen.Parse(ansi)
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = strings.TrimSpace(row.Text())
	}
	title, body, width := lastPanel(lines)
	body = nonempty(body)
	if len(body) > 0 && strings.HasPrefix(body[len(body)-1], "󰀄 ") {
		body = body[:len(body)-1]
	}
	n := len(body)
	deny := "> " + original.Approval.Deny + ". "
	if title != "Command" || n < 4 || body[n-4] != deny+amendDenialLabel || body[n-2] != "enter Submit" {
		return "", false
	}
	draft, ok := strings.CutPrefix(body[n-3], ">")
	if !ok || (draft != "" && !strings.HasPrefix(draft, " ")) {
		return "", false
	}
	base := permissionDialog(title, append(body[:n-4], deny+"No, cancel", commandFooter), width)
	return strings.TrimSpace(draft), base != nil && base.Rev == original.Rev
}
