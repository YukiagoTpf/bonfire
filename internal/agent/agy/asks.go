package agy

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var _ agent.QuestionForms = (*Adapter)(nil)

const (
	askTailBytes   = 4 << 20
	maxAskRecord   = 1 << 20
	maxAskCalls    = 32
	maxQuestions   = 32
	maxChoices     = 24
	maxAnswerBytes = 4096
)

func (*Adapter) WatchForms(path string) agent.FormWatch { return &askWatch{path: path} }

type askWatch struct {
	path    string
	file    os.FileInfo
	off     int64             // start of the next record
	anchor  []byte            // suffix of the last complete record, to detect a rewrite in place
	pending []*agent.FormCall // one slot per tool call, including other tools
}

func (w *askWatch) Waiting() (*agent.FormCall, error) {
	f, err := os.Open(w.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var anchor [64]byte
	prev := anchor[:len(w.anchor)]
	_, anchorErr := f.ReadAt(prev, w.off-int64(len(prev)))
	end := info.Size()
	if w.file == nil || !os.SameFile(w.file, info) || end < w.off || anchorErr != nil || !bytes.Equal(prev, w.anchor) {
		w.off, w.anchor, w.pending = 0, nil, nil
	}
	w.file = info
	if end > w.off {
		start := max(w.off, end-askTailBytes)
		readFrom := start
		if start > w.off {
			w.pending = nil
			readFrom-- // find out whether start is already on a record boundary
		}
		data := make([]byte, end-readFrom)
		if _, err := f.ReadAt(data, readFrom); err != nil {
			if err == io.EOF { // truncated while reading
				w.off, w.anchor, w.pending = 0, nil, nil
				return nil, nil
			}
			return nil, err
		}
		if readFrom < start {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				return nil, nil
			}
			start, data = readFrom+int64(i+1), data[i+1:]
		}
		w.records(data, start)
	}
	for i := len(w.pending) - 1; i >= 0; i-- {
		if c := w.pending[i]; c != nil {
			return c, nil
		}
	}
	return nil, nil
}

func (w *askWatch) records(data []byte, off int64) {
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			if len(data) > maxAskRecord {
				w.pending = nil
			}
			return
		}
		w.record(data[:i], off)
		off += int64(i + 1)
		w.off = off
		w.anchor = append(w.anchor[:0], data[max(0, i-63):i+1]...)
		data = data[i+1:]
	}
}

func (w *askWatch) record(line []byte, off int64) {
	// Use the same record and call positions as toolPairing. GENERIC has
	// no call ID of its own, including error and skip results.
	var s struct {
		Type  string     `json:"type"`
		Calls []toolCall `json:"tool_calls"`
	}
	if len(line) > maxAskRecord || json.Unmarshal(line, &s) != nil {
		w.pending = nil
		return
	}
	switch s.Type {
	case "GENERIC":
		if len(w.pending) > 0 {
			w.pending[0] = nil
			w.pending = w.pending[1:]
		}
	case "PLANNER_RESPONSE":
		w.pending = nil
		if len(s.Calls) > maxAskCalls {
			return
		}
		w.pending = make([]*agent.FormCall, len(s.Calls))
		for i, call := range s.Calls {
			if call.Name == "ask_question" {
				qs := askQuestions(call.Args)
				if qs == nil {
					w.pending = nil
					return
				}
				w.pending[i] = &agent.FormCall{ID: toolCallID(off, i), Questions: qs}
			}
		}
	default:
		w.pending = nil
	}
}

func askQuestions(input json.RawMessage) *pb.Questions {
	var args struct {
		Questions []struct {
			Question string   `json:"question"`
			Multi    bool     `json:"is_multi_select"`
			Options  []string `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(input, &args) != nil || len(args.Questions) == 0 || len(args.Questions) > maxQuestions {
		return nil
	}
	qs := &pb.Questions{}
	for _, item := range args.Questions {
		if !validLabel(item.Question) || len(item.Options) > maxChoices {
			return nil
		}
		q := &pb.Question{Question: item.Question, MultiSelect: item.Multi, AllowCustom: true}
		for i, label := range item.Options {
			if !validLabel(label) || screen.SameWords(label, writeInLabel) {
				return nil
			}
			for _, previous := range item.Options[:i] {
				if screen.SameWords(label, previous) {
					return nil
				}
			}
			q.Options = append(q.Options, &pb.QuestionOption{Label: label})
		}
		qs.Questions = append(qs.Questions, q)
	}
	return qs
}

func validLabel(s string) bool {
	return len(s) <= maxAnswerBytes && !screen.SameWords(s, "") &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && !unicode.IsSpace(r) }) < 0
}
