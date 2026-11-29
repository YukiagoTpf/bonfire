package hub

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestHubLinkRelayExportsNothing(t *testing.T) {
	lp := newLinkPair(t, func(*testHub) LinkScope { return LinkScope{Relay: true} })
	waitFor(t, "relay connected", func() bool { return lp.status(t).Status == LinkConnected })
	if lp.agg.fleet.machine(lp.machine) != nil {
		t.Fatal("relay link exported a machine")
	}
	if items, _ := lp.agg.store.Items(lp.key, 1, 0, 100); len(items) != 0 {
		t.Fatalf("relay link exported items: %d", len(items))
	}
	p := &linkPeer{h: lp.remote.Hub, scope: LinkScope{Relay: true}, dev: &Device{ID: "l1", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}}
	p.welcomed.Store(true)
	for _, ev := range []*pb.Envelope{
		{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{MachineId: lp.remote.dev.ID, EnvId: "native"}}},
		{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{MachineId: lp.remote.dev.ID, EnvId: "native", SessionId: "claude:a"}}},
	} {
		if p.allowed(ev) {
			t.Fatalf("relay allowed %T", ev.Body)
		}
	}
}

func TestHubLinkAttentionToLinkedSpace(t *testing.T) {
	old := attentionDebounce
	attentionDebounce = 20 * time.Millisecond
	t.Cleanup(func() { attentionDebounce = old })

	r, d := newRemote(t)
	r.answerers = 1
	srv := httptest.NewServer(r.Handler())
	t.Cleanup(srv.Close)
	_, file := linkToken(t, r, srv.URL, "", LinkScope{Relay: true})
	agg := newTestHub(t)
	fs := &fakeSender{gone: map[string]bool{}}
	agg.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	code, _ := agg.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Fold", time.Minute)
	phone, _, err := agg.store.RedeemPairCode(code, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := agg.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok", Prefs: &pb.PushPrefs{}}); err != nil {
		t.Fatal(err)
	}
	limCode, _ := agg.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_LIMITED, "watch", time.Minute)
	limited, _, err := agg.store.RedeemPairCode(limCode, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := agg.registerPush(limited, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "lim", Prefs: &pb.PushPrefs{}}); err != nil {
		t.Fatal(err)
	}

	chain(t, agg, LinkConfig{Name: "work", URL: srv.URL, TokenFile: file, Relay: true})
	waitFor(t, "relay connected", func() bool {
		row, _ := agg.store.Link("work")
		return row.Status == LinkConnected
	})

	c, welcome := agg.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, func(h *pb.ClientHello) {
		h.Capabilities = []string{protocol.CapSpaces}
	})
	if !protocol.HasCap(welcome.Capabilities, protocol.CapSpaces) {
		t.Fatalf("Welcome missing spaces: %v", welcome.Capabilities)
	}
	if _, err := c.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	snap := c.take(t, 1)[0].GetFleetUpdate()
	if snap == nil || !snap.Full {
		t.Fatalf("fleet snapshot %v", snap)
	}
	if len(snap.Spaces) != 1 || snap.Spaces[0].HubId != r.ID || !snap.Spaces[0].Relay || !snap.Spaces[0].Reachable {
		t.Fatalf("spaces %+v", snap.Spaces)
	}

	openQuestion(d, t, "q1")
	waitFor(t, "waiting count", func() bool {
		row, _ := agg.store.Link("work")
		return row.Waiting == 1
	})
	waitFor(t, "space push", func() bool { return len(fs.kinds()) >= 1 })
	m := fs.last()
	if d := m.Data; d["kind"] != "space_waiting" || d["hub"] != r.ID || d["text"] != "有 1 件事要你回答" ||
		d["link"] != "bonfire://space/"+r.ID || strings.Contains(d["text"], "Pick a color") || m.CollapseKey != "space:"+r.ID {
		t.Fatalf("space push %+v", m)
	}
	if strings.Contains(m.Data["title"], "fix the bug") {
		t.Fatal("push carried session content")
	}
	for _, tok := range fs.to {
		if tok == "lim" {
			t.Fatal("pushed to a limited device")
		}
	}

	waitFor(t, "fleet waiting", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := len(c.evs) - 1; i >= 0; i-- {
			for _, sp := range c.evs[i].GetFleetUpdate().GetSpaces() {
				if sp.HubId == r.ID && sp.Waiting == 1 {
					return true
				}
			}
		}
		return false
	})
}

func TestSpaceWaitingHonoursMute(t *testing.T) {
	old := attentionDebounce
	attentionDebounce = 20 * time.Millisecond
	t.Cleanup(func() { attentionDebounce = old })

	r, d := newRemote(t)
	r.answerers = 1
	srv := httptest.NewServer(r.Handler())
	t.Cleanup(srv.Close)
	_, file := linkToken(t, r, srv.URL, "", LinkScope{Relay: true})
	agg := newTestHub(t)
	fs := &fakeSender{gone: map[string]bool{}}
	agg.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	code, _ := agg.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Fold", time.Minute)
	phone, _, _ := agg.store.RedeemPairCode(code, "android")
	if err := agg.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok", Prefs: &pb.PushPrefs{MuteNeedsYou: true}}); err != nil {
		t.Fatal(err)
	}
	chain(t, agg, LinkConfig{Name: "work", URL: srv.URL, TokenFile: file, Relay: true})
	waitFor(t, "relay connected", func() bool {
		row, _ := agg.store.Link("work")
		return row.Status == LinkConnected
	})
	openQuestion(d, t, "q1")
	waitFor(t, "waiting stored", func() bool {
		row, _ := agg.store.Link("work")
		return row.Waiting == 1
	})
	time.Sleep(80 * time.Millisecond)
	if k := fs.kinds(); len(k) != 0 {
		t.Fatalf("muted device got %v", k)
	}
}

func TestStoreLinkWaiting(t *testing.T) {
	th := newTestHub(t)
	if err := th.store.SetLinkWaiting("work", 3); err != nil {
		t.Fatal(err)
	}
	row, err := th.store.Link("work")
	if err != nil || row.Waiting != 3 {
		t.Fatalf("row %+v %v", row, err)
	}
	list, err := th.store.Links()
	if err != nil || len(list) != 1 || list[0].Waiting != 3 {
		t.Fatalf("list %+v %v", list, err)
	}
}
