package hub

import (
	"fmt"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func todoCallItem(id, tool, input string) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: id, ToolName: tool,
		ToolKind: pb.ToolKind_TOOL_KIND_TASKS, ToolInput: input}
}

func toolResult(id, text string, isError bool) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: id, Text: text, IsError: isError}
}

// todoList shows a list as "id:status:text" entries, status P, W or D.
func todoList(todos []*pb.TodoItem) string {
	var out []string
	for _, t := range todos {
		s := map[pb.TodoStatus]string{pb.TodoStatus_TODO_STATUS_PENDING: "P", pb.TodoStatus_TODO_STATUS_IN_PROGRESS: "W", pb.TodoStatus_TODO_STATUS_DONE: "D"}[t.Status]
		out = append(out, t.Id+":"+s+":"+t.Text)
	}
	return strings.Join(out, " | ")
}

// Claude's task tools as Claude Code 2.1 writes them: TaskCreate numbered
// by its result, TaskUpdate by number, TaskList the whole list.
func TestTodosFromClaudeTasks(t *testing.T) {
	calls := map[string]todoCall{}
	var todos []*pb.TodoItem
	step := func(want string, items ...*pb.Item) {
		t.Helper()
		before := todoList(todos)
		next := applyTodos(todos, calls, items, false)
		if todoList(todos) != before {
			t.Fatal("applyTodos changed its input")
		}
		todos = next
		if got := todoList(todos); got != want {
			t.Fatalf("todos %q, want %q", got, want)
		}
	}
	step(":P:Read the code",
		todoCallItem("c1", "TaskCreate", `{"subject":"Read the code","description":"…","activeForm":"Reading the code"}`))
	step("1:P:Read the code | :P:Fix the bug",
		toolResult("c1", "Task #1 created successfully: Read the code", false),
		todoCallItem("c2", "TaskCreate", `{"subject":"Fix the bug","description":"…"}`))
	step("1:W:Read the code | 2:P:Fix the bug | :P:Refused",
		toolResult("c2", "Task #2 created successfully: Fix the bug", false),
		todoCallItem("c3", "TaskUpdate", `{"taskId":"1","status":"in_progress"}`),
		todoCallItem("c4", "TaskCreate", `{"subject":"Refused","description":"…"}`))
	step("1:D:Read the code | 2:W:Fix the bug, with a test",
		toolResult("c4", "Permission denied", true),
		todoCallItem("c5", "TaskUpdate", `{"taskId":"1","status":"completed"}`),
		todoCallItem("c6", "TaskUpdate", `{"task_id":"2","status":"in_progress","subject":"Fix the bug, with a test"}`))
	// The list as Claude lists it; known tasks keep their text.
	step("1:D:Read the code | 2:W:Fix the bug, with a test | 3:P:Ship it",
		todoCallItem("c7", "TaskList", `{}`),
		toolResult("c7", "#1 [completed] Read the code (alice)\n#2 [in_progress] Fix the bug, with a test\n#3 [pending] Ship it [blocked by #2]", false))
	step("2:W:Fix the bug, with a test | 3:P:Ship it",
		todoCallItem("c8", "TaskUpdate", `{"taskId":"1","status":"deleted"}`))
	// A result whose call came before a hub restart (calls forgotten).
	calls = map[string]todoCall{}
	step("2:W:Fix the bug, with a test | 3:P:Ship it | 4:P:Write docs",
		toolResult("c9", "Task #4 created successfully: Write docs", false))
	// An update for a task made before the hub followed the session.
	step("2:W:Fix the bug, with a test | 3:P:Ship it | 4:P:Write docs | 7:D:#7",
		todoCallItem("c10", "TaskUpdate", `{"taskId":"7","status":"completed"}`))
	step("", todoCallItem("c11", "TaskList", `{}`), toolResult("c11", "No tasks found", false))
	if todos != nil || len(calls) != 0 {
		t.Fatalf("left %v, calls %v", todos, calls)
	}
}

