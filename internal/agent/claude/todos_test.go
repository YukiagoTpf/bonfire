package claude

import (
	"encoding/json"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The task tools reach the hub as to-do calls with their input whole and
// their results' words, which the hub reads the list from
// (docs/protocol.md §5.6). Lines after Claude Code 2.1's formats.
func TestTaskToolItems(t *testing.T) {
	path := writeLines(t,
		`{"type":"user","message":{"role":"user","content":"plan it"},"turnOrigin":"human"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"TaskCreate","input":{"subject":"Run the tests","description":"make test","activeForm":"Running the tests"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Task #1 created successfully: Run the tests"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"TaskUpdate","input":{"taskId":"1","status":"in_progress"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"Updated task #1 status"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_3","name":"TodoWrite","input":{"todos":[{"content":"Fix","status":"pending","activeForm":"Fixing"}]}}]}}`,
	)
	b, err := OpenTranscript(path, "", "").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var calls, results []*pb.Item
	for _, it := range b.Items {
		switch it.Kind {
		case pb.ItemKind_ITEM_KIND_TOOL_USE:
			calls = append(calls, it)
		case pb.ItemKind_ITEM_KIND_TOOL_RESULT:
			results = append(results, it)
		}
	}
	if len(calls) != 3 || len(results) != 2 {
		t.Fatalf("%d calls, %d results", len(calls), len(results))
	}
	for _, c := range calls {
		if c.ToolKind != pb.ToolKind_TOOL_KIND_TASKS || !json.Valid([]byte(c.ToolInput)) {
			t.Fatalf("call %v", c)
		}
	}
	var in struct{ Subject string }
	if json.Unmarshal([]byte(calls[0].ToolInput), &in); in.Subject != "Run the tests" || calls[0].ToolName != "TaskCreate" {
		t.Fatalf("create %v", calls[0])
	}
	if results[0].ToolUseId != "toolu_1" || results[0].Text != "Task #1 created successfully: Run the tests" {
		t.Fatalf("result %v", results[0])
	}
}
