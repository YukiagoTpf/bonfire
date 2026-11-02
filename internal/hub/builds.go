package hub

import (
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

// Which machines run an older bonfire than the hub has for them, and
// updating one now (docs/architecture.md §14.2).

// latestBuilds reads the newest bonfire release of each platform.
// firelink release adds them from another process, so the sweep reads
// them again.
func (h *Hub) latestBuilds() map[string]*Release {
	out := map[string]*Release{}
	if h.releases == nil {
		return out
	}
	for _, p := range DaemonPlatforms {
		if rel, err := h.releases.Latest(p); err == nil && rel != nil {
			out[p] = rel
		}
	}
	return out
}

// setLatest puts a machine's newest build in it, reporting a change.
func setLatest(m *pb.Machine, latest map[string]*Release) bool {
	var build, at int64
	if rel := latest["bonfire-"+m.Os+"-"+m.Arch]; rel != nil {
		build, at = rel.Build, rel.Published
	}
	if m.LatestBuild == build && m.LatestAtMs == at {
		return false
	}
	m.LatestBuild, m.LatestAtMs = build, at
	return true
}

// refreshBuilds updates the machines' newest builds after a release.
func (h *Hub) refreshBuilds() {
	latest := h.latestBuilds()
	h.mu.Lock()
	defer h.mu.Unlock()
	var changed []proto.Message
	for _, m := range h.machines {
		// A chained hub's machines update from that hub's builds.
		if m.HubId == "" && setLatest(m, latest) {
			changed = append(changed, m)
		}
	}
	h.publishLocked(changed, nil)
}

// updateMachine asks a machine's daemon to update now.
func (h *Hub) updateMachine(m *pb.UpdateMachine) (*pb.UpdateStarted, error) {
	h.mu.Lock()
	d := h.daemons[m.GetMachineId()]
	can := d != nil && protocol.HasCap(d.caps, protocol.CapUpdate)
	req := &pb.Envelope{Body: &pb.Envelope_UpdateDaemon{UpdateDaemon: &pb.UpdateDaemon{}}}
	if d != nil && d.link != nil {
		// A chained hub's machine: that hub asks it, to that hub's build.
		can = h.machines[m.GetMachineId()].GetUpdatesItself()
		req = &pb.Envelope{Body: &pb.Envelope_UpdateMachine{UpdateMachine: &pb.UpdateMachine{MachineId: m.GetMachineId()}}}
	}
	h.mu.Unlock()
	if d == nil {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the machine is offline")
	}
	if !can {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "this machine does not update itself; update it on the machine")
	}
	resp, err := d.call(req)
	if err != nil {
		return nil, err
	}
	r := resp.GetUpdateStarted()
	if r == nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "the machine gave no answer")
	}
	d.log.Info("machine asked to update", "build", r.Build, "message", r.Message)
	return r, nil
}
