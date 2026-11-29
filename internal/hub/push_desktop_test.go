package hub

import (
	"context"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func desktopPushClient(t *testing.T, r *pushRig, role pb.DeviceRole, platform string, caps ...string) (*fakeClient, *pb.Welcome) {
	t.Helper()
	code, err := r.store.CreatePairCode(role, "desktop", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := r.store.RedeemPairCode(code, platform)
	if err != nil {
		t.Fatal(err)
	}
	a, b := protocol.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeClient{gone: make(chan struct{})}
	f.conn = protocol.NewConn(b, f, nil)
	go func() {
		r.ServeClient(ctx, a, dev)
		close(f.gone)
	}()
	go f.conn.Run(ctx)
	t.Cleanup(func() { cancel(); <-f.gone })
	reply, err := f.call(t, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
		ProtocolVersion: protocol.Version, Platform: "desktop", Capabilities: caps,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return f, reply.GetWelcome()
}

func reportDesktopPushState(t *testing.T, client *fakeClient, state *pb.DesktopNotifyState) {
	t.Helper()
	err := client.conn.Notify(context.Background(), &pb.Envelope{Body: &pb.Envelope_ClientState{ClientState: &pb.ClientState{
		DesktopNotify: state,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	// The subscription request is read after the state event has been handled.
	if _, err := client.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	client.take(t, 1)
}

func TestDesktopPushRoutesCard(t *testing.T) {
	r := newPushRig(t, nil)
	desktop, welcome := desktopPushClient(t, r, pb.DeviceRole_DEVICE_ROLE_OWNER, "desktop", protocol.CapDesktopNotify)
	reportDesktopPushState(t, desktop, &pb.DesktopNotifyState{Unlocked: true, Ready: true})
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native", Interaction: &pb.Interaction{
			Id: "q1", Session: &pb.SessionRef{SessionId: "claude:a"},
			Content: &pb.Interaction_Question{Question: &pb.Questions{
				Questions: []*pb.Question{{Question: "Use password=example-secret-value?"}},
			}},
		},
	}}})
	waitFor(t, "desktop or phone decision", func() bool {
		desktop.mu.Lock()
		defer desktop.mu.Unlock()
		for _, ev := range desktop.evs {
			if n := ev.GetDesktopNotification(); n != nil {
				return true
			}
		}
		return len(r.fs.kinds()) > 0
	})
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	var notices []*pb.DesktopNotification
	for _, ev := range desktop.evs {
		if n := ev.GetDesktopNotification(); n != nil {
			notices = append(notices, n)
		}
	}
	if kinds := r.fs.kinds(); !protocol.HasCap(welcome.GetCapabilities(), protocol.CapDesktopNotify) || len(notices) != 1 || len(kinds) != 0 {
		t.Fatalf("notification decision: %d desktop notices, phone kinds %v, capabilities %v", len(notices), kinds, welcome.GetCapabilities())
	}
	n := notices[0]
	if n.Kind != "needs_you" || n.Title != "fix login" || n.Text != "Use password=•••?" || sessionKey(n.Session) != r.skey("claude:a") {
		t.Fatalf("desktop notification %v", n)
	}
}

func TestDesktopPushFallsBack(t *testing.T) {
	owner, limited := pb.DeviceRole_DEVICE_ROLE_OWNER, pb.DeviceRole_DEVICE_ROLE_LIMITED
	for _, tc := range []struct {
		name     string
		state    *pb.DesktopNotifyState
		role     pb.DeviceRole
		platform string
		legacy   bool
		offline  bool
	}{
		{name: "locked", role: owner, platform: "desktop", state: &pb.DesktopNotifyState{Ready: true}},
		{name: "not ready", role: owner, platform: "desktop", state: &pb.DesktopNotifyState{Unlocked: true}},
		{name: "foreground", role: owner, platform: "desktop", state: &pb.DesktopNotifyState{Unlocked: true, Ready: true, Foreground: true}},
		{name: "offline", role: owner, platform: "desktop", offline: true},
		{name: "limited", role: limited, platform: "desktop"},
		{name: "wrong pairing platform", role: owner, platform: "android"},
		{name: "not negotiated", role: owner, platform: "desktop", legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPushRig(t, nil)
			caps := []string{protocol.CapDesktopNotify}
			if tc.legacy {
				caps = nil
			}
			desktop, welcome := desktopPushClient(t, r, tc.role, tc.platform, caps...)
			if got, want := protocol.HasCap(welcome.Capabilities, protocol.CapDesktopNotify), tc.role == owner && tc.platform == "desktop" && !tc.legacy; got != want {
				t.Fatalf("desktop notification capability = %v, want %v", got, want)
			}
			state := tc.state
			if state == nil {
				state = &pb.DesktopNotifyState{Unlocked: true, Ready: true}
			}
			reportDesktopPushState(t, desktop, state)
			if tc.offline {
				desktop.conn.Close("offline")
				<-desktop.gone
			}
			openQuestion(r.d, t, "q1")
			waitFor(t, "phone push", func() bool { return len(r.fs.kinds()) == 1 })
			desktop.mu.Lock()
			defer desktop.mu.Unlock()
			for _, ev := range desktop.evs {
				if ev.GetDesktopNotification() != nil {
					t.Fatal("also delivered a desktop notification")
				}
			}
		})
	}
}

func TestDesktopPushRechecksBeforeDecision(t *testing.T) {
	for _, condition := range []string{"disconnect", "not ready"} {
		t.Run(condition, func(t *testing.T) {
			r := newPushRig(t, nil)
			desktop, welcome := desktopPushClient(t, r, pb.DeviceRole_DEVICE_ROLE_OWNER, "desktop", protocol.CapDesktopNotify)
			reportDesktopPushState(t, desktop, &pb.DesktopNotifyState{Unlocked: true, Ready: true})
			r.mu.Lock()
			c := r.desktopForNoticeLocked()
			r.mu.Unlock()
			if c == nil || c.dev.ID != welcome.DeviceId {
				t.Fatal("desktop must be eligible before we evaluate preferences")
			}
			first := true
			route := r.sendNotice(splitKey(r.skey("claude:a")), PushMessage{Data: map[string]string{"kind": "needs_you"}}, func(PushTarget) bool {
				if first {
					first = false
					switch condition {
					case "disconnect":
						desktop.conn.Close("lost during decision")
						<-desktop.gone
					case "not ready":
						r.mu.Lock()
						c.desktopReady = false
						r.mu.Unlock()
					}
				}
				return true
			})
			if route != noticePhone {
				t.Fatalf("route = %s, want phone", route)
			}
			waitFor(t, "phone push", func() bool { return len(r.fs.kinds()) == 1 })
		})
	}
}

func TestDesktopPushFullQueue(t *testing.T) {
	r := newPushRig(t, nil)
	transport, _ := protocol.Pipe()
	c := &clientConn{dev: &Device{ID: "desktop"}, conn: protocol.NewConn(transport, nil, nil),
		desktopReady: true, out: make(chan *pb.Envelope, 1)}
	c.out <- &pb.Envelope{}
	r.mu.Lock()
	r.clients[c] = true
	r.mu.Unlock()
	route := r.sendNotice(splitKey(r.skey("claude:a")), PushMessage{Data: map[string]string{"kind": "needs_you"}}, func(PushTarget) bool {
		return true
	})
	if route != noticePhone {
		t.Fatalf("full queue route = %s, want phone", route)
	}
	waitFor(t, "phone push", func() bool { return len(r.fs.kinds()) == 1 })
}

func TestDesktopPushRespectsPreferences(t *testing.T) {
	r := newPushRig(t, &pb.PushPrefs{MuteNeedsYou: true, TurnDone: pb.TurnDonePush_TURN_DONE_PUSH_NEVER})
	desktop, _ := desktopPushClient(t, r, pb.DeviceRole_DEVICE_ROLE_OWNER, "desktop", protocol.CapDesktopNotify)
	reportDesktopPushState(t, desktop, &pb.DesktopNotifyState{Unlocked: true, Ready: true})
	ref := splitKey(r.skey("claude:a"))
	if route := r.sendNotice(ref, PushMessage{Data: map[string]string{"kind": "needs_you"}}, func(target PushTarget) bool {
		return !target.Prefs.GetMuteNeedsYou()
	}); route != noticeNone {
		t.Fatalf("muted card route = %s", route)
	}
	if route := r.sendNotice(ref, PushMessage{Data: map[string]string{"kind": "turn_done"}}, func(target PushTarget) bool {
		return wantsTurnDone(target.Prefs, time.Hour)
	}); route != noticeNone {
		t.Fatalf("muted turn route = %s", route)
	}
}

func TestDesktopPushRoutesTurn(t *testing.T) {
	r := newPushRig(t, &pb.PushPrefs{TurnDone: pb.TurnDonePush_TURN_DONE_PUSH_ALWAYS, PushAtComputer: true})
	desktop, _ := desktopPushClient(t, r, pb.DeviceRole_DEVICE_ROLE_OWNER, "desktop", protocol.CapDesktopNotify)
	reportDesktopPushState(t, desktop, &pb.DesktopNotifyState{Unlocked: true, Ready: true})
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	endTurn(t, r.d, "", "1", 1_000_000)
	waitFor(t, "desktop turn notification", func() bool {
		desktop.mu.Lock()
		defer desktop.mu.Unlock()
		for _, ev := range desktop.evs {
			if n := ev.GetDesktopNotification(); n != nil {
				return n.Kind == "turn_done" && n.Text == "done it"
			}
		}
		return false
	})
	if kinds := r.fs.kinds(); len(kinds) != 0 {
		t.Fatalf("turn also pushed to phone: %v", kinds)
	}
}
