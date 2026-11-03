package claude

import (
	"os"
	"strings"
	"testing"
)

func screenFixture(t *testing.T, name, format string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/screens/" + name + "." + format + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestScreenInputBox(t *testing.T) {
	cases := []struct {
		name  string
		draft string
		lines int
	}{
		{"idle_fresh", "", 0}, // gray "Try ..." suggestion is not a draft
		{"idle_done", "", 0},
		{"working", "", 0},
		{"idle_draft", "half typed draft here", 1},
		{"idle_draft_multiline", "first line\nsecond line", 2},
	}
	for _, c := range cases {
		st := ParseScreen(screenFixture(t, c.name, "ansi"))
		if st.Dialog != nil {
			t.Errorf("%s: unexpected dialog %+v", c.name, st.Dialog)
			continue
		}
		if !st.InputVisible || st.Draft != c.draft || st.DraftLines != c.lines {
			t.Errorf("%s: input=%v draft=%q lines=%d, want %q/%d", c.name, st.InputVisible, st.Draft, st.DraftLines, c.draft, c.lines)
		}
	}
}

func TestScreenPlainTextTreatsSuggestionAsDraft(t *testing.T) {
	// Without colors a gray suggestion looks like typed text; callers must
	// read the ANSI format.
	st := ParseScreen(screenFixture(t, "idle_fresh", "text"))
	if st.Draft == "" {
		t.Fatal("plain text: expected the suggestion to show up as a draft")
	}
}

func TestScreenDialogs(t *testing.T) {
	cases := []struct {
		name     string
		header   string
		question string
		labels   []string
		cursor   int
		kinds    map[int]string
	}{
		{"dialog_permission", "Bash command", "Do you want to proceed?",
			[]string{"Yes", "Yes, and always allow access to /home/me/proj from this project", "Yes, and switch to auto mode", "No"}, 0, nil},
		{"dialog_permission_cursor2", "Bash command", "Do you want to proceed?", nil, 1, nil},
		// Claude's question form: the header is the question's, "Chat about
		// this" (it drops the question) is not an option (form_test.go).
		{"dialog_question", "Color", "Pick a color",
			[]string{"Red", "Blue", "Type something."}, 0, map[int]string{2: "type_something"}},
		{"dialog_question_multi", "Toppings", "Which toppings?",
			[]string{"Cheese", "Olives", "Basil", "Type something."}, 0, map[int]string{3: "type_something"}},
		{"dialog_question_submit", "", "Ready to submit your answers?", []string{"Submit answers", "Cancel"}, 0, nil},
		{"dialog_plan", "Ready to code?", "Claude has written up a plan and is ready to execute. Would you like to proceed?",
			[]string{"Yes, and use auto mode", "Yes, manually approve edits", "Tell Claude what to change"}, 0, nil},
		{"dialog_trust", "Accessing workspace:", "", []string{"No, exit", "Yes, I trust this folder"}, 0, nil},
		{"dialog_trust_narrow", "Accessing workspace:",
			"Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this folder first.",
			[]string{"No, exit", "Yes, I trust this folder"}, 0, nil},
		{"dialog_trust_windows", "Accessing workspace:",
			"Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this folder first.",
			[]string{"No, exit", "Yes, I trust this folder"}, 0, nil},
	}
	for _, c := range cases {
		st := ParseScreen(screenFixture(t, c.name, "ansi"))
		d := st.Dialog
		if d == nil {
			t.Errorf("%s: no dialog found", c.name)
			continue
		}
		if c.header != "" && d.Header != c.header {
			t.Errorf("%s: header %q, want %q", c.name, d.Header, c.header)
		}
		if c.question != "" && d.Question != c.question {
			t.Errorf("%s: question %q, want %q", c.name, d.Question, c.question)
		}
		if c.labels != nil {
			var got []string
			for _, o := range d.Options {
				got = append(got, o.Label)
			}
			if strings.Join(got, "|") != strings.Join(c.labels, "|") {
				t.Errorf("%s: options %q, want %q", c.name, got, c.labels)
			}
		}
		if d.Cursor != c.cursor {
			t.Errorf("%s: cursor %d, want %d", c.name, d.Cursor, c.cursor)
		}
		for i, k := range c.kinds {
			if d.Options[i].Kind != k {
				t.Errorf("%s: option %d kind %q, want %q", c.name, i, d.Options[i].Kind, k)
			}
		}
		if st.InputVisible || st.Draft != "" {
			t.Errorf("%s: a dialog must not report an input box", c.name)
		}
	}
}

func TestDialogRevIgnoresCursorButNotChecks(t *testing.T) {
	a := ParseScreen(screenFixture(t, "dialog_permission", "ansi")).Dialog
	b := ParseScreen(screenFixture(t, "dialog_permission_cursor2", "ansi")).Dialog
	if a.Rev != b.Rev {
		t.Fatal("moving the cursor must not change the rev")
	}
	m1 := ParseScreen(screenFixture(t, "dialog_question_multi", "ansi")).Dialog
	m2 := ParseScreen(screenFixture(t, "dialog_question_multi_checked", "ansi")).Dialog
	if m1.Rev == m2.Rev {
		t.Fatal("checking a box must change the rev")
	}
	if m2.Options[1].Check != "on" || m2.Options[0].Check != "off" {
		t.Fatalf("checkbox state %+v", m2.Options)
	}
}

func TestDialogWindowsPath(t *testing.T) {
	// Read from herdr on Windows; the path keeps its backslashes.
	d := ParseScreen(screenFixture(t, "dialog_trust_windows", "ansi")).Dialog
	if d.Detail != `C:\Users\me\projects\bonfire` {
		t.Fatalf("detail %q", d.Detail)
	}
}

func TestDialogKeys(t *testing.T) {
	d := ParseScreen(screenFixture(t, "dialog_permission_cursor2", "ansi")).Dialog // cursor on 2
	for key, want := range map[string]string{"1": "up enter", "2": "enter", "4": "down down enter"} {
		keys, err := d.KeysFor(key)
		if err != nil || strings.Join(keys, " ") != want {
			t.Errorf("KeysFor(%s) = %v, %v; want %s", key, keys, err, want)
		}
	}
	trust := ParseScreen(screenFixture(t, "dialog_trust", "ansi")).Dialog
	if keys, _ := trust.KeysFor("o2"); strings.Join(keys, " ") != "down enter" {
		t.Errorf("trust keys %v", keys)
	}
	if _, err := d.KeysFor("9"); err == nil {
		t.Error("unknown option must fail")
	}
}

func TestScreenSuggestion(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"idle_suggestion", "run the tests again"},
		{"idle_fresh", ""}, // an example, not a suggestion
		{"idle_done", ""},
		{"idle_draft", ""}, // typed text wins
	} {
		if got := ParseScreen(screenFixture(t, c.name, "ansi")).Suggestion; got != c.want {
			t.Errorf("%s: suggestion %q, want %q", c.name, got, c.want)
		}
	}
}
