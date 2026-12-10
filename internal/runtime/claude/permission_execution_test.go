package claude

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestBypassPermissionClosesWhenCommandStarts(t *testing.T) {
	ctx := ctx5(t)
	first, _ := cut(without(load(t, "permission_bash.jsonl"), isUserWrite), func(e runtimetest.RecordingEntry) bool {
		return e.Dir == "in" && strings.Contains(e.Line, `"subtype":"can_use_tool"`)
	})
	for i := range first {
		first[i].Line = strings.ReplaceAll(first[i].Line, `"current_permission_mode":"default"`, `"current_permission_mode":"bypassPermissions"`)
		first[i].Line = strings.ReplaceAll(first[i].Line, `"permissionMode":"default"`, `"permissionMode":"bypassPermissions"`)
	}
	tr := runtimetest.NewReplayTransport(first...)
	req := defaultReq()
	req.AllowBypassPermissions = true
	req.Options.PermissionMode = "bypassPermissions"
	ad, host, r := openOn(t, tr, req)
	card := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if card.ToolUseID == "" || r.State().Options.PermissionMode != "bypassPermissions" {
		t.Fatalf("expected a correlated card in bypass mode, got %+v in %q", card, r.State().Options.PermissionMode)
	}
	// InteractionOpened is published before the checkpoint for its frame.
	// Restore from the checkpoint that actually contains this card.
	evs := until[runtime.CheckpointEvent](t, ctx, r, func(cp runtime.CheckpointEvent) bool {
		return adapterState(t, cp.State).Pending[card.ID] != nil
	})
	checkpoint := evs[len(evs)-1].(runtime.CheckpointEvent).State
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"other","tool_use_id":"other-tool","is_backgrounded":false,"task_type":"local_bash"}`)
	tr.PushStdoutLine(`{"type":"prompt_suggestion","suggestion":"unrelated task is running"}`)
	if closed := find[runtime.InteractionClosedEvent](until[runtime.PromptSuggestionEvent](t, ctx, r, nil)); len(closed) != 0 {
		t.Fatalf("unrelated task closed permission card: %+v", closed)
	}
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"command","tool_use_id":"` + card.ToolUseID + `","is_backgrounded":false,"task_type":"local_bash"}`)
	// A subsequent frame provides a barrier while the command is still running.
	tr.PushStdoutLine(`{"type":"prompt_suggestion","suggestion":"barrier"}`)
	before := len(tr.WriteLines())
	closed := find[runtime.InteractionClosedEvent](until[runtime.PromptSuggestionEvent](t, ctx, r, nil))
	if len(closed) != 1 || closed[0].ID != card.ID || closed[0].Reason != runtime.IxAnsweredLocally {
		t.Fatalf("card must close as soon as its command starts, got %+v", closed)
	}
	err := r.Respond(ctx, card.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optDeny}})
	if !errors.Is(err, runtime.ErrInteractionExpired) || len(tr.WriteLines()) != before {
		t.Fatalf("late answer = %v, want expired with no write", err)
	}

	// Old versions checkpointed the executing task alongside its stale card.
	saved := adapterState(t, checkpoint)
	saved.Tasks = map[string]*taskState{
		"command": {TaskType: "local_bash", Running: true, Task: runtime.BackgroundTask{TaskID: "command", ToolUseID: card.ToolUseID}},
	}
	checkpoint.AdapterState, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	resumedTransport := runtimetest.NewManualTransport()
	t.Cleanup(func() { _ = resumedTransport.Detach() })
	resumed, err := ad.Attach(ctx, host, resumedTransport, checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	evs = until[runtime.InteractionClosedEvent](t, ctx, resumed, nil)
	if restored := find[runtime.InteractionOpenedEvent](evs); len(restored) != 0 {
		t.Fatalf("restored an already executing command's card: %+v", restored)
	}
	if got := find[runtime.InteractionClosedEvent](evs)[0]; got.ID != card.ID || got.Reason != runtime.IxAnsweredLocally {
		t.Fatalf("restored card close = %+v", got)
	}
}
