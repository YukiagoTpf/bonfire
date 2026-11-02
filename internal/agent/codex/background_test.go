package codex

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Background terminals as Codex 0.166 writes them (recorded 2026-11-03,
// shortened): code mode's exec cell starts a command that yields with its
// session id; the turn ends with it running; /stop ends it later.
func TestBackgroundTerminals(t *testing.T) {
	lines := []string{
		// An ordinary command: yields, is polled, ends in the turn.
		`{"timestamp":"2026-11-02T16:20:00.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{"timestamp":"2026-11-02T16:20:00.100Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"sleep a bit"}]}}}`,
		`{"timestamp":"2026-11-02T16:20:01.000Z","type":"response_item","payload":{"type":"custom_tool_call","status":"completed","call_id":"c0","name":"exec","input":"text(await tools.exec_command({cmd:\"sleep 5\",yield_time_ms:1000}));\n"}}`,
		`{"timestamp":"2026-11-02T16:20:02.000Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c0","output":[{"type":"input_text","text":"Script completed\nWall time 1.0 seconds\nOutput:\n"},{"type":"input_text","text":"{\"chunk_id\":\"a\",\"wall_time_seconds\":1.0,\"session_id\":111,\"original_token_count\":0,\"output\":\"\"}"}]}}`,
		`{"timestamp":"2026-11-02T16:20:06.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","process_id":"111","command":["/bin/zsh","-lc","sleep 5"],"status":"completed","aggregated_output":"","exit_code":0}}}`,
		`{"timestamp":"2026-11-02T16:20:07.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`,
		// Left running: code mode and a plain exec_command call.
		`{"timestamp":"2026-11-02T16:22:16.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`,
		`{"timestamp":"2026-11-02T16:22:16.100Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u2","content":[{"type":"text","text":"start them"}]}}}`,
		`{"timestamp":"2026-11-02T16:22:22.607Z","type":"response_item","payload":{"type":"custom_tool_call","status":"completed","call_id":"c1","name":"exec","input":"const r = await tools.exec_command({cmd:\"sleep 400 && echo late\",yield_time_ms:1000,max_output_tokens:100}); text(r);\n"}}`,
		`{"timestamp":"2026-11-02T16:22:23.789Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c1","output":[{"type":"input_text","text":"Script completed\nWall time 1.2 seconds\nOutput:\n"},{"type":"input_text","text":"{\"chunk_id\":\"e3efa4\",\"wall_time_seconds\":1.002049,\"session_id\":63621,\"original_token_count\":0,\"output\":\"\"}"}]}}`,
		`{"timestamp":"2026-11-02T16:22:24.000Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"npm run dev\",\"yield_time_ms\":1000}","call_id":"c2"}}`,
		`{"timestamp":"2026-11-02T16:22:25.000Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c2","output":"Chunk ID: b\nWall time: 1.0 seconds\nProcess running with session ID 222\nOriginal token count: 0\nOutput:\n"}}`,
		`{"timestamp":"2026-11-02T16:22:27.334Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a2","content":[{"type":"Text","text":"started"}]}}}`,
		`{"timestamp":"2026-11-02T16:22:27.394Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t2"}}`,
		// /stop.
		`{"timestamp":"2026-11-02T16:22:38.570Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-2","process_id":"63621","command":["/bin/zsh","-lc","sleep 400 && echo late"],"status":"failed","aggregated_output":"","exit_code":-1}}}`,
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	var data []byte
	for _, l := range lines {
		data = append(data, l+"\n"...)
	}
	os.WriteFile(path, data, 0o644)
	b, err := OpenTranscript(path, "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i, it := range b.Items {
		switch it.NoticeKind {
		case "background_start":
			// Reported before the end of the turn that left it.
			if next := b.Items[i+1]; !next.TurnEnd && next.NoticeKind != "background_start" {
				t.Fatalf("after a start: %v", next)
			}
			got = append(got, "start "+it.ToolUseId+" "+it.Text)
		case "task_notification":
			got = append(got, "end "+it.ToolUseId+" "+it.Text)
		}
		if it.Source == "" {
			t.Fatalf("no source: %v", it)
		}
	}
	want := []string{
		"start proc-222 npm run dev",
		"start proc-63621 sleep 400 && echo late",
		`end proc-63621 Background terminal "sleep 400 && echo late" was stopped`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}
