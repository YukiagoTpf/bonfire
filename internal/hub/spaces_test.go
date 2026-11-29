package hub

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

type nopProtocolTransport struct{}

func (nopProtocolTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (nopProtocolTransport) WriteFrame(context.Context, []byte) error { return nil }
func (nopProtocolTransport) Close(string) error                       { return nil }

func TestRelayOnlyUplinkEnforcesScope(t *testing.T) {
	logs := &syncBuf{}
	th := newTestHub(t)
	th.log = slog.New(slog.NewTextHandler(logs, nil))
	u := &uplink{
		h: th.Hub, cfg: LinkConfig{Name: "company", URL: "https://work.example.com:8443", Relay: true},
		log: th.log, machines: map[string]*daemonConn{},
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	u.t = nopProtocolTransport{}
	u.conn = protocol.NewConn(u.t, u, th.log)

	w, err := u.hello(&pb.LinkHello{
		ProtocolVersion: protocol.Version,
		HubId:           "hcompany1",
		HubName:         "Company",
		Machines: []*pb.LinkMachine{{
			Machine: &pb.Machine{MachineId: "mwork1", Name: "work-box", Online: true},
			Envs:    []*pb.EnvInfo{{EnvId: "native", Name: "work-box", Status: pb.EnvStatus_ENV_STATUS_ONLINE}},
		}},
	})
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	if len(w.GetCursors()) != 0 {
		t.Fatalf("relay-only welcome returned %d cursors, want 0", len(w.GetCursors()))
	}

	const (
		secretTitle = "CONFIDENTIAL_COMPANY_TITLE_99"
		secretBody  = "CONFIDENTIAL_COMPANY_SECRET_99"
		secretQ     = "CONFIDENTIAL_COMPANY_QUESTION_99"
	)
	u.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_LinkMachine{LinkMachine: &pb.LinkMachine{
		Machine: &pb.Machine{MachineId: "mwork2", Name: "work-box-2", Online: true},
	}}})
	u.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{
		MachineId: "mwork1", EnvId: "native",
		Sessions: []*pb.DaemonSession{{SessionId: "claude:secret1", Agent: "claude", Title: secretTitle, HostStatus: pb.HostStatus_HOST_STATUS_IDLE}},
	}}})
	u.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		MachineId: "mwork1", EnvId: "native", SessionId: "claude:secret1", History: "h1", Cursor: "1",
		Items: []*pb.Item{{Seq: 1, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: secretBody}},
	}}})
	u.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		Interaction: &pb.Interaction{
			Id:      "ix-secret",
			Session: &pb.SessionRef{MachineId: "mwork1", EnvId: "native", SessionId: "claude:secret1"},
			Title:   secretQ,
		},
	}}})

	// Nothing from fleet/session/item frames may be stored or attached.
	th.mu.Lock()
	machCount := len(th.machines)
	sessCount := len(th.sessions)
	ixCount := len(th.ixs)
	th.mu.Unlock()
	if machCount != 0 || sessCount != 0 || ixCount != 0 {
		t.Fatalf("relay-only uplink stored remote state: machines=%d sessions=%d ixs=%d", machCount, sessCount, ixCount)
	}
	if items, err := th.store.Items("hcompany1:mwork1/native/claude:secret1", 1, 10, 10); err != nil || len(items) != 0 {
		t.Fatalf("relay-only uplink stored company items: len=%d err=%v", len(items), err)
	}

	// Logs must record the drops without leaking any remote content.
	out := logs.String()
	for _, secret := range []string{secretTitle, secretBody, secretQ} {
		if strings.Contains(out, secret) {
			t.Fatalf("logs leaked remote content %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "relay-only") {
		t.Fatalf("expected drop warning in logs, got:\n%s", out)
	}

	// LinkAttention is still accepted and recorded.
	u.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_LinkAttention{LinkAttention: &pb.LinkAttention{
		HubId: "hcompany1", HubName: "Company", Waiting: 2,
	}}})
	row, err := th.store.Link("company")
	if err != nil || row.Waiting != 2 {
		t.Fatalf("LinkAttention on relay-only uplink: row=%+v err=%v", row, err)
	}
}

func TestLinkAttentionIgnoredPreHelloAndClipsName(t *testing.T) {
	th := newTestHub(t)
	fs := &fakeSender{gone: map[string]bool{}}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_APNS, fs)
	dev, _ := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if err := th.store.PutPushTarget(PushTarget{
		DeviceID: dev.ID, Platform: pb.PushPlatform_PUSH_PLATFORM_APNS,
		Token: "apns-tok", AppID: "app.bonfire", Prefs: &pb.PushPrefs{},
	}); err != nil {
		t.Fatal(err)
	}

	u := &uplink{
		h: th.Hub, cfg: LinkConfig{Name: "work", Relay: true},
		log: th.log, welcomed: false, remoteID: "",
		machines: map[string]*daemonConn{},
		wake:     make(chan struct{}, 1), done: make(chan struct{}),
	}

	// 1. Pre-hello LinkAttention must be completely ignored (no push, no waiting stored).
	u.applyAttention(&pb.LinkAttention{
		HubId:   "../evil?foo=bar#x",
		HubName: "Spoofed",
		Waiting: 1,
	})
	time.Sleep(50 * time.Millisecond)
	if len(fs.kinds()) != 0 {
		t.Fatalf("pre-hello LinkAttention sent push: %+v", fs.last())
	}
	if row, _ := th.store.Link("work"); row.Waiting != 0 {
		t.Fatalf("pre-hello LinkAttention persisted waiting=%d", row.Waiting)
	}

	// 2. Post-hello LinkAttention uses validated u.remoteID and clips oversized HubName.
	th.mu.Lock()
	u.welcomed = true
	u.remoteID = "hwork1"
	th.mu.Unlock()
	u.applyAttention(&pb.LinkAttention{
		HubId:   "../ignored",
		HubName: strings.Repeat("A", 200),
		Waiting: 1,
	})
	waitFor(t, "space_waiting push", func() bool { return len(fs.kinds()) == 1 })
	m := fs.last()
	if got := m.Data["link"]; got != "bonfire://space/hwork1" {
		t.Fatalf("push link=%q, want bonfire://space/hwork1", got)
	}
	if n := utf8.RuneCountInString(m.Data["hub_name"]); n > 64 {
		t.Fatalf("hub_name not clipped: %d runes (%q)", n, m.Data["hub_name"])
	}
}
