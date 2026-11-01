package codex

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// picking plays recorded screens of /permissions: typed open, one key up,
// then Enter.
type picking struct {
	t      *testing.T
	screen string
	keys   []string
}

func (d *picking) load(name string) {
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		d.t.Fatal(err)
	}
	d.screen = string(b)
}

func (d *picking) Command(_ context.Context, text string) error {
	if text == "/permissions" {
		d.load("permissions_picker")
	}
	return nil
}

func (d *picking) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		d.keys = append(d.keys, k)
		switch k {
		case "up":
			d.load("permissions_picker_up")
		case "enter":
			d.load("permissions_set")
		}
	}
	return nil
}

func (d *picking) Screen(context.Context) (string, error) { return d.screen, nil }

func TestSetPermissionMode(t *testing.T) {
	d := &picking{t: t}
	d.load("permissions_set")
	// Before: the screen as it was when Approve for me was the last pick.
	d.screen = upTo(t, d.screen, "requested: Approve for me")
	if err := (&Adapter{}).SetPermissionMode(context.Background(), d, "on-request:workspace-write"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.keys, []string{"up", "enter"}) {
		t.Fatalf("keys %v", d.keys)
	}

	tx, err := agent.ScreenTexts(context.Background(), &picking{t: t, screen: mustRead(t, "permissions_picker")})
	if err != nil {
		t.Fatal(err)
	}
	opts, ok := readPresets(tx)
	if !ok || len(opts) != 4 || opts[1].label != "Approve for me" || presetCursor(opts) != 1 || opts[2].label != "Full Access" {
		t.Fatalf("presets %+v", opts)
	}

	// Full Access only when a session starts.
	d = &picking{t: t}
	if err := (&Adapter{}).SetPermissionMode(context.Background(), d, "never:danger-full-access"); !errors.Is(err, agent.ErrNoSuchOption) || len(d.keys) != 0 {
		t.Fatalf("full access: %v, keys %v", err, d.keys)
	}
}

func mustRead(t *testing.T, name string) string {
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestShownPreset(t *testing.T) {
	if got := ParseScreen(mustRead(t, "permissions_set")).PermissionMode; got != "on-request:workspace-write" {
		t.Fatalf("after Ask for approval: %q", got)
	}
	if got := ParseScreen(upTo(t, mustRead(t, "permissions_set"), "requested: Approve for me")).PermissionMode; got != "on-request:workspace-write:auto_review" {
		t.Fatalf("after Approve for me: %q", got)
	}
}
