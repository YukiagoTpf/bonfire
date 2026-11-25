//go:build windows

package runtimeenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

const winStillActive = 259

// checkHolderProcess verifies meta.PID on Windows, treating ERROR_ACCESS_DENIED
// as procPermDenied (never retrying indefinitely) and missing start time as
// procUnverifiable (never signaling an unverified PID, R4 #12).
func checkHolderProcess(meta discovery.Metadata) (procIdentityState, error) {
	if meta.PID <= 0 {
		return procDead, nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(meta.PID))
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return procPermDenied, fmt.Errorf("open holder pid %d: %w", meta.PID, os.ErrPermission)
		}
		return procDead, nil
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if windows.GetExitCodeProcess(handle, &code) != nil || code != winStillActive {
		return procDead, nil
	}
	if meta.ProcessStartedAt.IsZero() {
		return procUnverifiable, errors.New("missing holder process start time")
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return procUnverifiable, err
	}
	if !time.Unix(0, created.Nanoseconds()).Equal(meta.ProcessStartedAt) {
		return procRecycled, nil
	}
	return procMatched, nil
}

// terminateVerifiedHolderProcess stops a holder process whose PID and creation
// time match meta so a recycled PID is never signaled; it stops waiting
// when ctx is done.
func terminateVerifiedHolderProcess(ctx context.Context, meta discovery.Metadata) error {
	state, err := checkHolderProcess(meta)
	switch state {
	case procDead, procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(meta.PID))
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return fmt.Errorf("open holder pid %d for terminate: %w", meta.PID, os.ErrPermission)
		}
		return nil
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return err
	}
	if !time.Unix(0, created.Nanoseconds()).Equal(meta.ProcessStartedAt) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := windows.TerminateProcess(handle, 1); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return fmt.Errorf("terminate holder pid %d: %w", meta.PID, os.ErrPermission)
		}
		return err
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		state, err = checkHolderProcess(meta)
		if state == procDead || state == procRecycled {
			return nil
		}
		if state == procPermDenied || state == procUnverifiable {
			return err
		}
		t := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// Windows holders run their agent inside a Job Object with KILL_ON_JOB_CLOSE,
// so terminating the holder automatically tears down the agent process tree;
// the daemon never signals the agent itself.
func ensureAgentStopped(context.Context, string, procIdentity) error { return nil }
func checkAgentAliveError(procIdentity) error                        { return nil }
func legacyAgentIdentity(discovery.Metadata) procIdentity            { return procIdentity{} }
