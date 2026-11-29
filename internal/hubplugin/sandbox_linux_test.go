package hubplugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == BootstrapCommand {
		if err := SandboxExec(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestHubPluginSandboxDeniesDatabase(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the plugin host runs as an unprivileged service user")
	}
	home := t.TempDir()
	installed, work := filepath.Join(home, "revision"), filepath.Join(home, "work")
	for _, dir := range []string{installed, work} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	db := filepath.Join(home, "hub.db")
	if err := os.WriteFile(db, []byte("fixture database\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(installed, "check.sh")
	if err := os.WriteFile(script, []byte(`set -eu
if cat "$1" >/dev/null 2>&1; then exit 21; fi
if ( : > "$1" ) 2>/dev/null; then exit 22; fi
test "$FIXTURE_VALUE" = "sandbox fixture"
echo done > "$BONFIRE_PLUGIN_DIR/test-result"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	baseline := exec.CommandContext(t.Context(), "/bin/sh", script, db)
	sysproc.HideWindow(baseline)
	var exit *exec.ExitError
	if err := baseline.Run(); !errors.As(err, &exit) || exit.ExitCode() != 21 {
		t.Fatalf("unsandboxed same-user baseline did not read the fixture: %v", err)
	}
	paths, err := prepareSandbox(home, installed, work, "/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env, err := os.CreateTemp(t.TempDir(), "environment")
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	if err := json.NewEncoder(env).Encode([]string{"PATH=/usr/bin:/bin", "FIXTURE_VALUE=sandbox fixture",
		"BONFIRE_PLUGIN_DIR=" + work}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, BootstrapCommand, paths[0], paths[1], paths[2], script, db)
	sysproc.HideWindow(cmd)
	cmd.ExtraFiles = []*os.File{env}
	cmd.Dir = paths[0]
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sandbox process: %v: %s", err, output)
	}
	if got, err := os.ReadFile(db); err != nil || string(got) != "fixture database\n" {
		t.Fatal("database changed")
	}
	if got, err := os.ReadFile(filepath.Join(work, "test-result")); err != nil || string(got) != "done\n" {
		t.Fatal("plugin could not write in its own directory")
	}
}
