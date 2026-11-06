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
