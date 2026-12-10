//go:build !windows

package runtimeenv_test

import (
	"context"
	"errors"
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

func r4BuildHolder(t *testing.T) string {
	t.Helper()
	homeDir, err := os.MkdirTemp("/tmp", "bfr4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(homeDir) })
	installedBin := holderbin.InstalledPath(homeDir, holderproto.Version, goruntime.GOOS)
	_ = os.MkdirAll(filepath.Dir(installedBin), 0o755)
	repoRoot, _ := filepath.Abs(filepath.Join("..", "..", ".."))
	cmd := exec.Command("go", "build", "-o", installedBin, "./cmd/bonfire-holder")
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build holder: %v\n%s", err, out)
	}
	return homeDir
}

func r4SpawnSleep(t *testing.T, mgr *runtimeenv.ProcessHolderManager, key string, argv []string) discovery.Metadata {
	t.Helper()
	ctx := context.Background()
	res, err := mgr.Spawn(ctx, key, runtime.LaunchSpec{Argv: argv, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Transport.Detach()
	hs, err := mgr.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hs {
		if h.HolderID == res.HolderID {
			meta, err := discovery.Load(discovery.Path(h.SessionDir))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGCONT)
				if meta.AgentPID > 0 {
					_ = runtimeenv.SignalTestAgent(t, meta, true, syscall.SIGKILL)
					_ = runtimeenv.SignalTestAgent(t, meta, false, syscall.SIGKILL)
				}
				if discovery.ProcessMatches(meta) {
					_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
				}
			})
			return meta
		}
	}
	t.Fatalf("spawned holder %s not found by Scan", res.HolderID)
	return discovery.Metadata{}
}

// --- R4-3 (Medium) & Mutation N2: Wedged Holder Fallback Kills Both Holder And Agent Group ---

func TestR4StopHolderWedgedHolderOrphansAgent(t *testing.T) {
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	meta := r4SpawnSleep(t, mgr, "s_wedge", []string{"/bin/sleep", "300"})
	if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := mgr.StopHolder(context.Background(), meta.HolderID, true)
	took := time.Since(start)
	time.Sleep(200 * time.Millisecond)
	holderAlive := discovery.ProcessMatches(meta)
	agentAlive := runtimeenv.SignalTestAgent(t, meta, false, 0) == nil
	hs, _ := mgr.Scan(context.Background())
	t.Logf("StopHolder on stopped holder: err=%v took=%v holderAlive=%v agentAlive=%v holdersLeftOnDisk=%d",
		err, took.Round(100*time.Millisecond), holderAlive, agentAlive, len(hs))
	if err == nil && agentAlive {
		t.Errorf("StopHolder returned success and removed the holder directory while agent pid %d is still running (orphan)", meta.AgentPID)
	}
	if err != nil || holderAlive || agentAlive || len(hs) != 0 {
		t.Errorf("StopHolder on wedged holder must kill both holder and agent and clean up: err=%v holderAlive=%v agentAlive=%v left=%d",
			err, holderAlive, agentAlive, len(hs))
	}
}

// --- R4-3 Control: StopHolder After Agent Exit Is Quick ---

func TestR4StopHolderAfterAgentExitIsQuick(t *testing.T) {
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	meta := r4SpawnSleep(t, mgr, "s_exited", []string{"/bin/sh", "-c", "exit 3"})
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	err := mgr.StopHolder(context.Background(), meta.HolderID, true)
	took := time.Since(start)
	hs, _ := mgr.Scan(context.Background())
	t.Logf("StopHolder after agent exit: err=%v took=%v holderAlive=%v left=%d", err, took.Round(10*time.Millisecond), discovery.ProcessMatches(meta), len(hs))
	if err != nil || discovery.ProcessMatches(meta) || len(hs) != 0 {
		t.Errorf("StopHolder did not finish an exited holder cleanly")
	}
}

// --- R4-4 (Medium): Env.Start Must Not Block Forever On A Wedged Live Holder ---

