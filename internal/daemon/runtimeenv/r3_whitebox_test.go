package runtimeenv

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// TestReview2PersistNeverMixesWhiteboxFresherAndSkipOlder directly exercises the
// two persistSessionStateErr guards so mutations r6-no-fresher and
// r6-no-skip-older cannot survive.
func TestReview2PersistNeverMixesWhiteboxFresherAndSkipOlder(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}

	s := &rtSession{
		key:      "s_r6",
		id:       "claude:r6-1",
		ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "r6-1"},
		holderID: "h-r6",
		cwd:      "/tmp",
		lastCheckpoint: &runtime.RunnerState{
			Version:      1,
			Ref:          runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "r6-1"},
			HolderID:     "h-r6",
			LastSeq:      5,
			AdapterState: json.RawMessage(`{"tag":"fresh-5"}`),
		},
	}

	// 1. Out-of-band persist carrying stale (LastSeq=1, AdapterState=stale-1)
	// while s.lastCheckpoint is already (LastSeq=5, fresh-5): MUST adopt the
	// complete fresher checkpoint (kills r6-no-fresher)!
	stale := runtime.RunnerState{
		Version:      1,
		Ref:          s.ref,
		HolderID:     "h-r6",
		LastSeq:      1,
		AdapterState: json.RawMessage(`{"tag":"stale-1"}`),
	}
	if err := env.persistSessionStateErr(s, stale); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(sessionRecordPath(stateDir, s.key))
	if err != nil {
		t.Fatal(err)
	}
	var rec SessionRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.State.LastSeq != 5 || string(rec.State.AdapterState) != `{"tag":"fresh-5"}` {
		t.Fatalf("r6-no-fresher violated: persisted LastSeq=%d AdapterState=%s, want 5 fresh-5",
			rec.State.LastSeq, string(rec.State.AdapterState))
	}

	// 2. Now clear s.lastCheckpoint and try persisting an older seq=2 while
	// s.persistedSeq==5 for the same holder: MUST skip the write completely so
	// disk never regresses from 5 -> 2 (kills r6-no-skip-older)!
	s.lastCheckpoint = nil
	older := runtime.RunnerState{
		Version:      1,
		Ref:          s.ref,
		HolderID:     "h-r6",
		LastSeq:      2,
		AdapterState: json.RawMessage(`{"tag":"older-2"}`),
	}
	if err := env.persistSessionStateErr(s, older); err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(sessionRecordPath(stateDir, s.key))
	if err != nil {
		t.Fatal(err)
	}
	var rec2 SessionRecord
	if err := json.Unmarshal(b2, &rec2); err != nil {
		t.Fatal(err)
	}
	if rec2.State.LastSeq != 5 || string(rec2.State.AdapterState) != `{"tag":"fresh-5"}` {
		t.Fatalf("r6-no-skip-older violated: disk regressed to LastSeq=%d AdapterState=%s, want 5 fresh-5",
			rec2.State.LastSeq, string(rec2.State.AdapterState))
	}
}

