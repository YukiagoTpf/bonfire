package runtimeenv_test

// Tests for the round-8 fixes.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	t.Cleanup(func() { runtimeenv.FailQueueWritesForTest(false) }) // never leak into later tests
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

// A long pending prompt joined in front: the recorded turn keeps only a
// prefix and a hash, so the restart compares the text that was sent
// (sent_text), saved with the head.
func TestR8FixTurnsAtSendLongJoinedPrompt(t *testing.T) {
	defer runtimeenv.SetQueueVerifyGraceForTest(200 * time.Millisecond)()
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			return nil, runtime.ErrTurnBusy, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	sent := strings.Repeat("guide ", 1000) + "\n\n---\n\nA"
	// Persist the untagged turn whose prompt can only match using sent_text.
	r.turnEnd("t0")
	r.turnStart("t1", "", sent)
	seq := pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	r.waitUntil("long joined turn checkpoint", func() bool { return r.h.tr.AckedSeq() >= seq })
	r.env.Shutdown(r.ctx)
	r.ad.mu.Lock()
	r.ad.sendFn = nil
	r.ad.mu.Unlock()
	r.setHeadSending(1)
	m, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.queue"))
	b, _ := os.ReadFile(m[0])
	var qf map[string]any
	_ = json.Unmarshal(b, &qf)
	qf["entries"].([]any)[0].(map[string]any)["sent_text"] = sent
	b, _ = json.Marshal(qf)
	_ = os.WriteFile(m[0], b, 0o600)
	r.startEnv()
	r.waitUntil("reconciled queue removed from disk", func() bool { return len(r.queueFile()) == 0 })
	if n := len(r.sendsOf("qa")); n != 0 {
		t.Fatalf("a message the agent took with a long guide was sent again (%d)", n)
	}
}

// The drain saves what it sends when a pending prompt is joined in front.
func TestR8FixSendingSavesTheSentText(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			return nil, runtime.ErrTurnBusy, true
		}
	})
	runtimeenv.SetPendingPromptForTest(r.env, r.ref.GetSessionId(), "GUIDE")
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	var seen atomic.Value
	r.ad.mu.Lock()
	r.ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
		if q := r.queueFile(); len(q) == 1 {
			if v, ok := q[0]["sent_text"].(string); ok {
				seen.Store(v)
			}
		}
		return nil, runtime.ErrTurnBusy, true
	}
	r.ad.mu.Unlock()
	r.turnEnd("t0")
	r.waitUntil("drain tried", func() bool { return seen.Load() != nil })
	if got := seen.Load().(string); got != "GUIDE\n\n---\n\nA" {
		t.Fatalf("sent_text %q", got)
	}
}

// Send now as a steer: the user cancels it (Cancelled) while the Send is
// under way, and the Send then fails. It is gone, not put back.
func TestR8FixCancelledDuringAFailedSteerSend(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer && in.ClientMsgID == "qa" {
				pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueCancelled), Text: "A"})
				time.Sleep(150 * time.Millisecond)
				return nil, errors.New("write failed"), true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qa"}); err != nil {
		t.Fatalf("a send the user cancelled reported its failure: %v", err)
	}
	r.waitUntil("queue empty", func() bool { return r.queueFile() == nil })
	r.turnEnd("t0")
	time.Sleep(200 * time.Millisecond)
	if n := len(r.sendsOf("qa")); n != 0 {
		t.Fatalf("a cancelled steer was sent again (%d)", n)
	}
}

// savedLastSeq is the checkpoint position in the session record on disk.
func (r *v4Rig) savedLastSeq() float64 {
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var rec struct {
			State struct {
				LastSeq float64 `json:"last_seq"`
			} `json:"state"`
		}
		if json.Unmarshal(b, &rec) == nil && rec.State.LastSeq > 0 {
			return rec.State.LastSeq
		}
	}
	return 0
}

