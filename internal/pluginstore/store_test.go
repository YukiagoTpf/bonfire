package pluginstore

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testManifest = `id = "notes"
version = "1.0.0"
protocol = 1
host = "machine"
provides = ["agent_tools"]
permissions = ["fleet.read"]

[config.work_dir]
type = "path"

[secrets.API_KEY]
description = "test credential"

[[agent_tools.mcp]]
name = "notes"
roles = ["fire_keeper"]
command = "node"
args = ["${config.work_dir}/program.js"]
cwd = "${config.work_dir}"
env = { TEST_API_KEY = "${secret.API_KEY}" }
`

func TestManifestStrictnessAndPaths(t *testing.T) {
	m, err := ParseManifest([]byte(testManifest))
	if err != nil || len(m.AgentTools.MCP) != 1 || m.AgentTools.MCP[0].Command != "node" {
		t.Fatalf("manifest failed to decode: %v, %v", m, err)
	}
	for _, tt := range []struct{ old, bad string }{
		{"command = \"node\"", "command = \"node\"\nextra = true"},
		{"command = \"node\"", "command = \"../node\""},
		{"command = \"node\"", "command = \"/bin/sh\""},
		{"command = \"node\"", `command = 'C:\bin\program'`},
		{"${config.work_dir}/program.js", "--output=../../escaped"},
		{"${config.work_dir}/program.js", "${config.missing}/program.js"},
		{"${config.work_dir}/program.js", "${secret.API_KEY}"},
		{"${secret.API_KEY}", "${secret.MISSING}"},
		{"fire_keeper", "anyone"},
		{"fleet.read", "unknown.grant"},
	} {
		if _, err := ParseManifest([]byte(strings.Replace(testManifest, tt.old, tt.bad, 1))); err == nil {
			t.Errorf("accepted invalid manifest change %q", tt.bad)
		}
	}
}

