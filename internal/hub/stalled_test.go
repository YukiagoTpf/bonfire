package hub

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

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

func TestTroubleClosesOpenTurn(t *testing.T) {
	for _, mode := range []string{"vanished", "reported", "cold transition"} {
		t.Run(mode, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connect(t)
			row := troubleRow("agent", pb.HostStatus_HOST_STATUS_WORKING)
			key := h.skey(row.SessionId)
			troubleReport(h, row)
			reportItems(d, t, row.SessionId, "", "1", []*pb.Item{{
				Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, TurnStart: true, Text: "go", TsMs: h.now().UnixMilli(),
			}})
			row.TurnDigest, row.TurnDigestSeq = "started", 1
			troubleReport(h, row)
			before, err := h.store.TurnFrom(key, 1)
			if err != nil || before.GetState() != pb.TurnState_TURN_STATE_RUNNING {
				t.Fatal(before, err)
			}
			sub := newMirror()
			if mode == "cold transition" {
				h = restartTroubleHub(t, h)
			} else if err := h.subscribeSession(sub, splitKey(key), before.SeqTo, "h1"); err != nil {
				t.Fatal(err)
			}
			h.clock.add(time.Second)
			if mode == "vanished" {
				troubleReport(h)
			} else {
				row.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
				troubleReport(h, row)
			}
			got, err := h.store.TurnFrom(key, 1)
			if err != nil || got.GetState() != pb.TurnState_TURN_STATE_INTERRUPTED || got.EndedAtMs != h.now().UnixMilli() ||
				got.Rev != before.Rev+1 || got.SeqTo != before.SeqTo || got.StateSeq != before.SeqTo+1 {
				t.Fatalf("open turn after stop: %v, %v (previous rev %d)", got, err, before.Rev)
			}
			if mode != "cold transition" && sub.count(func(e *pb.Envelope) bool {
				turns := e.GetTurnUpdate().GetTurns()
				return len(turns) == 1 && proto.Equal(turns[0], got)
			}) != 1 {
				t.Fatal("subscriber did not receive one matching TurnUpdate")
			}
			if s := h.fleet.session(key); s.GetLastTurnEndedAtMs() != got.EndedAtMs || s.GetTrouble().GetKind() != interruptedTrouble {
				t.Fatal(s)
			}
			again := newMirror()
			if err := h.subscribeSession(again, splitKey(key), before.SeqTo, "h1"); err != nil {
				t.Fatal(err)
			}
			if again.count(func(e *pb.Envelope) bool {
				turns := e.GetSessionSnapshot().GetTurns()
				return len(turns) == 1 && proto.Equal(turns[0], got)
			}) != 1 {
				t.Fatal("resubscribing at the old cursor lost the interruption")
			}
			if mode == "vanished" {
				reportItems(d, t, row.SessionId, "1", "2", []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "late output"}})
				h.clock.add(stallGrace)
				h.closeStalled()
				late, err := h.store.TurnFrom(key, 1)
				if err != nil || late.GetState() != pb.TurnState_TURN_STATE_INTERRUPTED || late.Answer != "late output" || late.StateSeq != late.SeqTo+1 {
					t.Fatal(late, err)
				}
			}
		})
	}
}

func TestTroubleAlreadyStoppedStaysCold(t *testing.T) {
	h := newTestHub(t)
	d := h.connect(t)
	row := troubleRow("agent", ledgerIdle)
	key := h.skey(row.SessionId)
	troubleReport(h, row)
	reportItems(d, t, row.SessionId, "", "1", chat("go", "done"))
	row.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
	troubleReport(h, row)
	h = restartTroubleHub(t, h)
	// Holding the store's only connection makes a read as observable as a write.
	conn, err := h.store.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		troubleReport(h, row)
		troubleReport(h)
		h.closeStalled()
		close(done)
	}()
	select {
	case <-done:
		conn.Close()
	case <-time.After(time.Second):
		conn.Close()
		<-done
		t.Fatal("repeated stop accessed the store")
	}
	if s := h.sessions[key]; s == nil || s.loaded || s.fold != nil {
		t.Fatal("repeated stop loaded the stream")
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

// TestStalledTurnWaitsOnCard: agy shows its question form and permission
// prompts while herdr reports it done. A turn whose card waits is not
// stalled; the grace starts once the card is gone. A card handed back to
// the computer keeps the turn open until the agent writes or works again.
func TestStalledTurnWaitsOnCard(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("agy:a")
	status := func(st pb.HostStatus) {
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "agy:a", Agent: "agy", PaneId: "p1", HostStatus: st}))
		waitFor(t, st.String(), func() bool { return th.fleet.session(key).GetHostStatus() == st })
	}
	cursor := ""
	report := func(items ...*pb.Item) {
		next := cursor + "x"
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: "agy:a", History: "h1", PrevCursor: cursor, Cursor: next, Items: items,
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
	open := func(id string) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native", Interaction: &pb.Interaction{Id: id, Session: &pb.SessionRef{SessionId: "agy:a"}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN},
		}}})
		waitFor(t, "card "+id, func() bool { return th.fleet.session(key).GetPendingInteractions() == 1 })
	}
	closeCard := func(id string, reason pb.InteractionCloseReason) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId: "native", InteractionId: id, Reason: reason,
		}}})
		waitFor(t, "card "+id+" closed", func() bool { return th.fleet.session(key).GetPendingInteractions() == 0 })
	}
	stalls := func(after time.Duration) pb.TurnState {
		th.clock.add(after)
		th.closeStalled()
		return latest().State
	}

	status(pb.HostStatus_HOST_STATUS_WORKING)
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "Ask me three things.", TurnStart: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "agy-1-0", ToolName: "ask_question"})
	status(pb.HostStatus_HOST_STATUS_DONE)
	open("ix_q1")
	if st := stalls(time.Minute); st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("a turn waiting on its card was taken as %v", st)
	}
	if s := th.fleet.session(key); s.State != pb.SessionState_SESSION_STATE_NEEDS_YOU {
		t.Fatalf("session state %v while the card waits", s.State)
	}

	// Answered on the computer, then the agent stays stopped: the grace
	// counts from the card's end.
	closeCard("ix_q1", pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
	if st := stalls(stallGrace / 2); st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("ended before the grace after the card: %v", st)
	}
	if st := stalls(stallGrace); st != pb.TurnState_TURN_STATE_INTERRUPTED {
		t.Fatalf("the stalled turn is %v", st)
	}

	// A new turn whose card goes back to the computer waits there.
	status(pb.HostStatus_HOST_STATUS_WORKING)
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "Run a command.", TurnStart: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "agy-2-0", ToolName: "run_command"})
	status(pb.HostStatus_HOST_STATUS_DONE)
	open("ix_p1")
	closeCard("ix_p1", pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK)
	if st := stalls(time.Minute); st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("a turn handed back to the computer was taken as %v", st)
	}
	// The agent writes on: back to the usual rule.
	report(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "agy-2-0", Text: "ok"})
	if st := stalls(stallGrace / 2); st != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("ended before the grace after new items: %v", st)
	}
	if st := stalls(stallGrace * 2); st != pb.TurnState_TURN_STATE_INTERRUPTED {
		t.Fatalf("the stalled turn is %v", st)
	}
}
