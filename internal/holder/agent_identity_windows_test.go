//go:build windows

package holder_test

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// assertAgentIdentityNamesProcess checks the recorded agent creation time
// against the running agent's: Windows keeps it exactly (GetProcessTimes),
// and has no separate start id.
func assertAgentIdentityNamesProcess(t *testing.T, metadata discovery.Metadata) {
	t.Helper()
	got := discovery.ProcessStartedAt(metadata.AgentPID)
	if got.IsZero() {
		t.Fatalf("cannot read creation time of agent pid %d", metadata.AgentPID)
	}
	if !got.Equal(metadata.AgentProcessStartedAt) {
		t.Fatalf("recorded agent creation time %v, process created %v", metadata.AgentProcessStartedAt, got)
	}
	if metadata.AgentProcessStartID != "" {
		t.Fatalf("unexpected agent start id %q on Windows", metadata.AgentProcessStartID)
	}
}
