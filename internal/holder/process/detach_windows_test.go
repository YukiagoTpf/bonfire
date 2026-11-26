//go:build windows

package process

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"golang.org/x/sys/windows"
)

func TestConfigureDetachedWindowsFlags(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	configureDetached(cmd, true)
	want := uint32(detachedProcess | createNewProcessGroup | createBreakawayFromJob | createNoWindow)
	if cmd.SysProcAttr == nil {
		t.Fatal("missing Windows process attributes")
	}
	if cmd.SysProcAttr.CreationFlags&want != want {
		t.Fatalf("creation flags %#x, want all of %#x", cmd.SysProcAttr.CreationFlags, want)
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("holder child window is not hidden")
	}
}

func TestConfigureDetachedCanRetryWithoutBreakaway(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	configureDetached(cmd, false)
	want := uint32(detachedProcess | createNewProcessGroup | createNoWindow)
	if cmd.SysProcAttr == nil {
		t.Fatal("missing Windows process attributes")
	}
	if cmd.SysProcAttr.CreationFlags&want != want {
		t.Fatalf("creation flags %#x, want all of %#x", cmd.SysProcAttr.CreationFlags, want)
	}
	if cmd.SysProcAttr.CreationFlags&createBreakawayFromJob != 0 {
		t.Fatal("retry still requests breakaway from job")
	}
	if !shouldRetryWithoutBreakaway(windows.ERROR_ACCESS_DENIED) {
		t.Fatal("access denied does not trigger breakaway retry")
	}
}

func TestBreakawayRetryWorker(t *testing.T) {
	metadataPath := os.Getenv("GO_WANT_BONFIRE_BREAKAWAY_METADATA")
	if metadataPath == "" {
		return
	}
	if err := discovery.Write(metadataPath, discovery.Metadata{
		HolderID: os.Getenv("GO_WANT_BONFIRE_BREAKAWAY_ID"),
		PID:      os.Getpid(),
		Socket:   filepath.Join(filepath.Dir(metadataPath), "worker.sock"),
		Status:   discovery.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
}

func TestStartDetachedRetriesWhenBreakawayIsDenied(t *testing.T) {
	if os.Getenv("GO_WANT_BONFIRE_RESTRICTIVE_JOB") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestStartDetachedRetriesWhenBreakawayIsDenied$", "-test.v")
		cmd.Env = append(os.Environ(), "GO_WANT_BONFIRE_RESTRICTIVE_JOB=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("restrictive-job subprocess: %v\n%s", err, out)
		}
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Skipf("cannot place test process in restrictive job: %v", err)
	}

	dir := t.TempDir()
	holderID := "breakaway-retry"
	metadataPath := discovery.Path(dir)
	t.Setenv("GO_WANT_BONFIRE_BREAKAWAY_METADATA", metadataPath)
	t.Setenv("GO_WANT_BONFIRE_BREAKAWAY_ID", holderID)
	var logs bytes.Buffer
	config := Config{
		Executable:     os.Args[0],
		WorkerArgs:     []string{"-test.run=^TestBreakawayRetryWorker$"},
		HolderID:       holderID,
		MetadataPath:   metadataPath,
		LogPath:        filepath.Join(dir, "holder.log"),
		StartupTimeout: 5 * time.Second,
		Logger:         slog.New(slog.NewTextHandler(io.MultiWriter(&logs), nil)),
	}
	if err := startDetached(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "retrying without breakaway") {
		t.Fatalf("breakaway retry was not logged: %q", logs.String())
	}
	metadata, err := discovery.Load(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for windowsProcessAlive(metadata.PID) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if windowsProcessAlive(metadata.PID) {
		t.Fatalf("retry worker %d did not exit", metadata.PID)
	}
}

func windowsProcessAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	return windows.GetExitCodeProcess(handle, &code) == nil && code == 259
}
