package pi

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// typing shows one screen until a command is typed, then another.
type typing struct {
	before, after string
	typed, keys   []string
}

func (d *typing) Command(_ context.Context, text string) error {
	d.typed = append(d.typed, text)
	return nil
}
func (d *typing) Keys(_ context.Context, keys ...string) error {
	d.keys = append(d.keys, keys...)
	return nil
}
func (d *typing) Screen(context.Context) (string, error) {
	if len(d.typed) == 0 {
		return d.before, nil
	}
	return d.after, nil
}

func recorded(t *testing.T, name string) string {
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetThinkingAndModel(t *testing.T) {
	a := &Adapter{Dir: "testdata/agent"}
	answers := recorded(t, "thinking_answers") // footer: deepseek-v4-pro • high
	lowered := strings.Replace(answers, "• high", "• max ", 1)

	d := &typing{before: lowered, after: answers}
	seen, err := a.SetEffort(context.Background(), d, "high")
	if err != nil || seen.GetEffort() != "high" || d.typed[0] != "/thinking high" {
		t.Fatalf("set: %v %v %q", seen, err, d.typed)
	}
	// Refused with the levels the model has.
	d = &typing{before: answers, after: answers}
	seen, err = a.SetEffort(context.Background(), d, "low")
	if !errors.Is(err, agent.ErrNoSuchOption) || !slices.Equal(seen.GetEfforts(), []string{"off", "high", "max"}) {
		t.Fatalf("refused: %v %v", seen, err)
	}

	d = &typing{before: strings.Replace(answers, "deepseek-v4-pro •", "deepseek-flash •", 1), after: answers}
	seen, err = a.SetModel(context.Background(), d, "deepseek/deepseek-v4-pro")
	if err != nil || seen.GetModel() != "deepseek-v4-pro" || seen.GetEffort() != "high" || !slices.Equal(seen.GetEfforts(), []string{"off", "high", "max"}) {
		t.Fatalf("model: %v %v", seen, err)
	}
	d = &typing{before: answers, after: answers + "\nNo matching models\n"}
	if _, err := a.SetModel(context.Background(), d, "nosuch/model"); !errors.Is(err, agent.ErrNoSuchOption) || !slices.Equal(d.keys, []string{"esc"}) {
		t.Fatalf("unknown model: %v %q", err, d.keys)
	}

	models, err := a.Models(context.Background(), nil)
	if err != nil || len(models) != 3 || models[0].Label != "deepseek/deepseek-flash" || models[2].Label != "local/tiny" {
		t.Fatalf("models %v %v", models, err)
	}
	if e := a.efforts("deepseek-flash"); !slices.Equal(e, []string{"off", "low", "high", "max"}) {
		t.Fatalf("flash efforts %v", e)
	}
	if e := a.efforts("tiny"); !slices.Equal(e, []string{"off"}) {
		t.Fatalf("tiny efforts %v", e)
	}
}
