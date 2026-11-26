//go:build !windows

package runtimeenv

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

// The guards are tested only with signals that do no harm if a guard is
// broken: signal 0 (a probe) for pids 0 and 1, SIGCONT for this process
// and its group. A broken guard must never be able to turn this test into
// kill(-1, SIGTERM).
func TestSignalGuardsRefuseUnsafePIDs(t *testing.T) {
	cases := []struct {
		name string
		send func() error
	}{
		{"pid 0", func() error { return killPID(0, 0) }},
		{"pid 1", func() error { return killPID(1, 0) }},
		{"negative pid", func() error { return killPID(-1, 0) }},
		{"this process", func() error { return killPID(os.Getpid(), syscall.SIGCONT) }},
		{"group 0", func() error { return killGroup(0, 0) }},
		{"group 1", func() error { return killGroup(1, 0) }},
		{"negative group", func() error { return killGroup(-1, 0) }},
		{"own group", func() error { return killGroup(syscall.Getpgrp(), syscall.SIGCONT) }},
		{"agent pid 1", func() error { return signalAgent(1, 0, true) }},
		{"agent pid 0", func() error { return signalAgent(0, 0, true) }},
	}
	for _, c := range cases {
		if err := c.send(); !errors.Is(err, errUnsafeSignal) {
			t.Errorf("%s: err = %v, want errUnsafeSignal", c.name, err)
		}
	}
}

// A recorded pid of 1 is stale, never a holder or agent: it is reported as
// recycled, so nothing is signaled and the directory can be cleaned.
func TestPID1IsNeverOurs(t *testing.T) {
	for _, what := range []string{"holder", "agent"} {
		state, err := checkProcessIdentity(procIdentity{pid: 1, startID: "x", started: time.Now()}, what)
		if state != procRecycled || err != nil {
			t.Errorf("%s pid 1: state=%v err=%v, want recycled", what, state, err)
		}
	}
}
