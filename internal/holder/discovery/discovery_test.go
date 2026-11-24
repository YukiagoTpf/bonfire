package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanIncludesRunningAndCompletedUnacked(t *testing.T) {
	root := t.TempDir()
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
		if err := Write(Path(dir), Metadata{HolderID: item.id, PID: item.pid, Socket: filepath.Join(dir, "holder.sock"), Status: item.status}); err != nil {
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
	root := t.TempDir()
	good := filepath.Join(root, "good")
	if err := Write(Path(good), Metadata{HolderID: "good", PID: os.Getpid(), Socket: filepath.Join(good, "holder.sock"), Status: StatusRunning}); err != nil {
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
	root := t.TempDir()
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

func TestLoadRejectsIncompleteMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), MetadataName)
	if err := os.WriteFile(path, []byte(`{"status":"running"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("incomplete metadata passed")
	}
}