// TestReview2ShutdownSinglePersistCountWhitebox counts exact saveSessionRecord
// calls during Env.Shutdown (kills r12-double-persist).
func TestReview2ShutdownSinglePersistCountWhitebox(t *testing.T) {
	ctx := context.Background()
	stateDir := filepath.Join(t.TempDir(), "runtime")

	var counting atomic.Bool
	var shutdownSaves atomic.Int32
	prevHook := testOnSaveSessionRecord
	testOnSaveSessionRecord = func(_ *SessionRecord) {
		if counting.Load() {
			shutdownSaves.Add(1)
		}
	}
	t.Cleanup(func() { testOnSaveSessionRecord = prevHook })

	env, err := New(Config{
		HomeDir:         t.TempDir(),
		StateDir:        stateDir,
		PersistInterval: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	tr := runtimetest.NewManualTransport()
	dt := newDurableTransport(tr, 0)
	evCh := make(chan runtime.Event, 8)
	r := &wbRunner{
		ref:    runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "wb-1"},
		events: evCh,
	}
	s := &rtSession{
		key:            "s_wb",
		id:             "claude:wb-1",
		ref:            r.ref,
		holderID:       "h-wb",
		cwd:            "/tmp",
		runner:         r,
		transport:      dt,
		bgTasks:        map[string]runtime.BackgroundTask{},
		lastPersistAt:  time.Now(),
		pendingPersist: false,
	}
	loopDone := make(chan struct{})
	s.loopDone = loopDone
	env.sessions[s.id] = s
	env.byKey[s.key] = s
	env.wg.Add(1)
	go env.consumeEvents(s, r, dt, loopDone)

	// Emit one non-urgent checkpoint (not yet due for persist because PersistInterval=10s).
	evCh <- runtime.CheckpointEvent{
		EventMeta: runtime.EventMeta{Seq: 1},
		State: runtime.RunnerState{
			Version:  1,
			Ref:      r.ref,
			HolderID: "h-wb",
			LastSeq:  7,
		},
	}
	// Wait until consumeEvents has recorded s.lastCheckpoint.
	deadline := time.After(2 * time.Second)
	for {
		env.mu.Lock()
		got := s.lastCheckpoint != nil && s.lastCheckpoint.LastSeq == 7
		env.mu.Unlock()
		if got {
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for checkpoint in consumeEvents")
		case <-time.After(5 * time.Millisecond):
		}
	}

	// Simulate runner closing after Shutdown detaches dt: emits CloseDetached then closes evCh.
	go func() {
		for range dt.Frames() {
		}
		evCh <- runtime.SessionClosedEvent{Reason: runtime.CloseDetached}
		close(evCh)
	}()

	counting.Store(true)
	env.Shutdown(ctx)
	counting.Store(false)

	if got := shutdownSaves.Load(); got != 1 {
		t.Fatalf("r12-double-persist violated: Shutdown persisted %d times for 1 session, want exactly 1", got)
	}
}

// TestV3DurableTransportCommitAckAtMinSeq directly verifies durableTransport
// starts ackedSeq at 0 so CommitAck(minSeq) forwards Ack(minSeq) after a crash
// between disk persist and Ack (kills v3-ackedseq-min).
func TestV3DurableTransportCommitAckAtMinSeq(t *testing.T) {
	tr := runtimetest.NewManualTransport()
	dt := newDurableTransport(tr, 5)
	defer dt.Detach()

	if err := dt.CommitAck(5); err != nil {
		t.Fatalf("CommitAck(5): %v", err)
	}
	if got := tr.AckedSeq(); got != 5 {
		t.Fatalf("v3-ackedseq-min violated: inner AckedSeq = %d, want 5", got)
	}
}

type wbRunner struct {
	mu     sync.Mutex
	ref    runtime.SessionRef
	events chan runtime.Event
}

func (r *wbRunner) Ref() runtime.SessionRef      { return r.ref }
func (r *wbRunner) HolderID() string             { return "h-wb" }
func (r *wbRunner) Caps() runtime.Caps           { return runtime.Caps{} }
func (r *wbRunner) State() runtime.RunnerState   { return runtime.RunnerState{Ref: r.ref} }
func (r *wbRunner) Events() <-chan runtime.Event { return r.events }
func (r *wbRunner) Send(context.Context, runtime.TurnInput) (*runtime.SendResult, error) {
	return nil, nil
}
func (r *wbRunner) QueueAction(context.Context, runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	return nil, nil
}
func (r *wbRunner) Interrupt(context.Context) (*runtime.InterruptResult, error) { return nil, nil }
func (r *wbRunner) Respond(context.Context, string, runtime.Resolution) error   { return nil }
func (r *wbRunner) Reconfigure(context.Context, runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	return nil, nil
}
func (r *wbRunner) Models(context.Context) ([]runtime.Model, error)     { return nil, nil }
func (r *wbRunner) Commands(context.Context) ([]runtime.Command, error) { return nil, nil }
func (r *wbRunner) Compact(context.Context, string) error               { return nil }
func (r *wbRunner) Rewind(context.Context, runtime.RewindReq) (*runtime.RewindResult, error) {
	return nil, nil
}
func (r *wbRunner) Fork(context.Context, runtime.TurnRef) (runtime.SessionRef, error) {
	return runtime.SessionRef{}, nil
}
func (r *wbRunner) SideQuestion(context.Context, runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return nil, nil
}
func (r *wbRunner) BackgroundTasks(context.Context) ([]runtime.BackgroundTask, error) {
	return nil, nil
}
func (r *wbRunner) StopTask(context.Context, runtime.StopTaskReq) error { return nil }
func (r *wbRunner) CanIdleRelease() (bool, string)                      { return true, "" }
func (r *wbRunner) Close(context.Context, bool) error                   { return nil }