func putManifest(t *testing.T, source, manifest string) {
	t.Helper()
	dir := filepath.Join(source, "notes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
}

func storeFor(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func approve(*Manifest, bool) error { return nil }

func TestDirectorySourcesAndInstallReview(t *testing.T) {
	ctx := t.Context()
	s := storeFor(t)
	a, b := t.TempDir(), t.TempDir()
	putManifest(t, a, testManifest)
	putManifest(t, b, strings.Replace(testManifest, "1.0.0", "2.0.0", 1))
	if err := os.WriteFile(filepath.Join(b, IndexFile), []byte("[[plugins]]\npath='notes'\ndescription='Notes test'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(s.Home, "config.toml")
	if err := os.WriteFile(cfg, []byte("# Keep legacy config\n[[plugins]]\nname='legacy'\ncommand=['legacy']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, src := range []Source{{Name: "one", Kind: "dir", Path: a}, {Name: "two", Kind: "dir", Path: b}} {
		if err := s.AddSource(src); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := s.Sources()
	if err != nil || len(sources) != 2 {
		t.Fatalf("sources = %v, %v", sources, err)
	}
	list, err := s.Available(ctx, sources, "")
	if err != nil || len(list) != 2 || list[0].Manifest.ID != list[1].Manifest.ID || list[1].Description != "Notes test" {
		t.Fatalf("available = %v, %v", list, err)
	}
	if _, err := s.Install(ctx, "notes", "", nil); err == nil {
		t.Fatal("install accepted without a source")
	}
	if _, err := s.Install(ctx, "notes", "one", nil); err == nil {
		t.Fatal("install accepted without confirmation")
	}
	review := func(_ *Manifest, required bool) error {
		if !required {
			t.Fatal("explicit confirmation was not requested")
		}
		return nil
	}
	p, err := s.Install(ctx, "notes", "one", review)
	if err != nil || p.Source != "one" || p.Manifest.Version != "1.0.0" || len(p.ManifestHash) != 64 {
		t.Fatalf("installation = %v, %v", p, err)
	}
	if st, err := os.Stat(filepath.Join(s.Home, "plugins", "notes")); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o700 {
		t.Fatalf("installed plugin directory mode: %v", err)
	}
	putManifest(t, a, strings.Replace(testManifest, "1.0.0", "1.1.0", 1))
	p, err = s.Upgrade(ctx, "notes", nil)
	if err != nil || p.Source != "one" || p.Manifest.Version != "1.1.0" {
		t.Fatalf("upgrade = %v, %v", p, err)
	}
	grown := strings.Replace(strings.Replace(testManifest, "1.0.0", "1.2.0", 1), `"fleet.read"`, `"fleet.read", "ledger.write"`, 1)
	putManifest(t, a, grown)
	if _, err := s.Upgrade(ctx, "notes", nil); err == nil {
		t.Fatal("upgrade accepted expanded permissions")
	}
	p, err = s.Get("notes")
	if err != nil || p.Manifest.Version != "1.1.0" {
		t.Fatalf("rejected upgrade changed active plugin: %v, %v", p, err)
	}
	if _, err := s.Upgrade(ctx, "notes", review); err != nil {
		t.Fatal(err)
	}
	putManifest(t, a, strings.Replace(grown, `"fire_keeper"`, `"fire_keeper", "solo"`, 1))
	if _, err := s.Upgrade(ctx, "notes", nil); err == nil {
		t.Fatal("upgrade accepted an expanded role list")
	}
	if err := s.Remove("notes", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(ctx, "notes", "two", review); err == nil {
		t.Fatal("a different source gained access to retained plugin data")
	}
	if _, err := s.Install(ctx, "notes", "one", review); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSource("one"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSource(Source{Name: "one", Kind: "dir", Path: b}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upgrade(ctx, "notes", review); err == nil {
		t.Fatal("upgrade accepted a different directory with the same source name")
	}
	data, err := os.ReadFile(cfg)
	if err != nil || !bytes.Contains(data, []byte("legacy")) {
		t.Fatal("source edits lost the legacy configuration")
	}
}

func TestGitSourcesHonorPinnedCommits(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		config := []string{"-c", "user.name=Bonfire test", "-c", "user.email=test@example.com"}
		out, err := gitCommand(ctx, repo, append(config, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %s", args[0], out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	putManifest(t, repo, testManifest)
	run("add", "notes")
	run("commit", "-m", "Test plugin")
	pin := run("rev-parse", "HEAD")
	s := storeFor(t)
	for _, src := range []Source{
		{Name: "pinned", Kind: "git", URL: repo, Trust: "pinned", Commits: []string{pin}},
		{Name: "wrong", Kind: "git", URL: repo, Trust: "pinned", Commits: []string{strings.Repeat("0", len(pin))}},
	} {
		if err := s.AddSource(src); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Install(ctx, "notes", "wrong", approve); err == nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("wrong commit did not fail closed: %v", err)
	}
	p, err := s.Install(ctx, "notes", "pinned", approve)
	if err != nil || p.Commit != pin {
		t.Fatalf("pinned install = %v, %v", p, err)
	}
	putManifest(t, repo, strings.Replace(testManifest, "1.0.0", "1.1.0", 1))
	run("add", "notes")
	run("commit", "-m", "Update test plugin")
	if _, err := s.Upgrade(ctx, "notes", approve); err == nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("unpinned update = %v", err)
	}
}

const testSecret = "dpapi:only-in-child-env"

func TestPluginMCPHelperProcess(t *testing.T) {
	if os.Getenv("BONFIRE_PLUGIN_HELPER") != "1" {
		return
	}
	if os.Getenv("TEST_API_KEY") != testSecret {
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, testSecret)
	fmt.Fprint(os.Stdout, "ready")
	os.Exit(0)
}

func TestPluginMCPByRoleAndSecretIsolation(t *testing.T) {
	ctx := t.Context()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	m := strings.Replace(testManifest, `command = "node"`, `command = "${config.binary}"`, 1)
	m = strings.Replace(m, `args = ["${config.work_dir}/program.js"]`, `args = ["-test.run=^TestPluginMCPHelperProcess$"]`, 1)
	m = strings.Replace(m, "env = { ", `env = { BONFIRE_PLUGIN_HELPER = "1", `, 1)
	m += "\n[config.binary]\ntype = 'path'\n"
	putManifest(t, source, m)
	s := storeFor(t)
	if err := s.AddSource(Source{Name: "local", Kind: "dir", Path: source}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(ctx, "notes", "local", approve); err != nil {
		t.Fatal(err)
	}
	for name, val := range map[string]string{"binary": bin, "work_dir": source} {
		if err := s.SetConfig("notes", name, val); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	dir := filepath.Join(s.Home, "runtime", "sessions", "test.tools")
	if cfg := s.PrepareMCP(ctx, "fire_keeper", dir, logger); cfg != nil || !strings.Contains(log.String(), "missing secret API_KEY") {
		t.Fatal("missing secret should skip the server and log its name")
	}
	if err := s.SetSecret("notes", "API_KEY", strings.NewReader(testSecret+"\n")); err != nil {
		t.Fatal(err)
	}
	if cfg := s.PrepareMCP(ctx, "solo", dir, logger); cfg != nil {
		t.Fatal("solo received a Fire Keeper tool")
	}
	cfg := s.PrepareMCP(ctx, "fire_keeper", dir, logger)
	if cfg == nil || len(cfg.Servers) != 1 || cfg.Servers[0].Name != "notes" {
		t.Fatalf("unexpected MCP launch configuration: %v", cfg)
	}
	server := cfg.Servers[0]
	if len(server.Args) != 4 || server.Args[2] != s.Home {
		t.Fatal("MCP launcher relies on an inherited BONFIRE_HOME")
	}
	ref, err := os.ReadFile(server.Args[3])
	if err != nil || bytes.Contains(ref, []byte(testSecret)) || strings.Contains(strings.Join(server.Args, " "), testSecret) ||
		strings.Contains(log.String(), testSecret) {
		t.Fatal("MCP metadata or logs contain a secret")
	}
	var out bytes.Buffer
	if err := s.RunMCP(ctx, server.Args[3], strings.NewReader(""), &out); err != nil || out.String() != "ready" {
		t.Fatalf("child process did not get its environment: %v", err)
	}
	p, _ := s.Get("notes")
	file := p.secretPath("API_KEY")
	if st, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("secret file has wrong mode: %v", err)
	}
	if err := s.Remove("notes", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("removing the plugin lost its data")
	}
	if err := s.Remove("notes", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("purge left secret data behind")
	}
}

func TestPurgePreservesLegacyPluginData(t *testing.T) {
	s := storeFor(t)
	dir := filepath.Join(s.Home, "plugins", "legacy", "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("legacy", true); err == nil {
		t.Fatal("purge accepted an unregistered plugin directory")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("purge removed a legacy plugin directory")
	}
}

func TestPluginSourceInlineConfigAndLegacyCollision(t *testing.T) {
	s := storeFor(t)
	source := t.TempDir()
	putManifest(t, source, testManifest)
	cfg := filepath.Join(s.Home, "config.toml")
	if err := os.WriteFile(cfg, []byte("plugin_sources = []\n[[plugins]]\nname='notes'\ncommand=['legacy']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSource(Source{Name: "local", Kind: "dir", Path: source}); err != nil {
		t.Fatal(err)
	}
	if sources, err := s.Sources(); err != nil || len(sources) != 1 {
		t.Fatalf("inline sources became invalid: %v", err)
	}
	if _, err := s.Install(t.Context(), "notes", "local", approve); err == nil || !strings.Contains(err.Error(), "legacy") {
		t.Fatal("installed a package with the same id as a legacy environment")
	}
}
