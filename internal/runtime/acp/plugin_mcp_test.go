package acp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestPluginMCPACPSetup(t *testing.T) {
	for _, tc := range []struct {
		kind   runtime.Kind
		method string
		reject bool
	}{
		{runtime.KindAgy, "session/new", false},
		{runtime.KindGrok, "session/load", false},
		{runtime.KindAgy, "session/new", true},
	} {
		t.Run(string(tc.kind)+tc.method, func(t *testing.T) {
			ad := NewAgyAdapter()
			if tc.kind == runtime.KindGrok {
				ad = NewGrokAdapter()
			}
			responses := []string{`{"id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`}
			if tc.reject {
				responses = append(responses, `{"id":2,"error":{"code":-32602,"message":"MCP unavailable"}}`,
					`{"id":3,"result":{"sessionId":"test"}}`)
			} else {
				responses = append(responses, `{"id":2,"result":{"sessionId":"test"}}`)
			}
			var more []runtimetest.RecordingEntry
			if tc.reject {
				more = append(more,
					runtimetest.RecordingEntry{T: 4, Dir: "out"},
					runtimetest.RecordingEntry{T: 5, Dir: "in", Line: responses[2]})
			}
			tr := handshakeEntries(responses[0], responses[1], more...)
			defer tr.Detach()
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: "holder"}, nil
			}
			tool := runtime.MCPServer{Name: "notes", Command: "/home/me/bin/bonfire", Args: []string{"plugin", "mcp-stdio", "/home/me/ref.json"}}
			req := runtime.OpenReq{SessionKey: "test", Cwd: "/home/me/project",
				Launcher: runtime.LauncherConfig{Agent: tc.kind, Command: []string{string(tc.kind)}},
				MCP:      &runtime.MCPConfig{Servers: []runtime.MCPServer{tool}}}
			if tc.method == "session/load" {
				req.ResumeNativeID = "test"
			}
			if _, err := ad.Open(t.Context(), host, req); err != nil {
				t.Fatal(err)
			}
			var got [][]runtime.MCPServer
			for _, line := range tr.WriteLines() {
				if !strings.Contains(line, tc.method) {
					continue
				}
				var packet struct {
					Params struct {
						Servers []runtime.MCPServer `json:"mcpServers"`
					}
				}
				if err := json.Unmarshal([]byte(line), &packet); err != nil ||
					(len(packet.Params.Servers) != 0 && !strings.Contains(line, `"env":[]`)) {
					t.Fatal("invalid ACP stdio MCP params")
				}
				got = append(got, packet.Params.Servers)
			}
			if len(got) == 0 || len(got[0]) != 1 || got[0][0].Name != tool.Name || got[0][0].Command != tool.Command ||
				!slices.Equal(got[0][0].Args, tool.Args) {
				t.Fatal("ACP setup did not include the expected MCP server")
			}
			if tc.reject && (len(got) != 2 || len(got[1]) != 0) {
				t.Fatal("ACP did not retry a rejected setup without the optional server")
			}
		})
	}
}
