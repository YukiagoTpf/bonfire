package runtimeenv_test

// Tests for the joint review 9 fixes.

import (
	"slices"
	"sync/atomic"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// An ordinary turn-starting send writes nothing extra to the session
// record; one the agent took as a steer (Steered) is saved before Send
// returns to the caller.
func TestJ9FixOnlySteeredSendsAreSaved(t *testing.T) {
	var savedDuring atomic.Bool
	var r *v4Rig
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if slices.Contains(r.savedSentSteers(), in.ClientMsgID) {
				savedDuring.Store(true)
			}
			if in.ClientMsgID == "qs" {
				return &runtime.SendResult{MessageID: "qs", Disposition: runtime.DispositionSteered}, nil, true
			}
			return nil, nil, false
		}
	})
	if _, err := r.send("M", "now_if_idle", "qm"); err != nil {
		t.Fatal(err)
	}
	if savedDuring.Load() || slices.Contains(r.savedSentSteers(), "qm") {
		t.Fatal("an ordinary send was saved as a steer")
	}
	r.turnStart("t1", "qm", "M")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.turnEnd("t1")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	if _, err := r.send("S", "now_if_idle", "qs"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.savedSentSteers(), "qs") {
		t.Fatal("a send the agent took as a steer is not in the record")
	}
}
