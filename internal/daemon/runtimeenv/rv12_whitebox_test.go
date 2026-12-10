package runtimeenv

// Review rtenv-12 white-box repros.

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type rv12Runner struct {
	runtime.Runner
	sends   atomic.Int32
	sendErr error
}

func (r *rv12Runner) Send(_ context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	r.sends.Add(1)
	if r.sendErr != nil {
		return nil, r.sendErr
	}
	return &runtime.SendResult{}, nil
}

func (r *rv12Runner) Caps() runtime.Caps { return runtime.Caps{Steer: true} }

func TestDrainWaitsForReplayAfterClosedSend(t *testing.T) {
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
	if err != nil {
		t.Fatal(err)
	}
	env.started = true
	ctx := context.Background()
	runner := &rv12Runner{sendErr: runtime.ErrSessionClosed}
	s := &rtSession{
		key: "s_replay", id: "pi:replay", ref: runtime.SessionRef{Agent: runtime.KindPi, NativeID: "replay"},
		runner: runner, queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateQueued}},
	}
	env.drainQueue(ctx, s)
	// A second drain was already scheduled before the runner reported
	// it had disconnected. Only replay may settle the first send.
	env.drainQueue(ctx, s)
	if got := runner.sends.Load(); got != 1 {
		t.Fatalf("closed runner received %d send attempts, want 1", got)
	}
	reconnected := &rv12Runner{}
	s.runner = reconnected
	env.drainQueue(ctx, s)
	if got := reconnected.sends.Load(); got != 0 {
		t.Fatalf("reconnected runner received %d sends before replay verification", got)
	}
	if len(s.queue) != 1 || s.queue[0].State != queueStateSending {
		t.Fatalf("expected the head to remain sending for replay, got %+v", s.queue)
	}
}

func TestDrainWaitsForRestoredQueueHead(t *testing.T) {
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	runner := &rv12Runner{}
	s := &rtSession{
		key: "s_replay", id: "pi:replay", ref: runtime.SessionRef{Agent: runtime.KindPi, NativeID: "replay"},
		runner: runner, queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateSending}},
	}

	// A replayed turn end can kick the drain before startup settles the queue.
	env.drainQueue(ctx, s)
	if got := runner.sends.Load(); got != 0 {
		t.Fatalf("sent the restored head %d times before recovery", got)
	}
	if len(s.queue) != 1 || s.queue[0].State != queueStateSending {
		t.Fatalf("expected the restored head to remain sending, got %+v", s.queue)
	}

	// The next replayed turn proves the interrupted send had reached the agent.
	turn := makeRecordedTurn("t1", "", "A")
	turn.ClientMsgID = "qa"
	s.turns = append(s.turns, turn)
	env.reconcileQueueOnStart(ctx, s)
	env.drainQueue(ctx, s)
	if len(s.queue) != 0 || runner.sends.Load() != 0 {
		t.Fatalf("recovery left %d entries and made %d sends, want zero of each", len(s.queue), runner.sends.Load())
	}
}

// M1 race: the drain reads head X (a requeued hand-back), then the event
// loop's takeLateSteer dequeues X (Pi's late QueueStarted/TurnStarted),
// then the drain's setQueueSending finds no entry, returns nil, and the
// drain still sends X. The agent gets the words twice.
func TestRV12LateTakeRacesDrainSendsTwice(t *testing.T) {
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	doubles := 0
	for i := range 3000 {
		r := &rv12Runner{}
		s := &rtSession{
			key: "s_rv12", id: "pi:rv12", ref: runtime.SessionRef{Agent: runtime.KindPi, NativeID: "rv12"}, cwd: "/tmp",
			runner: r,
			queue:  []queuedMsg{{ClientMsgID: "qx", Text: "X", Steer: true, State: queueStateQueued}},
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-start; env.drainQueue(ctx, s) }()
		go func() { defer wg.Done(); <-start; env.takeLateSteer(ctx, s, "qx") }()
		close(start)
		wg.Wait()
		late := false
		env.mu.Lock()
		for _, it := range s.items {
			if strings.Contains(string(it.Item), msgQueueSteerTakenLate) {
				late = true
			}
		}
		env.mu.Unlock()
		if late && r.sends.Load() > 0 {
			doubles++
		}
		_ = i
	}
	if doubles > 0 {
		t.Fatalf("%d of 3000 runs: takeLateSteer dequeued the hand-back (user told it will not go again) and the drain sent it anyway", doubles)
	}
}

// L1: a reload renamed every turn (ACP/Pi history ids h:..., or a wake
// with UnstableAnchors). The turn in the mark's last place is the old last
// turn under a new id; its words equal the head's ("继续" twice). The head
// counts as taken and is dropped unsent; unsure would be the safe verdict.
func TestRV12RenamedSlotSameTextTakenUnsent(t *testing.T) {
	two := 2
	s := &rtSession{
		queue: []queuedMsg{{ClientMsgID: "qa", Text: "继续", State: queueStateSending, TurnsAtSend: &two, LastTurnAtSend: "live-2"}},
		turns: []recordedTurn{
			makeRecordedTurn("h:1", "h:1", "q1"),
			makeRecordedTurn("h:2", "h:2", "继续"), // live-2 renamed: the user's earlier "继续"
		},
	}
	if _, v := headVerdictLocked(s); v == headTaken {
		t.Fatalf("verdict taken: the renamed turn before the mark with the same words drops the head unsent (want unsure)")
	}
}

type rv12Adapter struct {
	runtime.Adapter
	read func(ctx context.Context) (*runtime.HistoryBatch, error)
}

func (a *rv12Adapter) Caps() runtime.Caps { return runtime.Caps{ReadNativeHistory: true} }
func (a *rv12Adapter) ReadHistory(ctx context.Context, _ runtime.Host, _ runtime.SessionRef, _, _ string) (*runtime.HistoryBatch, error) {
	return a.read(ctx)
}

// H1 bound: the cap is checked with ==, so a reload that starts with the
// loop's backlog already past maxReloadBacklog (a second FullRewrite met
// while replaying an overflowed backlog) is never ended for it: the
// backlog grows until the read finishes or times out.
func TestRV12BacklogAlreadyPastCapIsUnbounded(t *testing.T) {
	defer SetReloadBacklogForTest(100)()
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: filepath.Join(t.TempDir(), "runtime")})
	if err != nil {
		t.Fatal(err)
	}
	ad := &rv12Adapter{read: func(ctx context.Context) (*runtime.HistoryBatch, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := &rtSession{key: "s_rv12b", id: "codex:rv12b", ref: runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "rv12b"}, adapter: ad, cwd: "/tmp"}
	ch := make(chan runtime.Event)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case ch <- runtime.MessageEvent{}:
			case <-stop:
				return
			}
		}
	}()
	defer close(stop)
	backlog := make([]runtime.Event, 150) // past the cap already
	ctx := withReloadBacklog(context.Background(), ch, &backlog)
	start := time.Now()
	_, _, cause := env.readReload(ctx, s, "h", 1*time.Second)
	t.Logf("cause %v after %v, backlog %d", cause, time.Since(start), len(backlog))
	if len(backlog) > 2*100 {
		t.Fatalf("backlog grew to %d past a cap of 100 (cause %v)", len(backlog), cause)
	}
}
