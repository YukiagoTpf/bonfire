//go:build !windows

package holder_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// assertAgentIdentityNamesProcess checks the recorded agent start record
// against the running agent. On Linux that is the exact /proc start ticks,
// which is what liveness compares there: ps (procps-ng 4) prints a wrapped
// elapsed time for a process younger than a clock tick, so the recorded
// start time of a just-started agent can be off. Elsewhere it is the ps
// start time, to whole seconds.
func assertAgentIdentityNamesProcess(t *testing.T, metadata discovery.Metadata) {
	t.Helper()
	if runtime.GOOS == "linux" {
		want := discovery.ProcessStartID(metadata.AgentPID)
		if want == "" {
			t.Fatal("cannot read /proc start ticks of the agent")
		}
		if metadata.AgentProcessStartID != want {
			t.Fatalf("recorded agent start id %q, process has %q", metadata.AgentProcessStartID, want)
		}
		return
	}
	if metadata.AgentProcessStartID != "" {
		t.Fatalf("unexpected agent start id %q on %s", metadata.AgentProcessStartID, runtime.GOOS)
	}
	got := discovery.ProcessStartedAt(metadata.AgentPID)
	if got.IsZero() {
		t.Fatalf("cannot read start time of agent pid %d", metadata.AgentPID)
	}
	delta := got.Sub(metadata.AgentProcessStartedAt)
	if delta < 0 {
		delta = -delta
	}
	if delta > 2*time.Second {
		t.Fatalf("recorded agent start %v, process started %v", metadata.AgentProcessStartedAt, got)
	}
}
