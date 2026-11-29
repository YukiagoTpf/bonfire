package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestManifestPluginEnvironmentAndLegacy(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "echo-plugin", pluginstore.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	home, source := t.TempDir(), t.TempDir()
	pkg := filepath.Join(source, "echo")
	if err := os.Mkdir(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	// The checked-in example uses a built binary. Use the existing test
	// helper as an echo binary to avoid starting a daemon or using a hub.
	manifest := fmt.Sprintf("%s\nargs = [%q]\nenv = { BONFIRE_TEST_PLUGIN = \"1\" }\n", raw, "-test.run=^TestHelperPlugin$")
	if err := os.WriteFile(filepath.Join(pkg, pluginstore.ManifestFile), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := pluginstore.New(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddSource(pluginstore.Source{Name: "examples", Kind: "dir", Path: source}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(t.Context(), "echo", "examples", func(*pluginstore.Manifest, bool) error { return nil }); err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetConfig("echo", "binary", bin); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Plugins: []Plugin{{Name: "legacy", Command: []string{bin, "-test.run=^TestHelperPlugin$"},
		Env: map[string]string{"BONFIRE_TEST_PLUGIN": "1"}}}}
	w := NewRemotes(home, false, cfg, nil)
	if len(w.plugins) != 2 || w.plugins[0].installed || !w.plugins[1].installed {
		t.Fatal("legacy and installed environments were not both registered")
	}
	w.every = 20 * time.Millisecond
	up := &recUplink{}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w.attach(ctx, up, nil)
	defer w.detach(ctx)
	for _, id := range []string{"plugin:legacy", "plugin:echo"} {
		waitFor(t, "plugin reports", func() bool {
			return up.has(func(e *pb.Envelope) bool {
				env := e.GetEnvUpdate().GetEnv()
				return env.GetEnvId() == id && env.GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE
			})
		})
	}
}
