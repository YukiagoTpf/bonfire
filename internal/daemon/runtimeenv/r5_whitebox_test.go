package runtimeenv

import (
	"context"
	"slices"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

type r5RewindRunner struct {
	*n12FakeRunner
}

func (r *r5RewindRunner) Rewind(context.Context, runtime.RewindReq) (*runtime.RewindResult, error) {
	return &runtime.RewindResult{Rewritten: true}, nil
}

func r5TurnIDs(turns []recordedTurn) []string {
	out := make([]string, 0, len(turns))
	for _, t := range turns {
		out = append(out, t.TurnID)
	}
	return out
}

// R4 #10 / R5 test gap: a Rewind rewriting turns.jsonl and a TurnStarted
// appending to it must not interleave, or the log on disk loses a turn the
// session has in memory (or keeps one it trimmed). The hook holds the
// Rewind between its in-memory trim and its file rewrite while a turn
// starts; whatever order they end up in, file and memory must agree.
func TestR5RewindRewriteSerializedWithTurnAppend(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir, Holders: &n12HolderMgr{tr: runtimetest.NewManualTransport()}, Adapters: []runtime.Adapter{&n12Adapter{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	ref := runtime.SessionRef{Agent: runtime.KindPi, NativeID: "nat-r10"}
	caps := runtime.Caps{RewindConversation: true}
	runner := &r5RewindRunner{&n12FakeRunner{ref: ref, holderID: "h-r10", caps: caps, events: make(chan runtime.Event)}}
	s := &rtSession{
		key:     "s_r10",
		id:      ref.SessionID(),
		ref:     ref,
		caps:    caps,
		runner:  runner,
		bgTasks: map[string]runtime.BackgroundTask{},
	}
	for _, id := range []string{"t1", "t2", "t3"} {
		s.turns = append(s.turns, makeRecordedTurn(id, "", "prompt "+id))
	}
	rebuildTurnIndexLocked(s)
	if err := rewriteSessionTurns(stateDir, s.key, s.turns); err != nil {
		t.Fatal(err)
	}
	env.mu.Lock()
	env.sessions[s.id] = s
	env.byKey[s.key] = s
	env.mu.Unlock()

	turnDone := make(chan struct{})
	testHookRewindBeforeRewrite = func() {
		go func() {
			defer close(turnDone)
			env.handleEvent(ctx, s, runner, nil, runtime.TurnStartedEvent{
				EventMeta: runtime.EventMeta{TurnID: "t4", At: time.Now()},
				Prompt:    "prompt t4",
			})
		}()
		select {
		case <-turnDone:
		case <-time.After(300 * time.Millisecond):
		}
	}
	defer func() { testHookRewindBeforeRewrite = nil }()

	if _, err := env.rewind(ctx, &pb.Rewind{Session: &pb.SessionRef{EnvId: "runtime", SessionId: s.id}, TurnId: "t2"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-turnDone:
	case <-time.After(3 * time.Second):
		t.Fatal("TurnStarted never finished")
	}
	env.mu.Lock()
	mem := r5TurnIDs(s.turns)
	env.mu.Unlock()
	disk := r5TurnIDs(loadSessionTurns(stateDir, s.key, nil))
	t.Logf("after Rewind(t2) racing TurnStarted(t4): memory=%v disk=%v", mem, disk)
	if !slices.Equal(mem, disk) {
		t.Fatalf("turns.jsonl %v does not match the session's turns %v", disk, mem)
	}
	if !slices.Equal(mem, []string{"t1", "t4"}) {
		t.Fatalf("turns after Rewind(t2) and a new turn: %v", mem)
	}
}
