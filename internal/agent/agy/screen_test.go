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
