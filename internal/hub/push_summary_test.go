package hub

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestBuildFleetSummary(t *testing.T) {
	ref := func(sid string) *pb.SessionRef {
		return &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: sid}
	}
	sessions := []*pb.SessionSummary{
		{Ref: ref("idle"), State: pb.SessionState_SESSION_STATE_IDLE, Title: "resting"},
		{Ref: ref("w-new"), State: pb.SessionState_SESSION_STATE_WORKING, Title: "new work", TurnStartedAtMs: 3000},
		{Ref: ref("w-old"), State: pb.SessionState_SESSION_STATE_WORKING, Title: "old work", TurnStartedAtMs: 1000},
		{Ref: ref("w-unknown"), State: pb.SessionState_SESSION_STATE_WORKING, Cwd: "/home/me/project"},
		{Ref: ref("u-old"), State: pb.SessionState_SESSION_STATE_UNREAD, Title: "done long ago", LastTurnEndedAtMs: 500, LastText: "**All** done"},
		{Ref: ref("u-new"), State: pb.SessionState_SESSION_STATE_UNREAD, Title: "just done", LastTurnEndedAtMs: 4000},
		{Ref: ref("n1"), State: pb.SessionState_SESSION_STATE_NEEDS_YOU, Title: "asks", Agent: "claude"},
	}
	pending := []*pb.Interaction{
		{Id: "later", Session: ref("n1"), State: pb.InteractionState_INTERACTION_STATE_PENDING, CreatedAtMs: 900,
			Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{Question: "Second?"}}},
		{Id: "first", Session: ref("n1"), State: pb.InteractionState_INTERACTION_STATE_PENDING, CreatedAtMs: 800,
			Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{ToolName: "Bash", Summary: "rm -r build"}}},
		{Id: "done", Session: ref("w-old"), State: pb.InteractionState_INTERACTION_STATE_RESOLVED, CreatedAtMs: 1},
	}
	sum := BuildFleetSummary(sessions, pending, map[string]string{"m1": "my-mac"}, 6)
	if sum.NeedsYou != 1 || sum.Working != 3 || sum.Unread != 2 {
		t.Fatalf("counts %+v", sum)
	}
	var order []string
	for _, e := range sum.Top {
		order = append(order, e.Session[len("m1/native/"):])
	}
	want := []string{"n1", "w-old", "w-new", "w-unknown", "u-new", "u-old"}
	if len(order) != len(want) {
		t.Fatalf("order %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}
	if e := sum.Top[0]; e.State != "needs_you" || e.Since != 800 || e.Text != "Bash: rm -r build" || e.Machine != "my-mac" || e.Agent != "claude" {
		t.Fatalf("needs you %+v", e)
	}
	if e := sum.Top[3]; e.Title != "project" || e.Since != 0 || e.Text != "" {
		t.Fatalf("working %+v", e)
	}
	if e := sum.Top[5]; e.Text != "All done" || e.Since != 500 {
		t.Fatalf("unread %+v", e)
	}
	if short := BuildFleetSummary(sessions, pending, nil, 2); len(short.Top) != 2 || short.Working != 3 {
		t.Fatalf("cut to 2: %+v", short)
	}
}

type summaryRig struct {
	*testHub
	d     *fakeDaemon
	fs    *fakeSender
	phone *Device
}

// newSummaryRig is a hub that sends summaries to one phone that wants them.
func newSummaryRig(t *testing.T) *summaryRig {
	t.Helper()
	old := summaryCoalesce
	summaryCoalesce = 150 * time.Millisecond
	t.Cleanup(func() { summaryCoalesce = old })
	th := newTestHub(t)
	fs := &fakeSender{gone: map[string]bool{}}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Fold", time.Minute)
	phone, _, err := th.store.RedeemPairCode(code, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := th.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok", Prefs: &pb.PushPrefs{Summary: true}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done // before the timings are put back
	})
	go func() {
		th.runSummaryPusher(ctx)
		close(done)
	}()
	waitFor(t, "summary pusher", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.Hub.fleet) == 2
	})
	return &summaryRig{testHub: th, d: th.connect(t), fs: fs, phone: phone}
}

func (r *summaryRig) top(t *testing.T, m PushMessage) []SummaryEntry {
	t.Helper()
	var top []SummaryEntry
	if err := json.Unmarshal([]byte(m.Data["top"]), &top); err != nil {
		t.Fatal(err)
	}
	return top
}

func (r *summaryRig) settle() { time.Sleep(summaryCoalesce + 150*time.Millisecond) }

