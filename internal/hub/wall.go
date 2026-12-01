package hub

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The summary's mission-control fields (docs/protocol.md §5.6): the
// agent's to-do list, what the session changed so far, and the last few
// things it did. The hub folds items and accepts checklist snapshots.

// Limits on what a summary carries of them.
const (
	maxTodos      = 50
	maxTodoText   = 200 // runes
	maxRecent     = 3
	maxRecentText = 120 // runes
)

// todoCall is a to-do tool call waiting for its result.
type todoCall struct {
	name    string
	subject string // TaskCreate: the task it adds
}

func reportedTodos(todos []*pb.TodoItem) []*pb.TodoItem {
	var out []*pb.TodoItem
	for _, todo := range todos[:min(len(todos), maxTodos)] {
		if todo != nil {
			item := proto.CloneOf(todo)
			item.Text = todoText(item.Text)
			out = append(out, item)
		}
	}
	return out
}

// taskCreated is Claude's answer to TaskCreate: "Task #3 created
// successfully: Run the tests".
var taskCreated = regexp.MustCompile(`^Task #(\S+) created successfully: (.*)`)

// taskLine is one task of Claude's answer to TaskList:
// "#3 [in_progress] Run the tests (owner) [blocked by #1, #2]".
var taskLine = regexp.MustCompile(`^#(\S+) \[(\w+)\] (.*?)(?: \[blocked by [^\]]*\])?$`)

