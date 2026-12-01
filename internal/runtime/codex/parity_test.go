package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestParityToolRows(t *testing.T) {
	cases := []struct {
		name string
		item string
		want []parityToolRow
	}{
		{"read", `{"type":"commandExecution","id":"c","command":"/bin/zsh -lc 'cat a.txt'","commandActions":[{"type":"read","command":"cat a.txt","path":"a.txt","name":"a.txt"}]}`,
			[]parityToolRow{{"c", "exec", runtime.ToolRead, "cat a.txt", "a.txt", "", 0, 0}}},
		{"search", `{"type":"commandExecution","id":"c","command":"/bin/zsh -lc 'ls && rg hi'","commandActions":[{"type":"listFiles","command":"ls"},{"type":"search","command":"rg hi"}]}`,
			[]parityToolRow{{"c", "exec", runtime.ToolSearch, "ls && rg hi", "", "", 0, 0}}},
		{"mixed", `{"type":"commandExecution","id":"c","command":"/bin/zsh -lc 'cat a.txt && echo hi'","commandActions":[{"type":"read","command":"cat a.txt","path":"a.txt"},{"type":"unknown","command":"echo hi"}]}`,
			[]parityToolRow{{"c", "exec", runtime.ToolRun, "cat a.txt && echo hi", "", "", 0, 0}}},
		{"patch", `{"type":"fileChange","id":"p","changes":[{"path":"c.txt","kind":{"type":"delete"},"diff":"gone\n"},{"path":"a.txt","kind":{"type":"add"},"diff":"hi\nthere\n"},{"path":"b.txt","kind":{"type":"update"},"diff":"--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-old\n+new\n"}]}`,
			[]parityToolRow{
				{"p", "apply_patch", runtime.ToolEdit, "a.txt", "a.txt", "+hi\n+there", 2, 0},
				{"p#1", "apply_patch", runtime.ToolEdit, "b.txt", "b.txt", "@@ -1 +1 @@\n-old\n+new", 1, 1},
				{"p#2", "apply_patch", runtime.ToolEdit, "c.txt", "c.txt", "-gone", 0, 1},
			}},
		{"MCP", `{"type":"mcpToolCall","id":"m","server":"docs","tool":"search"}`,
			[]parityToolRow{{"m", "docs.search", runtime.ToolOther, "docs.search", "", "", 0, 0}}},
		{"unknown", `{"type":"futureTool","id":"u","arguments":{"a":1}}`,
			[]parityToolRow{{"u", "futuretool", runtime.ToolOther, "futuretool", "", "", 0, 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRunner(runtimetest.NewFakeHost(t), nil, "holder", runtime.OpenReq{})
			params := json.RawMessage(fmt.Sprintf(`{"turnId":"t","item":%s}`, tc.item))
			r.onNotify("item/started", params)
			r.onNotify("item/completed", params)
			history := historyEvents("t", []json.RawMessage{json.RawMessage(tc.item)}, r.host.Now())
			for _, stream := range []struct {
				name string
				evs  []runtime.Event
			}{{"live", f3buffered(r)}, {"history", history}} {
				t.Run(stream.name, func(t *testing.T) {
					var rows []parityToolRow
					done := make(map[string]runtime.ToolCompletedEvent)
					for _, ev := range stream.evs {
						switch e := ev.(type) {
						case runtime.ToolStartedEvent:
							rows = append(rows, parityToolRow{e.ToolUseID, e.ToolName, e.ToolKind, e.Summary, e.FilePath, e.Diff, e.LinesAdded, e.LinesRemoved})
						case runtime.ToolCompletedEvent:
							done[e.ToolUseID] = e
						case runtime.RawEvent:
							if e.Visible {
								t.Errorf("visible raw item: %s", e.RawType)
							}
						}
					}
					if !reflect.DeepEqual(rows, tc.want) {
						t.Fatalf("rows = %+v, want %+v", rows, tc.want)
					}
					for _, row := range tc.want {
						e, ok := done[row.id]
						if !ok || e.FilePath != row.path || e.Diff != row.diff || e.LinesAdded != row.added || e.LinesRemoved != row.removed {
							t.Errorf("result for %s = %+v, want fields from %+v", row.id, e, row)
						}
					}
				})
			}
		})
	}
}

type parityToolRow struct {
	id, name            string
	kind                runtime.ToolKind
	summary, path, diff string
	added, removed      uint32
}

func TestParityApprovalSubjects(t *testing.T) {
	t.Run("command", func(t *testing.T) {
		r, _ := openFixture(t, "approval.jsonl")
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "x"}); err != nil {
			t.Fatal(err)
		}
		card := waitEvent(t, r, isInteractionOpened).(runtime.InteractionOpenedEvent)
		p := card.Permission
		if p == nil || p.ToolName != "exec" || p.Summary != "curl -fsS -o /dev/null https://example.com" || p.Input != "/bin/zsh -lc 'curl -fsS -o /dev/null https://example.com'" {
			t.Fatalf("command permission = %+v", p)
		}
	})
	t.Run("file", func(t *testing.T) {
		r := newRunner(runtimetest.NewFakeHost(t), nil, "holder", runtime.OpenReq{})
		r.onLine([]byte(`{"method":"item/started","params":{"turnId":"t","item":{"type":"fileChange","id":"p","changes":[{"path":"b.txt","kind":{"type":"add"},"diff":"hi\n"},{"path":"a.txt","kind":{"type":"delete"},"diff":"gone\n"}]}}}`))
		var stored storedState
		if err := json.Unmarshal(r.State().AdapterState, &stored); err != nil {
			t.Fatal(err)
		}
		restored := newRunner(r.host, nil, "holder", runtime.OpenReq{})
		restored.restore(stored)
		for _, runner := range []*runner{r, restored} {
			runner.onLine([]byte(`{"id":7,"method":"item/fileChange/requestApproval","params":{"itemId":"p","turnId":"t","reason":"extra write access","grantRoot":"/tmp/example"}}`))
			card := waitEvent(t, runner, isInteractionOpened).(runtime.InteractionOpenedEvent)
			p := card.Permission
			if p == nil || p.ToolName != "apply_patch" || p.Summary != "a.txt, b.txt" || p.Reason != "extra write access" || !p.Destructive || len(p.Options) != 4 {
				t.Errorf("file permission = %+v", p)
			}
		}
	})
	t.Run("legacy patch", func(t *testing.T) {
		_, r, tr, _ := openScript(t, context.Background(), nil)
		tr.PushStdoutLine(`{"id":7,"method":"applyPatchApproval","params":{"conversationId":"thr-1","callId":"p","reason":"cleanup","fileChanges":{"b.txt":{"type":"add","content":"hi\n"},"a.txt":{"type":"delete","content":"gone\n"}}}}`)
		card := waitEvent(t, r, isInteractionOpened).(runtime.InteractionOpenedEvent)
		p := card.Permission
		if card.ToolUseID != "p" || p == nil || p.ToolName != "apply_patch" || p.Summary != "a.txt, b.txt" || p.Reason != "cleanup" || !p.Destructive || len(p.Options) != 4 {
			t.Fatalf("legacy permission = %+v, tool ID = %q", p, card.ToolUseID)
		}
		if err := r.Respond(context.Background(), card.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: p.Options[0].ID}}); err != nil {
			t.Fatal(err)
		}
		writes := tr.WriteLines()
		if got := writes[len(writes)-1]; got != `{"id":7,"result":{"decision":"approved"}}` {
			t.Fatalf("legacy reply = %s", got)
		}
	})
}

