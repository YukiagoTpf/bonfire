package hub

import (
	"context"
	"slices"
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

// A destructive permission comes as a kind of its own, which the apps give
// no allow button, and so does one that cannot be allowed just once; an
// ordinary one keeps "permission".
func TestPushDestructivePermission(t *testing.T) {
	once := []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE}
	for _, c := range []struct {
		perm *pb.PermissionRequest
		kind string
	}{
		{&pb.PermissionRequest{ToolName: "Bash", Summary: "ls", Scopes: once}, "permission"},
		{&pb.PermissionRequest{ToolName: "run_command", Summary: "ls", Options: []*pb.PermissionOption{{Id: "a", Kind: "allow_once"}, {Id: "d", Kind: "deny_once"}}}, "permission"},
		{&pb.PermissionRequest{ToolName: "Bash", Summary: "rm -rf build", Destructive: true, Scopes: once}, "permission_destructive"},
		{&pb.PermissionRequest{ToolName: "run_command", Summary: "x", Options: []*pb.PermissionOption{{Id: "a", Kind: "allow_once", Destructive: true}}}, "permission_destructive"},
		// The daemon would refuse "allow once": no allow button.
		{&pb.PermissionRequest{ToolName: "network", Summary: "example.com", Options: []*pb.PermissionOption{{Id: "h", Kind: "allow_always"}, {Id: "d", Kind: "deny_once"}}}, "permission_open"},
		{&pb.PermissionRequest{ToolName: "run_command", Summary: "no options"}, "permission_open"},
		{&pb.PermissionRequest{ToolName: "Bash", Summary: "session only", Scopes: []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_SESSION}}, "permission_open"},
		{&pb.PermissionRequest{ToolName: "Bash", Summary: "rm -rf x", Destructive: true}, "permission_open"},
	} {
		r := newPushRig(t, nil)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id: "p1", Session: &pb.SessionRef{SessionId: "claude:a"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
				Content: &pb.Interaction_Permission{Permission: c.perm},
			},
		}}})
		waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
		if d := r.fs.last().Data; d["ix_kind"] != c.kind {
			t.Errorf("%s: ix_kind %q, want %q", c.perm.GetSummary(), d["ix_kind"], c.kind)
		}
	}
}

// A single choice gets its options as buttons, unless they have previews:
// those are picked in the app, where the previews show.
func TestPushQuestionOptions(t *testing.T) {
	push := func(preview string) map[string]string {
		r := newPushRig(t, nil)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id: "q1", Session: &pb.SessionRef{SessionId: "claude:a"}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a layout", Options: []*pb.QuestionOption{
					{Label: "Tabs", Preview: preview}, {Label: "One page"},
				}}}}},
			},
		}}})
		waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
		return r.fs.last().Data
	}
	if d := push(""); d["options"] != `[{"key":"Tabs","label":"Tabs"},{"key":"One page","label":"One page"}]` {
		t.Fatalf("question push %v", d)
	}
	if d := push("┌──┐\n│  │\n└──┘"); d["ix"] != "q1" || d["options"] != "" {
		t.Fatalf("question with previews pushed %v", d)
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
	// The token is deleted first and the count is refreshed after it, in
	// another goroutine, so waiting for the store alone can read the old
	// count.
	waitFor(t, "dead token forgotten", func() bool {
		ts, _ := r.store.PushTargets()
		if len(ts) != 0 {
			return false
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.pushable == 0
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

func screenCard(id, rev string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: id, Session: &pb.SessionRef{SessionId: "claude:a"}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN,
			Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{Question: "Which hub?", Rev: rev, Options: []*pb.DialogOption{{Key: "1", Label: "Home"}}}},
		},
	}}}
}

func closedLocally(id string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: "native", InteractionId: id, Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY,
	}}}
}

