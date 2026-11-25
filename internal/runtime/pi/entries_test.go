package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// entriesTransport answers Pi's get_entries itself, the way Pi 1.6.0 does
// (rpc-mode.js: the entries after `since` in file order, "Entry not found" when
// since is unknown, and the leaf), and passes every other write to the replay.
// The lookup never reaches the replay, so recorded scripts keep their write
// barriers and their write logs. With no file the session is empty.
type entriesTransport struct {
	*runtimetest.ReplayTransport
	file string
}

// withEntries wraps a replay so the runner's late anchor lookups are answered.
func withEntries(tr *runtimetest.ReplayTransport, file string) runtime.Transport {
	return &entriesTransport{ReplayTransport: tr, file: file}
}

func (e *entriesTransport) Write(ctx context.Context, p []byte) error {
	var cmd struct {
		Type  string `json:"type"`
		ID    string `json:"id"`
		Since string `json:"since"`
	}
	if json.Unmarshal(p, &cmd) == nil && cmd.Type == cmdGetEntries {
		if err := ctx.Err(); err != nil {
			return err
		}
		e.PushStdoutLine(entriesAnswer(e.file, cmd.ID, cmd.Since))
		return nil
	}
	return e.ReplayTransport.Write(ctx, p)
}

// entriesAnswer renders Pi's answer to get_entries for a session file.
func entriesAnswer(file, id, since string) string {
	var entries []json.RawMessage
	var ids []string
	if file != "" {
		if raw, err := os.ReadFile(file); err == nil {
			first := true
			for _, line := range splitLines(raw) {
				if first {
					first = false
					continue
				}
				var head struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(line, &head) != nil {
					continue
				}
				entries = append(entries, json.RawMessage(append([]byte(nil), line...)))
				ids = append(ids, head.ID)
			}
		}
	}
	// Pi's leaf is the entry it appended last.
	leaf := "null"
	if len(ids) > 0 {
		leaf = fmt.Sprintf("%q", ids[len(ids)-1])
	}
	if since != "" {
		at := -1
		for i, id := range ids {
			if id == since {
				at = i
			}
		}
		if at < 0 {
			return fmt.Sprintf(`{"type":"response","id":%q,"command":"get_entries","success":false,"error":%q}`, id, "Entry not found: "+since)
		}
		entries = entries[at+1:]
	}
	if entries == nil {
		entries = []json.RawMessage{}
	}
	body, _ := json.Marshal(entries)
	return fmt.Sprintf(`{"type":"response","id":%q,"command":"get_entries","success":true,"data":{"entries":%s,"leafId":%s}}`, id, body, leaf)
}

func splitLines(raw []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, b := range raw {
		if b == '\n' {
			if i > start {
				out = append(out, raw[start:i])
			}
			start = i + 1
		}
	}
	if start < len(raw) {
		out = append(out, raw[start:])
	}
	return out
}

// turnAnchorsOf returns the anchors of the turns on a session file's active
// branch, in order: the first entry of every turn Fork and ReadHistory see.
func turnAnchorsOf(file string) ([]string, error) {
	entries, err := readSessionEntries(file)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range turnStarts(activeBranch(entries)) {
		out = append(out, s.EntryID)
	}
	return out, nil
}

// appendSessionEntry appends one raw entry line to a session file.
func appendSessionEntry(t *testing.T, file, line string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("append session: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatalf("append session: %v", err)
	}
}

// answerEntries makes a replay answer get_entries from file on its own (for
// scenarios whose transport the contract suite owns, so it cannot be wrapped).
// The write is recorded like any other; scripts give it a step or have no write
// barriers left.
func answerEntries(tr *runtimetest.ReplayTransport, file string) {
	tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
		var cmd struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Since string `json:"since"`
		}
		if json.Unmarshal(p, &cmd) == nil && cmd.Type == cmdGetEntries {
			rt.PushStdoutLine(entriesAnswer(file, cmd.ID, cmd.Since))
		}
	})
}

// scriptedPi makes a replay act like Pi for whole turns: every prompt is written
// to file as a user and an assistant entry (u<N>, a<N>) and runs to agent_settled,
// and get_entries is answered from file.
func scriptedPi(t *testing.T, tr *runtimetest.ReplayTransport, file string) {
	tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			since, _ := cmd["since"].(string)
			rt.PushStdoutLine(entriesAnswer(file, id, since))
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			appendSessionTurn(t, file, text)
			rt.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{
				frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				rt.PushStdoutLine(f)
			}
		}
	})
}
