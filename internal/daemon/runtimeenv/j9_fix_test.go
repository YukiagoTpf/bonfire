package runtimeenv_test

// Tests for the joint review 9 fixes.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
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
	time.Sleep(200 * time.Millisecond) // the start's own writes
	before := r.recordStat()
	if _, err := r.send("M", "now_if_idle", "qm"); err != nil {
		t.Fatal(err)
	}
	if savedDuring.Load() || slices.Contains(r.savedSentSteers(), "qm") {
		t.Fatal("an ordinary send was saved as a steer")
	}
	if after := r.recordStat(); !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("an ordinary send rewrote the session record")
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

// A record written by the build that kept steer ids only (sent_steers):
// a steer waiting across the upgrade is still known when handed back.
func TestJ9FixLegacySteerIDsLoaded(t *testing.T) {
	r := newV4Rig(t, runtime.KindClaude, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.env.Shutdown(r.ctx)
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	for _, p := range recs {
		b, _ := os.ReadFile(p)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || m["session_key"] == nil {
			continue
		}
		m["sent_steers"] = map[string]any{"qold": time.Now()}
		b, _ = json.Marshal(m)
		_ = os.WriteFile(p, b, 0o600)
	}
	r.startEnv()
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qold", State: string(runtime.QueueDiscarded), Text: "old words"})
	r.waitQueued("old words")
}

// A head left "sending" whose turns were reloaded since (fewer than at the
// mark): its words decide. Found, it is taken; not found, it may still
// have reached the agent, so the user is asked instead of it going again,
// with the holder still there or gone.
func TestJ9FixHeadAfterAReloadIsNotResentBlindly(t *testing.T) {
	for _, c := range []struct {
		name        string
		found, gone bool
	}{{"found", true, false}, {"unsure", false, false}, {"unsure_holder_gone", false, true}} {
		found := c.found
		t.Run(c.name, func(t *testing.T) {
			defer runtimeenv.SetQueueVerifyGraceForTest(200 * time.Millisecond)()
			r := newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
				ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
					return nil, runtime.ErrTurnBusy, true
				}
			})
			r.turnStart("t0", "", "work")
			r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
			r.mustQueue("A", "qa")
			if found {
				r.turnEnd("t0")
				r.turnStart("t1", "", "A") // in the reloaded transcript, before the mark's count
			}
			r.env.Shutdown(r.ctx)
			r.ad.mu.Lock()
			r.ad.sendFn = nil
			r.ad.mu.Unlock()
			r.setHeadSending(9) // more turns than there are now
			if c.gone {
				r.holders.mu.Lock()
				r.holders.connectErr = runtime.ErrNotFound
				r.holders.mu.Unlock()
			}
			r.startEnv()
			time.Sleep(600 * time.Millisecond)
			if n := len(r.sendsOf("qa")); n != 0 {
				t.Fatalf("sent again (%d)", n)
			}
			q := r.queueFile()
			if found {
				if len(q) != 0 {
					t.Fatalf("a head the reloaded turns show taken is still queued: %v", q)
				}
				return
			}
			if len(q) != 1 || q[0]["state"] != "failed" {
				t.Fatalf("queue: %v", q)
			}
			r.waitNotice("排队的消息可能已经发出，先看看对话里有没有收到；没有的话可以撤回，或点立即发送。后面排队的消息会等你处理完再发")
		})
	}
}

// A steer from the queue handed back during its Send is forgotten as a
// sent steer (it stays in the queue file): a replayed hand-back after it
// went again does not queue it a second time.
func TestJ9FixInFlightHandBackForgetsTheID(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindClaude, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.When == runtime.WhenSteer && in.ClientMsgID == "qa" {
				pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueDiscarded), Text: "A"})
				time.Sleep(150 * time.Millisecond)
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	if _, err := r.queueAction(&pb.QueueAction{Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW, MessageId: "qa"}); err != nil {
		t.Fatal(err)
	}
	r.waitNotice(runtimeenv.UserTextsForTest()["queue_steer_dropped"])
	if q := r.queueFile(); len(q) != 1 || q[0]["text"] != "A" {
		t.Fatalf("queue %v", q)
	}
	if slices.Contains(r.savedSentSteers(), "qa") {
		t.Fatal("a steer handed back during its send is still a sent steer")
	}
	r.turnEnd("t0")
	r.waitUntil("A sent as a turn", func() bool { return len(r.sendsOf("qa")) == 2 })
	r.turnStart("t1", "qa", "A")
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueDiscarded), Text: "A"})
	time.Sleep(200 * time.Millisecond)
	if q := r.queueFile(); len(q) != 0 {
		t.Fatalf("a replayed hand-back queued it again: %v", q)
	}
}

