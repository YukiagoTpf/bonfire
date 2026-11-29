package runtimeenv_test

// Joint review 9 (runtimeenv r8 + reload2, Codex fix5) repros.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A rewind while a turn runs with two messages queued. Codex ends the
// running turn interrupted first, the drain sends the first queued message
// once the revert is through, and by the time the reload's short app-server
// reads the transcript that turn has finished, so the reload lists it. Its
// live TurnStarted and TurnEnded are then skipped (skipReloadedEvent), but
// the drain had already set the session WORKING and waits for that TurnEnded
// to send the next one: the second message is never sent and the session
// stays WORKING.
func TestJ9ReloadSkipsTheTurnEndTheDrainWaitsFor(t *testing.T) {
	release := make(chan struct{})
	var r *v4Rig
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end"}, nil
			}
			evs := append(historyTurn("t1", "t1", "q1", "a1"), historyTurn("t5", "t5", "q5", "a5")...)
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "after:t5", Events: evs}, nil
		}
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" {
				<-release // Codex takes the turn/start after the revert
			}
			return nil, nil, false
		}
		ad.afterFullRewrite = func() { close(release) }
		ad.busyUntilTurnStarts = true // as the adapters are: busy until the turn it started shows
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t3", NativeAnchor: "t3", Prompt: "q3"})
	// WORKING alone may still be t1's or t2's: queued then, qa would be sent
	// at once and block on release while holding the session.
	r.up.waitFor(t, "t3 working", func(evs []*pb.Envelope) bool {
		_, st, _ := hubView(evs, sid)
		return st == pb.HostStatus_HOST_STATUS_WORKING && slices.Equal(prompts(evs, sid, false), []string{"q1", "q2", "q3"})
	})
	r.mustQueue("q5", "qa")
	r.mustQueue("q6", "qb")
	// Codex ends the running turn interrupted before the revert result.
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "interrupted"})
	r.waitUntil("qa on its way", func() bool {
		r.ad.mu.Lock()
		defer r.ad.mu.Unlock()
		return r.ad.sendAttempts >= 1
	})
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	r.waitUntil("qa sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	r.up.waitFor(t, "reloaded", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, true), []string{"q1", "q5"})
	})
	time.Sleep(300 * time.Millisecond)
	t.Logf("before t5 frames: sent=%v attempts=%d", r.sentIDs(), func() int { r.ad.mu.Lock(); defer r.ad.mu.Unlock(); return r.ad.sendAttempts }())
	// t5's live frames, behind the reload.
	pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t5", NativeAnchor: "t5", Prompt: "q5", ClientMsgID: "qa"})
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t5", Status: "completed"})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(r.sendsOf("qb")) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	_, st, sts := hubView(r.up.snapshot(), sid)
	t.Logf("prompts=%v statuses=%v sent=%v", prompts(r.up.snapshot(), sid, false), sts, r.sentIDs())
	if len(r.sendsOf("qb")) == 0 {
		t.Fatalf("the second queued message was never sent after t5 ended (hub status %v, queue file %v)", st, r.queueFile())
	}
}

// Steers the agent took and finished (QueueCompleted, as Codex and Claude
// report) are never forgotten: sentSteers keeps them with their text until
// the 256 / 1 MiB bound, and the whole map is rewritten (and fsynced) with
// the session record on every send, hand-back and checkpoint flush (about
// once a second while the agent streams).
func TestJ9FinishedSteersStayInTheRecord(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	big := strings.Repeat("x", 64<<10)
	for i := range 20 {
		id := fmt.Sprintf("s%02d", i)
		if _, err := r.send(big+id, "steer", id); err != nil {
			t.Fatal(err)
		}
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(runtime.QueueQueued)})
		pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: id, State: string(runtime.QueueCompleted)})
	}
	r.turnEnd("t0")
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	time.Sleep(1500 * time.Millisecond) // a checkpoint flush
	recs, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.json"))
	size := int64(0)
	for _, p := range recs {
		if fi, err := os.Stat(p); err == nil && fi.Size() > size {
			size = fi.Size()
		}
	}
	if got := r.savedSentSteers(); len(got) > 0 {
		t.Fatalf("%d finished steers still in the session record (%d bytes on disk): %v", len(got), size, got[:min(3, len(got))])
	}
}

// The user stops the turn while the reload after a revert is still reading
// (the short app-server is slow). The interrupt cancels the read, and the
// reload takes the cancelled read for an unreadable transcript: the whole
// conversation is cleared and turns.jsonl emptied, the running turn with
// it, and nothing reads it again. The agent still has the turns; Bonfire
// can no longer rewind or fork to any of them.
func TestJ9InterruptDuringReloadForgetsTheConversation(t *testing.T) {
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
				<-ctx.Done() // slow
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
	// A new turn after the revert, stopped by the user while the read runs.
	r.turnStart("t5", "", "q5")
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.ref}}}); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t5", Status: "interrupted"})
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	time.Sleep(500 * time.Millisecond)
	_, err1 := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t1", DryRun: true}}})
	_, err5 := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t5", DryRun: true}}})
	if err1 != nil || err5 != nil {
		t.Fatalf("after an interrupt during the reload: t1 rewind %v, t5 rewind %v (reads %d, prompts shown %v)", err1, err5, reads.Load(), prompts(r.up.snapshot(), sid, true))
	}
}

// The RuntimeEnv half of TestJ9AttachedLongSteerHandedBackCut (codex): a
// long steer, the daemon restarts, the adapter hands it back with the cut
// text it kept in its checkpoint. sentSteers has the whole text on disk,
// but a non-empty hand-back text wins, so the cut words are queued and
// sent again.
func TestJ9RestartedLongSteerRequeuedCut(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	long := strings.Repeat("abcdefghij", 1024)
	if _, err := r.send(long, "steer", "s1"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "s1", State: string(runtime.QueueQueued)})
	time.Sleep(100 * time.Millisecond)
	r.restart()
	cut := long[:4056] + fmt.Sprintf("\n[cut: %d more bytes]", len(long)-4056) // codex cutText
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "s1", State: string(runtime.QueueDiscarded), Text: cut})
	r.waitUntil("requeued", func() bool { return len(r.queueFile()) == 1 })
	if got, _ := r.queueFile()[0]["text"].(string); got != long {
		t.Fatalf("requeued %d of %d bytes, ending %q", len(got), len(long), got[max(0, len(got)-25):])
	}
}
