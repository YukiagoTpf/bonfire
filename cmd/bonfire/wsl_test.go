package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

// Inside WSL the environment's start removes the holder builds of older
// protocol majors the Windows daemon copied in before.
func TestEnvRemovesOldHolders(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(bin, holderbin.InstalledName(holderprotocol.Version, runtime.GOOS))
	old := filepath.Join(bin, holderbin.InstalledName(holderprotocol.Version-1, runtime.GOOS))
	for _, path := range []string{current, old} {
		if err := os.WriteFile(path, []byte("holder"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	removeOldHolders(home, slog.New(slog.DiscardHandler))
	if _, err := os.Stat(current); err != nil {
		t.Fatalf("the current holder went: %v", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old holder stays: %v", err)
	}
}
