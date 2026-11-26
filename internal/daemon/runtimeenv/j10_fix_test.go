package runtimeenv_test

// Tests for the joint review 10 fixes.

import (
	"slices"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A steer the agent shows it read (QueueStarted, its words as an
// interjection, or a turn of its own) is forgotten; one it says nothing of keeps only its id
// once the turn ends, and a hand-back after that still queues the words
// the agent hands back.
func TestJ10FixReadSteersForgotten(t *testing.T) {
	r := newV4Rig(t, runtime.KindAgy, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	for _, id := range []string{"si", "ss", "st", "sq"} {
		if _, err := r.send("steer "+id, "steer", id); err != nil {
			t.Fatal(err)
		}
	}
	r.waitUntil("four kept", func() bool { return len(r.savedSentSteers()) == 4 })
	pushWire(r.h.tr, wireMsg{Type: "message", Role: string(runtime.RoleUser), Text: "steer si", ClientMsgID: "si", Interjection: true})
	r.waitUntil("the interjection's steer forgotten", func() bool { return !slices.Contains(r.savedSentSteers(), "si") })
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ss", State: string(runtime.QueueStarted)})
	r.waitUntil("the started steer forgotten", func() bool { return !slices.Contains(r.savedSentSteers(), "ss") })
	r.turnEnd("t0")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	r.waitUntil("words dropped", func() bool { return len(r.savedSentSteers()) == 0 && len(r.savedSteerIDs()) == 2 })
	// st opens a turn of its own: forgotten.
	r.turnStart("t1", "st", "steer st")
	r.waitUntil("the turn's steer forgotten", func() bool { return slices.Equal(r.savedSteerIDs(), []string{"sq"}) })
	r.turnEnd("t1")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	// sq comes back late with its words: queued again.
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "sq", State: string(runtime.QueueDiscarded), Text: "steer sq"})
	r.waitUntil("sq sent again", func() bool { return len(r.sendsOf("sq")) == 2 })
	time.Sleep(100 * time.Millisecond)
	if ids := r.savedSteerIDs(); len(ids) != 0 {
		t.Fatalf("ids kept after the hand-back: %v", ids)
	}
}
