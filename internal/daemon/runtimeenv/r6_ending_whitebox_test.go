package runtimeenv

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// endingHolders counts Connects and hands out a manual transport.
type endingHolders struct {
	HolderManager
	connects atomic.Int32
}

func (h *endingHolders) Connect(context.Context, string, uint64) (runtime.Transport, error) {
	h.connects.Add(1)
	return runtimetest.NewManualTransport(), nil
}

func (h *endingHolders) Cleanup(context.Context, string) error { return nil }

// endingAdapter attaches a runner; onAttach runs first (an EndSession that
// starts meanwhile).
type endingAdapter struct {
	runtime.Adapter
	onAttach func()
}

func (a *endingAdapter) Attach(context.Context, runtime.Host, runtime.Transport, runtime.RunnerState) (runtime.Runner, error) {
	if a.onAttach != nil {
		a.onAttach()
	}
	return &wbRunner{events: make(chan runtime.Event)}, nil
}

func endingEnv(t *testing.T, ad runtime.Adapter) (*Env, *endingHolders, *rtSession) {
	t.Helper()
	holders := &endingHolders{}
	e, err := New(Config{HomeDir: t.TempDir(), Holders: holders})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Shutdown(context.Background()) })
	s := &rtSession{key: "s_wb", id: "claude:wb", adapter: ad, holderID: "h-wb", bgTasks: map[string]runtime.BackgroundTask{}}
	e.sessions[s.id] = s
	e.byKey[s.key] = s
	return e, holders, s
}

// Mutant #30: no reconnect starts for a session being ended.
func TestR6NoReconnectWhileEnding(t *testing.T) {
	e, holders, s := endingEnv(t, &endingAdapter{})
	s.ending = true
	e.startReconnect(s, "h-wb")
	e.mu.Lock()
	reconnecting := s.reconnecting
	e.mu.Unlock()
	if reconnecting || holders.connects.Load() != 0 {
		t.Fatal("a reconnect started for a session being ended")
	}
}

// Mutant #29 and R6 low 6: a session being ended is never reattached,
// whether EndSession began before the attach or while it ran.
func TestR6ReattachRefusesEndingSession(t *testing.T) {
	ctx := context.Background()
	t.Run("before", func(t *testing.T) {
		e, holders, s := endingEnv(t, &endingAdapter{})
		s.ending = true
		err := e.reattachSessionLocked(ctx, s, false)
		if protocol.CodeOf(err) != protocol.CodeRefused || holders.connects.Load() != 0 {
			t.Fatalf("err %v, connects %d", err, holders.connects.Load())
		}
	})
	t.Run("during", func(t *testing.T) {
		ad := &endingAdapter{}
		e, _, s := endingEnv(t, ad)
		ad.onAttach = func() {
			e.mu.Lock()
			s.ending = true
			e.mu.Unlock()
		}
		err := e.reattachSessionLocked(ctx, s, false)
		e.mu.Lock()
		runner := s.runner
		e.mu.Unlock()
		if runner != nil || protocol.CodeOf(err) != protocol.CodeRefused {
			t.Fatalf("attached a runner to a session being ended (err %v)", err)
		}
	})
}

// R6 low 6: EndSession decides under sendMu, so it waits for a reconnect
// attaching meanwhile and then ends what that reconnect left.
func TestR6EndSessionWaitsForAReconnectInFlight(t *testing.T) {
	e, _, s := endingEnv(t, &endingAdapter{})
	e.mu.Lock()
	e.started = true
	e.mu.Unlock()
	s.sendMu.Lock() // a reconnect is attaching
	done := make(chan error, 1)
	go func() {
		done <- e.endSession(context.Background(), &pb.EndSession{Session: &pb.SessionRef{EnvId: e.id, SessionId: s.id}})
	}()
	time.Sleep(100 * time.Millisecond)
	e.mu.Lock()
	ending := s.ending
	e.mu.Unlock()
	if ending {
		s.sendMu.Unlock()
		t.Fatal("EndSession went ahead while a reconnect held the session")
	}
	s.sendMu.Unlock()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("EndSession did not finish")
	}
}
