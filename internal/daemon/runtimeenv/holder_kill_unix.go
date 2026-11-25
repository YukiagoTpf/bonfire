//go:build !windows

package runtimeenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// agentTermWait and agentKillWait are how long ensureAgentStopped waits for
// the agent's group to go after SIGTERM and after SIGKILL.
var (
	agentTermWait = time.Second
	agentKillWait = time.Second
)

// startTimeSlack is how far two readings of one process's start time may
// differ: ps reports elapsed time in whole seconds.
const startTimeSlack = 2 * time.Second

// checkProcessIdentity reports whether id.pid still names the process id
// was taken from (what is "holder" or "agent", for errors). It never
// mistakes a process it cannot verify (no start record, ps failing) for a
// dead one. A pid it may not signal (another user's) is procPermDenied only
// while its start record still matches or cannot be read; one whose start
// record differs belongs to someone else now and counts as recycled (R5 #4).
func checkProcessIdentity(id procIdentity, what string) (procIdentityState, error) {
	if id.pid <= 0 {
		return procDead, nil
	}
	if id.pid == 1 || id.pid == os.Getpid() {
		// init is never a holder or an agent, and neither is this daemon: a
		// record naming either is stale, from before a reboot (R6 low 1).
		return procRecycled, nil
	}
	sigErr := procs.signal(id.pid, 0)
	if errors.Is(sigErr, syscall.ESRCH) {
		return procDead, nil
	}
	permDenied := errors.Is(sigErr, syscall.EPERM)
	if sigErr != nil && !permDenied {
		return procUnverifiable, sigErr
	}
	state, err := compareStartIdentity(id, what)
	if permDenied && (state == procMatched || state == procUnverifiable) {
		return procPermDenied, fmt.Errorf("signal %s pid %d: %w", what, id.pid, os.ErrPermission)
	}
	return state, err
}

