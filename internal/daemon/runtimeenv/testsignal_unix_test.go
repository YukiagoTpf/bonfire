//go:build !windows

package runtimeenv

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// The only place in this package's tests that sends a signal
// (RULES: TestOnlyTestSignalHelperSignals enforces it). A test that reads a
// pid from a file it failed to load gets 0, and kill(0) or kill(-0) reaches
// the test's own process group; a pid recorded earlier may since belong to
// another process. So every signal here goes only to a process this test
// binary started: never pid 0 or 1, never this process or its group, and,
// for anything but the harmless signal 0, only to a process (or the group
// of a leader) that started after the test binary did.

// testBinaryStarted is when this test binary started; processes the tests
// start come later.
var testBinaryStarted = time.Now()

// errTestSignalRefused is returned instead of signaling a process the
// tests did not start.
var errTestSignalRefused = fmt.Errorf("runtimeenv test: refusing to signal a process this test did not start")

func checkTestSignalTarget(t testing.TB, pid int, group bool, sig syscall.Signal) error {
	refuse := func(why string) error {
		if t != nil {
			t.Logf("not sending signal %d to %s %d: %s", sig, map[bool]string{true: "group", false: "pid"}[group], pid, why)
		}
		return fmt.Errorf("%w: %d (%s)", errTestSignalRefused, pid, why)
	}
	if pid <= 1 {
		return refuse("pid 0 and 1 reach whole groups or init")
	}
	if pid == os.Getpid() {
		return refuse("this test process")
	}
	if group && pid == syscall.Getpgrp() {
		return refuse("the test's own process group")
	}
	if sig == 0 && !group {
		return nil // only asks whether the process exists
	}
	started := discovery.ProcessStartedAt(pid)
	if started.IsZero() {
		// Gone, or nothing to compare: a group whose leader is gone cannot
		// be told apart from a recycled one.
		return syscall.ESRCH
	}
	// ps reports whole seconds on macOS: allow for rounding.
	if started.Before(testBinaryStarted.Add(-2 * time.Second)) {
		return refuse("started before this test binary")
	}
	return nil
}

// SignalTestProcess sends sig to pid, a process the test started.
func SignalTestProcess(t testing.TB, pid int, sig syscall.Signal) error {
	if err := checkTestSignalTarget(t, pid, false, sig); err != nil {
		return err
	}
	return syscall.Kill(pid, sig)
}

// SignalTestGroup sends sig to the process group led by pgid, a process the
// test started that is still alive.
func SignalTestGroup(t testing.TB, pgid int, sig syscall.Signal) error {
	if err := checkTestSignalTarget(t, pgid, true, sig); err != nil {
		return err
	}
	return syscall.Kill(-pgid, sig)
}

// recordedIdentity compares pid's start record now with the one holder.json
// recorded for it. known is false when nothing was recorded (an older
// holder, or the agent's record not written yet); the time check of
// checkTestSignalTarget is all there is then.
func recordedIdentity(pid int, startID string, startedAt time.Time) (same, known bool) {
	if startID != "" {
		if got := discovery.ProcessStartID(pid); got != "" {
			return proc.SameStartID(startID, got), true
		}
	}
	if startedAt.IsZero() {
		return false, false
	}
	got := discovery.ProcessStartedAt(pid)
	if got.IsZero() {
		return false, true
	}
	d := got.Sub(startedAt)
	if d < 0 {
		d = -d
	}
	return d <= 2*time.Second, true // ps reports whole seconds on macOS
}

// checkRecorded refuses a pid from holder.json that no longer is the
// process recorded there: the pid may have been handed to another one.
func checkRecorded(t testing.TB, what string, pid int, startID string, startedAt time.Time, sig syscall.Signal) error {
	same, known := recordedIdentity(pid, startID, startedAt)
	if !known || same {
		return nil
	}
	if sig == 0 {
		return syscall.ESRCH // not the process recorded: that one is gone
	}
	if t != nil {
		t.Logf("not sending signal %d to %s %d: not the process holder.json recorded", sig, what, pid)
	}
	return fmt.Errorf("%w: %d (%s is another process now)", errTestSignalRefused, pid, what)
}

