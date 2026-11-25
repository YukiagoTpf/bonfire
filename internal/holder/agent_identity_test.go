package holder_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// holder.json names the agent by its start record, not only its pid, so a
// daemon cleaning up after a holder that died can tell the agent from a
// later process with the same pid (runtimeenv ensureAgentStopped).
func TestMetadataRecordsAgentStartIdentity(t *testing.T) {
	h := startHolder(t, holderOptions{mode: "ignore-stdin", pipeDrainTimeout: 200 * time.Millisecond})
	metadata := h.metadata
	if metadata.AgentPID <= 0 || metadata.AgentPID == metadata.PID {
		t.Fatalf("agent pid %d (holder %d)", metadata.AgentPID, metadata.PID)
	}
	if metadata.AgentProcessStartedAt.IsZero() {
		t.Fatalf("holder.json has no agent start time: %+v", metadata)
	}
	assertAgentIdentityNamesProcess(t, metadata)
	if !metadata.ProcessStartedAt.IsZero() && metadata.AgentProcessStartedAt.Before(metadata.ProcessStartedAt.Add(-2*time.Second)) {
		t.Fatalf("agent start %v is before its holder's %v", metadata.AgentProcessStartedAt, metadata.ProcessStartedAt)
	}

	h.cancel()
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("holder did not stop after context cancellation")
	}
	if !errors.Is(h.runErr, context.Canceled) {
		t.Fatalf("shutdown error %v", h.runErr)
	}
	ended, err := discovery.Load(discovery.Path(h.sessionDir))
	if err != nil {
		t.Fatal(err)
	}
	if ended.AgentPID != 0 || !ended.AgentProcessStartedAt.IsZero() || ended.AgentProcessStartID != "" {
		t.Fatalf("terminated holder.json still names the agent: %+v", ended)
	}
}