func TestR4StartBlocksOnWedgedLiveHolder(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	launcher := runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: helperArgv(t),
		Env: map[string]string{"PATH": os.Getenv("PATH"), "BONFIRE_TEST_HELPER_MODE": "holder-agent"}}
	ad := newFakeAdapter(runtime.KindClaude)
	cfg := runtimeenv.Config{HomeDir: homeDir, StateDir: stateDir, Holders: mgr, Adapters: []runtime.Adapter{ad},
		Launchers: []runtime.LauncherConfig{launcher}}
	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	env1.Shutdown(ctx)
	hs, _ := mgr.Scan(ctx)
	if len(hs) != 1 {
		t.Fatalf("want 1 holder, got %d", len(hs))
	}
	meta, err := discovery.Load(discovery.Path(hs[0].SessionDir))
	if err != nil {
		t.Fatalf("holder metadata: %v", err)
	}
	t.Cleanup(func() {
		_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGCONT)
		_ = runtimeenv.SignalTestAgent(t, meta, true, syscall.SIGKILL)
		_ = runtimeenv.SignalTestAgent(t, meta, false, syscall.SIGKILL)
		_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
	})
	if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	env2, _ := runtimeenv.New(cfg)
	done := make(chan error, 1)
	go func() { done <- env2.Start(ctx) }()
	select {
	case err := <-done:
		t.Logf("Start returned: %v", err)
		env2.Shutdown(ctx)
	case <-time.After(15 * time.Second):
		t.Errorf("Env.Start still blocked after 15s on one wedged holder (attachLiveHolder has no connect timeout); daemon.go runs Start before st.run, so herdr never starts")
		_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
		<-done
		env2.Shutdown(ctx)
	}
}

// --- R4-5 (Low): StopHolder/Cleanup Must Read Raw holder.json & Treat Unverifiable As Alive ---

func TestR4StopHolderTrustsScanRewriteWhenPsFails(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS identifies processes via ps")
	}
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	meta := r4SpawnSleep(t, mgr, "s_ps", []string{"/bin/sleep", "300"})

	// 1. Cleanup with ps unavailable MUST treat unverifiable running holder as ALIVE and refuse to delete!
	origPath := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	if cerr := mgr.Cleanup(context.Background(), meta.HolderID); cerr == nil {
		t.Errorf("Cleanup deleted directory of a live holder when ps was unavailable")
	}

	// 2. StopHolder with ps unavailable: either stops cleanly over control socket (holder & agent both gone)
	//    or returns an error keeping the directory — NEVER returns nil while holder or agent is still running!
	err := mgr.StopHolder(context.Background(), meta.HolderID, true)
	t.Setenv("PATH", origPath)
	holderAlive := runtimeenv.SignalTestHolder(t, meta, 0) == nil
	agentAlive := runtimeenv.SignalTestAgent(t, meta, false, 0) == nil
	hs, _ := mgr.Scan(context.Background())
	t.Logf("StopHolder with ps unavailable: err=%v holderAlive=%v agentAlive=%v holdersOnDisk=%d", err, holderAlive, agentAlive, len(hs))
	if err == nil && (holderAlive || agentAlive) {
		t.Errorf("StopHolder deleted the directory of a holder that is still running")
	}

	// 3. Wedged holder with ps unavailable: neither control socket nor ps works -> MUST return error & preserve dir!
	meta2 := r4SpawnSleep(t, mgr, "s_ps_wedge", []string{"/bin/sleep", "300"})
	if err := runtimeenv.SignalTestHolder(t, meta2, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	werr := mgr.StopHolder(context.Background(), meta2.HolderID, true)
	t.Setenv("PATH", origPath)
	hs2, _ := mgr.Scan(context.Background())
	if werr == nil || len(hs2) == 0 {
		t.Errorf("StopHolder on wedged holder with ps unavailable must fail and keep directory: err=%v left=%d", werr, len(hs2))
	}
}

// --- R4-10 (Production Path Of R3 #1): Real Holder Killed While Attached ---