func isInteractionOpened(ev runtime.Event) bool {
	_, ok := ev.(runtime.InteractionOpenedEvent)
	return ok
}

func TestParityPlan(t *testing.T) {
	r := newRunner(runtimetest.NewFakeHost(t), nil, "holder", runtime.OpenReq{})
	r.ref.NativeID = "thr-1"
	r.onLine([]byte(`{"method":"turn/plan/updated","params":{"turnId":"t","explanation":null,"plan":[{"step":"Read","status":"completed"},{"step":"Edit","status":"inProgress"},{"step":"Check","status":"pending"}]}}`))
	r.onLine([]byte(`{"method":"turn/plan/updated","params":{"threadId":"thr-other","turnId":"t","plan":[]}}`))
	r.onLine([]byte(`{"method":"turn/plan/updated","params":{"turnId":"t"}}`))
	r.onLine([]byte(`{"method":"turn/plan/updated","params":{"turnId":"t","explanation":null,"plan":[]}}`))
	r.onLine([]byte(`{"method":"item/completed","params":{"turnId":"t","item":{"type":"plan","id":"p","text":"A proposed plan"}}}`))
	var updates []runtime.TodoUpdatedEvent
	var message runtime.MessageEvent
	for _, ev := range f3buffered(r) {
		switch e := ev.(type) {
		case runtime.TodoUpdatedEvent:
			updates = append(updates, e)
		case runtime.MessageEvent:
			message = e
		}
	}
	if message.Text != "A proposed plan" || message.Phase != "plan" {
		t.Errorf("proposed plan = %+v", message)
	}
	if len(updates) != 2 || len(updates[0].Items) != 3 || len(updates[1].Items) != 0 || updates[0].Seq == 0 || updates[1].Seq <= updates[0].Seq {
		t.Fatalf("checklist updates = %+v", updates)
	}
	for i, want := range []runtime.TodoItem{{Text: "Read", Status: runtime.TodoDone}, {Text: "Edit", Status: runtime.TodoInProgress}, {Text: "Check", Status: runtime.TodoPending}} {
		got := updates[0].Items[i]
		if got.Text != want.Text || got.Status != want.Status || got.ID == "" || updates[0].TurnID != "t" {
			t.Errorf("step %d = %+v (%s), want %+v", i, got, updates[0].TurnID, want)
		}
	}
}

