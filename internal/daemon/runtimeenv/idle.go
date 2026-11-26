package runtimeenv

import (
	"context"
	"slices"
	"strings"
	"time"
)

// idleWaitPoll is how often WaitIdleForRestart looks at the sessions again;
// idleWaitLogEvery how often it logs that it is still waiting.
var (
	idleWaitPoll     = time.Second
	idleWaitLogEvery = time.Minute
)

// busySessions lists the sessions a planned restart waits for, each with
// why: a running turn, an open card, or queued messages still to send.
// Background tasks keep running in their holders and do not count.
func (e *Env) busySessions() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for id, s := range e.sessions {
		if s.closed || s.removed {
			continue
		}
		var why []string
		if s.turnActive {
			why = append(why, "turn")
		}
		if e.hasOpenInteractionLocked(id) {
			why = append(why, "card")
		}
		if queuePendingLocked(s) {
			why = append(why, "queue")
		}
		if len(why) > 0 {
			out = append(out, id+" ("+strings.Join(why, ", ")+")")
		}
	}
	slices.Sort(out)
	return out
}

// WaitIdleForRestart is the gate before a planned restart (an update): it
// returns once no session has a running turn, an open card or queued
// messages to send, or once maxWait has passed (runtime.
// DefaultUpdateIdleWaitMax), or ctx ends. It reports whether every session
// was idle. It does not wait while the environment has not started or is
// shutting down. The log says whom it waits for and for how long.
func (e *Env) WaitIdleForRestart(ctx context.Context, maxWait time.Duration) bool {
	e.mu.Lock()
	live := e.started && !e.shuttingDown
	e.mu.Unlock()
	if !live {
		return true
	}
	busy := e.busySessions()
	if len(busy) == 0 {
		return true
	}
	start := time.Now()
	e.log.Info("waiting for sessions to go idle before restarting", "sessions", busy, "max_wait", maxWait)
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	poll := time.NewTicker(idleWaitPoll)
	defer poll.Stop()
	lastLog := start
	for {
		select {
		case <-ctx.Done():
			e.log.Info("stopped waiting for idle sessions", "waited", time.Since(start).Round(time.Second), "sessions", busy)
			return false
		case <-e.shutdownCh:
			return true
		case <-deadline.C:
			e.log.Warn("sessions still busy after the longest wait; restarting anyway",
				"waited", time.Since(start).Round(time.Second), "sessions", busy)
			return false
		case <-poll.C:
			busy = e.busySessions()
			if len(busy) == 0 {
				e.log.Info("sessions idle; restarting", "waited", time.Since(start).Round(time.Second))
				return true
			}
			if time.Since(lastLog) >= idleWaitLogEvery {
				lastLog = time.Now()
				e.log.Info("still waiting for sessions to go idle before restarting",
					"waited", time.Since(start).Round(time.Second), "sessions", busy)
			}
		}
	}
}

// ShuttingDown reports whether Shutdown has begun: a planned restart that
// waited for this runtime is not arranged then (the daemon is stopping).
func (e *Env) ShuttingDown() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shuttingDown
}
