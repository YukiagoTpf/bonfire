package runtimeenv_test

// Tests for the reload review (FullRewrite reload after a Codex revert).

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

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