func TestTodosWholeLists(t *testing.T) {
	calls := map[string]todoCall{}
	todos := applyTodos(nil, calls, []*pb.Item{
		todoCallItem("c1", "TodoWrite", `{"todos":[{"content":"Read  the\ncode","status":"completed","activeForm":"Reading"},{"content":"Fix it","status":"in_progress","activeForm":"Fixing"},{"content":"Test","status":"pending","activeForm":"Testing"}]}`),
		toolResult("c1", "Todos have been modified successfully.", false),
	}, false)
	if got, want := todoList(todos), ":D:Read the code | :W:Fix it | :P:Test"; got != want {
		t.Fatalf("TodoWrite %q, want %q", got, want)
	}
	// Cut short by an old daemon: the list stays as it was.
	if got := applyTodos(todos, calls, []*pb.Item{todoCallItem("c2", "TodoWrite", `{"todos":[{"content":"Re`)}, false); todoList(got) != todoList(todos) {
		t.Fatalf("after a cut input %q", todoList(got))
	}
	// Codex's plan replaces it.
	todos = applyTodos(todos, calls, []*pb.Item{
		todoCallItem("p1", "update_plan", `{"plan":[{"step":"Look","status":"completed"},{"step":"Patch","status":"in_progress"}]}`),
		toolResult("p1", "", false),
	}, false)
	if got, want := todoList(todos), ":D:Look | :W:Patch"; got != want {
		t.Fatalf("plan %q, want %q", got, want)
	}
	// Long lists are cut.
	var b strings.Builder
	b.WriteString(`{"todos":[`)
	for i := range maxTodos + 5 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"content":"%s","status":"pending"}`, strings.Repeat("长", maxTodoText+10))
	}
	b.WriteString(`]}`)
	todos = applyTodos(nil, calls, []*pb.Item{todoCallItem("c3", "TodoWrite", b.String())}, false)
	if len(todos) != maxTodos || len([]rune(todos[0].Text)) != maxTodoText {
		t.Fatalf("%d todos, first %d runes", len(todos), len([]rune(todos[0].Text)))
	}
	// An empty list is none.
	if got := applyTodos(todos, calls, []*pb.Item{todoCallItem("c4", "TodoWrite", `{"todos":[]}`)}, false); got != nil {
		t.Fatalf("emptied %v", got)
	}
}

func TestRecentLines(t *testing.T) {
	tool := func(name, summary string, kind pb.ToolKind) *pb.Item {
		return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolName: name, ToolSummary: summary, ToolKind: kind}
	}
	text := func(role pb.Role, s string) *pb.Item {
		return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: role, Text: s}
	}
	cwd := "/home/me/project"
	applyRecent := func(recent []string, cwd string, items []*pb.Item) []string {
		f := &folder{}
		f.apply(items)
		s := &session{sum: &pb.SessionSummary{Cwd: cwd, Recent: recent}}
		s.applyRecent(f.recent)
		return s.sum.Recent
	}
	recent := applyRecent(nil, cwd, []*pb.Item{
		text(pb.Role_ROLE_USER, "fix it"),
		tool("Read", cwd+"/internal/hub/wall.go", pb.ToolKind_TOOL_KIND_READ),
		tool("Read", cwd+"/internal/hub/wall.go", pb.ToolKind_TOOL_KIND_READ), // the same again
		{Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, Text: "hmm"},
		tool("TodoWrite", "", pb.ToolKind_TOOL_KIND_TASKS),
		tool("Edit", cwd+"/internal/hub/wall.go", pb.ToolKind_TOOL_KIND_EDIT),
	})
	if got, want := strings.Join(recent, " | "), "Read internal/hub/wall.go | Edit internal/hub/wall.go"; got != want {
		t.Fatalf("recent %q, want %q", got, want)
	}
	before := strings.Join(recent, " | ")
	next := applyRecent(recent, cwd, []*pb.Item{
		tool("Bash", "make test", pb.ToolKind_TOOL_KIND_RUN),
		tool("WebSearch", "WebSearch", pb.ToolKind_TOOL_KIND_WEB),
		text(pb.Role_ROLE_ASSISTANT, "All **green**.\n\n```\nok\n```\n\nThe fix is in `wall.go`.\n"),
	})
	if strings.Join(recent, " | ") != before {
		t.Fatal("applyRecent changed its input")
	}
	if got, want := strings.Join(next, " | "), "Bash make test | WebSearch | The fix is in wall.go."; got != want {
		t.Fatalf("recent %q, want %q", got, want)
	}
	long := applyRecent(nil, "", []*pb.Item{tool("Bash", strings.Repeat("x", 300), pb.ToolKind_TOOL_KIND_RUN)})
	if n := len([]rune(long[0])); n != maxRecentText || !strings.HasSuffix(long[0], "…") {
		t.Fatalf("%d runes: %q", n, long[0])
	}
}

func editCall(id, path string, added, removed uint32) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: id, ToolName: "Edit",
		ToolKind: pb.ToolKind_TOOL_KIND_EDIT, ToolSummary: path, FilePath: path, LinesAdded: added, LinesRemoved: removed}
}

// The summary's fields as items come, across turns, a restart and going
// back in the conversation.
func TestSessionWallFields(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Cwd: "/home/me/project", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	key := th.skey("claude:a")
	want := func(what string, files, added, removed uint32, todos, recent string) {
		t.Helper()
		waitFor(t, fmt.Sprintf("%s (have %v)", what, th.fleet.session(key)), func() bool {
			s := th.fleet.session(key)
			return s != nil && s.EditedFiles == files && s.LinesAdded == added && s.LinesRemoved == removed &&
				todoList(s.Todos) == todos && strings.Join(s.Recent, " | ") == recent
		})
	}
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "fix it", TurnStart: true},
		todoCallItem("t1", "TodoWrite", `{"todos":[{"content":"Fix","status":"in_progress"},{"content":"Test","status":"pending"}]}`),
		toolResult("t1", "ok", false),
		editCall("e1", "/home/me/project/a.go", 5, 1),
		toolResult("e1", "ok", false),
		editCall("e2", "/home/me/project/b.go", 2, 0),
		toolResult("e2", "The user doesn't want to proceed", true), // refused: does not count
		editCall("e3", "/home/me/project/a.go", 1, 1),
		toolResult("e3", "ok", false),
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "Fixed.", TurnEnd: true},
	}, "", "1")
	want("first turn", 1, 6, 2, ":W:Fix | :P:Test", "Edit b.go | Edit a.go | Fixed.")

	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "and b", TurnStart: true},
		editCall("e4", "/home/me/project/b.go", 3, 0),
		toolResult("e4", "ok", false),
		editCall("e5", "/home/me/project/a.go", 1, 0),
		toolResult("e5", "ok", false),
	}, "1", "2")
	want("second turn, running", 2, 10, 2, ":W:Fix | :P:Test", "Fixed. | Edit b.go | Edit a.go")

	// A restart keeps them, and the next items add to what is stored.
	h2 := reloadHub(t, th.store)
	if s := h2.sessions[key].sum; s.EditedFiles != 2 || s.LinesAdded != 10 || len(s.Todos) != 2 || len(s.Recent) != 3 {
		t.Fatalf("after a restart %v", s)
	}
	// A session from before these fields: worked out from its stored turns
	// with its next items.
	th.mu.Lock()
	s := th.sessions[key]
	s.edits = nil
	s.sum.EditedFiles, s.sum.LinesAdded, s.sum.LinesRemoved = 0, 0, 0
	th.mu.Unlock()
	feedSession(t, d, []*pb.Item{
		editCall("e6", "/home/me/project/c.go", 4, 4),
		toolResult("e6", "ok", false),
	}, "2", "3")
	want("from stored turns", 3, 14, 6, ":W:Fix | :P:Test", "Edit b.go | Edit a.go | Edit c.go")

	// Going back to before the second turn leaves its edits out.
	th.mu.Lock()
	second := th.sessions[key].fold.cur.TurnId
	th.mu.Unlock()
	th.abandonFrom(splitKey(key), second)
	want("gone back", 1, 6, 2, ":W:Fix | :P:Test", "Edit b.go | Edit a.go | Edit c.go")

	// A transcript read anew starts them over.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h2", Cursor: "r1", Rewritten: true, Items: []*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "again", TurnStart: true},
			editCall("e7", "/home/me/project/d.go", 1, 0),
			toolResult("e7", "ok", false),
		},
	}}})
	<-d.acks
	want("rewritten", 1, 1, 0, "", "Edit d.go")
}

// A chained hub folds the remote hub's items, so it works the fields out
// the same way.
func TestHubLinkWallFields(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	lp.daemon.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: "c1", Cursor: "c2", Items: []*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "plan it", TurnStart: true},
			todoCallItem("t1", "TaskCreate", `{"subject":"Plan","description":"…"}`),
			toolResult("t1", "Task #1 created successfully: Plan", false),
			editCall("e1", "/home/me/project/a.go", 2, 1),
			toolResult("e1", "ok", false),
		},
	}}})
	<-lp.daemon.acks
	rkey := lp.remote.skey("claude:a")
	waitFor(t, "fields on both hubs", func() bool {
		for _, s := range []*pb.SessionSummary{lp.remote.fleet.session(rkey), lp.agg.fleet.session(lp.key)} {
			if s == nil || todoList(s.Todos) != "1:P:Plan" || s.EditedFiles != 1 || s.LinesAdded != 2 || s.LinesRemoved != 1 ||
				len(s.Recent) == 0 || s.Recent[len(s.Recent)-1] != "Edit /home/me/project/a.go" {
				return false
			}
		}
		return true
	})
}
