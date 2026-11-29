package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/plugincli"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
)

func TestPluginCLIConfirmationAndHealth(t *testing.T) {
	home := t.TempDir()
	s, err := pluginstore.New(home)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	pkg := filepath.Join(repo, "test-plugin")
	if err := os.Mkdir(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `id = "test-plugin"
version = "1.0.0"
protocol = 1
host = "machine"
provides = ["agent_tools"]
permissions = ["fleet.read"]
[config.setting]
type = "string"
[secrets.TOKEN]
description = "test token"
[[agent_tools.mcp]]
name = "test-server"
roles = ["leader"]
command = "example-server"
env = { API_TOKEN = "${secret.TOKEN}" }
`
	if err := os.WriteFile(filepath.Join(pkg, pluginstore.ManifestFile), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(in string, terminal bool, args ...string) (string, error) {
		var out bytes.Buffer
		err := plugincli.Run(t.Context(), s, "bonfire", args, strings.NewReader(in), &out, &out, terminal)
		return out.String(), err
	}
	if _, err := run("", false, "source", "add", "local", "--kind", "dir", "--path", repo); err != nil {
		t.Fatal(err)
	}
	if out, err := run("", false, "install", "test-plugin", "--from", "local"); err == nil || !strings.Contains(out, "leader") {
		t.Fatal("noninteractive install did not display roles and require approval")
	}
	if _, err := run("y\n", true, "install", "test-plugin", "--from", "local"); err != nil {
		t.Fatal(err)
	}
	report := &daemon.CheckReport{}
	checkInstalledPlugins(t.Context(), home, report)
	if !report.Failed() || !strings.Contains(report.Items[0].Detail, "missing or unreadable secret TOKEN") {
		t.Fatal("doctor missed unconfigured plugin")
	}
	if _, err := run("", false, "config", "set", "test-plugin", "setting", "example value"); err != nil {
		t.Fatal(err)
	}
	const token = "test-token-value"
	if _, err := run(token+"\n", false, "secret", "set", "test-plugin", "TOKEN"); err != nil {
		t.Fatal(err)
	}
	if out, err := run("", false, "show", "test-plugin"); err != nil || strings.Contains(out, token) ||
		!strings.Contains(out, "secret TOKEN: set") || !strings.Contains(out, "example value") {
		t.Fatal("show did not preserve configuration and redact the secret")
	}
	if _, err := run("", false, "source", "remove", "local"); err != nil {
		t.Fatal(err)
	}
	report = &daemon.CheckReport{}
	checkInstalledPlugins(t.Context(), home, report)
	if !report.Failed() || !strings.Contains(report.Items[0].Detail, "source is unreachable") {
		t.Fatal("doctor missed the removed source")
	}
}
