package runtimeenv

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// While a hand-back waits for its entry's send to settle, no checkpoint
// past it is saved (nor acked): a crash then replays the hand-back. Once
// it is handled the pending checkpoint goes out.
func TestJ9HeldHandBackHoldsTheCheckpoint(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{
		key: "s_j9", id: "claude:j9-1", ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "j9-1"},
		holderID: "h-j9", cwd: "/tmp",
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "j9-1"}, HolderID: "h-j9", LastSeq: 7},
		pendingPersist: true,
		settling:       map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}},
	}
	env.flushPendingCheckpoint(s, nil, true)
	if _, err := os.Stat(sessionRecordPath(stateDir, s.key)); err == nil {
		t.Fatal("a checkpoint past a held hand-back was saved")
	}
	s.settling["qa"] = nil // settling, nothing held
	env.flushPendingCheckpoint(s, nil, true)
	if _, err := os.Stat(sessionRecordPath(stateDir, s.key)); err != nil {
		t.Fatalf("the pending checkpoint did not go out once nothing was held: %v", err)
	}
}

// An attachment with no blob (a transcript's image on the computer) is not
// offered to the App.
func TestJ9AttachmentsWithoutBlobLeftOut(t *testing.T) {
	got := toProtoAttachments([]runtime.Attachment{{Name: "shot.png", Path: "/home/me/shot.png"}, {BlobID: "b1", Name: "a.png"}}, nil)
	if len(got) != 1 || got[0].GetBlobId() != "b1" {
		t.Fatalf("attachments %v", got)
	}
	if toProtoAttachments([]runtime.Attachment{{Path: "/home/me/x.png"}}, nil) != nil {
		t.Fatal("only blobless attachments still listed")
	}
}

// A hand-back of an entry its send just took out waits until the take has
// gone to the hub (finishSettled): queued again before that, the hub would
// see it re-added before it saw it leave, and drop it.
func TestJ9HandBackWaitsForTheSettle(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{
		key: "s_j9s", id: "claude:j9-2", ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "j9-2"},
		holderID: "h-j9", cwd: "/tmp",
		queue:      []queuedMsg{{ClientMsgID: "qa", Text: "A", Steer: true}},
		sentSteers: map[string]sentSteer{"qa": {Text: "A"}},
	}
	ctx := context.Background()
	env.mu.Lock()
	q, ok := takeSettledLocked(s, "qa")
	env.mu.Unlock()
	if !ok {
		t.Fatal("not taken")
	}
	env.requeueUntakenSteer(ctx, s, runtime.QueueEvent{ClientMsgID: "qa", State: runtime.QueueDiscarded, Text: "A"})
	env.mu.Lock()
	early := len(s.queue)
	env.mu.Unlock()
	if early != 0 {
		t.Fatal("handed back into the queue before its take was told")
	}
	env.finishSettled(ctx, s, q)
	env.mu.Lock()
	defer env.mu.Unlock()
	if len(s.queue) != 1 || s.queue[0].ClientMsgID != "qa" || len(s.settling) != 0 {
		t.Fatalf("after the settle: queue %v settling %v", s.queue, s.settling)
	}
}

// The live start of a turn the reload already read still takes the queued
// message it carries out of the queue (a head left "sending" when the
// session closed during its send, say).
func TestJ9ReloadedTurnStartTakesItsEntry(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{
		key: "s_j9t", id: "claude:j9-3", ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "j9-3"},
		holderID: "h-j9", cwd: "/tmp",
		queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateSending}, {ClientMsgID: "qb", Text: "B"}},
	}
	env.reloadedTurnStarted(context.Background(), s, runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{TurnID: "t5"}, ClientMsgID: "qa"}, env.now())
	env.mu.Lock()
	defer env.mu.Unlock()
	if len(s.queue) != 1 || s.queue[0].ClientMsgID != "qb" || !s.turnActive {
		t.Fatalf("queue %v, turn active %v", s.queue, s.turnActive)
	}
}
