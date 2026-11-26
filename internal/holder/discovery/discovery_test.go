package discovery

import (
	"errors"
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
	writeSpool(t, sessionDir)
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
	writeSpool(t, reusedDir)
	refusedDir := filepath.Join(root, "refused")
	if err := Write(Path(refusedDir), Metadata{
		HolderID: "refused", PID: os.Getpid(), ProcessStartedAt: ProcessStartedAt(os.Getpid()),
		Socket: filepath.Join(refusedDir, "missing.sock"), Status: StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	writeSpool(t, refusedDir)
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

// A holder whose process is gone but whose holder.json still says running
// and whose spool was removed: it acknowledged everything, then could
// neither remove nor rewrite holder.json. Scan skips it; there is nothing
// to replay.
func TestScanSkipsADeadHolderWithoutASpool(t *testing.T) {
	root := shortTestRoot(t)
	gone := filepath.Join(root, "gone")
	if err := Write(Path(gone), Metadata{
		HolderID: "gone", PID: 1 << 30, Socket: filepath.Join(gone, "holder.sock"), Status: StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(root, "dead")
	if err := Write(Path(dead), Metadata{
		HolderID: "dead", PID: 1 << 30, Socket: filepath.Join(dead, "holder.sock"), Status: StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	writeSpool(t, dead)
	entries, issues, err := ScanWithIssues(root)
	if err != nil || len(issues) != 0 || len(entries) != 1 || entries[0].Metadata.HolderID != "dead" || entries[0].Metadata.Status != StatusTerminated {
		t.Fatalf("scan: entries=%+v issues=%+v err=%v", entries, issues, err)
	}
}

func writeSpool(t *testing.T, sessionDir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(sessionDir, SpoolName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// WriteWith puts the file in place with the rename it is given.
func TestWriteWithUsesTheGivenRename(t *testing.T) {
	path := Path(t.TempDir())
	renames := 0
	if err := WriteWith(path, Metadata{HolderID: "h", Socket: "s", Status: StatusAcknowledged}, func(from, to string) error {
		renames++
		return os.Rename(from, to)
	}); err != nil || renames != 1 {
		t.Fatalf("write: %v, %d renames", err, renames)
	}
	if m, err := Load(path); err != nil || m.Status != StatusAcknowledged {
		t.Fatalf("load: %+v, %v", m, err)
	}
	failed := errors.New("in use")
	if err := WriteWith(path, Metadata{HolderID: "h", Socket: "s", Status: StatusRunning}, func(string, string) error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("failed rename: %v", err)
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Fatalf("temporary file left: %v", err)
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

func TestProcessMatchesChecksIdentity(t *testing.T) {
	pid := os.Getpid()
	good := Metadata{
		PID:              pid,
		ProcessStartedAt: ProcessStartedAt(pid),
		ProcessStartID:   ProcessStartID(pid),
	}
	if !ProcessMatches(good) {
		t.Fatalf("expected ProcessMatches=true for current process %+v", good)
	}
	if ProcessMatches(Metadata{PID: 1 << 30}) {
		t.Fatal("expected ProcessMatches=false for bogus PID")
	}
	wrongTime := Metadata{
		PID:              pid,
		ProcessStartedAt: good.ProcessStartedAt.Add(-time.Hour),
	}
	if ProcessMatches(wrongTime) {
		t.Fatal("expected ProcessMatches=false for mismatched start time")
	}
}
