//go:build !windows

package runtimeenv

import (
	"errors"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// terminateVerifiedHolderProcess stops a holder process whose PID and start
// identity match meta, sending SIGTERM first (so bonfire-holder kills its
// managed agent process group cleanly) and escalating to SIGKILL if needed.
func terminateVerifiedHolderProcess(meta discovery.Metadata) error {
	if !discovery.ProcessMatches(meta) {
		return nil
	}
	if err := syscall.Kill(meta.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !discovery.ProcessMatches(meta) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !discovery.ProcessMatches(meta) {
		return nil
	}
	if err := syscall.Kill(meta.PID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	killDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(killDeadline) {
		if !discovery.ProcessMatches(meta) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil
}
