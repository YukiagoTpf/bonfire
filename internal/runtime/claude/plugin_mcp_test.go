package claude

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"testing"

	agentrt "github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestPluginMCPUsesPrivateConfig(t *testing.T) {
	req := defaultReq()
	req.MCP = &agentrt.MCPConfig{Dir: t.TempDir(), Servers: []agentrt.MCPServer{
		{Name: "work-im", Command: "/home/me/bin/bonfire", Args: []string{"plugin", "mcp-stdio", "/home/me/launch.json"}},
	}}
	_, host, _ := openOn(t, manualScenario(nil).Transport, req)
	spawn, ok := host.LastSpawn()
	index := slices.Index(spawn.Spec.Argv, "--mcp-config")
	if !ok || index < 0 || index+1 >= len(spawn.Spec.Argv) {
		t.Fatal("Claude launch did not include the MCP config")
	}
	path := spawn.Spec.Argv[index+1]
	st, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("MCP config permissions: %v", err)
	}
	b, err := os.ReadFile(path)
	var config struct {
		Servers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
		} `json:"mcpServers"`
	}
	if err != nil || json.Unmarshal(b, &config) != nil || len(config.Servers) != 1 {
		t.Fatal("invalid Claude MCP config")
	}
	server := config.Servers["work-im"]
	if server.Command != req.MCP.Servers[0].Command || !slices.Equal(server.Args, req.MCP.Servers[0].Args) || len(server.Env) != 0 {
		t.Fatal("wrong Claude MCP server launch entry")
	}
}
