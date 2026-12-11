package herdr

import (
	"net"
	"strconv"

	"golang.org/x/sys/windows"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
)

func serverProcess(conn net.Conn) (int, string) {
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return 0, ""
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(pipe.Fd()), &pid); err != nil || pid <= 1 {
		return 0, ""
	}
	start := proc.StartTime(int(pid))
	if start.IsZero() {
		return 0, ""
	}
	return int(pid), strconv.FormatInt(start.UnixNano(), 10)
}
