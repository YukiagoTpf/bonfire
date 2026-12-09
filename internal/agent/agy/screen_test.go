package agy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordedScreens(t *testing.T) {
	for _, tt := range []struct {
		name, draft, mode string
		input, trust      bool
	}{
		{name: "idle", mode: "auto", input: true},
		{name: "working", mode: "auto", input: true},
		{name: "draft", draft: "BONFIRE_AGY_DRAFT", mode: "auto", input: true},
		{name: "resume-plan", mode: "plan", input: true},
		{name: "model-overlay"},
		{name: "trust", trust: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", tt.name+".ansi"))
			if err != nil {
				t.Fatal(err)
			}
			s := ParseScreen(string(raw))
			if s.InputVisible != tt.input || s.Draft != tt.draft || s.PermissionMode != tt.mode || (s.Dialog != nil) != tt.trust {
				t.Fatalf("screen = %+v", s)
			}
			if s.Dialog != nil {
				d := s.Dialog
				if d.Cursor != 0 || !strings.Contains(d.Question, "/home/me/project") || len(d.Options) != 2 || d.Options[1].Label != "No, exit" {
					t.Fatalf("trust dialog = %+v", d)
				}
				other := ParseScreen(strings.ReplaceAll(string(raw), "/home/me/project", "/home/me/other"))
				if other.Dialog == nil || other.Dialog.Rev == d.Rev {
					t.Fatal("trust card revision must depend on the directory")
				}
			}
		})
	}
}

func TestStockStatusLine(t *testing.T) {
	const model = "\x1b[0m\x1b[2mGemini 4 Neon · high\x1b[0m"
	footer := func(hint string) string {
		return "\x1b[0m\x1b[38;5;8m" + hint + strings.Repeat(" ", 20) + model
	}
	t.Run("question form", func(t *testing.T) {
		form := questionScreen(1, 1, "Pick a color", "> 1. Red\n  2. Green\n  3. Write-in...", formFooter)
		form = strings.Replace(form, statusFooter, footer("esc to cancel"), 1)
		if s := ParseScreen(form); s.Dialog == nil || s.Dialog.Form == nil || s.InputVisible {
			t.Fatalf("expected question form, got %+v", s)
		}
	})
	t.Run("command approval", func(t *testing.T) {
		command := "Command\n" + rule + "Requesting permission for:\n   printf hello\n\nRun this command?\n" +
			"> 1. Yes, run command\n  2. No, cancel\n\n  " + commandFooter + "\n" + footer("esc to cancel")
		if s := ParseScreen(command); s.Dialog == nil || s.Dialog.Approval == nil || s.Dialog.Approval.Summary != "printf hello" || s.InputVisible {
			t.Fatalf("expected command approval, got %+v", s)
		}
	})
	t.Run("empty composer", func(t *testing.T) {
		frame := rule + "\x1b[0m\x1b[38;5;12m>\x1b[0m\n" + rule
		if s := ParseScreen(frame + footer("? for shortcuts")); !s.InputVisible || s.Draft != "" {
			t.Fatalf("expected empty composer, got %+v", s)
		}
		for _, status := range []string{"? for shortcuts", "? for shortcuts   Gemini 4 Neon · high", "status ok"} {
			if s := ParseScreen(frame + status); !s.InputVisible || s.Draft != "" {
				t.Fatalf("expected empty composer for %q, got %+v", status, s)
			}
		}
	})
}
