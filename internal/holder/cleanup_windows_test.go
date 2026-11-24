//go:build windows

package holder

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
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
