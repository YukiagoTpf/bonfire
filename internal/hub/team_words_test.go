package hub

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// feed reports items of a session, following on from the last feed.
func (r *teamRig) feed(t *testing.T, id string, rewritten bool, items ...*pb.Item) {
	t.Helper()
	r.rmu.Lock()
	if r.cursors == nil {
		r.cursors = map[string]int{}
	}
	prev := r.cursors[id]
	r.cursors[id] = prev + 1
	r.rmu.Unlock()
	pc := ""
	if prev > 0 {
		pc = strconv.Itoa(prev)
	}
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: r.envOf(id), SessionId: id, History: "h1", PrevCursor: pc, Cursor: strconv.Itoa(prev + 1), Items: items, Rewritten: rewritten,
	}}})
	if a := <-r.d.acks; a.Resync {
		t.Fatalf("ack %v", a)
	}
}

func (r *teamRig) turns(t *testing.T, id string) []*pb.Turn {
	t.Helper()
	turns, err := r.store.Turns(r.skey(id), 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	return turns
}

func said(text string) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text, TurnStart: true}
}

func answered(text string) []*pb.Item {
	return []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: text},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true},
	}
}

func TestTeamWordsMarkTurns(t *testing.T) {
	r := keeperLeaderWorker(t)
	// The leader's first turn is the task the keeper gave it.
	r.feed(t, "claude:s1", false, append([]*pb.Item{said("write the parser")}, answered("on it")...)...)
	// The worker asks; the hub types it to the leader.
	if _, err := r.team(t, "claude:s2", &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "which grammar?"}}}); err != nil {
		t.Fatal(err)
	}
	asked := <-r.d.sends
	if asked.Session.SessionId != "claude:s1" {
		t.Fatalf("asked %v", asked)
	}
	r.feed(t, "claude:s1", false, said(asked.Text))
	// The keeper sends something while the leader works: an interjection,
	// and one more still queued.
	for _, text := range []string{"also the docs", "and the changelog"} {
		if _, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: "claude:s1", Text: text}}}); err != nil {
			t.Fatal(err)
		}
		<-r.d.sends
	}
	r.feed(t, "claude:s1", false,
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "mine, by hand", Queued: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "also the docs", Queued: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: "the user's own"},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: "and the changelog"},
	)
	waitFor(t, "team queued", func() bool { return slices.Equal(r.sum("claude:s1").TeamQueued, []uint32{1}) })
	r.feed(t, "claude:s1", false, answered("LL(1)")...)
	// The user's own turn.
	r.feed(t, "claude:s1", false, append([]*pb.Item{said("write the parser")}, answered("again")...)...)

	check := func(what string) {
		t.Helper()
		turns := r.turns(t, "claude:s1")
		if len(turns) != 3 {
			t.Fatalf("%s: %d turns", what, len(turns))
		}
		if !turns[0].FromTeam || !turns[1].FromTeam || turns[2].FromTeam {
			t.Fatalf("%s: from_team %v %v %v", what, turns[0].FromTeam, turns[1].FromTeam, turns[2].FromTeam)
		}
		if !slices.Equal(turns[1].TeamInterjections, []uint32{1}) {
			t.Fatalf("%s: team interjections %v of %q", what, turns[1].TeamInterjections, turns[1].Interjections)
		}
	}
	// Stored with the turns.
	check("stored")

	// A rewritten transcript folds anew and keeps the marks.
	r.rmu.Lock()
	r.cursors["claude:s1"] = 0
	r.rmu.Unlock()
	var all []*pb.Item
	all = append(all, said("write the parser"))
	all = append(all, answered("on it")...)
	all = append(all, said(asked.Text),
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "mine, by hand", Queued: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "also the docs", Queued: true})
	all = append(all, answered("LL(1)")...)
	all = append(all, said("write the parser"))
	all = append(all, answered("again")...)
	r.feed(t, "claude:s1", true, all...)
	check("rewritten")
}

