//go:build !windows

package runtimeenv_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderproto "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// --- R3 #2 (High): EndSession on Attach-Failed / Faulted Session Kills Compacted Real Holder & Agent ---

func TestR3EndSessionOnAttachFailedLeavesHolderRunning(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	homeDir, err := os.MkdirTemp("/tmp", "bfr3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(homeDir) })

	installedBin := holderbin.InstalledPath(homeDir, holderproto.Version, goruntime.GOOS)
	if err := os.MkdirAll(filepath.Dir(installedBin), 0o755); err != nil {
		t.Fatal(err)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", installedBin, "./cmd/bonfire-holder")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build holder: %v\n%s", err, out)
	}

	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	launcher := runtime.LauncherConfig{
		Name:    "claude",
		Agent:   runtime.KindClaude,
		Command: helperArgv(t),
		Env:     map[string]string{"PATH": os.Getenv("PATH"), "BONFIRE_TEST_HELPER_MODE": "holder-agent"},
	}
	ad := newFakeAdapter(runtime.KindClaude)
	env1, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:   homeDir,
		StateDir:  stateDir,
		Holders:   mgr,
		Adapters:  []runtime.Adapter{ad},
		Launchers: []runtime.LauncherConfig{launcher},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}

	// Produce > 8 MiB of acked output so the real holder compacts its spool
	// (DefaultCompactThreshold) and Connect(holderID, 0) fails with ErrReplayGap.
	big := strings.Repeat("x", 5<<19) // 2.5 MiB
	for i := 0; i < 4; i++ {
		if _, err := env1.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: big}},
		}); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		time.Sleep(1200 * time.Millisecond) // > PersistInterval so Ack lands and compacts
	}
	env1.Shutdown(ctx)

	hs, err := mgr.Scan(ctx)
	if err != nil || len(hs) != 1 {
		t.Fatalf("scan: err=%v len=%d", err, len(hs))
	}
	meta, err := discovery.Load(discovery.Path(hs[0].SessionDir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if meta.AgentPID > 0 {
			_ = runtimeenv.SignalTestProcess(t, meta.AgentPID, syscall.SIGKILL)
		}
		if meta.PID > 0 && discovery.ProcessMatches(meta) {
			_ = runtimeenv.SignalTestProcess(t, meta.PID, syscall.SIGKILL)
		}
	})

	// Confirm Connect(holder, 0) fails with ErrReplayGap (reproducing the exact bug condition).
	if tr, err := mgr.Connect(ctx, meta.HolderID, 0); err == nil {
		_ = tr.Detach()
		t.Fatal("expected Connect(holder, 0) to fail with ErrReplayGap after >8 MiB compaction")
	} else if !errors.Is(err, holderclient.ErrReplayGap) {
		t.Fatalf("expected ErrReplayGap for Connect(holder, 0), got %v", err)
	}

	// Also verify Cleanup refuses to delete an active holder's directory before exit!
	if err := mgr.Cleanup(ctx, meta.HolderID); err == nil {
		t.Fatal("R3 #2 violated: ProcessHolderManager.Cleanup deleted directory while holder was still running")
	}

	// Restart with failing Attach, then call EndSession -> MUST stop BOTH holder and agent!
	ad.mu.Lock()
	ad.attachErr = errors.New("attach failure")
	ad.mu.Unlock()
	env2, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:          homeDir,
		StateDir:         stateDir,
		Holders:          mgr,
		Adapters:         []runtime.Adapter{ad},
		Launchers:        []runtime.LauncherConfig{launcher},
		ReconnectBackoff: []time.Duration{time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)

	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}},
	}); err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	holderAlive := discovery.ProcessMatches(meta)
	agentAlive := meta.AgentPID > 0 && runtimeenv.SignalTestProcess(t, meta.AgentPID, 0) == nil
	_, dirErr := os.Stat(hs[0].SessionDir)
	if holderAlive || agentAlive {
		t.Fatalf("R3 #2 violated: EndSession left holder/agent running (holderAlive=%v agentAlive=%v dirRemoved=%v)",
			holderAlive, agentAlive, os.IsNotExist(dirErr))
	}
	if !os.IsNotExist(dirErr) {
		t.Fatalf("expected holder session dir cleaned after confirmed exit, stat err=%v", dirErr)
	}
}

