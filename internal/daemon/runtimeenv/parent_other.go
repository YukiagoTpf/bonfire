//go:build !linux && !darwin && !windows

package runtimeenv

// parentPID is unknown here: a holder.json without the agent's start
// record is then never used to signal its agent.
func parentPID(int) int { return 0 }
