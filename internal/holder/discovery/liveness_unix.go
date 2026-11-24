//go:build !windows

package discovery

import (
	"errors"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
)

func ProcessStartedAt(pid int) time.Time { return proc.StartTime(pid) }

func processMatches(pid int, want time.Time) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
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
