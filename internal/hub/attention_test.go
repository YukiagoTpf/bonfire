package hub

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// aTurn is a whole turn's items: the prompt and the answer that ends it.
func aTurn(prompt, answer string) []*pb.Item {
	return []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: prompt, TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: answer, TurnEnd: true},
	}
}

func reportItems(d *fakeDaemon, t *testing.T, sid, prev, cur string, items []*pb.Item) *pb.ItemsAck {
	t.Helper()
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: sid, History: "h1", PrevCursor: prev, Cursor: cur, Items: items,
	}}})
	return <-d.acks
}

func TestBriefsAndTurnDigests(t *testing.T) {
	th := newTestHub(t)
	if caps := welcomeCaps(t, th); !slices.Contains(caps, protocol.CapBriefs) {
		t.Fatalf("caps %v", caps)
	}
	d := th.connect(t)
	key := th.skey("claude:a")
	ds := &pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}
	d.send(t, sessionsReport(ds))
	if a := reportItems(d, t, "claude:a", "", "1", aTurn("修登录", "修好了")); a.NextSeq != 3 {
		t.Fatalf("ack %v", a)
	}
	if a := reportItems(d, t, "claude:a", "1", "2", aTurn("发版", "发了")); a.NextSeq != 5 {
		t.Fatalf("ack %v", a)
	}
	// A wrong seq names no turn; the brief still counts.
	ds.DigestBrief = &pb.Brief{Goal: "修登录", Now: "发版了", Kind: pb.BriefKind_BRIEF_KIND_DEBUG, Source: pb.BriefSource_BRIEF_SOURCE_AGENT, UpdatedAtMs: 7}
	ds.TurnDigest, ds.TurnDigestSeq = "你：发版 → 发了", 3
	d.send(t, sessionsReport(ds))
	waitFor(t, "the brief", func() bool { return th.fleet.session(key).GetBrief().GetGoal() == "修登录" })
	if b := th.fleet.session(key).Brief; b.Source != pb.BriefSource_BRIEF_SOURCE_DIGEST || b.Kind != pb.BriefKind_BRIEF_KIND_DEBUG {
		t.Fatalf("brief %v", b)
	}
	turn := func(seq uint64) *pb.Turn {
		t.Helper()
		got, err := th.store.TurnFrom(key, seq)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	waitFor(t, "the turn's digest", func() bool { return turn(3).Digest == "你：发版 → 发了" })
	if turn(1).Digest != "" {
		t.Fatal("the digest went on another turn")
	}
	// The open turn (folded still) has it too: more items keep it.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: "2", Cursor: "3",
		Items: []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: "x"}},
	}}})
	<-d.acks
	if turn(3).Digest == "" {
		t.Fatal("the next items dropped the digest")
	}

	// A new line for the same turn replaces it.
	ds.TurnDigest = "你：发版 → 发了 0.10.2"
	d.send(t, sessionsReport(ds))
	waitFor(t, "the new line", func() bool { return turn(3).Digest == "你：发版 → 发了 0.10.2" })

	// The agent's own brief is not replaced by a digest.
	th.mu.Lock()
	s := th.sessions[key]
	s.sum.Brief = &pb.Brief{Goal: "agent 写的", Source: pb.BriefSource_BRIEF_SOURCE_AGENT}
	th.publishLocked([]proto.Message{s.sum}, nil)
	th.mu.Unlock()
	ds.DigestBrief = &pb.Brief{Goal: "小模型写的"}
	ds.Title = "changed"
	d.send(t, sessionsReport(ds))
	waitFor(t, "report", func() bool { return th.fleet.session(key).Title == "changed" })
	if g := th.fleet.session(key).Brief.Goal; g != "agent 写的" {
		t.Fatalf("goal %q", g)
	}

	// A restarted hub has it all.
	h2, err := New(th.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if g := h2.sessions[key].sum.GetBrief().GetGoal(); g != "agent 写的" {
		t.Fatalf("after a restart: %q", g)
	}
}

