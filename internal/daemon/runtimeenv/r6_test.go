package runtimeenv_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// r6WedgeAll blocks every Connect until ctx ends, like live holders that
// accept the socket but never answer (a laptop waking, a loaded machine).
type r6WedgeAll struct {
	*fakeHolderManager
}

func (w *r6WedgeAll) Connect(ctx context.Context, _ string, _ uint64) (runtime.Transport, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func r6RecordCount(t *testing.T, stateDir string) int {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// R6-A: Start breaks out of the surviving-holder loop when its ctx ends
// (daemon stopping or restarting: Shutdown closes shutdownCh, which cancels
// startCtx), but then still runs the "holder vanished" branch for every
// record it did not visit. Those holders are alive; the branch deletes the
// record of a session that cannot resume, so the next Start finds the holder
// untracked and stops it: the user's running agent is killed.
func TestR6ShutdownDuringStartDropsRecordsOfLiveHolders(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	base := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.caps.Resume = false // e.g. no native id yet, or an agent without resume
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: base, Adapters: []runtime.Adapter{ad}}
	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	r5StartSession(t, env1, tmp, "claude")
	r5StartSession(t, env1, tmp, "claude")
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)
	if n := r6RecordCount(t, stateDir); n != 2 {
		t.Fatalf("setup: %d records", n)
	}

	cfg2 := cfg
	cfg2.Holders = &r6WedgeAll{fakeHolderManager: base}
	cfg2.CloseGraceTimeout = 5 * time.Second
	env2, _ := runtimeenv.New(cfg2)
	done := make(chan error, 1)
	go func() { done <- env2.Start(ctx) }()
	time.Sleep(200 * time.Millisecond) // Start is stuck on the first holder
	env2.Shutdown(ctx)                 // bonfire update / launchd restart
	<-done

	n := r6RecordCount(t, stateDir)
	t.Logf("session records after a shutdown during Start: %d (both holders still alive)", n)
	if n != 2 {
		t.Errorf("a shutdown during Start deleted %d session record(s) whose holder is still running", 2-n)
	}

	// The next start: the holder whose record went is untracked and stopped.
	env3, _ := runtimeenv.New(cfg)
	_ = env3.Start(ctx)
	defer env3.Shutdown(ctx)
	base.mu.Lock()
	cleaned := append([]string(nil), base.cleaned...)
	alive := 0
	for _, h := range base.holders {
		if h.alive {
			alive++
		}
	}
	base.mu.Unlock()
	t.Logf("next Start: cleaned=%v alive=%d", cleaned, alive)
	if len(cleaned) != 0 {
		t.Errorf("next Start stopped live holder(s) %v that belonged to sessions", cleaned)
	}
}

// r6DeadUplink is a hub link that has gone away: every Notify fails.
type r6DeadUplink struct {
	mu    sync.Mutex
	calls int
}

func (u *r6DeadUplink) Notify(context.Context, *pb.Envelope) error {
	u.mu.Lock()
	u.calls++
	u.mu.Unlock()
	return errors.New("link closed")
}

// R6-B: Attach before Start is done blocks until Start ends and watches only
// its ctx and shutdown. HubLink.session calls it with the daemon's run ctx
// (not the connection's), one env after another, and does not look at
// runErr meanwhile: a hub link that drops while Start is slow stays dead,
// herdr included, until Start finishes, and remotes are attached only then.
func TestR6AttachBlocksForWholeStartOnDeadLink(t *testing.T) {
	ctx := context.Background()
	env, startDone, _ := r5SlowStartEnv(t, ctx) // ~1.5 s Start on a wedged holder
	defer env.Shutdown(ctx)
	up := &r6DeadUplink{}
	began := time.Now()
	ret := make(chan error, 1)
	go func() { ret <- env.Attach(ctx, up, nil) }()
	select {
	case err := <-ret:
		t.Logf("Attach returned early: %v after %v", err, time.Since(began))
		return
	case <-time.After(800 * time.Millisecond):
	}
	<-startDone
	err := <-ret
	t.Logf("Attach on a dead link returned after %v (Start took as long): %v", time.Since(began).Round(100*time.Millisecond), err)
	t.Errorf("Attach blocked %v on a dead link while Start ran; HubLink.session cannot notice the drop or attach the next env meanwhile", time.Since(began).Round(100*time.Millisecond))
}
