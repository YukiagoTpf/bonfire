package agy

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

func readScreenFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRealBranchStatus(t *testing.T) {
	assertScreenState(t, readScreenFixture(t, "footer/real-idle-branch-2row.ansi"),
		&screen.State{InputVisible: true, PermissionMode: "auto"}, true)
}

func TestExistingScreenFixtures(t *testing.T) {
	type result struct {
		input, empty        bool
		draft, mode, dialog string
	}
	var covered []string
	for _, tc := range []struct {
		paths string
		want  result
	}{
		{"idle.ansi", result{input: true, mode: "auto"}},
		{"working.ansi screens/deliver_queued.ansi.txt screens/deliver_working_empty.ansi.txt" +
			" ask/after-submit.ansi ask/single-after.ansi ask/skip-after-esc2.ansi", result{input: true, empty: true, mode: "auto"}},
		{"draft.ansi", result{input: true, draft: "BONFIRE_AGY_DRAFT", mode: "auto"}},
		{"resume-plan.ansi", result{input: true, mode: "plan"}},
		{"screens/deliver_oneline.ansi.txt", result{input: true, draft: "reply with the word done", mode: "auto"}},
		{"screens/interrupt_empty.ansi.txt", result{empty: true}},
		{"model-overlay.ansi screens/deliver_wrapped.ansi.txt ask/perm-cmd-amend.ansi" +
			" ask/perm-cmd-no-amend.ansi ask/perm-cmd-no-typed.ansi", result{}},
		{"trust.ansi", result{dialog: "Accessing workspace"}},
		{"ask/perm-cmd.ansi ask/perm-narrow-cmd.ansi", result{dialog: "Command"}},
		{"ask/perm-edit.ansi", result{dialog: "Create file"}},
		{"ask/perm-edit-existing.ansi", result{dialog: "Pending edit"}},
		{"ask/single-one.ansi ask/single-writein-open.ansi ask/single-writein-typed.ansi" +
			" ask/narrow-both-cursor1.ansi ask/narrow-both-cursor2.ansi", result{dialog: "Question 1/1"}},
		{"ask/skip-before.ansi ask/narrow-q1-cursor1.ansi ask/narrow-q1-cursor2.ansi", result{dialog: "Question 1/2"}},
		{"ask/skip-after-esc1.ansi ask/narrow-multi.ansi ask/comma-q2.ansi ask/comma-ticked.ansi", result{dialog: "Question 2/2"}},
		{"ask/q1-single.ansi ask/q1-down.ansi ask/q1-back.ansi", result{dialog: "Question 1/3"}},
		{"ask/q2-multi.ansi ask/q2-toggled.ansi ask/q2-writein-cursor.ansi ask/q2-writein-enter.ansi" +
			" ask/q2-writein-typed.ansi ask/q2-back.ansi", result{dialog: "Question 2/3"}},
		{"ask/q3-after-writein.ansi ask/q3-again.ansi ask/q3-large.ansi", result{dialog: "Question 3/3"}},
		{"ask/four-q1.ansi", result{dialog: "Question 1/4"}},
		{"ask/four-q2.ansi", result{dialog: "Question 2/4"}},
		{"ask/four-q3.ansi", result{dialog: "Question 3/4"}},
		{"ask/four-q4.ansi", result{dialog: "Question 4/4"}},
		{"footer/custom-repo-idle.ansi footer/custom-repo-working.ansi footer/custom-repo-wt-idle.ansi" +
			" footer/custom-plain-idle.ansi footer/custom-plain-repo-idle.ansi footer/one-line-repo-idle.ansi" +
			" footer/stock-repo-idle.ansi footer/stock-repo-working.ansi", result{input: true, empty: true}},
		{"footer/real-idle-branch-2row.ansi", result{input: true, empty: true, mode: "auto"}},
		{"footer/custom-repo-draft.ansi footer/stock-repo-draft.ansi", result{input: true, draft: "draft line"}},
		{"footer/custom-repo-draft-wrap.ansi footer/custom-repo-model.ansi footer/custom-repo-question-mark.ansi" +
			" footer/custom-repo-slash.ansi footer/stock-repo-slash.ansi", result{}},
		{"footer/custom-repo-question.ansi footer/custom-plain-question.ansi footer/one-line-repo-question.ansi" +
			" footer/stock-repo-question.ansi", result{dialog: "Question 1/2"}},
		{"footer/custom-repo-permission.ansi footer/custom-plain-permission.ansi footer/custom-plain-repo-permission.ansi" +
			" footer/one-line-repo-permission.ansi footer/stock-repo-permission.ansi", result{dialog: "Command"}},
	} {
		for _, path := range strings.Fields(tc.paths) {
			covered = append(covered, filepath.FromSlash("testdata/"+path))
			t.Run(path, func(t *testing.T) {
				st, _, empty := parseScreen(readScreenFixture(t, path))
				got := result{input: st.InputVisible, empty: empty, draft: st.Draft, mode: st.PermissionMode}
				if st.Dialog != nil {
					got.dialog = st.Dialog.Header
				}
				lines := 0
				if tc.want.draft != "" {
					lines = 1
				}
				if got != tc.want || st.DraftLines != lines || st.Suggestion != "" {
					t.Fatalf("got %+v, draft lines %d, suggestion %q; want %+v, draft lines %d, no suggestion",
						got, st.DraftLines, st.Suggestion, tc.want, lines)
				}
			})
		}
	}
	var fixtures []string
	for _, pattern := range []string{"testdata/*.ansi", "testdata/screens/*.ansi.txt", "testdata/ask/*.ansi", "testdata/footer/*.ansi"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, files...)
	}
	slices.Sort(fixtures)
	slices.Sort(covered)
	if !slices.Equal(fixtures, covered) {
		t.Fatalf("recorded screen coverage: got %q, want %q", covered, fixtures)
	}
}

