package discovery

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestScanIncludesRunningAndCompletedUnacked(t *testing.T) {
	root := shortTestRoot(t)
	running := liveMetadata(t, filepath.Join(root, "running"), "b")
	for _, item := range []struct {
		name   string
		id     string
		status Status
		pid    int
	}{
		{name: "running", id: "b", status: StatusRunning, pid: os.Getpid()},
		{name: "completed", id: "a", status: StatusCompletedUnacked},
	} {
		dir := filepath.Join(root, item.name)
		metadata := Metadata{HolderID: item.id, PID: item.pid, Socket: filepath.Join(dir, "holder.sock"), Status: item.status}
		if item.status == StatusRunning {
			metadata = running
		}
		if err := Write(Path(dir), metadata); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}

	entries, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Metadata.HolderID != "a" || entries[1].Metadata.HolderID != "b" {
		t.Fatalf("entries: %+v", entries)
	}
}

func TestScanReportsBadEntryWithoutHidingGoodOnes(t *testing.T) {
	root := shortTestRoot(t)
	good := filepath.Join(root, "good")
	if err := Write(Path(good), liveMetadata(t, good, "good")); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(root, "bad")
	if err := os.Mkdir(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(bad), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	entries, issues, err := ScanWithIssues(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Metadata.HolderID != "good" {
		t.Fatalf("entries: %+v", entries)
	}
	if len(issues) != 1 || issues[0].SessionDir != bad {
		t.Fatalf("issues: %+v", issues)
	}
	if entries, err := Scan(root); err != nil || len(entries) != 1 {
		t.Fatalf("compatibility scan: %+v, %v", entries, err)
	}
}

func TestScanReportsDeadRunningHolderWithoutWritingBack(t *testing.T) {
	root := shortTestRoot(t)
	sessionDir := filepath.Join(root, "dead")
	if err := Write(Path(sessionDir), Metadata{
		HolderID: "dead", PID: 1 << 30, AgentPID: 1 << 30,
		Socket: filepath.Join(sessionDir, "holder.sock"), Status: StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	entries, issues, err := ScanWithIssues(root)
	if err != nil || len(issues) != 0 || len(entries) != 1 {
		t.Fatalf("scan: entries=%+v issues=%+v err=%v", entries, issues, err)
	}
	metadata := entries[0].Metadata
	if metadata.Status != StatusTerminated || metadata.PID != 0 || metadata.AgentPID != 0 || metadata.EndedAt.IsZero() {
		t.Fatalf("dead metadata: %+v", metadata)
	}
	persisted, err := Load(Path(sessionDir))
	if err != nil || persisted.Status != StatusRunning || persisted.PID == 0 {
		t.Fatalf("persisted metadata: %+v, %v", persisted, err)
	}
}

func shortTestRoot(t *testing.T) string {
	t.Helper()
	base := ""
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	root, err := os.MkdirTemp(base, "bd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

func TestScanRejectsReusedPIDAndRefusedSocket(t *testing.T) {
	root := shortTestRoot(t)
	reusedDir := filepath.Join(root, "reused")
	reused := liveMetadata(t, reusedDir, "reused")
	reused.ProcessStartedAt = reused.ProcessStartedAt.Add(-time.Hour)
	if reused.ProcessStartID != "" {
		reused.ProcessStartID += "0" // another process on the same pid
	}
	if err := Write(Path(reusedDir), reused); err != nil {
		t.Fatal(err)
	}
	refusedDir := filepath.Join(root, "refused")
	if err := Write(Path(refusedDir), Metadata{
		HolderID: "refused", PID: os.Getpid(), ProcessStartedAt: ProcessStartedAt(os.Getpid()),
		Socket: filepath.Join(refusedDir, "missing.sock"), Status: StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	entries, err := Scan(root)
	if err != nil || len(entries) != 2 {
		t.Fatalf("scan: %+v, %v", entries, err)
	}
	for _, entry := range entries {
		if entry.Metadata.Status != StatusTerminated {
			t.Errorf("%s status = %s", entry.Metadata.HolderID, entry.Metadata.Status)
		}
	}
}

func liveMetadata(t *testing.T, dir, id string) Metadata {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "holder.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return Metadata{
		HolderID: id, PID: os.Getpid(), ProcessStartedAt: ProcessStartedAt(os.Getpid()),
		ProcessStartID: ProcessStartID(os.Getpid()),
		Socket:         socket, Status: StatusRunning,
	}
}

func TestLoadRejectsIncompleteMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), MetadataName)
	if err := os.WriteFile(path, []byte(`{"status":"running"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("incomplete metadata passed")
	}
}
