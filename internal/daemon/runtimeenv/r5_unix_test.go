//go:build !windows

package runtimeenv_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func r5HolderJSON(t *testing.T, home, holderID string) string {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(home, "sessions", "*", discovery.MetadataName))
	for _, p := range paths {
		if meta, err := discovery.Load(p); err == nil && meta.HolderID == holderID {
			return p
		}
	}
	t.Fatalf("holder.json of %s not found", holderID)
	return ""
}

func r5WaitGone(t *testing.T, what string, pid int, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s (pid %d) still running", what, pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func r5HoldersOnDisk(t *testing.T, mgr *runtimeenv.ProcessHolderManager) int {
	t.Helper()
	hs, err := mgr.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(hs)
}

// R5 #1, recorded identity, positive: a holder that died without a word
// (SIGKILL, OOM) leaves its agent running. The holder recorded the agent's
// start, so Cleanup keeps the directory while that agent runs, and
// StopHolder ends it and then cleans up.
// The second agent ignores SIGTERM: the verified agent is escalated to SIGKILL.
func TestR5StopHolderKillsAgentOrphanedByDeadHolder(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	for i, argv := range [][]string{
		{"/bin/sleep", "300"},
		{"/bin/sh", "-c", "trap '' TERM; exec /bin/sleep 300"},
	} {
		meta := r4SpawnSleep(t, mgr, "s_orphan"+strconv.Itoa(i), argv)
		if meta.AgentProcessStartedAt.IsZero() {
			t.Fatal("holder did not record its agent's start")
		}
		if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		r5WaitGone(t, "holder", meta.PID, 3*time.Second)
		if !alive(meta.AgentPID) {
			t.Fatal("setup: the agent died with its holder")
		}
		if err := mgr.Cleanup(ctx, meta.HolderID); err == nil {
			t.Fatalf("%v: Cleanup deleted the directory of a holder whose agent still runs", argv)
		}
		if err := mgr.StopHolder(ctx, meta.HolderID, true); err != nil {
			t.Fatalf("%v: StopHolder: %v", argv, err)
		}
		r5WaitGone(t, "orphaned agent", meta.AgentPID, 2*time.Second)
		if n := r5HoldersOnDisk(t, mgr); n != 0 {
			t.Fatalf("%v: %d holders left on disk", argv, n)
		}
	}
}

// R5 #1, recorded identity, negative: holder.json records the agent's
// start; the pid now belongs to an unrelated group leader that started
// later. Nothing is signaled and the stale directory goes.
func TestR5StopHolderSparesProcessOnAgentPIDWithOtherStart(t *testing.T) {
	ctx := context.Background()
	for _, op := range []string{"StopHolder", "Cleanup"} {
		home := t.TempDir()
		victim := unrelatedGroupLeader(t)
		id := strings.Repeat("a", 31) + strconv.Itoa(len(op)%10)
		dir := filepath.Join(home, "sessions", "s_stale__"+id)
		started := time.Now().Add(-time.Hour)
		meta := discovery.Metadata{
			HolderID: id, PID: deadPID(t), AgentPID: victim.Process.Pid,
			Socket: filepath.Join(dir, "nope.sock"), ProtocolVersion: 1,
			StartedAt: started, ProcessStartedAt: started, Status: discovery.StatusRunning,
			AgentProcessStartedAt: started.Add(time.Second),
		}
		if goruntime.GOOS == "linux" {
			meta.AgentProcessStartID = "linux-stat:1"
		}
		if err := discovery.Write(discovery.Path(dir), meta); err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() { _, _ = victim.Process.Wait(); close(exited) }()
		mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
		var err error
		if op == "StopHolder" {
			err = mgr.StopHolder(ctx, id, true)
		} else {
			err = mgr.Cleanup(ctx, id)
		}
		select {
		case <-exited:
			t.Fatalf("%s signaled pid %d although its start differs from the recorded agent's", op, victim.Process.Pid)
		case <-time.After(300 * time.Millisecond):
		}
		if err != nil {
			t.Fatalf("%s refused a holder whose agent pid belongs to someone else now: %v", op, err)
		}
		if _, serr := os.Stat(dir); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("%s kept the stale directory: %v", op, serr)
		}
	}
}

