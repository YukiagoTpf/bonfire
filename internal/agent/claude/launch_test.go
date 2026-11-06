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
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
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

func TestFitWindow(t *testing.T) {
	noGateway(t)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "claude-opus-4-7", "max_input_tokens": 1000000},
			{"id": "claude-haiku-4-5-20251001", "max_input_tokens": 200000},
		}})
	}))
	defer gw.Close()
	cfg := t.TempDir()
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+gw.URL+`","ANTHROPIC_AUTH_TOKEN":"k"}}`), 0o600)
	a := &Adapter{ConfigDir: cfg}
	deadline := time.Now().Add(5 * time.Second)
	for gatewayWindow(cfg, "claude-opus-4-7") == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the gateway's windows never came")
		}
		time.Sleep(20 * time.Millisecond)
	}
	m := &pb.SessionMeta{Model: "claude-opus-4-7", ContextWindow: contextWindow}
	a.fitWindow(m)
	if m.ContextWindow != 1_000_000 {
		t.Fatalf("opus 4.7: %d", m.ContextWindow)
	}
	// As /model names it (F24).
	m = &pb.SessionMeta{Model: "Opus 4.7", ContextWindow: contextWindow}
	if a.fitWindow(m); m.ContextWindow != 1_000_000 {
		t.Fatalf("Opus 4.7 by its shown name: %d", m.ContextWindow)
	}
	m = &pb.SessionMeta{Model: "Haiku 4.5", ContextWindow: contextWindowLong}
	if a.fitWindow(m); m.ContextWindow != 200_000 {
		t.Fatalf("Haiku 4.5 by its shown name: %d", m.ContextWindow)
	}
	m = &pb.SessionMeta{Model: "claude-opus-5-5[1m]", ContextWindow: contextWindowLong}
	if a.fitWindow(m); m.ContextWindow != contextWindowLong {
		t.Fatalf("[1m] stays: %d", m.ContextWindow)
	}
	m = &pb.SessionMeta{ContextTokens: 5}
	if a.fitWindow(m); m.ContextWindow != 0 {
		t.Fatal("no model, no window")
	}
}

// Started in bypassPermissions, Claude does not stop at its dialog about
// the mode: this process's settings say it was accepted.
func TestLaunchBypassSkipsTheDialog(t *testing.T) {
	noGateway(t)
	a := &Adapter{ConfigDir: t.TempDir()}
	state := t.TempDir()
	spec, err := a.Launch(agent.LaunchRequest{StateDir: state, SessionID: "s1", PermissionMode: "bypassPermissions"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, bypassSettingsFile)
	argv := strings.Join(spec.Argv, " ")
	if !strings.Contains(argv, "--permission-mode bypassPermissions") || !strings.HasSuffix(argv, "--settings "+path) {
		t.Fatalf("argv %q", argv)
	}
	var got map[string]any
	if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &got) != nil || got["skipDangerousModePermissionPrompt"] != true || got["hooks"] == nil {
		t.Fatalf("bypass settings %v %v", got, err)
	}
	if !hasOurSettings(spec.Argv) {
		t.Fatal("hooks attached not seen")
	}

	// Any other mode: the shared hook settings, without the key.
	spec, _ = a.Launch(agent.LaunchRequest{StateDir: state, SessionID: "s2", PermissionMode: "acceptEdits"})
	if !strings.HasSuffix(strings.Join(spec.Argv, " "), "--settings "+filepath.Join(state, settingsFile)) {
		t.Fatalf("argv %q", spec.Argv)
	}
	if b, _ := os.ReadFile(filepath.Join(state, settingsFile)); strings.Contains(string(b), "skipDangerous") {
		t.Fatalf("shared settings %s", b)
	}
}

// A launcher that starts Claude in a mode of its own (auto) is overridden
// by the mode asked for: one --permission-mode on the command line.
func TestLaunchModeOverridesTheLaunchers(t *testing.T) {
	noGateway(t)
	a := &Adapter{ConfigDir: t.TempDir()}
	spec, err := a.Launch(agent.LaunchRequest{StateDir: t.TempDir(), SessionID: "s1", PermissionMode: "bypassPermissions",
		Launcher: agent.Launcher{Command: []string{"claude", "--permission-mode", "auto", "--permission-mode=plan", "--verbose"}}})
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.Join(spec.Argv, " ")
	if strings.Count(argv, "--permission-mode") != 1 || !strings.Contains(argv, "--permission-mode bypassPermissions") || !strings.HasPrefix(argv, "claude --verbose ") {
		t.Fatalf("argv %q", argv)
	}
	// No mode asked for: the launcher's stays.
	spec, _ = a.Launch(agent.LaunchRequest{StateDir: t.TempDir(), SessionID: "s2", Launcher: agent.Launcher{Command: []string{"claude", "--permission-mode", "auto"}}})
	if !strings.Contains(strings.Join(spec.Argv, " "), "--permission-mode auto") {
		t.Fatalf("argv %q", spec.Argv)
	}
}