func TestCustomScreenStatus(t *testing.T) {
	const stock = "\x1b[0m\x1b[38;5;8m? for shortcuts   \x1b[0m\x1b[2mGemini 4 Neon · high\x1b[0m"
	for _, status := range []struct {
		name, rows, mode string
	}{
		{"branch first", "󰊢 main ~1  󱙺 Gemini\n5h 13%  󰒓 plan", "plan"},
		{"folder first", "󰝰 project  󱙺 Gemini  󰒓 auto · sandbox", "auto"},
		{"worktree first", "\x1b[32m󰙅 feature  󱙺 Gemini  󰒓 accept-edits\x1b[0m", "accept-edits"},
		{"plain text", "status ok", ""},
		{"branch without icons", "navigate-tools", ""},
		{"three rows", "main · Gemini\ncontext 11%\n󰒓 auto · sandbox", "auto"},
		{"fallback", "antigravity", ""},
		{"stock", stock, ""},
		{"empty status", "", ""},
	} {
		t.Run(status.name, func(t *testing.T) {
			t.Run("idle", func(t *testing.T) {
				idle := replaceScreenStatus(readScreenFixture(t, "idle.ansi"), 2, status.rows)
				assertScreenState(t, idle, &screen.State{InputVisible: true, PermissionMode: status.mode}, false)
			})
			for _, path := range []string{
				"ask/single-one.ansi", "ask/single-writein-typed.ansi",
				"ask/perm-cmd.ansi", "ask/perm-edit.ansi", "ask/perm-edit-existing.ansi",
				"trust.ansi",
			} {
				t.Run(path, func(t *testing.T) {
					raw := readScreenFixture(t, path)
					want, wantForm, _ := parseScreen(raw)
					if want.Dialog == nil {
						t.Fatal("fixture must have a dialog")
					}
					statusRows := 2
					if path == "trust.ansi" {
						statusRows = 1
					}
					variant := replaceScreenStatus(raw, statusRows, status.rows)
					assertScreenState(t, variant, want, false)
					if _, form, _ := parseScreen(variant); !reflect.DeepEqual(form, wantForm) {
						t.Errorf("form = %+v, want %+v", form, wantForm)
					}
				})
			}
		})
	}
}

func TestDenialEditorWithCustomStatus(t *testing.T) {
	prompt := readScreenFixture(t, "ask/perm-cmd.ansi")
	original := ParseScreen(prompt).Dialog
	if original == nil {
		t.Fatal("fixture must have a dialog")
	}
	raw := readScreenFixture(t, "ask/perm-cmd-no-typed.ansi")
	editor := replaceScreenStatus(raw, 2, "main\ncontext 11%\n5h 13%")
	if draft, ok := denialEditor(editor, original); draft != "skip the command, just create note.md" || !ok {
		t.Fatalf("denial editor = %q, %t", draft, ok)
	}
}

func TestScreenStatusGuards(t *testing.T) {
	const coloredPrompt = "\x1b[38;2;138;180;248m>\x1b[0m\n"
	frame := rule + coloredPrompt + rule
	status := "󰝰 project  󱙺 Gemini"
	for _, tc := range []struct{ name, raw string }{
		{"selection marker", frame + "> Gemini\n" + status},
		{"numbered option", frame + "1. Gemini\n" + status},
		{"navigate hint", frame + "↑/↓ Navigate\n" + status},
		{"select hint", frame + "enter Select\n" + status},
		{"back hint", frame + "esc Go Back\n" + status},
		{"four rows", frame + "main\ncontext\nquota\n" + status},
		{"initializing first", frame + "initializing\n" + status},
		{"initializing last", frame + status + "\nusage · initializing"},
		{"wrapped draft", rule + coloredPrompt + "  local text\n" + rule + status},
		{"oversized", strings.Repeat("x", maxScreenBytes) + "\n" + frame + status},
		{"missing frame in tail", frame + strings.Repeat("\n", 512) + status},
		{"model overlay", readScreenFixture(t, "model-overlay.ansi")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertScreenState(t, tc.raw, &screen.State{}, false)
		})
	}
	assertScreenState(t, rule+">\n"+rule+"status ok", &screen.State{}, true)
}

func replaceScreenStatus(raw string, rows int, status string) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(raw, "\r\n", "\n"), "\n"), "\n")
	return strings.Join(lines[:len(lines)-rows], "\n") + "\n" + status
}

func assertScreenState(t *testing.T, raw string, want *screen.State, wantEmpty bool) {
	t.Helper()
	got, _, empty := parseScreen(raw)
	if !reflect.DeepEqual(got, want) || empty != wantEmpty {
		t.Fatalf("screen = %+v, emptyPrompt=%t; want %+v, emptyPrompt=%t", got, empty, want, wantEmpty)
	}
}