func TestR4RealHolderKilledWhileAttached(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	launcher := runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: helperArgv(t),
		Env: map[string]string{"PATH": os.Getenv("PATH"), "BONFIRE_TEST_HELPER_MODE": "holder-agent"}}
	ad := newFakeAdapter(runtime.KindClaude)
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: homeDir, StateDir: stateDir, Holders: mgr, Adapters: []runtime.Adapter{ad},
		Launchers: []runtime.LauncherConfig{launcher}, ReconnectBackoff: []time.Duration{50 * time.Millisecond, 100 * time.Millisecond}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	time.Sleep(300 * time.Millisecond)
	hs, _ := mgr.Scan(ctx)
	meta, err := discovery.Load(discovery.Path(hs[0].SessionDir))
	if err != nil {
		t.Fatalf("holder metadata: %v", err)
	}
	t.Cleanup(func() {
		for _, h := range func() []runtimeenv.SurvivingHolder { x, _ := mgr.Scan(context.Background()); return x }() {
			_ = mgr.StopHolder(context.Background(), h.HolderID, true)
		}
		_ = runtimeenv.SignalTestAgent(t, meta, true, syscall.SIGKILL)
		_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
	})
	_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
	time.Sleep(1500 * time.Millisecond)
	var last *pb.DaemonSession
	reports := 0
	for _, ev := range up.snapshot() {
		if ev.GetSessionsReport() != nil {
			reports++
		}
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == sid {
				last = ds
			}
		}
	}
	t.Logf("after holder SIGKILL: status=%v sleeping=%v reports=%d", last.GetHostStatus(), last.GetSleeping(), reports)
	_, serr := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid}, Text: "hello again"}}})
	t.Logf("send after holder death: %v", serr)
	if !last.GetSleeping() || serr != nil {
		t.Errorf("real dead holder: session not sleeping/resumable (sleeping=%v send=%v)", last.GetSleeping(), serr)
	}
}

// --- Mutation Killer N1: StopHolder Uses FromNewest Control Path (Fast & Clean On Compacted Spool) ---

func TestR4MutationStopHolderUsesFromNewestFastControlPath(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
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
	defer env1.Shutdown(ctx)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := rep.GetSessionSummary().GetRef()

	hs, err := mgr.Scan(ctx)
	if err != nil || len(hs) != 1 {
		t.Fatalf("scan: err=%v len=%d", err, len(hs))
	}
	meta, err := discovery.Load(discovery.Path(hs[0].SessionDir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = runtimeenv.SignalTestAgent(t, meta, true, syscall.SIGKILL)
		if discovery.ProcessMatches(meta) {
			_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
		}
	})

	compactTestHolderSpool(t, ctx, env1, ref, hs[0].SessionDir)
	env1.Shutdown(ctx)

	// Verify Connect(0) indeed hits ErrReplayGap.
	if tr, err := mgr.Connect(ctx, meta.HolderID, 0); err == nil {
		_ = tr.Detach()
		t.Fatal("expected ErrReplayGap on compacted spool")
	} else if !errors.Is(err, holderclient.ErrReplayGap) {
		t.Fatalf("expected ErrReplayGap, got %v", err)
	}

	// With FromNewest: true, StopHolder connects immediately, sends Terminate + Ack,
	// and exits in well under 2s. Without FromNewest (N1), Connect fails with ErrReplayGap
	// and StopHolder must wait the full 2.5s waitHolderGone timeout before signaling!
	start := time.Now()
	if err := mgr.StopHolder(ctx, meta.HolderID, false); err != nil {
		t.Fatalf("StopHolder on compacted spool: %v", err)
	}
	took := time.Since(start)
	if took >= 2*time.Second {
		t.Fatalf("N1 violated: StopHolder took %v (>= 2s); did not use FromNewest control connection on compacted spool", took)
	}
}

func compactTestHolderSpool(t *testing.T, ctx context.Context, env *runtimeenv.Env, ref *pb.SessionRef, sessionDir string) {
	t.Helper()
	spoolPath := filepath.Join(sessionDir, discovery.SpoolName)
	original, err := os.Stat(spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	// Three 2.5 MiB messages fit in the holder's 8 MiB input queue and
	// produce over 8 MiB of base64 spool records. Compaction replaces the
	// file while env1 still reads and acknowledges agent output.
	big := strings.Repeat("x", 5<<19)
	for i := 0; i < 3; i++ {
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: big}},
		}); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	deadline := time.After(30 * time.Second)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		current, err := os.Stat(spoolPath)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(original, current) {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("holder did not compact its spool: original file still has %d bytes", current.Size())
		}
	}
}

