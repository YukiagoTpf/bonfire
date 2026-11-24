//go:build windows

package holder

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/spool"
)

func TestClaimMetadataRetriesWindowsSharingViolation(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "holder.json")
	to := filepath.Join(dir, "holder.done")
	if err := os.WriteFile(from, []byte("metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(from)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		windows.CloseHandle(handle)
	}()
	started := time.Now()
	if err := claimMetadata(from, to); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) < 75*time.Millisecond {
		t.Fatal("metadata rename did not wait for the sharing conflict")
	}
}

// A reader keeps holder.json open past the claim's retries: the spool is
// gone, and the acknowledged status is written once the reader lets go,
// with the same retries, instead of holder.json staying "running".
func TestAcknowledgedMetadataWaitsOutAReader(t *testing.T) {
	sessionDir := t.TempDir()
	metadataPath := discovery.Path(sessionDir)
	if err := discovery.Write(metadataPath, discovery.Metadata{
		HolderID: "holder", Socket: filepath.Join(sessionDir, "holder.sock"), Status: discovery.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	store, err := spool.OpenNew(filepath.Join(sessionDir, recordsName), spool.DefaultCompactThreshold)
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(1500 * time.Millisecond) // past the claim's second of retries
		windows.CloseHandle(handle)
	}()
	server := &server{
		config:       Config{HolderID: "holder", SessionDir: sessionDir},
		metadataPath: metadataPath,
		socketPath:   filepath.Join(sessionDir, "holder.sock"),
		store:        store,
		logger:       slog.New(slog.DiscardHandler),
	}
	server.cleanupAcknowledgedFiles()
	metadata, err := discovery.Load(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Status != discovery.StatusAcknowledged {
		t.Fatalf("metadata %+v", metadata)
	}
}
