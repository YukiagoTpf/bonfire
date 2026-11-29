package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// TestDesktopNotificationSmokeHub is launched by the packaged macOS smoke.
// Only this subprocess's stdin can generate a fixture event.
func TestDesktopNotificationSmokeHub(t *testing.T) {
	if os.Getenv("BONFIRE_DESKTOP_NOTIFY_SMOKE") != "1" {
		t.Skip("used by smoke-notify-mac.cjs")
	}
	th := newTestHub(t)
	th.Name = "notification-smoke"
	sender := &fakeSender{}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, sender)
	phoneCode, err := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "fixture phone", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := th.store.RedeemPairCode(phoneCode, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := th.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "fixture-phone"}); err != nil {
		t.Fatal(err)
	}
	code, err := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "fixture desktop", 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, address, pin := serveTLS(t, th.Hub, th.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	pusherDone := make(chan struct{})
	go func() {
		th.runPusher(ctx)
		close(pusherDone)
	}()
	t.Cleanup(func() { cancel(); <-pusherDone })
	waitFor(t, "pusher", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.Hub.fleet) == 2
	})
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "Fixture session",
		PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey("claude:a")) != nil })
	out := json.NewEncoder(os.Stdout)
	write := func(v any) {
		t.Helper()
		if err := out.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	write(map[string]string{"address": address, "code": code, "pin": pin, "session": th.skey("claude:a")})
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		switch input.Text() {
		case "ready":
			th.mu.Lock()
			ready := th.desktopForNoticeLocked() != nil
			th.mu.Unlock()
			write(map[string]bool{"ready": ready})
		case "question":
			openQuestion(d, t, "q1")
			write(map[string]bool{"opened": true})
		case "phone":
			write(map[string]int{"phone": len(sender.kinds())})
		default:
			t.Fatal("unknown fixture input")
		}
	}
	if err := input.Err(); err != nil {
		t.Fatal(err)
	}
}
