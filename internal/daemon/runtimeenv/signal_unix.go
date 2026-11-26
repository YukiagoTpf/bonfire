//go:build !windows

package runtimeenv

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// errUnsafeSignal is returned instead of signaling a pid that can never be a
// bonfire holder or agent. kill(-1, sig) reaches every process this user
// owns and kill(0, sig) this daemon's own process group, so a pid of 0 or 1
// reaching a group signal turns "stop one agent" into "stop everything".
var errUnsafeSignal = errors.New("runtimeenv: refusing to signal an unsafe pid")

// safePID reports whether pid may be signaled at all: never 0 or 1, never a
// negative value (a group id in disguise), never this process.
func safePID(pid int) bool {
	return pid > 1 && pid != os.Getpid()
}

// killPID sends sig to the single process pid. It refuses unsafe pids by
// itself, whatever the caller verified: the identity checks upstream are the
// first line, this is the last.
func killPID(pid int, sig syscall.Signal) error {
	if !safePID(pid) {
		return fmt.Errorf("%w: %d", errUnsafeSignal, pid)
	}
	return syscall.Kill(pid, sig)
}

// killGroup sends sig to the process group pgid. Besides the pids killPID
// refuses, it never signals this process's own group.
func killGroup(pgid int, sig syscall.Signal) error {
	if !safePID(pgid) || pgid == syscall.Getpgrp() {
		return fmt.Errorf("%w: group %d", errUnsafeSignal, pgid)
	}
	return syscall.Kill(-pgid, sig)
}

// procOS is the layer between the decisions about stopping holders and
// agents (holder_kill_unix.go) and the processes themselves: signals, the
// signal-0 probe, start identities, parents. The decisions use procs only,
// so white-box tests replace it with a scripted fake and drive EPERM,
// recycled pids, a dead leader with a live group, or a ctx ending midway
// without touching any real process.
type procOS struct {
	signal      func(pid int, sig syscall.Signal) error
	signalGroup func(pgid int, sig syscall.Signal) error
	startID     func(pid int) string
	startedAt   func(pid int) time.Time
	parent      func(pid int) int
}

var procs = procOS{
	signal:      killPID,
	signalGroup: killGroup,
	startID:     discovery.ProcessStartID,
	startedAt:   discovery.ProcessStartedAt,
	parent:      parentPID,
}
