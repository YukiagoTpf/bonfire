package hub

import (
	"strconv"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// prompt and answer make a turn from the transcript line at off.
func turnAt(off int64, prompt, answer string) []*pb.Item {
	src := func(n int) string { return "o" + strconv.FormatInt(off+int64(n), 10) + "#0" }
	return []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: prompt, TurnStart: true, Source: src(0)},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: answer, Source: src(1)},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, Source: src(2)},
	}
}

func TestBranchAbandonsTurns(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	var first []*pb.Item
	first = append(first, turnAt(100, "one", "first answer")...)
	first = append(first, turnAt(200, "two", "")...) // interrupted before any answer
	feedSession(t, d, first, "", "1")

	// Sent again: Claude's next line goes on from before "two".
	second := []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "branch", Text: "200 300", Source: "o300#branch"}}
	second = append(second, turnAt(300, "two, again", "second answer")...)
	feedSession(t, d, second, "1", "2")

	turns, err := th.store.Turns(th.skey("claude:a"), 0, 10)
	if err != nil || len(turns) != 3 {
		t.Fatalf("turns %v %v", turns, err)
	}
	for i, want := range []bool{false, true, false} {
		if turns[i].Abandoned != want {
			t.Fatalf("turn %d (%q) abandoned %v", i, turns[i].Prompt, turns[i].Abandoned)
		}
	}
	th.mu.Lock()
	last := th.sessions[th.skey("claude:a")].sum.LastText
	th.mu.Unlock()
	if last != "second answer" {
		t.Fatalf("last text %q", last)
	}

	// Gone back further, to before "one": everything after it is left.
	third := []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "branch", Text: "100 400", Source: "o400#branch"}}
	third = append(third, turnAt(400, "zero", "")...)
	feedSession(t, d, third, "2", "3")
	turns, _ = th.store.Turns(th.skey("claude:a"), 0, 10)
	for i, want := range []bool{true, true, true, false} {
		if turns[i].Abandoned != want {
			t.Fatalf("after going back further, turn %d (%q) abandoned %v", i, turns[i].Prompt, turns[i].Abandoned)
		}
	}
}

func TestRewindFromThePhone(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	var items []*pb.Item
	for i, p := range []string{"one", "two", "three"} {
		items = append(items, turnAt(int64(100*(i+1)), p, "answer "+p)...)
	}
	feedSession(t, d, items, "", "1")
	turns, _ := th.store.Turns(th.skey("claude:a"), 0, 10)

	// Back to before "two": it and "three" go at once, before the agent
	// writes anything.
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	ref := &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "claude:a"}
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Prompt: "two", TurnId: turns[1].TurnId}}}); err != nil {
		t.Fatal(err)
	}
	turns, _ = th.store.Turns(th.skey("claude:a"), 0, 10)
	for i, want := range []bool{false, true, true} {
		if turns[i].Abandoned != want {
			t.Fatalf("turn %d (%q) abandoned %v", i, turns[i].Prompt, turns[i].Abandoned)
		}
	}
}