func TestParityInterruptionIsNotAnAPIError(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   runtime.TurnStatus
	}{{"interrupted", runtime.TurnInterrupted}, {"cancelled", runtime.TurnCancelled}} {
		t.Run(tc.status, func(t *testing.T) {
			r := newRunner(runtimetest.NewFakeHost(t), nil, "holder", runtime.OpenReq{})
			r.onLine([]byte(f3started("t")))
			turn := fmt.Sprintf(`{"id":"t","status":%q,"error":{"message":"Turn aborted"}}`, tc.status)
			r.onLine([]byte(`{"method":"turn/completed","params":{"turn":` + turn + `}}`))
			var stored historyTurn
			if err := json.Unmarshal([]byte(turn), &stored); err != nil {
				t.Fatal(err)
			}
			for _, evs := range [][]runtime.Event{f3buffered(r), historyTurnEvents(stored, r.host.Now())} {
				end, ok := evs[len(evs)-1].(runtime.TurnEndedEvent)
				if !ok || end.Status != tc.want || end.Error != nil {
					t.Errorf("turn end = %+v, want %s without an API error", evs[len(evs)-1], tc.want)
				}
			}
		})
	}
}

func TestParityNoRawNotices(t *testing.T) {
	r := newRunner(runtimetest.NewFakeHost(t), nil, "holder", runtime.OpenReq{})
	r.ref.NativeID = "thr-1"
	const unknownMethod = "thread/future/updated"
	const unknownParams = `{"threadId":"thr-1","debug":true}`
	for _, line := range []string{
		`app-server diagnostic`,
		`{"method":"turn/started","params":{}}`,
		f3started("t"), f3started("t"),
		`{"method":"item/fileChange/outputDelta","params":{"turnId":"t","itemId":"p","delta":"patch output"}}`,
		`{"method":"` + unknownMethod + `","params":` + unknownParams + `}`,
		`{"method":"warning","params":{"message":"A useful warning"}}`,
	} {
		r.onLine([]byte(line))
	}
	starts, warnings := 0, 0
	sawUnknown := false
	for _, ev := range f3buffered(r) {
		switch e := ev.(type) {
		case runtime.RawEvent:
			if e.Visible || e.RawType != "codex:"+e.Summary {
				t.Errorf("raw event %q has visibility %t and summary %q", e.RawType, e.Visible, e.Summary)
			}
			if e.RawType == "codex:"+unknownMethod && string(e.Payload) == unknownParams {
				sawUnknown = true
			}
		case runtime.TurnStartedEvent:
			starts++
		case runtime.NoticeEvent:
			if e.NoticeKind == "warning" && e.Text == "A useful warning" {
				warnings++
			}
		}
	}
	if starts != 1 || warnings != 1 {
		t.Fatalf("starts=%d, warnings=%d, want one of each", starts, warnings)
	}
	if !sawUnknown {
		t.Error("unknown notification was not preserved as a raw event")
	}
}
