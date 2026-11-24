// Package runtimeenv implements the daemon's headless agent runtime environment
// backed by internal/runtime adapters and an abstracted holder manager.
package runtimeenv

import (
	"context"
	"errors"
	"sync"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Uplink carries reports from an environment to the hub; nil while disconnected.
// internal/daemon aliases its Uplink to this interface to avoid import cycles.
type Uplink interface {
	Notify(ctx context.Context, ev *pb.Envelope) error
}

// SurvivingHolder describes a holder discovered on disk at daemon startup.
type SurvivingHolder struct {
	HolderID   string
	SessionKey string
	SessionDir string
	SocketPath string
	Command    []string
	// Alive is true when the holder and agent process are still running.
	Alive bool
	// CompletedUnacked is true when the agent exited while the daemon was away
	// and unacknowledged output remains spooled on disk (H5).
	CompletedUnacked bool
	// Terminated is true when the holder itself was killed/reaped (e.g. machine
	// reboot) rather than the agent exiting cleanly.
	Terminated bool
	ExitCode   int
	ExitError  string
}

// HolderManager abstracts out-of-process holder management (ProcessHolderManager
// backed by internal/holder/client in production, ReplayTransport-backed fake in tests).
type HolderManager interface {
	// Spawn launches a process inside a new detached holder and returns its
	// live Transport and random 128-bit HolderID.
	Spawn(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error)
	// Connect attaches to an existing holder or completed_unacked spool and
	// returns a Transport delivering frames after lastAckSeq.
	Connect(ctx context.Context, holderID string, lastAckSeq uint64) (runtime.Transport, error)
	// Scan discovers surviving live holders and completed_unacked spools.
	Scan(ctx context.Context) ([]SurvivingHolder, error)
	// Cleanup removes retained files for an exited or untracked holder.
	Cleanup(ctx context.Context, holderID string) error
}

// ErrHolderUnavailable is returned by StubHolderManager when no concrete holder
// client has been wired into runtimeenv.
var ErrHolderUnavailable = errors.New("runtimeenv: holder manager is not configured")

// StubHolderManager is a placeholder HolderManager used when no concrete holder
// manager is configured. Scan returns no surviving holders; Spawn and Connect
// fail cleanly with ErrHolderUnavailable.
type StubHolderManager struct{}

func (StubHolderManager) Spawn(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
	return runtime.SpawnResult{}, ErrHolderUnavailable
}

func (StubHolderManager) Connect(context.Context, string, uint64) (runtime.Transport, error) {
	return nil, ErrHolderUnavailable
}

func (StubHolderManager) Scan(context.Context) ([]SurvivingHolder, error) {
	return nil, nil
}

func (StubHolderManager) Cleanup(context.Context, string) error {
	return nil
}

// durableTransport wraps a runtime.Transport to enforce two durability invariants
// across every adapter:
//  1. On Attach, any replayed frame with Seq <= minSeq is silently discarded so
//     crash-after-persist-before-Ack never emits duplicate events.
//  2. Adapters MUST NEVER call Transport.Ack (enforced by contract tests); if an
//     adapter still invokes Ack, it is ignored here. RuntimeEnv exclusively
//     forwards Ack to the underlying holder via CommitAck AFTER consuming a
//     CheckpointEvent from Runner.Events() and atomically persisting its
//     RunnerState + LastSeq to disk (H4).
type durableTransport struct {
	inner  runtime.Transport
	minSeq uint64
	frames chan runtime.Frame

	mu       sync.Mutex
	seenSeq  uint64
	ackedSeq uint64
	detached bool
	closed   chan struct{}
}

func newDurableTransport(inner runtime.Transport, minSeq uint64) *durableTransport {
	dt := &durableTransport{
		inner:  inner,
		minSeq: minSeq,
		// seenSeq starts at minSeq so CommitAck knows the persisted floor, while
		// ackedSeq starts at 0 because the holder may still be awaiting Ack(minSeq)
		// after a crash between disk persist and Ack (e.g. already-exited Attach).
		seenSeq:  minSeq,
		ackedSeq: 0,
		frames:   make(chan runtime.Frame, 256),
		closed:   make(chan struct{}),
	}
	go dt.pump()
	return dt
}

func (dt *durableTransport) pump() {
	defer close(dt.frames)
	for f := range dt.inner.Frames() {
		if f.Seq <= dt.minSeq {
			continue
		}
		dt.mu.Lock()
		if f.Seq > dt.seenSeq {
			dt.seenSeq = f.Seq
		}
		dt.mu.Unlock()
		select {
		case dt.frames <- f:
		case <-dt.closed:
			return
		}
	}
}

func (dt *durableTransport) Write(ctx context.Context, p []byte) error {
	return dt.inner.Write(ctx, p)
}

func (dt *durableTransport) CloseStdin() error {
	return dt.inner.CloseStdin()
}

func (dt *durableTransport) Frames() <-chan runtime.Frame {
	return dt.frames
}

// Ack is intentionally a no-op on the adapter-facing Transport. Ack ownership
// belongs exclusively to RuntimeEnv via CommitAck after persisting
// CheckpointEvent.State (H4).
func (dt *durableTransport) Ack(uint64) error {
	return nil
}

// CommitAck forwards Ack(persistedSeq) to the underlying holder transport.
// Callers MUST atomically persist CheckpointEvent.State with LastSeq >=
// persistedSeq to disk before calling CommitAck (H4), or be finalizing a closed
// session on StreamExit.
func (dt *durableTransport) CommitAck(persistedSeq uint64) error {
	dt.mu.Lock()
	if persistedSeq <= dt.ackedSeq || dt.detached {
		dt.mu.Unlock()
		return nil
	}
	dt.mu.Unlock()

	if err := dt.inner.Ack(persistedSeq); err != nil {
		return err
	}

	dt.mu.Lock()
	if persistedSeq > dt.ackedSeq {
		dt.ackedSeq = persistedSeq
	}
	dt.mu.Unlock()
	return nil
}

// SeenSeq returns the highest frame sequence number delivered past the filter.
func (dt *durableTransport) SeenSeq() uint64 {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	return dt.seenSeq
}

// AckedSeq returns the highest sequence number committed to the holder.
func (dt *durableTransport) AckedSeq() uint64 {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	return dt.ackedSeq
}

// WasDetached reports whether Detach() was explicitly called on this transport.
func (dt *durableTransport) WasDetached() bool {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	return dt.detached
}

func (dt *durableTransport) HolderVersion() string {
	return dt.inner.HolderVersion()
}

// Detach disconnects from the underlying holder without closing stdin or
// terminating the child agent process.
func (dt *durableTransport) Detach() error {
	dt.mu.Lock()
	if !dt.detached {
		dt.detached = true
		close(dt.closed)
	}
	dt.mu.Unlock()
	return dt.inner.Detach()
}

func (dt *durableTransport) Terminate(ctx context.Context, force bool) error {
	return dt.inner.Terminate(ctx, force)
}
