package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// AskUserQuestion waits in the transcript as a tool_use, written as the
// form comes up, until its tool_result or a later turn. Its input has
// every question of the form; the screen shows one at a time (form.go).

var _ agent.QuestionForms = (*Adapter)(nil)

const (
	// How far back a watch starts in a long transcript: older calls belong
	// to turns long over.
	askTail = 4 << 20
	// Bound the number of parallel calls in one assistant message.
	askKeep = 8
)

// askQuestions reads AskUserQuestion's input.
func askQuestions(input json.RawMessage) *pb.Questions {
	var q struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
				Preview     string `json:"preview"`
			} `json:"options"`
		} `json:"questions"`
	}
	json.Unmarshal(input, &q)
	qs := &pb.Questions{}
	for _, x := range q.Questions {
		pq := &pb.Question{Header: x.Header, Question: x.Question, MultiSelect: x.MultiSelect}
		for _, o := range x.Options {
			// Claude's multi-select layout only shows labels and descriptions.
			if x.MultiSelect {
				o.Preview = ""
			}
			pq.Options = append(pq.Options, &pb.QuestionOption{Label: o.Label, Description: o.Description, Preview: o.Preview})
		}
		qs.Questions = append(qs.Questions, pq)
	}
	return qs
}

// WatchForms follows a transcript for AskUserQuestion calls waiting for
// their result.
func (a *Adapter) WatchForms(path string) agent.FormWatch { return &askWatch{path: path} }

type askWatch struct {
	path      string
	off       int64
	rest      []byte
	messageID string // assistant message containing the waiting calls
	waiting   []agent.FormCall
}

func (w *askWatch) Waiting() (*agent.FormCall, error) {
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
		w.off, w.rest, w.waiting, w.messageID = 0, nil, nil, ""
	}
	start, skip := w.off, false
	if start == 0 && size > askTail {
		start, skip = size-askTail, true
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
	if len(w.waiting) == 0 {
		return nil, nil
	}
	c := w.waiting[len(w.waiting)-1]
	return &c, nil
}

func (w *askWatch) line(l []byte) {
	if len(w.waiting) == 0 && !bytes.Contains(l, []byte(`"`+toolAskUserQuestion+`"`)) {
		return
	}
	var r record
	if json.Unmarshal(l, &r) != nil || r.Message == nil || r.IsSidechain {
		return
	}
	blocks := contentBlocks(r.Message.Content)
	switch r.Type {
	case "assistant":
		id := r.Message.ID
		if id != "" && w.messageID != "" && id != w.messageID {
			w.waiting = nil
		}
		if len(w.waiting) == 0 || id != "" {
			w.messageID = id
		}
	case "user":
		// An unrelated tool_result may be a sibling of the question.
		// Any other user input starts a new turn, including mixed content.
		if len(blocks) == 0 || slices.ContainsFunc(blocks, func(b block) bool { return b.Type != "tool_result" }) {
			w.waiting = nil
			return
		}
	default:
		return
	}
	for _, b := range blocks {
		switch {
		case r.Type == "assistant" && b.Type == "tool_use" && b.Name == toolAskUserQuestion && b.ID != "":
			if !slices.ContainsFunc(w.waiting, func(c agent.FormCall) bool { return c.ID == b.ID }) {
				w.waiting = append(w.waiting, agent.FormCall{ID: b.ID, Questions: askQuestions(b.Input)})
				if len(w.waiting) > askKeep {
					w.waiting = w.waiting[1:]
				}
			}
		case b.Type == "tool_result":
			w.waiting = slices.DeleteFunc(w.waiting, func(c agent.FormCall) bool { return c.ID == b.ToolUseID })
		}
	}
}
