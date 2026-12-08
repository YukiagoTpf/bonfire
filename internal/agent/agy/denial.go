package agy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const amendDenialLabel = "No, and tell Antigravity CLI what to do differently"

var errDenialScreenTimeout = fmt.Errorf("%w: the command denial screen did not change as expected", agent.ErrNotConfirmed)

func (*Adapter) DenyWithReason(ctx context.Context, d agent.TypingDriver, expected *screen.Dialog, reason string) (string, error) {
	text := answerLine(reason)
	if text == "" || len(reason) > maxAnswerBytes || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: invalid denial reason", agent.ErrNoSuchOption)
	}
	ansi, err := d.Screen(ctx)
	if err != nil {
		return "", err
	}
	current := ParseScreen(ansi).Dialog
	if current == nil || current.Rev != expected.Rev || current.Approval == nil || !current.Approval.AllowRejectMessage {
		return "", fmt.Errorf("%w: the command approval changed", agent.ErrNotConfirmed)
	}
	keys, err := current.MoveTo(current.Approval.Deny)
	if err != nil {
		return "", err
	}
	cursor := current.Cursor
	for _, key := range keys {
		if err := d.Keys(ctx, key); err != nil {
			return "", err
		}
		cursor++ // The denial is the last row.
		if err := waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
			return approvalAt(ansi, current, cursor), nil
		}); err != nil {
			return "", err
		}
	}
	if err := d.Keys(ctx, "tab"); err != nil {
		return "", err
	}
	unchanged := true
	err = waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
		draft, ok := denialEditor(ansi, current)
		if !ok {
			unchanged = unchanged && approvalAt(ansi, current, cursor)
		} else if draft != "" {
			return false, screen.ErrTyping
		}
		return ok, nil
	})
	var nextMessage string
	switch {
	case err == nil:
		if err := typeDenialReason(ctx, d, current, text); err != nil {
			return "", err
		}
	case errors.Is(err, errDenialScreenTimeout) && unchanged:
		// Tab was ignored. Check the original denial row once more before Enter.
		ansi, err := d.Screen(ctx)
		if err != nil {
			return "", err
		}
		if !approvalAt(ansi, current, cursor) {
			return "", fmt.Errorf("%w: the command approval changed", agent.ErrNotConfirmed)
		}
		nextMessage = strings.TrimSpace(reason)
	default:
		return "", err
	}
	if err := d.Keys(ctx, "enter"); err != nil {
		return "", err
	}
	if err := waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
		st, _, empty := parseScreen(ansi)
		return st.InputVisible || empty || st.Dialog != nil && st.Dialog.Rev != current.Rev, nil
	}); err != nil {
		return "", err
	}
	return nextMessage, nil
}

func approvalAt(ansi string, expected *screen.Dialog, cursor int) bool {
	dialog := ParseScreen(ansi).Dialog
	return dialog != nil && dialog.Rev == expected.Rev && dialog.Cursor == cursor
}

func typeDenialReason(ctx context.Context, d agent.TypingDriver, dialog *screen.Dialog, text string) error {
	if err := d.Type(ctx, text); err != nil {
		return err
	}
	return waitDenialScreen(ctx, d, func(ansi string) (bool, error) {
		draft, ok := denialEditor(ansi, dialog)
		if ok && !strings.HasPrefix(text, draft) {
			return false, screen.ErrTyping
		}
		return ok && draft == text, nil
	})
}

func waitDenialScreen(ctx context.Context, d agent.Driver, ready func(string) (bool, error)) error {
	wait, cancel := context.WithTimeout(ctx, agent.ScreenWait)
	defer cancel()
	for wait.Err() == nil {
		ansi, err := d.Screen(wait)
		if err != nil {
			return err
		}
		ok, err := ready(ansi)
		if ok || err != nil {
			return err
		}
		select {
		case <-wait.Done():
		case <-time.After(agent.ScreenPoll):
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errDenialScreenTimeout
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
