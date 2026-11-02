package hub

import (
	"slices"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestNoTurnDoneWhileTheComputerIsUsed(t *testing.T) {
	r := newPushRig(t, nil)
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))

	// Typed on the computer 10 seconds ago: someone is there.
	r.d.setIdle(&pb.InputIdle{Known: true, IdleMs: 10_000})
	endTurn(t, r.d, "", "1", 1_000_000)
	time.Sleep(3 * turnDoneDelay)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed while the computer is used: %v", k)
	}

	// Nobody for ten minutes: pushed.
	r.clock.add(time.Minute)
	r.d.setIdle(&pb.InputIdle{Known: true, IdleMs: 10 * 60_000})
	endTurn(t, r.d, "1", "2", 2_000_000)
	waitFor(t, "turn push", func() bool { return len(r.fs.kinds()) == 1 })

	// A machine that cannot tell: pushed.
	r.clock.add(time.Minute)
	r.d.setIdle(&pb.InputIdle{})
	endTurn(t, r.d, "2", "3", 3_000_000)
	waitFor(t, "turn push", func() bool { return len(r.fs.kinds()) == 2 })

	// A device that asks for them anyway gets them.
	r.clock.add(time.Minute)
	r.d.setIdle(&pb.InputIdle{Known: true, IdleMs: 1_000})
	if err := r.registerPush(r.phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok", Prefs: &pb.PushPrefs{PushAtComputer: true}}); err != nil {
		t.Fatal(err)
	}
	endTurn(t, r.d, "3", "4", 4_000_000)
	waitFor(t, "turn push", func() bool { return len(r.fs.kinds()) == 3 })
}

func TestUsedDuringTurn(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	// A 10-minute turn that ended a minute ago.
	s := &pb.SessionSummary{LastTurnEndedAtMs: now.Add(-time.Minute).UnixMilli(), LastTurnDurationMs: (10 * time.Minute).Milliseconds()}
	for idle, want := range map[time.Duration]bool{
		5 * time.Second:  true,
		90 * time.Second: true,  // a little before the end
		3 * time.Minute:  false, // left before the end
	} {
		if got := usedDuringTurn(now, idle, s); got != want {
			t.Errorf("idle %v: %v, want %v", idle, got, want)
		}
	}
	// A 30-second turn: the Enter that started it is no one staying.
	short := &pb.SessionSummary{LastTurnEndedAtMs: now.Add(-time.Minute).UnixMilli(), LastTurnDurationMs: 30_000}
	if usedDuringTurn(now, 89*time.Second, short) {
		t.Error("input at the turn's start counted as someone there")
	}
	if !usedDuringTurn(now, 20*time.Second, short) {
		t.Error("input after the turn's end not counted")
	}
}

func TestNoCardPushWhileWatched(t *testing.T) {
	oldU, oldC := cardUnwatched, watchedCheck
	cardUnwatched, watchedCheck = time.Minute, 20*time.Millisecond
	t.Cleanup(func() { cardUnwatched, watchedCheck = oldU, oldC })
	r := newPushRig(t, nil)
	cards := func() []string {
		r.fs.mu.Lock()
		defer r.fs.mu.Unlock()
		var out []string
		for _, m := range r.fs.sent {
			if m.Data["kind"] == "needs_you" {
				out = append(out, m.Data["ix"])
			}
		}
		return out
	}
	// Another device has the session open in front.
	ipad := r.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	topic := "session/" + r.skey("claude:a")
	if _, err := ipad.call(t, subscribe(topic, 0, "")); err != nil {
		t.Fatal(err)
	}

	// Answered there: never pushed.
	openQuestion(r.d, t, "q1")
	waitFor(t, "card", func() bool { return r.fleet.ix("q1") != nil })
	time.Sleep(100 * time.Millisecond)
	if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q1", Resolution: answer("Blue")}); err != nil {
		t.Fatal(err)
	}
	// Left waiting while the page stays open: still not pushed.
	openQuestion(r.d, t, "q2")
	waitFor(t, "card", func() bool { return r.fleet.ix("q2") != nil })
	r.clock.add(5 * time.Minute)
	time.Sleep(100 * time.Millisecond)
	if c := cards(); len(c) != 0 {
		t.Fatalf("pushed cards someone was looking at: %v", c)
	}

	// The page is left: a minute later the card still waiting is pushed.
	if _, err := ipad.call(t, &pb.Envelope{Body: &pb.Envelope_Unsubscribe{Unsubscribe: &pb.Unsubscribe{Topic: topic}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if c := cards(); len(c) != 0 {
		t.Fatalf("pushed at once: %v", c)
	}
	r.clock.add(61 * time.Second)
	waitFor(t, "card push", func() bool { return slices.Equal(cards(), []string{"q2"}) })
}

func TestTurnStartedAtStaysPut(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	feedSession(t, d, []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true, TsMs: 1_000_000},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "on it", TsMs: 1_005_000},
	}, "", "1")
	waitFor(t, "turn start", func() bool { return th.fleet.session(th.skey("claude:a")).GetTurnStartedAtMs() == 1_000_000 })
	// More of the same turn: it stays.
	feedSession(t, d, []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "still", TsMs: 1_009_000}}, "1", "2")
	time.Sleep(50 * time.Millisecond)
	if got := th.fleet.session(th.skey("claude:a")).GetTurnStartedAtMs(); got != 1_000_000 {
		t.Fatalf("turn start moved to %d", got)
	}
	feedSession(t, d, []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "next", TurnStart: true, TsMs: 2_000_000}}, "2", "3")
	waitFor(t, "next turn", func() bool { return th.fleet.session(th.skey("claude:a")).GetTurnStartedAtMs() == 2_000_000 })
}