func TestSummaryPush(t *testing.T) {
	r := newSummaryRig(t)
	if caps := r.summaryCaps(); len(caps) != 1 || caps[0] != protocol.CapSummaryPush {
		t.Fatalf("caps %v", caps)
	}
	// A session starts working: sent after the wait, without waking the phone.
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "working summary", func() bool { return len(r.fs.kinds()) == 1 })
	m := r.fs.last()
	if d := m.Data; d["kind"] != "summary" || d["hub"] != r.ID || d["working"] != "1" || d["needs_you"] != "0" || d["unread"] != "0" ||
		!m.Normal || m.CollapseKey != "summary" || d["rev"] == "" {
		t.Fatalf("summary %+v", m)
	}
	if top := r.top(t, m); len(top) != 1 || top[0].State != "working" || top[0].Title != "fix login" || top[0].Machine != "mac" ||
		top[0].Session != r.skey("claude:a") {
		t.Fatalf("top %+v", top)
	}

	// The same again: nothing new to say.
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	r.settle()
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("an unchanged summary was sent again: %v", k)
	}

	// Needs you: at once, waking the phone.
	sent := time.Now()
	openQuestion(r.d, t, "q1")
	waitFor(t, "needs-you summary", func() bool { return len(r.fs.kinds()) == 2 })
	if time.Since(sent) >= summaryCoalesce {
		t.Fatalf("needs you waited %v", time.Since(sent))
	}
	m = r.fs.last()
	if m.Normal || m.Data["needs_you"] != "1" || m.Data["working"] != "0" {
		t.Fatalf("needs-you summary %+v", m)
	}
	if top := r.top(t, m); top[0].State != "needs_you" || top[0].Text != "Pick a color" || top[0].Since == 0 {
		t.Fatalf("top %+v", top)
	}

	// Answered: it works again, which can wait.
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q1", Resolution: answer("Blue")}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "answered summary", func() bool { return len(r.fs.kinds()) == 3 })
	if m := r.fs.last(); !m.Normal || m.Data["needs_you"] != "0" || m.Data["working"] != "1" {
		t.Fatalf("answered summary %+v", m)
	}
}

func TestSummaryPushCoalesces(t *testing.T) {
	r := newSummaryRig(t)
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
		&pb.DaemonSession{SessionId: "claude:b", PaneId: "p2", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
	))
	waitFor(t, "summary", func() bool { return len(r.fs.kinds()) == 1 })
	r.settle()
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("changes within the wait were sent apart: %v", k)
	}
	if d := r.fs.last().Data; d["working"] != "2" {
		t.Fatalf("summary %v", d)
	}
}

func TestSummaryPushOnlyToPhonesThatAsk(t *testing.T) {
	r := newSummaryRig(t)
	// Another phone without the pref, and an iPhone.
	for i, reg := range []*pb.RegisterPush{
		{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok-plain"},
		{Platform: pb.PushPlatform_PUSH_PLATFORM_APNS, Token: "tok-ios", AppId: "app.example", Prefs: &pb.PushPrefs{Summary: true}},
	} {
		code, _ := r.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone"+string(rune('a'+i)), time.Minute)
		dev, _, err := r.store.RedeemPairCode(code, "android")
		if err != nil {
			t.Fatal(err)
		}
		if err := r.registerPush(dev, reg); err != nil {
			t.Fatal(err)
		}
	}
	// The app of the phone that asks is in front: it follows the fleet.
	app := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	var appDev *Device
	r.mu.Lock()
	for c := range r.clients {
		appDev = c.dev
	}
	r.mu.Unlock()
	if err := r.registerPush(appDev, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok-app", Prefs: &pb.PushPrefs{Summary: true}}); err != nil {
		t.Fatal(err)
	}
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "summary", func() bool { return len(r.fs.kinds()) == 1 })
	r.settle()
	r.fs.mu.Lock()
	to := append([]string(nil), r.fs.to...)
	r.fs.mu.Unlock()
	if len(to) != 1 || to[0] != "tok" {
		t.Fatalf("sent to %v", to)
	}

	// In the background it gets them too.
	app.conn.Notify(context.Background(), &pb.Envelope{Body: &pb.Envelope_ClientState{ClientState: &pb.ClientState{Foreground: false}}})
	waitFor(t, "background", func() bool { return !r.foreground(appDev.ID) })
	openQuestion(r.d, t, "q1")
	waitFor(t, "both phones", func() bool { return len(r.fs.kinds()) == 3 })
}

func TestSummaryPushBucket(t *testing.T) {
	oldBurst, oldRefill := summaryBurst, summaryRefill
	// The refill is measured on the hub's clock, which only the test moves.
	summaryBurst, summaryRefill = 1, 300*time.Millisecond
	t.Cleanup(func() { summaryBurst, summaryRefill = oldBurst, oldRefill })
	r := newSummaryRig(t)
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "first summary", func() bool { return len(r.fs.kinds()) == 1 })

	// The bucket is empty: the next change waits for it to refill.
	r.d.send(t, sessionsReport(
		&pb.DaemonSession{SessionId: "claude:a", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
		&pb.DaemonSession{SessionId: "claude:b", PaneId: "p2", HostStatus: pb.HostStatus_HOST_STATUS_WORKING},
	))
	r.settle()
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("sent with an empty bucket: %v", k)
	}
	// Someone new needing you does not wait.
	openQuestion(r.d, t, "q1")
	waitFor(t, "needs-you summary", func() bool { return len(r.fs.kinds()) == 2 })

	// A change that can wait goes once the bucket has refilled.
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q1", Resolution: answer("Blue")}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if k := r.fs.kinds(); len(k) != 2 {
		t.Fatalf("sent with an empty bucket: %v", k)
	}
	r.clock.add(summaryRefill)
	waitFor(t, "refilled", func() bool { return len(r.fs.kinds()) == 3 })
	if d := r.fs.last().Data; d["needs_you"] != "0" || d["working"] != "2" {
		t.Fatalf("summary %v", d)
	}
}

func TestTurnStartedAt(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true, TsMs: 1_000_000},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "on it", TsMs: 1_005_000},
	}, "", "1")
	waitFor(t, "running turn", func() bool {
		s := th.fleet.session(th.skey("claude:a"))
		return s != nil && s.TurnStartedAtMs == 1_000_000
	})
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, TsMs: 1_010_000},
	}, "1", "2")
	waitFor(t, "ended turn", func() bool { return th.fleet.session(th.skey("claude:a")).TurnStartedAtMs == 0 })
}
