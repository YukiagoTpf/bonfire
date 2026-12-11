package herdr

import (
	"strconv"

	"golang.org/x/sys/unix"
)

func socketPeerPID(fd int) int {
	pid, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	if err != nil {
		return 0
	}
	return pid
}

func serverStartID(pid int) string {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info.Proc.P_starttime.Sec <= 0 {
		return ""
	}
	return strconv.FormatInt(info.Proc.P_starttime.Nano(), 10)
}
