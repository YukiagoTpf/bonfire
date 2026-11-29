package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Launcher("claude"); !ok || len(cfg.Launchers) != 4 {
		t.Fatalf("default launchers %+v", cfg.Launchers)
	}
	if !cfg.Avatars.PickingEmoji() {
		t.Fatal("task emoji are picked by default")
	}
}

func TestLoadConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(`
[[launchers]]
name = "claude-max"
agent = "claude"
command = ["claude", "--dangerously-skip-permissions"]
env = { ANTHROPIC_BASE_URL = "https://gateway.example.com" }

[policy]
allowed_dirs = ["/home/me/code"]

[avatars]
pick_emoji = false
`), 0o600)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	l, ok := cfg.Launcher("claude-max")
	if !ok || l.Env["ANTHROPIC_BASE_URL"] == "" || len(cfg.Launchers) != 1 {
		t.Fatalf("launchers %+v", cfg.Launchers)
	}
	if cfg.Avatars.PickingEmoji() {
		t.Error("pick_emoji = false is not followed")
	}
	for dir, want := range map[string]bool{"/home/me/code": true, "/home/me/code/app": true, "/home/me/codex": false, "/etc": false} {
		if got := cfg.Policy.DirAllowed(dir); got != want {
			t.Errorf("DirAllowed(%s) = %v", dir, got)
		}
	}
}

func TestLoadConfigRejectsBadLaunchers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte("[[launchers]]\nname = \"x\"\nagent = \"claude\"\n"), 0o600)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("a launcher without a command must be rejected")
	}
}

func TestCredentialsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "credentials.json")
	in := &Credentials{HubURL: "wss://hub.example.com:8443", HubID: "h1", MachineID: "m1", Token: "secret"}
	if err := SaveCredentials(path, in); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode %v", st.Mode().Perm())
	}
	out, err := LoadCredentials(path)
	if err != nil || *out != *in {
		t.Fatalf("got %+v, %v", out, err)
	}
}