func TestTeamWordsExpire(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.feed(t, "claude:s1", false, append([]*pb.Item{said("write the parser")}, answered("ok")...)...)
	if _, err := r.team(t, "claude:k", &pb.TeamRequest{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: "claude:s1", Text: "status?"}}}); err != nil {
		t.Fatal(err)
	}
	<-r.d.sends
	r.clock.add(teamSaidTTL)
	r.feed(t, "claude:s1", false, said("status?"))
	if turns := r.turns(t, "claude:s1"); turns[1].FromTeam {
		t.Fatal("an old line still marks a turn")
	}
}

func TestSaidMatch(t *testing.T) {
	long := strings.Repeat("长", maxQueuedText+10)
	for _, c := range []struct {
		got, said string
		want      bool
	}{
		{" hi \n", "hi", true},
		{"hi\n\n/home/me/a.png", "hi", true},
		{"guide\n\n---\n\nwrite tests", "write tests", true},
		{clipRunes(long, maxQueuedText), long, true},
		{"something else", "hi", false},
		{"", "hi", false},
	} {
		if got := saidMatch(c.got, c.said); got != c.want {
			t.Errorf("saidMatch(%q, %q) = %v", c.got, c.said, got)
		}
	}
}

// A turn the team put in neither pushes nor shows as new; a leader's turn
// that called done does both.
func TestTeamTurnsAreQuiet(t *testing.T) {
	r := newPushRig(t, &pb.PushPrefs{TurnDone: pb.TurnDonePush_TURN_DONE_PUSH_ALWAYS})
	key := r.skey("claude:a")
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	team := func(text string) {
		r.Hub.mu.Lock()
		r.noteSaidLocked(key, text)
		r.Hub.mu.Unlock()
	}
	team("go")
	endTurn(t, r.d, "", "1", 1_000_000)
	waitFor(t, "turn ended", func() bool { return r.fleet.session(key).GetLastTurnEndedAtMs() != 0 })
	time.Sleep(3 * turnDoneDelay)
	if k := r.fs.kinds(); len(k) != 0 {
		t.Fatalf("pushed a team turn: %v", k)
	}
	if s := r.fleet.session(key); s.Attention == pb.Attention_ATTENTION_NEW || s.SeenAtMs < s.LastTurnEndedAtMs {
		t.Fatalf("a team turn is new: %v", s.Attention)
	}

	// The user's turn pushes.
	r.clock.add(time.Second)
	endTurn(t, r.d, "1", "2", 2_000_000)
	waitFor(t, "user turn push", func() bool { return len(r.fs.kinds()) == 1 })
	if s := r.fleet.session(key); s.Attention != pb.Attention_ATTENTION_NEW {
		t.Fatalf("user turn attention %v", s.Attention)
	}
	// A team turn after it leaves the user's news unseen, and does not push.
	r.clock.add(time.Second)
	team("go")
	endTurn(t, r.d, "2", "3", 3_000_000)
	time.Sleep(3 * turnDoneDelay)
	if k := r.fs.kinds(); len(k) != 1 {
		t.Fatalf("pushed a team turn: %v", k)
	}
	if s := r.fleet.session(key); s.Attention != pb.Attention_ATTENTION_NEW {
		t.Fatalf("the user's news went: %v", s.Attention)
	}

	// A leader that called done: its turn is the outcome.
	r.Hub.mu.Lock()
	s := r.sessions[key]
	s.sum.Role, s.sum.DoneAtMs, s.sum.SeenAtMs = pb.SessionRole_SESSION_ROLE_LEADER, r.now().UnixMilli(), r.now().UnixMilli()
	r.noteSaidLocked(key, "go")
	r.Hub.mu.Unlock()
	r.clock.add(time.Second)
	endTurn(t, r.d, "3", "4", 4_000_000)
	waitFor(t, "done turn push", func() bool { return len(r.fs.kinds()) == 2 })
	if turns, _ := r.store.Turns(key, 0, 1); !turns[0].FromTeam {
		t.Fatal("the done turn is the team's all the same")
	}
}
