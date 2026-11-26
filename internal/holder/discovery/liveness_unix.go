//go:build !windows

package discovery

import (
	"errors"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
)

func ProcessStartedAt(pid int) time.Time { return proc.StartTime(pid) }

// ProcessStartID is the kernel's start record of a process: on Linux its
// start time in clock ticks since boot, which no wall-clock change moves;
// "" elsewhere, where ProcessStartedAt does not move either.
func ProcessStartID(pid int) string { return processStartID(pid) }

// processStartID is replaced in tests.
var processStartID = proc.StartID

func processMatches(pid int, want time.Time, wantID string) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if wantID != "" {
		if got := processStartID(pid); got != "" {
			return proc.SameStartID(wantID, got)
		}
	}
	if want.IsZero() {
		return true
	}
	got := ProcessStartedAt(pid)
	if got.IsZero() {
		return false
	}
	delta := got.Sub(want)
	if delta < 0 {
		delta = -delta
	}
	// ps reports elapsed time to whole seconds, so two observations of the
	// same process can differ slightly around a second boundary.
	return delta <= 2*time.Second
}