func TestAttention(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	ref := splitKey(key)
	ds := &pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING, UpdatedAtMs: th.clock.now().UnixMilli()}
	d.send(t, sessionsReport(ds))
	want := func(what string, a pb.Attention) {
		t.Helper()
		waitFor(t, what, func() bool { return th.fleet.session(key).GetAttention() == a })
	}
	want("working", pb.Attention_ATTENTION_RUNNING)

	reportItems(d, t, "claude:a", "", "1", aTurn("hi", "hello"))
	ds.HostStatus = pb.HostStatus_HOST_STATUS_DONE
	d.send(t, sessionsReport(ds))
	want("a turn ended, not seen", pb.Attention_ATTENTION_NEW)

	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	mute := func(m bool) {
		t.Helper()
		if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_SetSessionMuted{SetSessionMuted: &pb.SetSessionMuted{Session: ref, Muted: m}}}); err != nil {
			t.Fatal(err)
		}
	}
	mute(true)
	want("muted", pb.Attention_ATTENTION_QUIET)
	// A card for the user shows even then.
	openQuestion(d, t, "q1")
	want("a card", pb.Attention_ATTENTION_WAITING_ON_YOU)
	mute(false)

	// A card its leader handles is not the user's.
	th.mu.Lock()
	th.ixs["q1"].ix.HandledBy = &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "claude:leader"}
	th.reattendLocked(key)
	th.mu.Unlock()
	want("a card for the leader", pb.Attention_ATTENTION_NEW)

	// A worker the team looks after; taken over, it is the user's again.
	th.mu.Lock()
	s := th.sessions[key]
	s.sum.Role = pb.SessionRole_SESSION_ROLE_WORKER
	th.publishLocked([]proto.Message{s.sum}, nil)
	th.mu.Unlock()
	want("a worker", pb.Attention_ATTENTION_TEAM)
	th.mu.Lock()
	th.ixs["q1"].ix.HandledBy = nil
	th.reattendLocked(key)
	th.mu.Unlock()
	want("a worker's card for the user", pb.Attention_ATTENTION_WAITING_ON_YOU)
	th.mu.Lock()
	delete(th.ixs, "q1")
	th.refreshLocked(key)
	s.sum.TakenOver = true
	th.publishLocked([]proto.Message{s.sum}, nil)
	th.mu.Unlock()
	want("taken over", pb.Attention_ATTENTION_NEW)

	if err := th.markSeen(ref); err != nil {
		t.Fatal(err)
	}
	want("seen", pb.Attention_ATTENTION_QUIET)

	archive := func(a bool) {
		t.Helper()
		if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_ArchiveSession{ArchiveSession: &pb.ArchiveSession{Session: ref, Archived: a}}}); err != nil {
			t.Fatal(err)
		}
	}
	archive(true)
	want("archived", pb.Attention_ATTENTION_ARCHIVED)
	if th.fleet.session(key).ArchivedAtMs == 0 {
		t.Fatal("no archive time")
	}
	// A new turn brings it back.
	th.clock.add(time.Second)
	reportItems(d, t, "claude:a", "1", "2", aTurn("again", "ok"))
	want("a new turn", pb.Attention_ATTENTION_NEW)

	// A failed turn waits on the user.
	th.clock.add(time.Second)
	reportItems(d, t, "claude:a", "2", "3", []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_NOTICE, NoticeKind: "api_error", Text: "overloaded", ApiError: &pb.ApiError{}, TurnEnd: true},
	})
	want("a failed turn", pb.Attention_ATTENTION_WAITING_ON_YOU)
	th.clock.add(time.Second)
	reportItems(d, t, "claude:a", "3", "4", aTurn("retry", "done"))
	want("it went through", pb.Attention_ATTENTION_NEW)

	// News nobody looked at for longer than the rule is archived too; a
	// new turn brings it back.
	th.clock.add(25 * time.Hour)
	th.sweepAttention()
	want("unseen for a day", pb.Attention_ATTENTION_ARCHIVED)
	th.clock.add(time.Second)
	reportItems(d, t, "claude:a", "4", "5", aTurn("back", "here"))
	want("back with a new turn", pb.Attention_ATTENTION_NEW)

	// Quiet for longer than the rule: archived by the sweep; brought back
	// by the user, it stays.
	th.clock.add(time.Second)
	if err := th.markSeen(ref); err != nil {
		t.Fatal(err)
	}
	want("seen", pb.Attention_ATTENTION_QUIET)
	th.clock.add(25 * time.Hour)
	th.sweepAttention()
	want("idle", pb.Attention_ATTENTION_ARCHIVED)
	archive(false)
	want("brought back", pb.Attention_ATTENTION_QUIET)
	th.sweepAttention()
	if a := th.fleet.session(key).Attention; a != pb.Attention_ATTENTION_QUIET {
		t.Fatalf("archived again: %v", a)
	}

	// An ended test session is archived at once.
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:t", Agent: "claude", PaneId: "p2", HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
		DigestBrief: &pb.Brief{Goal: "试一下", Kind: pb.BriefKind_BRIEF_KIND_TEST}}))
	tkey := th.skey("claude:t")
	waitFor(t, "test session", func() bool { return th.fleet.session(tkey).GetAttention() == pb.Attention_ATTENTION_QUIET })
	reportItems(d, t, "claude:t", "", "1", aTurn("x", "y"))
	d.send(t, sessionsReport(ds)) // claude:t is gone
	waitFor(t, "ended test archived", func() bool { return th.fleet.session(tkey).GetAttention() == pb.Attention_ATTENTION_ARCHIVED })
}

