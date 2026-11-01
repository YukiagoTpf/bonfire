package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	noGateway(t)
	d := &scripted{t: t, at: "picker_after_esc", steps: map[string]string{"cmd /model": "picker_model", "key esc": "picker_after_esc"}}
	models, err := (&Adapter{}).Models(context.Background(), d)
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

func TestReadGatewayModels(t *testing.T) {
	texts := func(name string) []string {
		tx, err := agent.ScreenTexts(context.Background(), &scripted{t: t, at: name})
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	tx := texts("picker_model_gateway")
	opts, ok := readModels(tx)
	if !ok || len(opts) != 10 || opts[0].num != 1 || cursorNum(opts) != 1 || opts[9].num != 10 || opts[9].label != "Opus 4.7" ||
		opts[3].description != "From gateway (claude-fable-5)" || !opts[6].current || moreBelow(tx) != 5 {
		t.Fatalf("first screen: %+v, more %d", opts, moreBelow(tx))
	}
	tx = texts("picker_model_gateway_scrolled")
	opts, _ = readModels(tx)
	if len(opts) != 10 || opts[0].num != 2 || cursorNum(opts) != 11 || opts[9].label != "Opus 4.8" || moreBelow(tx) != 4 {
		t.Fatalf("scrolled: %+v, more %d", opts, moreBelow(tx))
	}
}

// scrolling draws a /model list ten rows at a time, as Claude Code does:
// up and down move the cursor, wrapping around, and the rows follow it.
type scrolling struct {
	labels  []string
	at, top int
	open    bool
	set     string
	keys    []string
}

func (s *scrolling) Command(_ context.Context, text string) error {
	s.open = text == "/model"
	return nil
}

func (s *scrolling) Keys(_ context.Context, keys ...string) error {
	n := len(s.labels)
	for _, k := range keys {
		s.keys = append(s.keys, k)
		switch k {
		case "down":
			s.at = (s.at + 1) % n
		case "up":
			s.at = (s.at - 1 + n) % n
		case "esc":
			s.open = false
		case "s":
			s.open, s.set = false, s.labels[s.at]
		}
		s.top = min(max(s.top, s.at-9), s.at)
	}
	return nil
}

func (s *scrolling) Screen(context.Context) (string, error) {
	if !s.open {
		if s.set != "" {
			return "❯ /model\n  ⎿  Set model to " + s.set + " for this session only\n\n❯ \n", nil
		}
		return "❯ \n", nil
	}
	n := len(s.labels)
	lines := []string{"   Select model", "   Switch between Claude models.", ""}
	for i := s.top; i < min(n, s.top+10); i++ {
		mark := "     "
		switch {
		case i == s.at:
			mark = "   ❯ "
		case i == s.top && s.top > 0:
			mark = "   ↑ "
		case i == s.top+9 && s.top+10 < n:
			mark = "   ↓ "
		}
		lines = append(lines, fmt.Sprintf("%s%-4s%-22s From gateway (m%d)", mark, fmt.Sprintf("%d.", i+1), s.labels[i], i+1))
	}
	if s.top+10 < n {
		lines = append(lines, fmt.Sprintf("      … +%d models", n-s.top-10))
	}
	lines = append(lines, "   Enter to set as default · s to use this session only · Esc to cancel")
	return strings.Join(lines, "\n"), nil
}

func TestLongModelList(t *testing.T) {
	noGateway(t)
	labels := make([]string, 15)
	for i := range labels {
		labels[i] = fmt.Sprintf("Model %d", i+1)
	}
	// Opened on the model in use, the seventh.
	d := &scrolling{labels: labels, at: 6}
	models, err := (&Adapter{}).Models(context.Background(), d)
	if err != nil || len(models) != 15 || models[14].Label != "Model 15" || models[14].Description != "From gateway (m15)" {
		t.Fatalf("models %v %v", models, err)
	}
	if d.open {
		t.Fatal("the list stays open")
	}

	// Far down, then back up past the wrap.
	for _, c := range []struct {
		at   int
		want string
	}{{6, "Model 14"}, {0, "Model 2"}, {13, "Model 1"}} {
		d = &scrolling{labels: labels, at: c.at}
		if _, err := (Adapter{}).SetModel(context.Background(), d, c.want); err != nil || d.set != c.want {
			t.Fatalf("from %d to %s: %v, set %q, keys %v", c.at+1, c.want, err, d.set, d.keys)
		}
	}
}

func TestModelsToRelaunch(t *testing.T) {
	noGateway(t)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "claude-opus-5-5", "max_input_tokens": 1000000},
			{"id": "claude-opus-4-7", "max_input_tokens": 1000000},
		}})
	}))
	defer gw.Close()
	cfg := t.TempDir()
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+gw.URL+`","ANTHROPIC_AUTH_TOKEN":"k"}}`), 0o600)
	a := &Adapter{ConfigDir: cfg}
	if n := shownName("claude-haiku-4-5-20251001"); n != "Haiku 4.5" {
		t.Fatalf("shown as %q", n)
	}

	// Started without the gateway's models: the one missing comes after.
	d := &scripted{t: t, at: "picker_after_esc", steps: map[string]string{"cmd /model": "picker_model", "key esc": "picker_after_esc"}}
	models, err := a.Models(context.Background(), d)
	if err != nil || len(models) != 6 || models[5].Label != "claude-opus-4-7" || !models[5].Relaunch || models[5].Description != "上下文 1M" {
		t.Fatalf("models %v %v", models, err)
	}
	// Started with them: nothing to add.
	d2 := &scrolling{labels: []string{"Opus 4.7", "Opus 5.5"}}
	if models, err = a.Models(context.Background(), d2); err != nil || len(models) != 2 {
		t.Fatalf("discovered: %v %v", models, err)
	}
}
