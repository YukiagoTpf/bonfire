//go:build windows

package discovery

import (
	"errors"

	"golang.org/x/sys/windows"
)

const stillActive = 259

var openProcessForLiveness = windows.OpenProcess

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := openProcessForLiveness(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(handle)
	var code uint32
	return windows.GetExitCodeProcess(handle, &code) == nil && code == stillActive
}