// A turn the reload already read, started at the computer after the rewind:
// its live start still makes the session work, and its live end is not
// shown a second time (its usage still counts).
func TestJ9FixReloadedTurnStillMovesTheSession(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end"}, nil
			}
			evs := append(historyTurn("t1", "t1", "q1", "a1"), historyTurn("t5", "t5", "q5", "a5")...)
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "after:t5", Events: evs}, nil
		}
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.up.waitFor(t, "two turns", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, false), []string{"q1", "q2"})
	})
	r.waitUntil("idle", func() bool {
		_, st, _ := hubView(r.up.snapshot(), sid)
		return st != pb.HostStatus_HOST_STATUS_WORKING
	})
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	r.up.waitFor(t, "reloaded", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, true), []string{"q1", "q5"})
	})
	pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t5", NativeAnchor: "t5", Prompt: "q5"})
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t5", Status: "completed", CtxTokens: 777, CtxWindow: 200000})
	r.up.waitFor(t, "t5's usage", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if m := ev.GetItemsReport().GetMeta(); m != nil && m.GetContextTokens() == 777 {
				return true
			}
		}
		return false
	})
	r.waitUntil("t5 over", func() bool {
		_, st, _ := hubView(r.up.snapshot(), sid)
		return st != pb.HostStatus_HOST_STATUS_WORKING
	})
	time.Sleep(200 * time.Millisecond)
	if p := prompts(r.up.snapshot(), sid, false); !slices.Equal(p, []string{"q1", "q5"}) {
		t.Fatalf("turns shown after the live frames: %v", p)
	}
	ends := 0
	for _, ev := range r.up.snapshot() {
		rep := ev.GetItemsReport()
		if rep == nil || rep.GetSessionId() != sid {
			continue
		}
		if rep.GetRewritten() {
			ends = 0
		}
		for _, it := range rep.GetItems() {
			if it.GetTurnEnd() {
				ends++
			}
		}
	}
	if ends != 2 {
		t.Fatalf("turn ends shown after the reload: %d, want 2 (t1, t5)", ends)
	}
}

// recordStat is the session record file's stat.
func (r *v4Rig) recordStat() os.FileInfo {
	r.t.Helper()
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	if len(recs) != 1 {
		r.t.Fatalf("session records: %v", recs)
	}
	fi, err := os.Stat(recs[0])
	if err != nil {
		r.t.Fatal(err)
	}
	return fi
}

// An interrupt cuts the reload's read short; it reads again, and when that
// read works the conversation is the reloaded one, with no notice.
func TestJ9FixInterruptedReloadReadsAgain(t *testing.T) {
	var reads atomic.Int32
	reading := make(chan struct{})
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryCtxFn = func(ctx context.Context, historyID, cursor string) (*runtime.HistoryBatch, error) {
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "after:t1"}, nil
			}
			if reads.Add(1) == 1 {
				close(reading)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "after:t1", Events: historyTurn("t1", "t1", "q1", "a1")}, nil
		}
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.up.waitFor(t, "2 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 2 })
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	<-reading
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.ref}}}); err != nil {
		t.Fatal(err)
	}
	r.up.waitFor(t, "reloaded", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, true), []string{"q1"})
	})
	if n := reads.Load(); n != 2 {
		t.Fatalf("reads %d, want 2", n)
	}
	texts := runtimeenv.UserTextsForTest()
	for _, n := range r.notices() {
		if n == texts["history_reload_interrupted"] || n == texts["history_reload_failed"] || n == texts["history_reload_partial"] {
			t.Fatalf("notice after a read that worked: %q", n)
		}
	}
}
