package acp

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// TestMain turns store fsync off for the package tests: every committed user
// turn writes the numbering record, and F_FULLFSYNC on macOS made the
// random-interleaving tests several times slower. TestStoreWritesAreSynced
// covers durability with the real sync.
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

// The numbering record (and the catalog) must reach stable storage: the temp
// file is synced before the rename, and the directory after it.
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
	recordSessionTurn(dir, "s-sync", 3, true, false)
	if rec, ok := loadSessionTurnRecord(dir, "s-sync"); !ok || rec.Seq != 3 {
		t.Fatalf("record = %+v (ok=%v), want seq 3", rec, ok)
	}

	seqDir := filepath.Join(dir, turnSeqDirName)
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
