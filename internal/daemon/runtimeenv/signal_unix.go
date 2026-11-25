//go:build !windows

package runtimeenv

import (
	"errors"
	"fmt"
	"os"
	"syscall"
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
