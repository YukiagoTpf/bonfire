//go:build linux

package proc

import (
	"os"
	"strconv"
	"time"
)

// StartTime is when a process started on Linux: the boot time from
// /proc/stat plus its start in clock ticks since boot (/proc/<pid>/stat
// field 22). ps's elapsed time is not used: it is the current uptime minus
// that start, and for a process younger than a tick the difference goes
// negative and wraps to decades. It is the zero time if that cannot be told.
func StartTime(pid int) time.Time {
	if pid <= 0 {
		return time.Time{}
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}
	}
	sys, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	t, ok := startTimeFromStat(string(stat), string(sys), userHZ)
	if !ok {
		return time.Time{}
	}
	return t
}
