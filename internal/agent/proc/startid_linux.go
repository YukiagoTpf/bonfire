//go:build linux

package proc

import (
	"os"
	"strconv"
	"strings"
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
	// Start ticks count from boot, so a record from before a reboot could
	// name a new process with the same pid and ticks: the boot id tells the
	// boots apart. Without it the id is the ticks alone, as before.
	return formatStartID(bootID(), ticks)
}

// bootID is this boot's random id, "" if it cannot be read.
func bootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