// applyTodos follows the agent's to-do list through a batch of items:
// Claude's TodoWrite and Codex's update_plan write the whole list; Claude's
// task tools add a task (TaskCreate, numbered by its result), change or
// delete one by its number (TaskUpdate), or list them all (TaskList's
// result). The latest write wins. calls holds the to-do calls whose
// results are still to come; a result whose call came before a hub
// restart reads as well as it can without it.
func applyTodos(todos []*pb.TodoItem, calls map[string]todoCall, items []*pb.Item, isRuntime bool) []*pb.TodoItem {
	out := todos
	cloned := false
	edit := func() {
		if !cloned {
			out = cloneTodos(out)
			cloned = true
		}
	}
	for _, it := range items {
		switch it.Kind {
		case pb.ItemKind_ITEM_KIND_TOOL_USE:
			switch it.ToolName {
			case "TodoWrite":
				var in struct {
					Todos []struct {
						Content string `json:"content"`
						Status  string `json:"status"`
					} `json:"todos"`
				}
				if json.Unmarshal([]byte(it.ToolInput), &in) != nil {
					continue // cut short, or not what we know
				}
				out, cloned = nil, true
				for i, t := range in.Todos {
					item := &pb.TodoItem{Text: todoText(t.Content), Status: todoStatus(t.Status)}
					if isRuntime {
						// Match Claude's snapshot, which can arrive in a second report.
						item.Id = strconv.Itoa(i + 1)
					}
					out = append(out, item)
				}
			case "update_plan":
				var in struct {
					Plan []struct {
						Step   string `json:"step"`
						Status string `json:"status"`
					} `json:"plan"`
				}
				if json.Unmarshal([]byte(it.ToolInput), &in) != nil {
					continue
				}
				out, cloned = nil, true
				for _, t := range in.Plan {
					out = append(out, &pb.TodoItem{Text: todoText(t.Step), Status: todoStatus(t.Status)})
				}
			case "TaskCreate":
				var in struct {
					Subject string `json:"subject"`
				}
				if json.Unmarshal([]byte(it.ToolInput), &in) != nil || in.Subject == "" {
					continue
				}
				// Shown at once; numbered when its result says.
				edit()
				text := todoText(in.Subject)
				out = append(out, &pb.TodoItem{Text: text, Status: pb.TodoStatus_TODO_STATUS_PENDING})
				if it.ToolUseId != "" {
					calls[it.ToolUseId] = todoCall{name: it.ToolName, subject: text}
				}
			case "TaskUpdate":
				var in struct {
					TaskID  string `json:"taskId"`
					ID      string `json:"id"`
					TaskID2 string `json:"task_id"`
					Status  string `json:"status"`
					Subject string `json:"subject"`
				}
				if json.Unmarshal([]byte(it.ToolInput), &in) != nil {
					continue
				}
				id := cmp.Or(in.TaskID, in.ID, in.TaskID2)
				if id == "" {
					continue
				}
				edit()
				i := slices.IndexFunc(out, func(t *pb.TodoItem) bool { return t.Id == id })
				if in.Status == "deleted" {
					if i >= 0 {
						out = slices.Delete(out, i, i+1)
					}
					continue
				}
				if i < 0 {
					// Made before the hub followed the session.
					out = append(out, &pb.TodoItem{Id: id, Text: todoText(cmp.Or(in.Subject, "#"+id)), Status: pb.TodoStatus_TODO_STATUS_PENDING})
					i = len(out) - 1
				}
				if in.Subject != "" {
					out[i].Text = todoText(in.Subject)
				}
				if in.Status != "" {
					out[i].Status = todoStatus(in.Status)
				}
			case "TaskList":
				if it.ToolUseId != "" {
					calls[it.ToolUseId] = todoCall{name: it.ToolName}
				}
			}
		case pb.ItemKind_ITEM_KIND_TOOL_RESULT:
			call, known := calls[it.ToolUseId]
			delete(calls, it.ToolUseId)
			first, _, _ := strings.Cut(strings.TrimSpace(it.Text), "\n")
			if m := taskCreated.FindStringSubmatch(first); m != nil && !it.IsError {
				edit()
				id, text := m[1], todoText(cmp.Or(call.subject, m[2]))
				if slices.ContainsFunc(out, func(t *pb.TodoItem) bool { return t.Id == id }) {
					continue
				}
				if i := slices.IndexFunc(out, func(t *pb.TodoItem) bool { return t.Id == "" && t.Text == text }); i >= 0 {
					out[i].Id = id
				} else {
					out = append(out, &pb.TodoItem{Id: id, Text: text, Status: pb.TodoStatus_TODO_STATUS_PENDING})
				}
				continue
			}
			if !known || it.IsError {
				if known && call.name == "TaskCreate" {
					// Refused: it was never added.
					edit()
					if i := slices.IndexFunc(out, func(t *pb.TodoItem) bool { return t.Id == "" && t.Text == call.subject }); i >= 0 {
						out = slices.Delete(out, i, i+1)
					}
				}
				continue
			}
			if call.name == "TaskList" {
				if list, ok := taskList(it.Text, out); ok {
					out, cloned = list, true
				}
			}
		}
	}
	if len(out) > maxTodos {
		out = out[:maxTodos]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// taskList reads TaskList's answer as the whole list. Tasks already known
// keep their text: the answer may add an owner to it.
func taskList(text string, have []*pb.TodoItem) ([]*pb.TodoItem, bool) {
	text = strings.TrimSpace(text)
	if text == "No tasks found" {
		return nil, true
	}
	var out []*pb.TodoItem
	for l := range strings.Lines(text) {
		m := taskLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		t := &pb.TodoItem{Id: m[1], Text: todoText(m[3]), Status: todoStatus(m[2])}
		if i := slices.IndexFunc(have, func(h *pb.TodoItem) bool { return h.Id == t.Id }); i >= 0 {
			t.Text = have[i].Text
		}
		out = append(out, t)
	}
	return out, len(out) > 0
}

func todoText(s string) string {
	return clipTo(strings.Join(strings.Fields(s), " "), maxTodoText)
}

func todoStatus(s string) pb.TodoStatus {
	switch s {
	case "in_progress":
		return pb.TodoStatus_TODO_STATUS_IN_PROGRESS
	case "completed":
		return pb.TodoStatus_TODO_STATUS_DONE
	}
	return pb.TodoStatus_TODO_STATUS_PENDING
}

func cloneTodos(in []*pb.TodoItem) []*pb.TodoItem {
	out := make([]*pb.TodoItem, len(in))
	for i, t := range in {
		out[i] = proto.Clone(t).(*pb.TodoItem)
	}
	return out
}

type recentChange struct {
	item   *pb.Item
	update bool
}

type recentLine struct {
	seq  uint64 // first item of the call, or zero for an untracked line
	text string
}

func restoreRecent(s *session, lines []recentLine) {
	if len(s.sum.Recent) == 0 {
		return
	}
	for _, text := range s.sum.Recent {
		s.recent = append(s.recent, recentLine{text: text})
	}
	for i, j := len(s.recent)-1, len(lines)-1; i >= 0 && j >= 0 && s.recent[i].text == lines[j].text; i, j = i-1, j-1 {
		s.recent[i].seq = lines[j].seq
	}
}

// applyRecent keeps the last few activities at their original positions.
// When a tool is amended, only its existing line can change.
func (s *session) applyRecent(changes []recentChange) {
	if len(changes) == 0 {
		return
	}
	if s.recent == nil {
		for _, text := range s.sum.Recent {
			s.recent = append(s.recent, recentLine{text: text})
		}
	}
	for _, change := range changes {
		it := change.item
		var line string
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
			if it.ToolKind != pb.ToolKind_TOOL_KIND_TASKS {
				line = toolLine(it, s.sum.Cwd)
			}
		} else if ls := plainLines(it.Text); len(ls) > 0 {
			line = ls[len(ls)-1]
		}
		line = clipTo(strings.Join(strings.Fields(line), " "), maxRecentText)
		if change.update {
			for i := range s.recent {
				if s.recent[i].seq == it.Seq {
					s.recent[i].text = line
					break
				}
			}
			continue
		}
		if line == "" || (len(s.recent) > 0 && s.recent[len(s.recent)-1].text == line && it.ToolUseId == "") {
			continue
		}
		if len(s.recent) == maxRecent {
			s.recent = slices.Delete(s.recent, 0, 1)
		}
		s.recent = append(s.recent, recentLine{seq: it.Seq, text: line})
	}
	var lines []string
	for _, line := range s.recent {
		if line.text != "" && (len(lines) == 0 || lines[len(lines)-1] != line.text) {
			lines = append(lines, line.text)
		}
	}
	s.sum.Recent = lines
}

// toolLine is a tool call in one line: its name and what it is about.
func toolLine(it *pb.Item, cwd string) string {
	sum := cmp.Or(it.ToolSummary, it.FilePath)
	if cwd != "" {
		sum = strings.NewReplacer(cwd+"/", "", cwd+`\`, "").Replace(sum)
	}
	switch {
	case it.ToolName == "":
		return sum
	case sum == "" || sum == it.ToolName:
		return it.ToolName
	}
	return it.ToolName + " " + sum
}

// tallyEditsLocked works out what a session changed so far from its turns'
// edits: the turns given changed, and reset says they are all there is
// (the transcript was read anew). The first time after the hub started it
// reads the session's stored turns. Turns left behind by going back in the
// conversation do not count. It reports whether the summary changed.
func (h *Hub) tallyEditsLocked(skey string, s *session, turns []*pb.Turn, reset bool) bool {
	switch {
	case reset:
		s.edits = map[string][]*pb.FileEdit{}
	case s.edits == nil:
		all, err := h.store.Turns(skey, 0, -1)
		if err != nil {
			h.log.Warn("reading turns for edits failed", "session", skey, "err", err)
			return false
		}
		s.edits = map[string][]*pb.FileEdit{}
		for _, t := range all {
			s.noteEdits(t)
		}
	}
	for _, t := range turns {
		s.noteEdits(t)
	}
	files := map[string]bool{}
	var added, removed uint32
	for _, es := range s.edits {
		for _, e := range es {
			files[e.Path] = true
			added += e.LinesAdded
			removed += e.LinesRemoved
		}
	}
	sum := s.sum
	n := uint32(len(files))
	if sum.EditedFiles == n && sum.LinesAdded == added && sum.LinesRemoved == removed {
		return false
	}
	sum.EditedFiles, sum.LinesAdded, sum.LinesRemoved = n, added, removed
	return true
}

// noteEdits keeps a copy of a turn's edits: the open turn's change in place.
func (s *session) noteEdits(t *pb.Turn) {
	if t.Abandoned || len(t.Edits) == 0 {
		delete(s.edits, t.TurnId)
		return
	}
	es := make([]*pb.FileEdit, len(t.Edits))
	for i, e := range t.Edits {
		es[i] = &pb.FileEdit{Path: e.Path, LinesAdded: e.LinesAdded, LinesRemoved: e.LinesRemoved}
	}
	s.edits[t.TurnId] = es
}
