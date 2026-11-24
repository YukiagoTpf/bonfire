//go:build !windows

package runtimeenv

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// checkHolderProcess verifies whether meta.PID still refers to the exact holder
// process recorded in meta without ever mistaking an unverifiable process (e.g.
// missing start time or failed ps lookup) for a dead one.
func checkHolderProcess(meta discovery.Metadata) (procIdentityState, error) {
	if meta.PID <= 0 {
		return procDead, nil
	}
	err := syscall.Kill(meta.PID, 0)
	if errors.Is(err, syscall.ESRCH) {
		return procDead, nil
	}
	if errors.Is(err, syscall.EPERM) {
		return procPermDenied, fmt.Errorf("signal holder pid %d: %w", meta.PID, os.ErrPermission)
	}
	if err != nil {
		return procUnverifiable, err
	}
	if meta.ProcessStartID != "" {
		if gotID := discovery.ProcessStartID(meta.PID); gotID != "" {
			if gotID == meta.ProcessStartID {
				return procMatched, nil
			}
			return procRecycled, nil
		}
	}
	// R4 #12: never match or signal a process when metadata has no start identity.
	if meta.ProcessStartedAt.IsZero() {
		return procUnverifiable, errors.New("missing holder process start time")
	}
	got := discovery.ProcessStartedAt(meta.PID)
	if got.IsZero() {
		if errors.Is(syscall.Kill(meta.PID, 0), syscall.ESRCH) {
			return procDead, nil
		}
		return procUnverifiable, errors.New("unable to verify holder process start time")
	}
	delta := got.Sub(meta.ProcessStartedAt)
	if delta < 0 {
		delta = -delta
	}
	if delta <= 2*time.Second {
		return procMatched, nil
	}
	return procRecycled, nil
}

