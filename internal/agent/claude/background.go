package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Stopping a background task from the phone (docs/protocol.md §6.7), the
// way one does at the keyboard: /tasks lists the session's background
// tasks, the newest first, and x stops the selected one. Claude Code
// 2.1.308 shows the details of the only task at once, x works there too:
//
//	Background                              Shell details
//	2 active shells                         Status:   running
//	❯ ⏺ sleep 700 && echo later   running   Command:  sleep 600 && echo late
//	  ⏺ sleep 600 && echo late    running   ← to go back · … · x to stop
//	↑/↓ to select · Enter to view · x to stop · Esc to close

const tasksCommand = "/tasks"

// maxTaskKeys bounds the walk down the list.
const maxTaskKeys = 40

func (a *Adapter) StopBackground(ctx context.Context, d agent.Driver, transcript, toolUseID string) error {
	labels, err := taskLabels(transcript, toolUseID)
	if err != nil {
		return err
	}
	if err := d.Command(ctx, tasksCommand); err != nil {
		return err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { return readTasks(t).open })
	if !ok {
		return agent.ErrNotConfirmed
	}
	v := readTasks(texts)
	if v.details {
		if !taskIs(v.detail, labels, true) {
			closeTasks(ctx, d)
			return agent.ErrNoSuchTask
		}
	} else {
		want := -1
		for i, r := range v.rows {
			if taskIs(r, labels, false) {
				want = i
				break
			}
		}
		if want < 0 {
			closeTasks(ctx, d)
			return agent.ErrNoSuchTask
		}
		for n := 0; v.selected != want; n++ {
			key := "down"
			if v.selected > want {
				key = "up"
			}
			if n >= maxTaskKeys || v.selected < 0 {
				closeTasks(ctx, d)
				return agent.ErrNotConfirmed
			}
			before := v.selected
			if err := d.Keys(ctx, key); err != nil {
				return err
			}
			texts, ok = agent.Await(ctx, d, func(t []string) bool { return readTasks(t).selected != before })
			v = readTasks(texts)
			if !ok || !v.open || v.details {
				closeTasks(ctx, d)
				return agent.ErrNotConfirmed
			}
		}
	}
	count := len(v.rows)
	if err := d.Keys(ctx, "x"); err != nil {
		return err
	}
	// The details close; the list stays, one row shorter.
	texts, ok = agent.Await(ctx, d, func(t []string) bool {
		w := readTasks(t)
		return !w.open || (!w.details && len(w.rows) < count)
	})
	closeTasks(ctx, d)
	if !ok {
		return agent.ErrNotConfirmed
	}
	return nil
}

// closeTasks leaves the list, if it is still open: Esc anywhere else would
// stop the turn.
func closeTasks(ctx context.Context, d agent.Driver) {
	for range 2 {
		texts, err := agent.ScreenTexts(ctx, d)
		if err != nil || !readTasks(texts).open {
			return
		}
		d.Keys(ctx, "esc")
		agent.Await(ctx, d, func(t []string) bool { return !readTasks(t).open })
	}
}

// tasksView is what /tasks shows.
type tasksView struct {
	open    bool
	details bool
	// The list: each task's label, and which one is selected (-1: none).
	rows     []string
	selected int
	// The details: the task's command or description.
	detail string
}

var (
	// "❯ ⏺ sleep 700 && echo later   running": a mark, the label, the state.
	taskRowRe = regexp.MustCompile(`^(❯\s+)?\S\s+(.+?)\s{2,}(\S+)$`)
	// "Command:  sleep 600 && echo late"
	taskFieldRe = regexp.MustCompile(`^(Command|Description|Prompt):\s+(.+)$`)
)

func readTasks(texts []string) tasksView {
	v := tasksView{selected: -1}
	foot := -1
	for i := len(texts) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(texts[i]); strings.Contains(t, "x to stop") {
			foot = i
			break
		}
	}
	if foot < 0 {
		return v
	}
	v.open = true
	footer := texts[foot]
	if !strings.Contains(footer, "to select") {
		v.details = true
		for i := foot - 1; i >= 0 && i >= foot-30; i-- {
			if m := taskFieldRe.FindStringSubmatch(strings.TrimSpace(texts[i])); m != nil {
				v.detail = m[2]
			}
			if strings.HasSuffix(strings.TrimSpace(texts[i]), "details") {
				break
			}
		}
		return v
	}
	// Rows above the footer (a blank line between), up to the count line
	// ("2 active shells").
	end := foot
	for end > 0 && strings.TrimSpace(texts[end-1]) == "" {
		end--
	}
	start := end
	for i := end - 1; i >= 0 && i >= end-40; i-- {
		if !taskRowRe.MatchString(strings.TrimSpace(texts[i])) {
			break
		}
		start = i
	}
	for i := start; i < end; i++ {
		m := taskRowRe.FindStringSubmatch(strings.TrimSpace(texts[i]))
		if m[1] != "" {
			v.selected = len(v.rows)
		}
		v.rows = append(v.rows, m[2])
	}
	return v
}

// taskIs tells whether a label on screen, maybe cut short ("…"), names the
// task. wrapped: the label may go on in lines not read (the details).
func taskIs(shown string, labels []string, wrapped bool) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	shown = norm(shown)
	cut, short := strings.CutSuffix(shown, "…")
	cut = strings.TrimSpace(cut)
	for _, l := range labels {
		l = norm(l)
		if l == "" {
			continue
		}
		if l == shown || ((short || wrapped) && len(cut) >= 8 && strings.HasPrefix(l, cut)) {
			return true
		}
	}
	return false
}

// taskLabels finds the tool call that started a background task and says
// what /tasks may call it: its command, then its description.
func taskLabels(path, toolUseID string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	id := []byte(`"` + toolUseID + `"`)
	br := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := br.ReadBytes('\n')
		if bytes.Contains(line, id) && bytes.Contains(line, []byte(`"tool_use"`)) {
			var r struct {
				Message struct {
					Content []struct {
						Type  string `json:"type"`
						ID    string `json:"id"`
						Input struct {
							Command     string `json:"command"`
							Description string `json:"description"`
							Prompt      string `json:"prompt"`
						} `json:"input"`
					} `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &r) == nil {
				for _, c := range r.Message.Content {
					if c.Type == "tool_use" && c.ID == toolUseID {
						var out []string
						for _, s := range []string{c.Input.Command, c.Input.Description, c.Input.Prompt} {
							if s = strings.TrimSpace(s); s != "" {
								out = append(out, s)
							}
						}
						return out, nil
					}
				}
			}
		}
		if err == io.EOF {
			return nil, agent.ErrNoSuchTask
		}
		if err != nil {
			return nil, err
		}
	}
}
