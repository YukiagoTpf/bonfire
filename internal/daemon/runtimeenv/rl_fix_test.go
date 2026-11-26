package runtimeenv_test

// Tests for the reload review (FullRewrite reload after a Codex revert).

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// An import whose later page cannot be read shows what was read and says
// it is not all.
func TestRLImportCutShortSaysSo(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
		if cursor == "" {
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "p2", Events: historyTurn("h:u1", "u1", "q1", "a1")}, nil
		}
		return nil, errors.New("read failed")
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:imp-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	up.waitFor(t, "partial import and its notice", func(evs []*pb.Envelope) bool {
		if !slices.Equal(prompts(evs, sid, false), []string{"q1"}) {
			return false
		}
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.GetText() == "没能读出全部对话记录，这里只显示了前面一部分；会话可以照常使用" {
					return true
				}
			}
		}
		return false
	})
}

// A wake whose whole-transcript reload (unstable anchors) is cut short
// keeps the conversation as shown instead of replacing it with part of it.
func TestRLCatchUpReloadCutShortKeepsTheConversation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	ad := newFakeAdapter(runtime.KindClaude)
	var continued atomic.Bool
	ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
		all := append(historyTurn("h:0", "", "q1", "a1"), historyTurn("h:1", "", "q2", "a2")...)
		switch {
		case !continued.Load():
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c2", UnstableAnchors: true, Events: map[string][]runtime.Event{"": all, "c2": nil}[cursor]}, nil
		case cursor == "c2":
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c3", UnstableAnchors: true, Events: historyTurn("h:2", "", "q3", "a3")}, nil
		case cursor == "":
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "p2", UnstableAnchors: true, Events: all[:3]}, nil
		}
		return nil, errors.New("read failed")
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:imp-2"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	up.waitFor(t, "imported", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, ref.GetSessionId(), false), []string{"q1", "q2"})
	})
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}}); err != nil {
		t.Fatal(err)
	}
	continued.Store(true)
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "back"}}}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range up.snapshot() {
		if rep := ev.GetItemsReport(); rep.GetRewritten() {
			t.Fatalf("a cut-short reload replaced the conversation: %v", prompts(up.snapshot(), ref.GetSessionId(), true))
		}
	}
}

// A drained message the agent took into its running turn (Steered) and
// handed back while the Send was still under way stays at the head and
// goes again, not lost with the queue entry the send would have removed.
func TestRLMergedStartHandedBackDuringTheSend(t *testing.T) {
	var r *v4Rig
	r = newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qa" && in.EffectiveWhen() == runtime.WhenNowIfIdle && len(r.sendsOf("qa")) == 0 {
				pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qa", State: string(runtime.QueueDiscarded), Text: "A"})
				time.Sleep(150 * time.Millisecond)
				return &runtime.SendResult{MessageID: "qa", Disposition: runtime.DispositionSteered}, nil, true
			}
			return nil, nil, false
		}
	})
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	r.mustQueue("A", "qa")
	r.mustQueue("B", "qb")
	r.turnEnd("t0")
	r.waitUntil("A tried", func() bool { return len(r.sendsOf("qa")) >= 1 })
	r.waitNotice("agent 没有收下这条插话，已排到下一轮开头")
	// It went again, ahead of B.
	r.waitUntil("A sent again", func() bool { return len(r.sendsOf("qa")) == 2 })
	if len(r.sendsOf("qb")) != 0 {
		t.Fatal("B went before the handed-back A")
	}
}

// A message sent straight from the App (not queued) that the agent takes
// into its running turn and hands back later goes to the queue.
func TestRLMergedAppSendHandedBack(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
		ad.sendFn = func(in runtime.TurnInput) (*runtime.SendResult, error, bool) {
			if in.ClientMsgID == "qm" && in.EffectiveWhen() == runtime.WhenNowIfIdle {
				return &runtime.SendResult{MessageID: "qm", Disposition: runtime.DispositionSteered}, nil, true
			}
			return nil, nil, false
		}
	})
	if _, err := r.send("M", "now_if_idle", "qm"); err != nil {
		t.Fatal(err)
	}
	r.turnStart("t1", "", "")
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qm", State: string(runtime.QueueDiscarded)})
	r.waitQueued("M")
}

