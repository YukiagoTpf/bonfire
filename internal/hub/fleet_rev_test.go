package hub

import (
	"log/slog"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// TestInspectRestartLeavesLiveRevisionInStep is the client-visible check for
// "fleet revision out of step": a second Hub on the live store (the old
// "restart" test pattern) must not advance the store under the live hub.
func TestInspectRestartLeavesLiveRevisionInStep(t *testing.T) {
	logs := &syncBuf{}
	th := newTestHub(t)
	th.log = slog.New(slog.NewTextHandler(logs, nil))
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{
		SessionId: "claude:a", Agent: "claude", PaneId: "p1",
		HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
	}))
	key := th.skey("claude:a")
	waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })
	live := th.rev

	h2 := reloadHub(t, th.store)
	if h2.sessions[key] == nil {
		t.Fatal("restart lost the session")
	}
	got, err := th.store.Rev()
	if err != nil {
		t.Fatal(err)
	}
	if got != live {
		t.Fatalf("inspecting a restart wrote the live store: live hub rev %d, store %d", live, got)
	}

	d.send(t, sessionsReport(&pb.DaemonSession{
		SessionId: "claude:a", Agent: "claude", Title: "after", PaneId: "p1",
		HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
	}))
	waitFor(t, "title", func() bool { return th.fleet.session(key).GetTitle() == "after" })
	if strings.Contains(logs.String(), "out of step") {
		t.Fatalf("live hub logged a fleet revision mismatch:\n%s", logs.String())
	}
	storeRev, err := th.store.Rev()
	if err != nil {
		t.Fatal(err)
	}
	if th.rev != storeRev {
		t.Fatalf("live hub rev %d, store %d", th.rev, storeRev)
	}
}
