package codex

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Codex asks some questions without stopping (request_user_input_async):
// the rollout gets an agent message with "delivery": "async" and the
// questions, and Codex works on. The TUI shows them over the prompt box
// ("? 1 question"); an answer is a user message holding the reply
// envelope, which the TUI shows as "↪ Re: question" and the model reads
// as the answer:
//
//	<send_user_message_question_reply>[{"answer":"blue","question":"Pick a color",
//	"questionItemId":"[\"request_user_input_async\",\"call_1\",0]"}]</send_user_message_question_reply>
//
// The question id is the tool name, the message id and the question's
// place, as JSON (Codex 0.166, tui/src/bottom_pane/async_questions and
// context-fragments/src/answered_question.rs).

const (
	questionReplyEnd  = "</send_user_message_question_reply>"
	asyncQuestionTool = "request_user_input_async"
	// How far back a watch starts in a long rollout: older questions
	// belong to turns long over.
	questionTail = 4 << 20
	// What a reply may sit behind, sent from an IDE.
	ideRequest = "\n## My request for Codex:\n"
)

var _ agent.AsyncQuestions = (*Adapter)(nil)

// WatchQuestions follows a rollout for async questions still waiting.
func (a *Adapter) WatchQuestions(path string) agent.QuestionWatch {
	return &questionWatch{path: path, ended: map[string]bool{}}
}

// AnswerMessage builds the reply envelope, on one line.
func (a *Adapter) AnswerMessage(qs []agent.AsyncQuestion, answers map[string]string) string {
	type reply struct {
		Answer         string `json:"answer"`
		Question       string `json:"question"`
		QuestionItemID string `json:"questionItemId"`
	}
	var rs []reply
	for _, q := range qs {
		if ans := strings.TrimSpace(answers[q.ID]); ans != "" {
			rs = append(rs, reply{Answer: ans, Question: replyQuestion(q.Title), QuestionItemID: q.ID})
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(rs)
	return questionReplyTag + quietMentions(strings.TrimSpace(b.String())) + questionReplyEnd
}

// replyQuestion shortens a question as Codex does in its replies: at most
// 512 bytes, on one line.
func replyQuestion(s string) string {
	if len(s) > 512 {
		n := 512
		for n > 0 && s[n]&0xC0 == 0x80 {
			n--
		}
		s = s[:n]
	}
	return strings.NewReplacer("\n", " ", "\r", " ").Replace(s)
}

// quietMentions escapes "@" and "$" where a word starts: typed into
// Codex's prompt box they would open its file or skill picker, and Enter
// would pick from it instead of sending. JSON reads "@" as "@".
func quietMentions(s string) string {
	return strings.NewReplacer(` @`, ` @`, `"@`, `"@`, ` $`, ` $`, `"$`, `"$`).Replace(s)
}

// questionID is Codex's id for the i-th question of a message.
func questionID(message string, i int) string {
	b, _ := json.Marshal([]any{asyncQuestionTool, message, i})
	return string(b)
}

// questionWatch reads a rollout from where it stopped. A question waits
// until a reply names it, or until the user moves on: a message that is
// not a reply, after the turn that asked has ended. (Codex's TUI drops its
// questions at the end of the turn, but the model takes a reply as the
// answer whenever it comes.)
type questionWatch struct {
	path    string
	off     int64
	rest    []byte
	waiting []agent.AsyncQuestion
	// Questions whose turn has ended.
	ended map[string]bool
}

func (w *questionWatch) Waiting() ([]agent.AsyncQuestion, error) {
	f, err := os.Open(w.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	if size < w.off {
		// Replaced: start over.
		w.off, w.rest, w.waiting, w.ended = 0, nil, nil, map[string]bool{}
	}
	start, skip := w.off, false
	if start == 0 && size > questionTail {
		start, skip = size-questionTail, true
	}
	if size > start {
		buf := make([]byte, size-start)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return nil, err
		}
		data := append(w.rest, buf...)
		if skip {
			// Started mid-line.
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				data = data[i+1:]
			} else {
				data = nil
			}
		}
		for {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				break
			}
			w.line(data[:i])
			data = data[i+1:]
		}
		w.rest = append([]byte(nil), data...)
		w.off = size
	}
	return slices.Clone(w.waiting), nil
}

func (w *questionWatch) line(l []byte) {
	switch {
	case bytes.Contains(l, []byte(`"delivery":"async"`)):
		w.asked(l)
	case bytes.Contains(l, []byte(`"type":"UserMessage"`)):
		w.said(l)
	case bytes.Contains(l, []byte(`"type":"task_complete"`)), bytes.Contains(l, []byte(`"type":"turn_aborted"`)):
		for _, q := range w.waiting {
			w.ended[q.ID] = true
		}
	}
}

// completed decodes an item_completed record's item.
func completed(l []byte, it any) bool {
	var r struct {
		Type    string `json:"type"`
		Payload struct {
			Type string          `json:"type"`
			Item json.RawMessage `json:"item"`
		} `json:"payload"`
	}
	if json.Unmarshal(l, &r) != nil || r.Type != "event_msg" || r.Payload.Type != "item_completed" {
		return false
	}
	return json.Unmarshal(r.Payload.Item, it) == nil
}

func (w *questionWatch) asked(l []byte) {
	var it struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Delivery  string `json:"delivery"`
		Questions []struct {
			Title   string   `json:"title"`
			Options []string `json:"options"`
		} `json:"questions"`
	}
	if !completed(l, &it) || it.Type != "AgentMessage" || it.Delivery != "async" {
		return
	}
	for i, q := range it.Questions {
		id := questionID(it.ID, i)
		if strings.TrimSpace(q.Title) == "" || slices.ContainsFunc(w.waiting, func(x agent.AsyncQuestion) bool { return x.ID == id }) {
			continue
		}
		w.waiting = append(w.waiting, agent.AsyncQuestion{ID: id, Group: it.ID, Title: q.Title, Options: q.Options})
	}
}

func (w *questionWatch) said(l []byte) {
	var it struct {
		Type    string `json:"type"`
		Content []text `json:"content"`
	}
	if !completed(l, &it) || it.Type != "UserMessage" {
		return
	}
	t := strings.TrimSpace(joinText(it.Content))
	if ids, ok := replyIDs(t); ok {
		// Older replies name the whole message.
		w.drop(func(q agent.AsyncQuestion) bool { return slices.Contains(ids, q.ID) || slices.Contains(ids, q.Group) })
		return
	}
	if t != "" {
		w.drop(func(q agent.AsyncQuestion) bool { return w.ended[q.ID] })
	}
}

func (w *questionWatch) drop(gone func(agent.AsyncQuestion) bool) {
	w.waiting = slices.DeleteFunc(w.waiting, func(q agent.AsyncQuestion) bool {
		if gone(q) {
			delete(w.ended, q.ID)
			return true
		}
		return false
	})
}

// replyIDs reads the question ids a reply envelope answers.
func replyIDs(t string) ([]string, bool) {
	if i := strings.LastIndex(t, ideRequest); i >= 0 {
		t = strings.TrimSpace(t[i+len(ideRequest):])
	}
	body, ok := strings.CutPrefix(t, questionReplyTag)
	if !ok {
		return nil, false
	}
	body = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), questionReplyEnd))
	type reply struct {
		ID string `json:"questionItemId"`
	}
	var many []reply
	if json.Unmarshal([]byte(body), &many) != nil {
		var one reply
		if json.Unmarshal([]byte(body), &one) != nil {
			return nil, true
		}
		many = []reply{one}
	}
	var ids []string
	for _, r := range many {
		ids = append(ids, r.ID)
	}
	return ids, true
}
