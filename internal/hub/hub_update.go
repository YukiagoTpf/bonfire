package hub

import (
	"context"
	"math/rand/v2"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A newer firelink (docs/architecture.md §14.1): the hub looks at its
// release address a few minutes after it starts and then daily, and tells
// its owner devices (docs/protocol.md §3.6). It never replaces itself; the
// owner runs `firelink update` on the server.
const (
	updateCheckFirst  = 3 * time.Minute
	updateCheckEvery  = 24 * time.Hour
	updateCheckJitter = 2 * time.Hour
)

// LatestRelease finds the newest firelink release whose signature checks
// out: its version and build.
type LatestRelease func(ctx context.Context) (version string, build int64, err error)

// RunUpdateChecks looks for a firelink newer than build own until ctx
// ends. A local build (0) has nothing to compare and does not look.
func (h *Hub) RunUpdateChecks(ctx context.Context, latest LatestRelease, own int64) {
	if own <= 0 {
		h.log.Debug("a local build; not looking for a newer firelink")
		return
	}
	wait := updateCheckFirst + rand.N(2*time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		h.checkUpdate(ctx, latest, own)
		wait = updateCheckEvery + rand.N(updateCheckJitter)
	}
}

// checkUpdate looks once.
func (h *Hub) checkUpdate(ctx context.Context, latest LatestRelease, own int64) {
	v, b, err := latest(ctx)
	if err != nil {
		// Nothing there (a repository not public yet), not signed, or not
		// checking out: none of it is the hub's to fix, so it stays quiet.
		h.log.Debug("looking for a newer firelink failed", "err", err)
		return
	}
	if b <= own {
		h.log.Debug("firelink is up to date", "build", own, "newest", b)
		h.setHubUpdate(nil)
		return
	}
	if h.setHubUpdate(&pb.HubUpdate{Version: v, Build: b}) {
		h.log.Info("a newer firelink is out; `sudo firelink update` on this server installs it", "version", v, "build", b, "running", own)
	}
}

// setHubUpdate keeps the newer firelink found (nil: none) and tells the
// owner devices connected now; false when that is what it knew.
func (h *Hub) setHubUpdate(u *pb.HubUpdate) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if proto.Equal(h.hubUpdate, u) {
		return false
	}
	h.hubUpdate = u
	ev := &pb.HubUpdate{}
	if u != nil {
		ev = proto.Clone(u).(*pb.HubUpdate)
	}
	env := &pb.Envelope{Body: &pb.Envelope_HubUpdate{HubUpdate: ev}}
	for c := range h.clients {
		if c.hubUpdates {
			c.push(env)
		}
	}
	return true
}

// helloUpdateLocked is the newer firelink for a client's Welcome: owner
// devices only. One that announced hub_update gets the changes after it.
func (h *Hub) helloUpdateLocked(c *clientConn, caps []string) *pb.HubUpdate {
	if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return nil
	}
	c.hubUpdates = protocol.HasCap(caps, protocol.CapHubUpdate)
	if h.hubUpdate == nil {
		return nil
	}
	return proto.Clone(h.hubUpdate).(*pb.HubUpdate)
}
