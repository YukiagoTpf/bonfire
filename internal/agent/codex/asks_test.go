package codex

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// The records of testdata/async_questions.jsonl are shaped as Codex 0.166
// writes them (texts replaced): two questions asked together, one answered
// in the turn, the other left when the user moved on; then a question
// answered by an older reply that names the whole message.
func TestQuestionWatch(t *testing.T) {
	src, err := os.ReadFile("testdata/async_questions.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(src), "\n")
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := (&Adapter{}).WatchQuestions(path)
	upTo := 0
	waiting := func(n int) []string {
		t.Helper()
		for ; upTo < n; upTo++ {
			f.WriteString(lines[upTo])
		}
		qs, err := w.Waiting()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, q := range qs {
			ids = append(ids, q.ID)
		}
		return ids
	}
	q1a, q1b := `["request_user_input_async","call_q1",0]`, `["request_user_input_async","call_q1",1]`
	if got := waiting(5); !slices.Equal(got, []string{q1a, q1b}) {
		t.Fatalf("asked: %v", got)
	}
	qs, _ := w.Waiting()
	if qs[0].Title != "Pick a color" || !slices.Equal(qs[0].Options, []string{"red", "blue"}) || qs[1].Options != nil || qs[0].Group != "call_q1" {
		t.Fatalf("questions %+v", qs)
	}
	if got := waiting(6); !slices.Equal(got, []string{q1b}) {
		t.Fatalf("after the reply to the first: %v", got)
	}
	if got := waiting(7); !slices.Equal(got, []string{q1b}) {
		t.Fatalf("the end of the turn keeps it: %v", got)
	}
	if got := waiting(9); len(got) != 0 {
		t.Fatalf("a new prompt after the turn moves on: %v", got)
	}
	// A message mid-turn (steering) leaves the question waiting.
	q2 := `["request_user_input_async","call_q2",0]`
	if got := waiting(11); !slices.Equal(got, []string{q2}) {
		t.Fatalf("steered: %v", got)
	}
	if got := waiting(12); len(got) != 0 {
		t.Fatalf("an older reply names the message: %v", got)
	}
}

func TestQuestionWatchPartialAndReplaced(t *testing.T) {
	src, _ := os.ReadFile("testdata/async_questions.jsonl")
	lines := strings.SplitAfter(string(src), "\n")
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	asked := lines[3]
	os.WriteFile(path, []byte(strings.Join(lines[:3], "")+asked[:40]), 0o600)
	w := (&Adapter{}).WatchQuestions(path)
	if qs, _ := w.Waiting(); len(qs) != 0 {
		t.Fatalf("half a line: %v", qs)
	}
	os.WriteFile(path, []byte(strings.Join(lines[:4], "")), 0o600)
	if qs, _ := w.Waiting(); len(qs) != 2 {
		t.Fatalf("the rest of the line: %v", qs)
	}
	// Replaced by a shorter file: read again from the start.
	os.WriteFile(path, []byte(lines[0]), 0o600)
	if qs, _ := w.Waiting(); len(qs) != 0 {
		t.Fatalf("replaced: %v", qs)
	}
}

func TestAnswerMessage(t *testing.T) {
	qs := []agent.AsyncQuestion{
		{ID: `["request_user_input_async","call_q1",0]`, Group: "call_q1", Title: "Pick a color"},
		{ID: `["request_user_input_async","call_q1",1]`, Group: "call_q1", Title: "Who reviews it?\nName one person."},
	}
	msg := (&Adapter{}).AnswerMessage(qs, map[string]string{qs[0].ID: "blue & <green>", qs[1].ID: "@sam, then $lead\nthanks"})
	want := `<send_user_message_question_reply>[{"answer":"blue & <green>","question":"Pick a color","questionItemId":"[\"request_user_input_async\",\"call_q1\",0]"},` +
		`{"answer":"@sam, then $lead\nthanks","question":"Who reviews it? Name one person.","questionItemId":"[\"request_user_input_async\",\"call_q1\",1]"}]</send_user_message_question_reply>`
	if msg != want {
		t.Fatalf("got\n%s\nwant\n%s", msg, want)
	}
	if strings.Contains(msg, "\n") {
		t.Fatal("the message must be one line")
	}
	// Codex and the conversation read it back.
	ids, ok := replyIDs(msg)
	if !ok || !slices.Equal(ids, []string{qs[0].ID, qs[1].ID}) {
		t.Fatalf("ids %v %v", ids, ok)
	}
	if got := questionReply(msg); !strings.Contains(got, "「Pick a color」\nblue & <green>") || !strings.Contains(got, "@sam, then $lead") {
		t.Fatalf("shown as %q", got)
	}
	// Questions without an answer are left out.
	if msg := (&Adapter{}).AnswerMessage(qs, map[string]string{qs[1].ID: "Sam"}); strings.Contains(msg, "Pick a color") {
		t.Fatalf("unanswered question in %s", msg)
	}
}

// The reply as Codex writes it (with its closing tag) shows as the
// question and the answer.
func TestQuestionReplyShown(t *testing.T) {
	src, _ := os.ReadFile("testdata/async_questions.jsonl")
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(path, src, 0o600)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var replies []string
	for _, it := range b.Items {
		if it.Queued {
			replies = append(replies, it.Text)
		}
	}
	if len(replies) == 0 || replies[0] != "「Pick a color」\nblue" {
		t.Fatalf("replies %q", replies)
	}
}