// R5 #5: the agent exited (its holder reaped it) and left a background
// process in its group; then the holder died. The group's id no longer
// proves whose it is, so it is not signaled, and it does not hold up the
// cleanup: it is left running, as after a normal agent exit.
func TestR5StopHolderLeavesBackgroundOfExitedAgent(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	pidFile := filepath.Join(t.TempDir(), "bg.pid")
	meta := r4SpawnSleep(t, mgr, "s_bg", []string{"/bin/sh", "-c", "/bin/sleep 300 & echo $! > " + pidFile + "; exit 0"})
	var bg int
	deadline := time.Now().Add(3 * time.Second)
	for bg == 0 {
		if b, err := os.ReadFile(pidFile); err == nil {
			bg, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if bg == 0 && time.Now().After(deadline) {
			t.Fatal("background process did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Its start record now: the cleanup signals it only while bg is still
	// that process (reaped by init, its pid may be handed out again).
	bgID, bgStart := discovery.ProcessStartID(bg), discovery.ProcessStartedAt(bg)
	t.Cleanup(func() { _ = runtimeenv.SignalTestRecorded(t, bg, bgID, bgStart, syscall.SIGKILL) })
	r5WaitGone(t, "agent", meta.AgentPID, 3*time.Second)
	if pgid, err := syscall.Getpgid(bg); err != nil || pgid != meta.AgentPID {
		t.Fatalf("setup: background process not in the agent's group (pgid=%d err=%v)", pgid, err)
	}
	if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	r5WaitGone(t, "holder", meta.PID, 3*time.Second)

	if err := mgr.StopHolder(ctx, meta.HolderID, true); err != nil {
		t.Fatalf("StopHolder refused because of the exited agent's background process: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if !alive(bg) {
		t.Fatal("StopHolder killed a background process of an agent that had already exited")
	}
	if n := r5HoldersOnDisk(t, mgr); n != 0 {
		t.Fatalf("%d holders left on disk", n)
	}
}

// R5 #1, holder.json from an older holder (no agent start record): the
// agent is named only through the wedged holder this call verified and
// kills, by being its child. A process that merely has the recorded agent
// pid is never signaled.
func TestR5StopHolderLegacyWedgedHolderKillsOnlyItsChild(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	legacy := func(meta discovery.Metadata, agentPID int) {
		t.Helper()
		path := r5HolderJSON(t, homeDir, meta.HolderID)
		meta.AgentPID = agentPID
		meta.AgentProcessStartedAt = time.Time{}
		meta.AgentProcessStartID = ""
		if err := discovery.Write(path, meta); err != nil {
			t.Fatal(err)
		}
		if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
	}

	own := r4SpawnSleep(t, mgr, "s_legacy_own", []string{"/bin/sleep", "300"})
	legacy(own, own.AgentPID)
	if err := mgr.StopHolder(ctx, own.HolderID, true); err != nil {
		t.Fatalf("StopHolder on a wedged legacy holder: %v", err)
	}
	r5WaitGone(t, "legacy holder", own.PID, 2*time.Second)
	r5WaitGone(t, "legacy holder's agent", own.AgentPID, 2*time.Second)

	victim := unrelatedGroupLeader(t)
	other := r4SpawnSleep(t, mgr, "s_legacy_other", []string{"/bin/sleep", "300"})
	legacy(other, victim.Process.Pid)
	exited := make(chan struct{})
	go func() { _, _ = victim.Process.Wait(); close(exited) }()
	_ = mgr.StopHolder(ctx, other.HolderID, true)
	r5WaitGone(t, "second legacy holder", other.PID, 2*time.Second)
	select {
	case <-exited:
		t.Fatal("StopHolder signaled a process that only had the legacy holder's agent pid")
	case <-time.After(300 * time.Millisecond):
	}
}

// R5 #4, the other side: a pid this user may not signal is reported as a
// permission problem while its start record still matches the recorded one.
func TestR5PermissionDeniedOnlyWhenIdentityMatches(t *testing.T) {
	// Another user's group leader, never pid 1: if the identity checks were
	// ever broken, a group signal to pid 1 is kill(-1), every process this
	// user owns.
	other := otherUserGroupLeader(t)
	started := discovery.ProcessStartedAt(other)
	if started.IsZero() {
		t.Skipf("cannot read the start of pid %d", other)
	}
	startID := discovery.ProcessStartID(other)
	ctx := context.Background()
	for _, role := range []string{"holder", "agent"} {
		home := t.TempDir()
		id := strings.Repeat("4", 31) + strconv.Itoa(len(role))
		dir := filepath.Join(home, "sessions", "s_perm__"+id)
		meta := discovery.Metadata{
			HolderID: id, Socket: filepath.Join(dir, "nope.sock"), ProtocolVersion: 1,
			StartedAt: started, Status: discovery.StatusRunning,
		}
		if role == "holder" {
			meta.PID, meta.ProcessStartedAt, meta.ProcessStartID = other, started, startID
		} else {
			meta.PID = deadPID(t)
			meta.ProcessStartedAt = started
			meta.AgentPID, meta.AgentProcessStartedAt, meta.AgentProcessStartID = other, started, startID
		}
		if err := discovery.Write(discovery.Path(dir), meta); err != nil {
			t.Fatal(err)
		}
		mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
		if err := mgr.Cleanup(ctx, id); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("%s pid owned by another user and still matching: Cleanup=%v, want a permission error", role, err)
		}
		if err := mgr.StopHolder(ctx, id, true); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("%s pid owned by another user and still matching: StopHolder=%v, want a permission error", role, err)
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("%s: directory removed despite the permission problem: %v", role, err)
		}
	}
}

// R5 #8: StopHolder on a wedged holder takes ~7-11 s; it stops at every
// step when its caller's ctx ends, signals nothing more, and keeps the
// directory for a later call, which then finishes the job.
func TestR5StopHolderGivesUpWhenCtxEnds(t *testing.T) {
	homeDir := r4BuildHolder(t)
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	meta := r4SpawnSleep(t, mgr, "s_ctx", []string{"/bin/sleep", "300"})
	if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := mgr.StopHolder(ctx, meta.HolderID, true)
	took := time.Since(start)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopHolder past its ctx: err=%v", err)
	}
	if took > 1500*time.Millisecond {
		t.Fatalf("StopHolder ran %v past a 400ms ctx", took)
	}
	if !alive(meta.PID) || !alive(meta.AgentPID) || r5HoldersOnDisk(t, mgr) != 1 {
		t.Fatalf("StopHolder acted after its ctx ended: holder=%v agent=%v", alive(meta.PID), alive(meta.AgentPID))
	}
	if err := mgr.StopHolder(context.Background(), meta.HolderID, true); err != nil {
		t.Fatalf("StopHolder with time to finish: %v", err)
	}
	r5WaitGone(t, "holder", meta.PID, 2*time.Second)
	r5WaitGone(t, "agent", meta.AgentPID, 2*time.Second)
}

// R5 #8 end to end: EndSession of a session whose holder is wedged answers
// within endSessionWait, and the background stop (~8-11 s on a SIGSTOPped
// holder) finishes: holder and agent gone, session gone, no failure notice.
func TestR5EndSessionOnWedgedRealHolder(t *testing.T) {
	ctx := context.Background()
	homeDir := r4BuildHolder(t)
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	mgr := runtimeenv.NewProcessHolderManager(homeDir, "")
	launcher := runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: helperArgv(t),
		Env: map[string]string{"PATH": os.Getenv("PATH"), "BONFIRE_TEST_HELPER_MODE": "holder-agent"}}
	ad := newFakeAdapter(runtime.KindClaude)
	cfg := runtimeenv.Config{HomeDir: homeDir, StateDir: stateDir, Holders: mgr, Adapters: []runtime.Adapter{ad},
		Launchers: []runtime.LauncherConfig{launcher}, CloseGraceTimeout: time.Second, ReconnectBackoff: []time.Duration{time.Hour}}
	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	ref := r5StartSession(t, env1, tmp, "claude")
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
		if discovery.ProcessMatches(meta) {
			_ = runtimeenv.SignalTestHolder(t, meta, syscall.SIGKILL)
		}
	})
	if err := runtimeenv.SignalTestHolder(t, meta, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}

	if goruntime.GOOS == "linux" {
		// kill returning does not mean the holder has stopped yet. A
		// restart that connects in that window exercises the live runner.
		statusPath := filepath.Join("/proc", strconv.Itoa(meta.PID), "status")
		deadline := time.After(5 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			status, err := os.ReadFile(statusPath)
			if err != nil {
				t.Fatal(err)
			}
			_, state, _ := strings.Cut(string(status), "\nState:")
			state, _, _ = strings.Cut(state, "\n")
			if strings.HasPrefix(strings.TrimSpace(state), "T") {
				break
			}
			select {
			case <-tick.C:
			case <-deadline:
				t.Fatalf("holder never stopped after SIGSTOP: last state %q", strings.TrimSpace(state))
			}
		}
	}

	env2, _ := runtimeenv.New(cfg)
	_ = env2.Start(ctx) // the attach times out: an attach-failed session
	defer env2.Shutdown(ctx)
	up := newRecordingUplink()
	if err := env2.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r5End(env2, ref); err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	if took := time.Since(start); took > 3500*time.Millisecond {
		t.Fatalf("EndSession waited %v for a wedged holder", took)
	}
	// ~8-11 s on an idle machine; a loaded one (parallel runs) takes longer.
	deadline := time.Now().Add(60 * time.Second)
	for {
		ids, reports := r5ReportedIDs(up)
		if ids != nil && !ids[ref.GetSessionId()] {
			break
		}
		if n := r5Notices(up, ref.GetSessionId()); len(n) > 0 {
			t.Fatalf("ending a wedged holder failed: %v", n)
		}
		if time.Now().After(deadline) {
			t.Fatalf("session still there 60 s after EndSession: reports=%d last=%v holderAlive=%v agentAlive=%v",
				reports, ids, discovery.ProcessMatches(meta), alive(meta.AgentPID))
		}
		time.Sleep(50 * time.Millisecond)
	}
	r5WaitGone(t, "holder", meta.PID, 2*time.Second)
	r5WaitGone(t, "agent", meta.AgentPID, 2*time.Second)
}