func TestPushDialogChangesBuzzOnce(t *testing.T) {
	old := cardSettle
	cardSettle = 500 * time.Millisecond
	t.Cleanup(func() { cardSettle = old })
	r := newPushRig(t, nil)
	r.d.send(t, screenCard("d1", "r1"))
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
	// Four questions in one dialog, answered on the computer with typing:
	// each change of the screen is a new card.
	prev := "d1"
	for _, id := range []string{"d2", "d3", "d4"} {
		r.d.send(t, closedLocally(prev))
		r.d.send(t, screenCard(id, "r-"+id))
		prev = id
	}
	waitFor(t, "last card", func() bool {
		ix := r.fleet.ix("d4")
		return ix != nil && ix.State == pb.InteractionState_INTERACTION_STATE_PENDING
	})
	time.Sleep(cardSettle + 200*time.Millisecond)
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("changes of one dialog pushed again: %v", k)
	}
	// Done: the notification of the first card goes, once.
	r.d.send(t, closedLocally("d4"))
	waitFor(t, "dismiss", func() bool { return len(r.fs.kinds()) == 2 })
	if d := r.fs.last().Data; d["kind"] != "dismiss" || d["ix"] != "d1" || d["by"] != "local" {
		t.Fatalf("dismiss %v", d)
	}
	time.Sleep(cardSettle + 200*time.Millisecond)
	if k := r.fs.kinds(); len(k) != 2 {
		t.Fatalf("pushes %v", k)
	}
}

func TestPushOneNotificationPerSession(t *testing.T) {
	r := newPushRig(t, nil)
	openQuestion(r.d, t, "q1")
	waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
	openQuestion(r.d, t, "q2")
	waitFor(t, "second card", func() bool { return r.fleet.ix("q2") != nil })
	time.Sleep(100 * time.Millisecond)
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("a second card of the session pushed: %v", k)
	}
	// Answered on the phone: that notification goes, the next card's comes.
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q1", Resolution: answer("Blue")}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "next card's push", func() bool { return len(r.fs.kinds()) == 3 })
	r.fs.mu.Lock()
	got := []string{r.fs.sent[1].Data["kind"] + " " + r.fs.sent[1].Data["ix"], r.fs.sent[2].Data["kind"] + " " + r.fs.sent[2].Data["ix"]}
	r.fs.mu.Unlock()
	// Each push goes out on its own goroutine (pusher.send), so the two may
	// arrive either way round; they are for different cards (collapse keys
	// i:q1 and i:q2), so the order does not matter on the phone.
	slices.Sort(got)
	if got[0] != "dismiss q1" || got[1] != "needs_you q2" {
		t.Fatalf("pushes %v", got)
	}
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q2", Resolution: answer("Red")}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "dismiss", func() bool { return len(r.fs.kinds()) == 4 })
	if d := r.fs.last().Data; d["kind"] != "dismiss" || d["ix"] != "q2" {
		t.Fatalf("dismiss %v", d)
	}
}

func TestNoTurnDoneAtTheComputer(t *testing.T) {
	r := newPushRig(t, nil)
	ref := &pb.SessionRef{MachineId: r.dev.ID, EnvId: "native", SessionId: "claude:a"}
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))

	// Back to the computer from the phone: its turns end unannounced.
	if _, err := r.returnToComputer(r.phone, &pb.ReturnToComputer{Session: ref}); err != nil {
		t.Fatal(err)
	}
	endTurn(t, r.d, "", "1", 1_000_000)
	time.Sleep(3 * turnDoneDelay)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed while at the computer: %v", k)
	}

	// The app comes to the front a while later: back at the phone.
	r.backAtPhone(r.phone.ID) // right after asking: still at the computer
	r.clock.add(2 * time.Minute)
	r.backAtPhone(r.phone.ID)
	endTurn(t, r.d, "1", "2", 2_000_000)
	waitFor(t, "turn push", func() bool { return len(r.fs.kinds()) == 1 })

	// Or half an hour passes.
	r.returnToComputer(r.phone, &pb.ReturnToComputer{Session: ref})
	r.clock.add(31 * time.Minute)
	endTurn(t, r.d, "2", "3", 3_000_000)
	waitFor(t, "turn push", func() bool { return len(r.fs.kinds()) == 2 })
}