// After the drain's Send the next checkpoint is saved at once, not at the
// next interval (urgentPersist): what follows the send is on disk.
func TestR8FixDrainSendSavesTheNextCheckpoint(t *testing.T) {
	v4PersistEvery = time.Hour
	defer func() { v4PersistEvery = 0 }()
	var r *v4Rig
	var turnEndSaved atomic.Int64
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" {
				// After t0's own (urgent) save: the save checked here is the
				// send's, not the turn end's.
				deadline := time.Now().Add(3 * time.Second)
				for r.savedLastSeq() < float64(turnEndSaved.Load()) && time.Now().Before(deadline) {
					time.Sleep(5 * time.Millisecond)
				}
				// The record can show that position before the turn end's
				// flush has finished with its urgent flag: let it finish.
				time.Sleep(100 * time.Millisecond)
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	turnEndSaved.Store(int64(r.savedLastSeq()) + 1)
	r.turnEnd("t0")
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	time.Sleep(100 * time.Millisecond)
	before := r.savedLastSeq()
	pushWire(r.h.tr, wireMsg{Type: "message", Role: "assistant", Text: "on it"})
	r.waitUntil("checkpoint after the send saved", func() bool { return r.savedLastSeq() > before })
}

// A steer whose Send failed is forgotten in the record with the next
// checkpoint, not only at the next interval.
func TestR8FixFailedSteerForgottenSoon(t *testing.T) {
	v4PersistEvery = time.Hour
	defer func() { v4PersistEvery = 0 }()
	r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer {
				return nil, errors.New("write failed"), true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	_, _ = r.send("S", "steer", "qs")
	pushWire(r.h.tr, wireMsg{Type: "message", Role: "assistant", Text: "busy"})
	r.waitUntil("forgotten in the record", func() bool { return !slices.Contains(r.savedSentSteers(), "qs") })
}

// A record with more steers than the bound (written by another build) is
// cut to the bound when loaded.
func TestR8FixLoadedSteersBounded(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.env.Shutdown(r.ctx)
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || m["session_key"] == nil {
			continue
		}
		steers := map[string]any{}
		for i := range 300 {
			steers[fmt.Sprintf("s%03d", i)] = map[string]any{"at": time.Unix(int64(1000+i), 0), "text": "x"}
		}
		m["steers_sent"] = steers
		b, _ = json.Marshal(m)
		_ = os.WriteFile(p, b, 0o600)
	}
	r.startEnv()
	// A checkpoint save (no new steer, which would cap them anyway) writes
	// what was loaded.
	pushWire(r.h.tr, wireMsg{Type: "message", Role: "assistant", Text: "hi"})
	r.waitUntil("record saved", func() bool { n := len(r.savedSentSteers()); return n > 0 && n <= 256 })
}

// The drain's Send fails with ErrSessionClosed but the agent got the
// message: its turn (without ClientMsgID) comes with the replay after the
// reconnect. The head stayed "sending", so the replay settles it: not
// sent twice.
func TestR8FixClosedSendTakenIsNotSentAgain(t *testing.T) {
	defer runtimeenv.SetQueueVerifyGraceForTest(300 * time.Millisecond)()
	var once sync.Once
	var r *v4Rig
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID != "qa" {
				return nil, nil, false
			}
			first := false
			once.Do(func() { first = true })
			if !first {
				return nil, nil, false
			}
			// The agent took it, then the transport dropped.
			pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "A"})
			_ = r.holders.detachLive(r.h.holderID)
			return nil, runtime.ErrSessionClosed, true
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.turnEnd("t0")
	// The reconnect and the replay's look take longer on a loaded machine.
	r.waitUntilFor("queue settled", 20*time.Second, func() bool { return r.queueFile() == nil })
	time.Sleep(600 * time.Millisecond)
	if n := len(r.sendsOf("qa")); n != 0 {
		t.Fatalf("a message the agent got was sent again (%d)", n)
	}
}