// --- Mutation Killers N17 & N18: Real Holder Dead Spool & Missing Holder Dir Handled Immediately On Attempt 1 ---

func TestR4MutationRealHolderDeadSpoolAndNotFoundHandleOnFirstAttempt(t *testing.T) {
	ctx := context.Background()

	runCase := func(t *testing.T, removeDir bool) {
		t.Helper()
		homeDir := r4BuildHolder(t)
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
		launcher := runtime.LauncherConfig{
			Name:    "claude",
			Agent:   runtime.KindClaude,
			Command: helperArgv(t),
			Env:     map[string]string{"PATH": os.Getenv("PATH"), "BONFIRE_TEST_HELPER_MODE": "holder-agent"},
		}
		ad := newFakeAdapter(runtime.KindClaude)
		// First backoff gives time to remove SessionDir before attempt 1 fires (for N18);
		// second backoff is 10s so ONLY immediate handling on attempt 1 transitions
		// the session to sleeping within 2.5s!
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:          homeDir,
			StateDir:         stateDir,
			Holders:          mgr,
			Adapters:         []runtime.Adapter{ad},
			Launchers:        []runtime.LauncherConfig{launcher},
			ReconnectBackoff: []time.Duration{250 * time.Millisecond, 10 * time.Second},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env.Shutdown(ctx)

		up := newRecordingUplink()
		if err := env.Attach(ctx, up, nil); err != nil {
			t.Fatal(err)
		}
		rep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		sid := rep.GetSessionSummary().GetRef().GetSessionId()
		time.Sleep(250 * time.Millisecond)

		hs, err := mgr.Scan(ctx)
		if err != nil || len(hs) != 1 {
			t.Fatalf("scan: err=%v len=%d", err, len(hs))
		}
		meta, err := discovery.Load(discovery.Path(hs[0].SessionDir))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for _, h := range func() []runtimeenv.SurvivingHolder { x, _ := mgr.Scan(context.Background()); return x }() {
				_ = mgr.StopHolder(context.Background(), h.HolderID, true)
			}
			_ = runtimeenv.SignalTestAgent(t, meta, true, syscall.SIGKILL)
			_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
		})

		if removeDir {
			// Delete SessionDir BEFORE killing holder so reconnect attempt 1 hits
			// runtime.ErrNotFound (not completedSpoolTransport), directly killing N18!
			if err := os.RemoveAll(hs[0].SessionDir); err != nil {
				t.Fatal(err)
			}
		}
		// The holder first: checking the agent's identity before its signal
		// takes a moment, in which a live holder would record the agent's exit.
		_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
		_ = runtimeenv.SignalTestAgent(t, meta, true, syscall.SIGKILL)

		// Must transition to sleeping well before the 10s second backoff!
		deadline := time.After(2500 * time.Millisecond)
		for {
			var sleeping bool
			for _, ev := range up.snapshot() {
				for _, ds := range ev.GetSessionsReport().GetSessions() {
					if ds.SessionId == sid {
						sleeping = ds.GetSleeping()
					}
				}
			}
			if sleeping {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("N17/N18 violated (removeDir=%v): session did not transition to sleeping on attempt 1 within 2.5s", removeDir)
			case <-time.After(30 * time.Millisecond):
			}
		}

		// Follow-up SendMessage wakes cleanly on a fresh real holder.
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid},
				Text:    "wake after real holder gone",
			}},
		}); err != nil {
			t.Fatalf("wake SendMessage after holder gone (removeDir=%v): %v", removeDir, err)
		}
	}

	t.Run("real_dead_spool_handled_immediately_N17", func(t *testing.T) {
		runCase(t, false)
	})
	t.Run("real_removed_holder_notfound_handled_immediately_N18", func(t *testing.T) {
		runCase(t, true)
	})
}
