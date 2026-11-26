package runtimeenv_test

// Tests for the review 11 fixes.

import (
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A steer handed back and queued again, then shown read after all (its
// words as an interjection): it leaves the queue, the user is told, and
// it is not sent again.
func TestJ11FixLateInterjectionTakesTheQueuedSteer(t *testing.T) {
	r := newV4Rig(t, runtime.KindAgy, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("steer ss", "steer", "ss"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ss", State: string(runtime.QueueDiscarded), Text: "steer ss"})
	r.waitQueued("steer ss")
	pushWire(r.h.tr, wireMsg{Type: "message", Role: string(runtime.RoleUser), Text: "steer ss", ClientMsgID: "ss", Interjection: true})
	r.waitQueued()
	r.waitNotice(runtimeenv.UserTextsForTest()["queue_steer_taken_late"])
	if q := r.queueFile(); len(q) != 0 {
		t.Fatalf("queue file: %v", q)
	}
	r.turnEnd("t0")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	time.Sleep(300 * time.Millisecond)
	if n := len(r.sendsOf("ss")); n != 1 {
		t.Fatalf("sent %d times", n)
	}
	if slices.Contains(r.savedSteerIDs(), "ss") || slices.Contains(r.savedSentSteers(), "ss") {
		t.Fatal("still kept as a sent steer")
	}
}
