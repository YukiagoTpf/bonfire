package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestW1AgentHistory(t *testing.T) {
	body, err := os.ReadFile("testdata/w1-agent-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(body, &items); err != nil {
		t.Fatal(err)
	}
	var last runtime.BackgroundTask
	for _, ev := range historyTurnEvents(historyTurn{ID: "turn", Items: items}, time.Now()) {
		switch e := ev.(type) {
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				t.Error("parent agent input became a user message")
			}
		case runtime.TurnStartedEvent:
			if e.Trigger == runtime.TriggerUser {
				t.Error("parent agent input opened a user turn")
			}
		case runtime.BackgroundTaskEvent:
			last = e.Task
		}
	}
	if last.ChildSessionID != "child" || last.State != "completed" || last.ToolUseID != "spawn" {
		t.Errorf("last child task = %+v", last)
	}
}

func TestW1LiveSubagent(t *testing.T) {
	fixture, err := os.ReadFile("testdata/w1-agent-live.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	report := "The project has one test.\n\n" + strings.Repeat("x", 20<<10)
	wire, _ := json.Marshal(report)
	fixture = []byte(strings.ReplaceAll(string(fixture), "The project has one test.", string(wire[1:len(wire)-1])))
	_, r, _, tr := openScript(t, t.Context(), nil)
	if !r.Caps().BackgroundTasks {
		t.Fatal("background tasks capability is off")
	}
	for _, line := range strings.Split(strings.TrimSpace(string(fixture)), "\n") {
		tr.PushStdoutLine(line)
	}
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.ItemID == "barrier"
	})
	var got []runtime.BackgroundTask
	var users, turns, ends, fullReports int
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			turns++
		case runtime.TurnEndedEvent:
			ends++
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				users++
				if e.ItemID != "user-input" || e.Interjection {
					t.Errorf("user message = %+v", e)
				}
			}
		case runtime.BackgroundTaskEvent:
			got = append(got, e.Task)
		case runtime.ToolCompletedEvent:
			if e.ChildSessionID == "child" && e.Output == report {
				fullReports++
			}
		}
	}
	if users != 1 || turns != 1 || ends != 1 {
		t.Errorf("user messages=%d, turns started=%d, turns ended=%d", users, turns, ends)
	}
	if len(got) < 2 || got[0].State != "running" || got[0].ToolUses != 0 ||
		got[1].State != "running" || got[1].AgentName != "Check" {
		t.Fatalf("launch updates = %+v", got)
	}
	last := got[len(got)-1]
	if last.ChildSessionID != "child" || last.ToolUseID != "spawn" || last.State != "completed" ||
		last.Report != "The project has one test." || last.ToolUses != 1 || last.TotalTokens != 101 ||
		last.Progress != "ls" || last.EndedAt == nil || last.EndedAt.UnixMilli() != 4000 {
		t.Fatalf("final task = %+v", last)
	}
	withReport := 0
	for _, task := range got {
		if task.Report != "" {
			withReport++
		}
	}
	if withReport != 1 || fullReports != 1 {
		t.Errorf("report previews=%d, full report results=%d", withReport, fullReports)
	}
}

func TestW1NativeChildSource(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	host := runtimetest.NewFakeHost(t)
	home := t.TempDir()
	host.SetAmbientEnv(map[string]string{"CODEX_HOME": home})
	dir := filepath.Join(home, "sessions", "2026", "12", "12")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := `{"type":"session_meta","payload":{"id":"` + id + `","source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent"}}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-12-12T00-00-00-"+id+".jsonl"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	host.QueueExec(
		runtimetest.RecordingEntry{Dir: "out", Line: `{"id":1,"method":"initialize"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"id":1,"result":{}}`},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"method":"initialized"}`},
		runtimetest.RecordingEntry{Dir: "out", Line: `{"id":2,"method":"thread/turns/list"}`},
		runtimetest.RecordingEntry{Dir: "in", Line: `{"id":2,"result":{"data":[{"id":"turn","status":"completed","items":[{"type":"userMessage","id":"child-input","content":[{"type":"text","text":"Inspect the project"}]}]}]}}`},
	)
	batch, err := New().ReadHistory(t.Context(), host, runtime.SessionRef{Agent: runtime.KindCodex, NativeID: id}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Events) != 2 {
		t.Fatalf("child history = %+v", batch.Events)
	}
	if start, ok := batch.Events[0].(runtime.TurnStartedEvent); !ok || start.Trigger != runtime.TriggerContinuation || start.Prompt != "" {
		t.Fatalf("child turn start = %+v", batch.Events[0])
	}
}

func TestW1CollaborationHistoryKeepsEachFullReport(t *testing.T) {
	body := "The project has one test.\n\n" + strings.Repeat("x", 20<<10)
	reports := map[string]string{"first-child": body, "second-child": "The docs are current."}
	item := threadItem{
		Type: "collabAgentToolCall", ID: "spawn", Tool: "spawnAgent", Status: "completed",
		ReceiverThreadIDs: []string{"first-child", "second-child"}, AgentsStates: map[string]agentStatus{},
	}
	for id, report := range reports {
		item.AgentsStates[id] = agentStatus{Status: "completed", Message: report}
	}
	wire, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var full = map[string]string{}
	var previews = map[string]string{}
	ids := map[string]bool{}
	for _, ev := range historyEvents("turn", []json.RawMessage{wire}, time.Now()) {
		switch e := ev.(type) {
		case runtime.ToolCompletedEvent:
			if e.ChildSessionID == "" {
				continue
			}
			if ids[e.ToolUseID] || !e.SubagentReport {
				t.Errorf("report result lost its individual identity for %s", e.ChildSessionID)
			}
			ids[e.ToolUseID] = true
			full[e.ChildSessionID] = e.Output
		case runtime.BackgroundTaskEvent:
			previews[e.Task.ChildSessionID] = e.Task.Report
		}
	}
	for id, report := range reports {
		if full[id] != report || previews[id] != strings.SplitN(report, "\n\n", 2)[0] {
			t.Errorf("%s got %d bytes of preview and %d bytes of full report", id, len(previews[id]), len(full[id]))
		}
	}
}
