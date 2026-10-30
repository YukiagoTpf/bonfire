package codex

import (
	"os"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Screens recorded from Codex 0.165 in herdr (paths replaced).
func screenOf(t *testing.T, name string) *screen.State {
	t.Helper()
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return ParseScreen(string(b))
}

func TestScreenInputBox(t *testing.T) {
	for name, want := range map[string]string{
		"idle_fresh": "", // the gray placeholder is not a draft
		"idle_draft": "Run this exact shell command and nothing else: touch /tmp/bonfire-codex-approval-test",
		"working":    "", // the prompt echoed above is not the input box
	} {
		st := screenOf(t, name)
		if st.Dialog != nil || !st.InputVisible || st.Draft != want {
			t.Errorf("%s: dialog=%v input=%v draft=%q", name, st.Dialog != nil, st.InputVisible, st.Draft)
		}
	}
}

func TestScreenApprovalDialog(t *testing.T) {
	st := screenOf(t, "approval_exec")
	d := st.Dialog
	if d == nil || st.InputVisible {
		t.Fatalf("no dialog: %+v", st)
	}
	if d.Question != "Would you like to run the following command?" || !strings.Contains(d.Detail, "$ touch /home/me/") {
		t.Fatalf("question %q detail %q", d.Question, d.Detail)
	}
	if len(d.Options) != 3 || d.Options[0].Label != "Yes, proceed" || d.Cursor != 0 ||
		!strings.HasPrefix(d.Options[2].Label, "No, and tell Codex") {
		t.Fatalf("options %+v cursor %d", d.Options, d.Cursor)
	}
	moved := screenOf(t, "approval_exec_cursor2").Dialog
	if moved.Cursor != 1 || moved.Rev != d.Rev {
		t.Fatalf("cursor %d; moving the cursor must keep the rev (%s vs %s)", moved.Cursor, moved.Rev, d.Rev)
	}
	// From the second option, choosing the first goes up once.
	if keys, err := moved.KeysFor("1"); err != nil || strings.Join(keys, " ") != "up enter" {
		t.Fatalf("keys %v %v", keys, err)
	}
}

func TestScreenTrustDialog(t *testing.T) {
	d := screenOf(t, "trust").Dialog
	if d == nil {
		t.Fatal("no dialog")
	}
	if d.Header != "Folder access" || !strings.HasPrefix(d.Question, "Trust this folder?") ||
		!strings.HasSuffix(d.Question, "Your trust decision will be saved.") || d.Detail != "/home/me/scratch/scratch-codex/proj" {
		t.Fatalf("header %q question %q detail %q", d.Header, d.Question, d.Detail)
	}
	if len(d.Options) != 2 || d.Options[0].Label != "Trust and continue" {
		t.Fatalf("options %+v", d.Options)
	}
}
