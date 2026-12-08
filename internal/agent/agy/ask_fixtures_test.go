package agy

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const askFixtureDir = "testdata/ask"

type recordedQuestion struct {
	text   string
	labels []string
	multi  bool
}

var (
	recordedColor = recordedQuestion{"Pick a color", []string{"Red", "Green", "Blue"}, false}
	recordedFruit = recordedQuestion{"Pick fruits", []string{"Apple", "Banana", "Cherry"}, true}
	recordedSize  = recordedQuestion{"Pick a size", []string{"Small", "Large"}, false}
	recordedPet   = recordedQuestion{"Pick a pet", []string{"Cat", "Dog"}, false}
	recordedDay   = recordedQuestion{"Pick a day", []string{"Mon", "Tue"}, false}
	recordedTime  = recordedQuestion{"Pick a time", []string{"AM", "PM"}, false}
	recordedShape = recordedQuestion{"Pick a shape", []string{"Circle", "Square"}, false}
	recordedShade = recordedQuestion{"Pick shades", []string{"Green, Lime", "Blue", "Red, Rose"}, true}
	recordedPlan  = recordedQuestion{"Pick a plan", []string{
		"(Recommended) 把侧边栏里同一台电脑的独行会话收成单独的一行，折叠时显示等你的圆点和数量，展开后每条会话仍留在原来的位置。",
		"把每个独行会话直接铺在项目下面，不折叠也不显示等你的数量。",
	}, false}
	recordedExtras = recordedQuestion{"Pick extras", []string{
		"(Recommended) 折叠后的那一行仍然能看出有人在工作，点开会在原处展开每一条会话，窄屏上长句子按宽度折成两三行。",
		"保持现在这样，每个会话单独占一行，长选项一律截断不换行。",
	}, true}
	recordedRow = recordedQuestion{"Pick a row", []string{
		"(Recommended) 把同一台电脑的独行会话收成单独的一行，折叠时显示等你的圆点和数量，展开后每条会话留在原来的位置。",
		"(Recommended) 把每个独行会话直接铺开在项目下面，不折叠，也不在行尾显示等你的圆点和数量。",
	}, false}
)

func readAskFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(askFixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkAskFixtureCoverage(t *testing.T, pattern string, names []string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(askFixtureDir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	for i, path := range paths {
		paths[i] = filepath.Base(path)
	}
	slices.Sort(paths)
	slices.Sort(names)
	if !slices.Equal(paths, names) {
		t.Fatalf("fixture coverage for %s: files %q, test cases %q", pattern, paths, names)
	}
}

func TestRecordedAskScreens(t *testing.T) {
	var names []string
	for _, tt := range []struct {
		name                string
		q                   recordedQuestion
		step, total, cursor int    // numbered as shown on screen
		checks              string // 1 means checked, 0 means unchecked
		saved               int    // 0 means no saved answer
		editor              bool
		draft               string
	}{
		{"q1-single", recordedColor, 1, 3, 1, "", 0, false, ""},
		{"q1-down", recordedColor, 1, 3, 2, "", 0, false, ""},
		{"q1-back", recordedColor, 1, 3, 2, "", 2, false, ""},
		{"q2-multi", recordedFruit, 2, 3, 1, "000", 0, false, ""},
		{"q2-toggled", recordedFruit, 2, 3, 3, "101", 0, false, ""},
		{"q2-writein-cursor", recordedFruit, 2, 3, 4, "101", 0, false, ""},
		{"q2-writein-enter", recordedFruit, 2, 3, 4, "101", 0, true, ""},
		{"q2-writein-typed", recordedFruit, 2, 3, 4, "101", 0, true, "also mango"},
		{"q2-back", recordedFruit, 2, 3, 4, "101", 4, false, ""},
		{"q3-after-writein", recordedSize, 3, 3, 1, "", 0, false, ""},
		{"q3-again", recordedSize, 3, 3, 1, "", 0, false, ""},
		{"q3-large", recordedSize, 3, 3, 2, "", 0, false, ""},
		{"single-one", recordedPet, 1, 1, 1, "", 0, false, ""},
		{"single-writein-open", recordedPet, 1, 1, 3, "", 0, true, ""},
		{"single-writein-typed", recordedPet, 1, 1, 3, "", 0, true, "a parrot, please"},
		{"skip-before", recordedDay, 1, 2, 1, "", 0, false, ""},
		{"skip-after-esc1", recordedTime, 2, 2, 1, "", 0, false, ""},
		{"four-q1", recordedColor, 1, 4, 1, "", 0, false, ""},
		{"four-q2", recordedFruit, 2, 4, 1, "000", 0, false, ""},
		{"four-q3", recordedSize, 3, 4, 1, "", 0, false, ""},
		{"four-q4", recordedPet, 4, 4, 1, "", 0, false, ""},
		{"narrow-q1-cursor1", recordedPlan, 1, 2, 1, "", 0, false, ""},
		{"narrow-q1-cursor2", recordedPlan, 1, 2, 2, "", 0, false, ""},
		{"narrow-multi", recordedExtras, 2, 2, 1, "00", 0, false, ""},
		{"narrow-both-cursor1", recordedRow, 1, 1, 1, "", 0, false, ""},
		{"narrow-both-cursor2", recordedRow, 1, 1, 2, "", 0, false, ""},
		{"comma-q2", recordedShade, 2, 2, 1, "000", 0, false, ""},
		{"comma-ticked", recordedShade, 2, 2, 2, "110", 0, false, ""},
	} {
		name := tt.name + ".ansi"
		names = append(names, name)
		t.Run(tt.name, func(t *testing.T) {
			ansi := string(readAskFixture(t, name))
			s := ParseScreen(ansi)
			d := s.Dialog
			if s.InputVisible || s.Draft != "" || d == nil || d.Form == nil || d.Approval != nil {
				t.Fatalf("want a question dialog, got %+v", s)
			}
			if d.Question != tt.q.text || d.Form.Step+1 != tt.step || len(d.Form.Headers) != tt.total || d.Form.Multi != tt.q.multi || d.Cursor+1 != tt.cursor || d.Rev == "" {
				t.Fatalf("dialog = %+v, form = %+v", d, d.Form)
			}
			if len(d.Options) != len(tt.q.labels)+1 {
				t.Fatalf("options = %+v", d.Options)
			}
			for i, label := range tt.q.labels {
				check := ""
				if tt.checks != "" {
					check = "off"
					if tt.checks[i] == '1' {
						check = "on"
					}
				}
				if o := d.Options[i]; o.Label != label || o.Check != check || o.Kind != "" {
					t.Errorf("option %d = %+v, want label %q and check %q", i+1, o, label, check)
				}
			}
			if o := d.Options[len(d.Options)-1]; o.Label != "Write-in..." || o.Kind != "type_something" || o.Check != "" {
				t.Errorf("write-in option = %+v", o)
			}
			_, f, _ := parseScreen(ansi)
			if f == nil {
				t.Fatal("missing internal form state")
			}
			if f.editor != tt.editor || f.draft != tt.draft {
				t.Errorf("write-in editor = %t, %q, want %t, %q", f.editor, f.draft, tt.editor, tt.draft)
			}
			for i, row := range f.rows {
				if row.answer != (i+1 == tt.saved) {
					t.Errorf("row %d saved = %t, want row %d saved", i+1, row.answer, tt.saved)
				}
			}
			if tt.name == "q2-back" && f.rows[3].label != "also mango" {
				t.Errorf("saved write-in = %q", f.rows[3].label)
			}
		})
	}
	const wideCommand = "echo hello > out.txt && cat out.txt"
	const narrowCommand = "echo this-is-a-very-long-command-line-written-so-the-permission-card-wraps-it-across-two-or-three-rows-inside-a-narrow-pane"
	for _, tt := range []struct {
		name, tool, summary, detail, grant string
		labels                             []string
	}{
		{"perm-cmd", "run_command", wideCommand, wideCommand, wideCommand, []string{"Yes, run command", "No, cancel"}},
		{"perm-narrow-cmd", "run_command", narrowCommand, "echo\nthis-is-a-very-long-command-line-written-so-the-permission-card-wraps-\nit-across-two-or-three-rows-inside-a-narrow-pane", "echo", []string{"Yes, run command", "No, cancel"}},
		{"perm-edit", "write_to_file", "/home/me/project/note.md +1", "/home/me/project/note.md  +1\n1  +  hi", "", []string{"Yes, allow creation", "No, deny creation"}},
		{"perm-edit-existing", "replace_file_content", "/home/me/project/note.md +1 -1", "/home/me/project/note.md  +1 -1\n1  -  hi\n1  +  bye", "", []string{"Yes, accept this change", "No, reject this change"}},
	} {
		name := tt.name + ".ansi"
		names = append(names, name)
		t.Run(tt.name, func(t *testing.T) {
			s := ParseScreen(string(readAskFixture(t, name)))
			d := s.Dialog
			if s.InputVisible || s.Draft != "" || d == nil || d.Form != nil || d.Approval == nil || d.Cursor != 0 || d.Rev == "" {
				t.Fatalf("want an approval with its cursor on once, got %+v", s)
			}
			a := d.Approval
			if a.Tool != tt.tool || a.Summary != tt.summary || a.Detail != tt.detail || a.Once != "1" || a.Deny != fmt.Sprint(len(d.Options)) {
				t.Errorf("approval = %+v", a)
			}
			labels := tt.labels
			var grants []screen.Grant
			if tt.grant != "" {
				session := "Yes, and always allow in this conversation for commands that start with '" + tt.grant + "'"
				always := "Yes, and always allow for commands that start with '" + tt.grant + "' (Persist to settings.json)"
				labels = []string{labels[0], session, always, labels[1]}
				grants = []screen.Grant{
					{Key: "2", Scope: pb.PermissionScope_PERMISSION_SCOPE_SESSION, Note: tt.grant, Label: session},
					{Key: "3", Scope: pb.PermissionScope_PERMISSION_SCOPE_ALWAYS, Note: tt.grant, Label: always},
				}
				if a.Command != tt.summary {
					t.Errorf("command = %q, want %q", a.Command, tt.summary)
				}
			}
			var gotLabels []string
			for _, o := range d.Options {
				gotLabels = append(gotLabels, o.Label)
			}
			if !slices.Equal(a.Grants, grants) || !slices.Equal(gotLabels, labels) {
				t.Errorf("options = %q, grants = %+v", gotLabels, a.Grants)
			}
		})
	}
	for _, tt := range []struct {
		name  string
		input bool
	}{
		{"after-submit", true}, {"single-after", true}, {"skip-after-esc2", true},
		{"perm-cmd-amend", false}, {"perm-cmd-no-amend", false}, {"perm-cmd-no-typed", false},
	} {
		name := tt.name + ".ansi"
		names = append(names, name)
		t.Run(tt.name, func(t *testing.T) {
			s := ParseScreen(string(readAskFixture(t, name)))
			if s.Dialog != nil || s.InputVisible != tt.input || s.Draft != "" {
				t.Fatalf("want no dialog and input visible = %t, got %+v", tt.input, s)
			}
		})
	}
	checkAskFixtureCoverage(t, "*.ansi", names)
}

func TestWatchRecordedAskTranscripts(t *testing.T) {
	var names []string
	for _, tt := range []struct {
		name    string
		qs      []recordedQuestion // expected after the planner line
		waiting bool               // still waiting at end of file
	}{
		{"waiting", []recordedQuestion{recordedColor, recordedFruit, recordedSize}, true},
		{"answered", []recordedQuestion{recordedColor, recordedFruit, recordedSize}, false},
		{"writein", []recordedQuestion{recordedPet}, false},
		{"skipped", []recordedQuestion{recordedDay, recordedTime}, false},
		{"comma", []recordedQuestion{recordedShape, recordedShade}, false},
		{"perm-denied", nil, false},
	} {
		name := "transcript-" + tt.name + ".jsonl"
		names = append(names, name)
		t.Run(tt.name, func(t *testing.T) {
			data := readAskFixture(t, name)
			path := filepath.Join(t.TempDir(), name)
			first := bytes.IndexByte(data, '\n') + 1
			second := first + bytes.IndexByte(data[first:], '\n') + 1
			if first == 0 || second <= first {
				t.Fatal("fixture is missing its user or planner line")
			}
			if err := os.WriteFile(path, data[:second], 0600); err != nil {
				t.Fatal(err)
			}
			w := (&Adapter{}).WatchForms(path)
			c, err := w.Waiting()
			if err != nil || (c == nil) != (tt.qs == nil) {
				t.Fatalf("Waiting after planner = %v, %v", c, err)
			}
			if c != nil {
				if id := fmt.Sprintf("agy-%d-0", first); c.ID != id {
					t.Errorf("call id = %q, want %q", c.ID, id)
				}
				qs := c.Questions.GetQuestions()
				if len(qs) != len(tt.qs) {
					t.Fatalf("questions = %v, want %d", qs, len(tt.qs))
				}
				for i, want := range tt.qs {
					q := qs[i]
					var labels []string
					for _, o := range q.GetOptions() {
						labels = append(labels, o.GetLabel())
					}
					if q.GetQuestion() != want.text || q.GetMultiSelect() != want.multi || !q.GetAllowCustom() || q.GetHeader() != "" || !slices.Equal(labels, want.labels) {
						t.Errorf("question %d = %v, want %+v with write-in", i+1, q, want)
					}
				}
			}
			// Observe the result before the next planner or user input can close the card.
			end := second
			for end < len(data) {
				nl := bytes.IndexByte(data[end:], '\n')
				if nl < 0 {
					t.Fatal("fixture has a partial record")
				}
				end += nl + 1
				if err := os.WriteFile(path, data[:end], 0600); err != nil {
					t.Fatal(err)
				}
				if call, err := w.Waiting(); err != nil || call != nil {
					t.Fatalf("Waiting after result or next turn = %v, %v", call, err)
				}
			}
			call, err := (&Adapter{}).WatchForms(filepath.Join(askFixtureDir, name)).Waiting()
			if err != nil || (call != nil) != tt.waiting {
				t.Fatalf("Waiting at end of file = %v, %v, want waiting = %t", call, err, tt.waiting)
			}
		})
	}
	checkAskFixtureCoverage(t, "transcript-*.jsonl", names)
}

func TestAnswerRecordedAskForms(t *testing.T) {
	read := func(name string) string { return string(readAskFixture(t, name+".ansi")) }
	q2 := read("q2-multi")
	apple := replaceFixtureRow(t, q2, "> 1. [ ] Apple", "> 1. [x] Apple")
	banana := replaceFixtureRow(t, replaceFixtureRow(t, apple, "> 1. [x] Apple", "  1. [x] Apple"), "  2. [ ] Banana", "> 2. [ ] Banana")
	cherry := replaceFixtureRow(t, replaceFixtureRow(t, banana, "> 2. [ ] Banana", "  2. [ ] Banana"), "  3. [ ] Cherry", "> 3. [ ] Cherry")
	single := read("single-one")
	dog := replaceFixtureRow(t, replaceFixtureRow(t, single, "> 1. Cat", "  1. Cat"), "  2. Dog", "> 2. Dog")
	writeIn := replaceFixtureRow(t, replaceFixtureRow(t, dog, "> 2. Dog", "  2. Dog"), "  3. Write-in...", "> 3. Write-in...")
	threeAnswers := []*pb.Answer{
		{Question: "Pick a color", Selected: []string{"Green"}},
		{Question: "Pick fruits", Selected: []string{"Apple", "Cherry"}, Text: "also mango"},
		{Question: "Pick a size", Selected: []string{"Large"}},
	}
	for _, tt := range []struct {
		name       string
		transcript string
		frames     []string
		keys       []string
		answers    []*pb.Answer
		finalReads int
	}{
		{"three questions from the transcript", "transcript-waiting.jsonl", []string{
			read("q1-single"), read("q1-down"), q2, apple, banana, cherry, read("q2-toggled"), read("q2-writein-cursor"),
			read("q2-writein-enter"), read("q2-writein-typed"), read("q3-after-writein"), read("q3-large"), read("after-submit"),
		}, []string{"down", "enter", "space", "down", "down", "space", "down", "enter", "type:also mango", "enter", "down", "enter"}, threeAnswers, 2},
		{"resume three questions with saved answers", "transcript-waiting.jsonl", []string{
			read("q3-after-writein"), read("q2-back"), read("q1-back"), read("q2-back"), read("q3-again"), read("q3-large"), read("after-submit"),
		}, []string{"left", "left", "right", "right", "down", "enter"}, threeAnswers, 2},
		{"single write-in from the screen", "", []string{single, dog, writeIn, read("single-writein-open"), read("single-writein-typed"), read("single-after")},
			[]string{"down", "down", "enter", "type:a parrot, please", "enter"}, []*pb.Answer{{Question: "Pick a pet", Text: "a parrot, please"}}, 2},
		{"narrow first step from the screen", "", []string{read("narrow-q1-cursor1"), read("narrow-q1-cursor2"), read("narrow-multi")},
			[]string{"down", "enter"}, []*pb.Answer{{Question: "Pick a plan", Selected: []string{recordedPlan.labels[1]}}}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &Adapter{}
			var qs *pb.Questions
			if tt.transcript != "" {
				c, err := a.WatchForms(filepath.Join(askFixtureDir, tt.transcript)).Waiting()
				if err != nil || c == nil {
					t.Fatalf("Waiting = %v, %v", c, err)
				}
				qs = c.Questions
			} else {
				d := ParseScreen(tt.frames[0]).Dialog
				if d == nil || d.Form == nil {
					t.Fatal("missing screen question")
				}
				qs = d.Questions()
			}
			d := &replayForm{t: t, frames: tt.frames, want: tt.keys}
			if err := a.AnswerForm(context.Background(), d, qs, tt.answers); err != nil || d.index != len(d.want) || d.reads < tt.finalReads {
				t.Fatalf("AnswerForm = %v, %d keys, %d final reads", err, d.index, d.reads)
			}
		})
	}
}

// Only the intervening arrow and checkbox states are missing from the captures.
// Change the affected row and keep the rest of the recorded frame.
func replaceFixtureRow(t *testing.T, ansi, from, to string) string {
	t.Helper()
	lines := strings.Split(ansi, "\n")
	rows := screen.Parse(ansi)
	for i, row := range rows {
		if strings.TrimRight(row.Text(), " ") == from {
			lines[i] = "\x1b[0m" + to
			return strings.Join(lines, "\n")
		}
	}
	t.Fatalf("recorded row %q not found", from)
	return ""
}
