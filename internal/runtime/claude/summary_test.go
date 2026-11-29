package claude

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A Bash card's summary is the command that will run; the agent's own
// description of it goes with the reason.
func TestPermissionSummaryIsTheCommand(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-1","request":{"subtype":"can_use_tool","tool_name":"Bash","display_name":"Bash","input":{"command":"rm -rf build","description":"Clean the build"},"description":"Clean the build","decision_reason":"This command requires approval","tool_use_id":"toolu_1"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	p := op.Permission
	if p == nil || p.Summary != "rm -rf build" || p.Reason != "Clean the build (This command requires approval)" {
		t.Fatalf("card %+v", p)
	}
}
