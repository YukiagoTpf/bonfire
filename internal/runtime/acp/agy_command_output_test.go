package acp

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestAgyCommandExitCodeAndOutput(t *testing.T) {
	for _, raw := range []string{
		`{"exitCode":7,"combinedOutput":"check failed"}`,
		`{"exit_code":7,"combined_output":"check failed"}`,
	} {
		t.Run(raw, func(t *testing.T) {
			tr := basicTurnTransport(agyInitResp, agyNewResp, func(id string) []string {
				return []string{
					`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"command","kind":"execute","rawInput":{"CommandLine":"check"}}}}`,
					`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"command","status":"completed","rawOutput":` + raw + `}}}`,
					`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`,
				}
			})
			r, ctx := openAgyQuestionTest(t, tr)
			evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.ToolCompletedEvent)
				return ok
			})
			e := evs[len(evs)-1].(runtime.ToolCompletedEvent)
			if e.ToolUseID != "command" || e.ExitCode == nil || *e.ExitCode != 7 || !e.IsError || e.Output != "check failed" {
				t.Fatalf("completion = %+v", e)
			}
		})
	}
}
