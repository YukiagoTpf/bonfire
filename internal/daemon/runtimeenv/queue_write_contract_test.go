package runtimeenv_test

import (
	"errors"
	"reflect"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestQueueWriteContract(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("later", "queued")
	if _, err := r.send("follow up", "steer", "steer"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "steer", State: string(runtime.QueueDiscarded), Text: "follow up"})
	r.waitQueued("follow up", "later")
	before := r.queueFile()
	r.h.tr.ResetWrites()
	r.h.tr.FailNextWrite(errors.New("input queue rejected the write"))

	retry := func() (*pb.QueueActionResult, error) {
		return r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "steer"})
	}
	if result, err := retry(); err == nil {
		t.Fatalf("send-now succeeded after the input write was rejected: %v", result)
	}
	if after := r.queueFile(); !reflect.DeepEqual(after, before) {
		t.Fatalf("rejected send changed persisted queue: before=%v after=%v", before, after)
	}
	if sends, writes := r.sendsOf("steer"), r.h.tr.WriteLines(); len(sends) != 1 || len(writes) != 0 {
		t.Fatalf("rejected send advanced delivery: accepted=%v writes=%q", sends, writes)
	}
	if _, err := retry(); err != nil {
		t.Fatalf("retry send-now: %v", err)
	}
	after := r.queueFile()
	if len(after) != 1 || !reflect.DeepEqual(after[0], before[1]) || len(r.sendsOf("steer")) != 2 ||
		len(r.sendsOf("queued")) != 0 || len(r.h.tr.Writes()) != 1 {
		t.Fatalf("retry changed another entry or failed to deliver once: queue=%v writes=%q", after, r.h.tr.WriteLines())
	}
}
