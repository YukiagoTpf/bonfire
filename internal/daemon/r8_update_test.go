package daemon

import (
	"context"
	"testing"
	"time"
)

// Round-8 review repro. `bonfire update` while a periodic check (or the
// hub's UpdateDaemon) holds the update lock but has not reached the gate
// yet (downloading, test-running the new build): there is no gateSkip to
// close, so CheckNow answers "an update is under way", and the gated
// check then waits for idle sessions (up to 30 minutes). The manual update
// was meant not to wait (R7 low 9).
func TestR8ManualUpdateBeforeTheGateStillWaits(t *testing.T) {
	r := newUpdateRig(t, "linux")
	inTry := make(chan struct{})
	release := make(chan struct{})
	r.u.tryRun = func(context.Context, string) error {
		close(inTry)
		<-release
		return nil
	}
	gateDone := make(chan struct{})
	r.u.SetRestartGate(func(ctx context.Context) {
		select {
		case <-ctx.Done():
		case <-gateDone:
		}
	})
	defer close(gateDone)
	go func() { _, _ = r.u.Check(context.Background()) }()
	<-inTry
	msg, err := r.u.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-r.stopped:
	case <-time.After(time.Second):
		t.Fatalf("bonfire update during the download answered %q, and the restart then waited for idle sessions", msg)
	}
}
