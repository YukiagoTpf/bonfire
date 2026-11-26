//go:build linux

package runtimeenv

import (
	"errors"

	"golang.org/x/sys/unix"
)

// BeforeReap waits for the child to exit without reaping it (WNOWAIT) and
// then ends what is left of its process group: children it left behind in
// the group would otherwise outlive the stream. The unreaped child keeps
// its pid, and so the group id, from being handed to another process, so
// the group signal (through killGroup's guards) reaches only the stream's
// own processes.
func (p *unixExecProcess) BeforeReap() {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, p.pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return // not our child, or already reaped: nothing is sure
		}
		break
	}
	_ = p.KillGroup()
}
