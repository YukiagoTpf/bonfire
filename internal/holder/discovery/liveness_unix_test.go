//go:build !windows

package discovery

import (
	"os"
	"testing"
	"time"
)

// On Linux ProcessStartedAt is the wall clock minus ps's elapsed time, so
// it moves when the clock is set (NTP, WSL after the host sleeps). The
// start id does not, and decides when the metadata has one.
func TestProcessMatchesByStartIDWhenTheClockMoves(t *testing.T) {
	original := processStartID
	t.Cleanup(func() { processStartID = original })
	pid := os.Getpid()
	now := ProcessStartedAt(pid)
	moved := now.Add(-time.Hour) // recorded before the clock was set an hour on

	processStartID = func(int) string { return "linux-stat:42" }
	if !processMatches(pid, moved, "linux-stat:42") {
		t.Fatal("a live holder was taken for dead after the clock moved")
	}
	if processMatches(pid, now, "linux-stat:41") {
		t.Fatal("another process on the same pid passed")
	}

	// Without a start id (macOS, or metadata from before it) the time decides.
	processStartID = func(int) string { return "" }
	if processMatches(pid, moved, "linux-stat:42") {
		t.Fatal("a start time an hour off passed without a start id")
	}
	if !processMatches(pid, now, "") {
		t.Fatal("this process did not match its own start time")
	}
}
