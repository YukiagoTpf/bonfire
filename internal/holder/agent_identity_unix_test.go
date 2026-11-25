//go:build !windows

package holder_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// assertAgentIdentityNamesProcess checks the recorded agent start record
// against the running agent: ps start time (whole seconds) everywhere, and
// on Linux the exact /proc start ticks.
func assertAgentIdentityNamesProcess(t *testing.T, metadata discovery.Metadata) {
	t.Helper()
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
	want := discovery.ProcessStartID(metadata.AgentPID)
	if runtime.GOOS == "linux" && want == "" {
		t.Fatal("cannot read /proc start ticks of the agent")
	}
	if metadata.AgentProcessStartID != want {
		t.Fatalf("recorded agent start id %q, process has %q", metadata.AgentProcessStartID, want)
	}
	if metadata.AgentProcessStartID == metadata.ProcessStartID && want != "" {
		t.Fatalf("agent start id %q is the holder's own", want)
	}
}
