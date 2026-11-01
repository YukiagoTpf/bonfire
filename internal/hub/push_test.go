package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakeSender records pushes; tokens in gone are dead.
type fakeSender struct {
	mu   sync.Mutex
	sent []PushMessage
	to   []string
	gone map[string]bool
}

func (f *fakeSender) Send(_ context.Context, t PushTarget, m PushMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone[t.Token] {
		return ErrPushTokenGone
	}
	f.sent, f.to = append(f.sent, m), append(f.to, t.Token)
	return nil
}

func (f *fakeSender) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent {
		out = append(out, m.Data["kind"])
	}
	return out
}

func (f *fakeSender) last() PushMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent[len(f.sent)-1]
}

type pushRig struct {
	*testHub
	d     *fakeDaemon
	fs    *fakeSender
	phone *Device
}

func newPushRig(t *testing.T, prefs *pb.PushPrefs) *pushRig {
	t.Helper()
	old := turnDoneDelay
	turnDoneDelay = 100 * time.Millisecond
	t.Cleanup(func() { turnDoneDelay = old })
	th := newTestHub(t)
	fs := &fakeSender{gone: map[string]bool{}}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Fold", time.Minute)
	phone, _, err := th.store.RedeemPairCode(code, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := th.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok", Prefs: prefs}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go th.runPusher(ctx)
	waitFor(t, "pusher", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.Hub.fleet) == 2
	})
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey("claude:a")) != nil })
	return &pushRig{testHub: th, d: d, fs: fs, phone: phone}
}

func TestPushCardThenDismiss(t *testing.T) {
	r := newPushRig(t, nil)
	// No app is connected, but the phone gets pushes: the card is kept,
	// not handed back to the terminal.
	openQuestion(r.d, t, "q1")
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
	m := r.fs.last()
	if d := m.Data; d["kind"] != "needs_you" || d["ix"] != "q1" || d["ix_kind"] != "question" || d["text"] != "Pick a color" ||
		d["title"] != "fix login" || d["machine"] != "mac" || d["session"] != r.skey("claude:a") || m.CollapseKey != "i:q1" {
		t.Fatalf("card push %+v", m)
	}
	if ix := r.fleet.ix("q1"); ix == nil || ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
		t.Fatalf("card %v", ix)
	}
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q1", Resolution: answer("Blue")}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "dismiss", func() bool { return len(r.fs.kinds()) == 2 })
	if d := r.fs.last().Data; d["kind"] != "dismiss" || d["ix"] != "q1" || d["state"] != "resolved" || d["by"] != "Fold" {
		t.Fatalf("dismiss %v", d)
	}
}

func TestPushDialogOptions(t *testing.T) {
	r := newPushRig(t, nil)
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: "d1", Session: &pb.SessionRef{SessionId: "claude:a"}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN,
			Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{Question: "Run this command?", Rev: "r1", Options: []*pb.DialogOption{
				{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}, {Key: "3", Label: "Tell Claude what to do", Kind: "type_something"},
			}}},
		},
	}}})
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
	d := r.fs.last().Data
	if d["ix_kind"] != "dialog" || d["rev"] != "r1" || d["text"] != "Run this command?" ||
		d["options"] != `[{"key":"1","label":"Yes"},{"key":"2","label":"No"}]` {
		t.Fatalf("dialog push %v", d)
	}
}

func TestNoPushToTheForeground(t *testing.T) {
	r := newPushRig(t, nil)
	app := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	// The connected app's device is the one that gets pushes.
	var dev *Device
	r.mu.Lock()
	for c := range r.clients {
		dev = c.dev
	}
	r.mu.Unlock()
	r.unregisterPush(r.phone)
	if err := r.registerPush(dev, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok-app"}); err != nil {
		t.Fatal(err)
	}
	openQuestion(r.d, t, "q1")
	waitFor(t, "card", func() bool { return r.fleet.ix("q1") != nil })
	time.Sleep(50 * time.Millisecond)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed to an app in the foreground: %v", k)
	}
	app.conn.Notify(context.Background(), &pb.Envelope{Body: &pb.Envelope_ClientState{ClientState: &pb.ClientState{Foreground: false}}})
	waitFor(t, "background", func() bool { return !r.foreground(dev.ID) })
	openQuestion(r.d, t, "q2")
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
}

func endTurn(t *testing.T, d *fakeDaemon, prev, cur string, ts int64) {
	t.Helper()
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true, TsMs: ts},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "done it", TsMs: ts + 150_000},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, TsMs: ts + 150_000},
	}, prev, cur)
}

func TestPushTurnDone(t *testing.T) {
	r := newPushRig(t, nil) // default: turns of 2 minutes or more
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	endTurn(t, r.d, "", "1", 1_000_000)
	waitFor(t, "turn push", func() bool { return len(r.fs.kinds()) == 1 })
	if d := r.fs.last().Data; d["kind"] != "turn_done" || d["text"] != "done it" || d["duration_ms"] != "150000" {
		t.Fatalf("turn push %v", d)
	}

	// Looked at within the delay: no push.
	endTurn(t, r.d, "1", "2", 2_000_000)
	if err := r.markSeen(&pb.SessionRef{MachineId: r.dev.ID, EnvId: "native", SessionId: "claude:a"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * turnDoneDelay)
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("pushed a turn that was seen: %v", k)
	}
}

func TestPushPrefsAndDeadTokens(t *testing.T) {
	r := newPushRig(t, &pb.PushPrefs{TurnDone: pb.TurnDonePush_TURN_DONE_PUSH_NEVER, MuteNeedsYou: true})
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	endTurn(t, r.d, "", "1", 1_000_000)
	time.Sleep(3 * turnDoneDelay)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed against the prefs: %v", k)
	}
	// A muted phone does not count as able to answer.
	openQuestion(r.d, t, "q1")
	waitFor(t, "handed back", func() bool {
		select {
		case res := <-r.d.resolves:
			return res.GetResolution().GetHandBack() != nil
		default:
			return false
		}
	})

	r.registerPush(r.phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok2"})
	r.fs.mu.Lock()
	r.fs.gone["tok2"] = true
	r.fs.mu.Unlock()
	openQuestion(r.d, t, "q2")
	waitFor(t, "dead token forgotten", func() bool {
		ts, _ := r.store.PushTargets()
		return len(ts) == 0
	})
	r.mu.Lock()
	pushable := r.pushable
	r.mu.Unlock()
	if pushable != 0 {
		t.Fatalf("pushable %d", pushable)
	}
}

func TestPushTextIsPlain(t *testing.T) {
	md := "## 结果\n\n**图标：**6 个方向，见 [文档](https://example.com/a)。\n\n```go\nx := 1\n```\n- 跑了 `go test`\n---\n"
	if got, want := plain(md), "结果 图标：6 个方向，见 文档。 跑了 go test"; got != want {
		t.Fatalf("plain = %q, want %q", got, want)
	}
}
