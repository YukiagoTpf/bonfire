package hub

import (
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestBackgroundTasks(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	call := func(id, tool, input string) *pb.Item {
		return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: id, ToolName: tool, ToolInput: input}
	}
	result := func(id, text string) *pb.Item {
		return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: id, Text: text, TsMs: 1000}
	}
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "build it", TurnStart: true},
		call("t1", "Bash", `{"command":"make build","description":"Build everything","run_in_background":true}`),
		result("t1", "Command running in background with ID: b1. Output is being written to: /tmp/b1.output."),
		call("t2", "Monitor", `{"description":"errors in the log","command":"tail -f x"}`),
		result("t2", "Monitor started (task b2, expires in 30m unless the source ends first)"),
		call("t3", "Bash", `{"command":"ls"}`),
		result("t3", "a.txt"), // not in the background
		// A file whose text quotes a start phrase is not a task.
		call("t4", "Read", `{"file_path":"/home/me/project/background.go"}`),
		result("t4", "\"Monitor started (task\",\n// a task notification names it"),
		call("t5", "Grep", `{"pattern":"Command running in background with ID:"}`),
		result("t5", "cmd.go:12: Command running in background with ID: x."),
		// A shell command whose output prints such source is not one either.
		call("t6", "Bash", `{"command":"sed -n 14,30p background.go"}`),
		result("t6", "// Background tasks\nvar backgroundStarts = []string{\n\t\"Command running in background with ID:\",\n\t\"Monitor started (task\","),
	}, "", "1")
	bg := func() []*pb.BackgroundTask {
		th.mu.Lock()
		defer th.mu.Unlock()
		return th.sessions[th.skey("claude:a")].sum.Background
	}
	if got := bg(); len(got) != 2 || got[0].Kind != "shell" || got[0].Description != "Build everything" || got[0].State != "running" ||
		got[1].Kind != "monitor" || got[1].Description != "errors in the log" {
		t.Fatalf("started %v", got)
	}

	// The build fails; the monitor's notification came mid-turn, as a marker.
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification", ToolUseId: "t2", Text: `Monitor "errors in the log" stream ended`, TsMs: 3000},
		{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification", ToolUseId: "t1", IsError: true, TurnStart: true,
			Text: `Background command "Build everything" failed with exit code 2`, TsMs: 5000},
	}, "1", "2")
	got := bg()
	if got[0].State != "failed" || got[0].EndedAtMs != 5000 || got[0].Summary == "" || got[1].State != "completed" {
		t.Fatalf("ended %v", got)
	}
}

// Codex's terminals left running come as markers (no tool result says so);
// they are no step of the turn.
func TestBackgroundMarkers(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "start the server"},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "background_start", ToolUseId: "proc-222", ToolName: "shell", Text: "npm run dev", TsMs: 1000},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification", ToolUseId: "proc-222", Text: `Background terminal "npm run dev" was stopped`, TsMs: 9000},
	}, "", "1")
	th.mu.Lock()
	s := th.sessions[th.skey("claude:a")] // feedSession reports this one
	got := s.sum.Background
	steps := len(s.fold.cur.GetSteps())
	th.mu.Unlock()
	if len(got) != 1 || got[0].Kind != "shell" || got[0].Description != "npm run dev" || got[0].StartedAtMs != 1000 || got[0].State != "stopped" || got[0].EndedAtMs != 9000 {
		t.Fatalf("tasks %v", got)
	}
	if steps != 0 {
		t.Fatalf("%d steps", steps)
	}
}

func TestBackgroundStartTaskID(t *testing.T) {
	cases := []struct {
		tool, input, text, id string
	}{
		{"Monitor", `{"description":"errors in the log"}`, "Monitor started (task b17rmr0jy, expires in 30m unless the source ends first; you get one notice at expiry — re-arm if you still need the watch). You will be notified on each event.", "b17rmr0jy"},
		{"Bash", `{"command":"make build","description":"Build everything","run_in_background":true}`, "Command running in background with ID: bzeqal4x4. Output is being written to: /tmp/bzeqal4x4.output.", "bzeqal4x4"},
		{"Bash", `{"command":"sleep 400"}`, "Command running in the foreground moved to the background (ID: butfhmezz)", "butfhmezz"},
	}
	for _, c := range cases {
		got := backgroundStart(
			&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolUseId: "t", ToolName: c.tool, ToolInput: c.input},
			&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, ToolUseId: "t", Text: c.text, TsMs: 1000},
		)
		if got == nil || got.TaskId != c.id || got.State != "running" {
			t.Errorf("%s: %+v", c.id, got)
		}
	}
}

