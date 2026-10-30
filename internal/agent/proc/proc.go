// Package proc answers questions about agent processes that herdr does not:
// when a process started.
package proc

import (
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// StartTime asks ps how long a process has run (macOS and Linux). It is the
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

// ParseEtime reads ps's elapsed time, "[[dd-]hh:]mm:ss".
func ParseEtime(s string) (time.Duration, bool) {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0, false
		}
		days, s = n, rest
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var secs int
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, false
		}
		secs = secs*60 + n
	}
	return time.Duration(days*86400+secs) * time.Second, true
}
