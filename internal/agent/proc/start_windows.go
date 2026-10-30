//go:build windows

package proc

import (
	"time"

	"golang.org/x/sys/windows"
)

// StartTime reads a process's creation time (docs/architecture.md §12.1).
// It is the zero time if that cannot be told.
func StartTime(pid int) time.Time {
	if pid <= 0 {
		return time.Time{}
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return time.Time{}
	}
	return time.Unix(0, created.Nanoseconds())
}
