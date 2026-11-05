package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// update_plan as a plain function call and from a code-mode cell (made up
// after Codex 0.166's tool schema: no local rollout has one).
func TestPlanUpdates(t *testing.T) {
	lines := []string{
		`{"timestamp":"2026-11-05T10:00:00.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{"timestamp":"2026-11-05T10:00:00.100Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"fix it"}]}}}`,
		`{"timestamp":"2026-11-05T10:00:01.000Z","type":"response_item","payload":{"type":"function_call","name":"update_plan","arguments":"{\"explanation\":\"first\",\"plan\":[{\"step\":\"Read the code\",\"status\":\"in_progress\"},{\"step\":\"Fix the bug\",\"status\":\"pending\"}]}","call_id":"c1"}}`,
		`{"timestamp":"2026-11-05T10:00:01.100Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"Plan updated"}}`,
		`{"timestamp":"2026-11-05T10:00:02.000Z","type":"response_item","payload":{"type":"custom_tool_call","status":"completed","call_id":"c2","name":"exec","input":"await tools.update_plan({\n  plan: [\n    {step: 'Read the code', status: \"completed\"},\n    {step: \"Fix the \\\"bug\\\"\", status: 'in_progress',},\n  ],\n});\ntext(await tools.exec_command({cmd:\"make test\"}));\n"}}`,
		// Other calls are not items.
		`{"timestamp":"2026-11-05T10:00:03.000Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"ls\"}","call_id":"c3"}}`,
		`{"timestamp":"2026-11-05T10:00:04.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`,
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
	type step struct{ Step, Status string }
	var plans [][]step
	results := 0
	ids := map[string]bool{}
	for _, it := range b.Items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT && ids[it.ToolUseId] {
			results++
			continue
		}
		if it.ToolName != planTool {
			if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
				t.Fatalf("unexpected call: %v", it)
			}
			continue
		}
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
			if it.ToolKind != pb.ToolKind_TOOL_KIND_TASKS || it.ToolUseId == "" || it.Source == "" {
				t.Fatalf("plan call: %v", it)
			}
			var in struct{ Plan []step }
			if err := json.Unmarshal([]byte(it.ToolInput), &in); err != nil {
				t.Fatalf("plan input %q: %v", it.ToolInput, err)
			}
			plans = append(plans, in.Plan)
			ids[it.ToolUseId] = true
		}
	}
	want := [][]step{
		{{"Read the code", "in_progress"}, {"Fix the bug", "pending"}},
		{{"Read the code", "completed"}, {`Fix the "bug"`, "in_progress"}},
	}
	if len(plans) != len(want) || results != len(want) {
		t.Fatalf("plans %v, %d results", plans, results)
	}
	for i := range want {
		if len(plans[i]) != len(want[i]) {
			t.Fatalf("plan %d: %v", i, plans[i])
		}
		for j := range want[i] {
			if plans[i][j] != want[i][j] {
				t.Fatalf("plan %d step %d: %v, want %v", i, j, plans[i][j], want[i][j])
			}
		}
	}
}