// compareStartIdentity compares the start record of the live process on
// id.pid with id: the kernel start id where both have one (Linux), else
// the start time within startTimeSlack.
func compareStartIdentity(id procIdentity, what string) (procIdentityState, error) {
	if id.startID != "" {
		if got := procs.startID(id.pid); got != "" {
			if proc.SameStartID(id.startID, got) {
				return procMatched, nil
			}
			return procRecycled, nil
		}
	}
	// R4 #12: never match or signal a process when there is no start record.
	if id.started.IsZero() {
		return procUnverifiable, fmt.Errorf("missing %s process start time", what)
	}
	got := procs.startedAt(id.pid)
	if got.IsZero() {
		if errors.Is(procs.signal(id.pid, 0), syscall.ESRCH) {
			return procDead, nil
		}
		return procUnverifiable, fmt.Errorf("unable to verify %s process start time", what)
	}
	if absDuration(got.Sub(id.started)) <= startTimeSlack {
		return procMatched, nil
	}
	return procRecycled, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// checkHolderProcess verifies whether meta.PID still refers to the exact holder
// process recorded in meta without ever mistaking an unverifiable process (e.g.
// missing start time or failed ps lookup) for a dead one.
func checkHolderProcess(meta discovery.Metadata) (procIdentityState, error) {
	return checkProcessIdentity(holderIdentity(meta), "holder")
}

// startIdentityOf reads the start record of the process on pid now.
func startIdentityOf(pid int) procIdentity {
	if pid <= 0 {
		return procIdentity{}
	}
	return procIdentity{pid: pid, startID: procs.startID(pid), started: procs.startedAt(pid)}
}

// legacyAgentIdentity names the agent of a holder.json written before
// holders recorded the agent's start (R5 #1), while that holder is alive
// and verified and about to be killed. The process on meta.AgentPID is the
// agent only if the holder is its parent: a holder starts no other child
// once holder.json is written. Its start record is read before and after
// the parent, so the parent check is about that one process. The zero
// procIdentity means it cannot be told, and nothing is signaled.
func legacyAgentIdentity(meta discovery.Metadata) procIdentity {
	if meta.AgentPID <= 0 || meta.PID <= 0 {
		return procIdentity{}
	}
	before := startIdentityOf(meta.AgentPID)
	if !before.known() {
		return procIdentity{}
	}
	if procs.parent(meta.AgentPID) != meta.PID {
		return procIdentity{}
	}
	after := startIdentityOf(meta.AgentPID)
	if before.startID != "" {
		if !proc.SameStartID(before.startID, after.startID) {
			return procIdentity{}
		}
	} else if after.started.IsZero() || absDuration(after.started.Sub(before.started)) > startTimeSlack {
		return procIdentity{}
	}
	return before
}

// terminateVerifiedHolderProcess stops a holder process whose PID and start
// identity match meta, stopping any Linux systemd user scope first, sending
// SIGTERM (so bonfire-holder kills its agent process group cleanly), and
// escalating to SIGKILL if needed. Never signals a recycled or unverifiable
// PID; stops waiting when ctx is done.
func terminateVerifiedHolderProcess(ctx context.Context, meta discovery.Metadata) error {
	stopHolderSystemdScope(ctx, meta.HolderID)
	state, err := checkHolderProcess(meta)
	switch state {
	case procDead, procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := procs.signal(meta.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("sigterm holder pid %d: %w", meta.PID, os.ErrPermission)
		}
		return err
	}
	state, err = waitHolderProcessGone(ctx, meta, 1500*time.Millisecond)
	switch state {
	case procDead, procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := procs.signal(meta.PID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("sigkill holder pid %d: %w", meta.PID, os.ErrPermission)
		}
		return err
	}
	state, err = waitHolderProcessGone(ctx, meta, time.Second)
	if state == procPermDenied || state == procUnverifiable {
		return err
	}
	return ctx.Err()
}

// waitHolderProcessGone polls checkHolderProcess until the holder is gone,
// cannot be verified, limit passes, or ctx is done.
func waitHolderProcessGone(ctx context.Context, meta discovery.Metadata, limit time.Duration) (procIdentityState, error) {
	deadline := time.Now().Add(limit)
	for {
		state, err := checkHolderProcess(meta)
		if state != procMatched || !time.Now().Before(deadline) {
			return state, err
		}
		if !sleepCtx(ctx, 25*time.Millisecond) {
			return state, ctx.Err()
		}
	}
}

// sleepCtx sleeps for d and reports false if ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// processGroupExists reports whether a process group with id pgid still
// has members (EPERM: members this user may not signal).
func processGroupExists(pgid int) bool {
	err := procs.signalGroup(pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ensureAgentStopped stops the agent a holder left behind: the holder was
// SIGKILLed while wedged, or died (SIGKILL, OOM) before this daemon came
// (R4 #3). bonfire-holder starts the agent as the leader of its own
// process group (Setpgid), so the group is signaled with the leader.
//
// It signals only an agent whose start record id still matches (R5 #1):
// a pid reused by another process, or an agent whose start is not known,
// is never signaled. Once the agent itself is gone, members left in its
// group are its background processes (a dev server, say); they are left
// running, as when an agent exits normally, and do not count against it
// (R5 #5): the group's id no longer proves whose it is.
func ensureAgentStopped(ctx context.Context, holderID string, id procIdentity) error {
	if id.pid <= 0 || !id.known() {
		return nil
	}
	state, err := checkProcessIdentity(id, "agent")
	switch state {
	case procDead, procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	// Linux: stopping the holder's systemd scope takes the agent's cgroup
	// with it; the unit is named after this holder only.
	stopHolderSystemdScope(ctx, holderID)
	if err := ctx.Err(); err != nil {
		return err
	}
	state, err = checkProcessIdentity(id, "agent")
	switch state {
	case procDead, procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	if err := signalAgent(id.pid, syscall.SIGTERM, true); err != nil {
		return err
	}
	stopped, err := waitAgentGone(ctx, id, agentTermWait)
	if stopped || err != nil {
		return err
	}
	// Still there after SIGTERM. Escalate only while it is still provably
	// the agent's group: its leader still matches, or the leader exited
	// after SIGTERM and the group was seen at every poll since. A pid
	// cannot be handed out while a process group with that id exists, so
	// a group never seen empty is still the one the verified leader led.
	state, err = checkProcessIdentity(id, "agent")
	switch state {
	case procRecycled:
		return nil
	case procPermDenied, procUnverifiable:
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	leaderAlive := state == procMatched
	if !leaderAlive && !processGroupExists(id.pid) {
		// The leader went and its group emptied since the last poll.
		return nil
	}
	if err := signalAgent(id.pid, syscall.SIGKILL, leaderAlive); err != nil {
		return err
	}
	stopped, err = waitAgentGone(ctx, id, agentKillWait)
	if stopped || err != nil {
		return err
	}
	return fmt.Errorf("runtimeenv: agent process group %d did not exit", id.pid)
}

// signalAgent sends sig to the agent's process group and, while the leader
// is alive, to the agent itself (in case it left its group). Both were
// verified by the caller; an exited leader is not signaled again: its pid
// may be handed out once its group empties (R6 low 2).
func signalAgent(pid int, sig syscall.Signal, leaderAlive bool) error {
	groupErr := procs.signalGroup(pid, sig)
	var leaderErr error
	if leaderAlive {
		leaderErr = procs.signal(pid, sig)
	}
	for _, err := range []error{groupErr, leaderErr} {
		if errors.Is(err, errUnsafeSignal) {
			return err
		}
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("%v agent pid %d: %w", sig, pid, os.ErrPermission)
		}
	}
	return nil
}

// waitAgentGone polls until the agent no longer matches id and its group
// is empty (stopped), the leader's pid is someone else's (stopped: the old
// group must have emptied for the pid to be reused), limit passes, or ctx
// is done.
func waitAgentGone(ctx context.Context, id procIdentity, limit time.Duration) (stopped bool, err error) {
	deadline := time.Now().Add(limit)
	for {
		state, cerr := checkProcessIdentity(id, "agent")
		switch state {
		case procRecycled:
			return true, nil
		case procDead:
			if !processGroupExists(id.pid) {
				return true, nil
			}
		case procPermDenied, procUnverifiable:
			return false, cerr
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		if !sleepCtx(ctx, 25*time.Millisecond) {
			return false, ctx.Err()
		}
	}
}

// checkAgentAliveError is the last check before a holder's directory goes:
// an error while the agent id names may still be running. An agent whose
// start is not known (holder.json from an older holder) is never signaled
// by this daemon either, so it does not hold the directory (R5 #1); nor do
// background processes left in the group of an agent that exited (R5 #5).
func checkAgentAliveError(id procIdentity) error {
	if id.pid <= 0 || !id.known() {
		return nil
	}
	state, err := checkProcessIdentity(id, "agent")
	switch state {
	case procDead, procRecycled:
		return nil
	case procMatched:
		return fmt.Errorf("runtimeenv: agent pid %d is still running", id.pid)
	default:
		return err
	}
}
