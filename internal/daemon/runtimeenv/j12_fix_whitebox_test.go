package runtimeenv

// White-box tests for the review 12 fixes.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// An idle release or a close while a hand-back is held: the final write
// keeps the checkpoint on disk (errHeldBack), so the holder is not acked
// past it.
func TestJ12FixHeldFinalWriteIsNotAcked(t *testing.T) {
	for _, reason := range []runtime.CloseReason{runtime.CloseIdleReleased, runtime.CloseNormal} {
		t.Run(string(reason), func(t *testing.T) {
			env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
			if err != nil {
				t.Fatal(err)
			}
			ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "j12-" + string(reason)}
			s := &rtSession{
				key: "s_j12", id: ref.SessionID(), ref: ref, holderID: "h-j12", cwd: "/tmp",
				lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j12", LastSeq: 5},
				pendingPersist: true,
			}
			env.mu.Lock()
			env.sessions[s.id] = s
			env.mu.Unlock()
			env.flushPendingCheckpoint(s, nil, true)
			env.mu.Lock()
			s.settling = map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}}
			s.lastCheckpoint = &runtime.RunnerState{Version: 1, Ref: ref, HolderID: "h-j12", LastSeq: 20}
			env.mu.Unlock()
			tr := runtimetest.NewManualTransport()
			dt := newDurableTransport(tr, 20)
			env.handleSessionClosed(context.Background(), s, nil, dt, runtime.SessionClosedEvent{Reason: reason}, env.now())
			if acked := tr.AckedSeq(); acked > 5 {
				t.Fatalf("acked %d past the checkpoint on disk (5)", acked)
			}
		})
	}
}

// For the drain, an entry that is no longer the head (a hand-back came in
// front of it since it looked) is not marked sending; a send-now of one
// anywhere in the queue is.
func TestJ12FixSetQueueSendingOnlyTheHead(t *testing.T) {
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{key: "s_j12h", id: "pi:j12h", ref: runtime.SessionRef{Agent: runtime.KindPi, NativeID: "j12h"}, cwd: "/tmp",
		queue: []queuedMsg{{ClientMsgID: "qb", Text: "B", Steer: true, State: queueStateQueued}, {ClientMsgID: "qa", Text: "A", State: queueStateQueued}}}
	if err := env.setQueueSending(s, "qa", "A", true); err != errQueueHeadGone {
		t.Fatalf("drain mark of a second entry: %v", err)
	}
	if err := env.setQueueSending(s, "qa", "A", false); err != nil {
		t.Fatalf("send-now mark: %v", err)
	}
	if s.queue[1].State != queueStateSending {
		t.Fatalf("state %q", s.queue[1].State)
	}
}
