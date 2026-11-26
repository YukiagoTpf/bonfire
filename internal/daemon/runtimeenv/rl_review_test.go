package runtimeenv_test

// Review round 5: RuntimeEnv reload after FullRewrite (B) against the Codex
// adapter's round-4 follow-ups (A). Each test fails on e3abd1e + 0076b3c.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A turn that starts after the revert and is finished by the time the
// reload reads the transcript comes twice: once from ReadHistory, once from
// the live stream queued behind the reload. Its prompt shows twice and its
// TurnID becomes ambiguous, so it can no longer be rewound to.
func TestRLLiveTurnDuringReloadDuplicated(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end"}, nil
			}
			// By the time the short app-server reads, t5 (sent right after the
			// revert) has finished: it is in the transcript.
			evs := append(historyTurn("t1", "t1", "q1", "a1"), historyTurn("t5", "t5", "q5", "a5")...)
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end", Events: evs}, nil
		}
		ad.afterFullRewrite = func() {
			// The live frames of t5, read after the FullRewrite event.
			pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t5", NativeAnchor: "t5", Prompt: "q5"})
			pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t5", Status: "completed"})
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
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	time.Sleep(200 * time.Millisecond)
	if got := prompts(r.up.snapshot(), sid, false); !slices.Equal(got, []string{"q1", "q5"}) {
		t.Errorf("conversation after the reload: %v, want [q1 q5]", got)
	}
	_, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t5", DryRun: true}}})
	if err != nil {
		t.Errorf("t5 cannot be rewound to: %v", err)
	}
}

// Rewinding while a turn runs: the reload drops the running turn (Codex
// does not list an inProgress turn), and its live TurnStarted was handled
// before the reload, so nothing records it again. When it ends it is not
// in turns.jsonl and cannot be rewound or forked to.
func TestRLRunningTurnLostByReload(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
			if cursor != "" {
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "end"}, nil
			}
			return &runtime.HistoryBatch{HistoryID: "th", Cursor: "after:t1", Events: historyTurn("t1", "t1", "q1", "a1")}, nil
		}
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"1", "2"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.turnStart("t4", "", "q4")
	r.up.waitFor(t, "3 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 3 })
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
		t.Fatal(err)
	}
	r.up.waitFor(t, "reloaded", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, sid, true), []string{"q1"})
	})
	pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t4", Status: "completed"})
	r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t4", DryRun: true}}}); err != nil {
		t.Errorf("the turn running across the reload is unknown: %v (code %v)", err, protocol.CodeOf(err))
	}
	tl, _ := filepath.Glob(filepath.Join(r.stateDir, "sessions", "*.turns.jsonl"))
	if len(tl) == 1 {
		b, _ := os.ReadFile(tl[0])
		if !strings.Contains(string(b), `"turn_id":"t4"`) {
			t.Errorf("turns.jsonl lost t4: %s", b)
		}
	}
}

// Codex merges a turn/start into a running turn it had not announced and the
// adapter reports it as a steer (Send -> DispositionSteered, then QueueEvent
// with the message's ClientMsgID). RuntimeEnv never noted it as a steer it
// sent, so when that turn ends without reading it (Discarded) the message is
// dropped: the queue had already dequeued it, nothing sends it again.
func TestRLMergedStartDiscardedIsLost(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" && in.EffectiveWhen() == runtime.WhenNowIfIdle {
				return &runtime.SendResult{MessageID: "qa", Disposition: runtime.DispositionSteered}, nil, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.waitQueued("A")
	// t0 ends; the drain's turn/start lands in a turn of the agent's own (t1)
	// that started in the gap and is merged into it.
	r.turnEnd("t0")
	r.waitUntil("A sent", func() bool { return len(r.sendsOf("qa")) == 1 })
	r.turnStart("t1", "", "")
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueQueued), Text: "A"})
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueDiscarded), Text: "A"})
	r.turnEnd("t1")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.sendsOf("qa")) >= 2 {
			return
		}
		if q, _, _ := hubView(r.up.snapshot(), r.ref.GetSessionId()); slices.Contains(q, "A") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("a merged turn/start handed back as Discarded was dropped: sends %d, queue file %v", len(r.sendsOf("qa")), r.queueFile())
}

// A steer restored by Codex Attach has no text (storedSteer keeps none:
// "RuntimeEnv has it by ClientMsgID"). RuntimeEnv does not: it dequeued it
// before sending, and requeueUntakenSteer drops a Discarded steer whose Text
// is empty. (After a real restart sentSteers, in memory only, is empty too.)
func TestRLRestoredSteerDiscardedWithoutTextIsLost(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("S", "steer", "qs"); err != nil {
		t.Fatal(err)
	}
	// What the Codex adapter emits for that steer after Attach when the turn
	// ends without reading it.
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueQueued)})
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueDiscarded)})
	r.turnEnd("t0")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.sendsOf("qs")) >= 2 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("a restored steer handed back without text was dropped (sends %d)", len(r.sendsOf("qs")))
}

// The reload reads every page; when a later page fails (Codex: one short
// app-server per page, 50 turns each, each bounded by importTimeout), the
// pages read so far are ingested as the whole transcript: later turns vanish
// from the conversation and turns.jsonl with no notice to the user.
func TestRLReloadPartialPageSilentlyTruncates(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.caps.RewindConversation = true
		ad.rewindFullRewrite = true
		ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
			switch cursor {
			case "":
				return &runtime.HistoryBatch{HistoryID: "th", Cursor: "page:2", Events: historyTurn("t1", "t1", "q1", "a1")}, nil
			default:
				return nil, context.DeadlineExceeded
			}
		}
	})
	sid := r.ref.GetSessionId()
	for _, n := range []string{"1", "2", "3"} {
		pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
		pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
	}
	r.up.waitFor(t, "3 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 3 })
	if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t3"}}}); err != nil {
		t.Fatal(err)
	}
	// The transcript now holds t1 and t2 (page 2 has t2), but page 2 failed.
	r.up.waitFor(t, "reload", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, true)) > 0 })
	time.Sleep(100 * time.Millisecond)
	if !slices.Contains(r.notices(), "对话已经改写，但没能重新读出对话记录，这里显示的内容可能不全；会话可以照常使用") {
		t.Fatalf("a reload cut short by a failed page told the user nothing; conversation %v", prompts(r.up.snapshot(), sid, false))
	}
}
