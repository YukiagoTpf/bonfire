//go:build linux || darwin

package herdr

import "net"

func serverProcess(conn net.Conn) (int, string) {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, ""
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return 0, ""
	}
	var pid int
	if err := raw.Control(func(fd uintptr) { pid = socketPeerPID(int(fd)) }); err != nil || pid <= 1 {
		return 0, ""
	}
	return pid, serverStartID(pid)
}
