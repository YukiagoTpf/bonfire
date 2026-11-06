package hub

import (
	"context"
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func released(v string, b int64, err error) LatestRelease {
	return func(context.Context) (string, int64, error) { return v, b, err }
}

func TestHubUpdate(t *testing.T) {
	th := newTestHub(t)
	ctx := context.Background()
	const owner, limited = pb.DeviceRole_DEVICE_ROLE_OWNER, pb.DeviceRole_DEVICE_ROLE_LIMITED
	wants := func(h *pb.ClientHello) {
		h.Platform = "ios"
		h.Capabilities = []string{protocol.CapTerminal, protocol.CapHubUpdate}
	}
	app, w := th.clientWith(t, owner, wants)
	if w.Update != nil {
		t.Fatalf("an update before any check: %v", w.Update)
	}
	th.clientWith(t, owner, nil) // an app from before hub_update
	th.clientWith(t, limited, wants)

	th.checkUpdate(ctx, released("v120", 120, nil), 120)
	th.checkUpdate(ctx, released("", 0, errors.New("the release is not signed")), 120)
	th.checkUpdate(ctx, released("v130", 130, nil), 120)
	if u := app.take(t, 1)[0].GetHubUpdate(); u.GetVersion() != "v130" || u.GetBuild() != 130 {
		t.Fatalf("event %v", u)
	}
	// Found again, or not looked at this time: nothing new to say.
	th.checkUpdate(ctx, released("v130", 130, nil), 120)
	th.checkUpdate(ctx, released("", 0, errors.New("offline")), 120)

	// Owners connecting now hear of it in the welcome; limited devices never.
	if _, w := th.clientWith(t, owner, nil); w.Update.GetBuild() != 130 || w.Update.GetVersion() != "v130" {
		t.Fatalf("owner's welcome %v", w)
	}
	if _, w := th.clientWith(t, limited, wants); w.Update != nil {
		t.Fatalf("limited device's welcome %v", w)
	}

	// Gone (this hub has it now, say): build 0.
	th.checkUpdate(ctx, released("v130", 130, nil), 130)
	if u := app.take(t, 1)[0].GetHubUpdate(); u == nil || u.Build != 0 {
		t.Fatalf("withdrawn %v", u)
	}

	// Only the app that asked for the events gets them.
	th.mu.Lock()
	n := 0
	for c := range th.clients {
		if c.hubUpdates {
			n++
		}
	}
	th.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d connections take HubUpdate", n)
	}
}

func TestLocalBuildDoesNotLook(t *testing.T) {
	th := newTestHub(t)
	done := make(chan struct{})
	go func() {
		th.RunUpdateChecks(context.Background(), func(context.Context) (string, int64, error) {
			t.Error("a local build looked for a release")
			return "", 0, nil
		}, 0)
		close(done)
	}()
	<-done
}
