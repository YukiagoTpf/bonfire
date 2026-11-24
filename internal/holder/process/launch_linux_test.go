//go:build linux

package process

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

func TestLaunchPlatformDoesNotFallbackAfterContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := launchPlatform(ctx, Config{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("launch error = %v, want context canceled", err)
	}
}

func TestCleanupScopeArtifactsRemovesOnlyCurrentAttempt(t *testing.T) {
	sessionDir := t.TempDir()
	metadataPath := discovery.Path(sessionDir)
	socketPath := filepath.Join(sessionDir, "holder.sock")
	recordsPath := filepath.Join(sessionDir, "records.log")
	for _, path := range []string{socketPath, recordsPath} {
		if err := os.WriteFile(path, []byte("attempt"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config := Config{HolderID: "abc", MetadataPath: metadataPath}
	if err := discovery.Write(metadataPath, discovery.Metadata{
		HolderID: config.HolderID, Socket: socketPath, Status: discovery.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	cleanupScopeArtifacts(config, false)
	for _, path := range []string{metadataPath, socketPath, recordsPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("failed scope left %s: %v", path, err)
		}
	}
}

func TestCleanupScopeArtifactsKeepsPreexistingSpool(t *testing.T) {
	sessionDir := t.TempDir()
	recordsPath := filepath.Join(sessionDir, "records.log")
	if err := os.WriteFile(recordsPath, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupScopeArtifacts(Config{HolderID: "abc", MetadataPath: discovery.Path(sessionDir)}, true)
	if data, err := os.ReadFile(recordsPath); err != nil || string(data) != "previous" {
		t.Fatalf("preexisting spool: %q, %v", data, err)
	}
}
