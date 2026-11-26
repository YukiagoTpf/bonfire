//go:build windows

package discovery

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

const stillActive = 259

var openProcessForLiveness = windows.OpenProcess

func ProcessStartedAt(pid int) time.Time {
	handle, err := openProcessForLiveness(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}
	}
	defer windows.CloseHandle(handle)
	return processStartedAt(handle)
}

// ProcessStartID is "" on Windows: ProcessStartedAt is the creation time
// the kernel recorded, which no wall-clock change moves.
func ProcessStartID(pid int) string { return "" }

func processMatches(pid int, want time.Time, _ string) bool {
	if pid <= 0 {
		return false
	}
	handle, err := openProcessForLiveness(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Like EPERM on Unix: lack of permission does not prove death. It also
		// prevents checking the creation time, so remain conservative.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if windows.GetExitCodeProcess(handle, &code) != nil || code != stillActive {
		return false
	}
	return want.IsZero() || processStartedAt(handle).Equal(want)
}

func processStartedAt(handle windows.Handle) time.Time {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return time.Time{}
	}
	return time.Unix(0, created.Nanoseconds())
}