func TestBackgroundMonitorExpiry(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "watch", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Monitor", ToolInput: `{"description":"workers idle or reports written"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
			Text: "Monitor started (task bbattvhln, expires in 30m unless the source ends first)", TsMs: 1000},
	}, "", "1")
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification",
			TaskId: "bbattvhln", TaskEnded: true, Text: `Monitor event: "workers idle or reports written"`, TsMs: 2000},
	}, "1", "2")
	th.mu.Lock()
	got := th.sessions[th.skey("claude:a")].sum.Background
	th.mu.Unlock()
	if len(got) != 1 || got[0].TaskId != "bbattvhln" || got[0].State != "completed" || got[0].EndedAtMs != 2000 {
		t.Fatalf("expiry %v", got)
	}
}

func TestBackgroundMonitorEventDoesNotEnd(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "watch", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Monitor", ToolInput: `{"description":"workers idle"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
			Text: "Monitor started (task bih30b9bs, expires in 30m unless the source ends first)", TsMs: 1000},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification",
			TaskId: "bih30b9bs", Text: `Monitor event: "workers idle"`, TsMs: 1500},
	}, "", "1")
	th.mu.Lock()
	got := th.sessions[th.skey("claude:a")].sum.Background
	th.mu.Unlock()
	if len(got) != 1 || got[0].State != "running" || got[0].EndedAtMs != 0 {
		t.Fatalf("event ended the task: %v", got)
	}
}

