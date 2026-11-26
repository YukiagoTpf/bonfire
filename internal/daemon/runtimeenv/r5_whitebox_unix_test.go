//go:build !windows

package runtimeenv

import (
	"os"
	"os/exec"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// R5 #1: a holder.json without the agent's start record names its agent
// only through a verified live holder that is the agent's parent.
func TestR5LegacyAgentIdentityNeedsTheHolderAsParent(t *testing.T) {
	child := exec.Command("/bin/sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	pid := child.Process.Pid
	if got := parentPID(pid); got != os.Getpid() {
		t.Fatalf("parentPID(%d) = %d, want %d", pid, got, os.Getpid())
	}

	id := legacyAgentIdentity(discovery.Metadata{PID: os.Getpid(), AgentPID: pid})
	if id.pid != pid || !id.known() {
		t.Fatalf("child of the holder not named: %+v", id)
	}
	if state, err := checkProcessIdentity(id, "agent"); state != procMatched {
		t.Fatalf("named child does not match itself: %v %v", state, err)
	}
	if id := legacyAgentIdentity(discovery.Metadata{PID: os.Getppid(), AgentPID: pid}); id.known() {
		t.Fatalf("process named as the agent of a holder that is not its parent: %+v", id)
	}
	if id := legacyAgentIdentity(discovery.Metadata{PID: os.Getpid(), AgentPID: 0}); id.known() {
		t.Fatalf("no agent pid but an identity: %+v", id)
	}
}
