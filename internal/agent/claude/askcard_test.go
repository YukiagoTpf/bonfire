package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// These calls and visible panes were recorded from Claude Code 2.1.325.
func recordedAsk(t *testing.T, name string) ([]string, *pb.Questions) {
	t.Helper()
	b, err := os.ReadFile("testdata/askcard_" + name + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(string(b)), "\n")
	var r record
	if err := json.Unmarshal([]byte(rows[0]), &r); err != nil {
		t.Fatal(err)
	}
	return rows, askQuestions(contentBlocks(r.Message.Content)[0].Input)
}

func TestAskFormRecordedScreens(t *testing.T) {
	_, qs := recordedAsk(t, "panel")
	_, accepted := recordedAsk(t, "accepted")
	_, plain := recordedAsk(t, "plain")
	_, multi := recordedAsk(t, "multi")
	for _, tc := range []struct {
		name string
		qs   *pb.Questions
		step int
	}{
		{"panel_q1", accepted, 0}, {"panel_q2", qs, 1}, {"panel_q2_answered", accepted, 1},
		{"plain_q1", plain, 0}, {"plain_q2", plain, 1}, {"panel_multi", multi, 0},
		{"panel_review", accepted, 2}, {"plain_review", plain, 2},
	} {
		for _, format := range []string{"ansi", "text"} {
			t.Run(tc.name+"/"+format, func(t *testing.T) {
				st := ParseScreen(screenFixture(t, "askcard_"+tc.name, format))
				d := st.Dialog
				if d == nil || d.Form == nil || st.InputVisible {
					t.Fatal("question form missing")
				}
				if len(d.Form.Headers) != len(tc.qs.Questions) {
					t.Fatalf("headers %q", d.Form.Headers)
				}
				for i, h := range d.Form.Headers {
					if h != tc.qs.Questions[i].Header {
						t.Fatalf("header %d = %q", i, h)
					}
				}
				if (format == "ansi" || d.Form.Review()) && d.Form.Step != tc.step {
					t.Fatalf("active tab %d, want %d", d.Form.Step, tc.step)
				}
				if tc.step == len(tc.qs.Questions) {
					for _, q := range tc.qs.Questions {
						if !strings.Contains(d.Detail, q.Question+" → "+q.Options[0].Label) {
							t.Fatalf("review %q", d.Detail)
						}
					}
					return
				}
				q := d.Questions().GetQuestions()[0]
				want := proto.CloneOf(tc.qs.Questions[tc.step])
				// Without ANSI the active tab's background cannot supply a header.
				if format == "text" && d.Form.Step < 0 {
					want.Header = ""
				}
				if !proto.Equal(q, want) {
					t.Fatalf("screen question %v\ntranscript      %v", q, want)
				}
				if len(d.Options) != len(want.Options)+1 || d.Options[len(d.Options)-1].Kind != "type_something" {
					t.Fatalf("free-text row or option count: %+v", d.Options)
				}
			})
		}
	}
}

func TestAskFormReplyScreens(t *testing.T) {
	for _, name := range []string{"panel_rejected", "panel_stream", "panel_idle", "panel_picker", "panel_answered", "plain_answered"} {
		for _, format := range []string{"ansi", "text"} {
			st := ParseScreen(screenFixture(t, "askcard_"+name, format))
			if st.Dialog != nil || !st.InputVisible {
				t.Errorf("%s/%s: dialog %v, input visible %v", name, format, st.Dialog, st.InputVisible)
			}
		}
	}
}

func TestAnswerFormWithPanel(t *testing.T) {
	_, qs := recordedAsk(t, "accepted")
	d := &formDriver{t: t, cur: "askcard_panel_q1", script: map[string]string{
		"askcard_panel_q1 enter":          "askcard_panel_q2_answered",
		"askcard_panel_q2_answered enter": "askcard_panel_review",
		"askcard_panel_review enter":      "askcard_panel_answered",
	}}
	var answers []*pb.Answer
	for _, q := range qs.Questions {
		answers = append(answers, answer(q.Question, "", q.Options[0].Label))
	}
	if err := (&Adapter{}).AnswerForm(context.Background(), d, qs, answers); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.sent, " "); got != "enter enter enter" {
		t.Fatalf("pressed %s", got)
	}
}

func TestAskWatchTurnEnds(t *testing.T) {
	rows, _ := recordedAsk(t, "rejection")
	for _, tc := range []struct {
		name, next string
		waiting    bool
	}{
		{"reject", rows[1], false},
		{"later assistant", rows[2], false},
		{"another user", `{"type":"user","message":{"content":"please continue"}}`, false},
		{"mixed user", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"other"},{"type":"text","text":"new turn"}]}}`, false},
		{"other result", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"other"}]}}`, true},
		{"same assistant", `{"type":"assistant","message":{"id":"msg_ask","content":[{"type":"text","text":"another block"}]}}`, true},
		{"sidechain", `{"type":"assistant","isSidechain":true,"message":{"id":"side","content":[]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "turn.jsonl")
			if err := os.WriteFile(path, []byte(rows[0]+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			w := (&Adapter{}).WatchForms(path)
			if c, err := w.Waiting(); err != nil || c == nil {
				t.Fatalf("call %v, %v", c, err)
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString(tc.next + "\n"); err != nil {
				t.Fatal(err)
			}
			f.Close()
			if c, err := w.Waiting(); err != nil || (c != nil) != tc.waiting {
				t.Fatalf("waiting = %v, err = %v", c != nil, err)
			}
		})
	}
}

func TestScreenRejectsProsePickers(t *testing.T) {
	rule := strings.Repeat("─", 50)
	for name, body := range map[string]string{
		"no footer":       " ❯ 1. First\n   2. Next",
		"distant footer":  " ❯ 1. First\n   2. Next\nFinished.\nAnother paragraph.\nOne more.\nEnter to select",
		"quoted footer":   " ❯ First\n   Next\nHe wrote Enter to select in the guide.",
		"wrapped option":  " ❯ First\n     continues on a second line\n   Next\nEnter to select",
		"narrow wrap":     strings.Repeat("─", 24) + "\nChoose\n\n ❯ Some words that fill\n   this line\n   Next\nEnter to select",
		"long list":       " ❯ First\n" + strings.Repeat("   another line\n", 11) + "Enter to select",
		"wide prose":      " ❯ First\n   " + strings.Repeat("文", 80) + "\nEnter to select",
		"inside composer": rule + "\n❯ A draft\n ❯ 1. First\n   2. Next\nEnter to select\n" + rule,
	} {
		if d := ParseScreen(body).Dialog; d != nil {
			t.Errorf("%s: opened %d options", name, len(d.Options))
		}
	}
}