func TestBackgroundTaskStop(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "watch", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Monitor", ToolInput: `{"description":"workers idle"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
			Text: "Monitor started (task bjedmc8oe, expires in 30m unless the source ends first)", TsMs: 1000},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "stop1", ToolName: "TaskStop", ToolInput: `{"task_id":"bjedmc8oe"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "stop1",
			Text: `{"message":"Successfully stopped task: bjedmc8oe (watch workers)","task_id":"bjedmc8oe","task_type":"local_bash","command":"watch"}`, TsMs: 2000},
	}, "", "1")
	th.mu.Lock()
	got := th.sessions[th.skey("claude:a")].sum.Background
	th.mu.Unlock()
	if len(got) != 1 || got[0].State != "stopped" || got[0].EndedAtMs != 2000 || got[0].TaskId != "bjedmc8oe" {
		t.Fatalf("TaskStop %v", got)
	}
}

func TestBackgroundTaskStopNotRunning(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "watch", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Monitor", ToolInput: `{"description":"workers idle"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
			Text: "Monitor started (task b17rmr0jy, expires in 30m unless the source ends first)", TsMs: 1000},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "stop1", ToolName: "TaskStop", ToolInput: `{"task_id":"b17rmr0jy"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "stop1", IsError: true,
			Text: `<tool_use_error>Task b17rmr0jy is not running (status: failed)</tool_use_error>`, TsMs: 2000},
	}, "", "1")
	th.mu.Lock()
	got := th.sessions[th.skey("claude:a")].sum.Background
	th.mu.Unlock()
	if len(got) != 1 || got[0].State != "failed" || got[0].EndedAtMs != 2000 {
		t.Fatalf("not running %v", got)
	}
}

func TestBackgroundKillShell(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "sleep", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t1", ToolName: "Bash",
			ToolInput: `{"command":"sleep 400","run_in_background":true}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t1",
			Text: "Command running in background with ID: bzeqal4x4. Output is being written to: /tmp/bzeqal4x4.output.", TsMs: 1000},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "kill1", ToolName: "KillShell", ToolInput: `{"shell_id":"bzeqal4x4"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "kill1",
			Text: `{"message":"Successfully killed shell: bzeqal4x4","shell_id":"bzeqal4x4"}`, TsMs: 2000},
	}, "", "1")
	th.mu.Lock()
	got := th.sessions[th.skey("claude:a")].sum.Background
	th.mu.Unlock()
	if len(got) != 1 || got[0].State != "stopped" || got[0].TaskId != "bzeqal4x4" || got[0].EndedAtMs != 2000 {
		t.Fatalf("KillShell %v", got)
	}
}

func TestBackgroundRefoldClosesStale(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	// Built the way a pre-fix hub did: start is recorded, the end never matched.
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "watch", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Monitor", ToolInput: `{"description":"workers idle"}`},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
			Text: "Monitor started (task bbattvhln, expires in 30m unless the source ends first)", TsMs: 1000},
	}, "", "1")
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h2", Cursor: "2", Rewritten: true,
		Items: []*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "watch", TurnStart: true},
			{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Monitor", ToolInput: `{"description":"workers idle"}`},
			{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
				Text: "Monitor started (task bbattvhln, expires in 30m unless the source ends first)", TsMs: 1000},
			{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification",
				TaskId: "bbattvhln", TaskEnded: true, Text: `Monitor event: "workers idle"`, TsMs: 4000},
		},
	}}})
	if a := <-d.acks; a.Resync {
		t.Fatalf("ack %v", a)
	}
	th.mu.Lock()
	got := th.sessions[th.skey("claude:a")].sum.Background
	th.mu.Unlock()
	if len(got) != 1 || got[0].State != "completed" || got[0].EndedAtMs != 4000 {
		t.Fatalf("refold %v", got)
	}
}

func TestAPIErrorsInARow(t *testing.T) {
	f := &folder{}
	notice := func(seq uint64, status uint32, gaveUp bool) *pb.Item {
		return &pb.Item{Seq: seq, Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "api_error",
			Text: "overloaded", ApiError: &pb.ApiError{Kind: "overloaded", Status: status, Temporary: true, GaveUp: gaveUp}}
	}
	turns, _ := f.apply([]*pb.Item{
		{Seq: 1, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true},
		notice(2, 529, false), notice(3, 529, false), notice(4, 529, true),
	})
	steps := turns[len(turns)-1].Steps
	if len(steps) != 1 || steps[0].Count != 3 || !steps[0].ApiError.GaveUp {
		t.Fatalf("steps %v", steps)
	}
}

func TestW1StructuredSubagentsReachSummary(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	update := func(task *pb.BackgroundTask) *pb.Item {
		kind := "background_start"
		if task.State != "running" {
			kind = "task_notification"
		}
		return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: kind,
			ToolUseId: task.ToolUseId, TaskId: task.TaskId, BackgroundTask: task}
	}
	first := []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "inspect", TurnStart: true},
		update(&pb.BackgroundTask{ToolUseId: "launch", Kind: "agent", State: "running", StartedAtMs: 10,
			Foreground: true, AgentType: "Explore", Description: "Inspect the project"}),
		update(&pb.BackgroundTask{TaskId: "first", ToolUseId: "launch", Kind: "agent", State: "running",
			ChildSessionId: "thread-1", AgentName: "Scout", AgentPath: "/root/check", ToolUses: 2,
			TotalTokens: 101, Progress: "Running Read"}),
		update(&pb.BackgroundTask{TaskId: "second", ToolUseId: "launch", Kind: "agent", State: "running",
			ChildSessionId: "thread-2"}),
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, TurnEnd: true},
	}
	feedSession(t, d, first, "", "1")
	late := []*pb.Item{
		update(&pb.BackgroundTask{TaskId: "first", Kind: "agent", State: "completed",
			NativeState: "completed", EndedAtMs: 30, Report: "One test found\n\n" + strings.Repeat("x", 20<<10)}),
		update(&pb.BackgroundTask{TaskId: "first", Kind: "agent", State: "completed"}),
	}
	feedSession(t, d, late, "1", "2")
	th.mu.Lock()
	defer th.mu.Unlock()
	s := th.sessions[th.skey("claude:a")]
	got := s.sum.Background
	if len(got) != 2 {
		t.Fatalf("subagents = %v", got)
	}
	a := got[0]
	if a.TaskId != "first" || a.ToolUseId != "launch" || a.ChildSessionId != "thread-1" ||
		a.AgentType != "Explore" || a.AgentName != "Scout" || a.AgentPath != "/root/check" ||
		a.Progress != "Running Read" || a.ToolUses != 2 || a.TotalTokens != 101 ||
		a.StartedAtMs != 10 || a.EndedAtMs != 30 || a.State != "completed" || a.Report != "One test found" ||
		a.Foreground || got[1].TaskId != "second" || got[1].State != "running" {
		t.Fatalf("merged subagents = %v", got)
	}
}
