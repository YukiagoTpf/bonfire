//go:build !windows

package runtimeenv

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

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
