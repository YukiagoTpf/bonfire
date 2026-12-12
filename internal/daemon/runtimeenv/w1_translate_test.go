package runtimeenv

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestW1TranslateSubagent(t *testing.T) {
	start, end := time.Unix(100, 0), time.Unix(103, 0)
	task := runtime.BackgroundTask{
		TaskID: "task", ToolUseID: "launch", ChildSessionID: "thread",
		Kind: runtime.BgAgent, State: "completed", StartedAt: start, EndedAt: &end,
		Description: "Inspect the project", Summary: "Completed",
		AgentType: "Explore", AgentName: "Scout", AgentPath: "/root/check", NativeState: "completed",
		ToolUses: 2, TotalTokens: 101, Progress: "Running Read", Report: strings.Repeat("你", 3000),
	}
	ev := runtime.BackgroundTaskEvent{Task: task}
	item := translateCanonicalItem(ev, nil, end)
	got := item.GetBackgroundTask()
	if item.Kind != pb.ItemKind_ITEM_KIND_MARKER || !item.TaskEnded || got == nil ||
		got.TaskId != task.TaskID || got.ToolUseId != task.ToolUseID || got.ChildSessionId != task.ChildSessionID ||
		got.Kind != "agent" || got.State != task.State || got.StartedAtMs != start.UnixMilli() || got.EndedAtMs != end.UnixMilli() ||
		got.Description != task.Description || got.Summary != task.Summary || got.NativeState != task.NativeState ||
		got.AgentType != task.AgentType || got.AgentName != task.AgentName || got.AgentPath != task.AgentPath ||
		got.Progress != task.Progress || got.ToolUses != task.ToolUses || got.TotalTokens != task.TotalTokens ||
		len(got.Report) > 4<<10 || !strings.HasPrefix(task.Report, got.Report) {
		t.Fatalf("terminal item = %v", item)
	}
	ev.Task.Foreground, ev.Task.State, ev.Task.EndedAt = true, "running", nil
	running := translateCanonicalItem(ev, nil, end)
	if running.NoticeKind != "background_start" || !running.GetBackgroundTask().GetForeground() {
		t.Fatalf("foreground item = %v", running)
	}
	wire, err := proto.Marshal(running)
	var decoded pb.Item
	if err != nil || proto.Unmarshal(wire, &decoded) != nil || !proto.Equal(running, &decoded) {
		t.Fatal("task update failed protocol round trip")
	}
	wake := translateTurnStarted(runtime.TurnStartedEvent{
		Trigger: runtime.TriggerBackgroundWake, TriggerTaskID: task.TaskID, Prompt: task.Description,
	}, nil, end)
	if !wake.TurnStart || wake.Kind != pb.ItemKind_ITEM_KIND_NOTICE || wake.TaskId != task.TaskID || wake.Text != task.Description {
		t.Fatalf("wake item = %v", wake)
	}
}

func TestW1TranslateNativeTaskIdentity(t *testing.T) {
	item := translateCanonicalItem(runtime.BackgroundTaskEvent{Task: runtime.BackgroundTask{
		TaskID: "native-task", ToolUseID: "launch", Kind: runtime.BgAgent, State: "running",
		ChildSessionID: "child-thread",
	}}, nil, time.Unix(100, 0))
	if got := item.GetBackgroundTask(); got.GetChildSessionId() != "child-thread" || got.GetTaskId() != "native-task" {
		t.Fatalf("task identity lost: %v", item)
	}
}

func TestW1ReportPreviewAndResultHaveSeparateLimits(t *testing.T) {
	body := "已完成检查。\n\n" + strings.Repeat("长", 7000)
	now := time.Unix(100, 0)
	update := translateCanonicalItem(runtime.BackgroundTaskEvent{Task: runtime.BackgroundTask{
		TaskID: "child", ToolUseID: "launch", Kind: runtime.BgAgent, State: "completed", Report: body,
	}}, nil, now)
	if got := update.GetBackgroundTask().GetReport(); got != "已完成检查。" {
		t.Fatalf("preview length = %d", len(got))
	}
	result := translateCanonicalItem(runtime.ToolCompletedEvent{ToolUseID: "launch", Output: body, SubagentReport: true}, nil, now)
	if result.Text != body || result.FullSize != 0 {
		t.Fatalf("report result stored %d of %d bytes", len(result.Text), len(body))
	}
	tool := translateCanonicalItem(runtime.ToolCompletedEvent{ToolUseID: "command", Output: body}, nil, now)
	if len(tool.Text) > maxToolText || tool.FullSize != uint64(len(body)) {
		t.Fatalf("ordinary tool result cap changed: %d, full size %d", len(tool.Text), tool.FullSize)
	}
}
