package runtimeenv_test

// Tests for the round-8 fixes.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A handed-back steer whose queue write does not land keeps its id: the
// replayed hand-back after the restart queues it.
func TestR8FixHandBackKeptUntilQueued(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("S", "steer", "qs"); err != nil {
		t.Fatal(err)
	}
	runtimeenv.FailQueueWritesForTest(true)
	defer runtimeenv.FailQueueWritesForTest(false)
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded), Text: "S"})
	time.Sleep(200 * time.Millisecond)
	if got := r.savedSentSteers(); !slices.Contains(got, "qs") {
		t.Fatalf("the id went before the words were queued: %v", got)
	}
	r.env.Shutdown(r.ctx)
	runtimeenv.FailQueueWritesForTest(false)
	r.startEnv()
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded), Text: "S"})
	r.waitUntil("queued after the replay", func() bool {
		q := r.queueFile()
		return len(q) == 1 && q[0]["client_msg_id"] == "qs"
	})
}

// A stop after the hand-back reached the queue file but before its id was
// forgotten: the start forgets ids already queued, so a replayed hand-back
// is not taken for a new one (nor a later one after it was sent).
func TestR8FixQueuedIDsForgottenOnStart(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("S", "steer", "qs"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded), Text: "S"})
	r.waitQueued("S")
	r.env.Shutdown(r.ctx)
	// Put the id back in the record, as if forgetting it had not landed.
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || m["session_key"] == nil {
			continue
		}
		m["steers_sent"] = map[string]any{"qs": map[string]any{"at": time.Now(), "text": "S"}}
		b, _ = json.Marshal(m)
		_ = os.WriteFile(p, b, 0o600)
	}
	r.startEnv()
	r.waitUntil("record rewritten", func() bool { return true })
	time.Sleep(100 * time.Millisecond)
	// Withdraw it; a replayed hand-back must not bring it back.
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, MessageId: "qs"}); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded), Text: "S"})
	time.Sleep(300 * time.Millisecond)
	if q := r.queueFile(); len(q) != 0 {
		t.Fatalf("a hand-back already queued before the stop came back: %v", q)
	}
}