// A reload after a rewrite is bounded as a whole, and an interrupt ends it
// at once: the events after it are not held up behind a slow transcript.
func TestRLReloadBoundedAndEndedByInterrupt(t *testing.T) {
	for _, how := range []string{"interrupt", "timeout"} {
		t.Run(how, func(t *testing.T) {
			if how == "timeout" {
				defer runtimeenv.SetReloadTimeoutForTest(300 * time.Millisecond)()
			}
			reading := make(chan struct{})
			var once sync.Once
			r := newV4Rig(t, runtime.KindCodex, func(ad *fakeAdapter) {
				ad.caps.RewindConversation = true
				ad.rewindFullRewrite = true
				ad.readHistoryCtxFn = func(ctx context.Context, historyID, cursor string) (*runtime.HistoryBatch, error) {
					once.Do(func() { close(reading) })
					<-ctx.Done() // a transcript that never comes
					return nil, ctx.Err()
				}
			})
			sid := r.ref.GetSessionId()
			for _, n := range []string{"1", "2"} {
				pushWire(r.h.tr, wireMsg{Type: "turn_start", TurnID: "t" + n, NativeAnchor: "t" + n, Prompt: "q" + n})
				pushWire(r.h.tr, wireMsg{Type: "turn_end", TurnID: "t" + n, Status: "completed"})
			}
			r.up.waitFor(t, "2 turns", func(evs []*pb.Envelope) bool { return len(prompts(evs, sid, false)) == 2 })
			r.turnStart("t3", "", "q3")
			r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
			if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t2"}}}); err != nil {
				t.Fatal(err)
			}
			<-reading
			start := time.Now()
			if how == "interrupt" {
				if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.ref}}}); err != nil {
					t.Fatal(err)
				}
			}
			r.turnEnd("t3") // what the interrupt brings
			r.waitStatus(pb.HostStatus_HOST_STATUS_DONE)
			// The interrupt ends the read; one short read again (2 s) may
			// follow, never the whole 20 s.
			if w := time.Since(start); w > 4*time.Second {
				t.Fatalf("the turn end waited %v behind the reload", w)
			}
			if how == "interrupt" {
				r.waitNotice("对话已经改写，重新读取对话记录被打断，这里显示的可能还是改写前的内容；会话可以照常使用")
			} else {
				r.waitNotice("对话已经改写，重新读取对话记录超时，这里显示的可能还是改写前的内容；会话可以照常使用")
			}
			// The conversation stays: q1 and q2 can still be rewound to.
			if _, err := r.env.HandleRequest(r.ctx, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: r.ref, TurnId: "t1", DryRun: true}}}); err != nil {
				t.Fatalf("the conversation went with the unfinished reload: %v", err)
			}
		})
	}
}

// The same for an adapter that starts over (Reset) on catch-up.
func TestRLCatchUpResetCutShortKeepsTheConversation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	ad := newFakeAdapter(runtime.KindClaude)
	var continued atomic.Bool
	ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
		all := append(historyTurn("h:u1", "u1", "q1", "a1"), historyTurn("h:u2", "u2", "q2", "a2")...)
		switch {
		case !continued.Load() && cursor == "":
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c2", Events: all}, nil
		case !continued.Load():
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c2"}, nil
		case cursor == "c2":
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "p2", Reset: true, Events: all[:3]}, nil
		}
		return nil, errors.New("read failed")
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:imp-3"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	up.waitFor(t, "imported", func(evs []*pb.Envelope) bool {
		return slices.Equal(prompts(evs, ref.GetSessionId(), false), []string{"q1", "q2"})
	})
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}}); err != nil {
		t.Fatal(err)
	}
	continued.Store(true)
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "back"}}}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range up.snapshot() {
		if ev.GetItemsReport().GetRewritten() {
			t.Fatal("a cut-short start-over replaced the conversation")
		}
	}
}

// An idle release whose read to the end is cut short leaves the position
// stale: the next wake does not catch up from the page reached (the rest
// was reported live and would come again).
func TestRLSyncCutShortLeavesThePositionStale(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	ad := newFakeAdapter(runtime.KindClaude)
	var released atomic.Bool
	ad.readHistoryFn = func(historyID, cursor string) (*runtime.HistoryBatch, error) {
		switch {
		case cursor == "":
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c1", Events: historyTurn("h:u1", "u1", "q1", "a1")}, nil
		case cursor == "c1" && !released.Load():
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c1"}, nil
		case cursor == "c1":
			// The live turns, then a page that cannot be read.
			return &runtime.HistoryBatch{HistoryID: "h", Cursor: "c2", Events: historyTurn("h:u2", "u2", "live", "x")}, nil
		}
		return nil, errors.New("read failed")
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: "runtime", Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:imp-4"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	up.waitFor(t, "imported", func(evs []*pb.Envelope) bool {
		return len(prompts(evs, ref.GetSessionId(), false)) >= 1
	})
	released.Store(true)
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}}); err != nil {
		t.Fatal(err)
	}
	ad.mu.Lock()
	ad.historyReads = nil
	ad.mu.Unlock()
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "back"}}}); err != nil {
		t.Fatal(err)
	}
	ad.mu.Lock()
	reads := slices.Clone(ad.historyReads)
	ad.mu.Unlock()
	if len(reads) != 0 {
		t.Fatalf("caught up from a position read only part way: reads %q", reads)
	}
}

// A steer the user cancelled, reported without its words, is still named
// in the notice: they are the ones it was sent with.
func TestRLCancelledSteerWithoutTextIsNamed(t *testing.T) {
	r := newV4Rig(t, runtime.KindCodex, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("整理日志", "steer", "qs"); err != nil {
		t.Fatal(err)
	}
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "qs", State: string(runtime.QueueCancelled)})
	r.waitNotice("插话已取消，没有发出：「整理日志」")
}
