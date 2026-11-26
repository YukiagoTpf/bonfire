package runtimeenv_test

// Review rtenv-12 repros.

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Pre-existing (not in this diff), the likely cause of the
// TestJ10CodexReloadBeforeDrainedTurnEnds flake under load: the drain sends
// the head, the agent's turn for it starts and ends (DONE reported) before
// the drain's goroutine takes e.mu again after Send returned; the drain
// then sets hostStatus WORKING and reports it. Nothing moves it back: the
// session shows working with no turn.
func TestRV12DrainWorkingAfterItsTurnEnded(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindPi, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID != "qa" {
				return nil, nil, false
			}
			r.turnStart("t1", "qa", "A")
			r.turnEnd("t1")
			time.Sleep(400 * time.Millisecond) // the event loop wins the race
			return &runtime.SendResult{}, nil, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	r.waitUntil("sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	time.Sleep(800 * time.Millisecond)
	_, st, sts := hubView(r.up.snapshot(), r.ref.GetSessionId())
	if st != pb.HostStatus_HOST_STATUS_DONE {
		t.Fatalf("final status %v (%v): the drain's WORKING came after its turn's DONE", st, sts)
	}
}
