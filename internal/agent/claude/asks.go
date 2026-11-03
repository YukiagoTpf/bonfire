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
// form comes up, until the tool_result with its id comes back: answered,
// or cancelled with Esc. Its input has every question of the form; the
// screen shows one at a time (form.go).

var _ agent.QuestionForms = (*Adapter)(nil)

const (
	// How far back a watch starts in a long transcript: older calls belong
	// to turns long over.
	askTail = 4 << 20
	// Calls kept waiting: one left behind (the conversation went back past
	// it) never gets its result.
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
	path    string
	off     int64
	rest    []byte
	waiting []agent.FormCall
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
		w.off, w.rest, w.waiting = 0, nil, nil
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
	asks := bytes.Contains(l, []byte(`"`+toolAskUserQuestion+`"`))
	results := len(w.waiting) > 0 && bytes.Contains(l, []byte(`"tool_result"`))
	if !asks && !results {
		return
	}
	var r record
	if json.Unmarshal(l, &r) != nil || r.Message == nil || r.IsSidechain {
		return
	}
	for _, b := range contentBlocks(r.Message.Content) {
		switch {
		case b.Type == "tool_use" && b.Name == toolAskUserQuestion && b.ID != "":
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
