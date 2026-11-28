package daemon

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
)

// Found running the real agents: no adapter was registered, so a daemon
// with [runtime] enabled listed the launchers but could start none of them.
func TestDefaultRuntimeAdaptersCoverDefaultLaunchers(t *testing.T) {
	kinds := map[string]bool{}
	for _, ad := range DefaultRuntimeAdapters() {
		if kinds[string(ad.Kind())] {
			t.Errorf("two adapters for %s", ad.Kind())
		}
		kinds[string(ad.Kind())] = true
		if ad.MinVersion() == "" {
			t.Errorf("%s: no minimum version", ad.Kind())
		}
	}
	for _, l := range runtimeenv.DefaultLaunchers() {
		if !kinds[string(l.Agent)] {
			t.Errorf("launcher %s: no adapter for %s", l.Name, l.Agent)
		}
	}
}