// --- R3 #8 (Medium): Exec.Close Never Blocked Behind Stuck Write ---

func TestR3ExecCloseBlockedBehindWrite(t *testing.T) {
	h := runtimeenv.NewDaemonHost(runtimeenv.HostOptions{HomeDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := h.Exec(ctx, runtime.LaunchSpec{
		Argv: []string{"/bin/sh", "-c", "echo READY; exec sleep 30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if line, err := st.ReadLine(context.Background()); err != nil || string(line) != "READY" {
		t.Fatalf("ReadLine: %q %v", line, err)
	}
	writeErr := make(chan error, 1)
	go func() { writeErr <- st.Write(context.Background(), make([]byte, 4<<20)) }()
	time.Sleep(250 * time.Millisecond)
	select {
	case err := <-writeErr:
		t.Fatalf("Write returned early: %v", err)
	default:
	}
	cancel()
	done := make(chan struct{})
	go func() { _ = st.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("R3 #8 violated: Exec.Close / ctx cancel blocked behind stuck Write")
	}
	select {
	case <-writeErr:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Write did not unblock after Exec.Close")
	}
}

// --- R3 #13 (Low): Exec.Close & RunOnce Cancel Actually Kill Child Processes (Kills r9-close-no-kill & r9-runonce-no-kill) ---

func TestReview2ExecCloseAndRunOnceActuallyKillChild(t *testing.T) {
	h := runtimeenv.NewDaemonHost(runtimeenv.HostOptions{HomeDir: t.TempDir()})

	t.Run("exec_close_actually_kills_child", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "pid")
		// Spawn a background child inside the process group (not exec-replacing /bin/sh)
		// so only KillGroup() (not plain cmd.Process.Kill()) kills it (kills r9-close-no-kill)!
		st, err := h.Exec(context.Background(), runtime.LaunchSpec{
			Argv: []string{"/bin/sh", "-c", "sleep 30 & echo $! > " + pidFile + "; echo READY; wait"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.ReadLine(context.Background()); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(pidFile)
		var pid int
		_, _ = fmt.Sscanf(string(b), "%d", &pid)
		if pid <= 0 {
			t.Fatalf("failed to read child pid from %q", string(b))
		}
		_ = st.Close()
		time.Sleep(200 * time.Millisecond)
		if runtimeenv.SignalTestProcess(t, pid, 0) == nil {
			_ = runtimeenv.SignalTestProcess(t, pid, syscall.SIGKILL)
			t.Fatalf("r9-close-no-kill violated: Exec.Close returned but process-group child %d is still alive", pid)
		}
	})

	t.Run("runonce_cancel_actually_kills_child_and_group", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "runonce.pid")
		rctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, _, _, err := h.RunOnce(rctx, runtime.LaunchSpec{
				Argv: []string{"/bin/sh", "-c", "sleep 30 & echo $! > " + pidFile + "; wait"},
			})
			done <- err
		}()
		var childPID int
		waitPID := time.After(3 * time.Second)
		for {
			if b, err := os.ReadFile(pidFile); err == nil {
				_, _ = fmt.Sscanf(string(b), "%d", &childPID)
				if childPID > 0 {
					break
				}
			}
			select {
			case <-waitPID:
				t.Fatal("timed out waiting for RunOnce child pid")
			case <-time.After(20 * time.Millisecond):
			}
		}
		cancel()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Fatal("RunOnce did not return after ctx cancel")
		}
		time.Sleep(200 * time.Millisecond)
		if runtimeenv.SignalTestProcess(t, childPID, 0) == nil {
			_ = runtimeenv.SignalTestProcess(t, childPID, syscall.SIGKILL)
			t.Fatalf("r9-runonce-no-kill violated: RunOnce returned after cancel but child %d is still alive", childPID)
		}
	})
}
