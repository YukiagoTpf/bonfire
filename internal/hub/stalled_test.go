package hub

import (
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// TestStalledTurnInterrupted: Claude stopped with Esc before it answered
// writes nothing that ends the turn; once herdr says it stopped, the hub
// ends it, and opens it again should Claude write on after all (F27).
func TestStalledTurnInterrupted(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	b, err := claude.OpenTranscript("../agent/claude/testdata/interrupted-early.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	status := func(st pb.HostStatus) {
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: st}))
		waitFor(t, st.String(), func() bool { return th.fleet.session(key).GetHostStatus() == st })
	}
	cursor := ""
	report := func(items ...*pb.Item) {
		next := cursor + "x"
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: cursor, Cursor: next, Items: items,
		}}})
		if a := <-d.acks; a.Resync {
			t.Fatalf("ack %v", a)
		}
		cursor = next
	}
	latest := func() *pb.Turn {
		turns, err := th.store.Turns(key, 0, 1)
		if err != nil || len(turns) != 1 {
			t.Fatalf("turns %v, %v", turns, err)
		}
		return turns[0]
	}
	status(pb.HostStatus_HOST_STATUS_WORKING)
	report(b.Items...)
	if st := latest().State; st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("the prompt's turn is %v", st)
	}

	// Still working: nothing to guess.
	th.clock.add(time.Minute)
	th.closeStalled()
	if st := latest().State; st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("a working agent's turn ended: %v", st)
	}

	status(pb.HostStatus_HOST_STATUS_DONE)
	th.clock.add(stallGrace / 2)
	th.closeStalled()
	if st := latest().State; st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("ended before the grace: %v", st)
	}
	th.clock.add(stallGrace)
	th.closeStalled()
	if st := latest().State; st != pb.TurnState_TURN_STATE_INTERRUPTED {
		t.Fatalf("the stalled turn is %v", st)
	}
	waitFor(t, "the session shows no activity", func() bool {
		s := th.fleet.session(key)
		return s.TurnStartedAtMs == 0 && s.LastTurnEndedAtMs == th.clock.now().UnixMilli()
	})

	// Claude writes on in the same turn: it is running again, then ends.
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "Winter comes."})
	if t1 := latest(); t1.State != pb.TurnState_TURN_STATE_RUNNING || t1.EndedAtMs != 0 || t1.Answer != "Winter comes." {
		t.Fatalf("written on after the guess: %v", t1)
	}
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
	if st := latest().State; st != pb.TurnState_TURN_STATE_DONE {
		t.Fatalf("the turn did not end: %v", st)
	}
	// An ended turn is left alone.
	th.clock.add(time.Minute)
	th.closeStalled()
	if st := latest().State; st != pb.TurnState_TURN_STATE_DONE {
		t.Fatalf("an ended turn changed: %v", st)
	}
}

// A stall marks the turn interrupted without a new item, so SeqTo stays
// at the client's since. Re-subscribe must still send that turn.
func TestStalledTurnResubscribeGetsInterrupted(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	b, err := claude.OpenTranscript("../agent/claude/testdata/interrupted-early.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "working", func() bool { return th.fleet.session(key).GetHostStatus() == pb.HostStatus_HOST_STATUS_WORKING })
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", Cursor: "1", Items: b.Items,
	}}})
	if a := <-d.acks; a.Resync {
		t.Fatalf("ack %v", a)
	}
	turns, err := th.store.Turns(key, 0, 1)
	if err != nil || len(turns) != 1 || turns[0].State != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("running turn %v, %v", turns, err)
	}
	since := turns[0].SeqTo
	topic := "session/" + key

	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, subscribe(topic, 0, "")); err != nil {
		t.Fatal(err)
	}
	_ = c.take(t, 1)

	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	waitFor(t, "done", func() bool { return th.fleet.session(key).GetHostStatus() == pb.HostStatus_HOST_STATUS_DONE })
	th.clock.add(stallGrace + time.Second)
	th.closeStalled()
	got, err := th.store.Turns(key, 0, 1)
	if err != nil || len(got) != 1 || got[0].State != pb.TurnState_TURN_STATE_INTERRUPTED {
		t.Fatalf("stalled %v, %v", got, err)
	}
	if got[0].StateSeq <= since {
		t.Fatalf("state_seq %d, want > since %d", got[0].StateSeq, since)
	}

	c2 := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c2.call(t, subscribe(topic, since, "h1")); err != nil {
		t.Fatal(err)
	}
	snap := c2.take(t, 1)[0].GetSessionSnapshot()
	if snap == nil {
		t.Fatal("no snapshot")
	}
	found := false
	for _, tn := range snap.Turns {
		if tn.TurnId == got[0].TurnId && tn.State == pb.TurnState_TURN_STATE_INTERRUPTED {
			found = true
		}
	}
	if !found {
		t.Fatalf("re-subscribe since=%d dropped the interrupted turn (seq_to=%d): %+v", since, got[0].SeqTo, snap.Turns)
	}
}
