package daemon

import (
	"context"
	"testing"
	"time"
)

// The hub's UpdateDaemon runs on the daemon's life: stopping the daemon
// during the idle wait cancels the restart, as for the periodic check.
func TestUpdateFromTheHubStopsWithTheDaemon(t *testing.T) {
	r := newUpdateRig(t, "linux")
	life, stop := context.WithCancel(context.Background())
	r.u.life = life
	entered := make(chan struct{})
	r.u.SetRestartGate(func(ctx context.Context) {
		close(entered)
		select { // like the real gate: until ctx ends or its longest wait
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	})
	if _, err := r.u.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-entered
	stop() // the daemon is stopping
	select {
	case <-r.stopped:
		t.Fatal("a stopping daemon arranged its restart for the hub's update")
	case <-time.After(time.Second):
	}
	if Updated() {
		t.Fatal("marked updated though the daemon was stopping")
	}
}

// The runtime the gate waited on shut down meanwhile: no restart.
func TestUpdateGateReturnsAfterTheRuntimeShutDown(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.SetRestartGate(func(context.Context) {}) // returns at once, as on shutdown
	r.u.gateClosed = func() bool { return true }
	if _, err := r.u.Check(context.Background()); err == nil {
		t.Fatal("no error for a restart not arranged")
	}
	select {
	case <-r.stopped:
		t.Fatal("arranged a restart after the runtime shut down")
	case <-time.After(200 * time.Millisecond):
	}
	if Updated() {
		t.Fatal("marked updated")
	}
}

// A `bonfire update` request made while a check had not reached the gate
// is for that check only: the next periodic check waits again.
func TestUpdateSkipRequestEndsWithItsCheck(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.gmu.Lock()
	r.u.skipRequested = true
	r.u.gmu.Unlock()
	r.hub.build = 10 // nothing newer: the check ends before the gate
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.u.gmu.Lock()
	left := r.u.skipRequested
	r.u.gmu.Unlock()
	if left {
		t.Fatal("the skip request outlived its check")
	}
}
