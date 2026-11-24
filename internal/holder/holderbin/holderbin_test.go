package holderbin

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

func TestInstallAndCleanupVersionedHolder(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(t.TempDir(), "holder")
	if err := os.WriteFile(source, []byte("holder-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	path, err := Install(home, source, 1, runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "holder-v1" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
	old := filepath.Join(home, "bin", InstalledName(2, runtime.GOOS))
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Cleanup(home, 1, runtime.GOOS); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("obsolete holder remains: %v", err)
	}
}

func TestFindBesideUsesDistName(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "bonfire")
	holder := filepath.Join(dir, "holder-linux-amd64")
	if err := os.WriteFile(holder, []byte("holder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindBeside(executable, 1, "linux", "amd64"); got != holder {
		t.Fatalf("holder beside = %q, want %q", got, holder)
	}
}

func TestCleanupWaitsUntilNoHolderIsRunning(t *testing.T) {
	base := ""
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	home, err := os.MkdirTemp(base, "bh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(bin, InstalledName(2, runtime.GOOS))
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(home, "sessions", "live")
	if err := os.MkdirAll(session, 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(session, "holder.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	metadata := discovery.Metadata{
		HolderID: "live", PID: os.Getpid(), ProcessStartedAt: discovery.ProcessStartedAt(os.Getpid()), ProcessStartID: discovery.ProcessStartID(os.Getpid()),
		Socket: socket, Status: discovery.StatusRunning,
	}
	if err := discovery.Write(discovery.Path(session), metadata); err != nil {
		t.Fatal(err)
	}
	if err := Cleanup(home, 1, runtime.GOOS); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("old holder was removed while one was running: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Cleanup(home, 1, runtime.GOOS); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old holder remains after all holders stopped: %v", err)
	}
}
