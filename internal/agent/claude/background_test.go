package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

func read(name string) string {
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		panic(err)
	}
	return string(b)
}

func screenTexts(t *testing.T, name string) []string {
	t.Helper()
	var out []string
	for _, l := range screen.Parse(read(name)) {
		out = append(out, strings.TrimRight(l.Text(), " "))
	}
	return out
}

// /tasks as Claude Code 2.1.308 shows it (recorded in a test pane,
// 2026-11-03).
func TestReadTasks(t *testing.T) {
	v := readTasks(screenTexts(t, "tasks_list"))
	if !v.open || v.details || !slices.Equal(v.rows, []string{"sleep 700 && echo later", "sleep 600 && echo late"}) || v.selected != 0 {
		t.Fatalf("list %+v", v)
	}
	v = readTasks(screenTexts(t, "tasks_list_stopped"))
	if !v.open || len(v.rows) != 1 || v.selected != 0 {
		t.Fatalf("after x %+v", v)
	}
	v = readTasks(screenTexts(t, "tasks_details"))
	if !v.open || !v.details || v.detail != "sleep 600 && echo late" {
		t.Fatalf("details %+v", v)
	}
	if v := readTasks(screenTexts(t, "idle_fresh")); v.open {
		t.Fatalf("no list %+v", v)
	}
}

func TestTaskLabels(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(`{"type":"user","message":{"role":"user","content":"start it"}}`+"\n"+
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"sleep 700 && echo later","description":"second sleeper","run_in_background":true}}]}}`+"\n"), 0o644)
	got, err := taskLabels(p, "toolu_1")
	if err != nil || !slices.Equal(got, []string{"sleep 700 && echo later", "second sleeper"}) {
		t.Fatalf("labels %q %v", got, err)
	}
	if _, err := taskLabels(p, "toolu_2"); !errors.Is(err, agent.ErrNoSuchTask) {
		t.Fatalf("unknown call: %v", err)
	}
	if !taskIs("sleep 700 && echo…", got, false) || taskIs("sleep 600 && echo late", got, false) || !taskIs("sleep 700 && echo", got, true) {
		t.Fatal("matching")
	}
}

// fakeDriver plays a pane: keys and commands change the screen.
type fakeDriver struct {
	screens map[string]string // name → ANSI
	cur     string
	sent    []string
	on      func(d *fakeDriver, key string)
}

func (d *fakeDriver) Command(_ context.Context, text string) error {
	d.sent = append(d.sent, "cmd "+text)
	if d.on != nil {
		d.on(d, text)
	}
	return nil
}

func (d *fakeDriver) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		d.sent = append(d.sent, k)
		if d.on != nil {
			d.on(d, k)
		}
	}
	return nil
}

func (d *fakeDriver) Screen(context.Context) (string, error) { return d.screens[d.cur], nil }

func TestStopBackground(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_6","name":"Bash","input":{"command":"sleep 600 && echo late","run_in_background":true}}]}}`+"\n"), 0o644)
	// The second row selected, as plain text.
	list2 := strings.Join(screenTexts(t, "tasks_list"), "\n")
	list2 = strings.Replace(strings.Replace(list2, "❯ ⏺ sleep 700", "  ⏺ sleep 700", 1), "  ⏺ sleep 600", "❯ ⏺ sleep 600", 1)
	d := &fakeDriver{
		screens: map[string]string{"idle": read("idle_fresh"), "list": read("tasks_list"), "stopped": read("tasks_list_stopped"), "list2": list2},
		cur:     "idle",
	}
	d.on = func(d *fakeDriver, k string) {
		switch k {
		case "/tasks":
			d.cur = "list"
		case "down":
			d.cur = "list2"
		case "x":
			d.cur = "stopped"
		case "esc":
			d.cur = "idle"
		}
	}
	if err := (&Adapter{}).StopBackground(context.Background(), d, p, "toolu_6"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.sent, []string{"cmd /tasks", "down", "x", "esc"}) {
		t.Fatalf("sent %q", d.sent)
	}
	// Not in the list: closed again, nothing stopped.
	d.cur, d.sent = "idle", nil
	os.WriteFile(p, []byte(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_6","name":"Bash","input":{"command":"npm run dev","run_in_background":true}}]}}`+"\n"), 0o644)
	if err := (&Adapter{}).StopBackground(context.Background(), d, p, "toolu_6"); !errors.Is(err, agent.ErrNoSuchTask) {
		t.Fatalf("not listed: %v", err)
	}
	if !slices.Equal(d.sent, []string{"cmd /tasks", "esc"}) {
		t.Fatalf("sent %q", d.sent)
	}
}
