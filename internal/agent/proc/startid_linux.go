//go:build linux

package proc

import (
	"os"
	"strconv"
)

// StartID is the kernel's record of when a process started, to tell it
// from a later process with the same pid: on Linux its start time in clock
// ticks since boot (/proc/<pid>/stat field 22). Unlike StartTime, which
// subtracts ps's elapsed time from the wall clock, it does not move when
// the wall clock is set (NTP, WSL after the host sleeps). "" if it cannot
// be read.
func StartID(pid int) string {
	if pid <= 0 {
		return ""
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	ticks, ok := parseStatStartTime(string(b))
	if !ok {
		return ""
	}
	return "linux-stat:" + strconv.FormatUint(ticks, 10)
}
