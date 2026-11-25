package acp

import (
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

// Contract v4: Grok and Agy never release an idle process; the generic flavor may.
func TestIdleReleaseDeclaredOffForGrokAndAgy(t *testing.T) {
	for _, tc := range []struct {
		ad   *Adapter
		want bool
	}{{NewAgyAdapter(), false}, {NewGrokAdapter(), false}, {NewGenericAdapter("acp"), true}} {
		if got := tc.ad.Caps().IdleRelease; got != tc.want {
			t.Errorf("%s: Caps().IdleRelease = %v, want %v", tc.ad.Kind(), got, tc.want)
		}
	}
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-idle-off")
	defer tr.Detach()
	if ok, why := r.CanIdleRelease(); ok || !strings.Contains(why, "unsupported") {
		t.Errorf("idle Grok runner: CanIdleRelease() = (%v, %q), want false/unsupported", ok, why)
	}
	if ok, why := pendingWork(r); !ok {
		t.Errorf("idle Grok runner tracks work: %q", why)
	}
}
