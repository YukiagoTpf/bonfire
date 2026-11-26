package daemon

// Round-7 review repros for the update idle gate. Each fails on 953cb7f.

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The daemon is stopped (ctx ends, or the runtime shuts down) while an
// update waits for idle sessions. The gate returns, and the update goes
// on to arrange a restart: on Windows beforeRestart has the task run again,
// bringing back a daemon the user just stopped. Before the gate this
// window was seconds; now it is up to 30 minutes.
func TestR7GateEndedByShutdownDoesNotRestart(t *testing.T) {
	r := newUpdateRig(t, "linux")
	ctx, cancel := context.WithCancel(context.Background())
	r.u.SetRestartGate(func(ctx context.Context) { <-ctx.Done() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.u.Check(ctx)
	}()
	time.Sleep(200 * time.Millisecond)
	cancel() // the daemon is stopping
	<-done
	select {
	case <-r.stopped:
		t.Fatal("a stopping daemon still arranged its restart into the new build")
	default:
	}
	if Updated() {
		t.Fatal("marked updated though the daemon was stopping")
	}
}

// `bonfire update` on the machine is not meant to wait for idle sessions,
// but while a periodic check or the hub's UpdateDaemon sits in the gate
// (up to 30 minutes, holding the update lock) it only answers "an update
// is under way" and nothing restarts.
func TestR7ManualUpdateDuringGateRestartsNow(t *testing.T) {
	r := newUpdateRig(t, "linux")
	release := make(chan struct{})
	entered := make(chan struct{})
	r.u.SetRestartGate(func(context.Context) {
		close(entered)
		<-release
	})
	defer close(release)
	go func() { _, _ = r.u.Check(context.Background()) }()
	<-entered
	msg, err := r.u.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.stopped:
	case <-time.After(time.Second):
		if strings.Contains(msg, "under way") {
			t.Fatalf("bonfire update during the gate: %q, and no restart", msg)
		}
		t.Fatalf("no restart: %q", msg)
	}
}
