package runtimeenv_test

// Tests for the review 11 fixes.

import (
	"context"
	"fmt"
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

// While the reload after a rewind reads (slowly), the running turn streams
// 1200 deltas, more than the Codex runner's event buffer: the reload
// still finishes well within its time, and the deltas all arrive, in
// order.
func TestJ11FixReloadReadsWhileATurnStreams(t *testing.T) {
	r := j10setup(t)
	r.env.HandleEvent(r.ctx, &pb.Envelope{Body: &pb.Envelope_WatchLive{WatchLive: &pb.WatchLive{Session: r.ref, On: true}}})
	r.srv.mu.Lock()
	r.srv.autoFinish = func(text string) bool { return text != "q3" && text != "q5" }
	r.srv.mu.Unlock()
	release := make(chan struct{})
	reading := make(chan struct{}, 4)
	var calls int
	var cmu sync.Mutex
	r.srv.beforeList = func(ctx context.Context) {
		cmu.Lock()
		calls++
		n := calls
		cmu.Unlock()
		if n == 1 {
			reading <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	<-reading
	r.mustUntil("q5 started", func() bool { return r.startedCount("q5") == 1 })
	time.Sleep(100 * time.Millisecond)
	r.srv.mu.Lock()
	tid := r.srv.run.id
	r.srv.mu.Unlock()
	var want strings.Builder
	for i := range 1200 {
		d := fmt.Sprintf("d%d ", i)
		want.WriteString(d)
		r.srv.push(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": r.srv.thread, "turnId": tid, "itemId": "m-" + tid, "delta": d}})
	}
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	close(release)
	r.mustUntil("reloaded", func() bool { return len(prompts(r.up.snapshot(), r.sid(), true)) > 0 })
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the reload took %v after its read was let go", d)
	}
	for _, n := range r.notices() {
		if strings.Contains(n, "超时") || strings.Contains(n, "一部分") || strings.Contains(n, "打断") {
			t.Fatalf("notice %s", n)
		}
	}
	tail := func() string {
		last := ""
		for _, ev := range r.up.snapshot() {
			if lt := ev.GetLiveTail(); lt != nil && lt.GetSession().GetSessionId() == r.sid() && lt.GetTurnId() != "" {
				last = lt.GetText()
			}
		}
		return last
	}
	if !r.waitUntil("all the deltas", 5*time.Second, func() bool { return tail() == want.String() }) {
		got := tail()
		t.Fatalf("live text %d bytes, want %d; starts %q", len(got), want.Len(), got[:min(len(got), 40)])
	}
	r.srv.finishRunning("completed")
	r.mustUntil("q6 done", func() bool {
		return r.startedCount("q6") == 1 && r.status() == pb.HostStatus_HOST_STATUS_DONE && r.queueLen() == 0
	})
}

// More events than a reload may hold back while it reads: the reload ends
// as one cut short (the conversation stays, the user is told), and every
// event is then handled, in order.
func TestJ11FixReloadBacklogBounded(t *testing.T) {
	defer runtimeenv.SetReloadBacklogForTest(50)()
	reading := make(chan struct{})
	var once sync.Once
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryCtxFn = func(ctx context.Context, historyID, cursor string) (*runtime.HistoryBatch, error) {
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "after:t1"}, nil
			}
			once.Do(func() { close(reading) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
	})
	sid := r.ref.GetSessionId()
	r.env.HandleEvent(r.ctx, &pb.Envelope{Body: &pb.Envelope_WatchLive{WatchLive: &pb.WatchLive{Session: r.ref, On: true}}})
	for _, n := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.up.waitFor(t, "2 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 2 })
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	<-reading
	r.turnStart("t5", "", "q5")
	var want strings.Builder
	for i := range 120 {
		d := fmt.Sprintf("d%d ", i)
		want.WriteString(d)
		pushWire(r.h.tr, wireMsg{Type: "text_delta", TurnID: "t5", Delta: d})
	}
	r.waitNotice(runtimeenv.UserTextsForTest()["history_reload_partial"])
	// The conversation stays, and t5 comes once the loop reads on.
	r.up.waitFor(t, "the conversation kept, then t5", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, false), []string{"q1", "q2", "q5"})
	})
	tail := func() string {
		last := ""
		for _, ev := range r.up.snapshot() {
			if lt := ev.GetLiveTail(); lt != nil && lt.GetSession().GetSessionId() == sid && lt.GetTurnId() != "" {
				last = lt.GetText()
			}
		}
		return last
	}
	r.waitUntil("all the deltas", func() bool { return tail() == want.String() })
}

// An interrupt whose answer is slow ends the reload after the grace
// anyway: the read again starts while the answer is still out.
func TestJ11FixSlowInterruptEndsTheReload(t *testing.T) {
	var reads atomic.Int32
	reading := make(chan struct{})
	release := make(chan struct{})
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.interruptFn = func() error {
			<-release
			return nil
		}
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
	defer close(release)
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
	r.turnStart("t5", "", "q5")
	go func() {
		_, _ = r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.ref}}})
	}()
	r.waitUntilFor("the read again", 2*time.Second, func() bool { return reads.Load() == 2 })
	r.up.waitFor(t, "reloaded", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, false), []string{"q1", "q5"})
	})
}
