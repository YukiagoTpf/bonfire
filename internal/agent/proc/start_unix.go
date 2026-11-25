//go:build !windows && !linux

package proc

import (
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// StartTime asks ps how long a process has run (macOS and other Unix). It is the
// zero time if that cannot be told.
func StartTime(pid int) time.Time {
	if pid <= 0 {
		return time.Time{}
	}
	out, err := exec.Command("ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return time.Time{}
	}
	d, ok := ParseEtime(strings.TrimSpace(string(out)))
	if !ok {
		return time.Time{}
	}
	return time.Now().Add(-d)
}
