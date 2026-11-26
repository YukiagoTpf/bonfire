//go:build !windows

package holder

import (
	"syscall"
	"testing"
)

// Only the predicate is tested: calling ForceKill with an unsafe pid would,
// with a broken guard, SIGKILL every process this user owns.
func TestSafeAgentGroupRefusesUnsafePIDs(t *testing.T) {
	for _, pid := range []int{-1, 0, 1, syscall.Getpgrp()} {
		if safeAgentGroup(pid) {
			t.Errorf("safeAgentGroup(%d) = true, want false", pid)
		}
	}
	if !safeAgentGroup(1 << 30) {
		t.Errorf("safeAgentGroup(large pid) = false, want true")
	}
}
