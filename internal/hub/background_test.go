package hub

import (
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