// SignalTestRecorded sends sig to pid only while it is still the process
// whose start record (startID, startedAt) the test took earlier.
func SignalTestRecorded(t testing.TB, pid int, startID string, startedAt time.Time, sig syscall.Signal) error {
	if err := checkRecorded(t, "process", pid, startID, startedAt, sig); err != nil {
		return err
	}
	return SignalTestProcess(t, pid, sig)
}

// SignalTestHolder sends sig to the holder holder.json describes, only
// while meta.PID is still that holder (its recorded start identity).
func SignalTestHolder(t testing.TB, meta discovery.Metadata, sig syscall.Signal) error {
	if err := checkRecorded(t, "holder", meta.PID, meta.ProcessStartID, meta.ProcessStartedAt, sig); err != nil {
		return err
	}
	return SignalTestProcess(t, meta.PID, sig)
}

// SignalTestAgent sends sig to the agent holder.json describes (its
// process group with group), only while meta.AgentPID is still that agent.
func SignalTestAgent(t testing.TB, meta discovery.Metadata, group bool, sig syscall.Signal) error {
	if err := checkRecorded(t, "agent", meta.AgentPID, meta.AgentProcessStartID, meta.AgentProcessStartedAt, sig); err != nil {
		return err
	}
	if group {
		return SignalTestGroup(t, meta.AgentPID, sig)
	}
	return SignalTestProcess(t, meta.AgentPID, sig)
}

func TestSignalTestHelperChecksTheRecordedIdentity(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	started := discovery.ProcessStartedAt(pid)
	id := discovery.ProcessStartID(pid)
	meta := discovery.Metadata{PID: pid, ProcessStartedAt: started, ProcessStartID: id,
		AgentPID: pid, AgentProcessStartedAt: started, AgentProcessStartID: id}
	if err := SignalTestHolder(t, meta, syscall.SIGCONT); err != nil {
		t.Fatalf("refused the recorded holder: %v", err)
	}
	if err := SignalTestAgent(t, meta, false, syscall.SIGCONT); err != nil {
		t.Fatalf("refused the recorded agent: %v", err)
	}
	// The pid now belongs to another process: recorded an hour earlier.
	old := started.Add(-time.Hour)
	stale := discovery.Metadata{PID: pid, ProcessStartedAt: old, AgentPID: pid, AgentProcessStartedAt: old}
	if id != "" {
		stale.ProcessStartID = id + "0"
		stale.AgentProcessStartID = id + "0"
	}
	if err := SignalTestHolder(t, stale, syscall.SIGCONT); err == nil {
		t.Error("signaled a holder pid that is another process now")
	}
	if err := SignalTestAgent(t, stale, true, syscall.SIGCONT); err == nil {
		t.Error("signaled an agent group whose leader is another process now")
	}
	if err := SignalTestAgent(t, stale, false, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("probe of a recycled agent pid: %v, want ESRCH", err)
	}
}

func TestSignalTestHelperRefusesUnsafeTargets(t *testing.T) {
	for _, pid := range []int{-1, 0, 1, os.Getpid()} {
		if err := SignalTestProcess(t, pid, syscall.SIGCONT); err == nil {
			t.Errorf("signaled pid %d", pid)
		}
		if err := SignalTestGroup(t, pid, syscall.SIGCONT); err == nil {
			t.Errorf("signaled group %d", pid)
		}
	}
	if err := SignalTestGroup(t, syscall.Getpgrp(), syscall.SIGCONT); err == nil {
		t.Error("signaled the test's own group")
	}
	// A process older than the test binary is not the test's to signal: a
	// child of ours stands in for it with the binary's start moved later.
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if err := SignalTestProcess(t, cmd.Process.Pid, syscall.SIGCONT); err != nil {
		t.Fatalf("refused the test's own child: %v", err)
	}
	saved := testBinaryStarted
	testBinaryStarted = time.Now().Add(time.Minute)
	defer func() { testBinaryStarted = saved }()
	if err := SignalTestProcess(t, cmd.Process.Pid, syscall.SIGCONT); err == nil {
		t.Error("signaled a process older than the test")
	}
	if err := SignalTestGroup(t, cmd.Process.Pid, syscall.SIGCONT); err == nil {
		t.Error("signaled the group of a process older than the test")
	}
}
