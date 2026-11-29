package codex

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestPluginMCPUsesOptionalCodexOverride(t *testing.T) {
	tr := autoCodex(&uniqTurnIDs{})
	defer tr.Detach()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-test"}, nil
	}
	command := "/home/me/bin/bonfire"
	args := []string{"plugin", "mcp-stdio", `C:\test app\mcp.json`}
	_, err := New().Open(t.Context(), host, runtime.OpenReq{SessionKey: "test", Cwd: "/home/me/project",
		MCP: &runtime.MCPConfig{Servers: []runtime.MCPServer{{Name: "notes", Command: command, Args: args}}}})
	if err != nil {
		t.Fatal(err)
	}
	spawn, _ := host.LastSpawn()
	var raw string
	for _, arg := range spawn.Spec.Argv {
		if strings.HasPrefix(arg, "mcp_servers.notes=") {
			raw = arg
		}
	}
	var cfg struct {
		Servers map[string]struct {
			Command  string
			Args     []string
			Required *bool
			Env      map[string]string
		} `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	server := cfg.Servers["notes"]
	if server.Command != command || !slices.Equal(server.Args, args) || server.Required == nil || *server.Required || len(server.Env) != 0 {
		t.Fatal("Codex did not receive an optional MCP server with the expected args")
	}
}