// terminateVerifiedHolderProcess stops a holder process whose PID and start
// identity match meta, stopping any Linux systemd user scope first, sending
// SIGTERM (so bonfire-holder kills its agent process group cleanly), and
// escalating to SIGKILL if needed. Never signals a recycled or unverifiable PID.
func terminateVerifiedHolderProcess(meta discovery.Metadata) error {
	stopHolderSystemdScope(meta.HolderID)
	state, err := checkHolderProcess(meta)
	switch state {
	case procDead, procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	if err := syscall.Kill(meta.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("sigterm holder pid %d: %w", meta.PID, os.ErrPermission)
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
		time.Sleep(25 * time.Millisecond)
	}
	state, err = checkHolderProcess(meta)
	if state == procDead || state == procRecycled {
		return nil
	}
	if state != procMatched {
		return err
	}
	if err := syscall.Kill(meta.PID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("sigkill holder pid %d: %w", meta.PID, os.ErrPermission)
		}
		return err
	}
	killDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(killDeadline) {
		state, err = checkHolderProcess(meta)
		if state == procDead || state == procRecycled {
			return nil
		}
		if state == procPermDenied || state == procUnverifiable {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil
}

func agentGroupGone(agentPID int) (gone bool, permErr error) {
	pidErr := syscall.Kill(agentPID, 0)
	pgidErr := syscall.Kill(-agentPID, 0)
	if errors.Is(pidErr, syscall.EPERM) || errors.Is(pgidErr, syscall.EPERM) {
		return false, fmt.Errorf("signal agent pid %d: %w", agentPID, os.ErrPermission)
	}
	return errors.Is(pidErr, syscall.ESRCH) && errors.Is(pgidErr, syscall.ESRCH), nil
}

// ensureAgentStopped verifies and terminates meta.AgentPID's process group when
// a wedged holder had to be SIGKILLed and left its Setpgid agent running (R4 #3).
func ensureAgentStopped(meta discovery.Metadata) error {
	if meta.AgentPID <= 0 {
		return nil
	}
	if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
		return permErr
	} else if gone {
		return nil
	}

	stopHolderSystemdScope(meta.HolderID)
	if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
		return permErr
	} else if gone {
		return nil
	}

	pidErr := syscall.Kill(meta.AgentPID, 0)
	pgidErr := syscall.Kill(-meta.AgentPID, 0)
	if errors.Is(pidErr, syscall.ESRCH) {
		// Give any exiting descendants in the process group a brief moment to settle.
		deadline := time.Now().Add(200 * time.Millisecond)
		for time.Now().Before(deadline) {
			if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
				return permErr
			} else if gone {
				return nil
			}
			time.Sleep(20 * time.Millisecond)
		}
		if errors.Is(syscall.Kill(-meta.AgentPID, 0), syscall.ESRCH) {
			return nil
		}
		return fmt.Errorf("runtimeenv: cannot verify orphaned agent process group %d after leader exited", meta.AgentPID)
	}
	if errors.Is(pidErr, syscall.EPERM) || errors.Is(pgidErr, syscall.EPERM) {
		return fmt.Errorf("signal agent pid %d: %w", meta.AgentPID, os.ErrPermission)
	}
	if pidErr != nil {
		return pidErr
	}

	// Confirm AgentPID is the process group leader (bonfire-holder spawns agents with Setpgid=true).
	pgid, pgErr := syscall.Getpgid(meta.AgentPID)
	if errors.Is(pgErr, syscall.ESRCH) {
		if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
			return permErr
		} else if gone {
			return nil
		}
		return fmt.Errorf("runtimeenv: agent process group %d still active after leader exited", meta.AgentPID)
	}
	if pgErr != nil {
		return fmt.Errorf("runtimeenv: verify agent pgid %d: %w", meta.AgentPID, pgErr)
	}
	if pgid != meta.AgentPID {
		if errors.Is(syscall.Kill(-meta.AgentPID, 0), syscall.ESRCH) {
			// PID was recycled by a non-leader process and the old agent process group is gone.
			return nil
		}
		return fmt.Errorf("runtimeenv: agent pid %d is not a process group leader (pgid=%d)", meta.AgentPID, pgid)
	}

	// Confirm the agent process started no earlier than the holder (allowing 2s ps rounding).
	holderStart := meta.ProcessStartedAt
	if holderStart.IsZero() {
		holderStart = meta.StartedAt
	}
	if holderStart.IsZero() {
		return fmt.Errorf("runtimeenv: missing holder start time; cannot verify agent pid %d", meta.AgentPID)
	}
	agentStart := discovery.ProcessStartedAt(meta.AgentPID)
	if agentStart.IsZero() {
		if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
			return permErr
		} else if gone {
			return nil
		}
		return fmt.Errorf("runtimeenv: unable to verify agent pid %d start time", meta.AgentPID)
	}
	if agentStart.Before(holderStart.Add(-2 * time.Second)) {
		return fmt.Errorf("runtimeenv: agent pid %d predates holder; refusing to signal", meta.AgentPID)
	}

	if err := syscall.Kill(-meta.AgentPID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("sigterm agent pgid %d: %w", meta.AgentPID, os.ErrPermission)
		}
		return err
	}
	termDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(termDeadline) {
		if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
			return permErr
		} else if gone {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}

	if err := syscall.Kill(-meta.AgentPID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("sigkill agent pgid %d: %w", meta.AgentPID, os.ErrPermission)
		}
		return err
	}
	_ = syscall.Kill(meta.AgentPID, syscall.SIGKILL)
	killDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(killDeadline) {
		if gone, permErr := agentGroupGone(meta.AgentPID); permErr != nil {
			return permErr
		} else if gone {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("runtimeenv: agent process group %d did not exit", meta.AgentPID)
}

func checkAgentAliveError(meta discovery.Metadata) error {
	if meta.AgentPID <= 0 {
		return nil
	}
	gone, permErr := agentGroupGone(meta.AgentPID)
	if permErr != nil {
		return permErr
	}
	if gone {
		return nil
	}
	if pgid, err := syscall.Getpgid(meta.AgentPID); err == nil && pgid != meta.AgentPID && errors.Is(syscall.Kill(-meta.AgentPID, 0), syscall.ESRCH) {
		return nil
	}
	return fmt.Errorf("runtimeenv: agent process group %d is still alive", meta.AgentPID)
}
