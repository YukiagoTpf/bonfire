//go:build !linux && !darwin && !windows

package herdr

import "net"

func serverProcess(net.Conn) (int, string) { return 0, "" }