func TestAttentionRules(t *testing.T) {
	th := newTestHub(t)
	owner := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	get := func() *pb.AttentionRules {
		t.Helper()
		r, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_GetAttentionRules_{GetAttentionRules_: &pb.GetAttentionRules{}}})
		if err != nil {
			t.Fatal(err)
		}
		return r.GetAttentionRules()
	}
	if r := get(); r.ArchiveIdleHours != 24 || !r.ArchiveTests || r.EscalateAfterMinutes != 10 {
		t.Fatalf("defaults %v", r)
	}
	set := func(c *fakeClient, r *pb.AttentionRules) error {
		_, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_AttentionRules{AttentionRules: r}})
		return err
	}
	limited := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	if err := set(limited, &pb.AttentionRules{}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("limited: %v", err)
	}
	if err := set(owner, &pb.AttentionRules{ArchiveIdleHours: 1 << 20}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("out of range: %v", err)
	}
	// Zeros are kept: never archive, never escalate.
	if err := set(owner, &pb.AttentionRules{}); err != nil {
		t.Fatal(err)
	}
	if r := get(); r.ArchiveIdleHours != 0 || r.ArchiveTests || r.EscalateAfterMinutes != 0 {
		t.Fatalf("rules %v", r)
	}
	if err := set(owner, &pb.AttentionRules{ArchiveIdleHours: 2, EscalateAfterMinutes: 5}); err != nil {
		t.Fatal(err)
	}
	th.mu.Lock()
	after := th.escalateAfterLocked()
	th.mu.Unlock()
	if after != 5*time.Minute {
		t.Fatalf("the teams escalate after %v", after)
	}
	h2, err := New(th.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := h2.AttentionRules(); r.ArchiveIdleHours != 2 || r.ArchiveTests || r.EscalateAfterMinutes != 5 {
		t.Fatalf("after a restart %v", r)
	}
}

func TestPushesByAttention(t *testing.T) {
	team := &pb.SessionSummary{Attention: pb.Attention_ATTENTION_TEAM}
	muted := &pb.SessionSummary{Attention: pb.Attention_ATTENTION_QUIET, Muted: true}
	mutedWaiting := &pb.SessionSummary{Attention: pb.Attention_ATTENTION_WAITING_ON_YOU, Muted: true}
	plain := &pb.SessionSummary{Attention: pb.Attention_ATTENTION_NEW}
	if pushesTurnDone(team, false) || pushesTurnDone(muted, false) || !pushesTurnDone(mutedWaiting, false) || !pushesTurnDone(plain, false) {
		t.Fatal("turn done pushes")
	}
	// A card on a plugin's board pushes only when it waits on the user.
	waiting := &pb.SessionSummary{Attention: pb.Attention_ATTENTION_WAITING_ON_YOU}
	if pushesTurnDone(plain, true) || !pushesTurnDone(waiting, true) {
		t.Fatal("board turn done pushes")
	}
	card := &pb.Interaction{Id: "q"}
	leaders := &pb.Interaction{Id: "q", HandledBy: &pb.SessionRef{SessionId: "leader"}}
	if pushesCard(team, card) || pushesCard(plain, leaders) || !pushesCard(muted, card) || !pushesCard(plain, card) {
		t.Fatal("card pushes")
	}
}
