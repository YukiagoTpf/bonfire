package acp

import (
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Found running the real grok 1.0.77: _x.ai/mcp/init_progress and
// _x.ai/mcp/server_status came out as visible raw notices at the top of the
// conversation. Progress is noise; each server's status joins the session's
// MCP list.
func TestE2EGrokMCPStatus(t *testing.T) {
	_, tr, r := r9Open(t, "h-e2e-mcp")
	// The lines as grok 1.0.77 sent them (recording 26-wake-after-turn-live
	// has the same), with a placeholder server name.
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/mcp/init_progress","params":{"total":2,"connected":0,"sessionId":"grok-sess-1"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/mcp/server_status","params":{"sessionId":"grok-sess-1","name":"my-mcp","source":"local","status":"ready","reason":"initialized","tools":null}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/mcp/init_progress","params":{"total":2,"connected":1,"sessionId":"grok-sess-1"}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/mcp/server_status","params":{"sessionId":"grok-sess-1","name":"other-mcp","source":"local","status":"failed","reason":"spawn failed","tools":null}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	var last []runtime.McpServerStatus
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.RawEvent:
			t.Fatalf("raw event %s", e.RawType)
		case runtime.SessionMetaEvent:
			if e.McpServers != nil {
				last = e.McpServers
			}
		}
	}
	want := []runtime.McpServerStatus{{Name: "my-mcp", Status: "ready"}, {Name: "other-mcp", Status: "failed", Error: "spawn failed"}}
	if len(last) != len(want) || last[0] != want[0] || last[1] != want[1] {
		t.Fatalf("mcp servers = %+v, want %+v", last, want)
	}
}

// Review of the MCP status: a status naming another session was merged
// into this session's MCP list. It is dropped, like the other handlers
// drop frames of other sessions.
func TestE2EGrokMCPStatusOtherSession(t *testing.T) {
	_, tr, r := r9Open(t, "h-e2e-mcp-other")
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/mcp/server_status","params":{"sessionId":"grok-sess-1","name":"my-mcp","source":"local","status":"ready","reason":"initialized","tools":null}}`)
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/mcp/server_status","params":{"sessionId":"grok-sess-other","name":"their-mcp","source":"local","status":"ready","reason":"initialized","tools":null}}`)
	evs := collectForWindow(r.Events(), 300*time.Millisecond)
	var last []runtime.McpServerStatus
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.RawEvent:
			t.Fatalf("raw event %s", e.RawType)
		case runtime.SessionMetaEvent:
			if e.McpServers != nil {
				last = e.McpServers
			}
		}
	}
	want := []runtime.McpServerStatus{{Name: "my-mcp", Status: "ready"}}
	if len(last) != len(want) || last[0] != want[0] {
		t.Fatalf("mcp servers = %+v, want %+v", last, want)
	}
}
