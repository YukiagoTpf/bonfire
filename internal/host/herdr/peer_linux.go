package herdr

import (
	"golang.org/x/sys/unix"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
)

func socketPeerPID(fd int) int {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0
	}
	return int(cred.Pid)
}

func serverStartID(pid int) string { return proc.StartID(pid) }
