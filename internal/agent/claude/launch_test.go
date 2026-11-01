package claude

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// noGateway keeps the gateway of the machine running the tests out.
func noGateway(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", gatewayDiscovery} {
		t.Setenv(k, "")
	}
}

func TestLaunchOptions(t *testing.T) {
	noGateway(t)
	cfg := t.TempDir()
	a := &Adapter{ConfigDir: cfg}
	spec, err := a.Launch(agent.LaunchRequest{StateDir: t.TempDir(), SessionID: "s1", Model: "opus", Effort: "xhigh", PermissionMode: "default"})
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.Join(spec.Argv, " ")
	for _, want := range []string{"--model opus", "--effort xhigh", "--permission-mode manual"} {
		if !strings.Contains(argv, want) {
			t.Fatalf("argv %q lacks %q", argv, want)
		}
	}
	if spec.Env[gatewayDiscovery] != "" {
		t.Fatal("no gateway, no discovery")
	}

	// With a gateway in the user's settings, this process lists its models.
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://gw.example.com","ANTHROPIC_AUTH_TOKEN":"k"}}`), 0o600)
	spec, _ = a.Launch(agent.LaunchRequest{StateDir: t.TempDir(), Launcher: agent.Launcher{Env: map[string]string{"A": "1"}}})
	if spec.Env[gatewayDiscovery] != "1" || spec.Env["A"] != "1" {
		t.Fatalf("env %v", spec.Env)
	}
}

func TestNewSessionModels(t *testing.T) {
	noGateway(t)
	cfg := t.TempDir()
	a := &Adapter{ConfigDir: cfg}
	ms, err := a.NewSessionModels(context.Background())
	if err != nil || len(ms) != 3 || ms[0].Label != "opus" {
		t.Fatalf("without a gateway, the aliases: %v %v", ms, err)
	}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer k" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "claude-opus-4-5-20251101", "display_name": "claude-opus-4-5-20251101", "max_input_tokens": 200000},
			{"id": "claude-opus-5", "display_name": "Opus 5", "max_input_tokens": 1000000},
			{"id": "glm-5", "display_name": "GLM 5"},
		}})
	}))
	defer gw.Close()
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+gw.URL+`","ANTHROPIC_AUTH_TOKEN":"k"}}`), 0o600)
	ms, err = a.NewSessionModels(context.Background())
	labels := []string{}
	for _, m := range ms {
		labels = append(labels, m.Label+" "+m.Description)
	}
	if err != nil || !slices.Equal(labels, []string{"glm-5 GLM 5", "claude-opus-5 Opus 5 · 上下文 1M", "claude-opus-4-5-20251101 上下文 200K"}) {
		t.Fatalf("the gateway's models: %q %v", labels, err)
	}
}
