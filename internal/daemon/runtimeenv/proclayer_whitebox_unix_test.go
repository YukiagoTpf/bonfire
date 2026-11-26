//go:build !windows

package runtimeenv

// White-box tests of the decisions about stopping holders and agents, on a
// scripted process layer (procs): no real process is probed or signaled.
// Every pid here is made up, and the fake refuses pid <= 1 like the real
// guards.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

type fakeSig struct {
	pid   int
	group bool
	sig   syscall.Signal
}

type fakeProcs struct {
	mu      sync.Mutex
	alive   map[int]bool
	groups  map[int]bool
	denied  map[int]bool
	startID func(pid int) string
	started map[int]time.Time
	parents map[int]int
	sent    []fakeSig
	// onSignal runs for every real signal (not the 0 probe), after it is
	// recorded, with mu held.
	onSignal func(f *fakeProcs, s fakeSig)
}

func newFakeProcs(t *testing.T) *fakeProcs {
	f := &fakeProcs{alive: map[int]bool{}, groups: map[int]bool{}, denied: map[int]bool{},
		started: map[int]time.Time{}, parents: map[int]int{}}
	saved := procs
	procs = procOS{
		signal:      func(pid int, sig syscall.Signal) error { return f.signal(pid, false, sig) },
		signalGroup: func(pgid int, sig syscall.Signal) error { return f.signal(pgid, true, sig) },
		startID: func(pid int) string {
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.alive[pid] || f.startID == nil {
				return ""
			}
			return f.startID(pid)
		},
		startedAt: func(pid int) time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.alive[pid] {
				return time.Time{}
			}
			return f.started[pid]
		},
		parent: func(pid int) int {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.parents[pid]
		},
	}
	t.Cleanup(func() { procs = saved })
	return f
}

