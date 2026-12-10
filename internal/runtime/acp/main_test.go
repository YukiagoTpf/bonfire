package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// TestMain turns store fsync off for the package tests: F_FULLFSYNC on macOS made
// the many Open calls of the package tests slow. TestStoreWritesAreSynced covers
// durability with the real sync.
func TestMain(m *testing.M) {
	productionStoreSync = storeSync.Load()
	noSync := func(*os.File) error { return nil }
	storeSync.Store(&noSync)
	os.Exit(m.Run())
}

// stressRuns keeps the full simulation batteries available for longer runs.
func stressRuns(regular, extended int) int {
	if !testing.Short() && os.Getenv("BONFIRE_STRESS") == "1" {
		return extended
	}
	return regular
}

// productionStoreSync is storeSync as the package initializes it, before TestMain
// swaps in the no-op.
var productionStoreSync *func(*os.File) error

// Round-7 #15 (M13): the production default really syncs. A no-op cannot tell an
// open file from a closed one; File.Sync can.
func TestStoreSyncDefaultIsReal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "sync-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := (*productionStoreSync)(f); err != nil {
		t.Fatalf("default sync of an open file: %v", err)
	}
	_ = f.Close()
	if err := (*productionStoreSync)(f); err == nil {
		t.Fatal("default sync of a closed file returned nil: the production default does not sync")
	}
}

// Recorded fixtures must carry no host names, accounts or user paths (extra terms
// come from BONFIRE_SANITIZE_DENY).
func TestFixturesSanitized(t *testing.T) {
	runtimetest.CheckFixturesSanitized(t, "testdata")
}

// The catalog must reach stable storage: the temp file is synced before the
// rename, and the directory after it.
func TestStoreWritesAreSynced(t *testing.T) {
	var (
		mu     sync.Mutex
		synced []string
	)
	countingSync := func(f *os.File) error {
		mu.Lock()
		synced = append(synced, f.Name())
		mu.Unlock()
		return f.Sync()
	}
	prev := storeSync.Swap(&countingSync)
	t.Cleanup(func() { storeSync.Store(prev) })

	dir := t.TempDir()
	saveSessionCatalog(dir, "h-sync", sessionCatalog{Commands: []runtime.Command{{Name: "c"}}})
	if cat, ok := loadSessionCatalog(dir, "h-sync"); !ok || len(cat.Commands) != 1 {
		t.Fatalf("catalog = %+v (ok=%v), want one command", cat, ok)
	}

	seqDir := filepath.Join(dir, catalogDirName)
	var tmpSynced, dirSynced bool
	mu.Lock()
	for _, name := range synced {
		switch {
		case filepath.Dir(name) == seqDir && strings.HasPrefix(filepath.Base(name), ".acp-") && strings.HasSuffix(name, ".tmp"):
			tmpSynced = true
		case name == seqDir:
			dirSynced = true
		}
	}
	got := append([]string(nil), synced...)
	mu.Unlock()
	if !tmpSynced || !dirSynced {
		t.Fatalf("synced %v; want the temp file and %s", got, seqDir)
	}
}

// pendingWork is the tracked-work gate behind CanIdleRelease. Grok and Agy declare
// IdleRelease=false (contract v4), so tests that check what the runner tracks (turns,
// cards, schedules, background tasks) ask this instead.
func pendingWork(r runtime.Runner) (bool, string) {
	return r.(*acpRunner).pendingWork()
}

// Contract v4: no ACP flavor can tell whether the agent still has schedules or
// background work, so none releases an idle process: the declared caps and the
// effective caps of an idle runner say IdleRelease=false and CanIdleRelease refuses.
func TestIdleReleaseDeclaredOffForAllFlavors(t *testing.T) {
	for _, tc := range []struct {
		name string
		ad   *Adapter
		init string
		new  string
	}{
		{"agy", NewAgyAdapter(), agyInitResp, agyNewResp},
		{"grok", NewGrokAdapter(), grokInitResp, grokNewResp},
		{"generic", NewGenericAdapter("acp"), genInitResp, genNewResp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ad.Caps().IdleRelease {
				t.Errorf("Caps().IdleRelease = true, want false")
			}
			tr := handshakeEntries(tc.init, tc.new)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: "h-idle-off-" + tc.name}, nil
			}
			r, err := tc.ad.Open(context.Background(), host, runtime.OpenReq{
				SessionKey: "s-idle-off-" + tc.name,
				Cwd:        "/home/me/proj",
				Launcher:   runtime.LauncherConfig{Command: []string{"my-acp-agent", "--stdio"}},
			})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			t.Cleanup(func() { rev6StopRunner(tr, r) })
			if r.Caps().IdleRelease {
				t.Errorf("runner Caps().IdleRelease = true, want false")
			}
			if ok, why := r.CanIdleRelease(); ok || !strings.Contains(why, "unsupported") {
				t.Errorf("idle runner: CanIdleRelease() = (%v, %q), want false/unsupported", ok, why)
			}
			if ok, why := pendingWork(r); !ok {
				t.Errorf("idle runner tracks work: %q", why)
			}
		})
	}
}
