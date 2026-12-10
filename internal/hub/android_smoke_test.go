package hub

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// TestAndroidShellSmokeHub runs in its own process until the emulator smoke
// closes stdin. The app uses Firelink's real pairing and WebSocket handlers.
func TestAndroidShellSmokeHub(t *testing.T) {
	if os.Getenv("BONFIRE_ANDROID_SMOKE") != "1" {
		t.Skip("used by apps/android/scripts/smoke.py")
	}
	th := newTestHub(t)
	th.Name = "Smoke Firelink"
	daemon := th.connect(t)
	const linkID, pushID = "claude:link", "claude:push"
	const linkReply, pushReply = "Deep link fixture reply", "Push tap fixture reply"
	daemon.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: linkID, Agent: "claude", Title: "Deep link fixture",
			PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE},
		&pb.DaemonSession{SessionId: pushID, Agent: "claude", Title: "Push tap fixture",
			PaneId: "p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE},
	))
	waitFor(t, "both smoke sessions", func() bool {
		return th.fleet.session(th.skey(linkID)) != nil && th.fleet.session(th.skey(pushID)) != nil
	})
	reportItems(daemon, t, linkID, "", "1", aTurn("Open via deep link", linkReply))
	reportItems(daemon, t, pushID, "", "1", aTurn("Open via simulated push", pushReply))

	listen, _, pin := serveTLS(t, th.Hub, th.Handler())
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		t.Fatal(err)
	}
	role := pb.DeviceRole_DEVICE_ROLE_OWNER
	code, err := th.store.CreatePairCode(role, "Android smoke", InviteTTL)
	if err != nil {
		t.Fatal(err)
	}
	address := "https://" + net.JoinHostPort("10.0.2.2", port)
	invite := InviteFor(Address{URL: address, Pin: pin}, role, code, time.Now().Add(InviteTTL))
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{
		"invite": invite.Link, "address": address, "hub": th.ID, "name": th.Name,
		"linkSession": th.skey(linkID), "linkReply": linkReply,
		"pushSession": th.skey(pushID), "pushReply": pushReply,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}
