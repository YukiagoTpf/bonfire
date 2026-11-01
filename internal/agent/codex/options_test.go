package codex

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// answering shows one screen until a command is typed, then another.
type answering struct {
	before, after string
	typed         []string
}

func (d *answering) Command(_ context.Context, text string) error {
	d.typed = append(d.typed, text)
	return nil
}
func (d *answering) Keys(context.Context, ...string) error { return nil }
func (d *answering) Screen(context.Context) (string, error) {
	if len(d.typed) == 0 {
		return d.before, nil
	}
	return d.after, nil
}

// upTo cuts a recorded screen after its line containing s (and drops the
// rest), as it was when that line was Codex's last answer.
func upTo(t *testing.T, screen, s string) string {
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], s) {
			return strings.Join(lines[:i+1], "\n")
		}
	}
	t.Fatalf("no line with %q", s)
	return ""
}

func TestChangeModelAndEffort(t *testing.T) {
	b, err := os.ReadFile("testdata/screens/model_answers.ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	full := string(b)
	a := &Adapter{Home: "testdata/home"}

	d := &answering{before: upTo(t, full, "unavailable for gpt-6-astra"), after: full}
	seen, err := a.SetModel(context.Background(), d, "gpt-6-astra")
	if err != nil || seen.GetModel() != "gpt-6-astra" || seen.GetEffort() != "xhigh" || len(seen.GetEfforts()) != 6 {
		t.Fatalf("set model: %v %v", seen, err)
	}
	if !slices.Equal(d.typed, []string{"/model gpt-6-astra"}) {
		t.Fatalf("typed %q", d.typed)
	}

	d = &answering{before: upTo(t, full, "unavailable for gpt-6-luna"), after: upTo(t, full, "unavailable for gpt-6-astra")}
	seen, err = a.SetEffort(context.Background(), d, "bogus")
	if !errors.Is(err, agent.ErrNoSuchOption) || !slices.Equal(seen.GetEfforts(), []string{"low", "medium", "high", "xhigh", "max", "ultra"}) {
		t.Fatalf("refused: %v %v", seen, err)
	}
	if d.typed[0] != "/model --reasoning=bogus" {
		t.Fatalf("typed %q", d.typed)
	}

	models, err := a.Models(context.Background(), nil)
	if err != nil || len(models) != 2 || models[1].Label != "gpt-6-luna" {
		t.Fatalf("models %v %v", models, err)
	}
}
