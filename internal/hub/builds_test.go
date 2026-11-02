package hub

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

func (th *testHub) machine() *pb.Machine {
	th.mu.Lock()
	defer th.mu.Unlock()
	return proto.Clone(th.machines[th.dev.ID]).(*pb.Machine)
}

func TestMachineBuilds(t *testing.T) {
	th := newTestHub(t)
	rels, err := OpenReleases(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	th.SetReleases(rels)
	publish := func(build int64, version string) {
		t.Helper()
		if _, err := rels.Publish(Release{Platform: "bonfire-darwin-arm64", Build: build, Version: version}, strings.NewReader("prog")); err != nil {
			t.Fatal(err)
		}
	}
	publish(139, "aaa1111")

	// A daemon from before build numbers in the hello: known by its version.
	d := th.connectWith(t, func(h *pb.DaemonHello) { h.DaemonVersion = "aaa1111" })
	if m := th.machine(); m.DaemonBuild != 139 || m.LatestBuild != 139 || m.LatestAtMs == 0 || m.UpdatesItself {
		t.Fatalf("machine %v", m)
	}
	// firelink release adds a build from another process; the sweep sees it.
	publish(141, "bbb2222")
	th.refreshBuilds()
	if m := th.machine(); m.DaemonBuild != 139 || m.LatestBuild != 141 {
		t.Fatalf("after a release %v", m)
	}

	// Updating now: owners only, and daemons that say they update themselves.
	owner := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	limited := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	update := &pb.Envelope{Body: &pb.Envelope_UpdateMachine{UpdateMachine: &pb.UpdateMachine{MachineId: th.dev.ID}}}
	if _, err := limited.call(t, update); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("limited: %v", err)
	}
	if _, err := owner.call(t, update); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("a daemon that does not update itself: %v", err)
	}
	d.disconnect()
	if _, err := owner.call(t, update); protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("offline: %v", err)
	}
	th.connectWith(t, func(h *pb.DaemonHello) {
		h.DaemonBuild = 139
		h.Capabilities = append(h.Capabilities, protocol.CapUpdate)
	})
	if m := th.machine(); m.DaemonBuild != 139 || !m.UpdatesItself {
		t.Fatalf("machine %v", m)
	}
	reply, err := owner.call(t, update)
	if err != nil || reply.GetUpdateStarted().GetBuild() != 141 {
		t.Fatalf("update %v %v", reply, err)
	}
}