func (f *fakeProcs) signal(pid int, group bool, sig syscall.Signal) error {
	if pid <= 1 {
		return errUnsafeSignal
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s := fakeSig{pid: pid, group: group, sig: sig}
	f.sent = append(f.sent, s)
	exists := f.alive[pid]
	if group {
		exists = f.groups[pid]
	}
	if !exists {
		return syscall.ESRCH
	}
	if f.denied[pid] {
		return syscall.EPERM
	}
	if sig != 0 && f.onSignal != nil {
		f.onSignal(f, s)
	}
	return nil
}

func (f *fakeProcs) signals() []fakeSig {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeSig
	for _, s := range f.sent {
		if s.sig != 0 {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeProcs) sentCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func shortAgentWaits(t *testing.T, term, kill time.Duration) {
	oldT, oldK := agentTermWait, agentKillWait
	agentTermWait, agentKillWait = term, kill
	t.Cleanup(func() { agentTermWait, agentKillWait = oldT, oldK })
}

// R5 #4 (mutant #4): a pid this user may not signal is "no permission" only
// while its start record still matches; another start is a recycled pid.
func TestProcEPERMComparesIdentity(t *testing.T) {
	f := newFakeProcs(t)
	f.alive[4242], f.denied[4242] = true, true
	f.startID = func(int) string { return "linux-stat:b:2" }
	state, err := checkProcessIdentity(procIdentity{pid: 4242, startID: "linux-stat:b:1"}, "agent")
	if state != procRecycled || err != nil {
		t.Fatalf("another user's process on a recorded pid: %v %v, want recycled", state, err)
	}
	state, err = checkProcessIdentity(procIdentity{pid: 4242, startID: "linux-stat:b:2"}, "agent")
	if state != procPermDenied || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("our process we may not signal: %v %v, want permission denied", state, err)
	}
	if len(f.signals()) != 0 {
		t.Fatalf("signals %v", f.signals())
	}
}

// R6 low 1: a record naming this daemon's own pid is stale.
func TestProcOwnPIDIsRecycled(t *testing.T) {
	f := newFakeProcs(t)
	if state, err := checkProcessIdentity(procIdentity{pid: os.Getpid(), startID: "x"}, "holder"); state != procRecycled || err != nil {
		t.Fatalf("own pid: %v %v", state, err)
	}
	if f.sentCount() != 0 {
		t.Fatal("probed our own pid")
	}
}

// Mutant #8: the legacy agent is named only if the process on its pid is
// the same before and after the parent check.
func TestProcLegacyAgentRereadsAfterParentCheck(t *testing.T) {
	f := newFakeProcs(t)
	f.alive[100], f.alive[200] = true, true
	f.parents[200] = 100
	calls := 0
	f.startID = func(pid int) string {
		if pid != 200 {
			return "h"
		}
		calls++
		if calls == 1 {
			return "linux-stat:b:7"
		}
		return "linux-stat:b:8" // the pid changed hands during the check
	}
	if id := legacyAgentIdentity(discovery.Metadata{PID: 100, AgentPID: 200}); id.known() {
		t.Fatalf("named %+v though the process changed during the parent check", id)
	}
	calls = 0
	f.startID = func(int) string { return "linux-stat:b:7" }
	if id := legacyAgentIdentity(discovery.Metadata{PID: 100, AgentPID: 200}); !id.known() || id.pid != 200 {
		t.Fatalf("stable child of the holder not named: %+v", id)
	}
}

// Mutant #14: the agent's group gets the signal, not only the leader.
func TestProcAgentGroupIsSignaled(t *testing.T) {
	f := newFakeProcs(t)
	shortAgentWaits(t, 300*time.Millisecond, 300*time.Millisecond)
	f.alive[300], f.groups[300] = true, true
	f.startID = func(int) string { return "linux-stat:b:3" }
	f.onSignal = func(f *fakeProcs, s fakeSig) {
		if s.group && s.sig == syscall.SIGTERM {
			f.alive[300], f.groups[300] = false, false
		}
	}
	if err := ensureAgentStopped(context.Background(), "h", procIdentity{pid: 300, startID: "linux-stat:b:3"}); err != nil {
		t.Fatal(err)
	}
	got := f.signals()
	if len(got) == 0 || got[0] != (fakeSig{pid: 300, group: true, sig: syscall.SIGTERM}) {
		t.Fatalf("signals %v, want SIGTERM to group 300 first", got)
	}
}

// Mutant #13 and R6 low 2: the leader exits on SIGTERM but its group
// stays; the wait keeps going and SIGKILL goes to the group, never again
// to the dead leader's pid.
func TestProcDeadLeaderLiveGroupGetsSIGKILL(t *testing.T) {
	f := newFakeProcs(t)
	shortAgentWaits(t, 100*time.Millisecond, 300*time.Millisecond)
	f.alive[300], f.groups[300] = true, true
	f.startID = func(int) string { return "linux-stat:b:3" }
	f.onSignal = func(f *fakeProcs, s fakeSig) {
		switch s.sig {
		case syscall.SIGTERM:
			f.alive[300] = false // the leader goes, its children stay
		case syscall.SIGKILL:
			if s.group {
				f.groups[300] = false
			}
		}
	}
	if err := ensureAgentStopped(context.Background(), "h", procIdentity{pid: 300, startID: "linux-stat:b:3"}); err != nil {
		t.Fatal(err)
	}
	var kills []fakeSig
	for _, s := range f.signals() {
		if s.sig == syscall.SIGKILL {
			kills = append(kills, s)
		}
	}
	if len(kills) != 1 || !kills[0].group {
		t.Fatalf("SIGKILLs %v, want one to group 300 only", kills)
	}
}

// Low 2: when the group emptied by the time of the escalation, nothing is
// signaled.
func TestProcNoSIGKILLForEmptiedGroup(t *testing.T) {
	f := newFakeProcs(t)
	shortAgentWaits(t, 0, 0)
	f.alive[300], f.groups[300] = true, true
	f.startID = func(int) string { return "linux-stat:b:3" }
	probes := 0
	f.onSignal = func(f *fakeProcs, s fakeSig) {
		if s.sig == syscall.SIGTERM {
			f.alive[300] = false
		}
	}
	// The group empties after the wait's first poll.
	saved := procs.signalGroup
	procs.signalGroup = func(pgid int, sig syscall.Signal) error {
		if sig == 0 {
			probes++
			if probes > 1 {
				f.mu.Lock()
				f.groups[300] = false
				f.mu.Unlock()
			}
		}
		return saved(pgid, sig)
	}
	if err := ensureAgentStopped(context.Background(), "h", procIdentity{pid: 300, startID: "linux-stat:b:3"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.signals() {
		if s.sig == syscall.SIGKILL {
			t.Fatalf("SIGKILL %v to a group that had emptied", s)
		}
	}
}

// Mutant #12: a leader whose pid changed hands while SIGTERM was pending is
// not escalated to SIGKILL.
func TestProcNoSIGKILLAfterPIDRecycled(t *testing.T) {
	f := newFakeProcs(t)
	shortAgentWaits(t, 0, 0)
	f.alive[300], f.groups[300] = true, true
	termSent := false
	polls := 0
	f.startID = func(int) string {
		if termSent {
			polls++
			if polls > 1 {
				return "linux-stat:b:4" // someone else's now
			}
		}
		return "linux-stat:b:3"
	}
	f.onSignal = func(f *fakeProcs, s fakeSig) {
		if s.sig == syscall.SIGTERM {
			termSent = true
		}
	}
	if err := ensureAgentStopped(context.Background(), "h", procIdentity{pid: 300, startID: "linux-stat:b:3"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.signals() {
		if s.sig == syscall.SIGKILL {
			t.Fatalf("SIGKILL %v after the pid was recycled", s)
		}
	}
}

// Mutant #18: a ctx that ends while the holder ignores SIGTERM stops the
// escalation: no SIGKILL.
func TestProcTerminateHolderStopsWhenCtxEnds(t *testing.T) {
	f := newFakeProcs(t)
	started := time.Unix(1_760_000_000, 0)
	f.alive[500], f.started[500] = true, started
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.onSignal = func(_ *fakeProcs, s fakeSig) {
		if s.sig == syscall.SIGTERM {
			cancel() // the caller gives up while the holder ignores SIGTERM
		}
	}
	err := terminateVerifiedHolderProcess(ctx, discovery.Metadata{HolderID: "h-none", PID: 500, ProcessStartedAt: started})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want canceled", err)
	}
	for _, s := range f.signals() {
		if s.sig == syscall.SIGKILL {
			t.Fatal("SIGKILL after ctx ended")
		}
	}
}

// Mutant #19: once terminate returns with ctx ended, StopHolder gives up
// without probing the holder again.
func TestProcStopHolderStopsAfterTerminateWhenCtxEnds(t *testing.T) {
	f := newFakeProcs(t)
	home := t.TempDir()
	id := "77777777777777777777777777777777"
	dir := filepath.Join(home, "sessions", "s_wb__"+id)
	started := time.Unix(1_760_000_000, 0)
	if err := discovery.Write(discovery.Path(dir), discovery.Metadata{
		HolderID: id, PID: 500, ProcessStartedAt: started, StartedAt: started,
		Socket: filepath.Join(dir, "nope.sock"), ProtocolVersion: 1, Status: discovery.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	f.alive[500], f.started[500] = true, started
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var atTerminate int
	orig := terminateHolderFunc
	terminateHolderFunc = func(context.Context, discovery.Metadata) error {
		atTerminate = f.sentCount()
		cancel()
		return nil
	}
	t.Cleanup(func() { terminateHolderFunc = orig })
	mgr := NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
	err := mgr.StopHolder(ctx, id, true)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want interrupted", err)
	}
	if n := f.sentCount(); n != atTerminate {
		t.Fatalf("probed or signaled the holder %d more times after ctx ended", n-atTerminate)
	}
	if _, serr := os.Stat(dir); serr != nil {
		t.Fatal("directory removed though StopHolder gave up")
	}
}
