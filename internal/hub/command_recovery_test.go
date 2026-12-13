package hub

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Capture a restart image while the request is in transit. On the first
// connection no work was done. On the second, the old daemon may have acted.
func TestOrchWireRecovery(t *testing.T) {
	for _, canReplay := range []bool{true, false} {
		name := "legacy"
		var hello func(*pb.DaemonHello)
		if canReplay {
			name = "capable"
			hello = effectDaemon
		}
		t.Run(name, func(t *testing.T) {
			th := newTestHub(t)
			d := th.connectWith(t, hello)
			first := make(chan *pb.StartSession, 1)
			release := make(chan struct{})
			d.mu.Lock()
			d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				if m := req.GetStartSession(); m != nil {
					first <- m
					<-release
					return sessionStartReply(&pb.SessionSummary{Ref: &pb.SessionRef{SessionId: "ignored", EnvId: "runtime"}}), nil
				}
				return nil, nil
			}
			d.mu.Unlock()
			dev := &Device{ID: "owner", Role: ledgerOwner}
			ask := func(h *Hub) (*pb.Envelope, error) {
				c := &clientConn{hub: h, dev: dev}
				return c.startSession(&pb.StartSession{MachineId: th.dev.ID, EnvId: "native", RequestId: "request", EffectId: "untrusted"})
			}
			done := make(chan struct{})
			go func() { defer close(done); _, _ = ask(th.Hub) }()
			var original *pb.StartSession
			select {
			case original = <-first:
			case <-time.After(4 * time.Second):
				close(release)
				t.Fatal("no start")
			}
			restored := afterCommandRestart(t, th)
			close(release)
			<-done
			if original.EffectId == "untrusted" || (original.EffectId != "") != canReplay {
				t.Fatalf("hub did not assign the negotiated effect id: %q", original.EffectId)
			}
			peer := restored.connectWith(t, hello)
			var calls atomic.Int32
			peer.mu.Lock()
			peer.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				if m := req.GetStartSession(); m != nil {
					if m.EffectId != original.EffectId {
						t.Error("recovery used a different id")
					}
					calls.Add(1)
					return sessionStartReply(&pb.SessionSummary{Ref: &pb.SessionRef{SessionId: "created", EnvId: "runtime"}}), nil
				}
				return nil, nil
			}
			peer.mu.Unlock()
			ctx, cancel := context.WithCancel(t.Context())
			stopped := make(chan struct{})
			go func() { defer close(stopped); restored.Run(ctx) }()
			defer func() { cancel(); <-stopped }()
			waitFor(t, "startup without a client retry", func() bool {
				var n int
				return restored.store.db.QueryRow("SELECT count(*) FROM outbox").Scan(&n) == nil && n == 0
			})
			got, err := ask(restored.Hub)
			if canReplay {
				if err != nil || calls.Load() != 1 || got.GetSessionSummary().GetRef().GetSessionId() != "created" {
					t.Fatalf("replay %v %v, calls %d", got, err, calls.Load())
				}
			} else {
				var pe *protocol.Error
				if calls.Load() != 0 || !errors.As(err, &pe) || !pe.Msg.InFlight {
					t.Fatalf("unsafe legacy retry, calls %d, error %v", calls.Load(), err)
				}
			}
		})
	}
}
