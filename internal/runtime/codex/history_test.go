package codex

import (
	"context"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestExecListSessionsAndReadHistory(t *testing.T) {
	ctx := context.Background()
	host := runtimetest.NewFakeHost(t)
	host.SetAmbientEnv(map[string]string{"CODEX_HOME": "/tmp/codex-home"})

	list := host.QueueExec(
		runtimetest.RecordingEntry{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`},
		runtimetest.RecordingEntry{T: 2, Dir: "in", Line: `{"id":1,"result":{"userAgent":"codex/0.172.0"}}`},
		runtimetest.RecordingEntry{T: 3, Dir: "out", Line: `{"method":"initialized"}`},
		runtimetest.RecordingEntry{T: 4, Dir: "out", Line: `{"id":2,"method":"thread/list"}`},
		runtimetest.RecordingEntry{T: 5, Dir: "in", Line: `{"id":2,"result":{"data":[` +
			`{"id":"thr-old","preview":"say \"hi\"","cwd":"/home/me/p","model":"gpt","updatedAt":100},` +
			`{"id":"thr-other","preview":"x","cwd":"/home/me/other","model":"gpt","updatedAt":300},` +
			`{"id":"thr-new","name":"newest","preview":"nope","cwd":"/home/me/p","model":"gpt-new","updatedAt":200}` +
			`],"nextCursor":null}}`},
	)
	got, err := New().ListSessions(ctx, host, runtime.SessionFilter{Cwd: "/home/me/p", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Ref.NativeID != "thr-new" || got[1].Ref.NativeID != "thr-old" {
		t.Fatalf("sessions = %+v", got)
	}
	if got[0].Title != "newest" || got[0].Model != "gpt-new" || got[0].Cwd != "/home/me/p" {
		t.Fatalf("newest = %+v", got[0])
	}
	if got[1].Title != `say "hi"` {
		t.Fatalf("title = %q", got[1].Title)
	}
	if !list.Closed() {
		t.Fatal("thread/list left the exec stream open")
	}
	joined := strings.Join(list.WriteLines(), "\n")
	if !strings.Contains(joined, "thread/list") || strings.Contains(joined, "plugin/list") {
		t.Fatalf("writes = %s", joined)
	}
	if strings.Contains(joined, "disabledPluginIds") {
		t.Fatalf("list disabled plugins: %s", joined)
	}

	hist := host.QueueExec(
		runtimetest.RecordingEntry{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`},
		runtimetest.RecordingEntry{T: 2, Dir: "in", Line: `{"id":1,"result":{}}`},
		runtimetest.RecordingEntry{T: 3, Dir: "out", Line: `{"method":"initialized"}`},
		runtimetest.RecordingEntry{T: 6, Dir: "out", Line: `{"id":2,"method":"thread/turns/list"}`},
		runtimetest.RecordingEntry{T: 7, Dir: "in", Line: `{"id":2,"result":{"data":[{"id":"turn-1","items":[` +
			`{"type":"userMessage","id":"u1","clientId":"c1","content":[{"type":"text","text":"hi"}]},` +
			`{"type":"reasoning","id":"r1","summary":["think"]},` +
			`{"type":"commandExecution","id":"t1","command":"echo hi","status":"completed","exitCode":0,"aggregatedOutput":"hi"},` +
			`{"type":"agentMessage","id":"a1","text":"hello","phase":"final_answer"}` +
			`]}],"nextCursor":"cur-2"}}`},
	)
	batch, err := New().ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "thr-1"}, "", "page:cur-1")
	if err != nil {
		t.Fatal(err)
	}
	if batch.HistoryID != "thr-1" || batch.Cursor != "page:cur-2" {
		t.Fatalf("batch id=%s cursor=%s", batch.HistoryID, batch.Cursor)
	}
	// Each turn comes between its TurnStarted and TurnEnded, both anchored on
	// the Codex turn id, which is also the TurnID.
	if len(batch.Events) != 7 {
		t.Fatalf("events = %#v", batch.Events)
	}
	begin, ok := batch.Events[0].(runtime.TurnStartedEvent)
	if !ok || begin.TurnID != "turn-1" || begin.NativeAnchor != "turn-1" || begin.Prompt != "hi" || begin.ClientMsgID != "c1" || begin.Trigger != runtime.TriggerUser || begin.AgentInitiated {
		t.Fatalf("turn start = %#v", batch.Events[0])
	}
	end, ok := batch.Events[6].(runtime.TurnEndedEvent)
	if !ok || end.TurnID != "turn-1" || end.NativeAnchor != "turn-1" || end.Status != runtime.TurnCompleted {
		t.Fatalf("turn end = %#v", batch.Events[6])
	}
	evs := batch.Events[1:6]
	msg, ok := evs[0].(runtime.MessageEvent)
	if !ok || msg.Role != runtime.RoleUser || msg.Text != "hi" || msg.ClientMsgID != "c1" || msg.TurnID != "turn-1" {
		t.Fatalf("user = %#v", evs[0])
	}
	think, ok := evs[1].(runtime.ThinkingEvent)
	if !ok || think.Text != "think" {
		t.Fatalf("think = %#v", evs[1])
	}
	started, ok := evs[2].(runtime.ToolStartedEvent)
	if !ok || started.ToolName != "commandExecution" || started.Summary != "echo hi" {
		t.Fatalf("tool start = %#v", evs[2])
	}
	done, ok := evs[3].(runtime.ToolCompletedEvent)
	if !ok || done.Output != "hi" || done.IsError || done.ToolUseID != "t1" {
		t.Fatalf("tool done = %#v", evs[3])
	}
	reply, ok := evs[4].(runtime.MessageEvent)
	if !ok || reply.Role != runtime.RoleAssistant || reply.Text != "hello" || reply.Phase != "final" {
		t.Fatalf("assistant = %#v", evs[4])
	}
	hjoined := strings.Join(hist.WriteLines(), "\n")
	// A persisted thread is listed without resuming it (no writer lock).
	if strings.Contains(hjoined, "thread/resume") {
		t.Fatalf("history resumed the thread: %s", hjoined)
	}
	if !strings.Contains(hjoined, "thread/turns/list") || !strings.Contains(hjoined, `"cursor":"cur-1"`) || !strings.Contains(hjoined, `"itemsView":"full"`) {
		t.Fatalf("turns write = %s", hjoined)
	}
	if !hist.Closed() {
		t.Fatal("history left the exec stream open")
	}
	if host.SpawnCount() != 0 {
		t.Fatalf("passive history spawned %d", host.SpawnCount())
	}
	for _, call := range host.ExecCalls() {
		if strings.Join(call.Spec.Argv, " ") != "codex app-server --listen stdio://" {
			t.Fatalf("argv = %v", call.Spec.Argv)
		}
		if len(call.Spec.Env) != 0 {
			t.Fatalf("exec env = %v", call.Spec.Env)
		}
	}

	emptyHost := runtimetest.NewFakeHost(t)
	empty, err := New().ReadHistory(ctx, emptyHost, runtime.SessionRef{}, "", "")
	if err != nil || empty == nil || len(empty.Events) != 0 {
		t.Fatalf("empty history = %+v err=%v", empty, err)
	}
	if emptyHost.ExecCount() != 0 {
		t.Fatalf("empty id execs = %d", emptyHost.ExecCount())
	}
}
