package agy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const footerFixtureDir = "testdata/footer"

// footerCase is what the visible screen shows. Expectations are not taken
// from ParseScreen. A git-first status line, a line with no icons, a
// one-line script, and a stock line whose hint is blank are rejected
// before dialogs are read. A folder-icon line can pass that gate and
// still miss an empty composer drawn in colour 38;5;12, which is accepted
// only on the stock status line. Many rows fail until the parser accepts
// those footers.
type footerCase struct {
	name       string
	kind       string // "", "form", or "approval"
	input      bool
	checkDraft bool
	draft      string
	text       string // question text, or the command on an approval card
}

func TestFooterFixtures(t *testing.T) {
	cases := []footerCase{
		{name: "custom-repo-idle", input: true, checkDraft: true},
		{name: "custom-repo-draft", input: true, checkDraft: true, draft: "draft line"},
		{name: "custom-repo-draft-wrap"}, // wrapped composer: input stays closed; draft text is not asserted
		{name: "custom-repo-working", input: true, checkDraft: true},
		{name: "custom-repo-question", kind: "form", text: "Pick a color"},
		{name: "custom-repo-permission", kind: "approval", text: "printf hello"},
		{name: "custom-repo-slash"}, // picker open; the "/" composer is not asserted as a draft
		{name: "custom-repo-question-mark", checkDraft: true},
		{name: "custom-repo-model", checkDraft: true},
		{name: "custom-plain-idle", input: true, checkDraft: true},
		{name: "custom-plain-question", kind: "form", text: "Pick a color"},
		{name: "custom-plain-permission", kind: "approval", text: "printf hello"},
		{name: "custom-repo-wt-idle", input: true, checkDraft: true},
		{name: "custom-plain-repo-idle", input: true, checkDraft: true},
		{name: "custom-plain-repo-permission", kind: "approval", text: "printf hello"},
		{name: "one-line-repo-idle", input: true, checkDraft: true},
		{name: "one-line-repo-question", kind: "form", text: "Pick a color"},
		{name: "one-line-repo-permission", kind: "approval", text: "printf hello"},
		{name: "stock-repo-idle", input: true, checkDraft: true},
		{name: "stock-repo-draft", input: true, checkDraft: true, draft: "draft line"},
		{name: "stock-repo-working", input: true, checkDraft: true},
		{name: "stock-repo-question", kind: "form", text: "Pick a color"},
		{name: "stock-repo-permission", kind: "approval", text: "printf hello"},
		{name: "stock-repo-slash"},
	}
	var names []string
	for _, tt := range cases {
		names = append(names, tt.name+".ansi")
		t.Run(tt.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(footerFixtureDir, tt.name+".ansi"))
			if err != nil {
				t.Fatal(err)
			}
			s := ParseScreen(string(raw))
			// None of these status lines show auto, plan, or accept-edits.
			// working and tool_use are agent states, not permission modes.
			if s.PermissionMode != "" {
				t.Errorf("PermissionMode = %q, want empty", s.PermissionMode)
			}
			switch tt.kind {
			case "":
				if s.InputVisible != tt.input || s.Dialog != nil || (tt.checkDraft && s.Draft != tt.draft) {
					t.Errorf("screen = %+v, want input %t draft %q (check %t) and no dialog", s, tt.input, tt.draft, tt.checkDraft)
				}
			case "form":
				d := s.Dialog
				if s.InputVisible || s.Draft != "" || d == nil || d.Form == nil || d.Approval != nil || !strings.Contains(d.Question, tt.text) {
					t.Errorf("screen = %+v, want a question form containing %q", s, tt.text)
				}
			case "approval":
				d := s.Dialog
				if s.InputVisible || s.Draft != "" || d == nil || d.Form != nil || d.Approval == nil {
					t.Errorf("screen = %+v, want an approval dialog", s)
					break
				}
				if !strings.Contains(d.Approval.Summary, tt.text) && !strings.Contains(d.Approval.Command, tt.text) {
					t.Errorf("approval subject summary %q command %q, want %q", d.Approval.Summary, d.Approval.Command, tt.text)
				}
			default:
				t.Fatalf("unknown kind %q", tt.kind)
			}
		})
	}
	paths, err := filepath.Glob(filepath.Join(footerFixtureDir, "*.ansi"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, path := range paths {
		got = append(got, filepath.Base(path))
	}
	slices.Sort(got)
	slices.Sort(names)
	if !slices.Equal(got, names) {
		t.Fatalf("fixture coverage: files %q, test cases %q", got, names)
	}
}
