//go:build !windows

package runtimeenv_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// R6-C: a holder.json from before a reboot whose holder or agent pid is
// this daemon's own pid now. killPID refuses to probe our own pid, and
// checkProcessIdentity turns that refusal into procUnverifiable instead of
// "not ours" (as it does for pid 1), so Cleanup/StopHolder keep the
// directory and EndSession reports a running background process until the
// daemon restarts with another pid. Only signal 0 is involved, and the
// guard refuses even that before any syscall.
func TestR6OwnPIDInStaleHolderJSONBlocksCleanup(t *testing.T) {
	ctx := context.Background()
	started := time.Now().Add(-time.Hour) // the previous boot's process
	for _, role := range []string{"holder", "agent"} {
		home := t.TempDir()
		id := strings.Repeat("6", 31) + string('0'+byte(len(role)%10))
		dir := filepath.Join(home, "sessions", "s_self__"+id)
		meta := discovery.Metadata{
			HolderID: id, Socket: filepath.Join(dir, "nope.sock"), ProtocolVersion: 1,
			StartedAt: started, Status: discovery.StatusRunning,
		}
		if role == "holder" {
			meta.PID, meta.ProcessStartedAt = os.Getpid(), started
		} else {
			meta.PID, meta.ProcessStartedAt = deadPID(t), started
			meta.AgentPID, meta.AgentProcessStartedAt = os.Getpid(), started
			meta.AgentProcessStartID = "linux-stat:1"
		}
		if err := discovery.Write(discovery.Path(dir), meta); err != nil {
			t.Fatal(err)
		}
		mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
		cerr := mgr.Cleanup(ctx, id)
		t.Logf("%s pid == daemon pid (stale, other start): Cleanup=%v", role, cerr)
		if cerr != nil {
			t.Errorf("%s: Cleanup refuses a stale holder.json because its %s pid is now this daemon's: %v", role, role, cerr)
		}
		if _, err := os.Stat(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}
