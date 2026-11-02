package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Claude's input queue, worked from the phone (docs/protocol.md §6.5).

// SendQueued hands the queued messages to Claude now (chat:sendNow, Ctrl+X
// Ctrl+S, also Ctrl+Enter): a command running in the foreground moves to
// the background, and the messages join the turn.
func (a *Adapter) SendQueued(ctx context.Context, d agent.Driver) error {
	return d.Keys(ctx, "ctrl+x", "ctrl+s")
}

// PullQueueKeys takes every queued message back into an empty prompt box,
// one per line.
func (a *Adapter) PullQueueKeys() []string { return []string{"up"} }

// ClearLineKeys deletes the prompt box's last line; pressed again on an
// empty line it joins the line above.
func (a *Adapter) ClearLineKeys() []string { return []string{"ctrl+u"} }

// QueueReady reports a prompt box that is empty with messages waiting:
// Claude says "Press up to edit queued messages" in it.
func (a *Adapter) QueueReady(st *screen.State, _ string) bool {
	return st.Dialog == nil && st.InputVisible && st.Draft == "" && strings.HasPrefix(st.Suggestion, "Press up to edit queued")
}

// Queued reads what waits in the queue now, in full and in order, from
// the transcript's queue operations. Background task notifications wait
// there too and are left out.
func (a *Adapter) Queued(src agent.QueueSource) ([]string, error) {
	f, err := os.Open(src.Transcript)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var q []string
	br := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := br.ReadSlice('\n')
		for err == bufio.ErrBufferFull {
			// A long line (images, big results) is no queue operation.
			line = nil
			_, err = br.ReadSlice('\n')
		}
		if err == io.EOF && len(line) == 0 {
			break
		}
		if err != nil && err != io.EOF {
			return nil, err
		}
		if !bytes.Contains(line, []byte(`"queue-operation"`)) {
			continue
		}
		var r struct {
			Type      string          `json:"type"`
			Operation string          `json:"operation"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(line, &r) != nil || r.Type != "queue-operation" {
			continue
		}
		text := rawString(r.Content)
		switch r.Operation {
		case "enqueue":
			q = append(q, text)
		case "dequeue":
			// Names no message: the first one waiting goes, task
			// notifications aside (they leave by "remove").
			if i := slices.IndexFunc(q, func(t string) bool { return !strings.HasPrefix(t, "<") }); i >= 0 {
				q = slices.Delete(q, i, i+1)
			}
		case "remove", "popAll":
			if i := slices.Index(q, text); i >= 0 {
				q = slices.Delete(q, i, i+1)
			}
		}
	}
	var out []string
	for _, t := range q {
		if t = unwrapPasted(t); t != "" && !strings.HasPrefix(t, "<") {
			out = append(out, t)
		}
	}
	return out, nil
}
