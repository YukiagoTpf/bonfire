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
