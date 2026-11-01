package hub

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// lives lists the live tails a subscriber got, in order.
func lives(m *mirror) []*pb.LiveTail {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*pb.LiveTail
	for _, ev := range m.events {
		if l := ev.GetLiveTail(); l != nil {
			out = append(out, l)
		}
	}
	return out
}

func lastLive(m *mirror) *pb.LiveTail {
	l := lives(m)
	if len(l) == 0 {
		return nil
	}
	return l[len(l)-1]
}

func nextWatch(t *testing.T, d *fakeDaemon) *pb.WatchLive {
	t.Helper()
	select {
	case w := <-d.watches:
		return w
	case <-time.After(5 * time.Second):
		t.Fatal("no WatchLive")
		return nil
	}
}

func TestLiveTail(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })
	tail := func(d *fakeDaemon, text string) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
			Session: &pb.SessionRef{EnvId: "native", SessionId: "claude:a"}, Text: text,
		}}})
	}
	cursor := ""
	report := func(items ...*pb.Item) {
		prev := cursor
		cursor += "x"
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: prev, Cursor: cursor, Items: items,
		}}})
		if a := <-d.acks; a.Resync {
			t.Fatalf("ack %v", a)
		}
	}

	// Nobody follows the session: nothing is asked for or kept.
	tail(d, "early")
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING, Title: "t"}))
	waitFor(t, "the tail handled", func() bool { return th.fleet.session(key).GetTitle() == "t" })
	p := newMirror()
	if err := th.subscribeSession(p, splitKey(key), 0, ""); err != nil {
		t.Fatal(err)
	}
	if w := nextWatch(t, d); !w.On || sessionKey(&pb.SessionRef{MachineId: th.dev.ID, EnvId: w.Session.EnvId, SessionId: w.Session.SessionId}) != key {
		t.Fatalf("watch %v", w)
	}
	if l := lives(p); len(l) != 0 {
		t.Fatalf("tail from before the subscription: %v", l)
	}

	// The tail belongs to the running turn.
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "write it", TurnStart: true})
	tail(d, "Writing the fir")
	waitFor(t, "tail", func() bool { return lastLive(p).GetText() == "Writing the fir" })
	turns, _ := th.store.Turns(key, 0, 1)
	if l := lastLive(p); l.TurnId != turns[0].TurnId || l.Session.MachineId != th.dev.ID {
		t.Fatalf("tail %v, turn %s", l, turns[0].TurnId)
	}

	// Another page gets it after its snapshot.
	p2 := newMirror()
	if err := th.subscribeSession(p2, splitKey(key), 0, ""); err != nil {
		t.Fatal(err)
	}
	p2.mu.Lock()
	first := p2.events[0]
	p2.mu.Unlock()
	if first.GetSessionSnapshot() == nil || lastLive(p2).GetText() != "Writing the fir" {
		t.Fatalf("second page: %v, then %v", first, lives(p2))
	}

	// The answer reaches the transcript: the tail goes, after the answer.
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "Writing the first part."})
	waitFor(t, "cleared", func() bool { return lastLive(p).GetText() == "" })
	p.mu.Lock()
	n := len(p.events)
	answerFirst := n >= 2 && p.events[n-1].GetLiveTail() != nil && (p.events[n-2].GetTurnUpdate() != nil || p.events[n-2].GetSessionItems() != nil)
	p.mu.Unlock()
	if !answerFirst {
		t.Fatal("the tail must clear after the answer arrives")
	}

	// Waiting, the agent suggests a next message: it goes out alone, and
	// goes when the box is used.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
		Session: &pb.SessionRef{EnvId: "native", SessionId: "claude:a"}, Suggestion: " run the tests ",
	}}})
	waitFor(t, "suggestion", func() bool { return lastLive(p).GetSuggestion() == "run the tests" })
	if l := lastLive(p); l.GetText() != "" {
		t.Fatalf("suggestion with text %q", l.GetText())
	}
	tail(d, "")
	waitFor(t, "suggestion gone", func() bool { return lastLive(p).GetSuggestion() == "" })

	// Pages leave: once the last one has, the machine stops reading and
	// the tail is forgotten.
	tail(d, "more")
	waitFor(t, "more", func() bool { return lastLive(p).GetText() == "more" })
	th.drop(p)
	th.drop(p2)
	if w := nextWatch(t, d); w.On {
		t.Fatalf("watch %v after the last page left", w)
	}
	p3 := newMirror()
	if err := th.subscribeSession(p3, splitKey(key), 0, ""); err != nil {
		t.Fatal(err)
	}
	if l := lives(p3); len(l) != 0 {
		t.Fatalf("a forgotten tail was sent: %v", l)
	}
	if w := nextWatch(t, d); !w.On {
		t.Fatalf("watch %v", w)
	}
	th.renewLiveWatches("")
	if w := nextWatch(t, d); !w.On {
		t.Fatalf("renewal %v", w)
	}

	// The machine goes: the tail with it. Back, it is asked again.
	tail(d, "half")
	waitFor(t, "half", func() bool { return lastLive(p3).GetText() == "half" })
	d.disconnect()
	waitFor(t, "cleared on disconnect", func() bool { return lastLive(p3).GetText() == "" })
	d2 := th.connect(t)
	if w := nextWatch(t, d2); !w.On {
		t.Fatalf("watch on reconnect %v", w)
	}
}
