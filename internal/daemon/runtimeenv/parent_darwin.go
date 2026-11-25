//go:build darwin

package runtimeenv

import "golang.org/x/sys/unix"

// parentPID asks the kernel (sysctl kern.proc.pid) for the parent of pid,
// or 0 if it cannot be told.
func parentPID(pid int) int {
	if pid <= 0 {
		return 0
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil || int(kp.Proc.P_pid) != pid {
		return 0
	}
	return int(kp.Eproc.Ppid)
}
