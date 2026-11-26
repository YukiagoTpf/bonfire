//go:build !windows

package runtimeenv

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// Kills N40-kill-no-verify, R4 #12 (missing start time), N41-kill-no-sigkill, and N43-stop-delete-even-if-alive.
func TestR4WhiteboxPidVerificationSigkillAndKeepDir(t *testing.T) {
	t.Run("mismatched_start_time_never_signaled_N40", func(t *testing.T) {
		cmd := exec.Command("/bin/sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		t.Cleanup(func() {
			// Our own child, through os.Process: once Wait reaped it, Kill
			// sends nothing (its pid may be another process's by then).
			_ = cmd.Process.Kill()
			<-exited
		})
		start := discovery.ProcessStartedAt(pid)
		if start.IsZero() {
			t.Fatal("failed to read child ProcessStartedAt")
		}
		wrong := discovery.Metadata{
			HolderID:         "h-wrong",
			PID:              pid,
			ProcessStartedAt: start.Add(-time.Hour),
		}
		if err := terminateVerifiedHolderProcess(context.Background(), wrong); err != nil {
			t.Fatalf("unexpected error on recycled PID: %v", err)
		}
		select {
		case <-exited:
			t.Fatalf("N40 violated: terminateVerifiedHolderProcess killed process %d despite mismatched start time", pid)
		case <-time.After(200 * time.Millisecond):
		}
	})

	t.Run("missing_start_time_never_signaled_R4_12", func(t *testing.T) {
		cmd := exec.Command("/bin/sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		t.Cleanup(func() {
			// Our own child, through os.Process: once Wait reaped it, Kill
			// sends nothing (its pid may be another process's by then).
			_ = cmd.Process.Kill()
			<-exited
		})
		noStart := discovery.Metadata{
			HolderID: "h-nostart",
			PID:      pid,
		}
		if err := terminateVerifiedHolderProcess(context.Background(), noStart); err == nil {
			t.Fatalf("R4 #12 violated: expected error when metadata lacks start time")
		}
		select {
		case <-exited:
			t.Fatalf("R4 #12 violated: terminateVerifiedHolderProcess signaled pid %d with zero ProcessStartedAt", pid)
		case <-time.After(200 * time.Millisecond):
		}
	})

	t.Run("ignores_sigterm_escalates_to_sigkill_N41", func(t *testing.T) {
		cmd := exec.Command("/bin/sh", "-c", "trap '' TERM; echo READY; exec /bin/sleep 30")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		waitDone := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(waitDone)
		}()
		t.Cleanup(func() {
			// Our own child, through os.Process: once Wait reaped it, Kill
			// sends nothing (its pid may be another process's by then).
			_ = cmd.Process.Kill()
			<-waitDone
		})
		sc := bufio.NewScanner(stdout)
		if !sc.Scan() || sc.Text() != "READY" {
			t.Fatalf("child did not emit READY (err=%v)", sc.Err())
		}
		meta := discovery.Metadata{
			HolderID:         "h-trap",
			PID:              pid,
			ProcessStartedAt: discovery.ProcessStartedAt(pid),
			ProcessStartID:   discovery.ProcessStartID(pid),
		}
		if err := terminateVerifiedHolderProcess(context.Background(), meta); err != nil {
			t.Fatalf("terminateVerifiedHolderProcess: %v", err)
		}
		select {
		case <-waitDone:
		case <-time.After(1 * time.Second):
			t.Fatalf("N41 violated: child %d ignoring SIGTERM was not killed by SIGKILL escalation", pid)
		}
	})

	t.Run("stop_holder_preserves_dir_when_process_refuses_to_die_N43", func(t *testing.T) {
		homeDir := t.TempDir()
		mgr := NewProcessHolderManager(homeDir, "")
		cmd := exec.Command("/bin/sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		t.Cleanup(func() {
			// Our own child, through os.Process: once Wait reaped it, Kill
			// sends nothing (its pid may be another process's by then).
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})

		sessDir := filepath.Join(homeDir, "sessions", "s_alive")
		sockPath := filepath.Join(sessDir, "holder.sock")
		meta := discovery.Metadata{
			HolderID:         "h-alive-n43",
			PID:              pid,
			Socket:           sockPath,
			Status:           discovery.StatusRunning,
			StartedAt:        time.Now().UTC(),
			ProcessStartedAt: discovery.ProcessStartedAt(pid),
			ProcessStartID:   discovery.ProcessStartID(pid),
		}
		if err := discovery.Write(discovery.Path(sessDir), meta); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sockPath, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		// Swap terminateHolderFunc to a no-op to simulate a process that refuses to exit
		// after fallback signaling: StopHolder MUST return an error AND keep sessDir & sockPath!
		orig := terminateHolderFunc
		terminateHolderFunc = func(context.Context, discovery.Metadata) error { return nil }
		t.Cleanup(func() { terminateHolderFunc = orig })

		err := mgr.StopHolder(context.Background(), meta.HolderID, true)
		if err == nil {
			t.Fatal("N43 violated: StopHolder returned nil while holder process remained alive")
		}
		if _, serr := os.Stat(sessDir); serr != nil {
			t.Fatalf("N43 violated: StopHolder deleted sessionDir while holder process remained alive: %v", serr)
		}
		if _, serr := os.Stat(sockPath); serr != nil {
			t.Fatalf("N43 violated: StopHolder deleted socket while holder process remained alive: %v", serr)
		}
	})
}
