package pi

import (
	"os"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Screens recorded from Pi 1.4 in herdr (paths replaced). The dialog comes
// from Pi's permission-gate example extension.
func screenOf(t *testing.T, name string) *screen.State {
	t.Helper()
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return ParseScreen(string(b))
}

func TestScreenEditor(t *testing.T) {
	for name, want := range map[string]string{
		"idle_fresh": "",
		"idle_done":  "",
		"idle_draft": "Run this exact bash command and nothing else: sudo -n true",
	} {
		st := screenOf(t, name)
		if st.Dialog != nil || !st.InputVisible || st.Draft != want {
			t.Errorf("%s: dialog=%v input=%v draft=%q", name, st.Dialog != nil, st.InputVisible, st.Draft)
		}
	}
}

func TestScreenSelectDialog(t *testing.T) {
	st := screenOf(t, "dialog_select")
	d := st.Dialog
	if d == nil || st.InputVisible {
		t.Fatalf("no dialog: %+v", st)
	}
	if d.Header != "⚠️ Dangerous command:" || d.Question != "Allow?" || d.Detail != "sudo -n true" {
		t.Fatalf("header %q question %q detail %q", d.Header, d.Question, d.Detail)
	}
	if len(d.Options) != 2 || d.Options[0].Label != "Yes" || d.Options[1].Label != "No" || d.Cursor != 0 {
		t.Fatalf("options %+v cursor %d", d.Options, d.Cursor)
	}
	moved := screenOf(t, "dialog_select_cursor2").Dialog
	if moved.Cursor != 1 || moved.Rev != d.Rev {
		t.Fatalf("cursor %d rev %s vs %s", moved.Cursor, moved.Rev, d.Rev)
	}
	if keys, err := d.KeysFor("o2"); err != nil || strings.Join(keys, " ") != "down enter" {
		t.Fatalf("keys %v %v", keys, err)
	}
}

func TestScreenWithoutEditor(t *testing.T) {
	if st := ParseScreen("just some text\nno rules here\n"); st.InputVisible || st.Dialog != nil {
		t.Fatalf("%+v", st)
	}
}
