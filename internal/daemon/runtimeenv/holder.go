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
	SocketPath string
	// Alive is true when the holder and agent process are still running.
	Alive bool
	// CompletedUnacked is true when the agent exited while the daemon was away
	// and unacknowledged output remains spooled on disk (H5).
	CompletedUnacked bool
	ExitCode         int
	ExitError        string
}

// HolderManager abstracts out-of-process holder management (real
// internal/holder/client in production, ReplayTransport-backed fake in tests).
type HolderManager interface {
	// Spawn launches a process inside a new detached holder and returns its
	// live Transport and random 128-bit HolderID.
	Spawn(ctx context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error)
	// Connect attaches to an existing holder or completed_unacked spool and
	// returns a Transport delivering frames after lastAckSeq.
	Connect(ctx context.Context, holderID string, lastAckSeq uint64) (runtime.Transport, error)
	// Scan discovers surviving live holders and completed_unacked spools.
	Scan(ctx context.Context) ([]SurvivingHolder, error)
}

// ErrHolderUnavailable is returned by StubHolderManager when no concrete holder
// client has been wired into runtimeenv yet.
var ErrHolderUnavailable = errors.New("runtimeenv: holder manager is not configured")

// StubHolderManager is a placeholder HolderManager used until a real holder
// client is attached. Scan returns no surviving holders; Spawn and Connect fail
// cleanly with ErrHolderUnavailable.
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

// durableTransport wraps a runtime.Transport to enforce two durability invariants
// across every adapter:
//  1. On Attach, any replayed frame with Seq <= minSeq is silently discarded so
//     crash-after-persist-before-Ack never emits duplicate events.
//  2. Runner.Ack calls are buffered instead of forwarded immediately; RuntimeEnv
//     only forwards Ack to the underlying holder via CommitAck AFTER persisting
//     RunnerState + LastSeq atomically to disk (H4).
//
// Buffering Ack also avoids any lock inversion deadlock if an adapter invokes
// Transport.Ack while holding its internal mutex.
type durableTransport struct {
	inner  runtime.Transport
	minSeq uint64
	frames chan runtime.Frame

	ackCh chan struct{}

	mu         sync.Mutex
	seenSeq    uint64
	desiredAck uint64
	ackedSeq   uint64
	detached   bool
	closed     chan struct{}
}

func newDurableTransport(inner runtime.Transport, minSeq uint64) *durableTransport {
	dt := &durableTransport{
		inner:    inner,
		minSeq:   minSeq,
		seenSeq:  minSeq,
		ackedSeq: minSeq,
		frames:   make(chan runtime.Frame, 256),
		ackCh:    make(chan struct{}, 1),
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

// Ack records the adapter's acknowledgement intent and signals RuntimeEnv to
// persist RunnerState before forwarding Ack to the underlying holder.
func (dt *durableTransport) Ack(seq uint64) error {
	dt.mu.Lock()
	if seq > dt.desiredAck {
		dt.desiredAck = seq
	}
	dt.mu.Unlock()
	select {
	case dt.ackCh <- struct{}{}:
	default:
	}
	return nil
}

// AckRequested returns the signal channel notified when the adapter calls Ack.
func (dt *durableTransport) AckRequested() <-chan struct{} {
	return dt.ackCh
}

// CommitAck forwards Ack(seq) to the underlying holder transport. Callers MUST
// atomically persist RunnerState with LastSeq >= seq to disk before calling
// CommitAck (H4).
func (dt *durableTransport) CommitAck(persistedSeq uint64) error {
	dt.mu.Lock()
	target := persistedSeq
	if dt.desiredAck > target && dt.desiredAck <= persistedSeq {
		target = dt.desiredAck
	}
	if target <= dt.ackedSeq || dt.detached {
		dt.mu.Unlock()
		return nil
	}
	dt.mu.Unlock()

	if err := dt.inner.Ack(target); err != nil {
		return err
	}

	dt.mu.Lock()
	if target > dt.ackedSeq {
		dt.ackedSeq = target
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
