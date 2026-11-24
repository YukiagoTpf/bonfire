//go:build windows

package runtimeenv

import (
	"time"

	"golang.org/x/sys/windows"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// terminateVerifiedHolderProcess stops a holder process whose PID and creation
// time match meta so a recycled PID is never signaled.
func terminateVerifiedHolderProcess(meta discovery.Metadata) error {
	if !discovery.ProcessMatches(meta) {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(meta.PID))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(handle)
	if !meta.ProcessStartedAt.IsZero() {
		var created, exited, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
			return err
		}
		if !time.Unix(0, created.Nanoseconds()).Equal(meta.ProcessStartedAt) {
			return nil
		}
	}
	_ = windows.TerminateProcess(handle, 1)
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !discovery.ProcessMatches(meta) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil
}
