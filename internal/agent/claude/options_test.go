package claude

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// scripted plays recorded screens: each command or key leads to the next.
type scripted struct {
	t     *testing.T
	at    string
	steps map[string]string // "cmd /effort", "key left" → screen
	keys  []string
}

func (s *scripted) Command(_ context.Context, text string) error { return s.to("cmd " + text) }

func (s *scripted) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		s.keys = append(s.keys, k)
		if err := s.to("key " + k); err != nil {
			return err
		}
	}
	return nil
}

func (s *scripted) Screen(context.Context) (string, error) {
	return screenFixture(s.t, s.at, "ansi"), nil
}

func (s *scripted) to(event string) error {
	if next, ok := s.steps[event]; ok {
		s.at = next
	}
	return nil
}

func TestReadPickers(t *testing.T) {
	texts := func(name string) []string {
		d := &scripted{t: t, at: name}
		tx, err := agent.ScreenTexts(context.Background(), d)
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	s, ok := readSlider(texts("picker_effort"))
	if !ok || !slices.Equal(s.levels, []string{"low", "medium", "high", "xhigh", "max"}) || s.at != 3 {
		t.Fatalf("slider %v %v", s, ok)
	}
	if s, _ = readSlider(texts("picker_effort_left")); s.at != 2 {
		t.Fatalf("after left: %v", s)
	}
	if _, ok := readSlider(texts("picker_model")); ok {
		t.Fatal("a slider in the model list")
	}

	opts, ok := readModels(texts("picker_model"))
	if !ok || len(opts) != 5 || opts[0].label != "Default (recommende…" || !opts[0].current || !opts[0].cursor ||
		opts[1].label != "claude-opus-5-5" || opts[1].description != "Custom Opus model (1M context)" {
		t.Fatalf("models %+v", opts)
	}
	if opts, _ = readModels(texts("picker_model_down")); cursorOf(opts) != 1 {
		t.Fatalf("after down: %+v", opts)
	}
	if _, ok := readModels(texts("picker_after_esc")); ok {
		t.Fatal("a model list after esc")
	}
	if n := noteAfter(texts("picker_effort_set"), "/effort"); n[:30] != "Set effort level to high (this" {
		t.Fatalf("note %q", n)
	}
	if n := noteAfter(texts("picker_model_set"), "/model"); n != "Set model to Opus 5.5 for this session only" {
		t.Fatalf("note %q", n)
	}
}

func TestSetEffort(t *testing.T) {
	d := &scripted{t: t, at: "picker_after_esc", steps: map[string]string{
		"cmd /effort": "picker_effort", "key left": "picker_effort_left", "key s": "picker_effort_set",
	}}
	if _, err := (Adapter{}).SetEffort(context.Background(), d, "high"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.keys, []string{"left", "s"}) {
		t.Fatalf("keys %v", d.keys)
	}

	d = &scripted{t: t, at: "picker_after_esc", steps: map[string]string{"cmd /effort": "picker_effort", "key esc": "picker_after_esc"}}
	if _, err := (Adapter{}).SetEffort(context.Background(), d, "turbo"); !errors.Is(err, agent.ErrNoSuchOption) || !slices.Equal(d.keys, []string{"esc"}) {
		t.Fatalf("turbo: %v, keys %v", err, d.keys)
	}
}

func TestSetModel(t *testing.T) {
	d := &scripted{t: t, at: "picker_after_esc", steps: map[string]string{
		"cmd /model": "picker_model", "key down": "picker_model_down", "key s": "picker_model_set",
	}}
	if _, err := (Adapter{}).SetModel(context.Background(), d, "claude-opus-5-5"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.keys, []string{"down", "s"}) {
		t.Fatalf("keys %v", d.keys)
	}
}

func TestModels(t *testing.T) {
	d := &scripted{t: t, at: "picker_after_esc", steps: map[string]string{"cmd /model": "picker_model", "key esc": "picker_after_esc"}}
	models, err := (Adapter{}).Models(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 5 || !models[0].Current || models[4].Label != "claude-haiku-5-5" || !slices.Equal(d.keys, []string{"esc"}) {
		t.Fatalf("models %v, keys %v", models, d.keys)
	}
}

func TestMatchOption(t *testing.T) {
	opts := []option{{label: "Default (recommende…"}, {label: "claude-opus-5-5"}}
	for want, i := range map[string]int{"claude-opus-5-5": 1, "Default (recommended)": 0, "Default (recommende…": 0, "claude": -1} {
		if got := matchOption(opts, want); got != i {
			t.Errorf("%q: %d, want %d", want, got, i)
		}
	}
}

func TestSetPermissionMode(t *testing.T) {
	cycle := map[string]string{"mode_auto": "mode_manual", "mode_manual": "mode_accept", "mode_accept": "mode_plan", "mode_plan": "mode_auto"}
	for name, want := range map[string]string{"mode_auto": "auto", "mode_manual": "default", "mode_accept": "acceptEdits", "mode_plan": "plan"} {
		d := &scripted{t: t, at: name}
		if tx, _ := agent.ScreenTexts(context.Background(), d); readMode(tx) != want {
			t.Fatalf("%s reads as %q", name, readMode(tx))
		}
	}
	// Shift+Tab steps round the cycle the screens were recorded in.
	press := func(d *scripted) func(string) error {
		return func(string) error { d.at = cycle[d.at]; return nil }
	}
	d := &cycling{scripted: scripted{t: t, at: "mode_auto"}}
	d.press = press(&d.scripted)
	if err := (Adapter{}).SetPermissionMode(context.Background(), d, "plan"); err != nil || d.at != "mode_plan" || len(d.keys) != 3 {
		t.Fatalf("to plan: %v at %s after %v", err, d.at, d.keys)
	}
	// Not in this session's cycle: one round, back where it began.
	d = &cycling{scripted: scripted{t: t, at: "mode_manual"}}
	d.press = press(&d.scripted)
	err := (Adapter{}).SetPermissionMode(context.Background(), d, "bypassPermissions")
	if !errors.Is(err, agent.ErrNoSuchOption) || d.at != "mode_manual" || len(d.keys) != 4 {
		t.Fatalf("bypass: %v at %s after %v", err, d.at, d.keys)
	}
}

// cycling is a scripted screen where every key moves on.
type cycling struct {
	scripted
	press func(string) error
}

func (c *cycling) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		c.keys = append(c.keys, k)
		if err := c.press(k); err != nil {
			return err
		}
	}
	return nil
}
