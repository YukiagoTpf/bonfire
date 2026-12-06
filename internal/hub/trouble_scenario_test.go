package hub

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Independent scenarios for docs/protocol.md §5.10, §5.7 and §13.2, and
// docs/ledger.md §3. The daemon's SessionsReport is the input; summary,
// attention, task ledger and push are the output.

func liveSummary(t *testing.T, h *testHub, id string) *pb.SessionSummary {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[h.skey(id)]
	if s == nil {
		t.Fatalf("no session %s", id)
	}
	return proto.Clone(s.sum).(*pb.SessionSummary)
}

func sessionRefOf(t *testing.T, h *testHub, id string) *pb.SessionRef {
	t.Helper()
	return liveSummary(t, h, id).Ref
}

func nudgeRequest(ref *pb.SessionRef) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_NudgeSession{NudgeSession: &pb.NudgeSession{Session: ref}}}
}

func callSlow(t *testing.T, c *fakeClient, body *pb.Envelope, d time.Duration) (*pb.Envelope, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return c.conn.Call(ctx, body)
}

func listenTroublePushes(t *testing.T, th *testHub) *fakeSender {
	t.Helper()
	fs := &fakeSender{gone: map[string]bool{}}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	code, err := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Fold", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := th.store.RedeemPairCode(code, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := th.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go th.runPusher(ctx)
	waitFor(t, "pusher", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return len(th.Hub.fleet) >= 2
	})
	return fs
}

func troubleMessages(fs *fakeSender) []PushMessage {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	var out []PushMessage
	for _, m := range fs.sent {
		if m.Data["kind"] == "trouble" {
			out = append(out, m)
		}
	}
	return out
}

func waitTroublePushes(t *testing.T, fs *fakeSender, n int, within time.Duration) []PushMessage {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		got := troubleMessages(fs)
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d trouble pushes, want %d: %+v", len(got), n, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func expectNoTroublePush(t *testing.T, fs *fakeSender, within time.Duration) {
	t.Helper()
	time.Sleep(within)
	if got := troubleMessages(fs); len(got) != 0 {
		t.Fatalf("trouble push %d times: %+v", len(got), got)
	}
}

func teamRow(t *testing.T, r *teamRig, id string, st pb.HostStatus) *pb.DaemonSession {
	t.Helper()
	s := r.sum(id)
	if s == nil {
		t.Fatalf("no session %s", id)
	}
	row := troubleRow(id, st)
	row.Title, row.PaneId, row.Cwd = s.Title, s.PaneId, s.Cwd
	if row.Title == "" {
		row.Title = id
	}
	return row
}

func stallOn(row *pb.DaemonSession, since int64, step uint32) *pb.DaemonSession {
	row.StalledSinceMs, row.StallStep = since, step
	return row
}

func takeSend(t *testing.T, d *fakeDaemon) *pb.SendMessage {
	t.Helper()
	select {
	case m := <-d.sends:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a send")
	}
	return nil
}

func expectNoSend(t *testing.T, d *fakeDaemon, within time.Duration) {
	t.Helper()
	select {
	case m := <-d.sends:
		t.Fatalf("unexpected send %+v", m)
	case <-time.After(within):
	}
}

func teamWaitLine(t *testing.T, r *teamRig, caller string) string {
	t.Helper()
	rep, err := r.team(t, caller, &pb.TeamRequest{Op: &pb.TeamRequest_Wait{Wait: &pb.TeamWait{TimeoutS: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	return rep.GetMessage()
}

// Own session: step 1 waits on the user and pushes once per since_ms.
// Reporting 0 clears it. The same since_ms does not push again.
func TestScenarioOwnSessionStall(t *testing.T) {
	r := newPushRig(t, nil)
	since := r.now().Add(-12 * time.Minute).UnixMilli()
	row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
	row.PaneId = "p1"
	stallOn(row, since, 1)
	troubleReport(r.testHub, row)

	s := liveSummary(t, r.testHub, row.SessionId)
	if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_STALLED ||
		s.GetTrouble().GetStep() != 1 || s.GetTrouble().GetSinceMs() != since || s.GetTrouble().GetParentTold() ||
		s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatalf("own session step 1: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	got := waitTroublePushes(t, r.fs, 1, 2*time.Second)
	key := r.skey(row.SessionId)
	if m := got[0]; m.Data["trouble_kind"] != "stalled" || m.Data["text"] != "12 分钟没有进展" ||
		m.Data["since_ms"] != fmt.Sprint(since) || m.CollapseKey != "t:"+key || m.Data["session"] != key {
		t.Fatalf("stall push %+v", m)
	}

	for _, step := range []uint32{2, 3, 2} {
		stallOn(row, since, step)
		troubleReport(r.testHub, row)
		s = liveSummary(t, r.testHub, row.SessionId)
		if s.GetTrouble().GetStep() != step || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("step %d: %+v attention %v", step, s.GetTrouble(), s.Attention)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(troubleMessages(r.fs)); n != 1 {
		t.Fatalf("same since_ms pushed %d times", n)
	}

	row.StallStep, row.StalledSinceMs = 0, 0
	troubleReport(r.testHub, row)
	s = liveSummary(t, r.testHub, row.SessionId)
	if s.GetTrouble() != nil || s.Attention != pb.Attention_ATTENTION_RUNNING {
		t.Fatalf("cleared stall: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	stallOn(row, since, 1)
	troubleReport(r.testHub, row)
	time.Sleep(50 * time.Millisecond)
	if n := len(troubleMessages(r.fs)); n != 1 {
		t.Fatalf("replaying the same since_ms pushed %d times", n)
	}

	next := since + int64(time.Minute/time.Millisecond)
	stallOn(row, next, 1)
	troubleReport(r.testHub, row)
	got = waitTroublePushes(t, r.fs, 2, 2*time.Second)
	if got[1].Data["since_ms"] != fmt.Sprint(next) || got[1].Data["text"] != "11 分钟没有进展" {
		t.Fatalf("second stall push %+v", got[1])
	}
}

// Worker: step 1 tells the parent and stays off the user's list. Step 2
// waits on the user and pushes once. A crash tells the parent and does not.
func TestScenarioWorkerStall(t *testing.T) {
	r := keeperLeaderWorker(t)
	fs := listenTroublePushes(t, r.testHub)
	r.mu.Lock()
	leaderBefore := r.findTaskLocked(r.skey("claude:s1")).GetState()
	r.mu.Unlock()
	since := r.now().Add(-12 * time.Minute).UnixMilli()
	keeper := teamRow(t, r, "claude:k", ledgerIdle)
	leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
	worker := stallOn(teamRow(t, r, "claude:s2", pb.HostStatus_HOST_STATUS_WORKING), since, 1)
	worker.Title = "tests"
	troubleReport(r.testHub, keeper, leader, worker)

	s := liveSummary(t, r.testHub, worker.SessionId)
	if !s.GetTrouble().GetParentTold() || s.GetTrouble().GetStep() != 1 || s.Attention != pb.Attention_ATTENTION_TEAM {
		t.Fatalf("worker step 1: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	if line := teamWaitLine(t, r, leader.SessionId); line != "tests 12 分钟没有进展" {
		t.Fatalf("TeamWait %q", line)
	}
	expectNoSend(t, r.d, 50*time.Millisecond)
	expectNoTroublePush(t, fs, 50*time.Millisecond)

	leader.HostStatus = ledgerIdle
	for range 3 {
		troubleReport(r.testHub, keeper, leader, worker)
	}
	sent := takeSend(t, r.d)
	if sent.Text != "tests 12 分钟没有进展" || sent.Session.GetSessionId() != leader.SessionId {
		t.Fatalf("idle parent got %+v", sent)
	}
	expectNoSend(t, r.d, 50*time.Millisecond)
	if liveSummary(t, r.testHub, worker.SessionId).Attention != pb.Attention_ATTENTION_TEAM {
		t.Fatal("telling the parent put the worker on the user's list")
	}

	stallOn(worker, since, 2)
	troubleReport(r.testHub, keeper, leader, worker)
	s = liveSummary(t, r.testHub, worker.SessionId)
	if s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatalf("worker step 2: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	got := waitTroublePushes(t, fs, 1, 2*time.Second)
	if got[0].Data["session"] != r.skey(worker.SessionId) || got[0].Data["trouble_kind"] != "stalled" ||
		got[0].Data["since_ms"] != fmt.Sprint(since) || got[0].CollapseKey != "t:"+r.skey(worker.SessionId) {
		t.Fatalf("step 2 push %+v", got[0])
	}
	troubleReport(r.testHub, keeper, leader, worker)
	time.Sleep(50 * time.Millisecond)
	if n := len(troubleMessages(fs)); n != 1 {
		t.Fatalf("worker stall pushed %d times", n)
	}

	troubleReport(r.testHub, keeper, leader)
	s = liveSummary(t, r.testHub, worker.SessionId)
	if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED || !s.GetTrouble().GetParentTold() ||
		s.Attention != pb.Attention_ATTENTION_TEAM || s.State != pb.SessionState_SESSION_STATE_OFFLINE {
		t.Fatalf("worker crash: %+v attention %v state %v", s.GetTrouble(), s.Attention, s.State)
	}
	if line := teamWaitLine(t, r, leader.SessionId); line != "tests 在工作中中断了" {
		t.Fatalf("TeamWait after crash %q", line)
	}
	r.mu.Lock()
	leaderAfter := r.findTaskLocked(r.skey(leader.SessionId)).GetState()
	r.mu.Unlock()
	if leaderAfter != leaderBefore {
		t.Fatalf("worker crash changed the leader task from %v to %v", leaderBefore, leaderAfter)
	}
}

// Leader whose keeper is running: step 1 stays with the parent. Step 2, or
// a missing parent, waits on the user.
func TestScenarioLeaderStall(t *testing.T) {
	r := keeperLeaderWorker(t)
	fs := listenTroublePushes(t, r.testHub)
	since := r.now().Add(-12 * time.Minute).UnixMilli()
	keeper := teamRow(t, r, "claude:k", pb.HostStatus_HOST_STATUS_WORKING)
	leader := stallOn(teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING), since, 1)
	leader.Title = "parser"
	worker := teamRow(t, r, "claude:s2", ledgerIdle)
	troubleReport(r.testHub, keeper, leader, worker)

	s := liveSummary(t, r.testHub, leader.SessionId)
	if !s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_RUNNING {
		t.Fatalf("leader step 1 with a running keeper: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	if line := teamWaitLine(t, r, keeper.SessionId); line != "parser 12 分钟没有进展" {
		t.Fatalf("TeamWait %q", line)
	}
	expectNoSend(t, r.d, 50*time.Millisecond)
	expectNoTroublePush(t, fs, 50*time.Millisecond)

	keeper.HostStatus = ledgerIdle
	troubleReport(r.testHub, keeper, leader, worker)
	sent := takeSend(t, r.d)
	if sent.Text != "parser 12 分钟没有进展" || sent.Session.GetSessionId() != keeper.SessionId {
		t.Fatalf("idle keeper got %+v", sent)
	}
	expectNoSend(t, r.d, 50*time.Millisecond)

	stallOn(leader, since, 2)
	troubleReport(r.testHub, keeper, leader, worker)
	s = liveSummary(t, r.testHub, leader.SessionId)
	if s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatalf("leader step 2: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	got := waitTroublePushes(t, fs, 1, 2*time.Second)
	if got[0].Data["session"] != r.skey(leader.SessionId) || got[0].CollapseKey != "t:"+r.skey(leader.SessionId) {
		t.Fatalf("leader step 2 push %+v", got[0])
	}

	// A parent that is not running leaves step 1 with the user.
	r2 := keeperLeaderWorker(t)
	fs2 := listenTroublePushes(t, r2.testHub)
	since = r2.now().Add(-12 * time.Minute).UnixMilli()
	leader = stallOn(teamRow(t, r2, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING), since, 1)
	worker = teamRow(t, r2, "claude:s2", ledgerIdle)
	troubleReport(r2.testHub, leader, worker)
	s = liveSummary(t, r2.testHub, leader.SessionId)
	if s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatalf("leader whose keeper is gone: %+v attention %v", s.GetTrouble(), s.Attention)
	}
	got = waitTroublePushes(t, fs2, 1, 2*time.Second)
	if got[0].Data["trouble_kind"] != "stalled" || got[0].Data["session"] != r2.skey(leader.SessionId) {
		t.Fatalf("push for a leader without a parent %+v", got[0])
	}
}

// Keeper: one automatic Interrupt and one「继续」per stall. Step 2 waits
// on the user. A pending card keeps the input box. A restart does not
// interrupt the same stall again.
func TestScenarioKeeperStall(t *testing.T) {
	t.Run("once per stall", func(t *testing.T) {
		r := newTeamRig(t)
		interrupts := watchInterrupts(r.d, 0)
		fs := listenTroublePushes(t, r.testHub)
		row := troubleRow("keeper", pb.HostStatus_HOST_STATUS_WORKING)
		row.TeamRole = pb.SessionRole_SESSION_ROLE_KEEPER
		row.PaneId = "p1"
		troubleReport(r.testHub, row)
		since := r.now().Add(-12 * time.Minute).UnixMilli()
		stallOn(row, since, 1)
		for range 3 {
			troubleReport(r.testHub, row)
		}
		var got *pb.Interrupt
		select {
		case got = <-interrupts:
		case <-time.After(2 * time.Second):
			t.Fatal("keeper stall did not interrupt")
		}
		ref := sessionRefOf(t, r.testHub, row.SessionId)
		if !proto.Equal(got.Session, ref) {
			t.Fatalf("interrupt session %+v", got)
		}
		select {
		case extra := <-interrupts:
			t.Fatalf("second interrupt for one stall: %+v", extra)
		case <-time.After(50 * time.Millisecond):
		}
		s := liveSummary(t, r.testHub, row.SessionId)
		if s.Attention == pb.Attention_ATTENTION_WAITING_ON_YOU || s.GetTrouble().GetParentTold() {
			t.Fatalf("keeper step 1 should stay at work: %+v attention %v", s.GetTrouble(), s.Attention)
		}
		expectNoSend(t, r.d, 50*time.Millisecond)
		expectNoTroublePush(t, fs, 50*time.Millisecond)

		row.HostStatus = ledgerIdle
		troubleReport(r.testHub, row)
		sent := takeSend(t, r.d)
		if sent.Text != "继续（Bonfire：12 分钟没有进展，已自动打断）" || sent.ClientMsgId == "" || !proto.Equal(sent.Session, ref) {
			t.Fatalf("continuation %+v", sent)
		}
		expectNoSend(t, r.d, 50*time.Millisecond)
		row.HostStatus = pb.HostStatus_HOST_STATUS_WORKING
		troubleReport(r.testHub, row)
		waitFor(t, "nudged_at", func() bool { return liveSummary(t, r.testHub, row.SessionId).GetTrouble().GetNudgedAtMs() != 0 })

		stallOn(row, since, 2)
		troubleReport(r.testHub, row)
		s = liveSummary(t, r.testHub, row.SessionId)
		if s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU || s.GetTrouble().GetNudgedAtMs() == 0 {
			t.Fatalf("keeper step 2: %+v attention %v", s.GetTrouble(), s.Attention)
		}
		pushed := waitTroublePushes(t, fs, 1, 2*time.Second)
		if pushed[0].Data["since_ms"] != fmt.Sprint(since) || pushed[0].Data["trouble_kind"] != "stalled" {
			t.Fatalf("keeper step 2 push %+v", pushed[0])
		}
		select {
		case extra := <-interrupts:
			t.Fatalf("step 2 interrupted again: %+v", extra)
		case <-time.After(50 * time.Millisecond):
		}

		// The next stall, a new since_ms, may interrupt once more.
		next := since + 60_000
		stallOn(row, next, 1)
		troubleReport(r.testHub, row)
		select {
		case got = <-interrupts:
			if !proto.Equal(got.Session, ref) {
				t.Fatal(got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a new stall did not interrupt")
		}
		row.HostStatus = ledgerIdle
		troubleReport(r.testHub, row)
		sent = takeSend(t, r.d)
		if sent.Text != "继续（Bonfire：11 分钟没有进展，已自动打断）" {
			t.Fatalf("second continuation %+v", sent)
		}
	})

	t.Run("card keeps the input box", func(t *testing.T) {
		r := newTeamRig(t)
		interrupts := watchInterrupts(r.d, 0)
		row := troubleRow("keeper", pb.HostStatus_HOST_STATUS_WORKING)
		row.TeamRole = pb.SessionRole_SESSION_ROLE_KEEPER
		row.PaneId = "p1"
		troubleReport(r.testHub, row)
		ref := sessionRefOf(t, r.testHub, row.SessionId)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native", Interaction: &pb.Interaction{Id: "q", Session: ref, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
				Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{Question: "Pick a color"}}}}},
		}}})
		waitFor(t, "pending card", func() bool { return liveSummary(t, r.testHub, row.SessionId).PendingInteractions == 1 })
		stallOn(row, r.now().Add(-12*time.Minute).UnixMilli(), 1)
		for range 3 {
			troubleReport(r.testHub, row)
		}
		select {
		case got := <-interrupts:
			t.Fatalf("interrupted while a card was open: %+v", got)
		case <-time.After(50 * time.Millisecond):
		}
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId: "native", InteractionId: "q", Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY,
		}}})
		waitFor(t, "card closed", func() bool { return liveSummary(t, r.testHub, row.SessionId).PendingInteractions == 0 })
		troubleReport(r.testHub, row)
		select {
		case <-interrupts:
		case <-time.After(2 * time.Second):
			t.Fatal("no interrupt after the card closed")
		}
		expectNoSend(t, r.d, 50*time.Millisecond)
		row.HostStatus = ledgerIdle
		troubleReport(r.testHub, row)
		if sent := takeSend(t, r.d); sent.Text != "继续（Bonfire：12 分钟没有进展，已自动打断）" {
			t.Fatalf("continuation after the card %+v", sent)
		}
	})

	t.Run("restart remembers the attempt", func(t *testing.T) {
		r := newTeamRig(t)
		interrupts := watchInterrupts(r.d, 0)
		row := troubleRow("keeper", pb.HostStatus_HOST_STATUS_WORKING)
		row.TeamRole = pb.SessionRole_SESSION_ROLE_KEEPER
		since := r.now().Add(-12 * time.Minute).UnixMilli()
		stallOn(row, since, 1)
		troubleReport(r.testHub, row)
		select {
		case <-interrupts:
		case <-time.After(2 * time.Second):
			t.Fatal("no interrupt")
		}
		row.HostStatus = ledgerIdle
		troubleReport(r.testHub, row)
		takeSend(t, r.d)

		loaded := reloadHub(t, r.store)
		loaded.now = r.clock.now
		restarted := &testHub{Hub: loaded, store: loaded.store, dev: r.dev, fleet: newMirror(), clock: r.clock}
		if err := loaded.subscribeFleet(restarted.fleet, 0); err != nil {
			t.Fatal(err)
		}
		d := restarted.connect(t)
		again := watchInterrupts(d, 0)
		row.HostStatus = pb.HostStatus_HOST_STATUS_WORKING
		troubleReport(restarted, row)
		troubleReport(restarted, row)
		select {
		case got := <-again:
			t.Fatalf("restart interrupted the same stall again: %+v", got)
		case <-time.After(200 * time.Millisecond):
		}
		s := liveSummary(t, restarted, row.SessionId)
		if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_STALLED || s.Attention == pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("after restart: %+v attention %v", s.GetTrouble(), s.Attention)
		}
	})
}

func TestScenarioLeaderExit(t *testing.T) {
	t.Run("crash", func(t *testing.T) {
		r := keeperLeaderWorker(t)
		keeper := teamRow(t, r, "claude:k", ledgerIdle)
		leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(r.testHub, keeper, leader)
		troubleReport(r.testHub, keeper)
		s := liveSummary(t, r.testHub, leader.SessionId)
		if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED ||
			s.State != pb.SessionState_SESSION_STATE_OFFLINE || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("mid-turn exit: state %v attention %v trouble %v", s.State, s.Attention, s.GetTrouble())
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")

		r.d.disconnect()
		r.clock.add(48 * time.Hour)
		r.sweepAttention()
		s = liveSummary(t, r.testHub, leader.SessionId)
		if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED ||
			s.State != pb.SessionState_SESSION_STATE_OFFLINE || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU ||
			s.ArchivedAtMs != 0 {
			t.Fatalf("offline after a crash: state %v attention %v archived %d trouble %v",
				s.State, s.Attention, s.ArchivedAtMs, s.GetTrouble())
		}
	})

	t.Run("clean", func(t *testing.T) {
		r := keeperLeaderWorker(t)
		keeper := teamRow(t, r, "claude:k", ledgerIdle)
		leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(r.testHub, keeper, leader)
		reportItems(r.d, t, leader.SessionId, "", "1", chat("test", "passed"))
		leader.HostStatus = ledgerIdle
		troubleReport(r.testHub, keeper, leader)
		troubleReport(r.testHub, keeper)
		s := liveSummary(t, r.testHub, leader.SessionId)
		if s.GetTrouble() != nil || s.Attention == pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("clean exit: attention %v trouble %v", s.Attention, s.GetTrouble())
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_DONE, "已完成：")
	})

	t.Run("team done", func(t *testing.T) {
		r := keeperLeaderWorker(t)
		keeper := teamRow(t, r, "claude:k", ledgerIdle)
		leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(r.testHub, keeper, leader)
		if _, err := r.team(t, leader.SessionId, &pb.TeamRequest{Op: &pb.TeamRequest_Done{Done: &pb.TeamDone{}}}); err != nil {
			t.Fatal(err)
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_DONE, "已完成：")
		troubleReport(r.testHub, keeper)
		s := liveSummary(t, r.testHub, leader.SessionId)
		if s.GetTrouble() != nil || s.Attention == pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("team done then gone: attention %v trouble %v", s.Attention, s.GetTrouble())
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_DONE, "已完成：")
	})
}

func TestScenarioResumeAfterInterrupt(t *testing.T) {
	t.Run("same session", func(t *testing.T) {
		r := keeperLeaderWorker(t)
		keeper := teamRow(t, r, "claude:k", ledgerIdle)
		leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(r.testHub, keeper, leader)
		troubleReport(r.testHub, keeper)
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")
		leader.HostStatus = pb.HostStatus_HOST_STATUS_WORKING
		troubleReport(r.testHub, keeper, leader)
		troubleReport(r.testHub, keeper, leader)
		if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() != nil {
			t.Fatal("resuming left trouble behind")
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_WORKING, "继续：")
	})

	t.Run("continued session", func(t *testing.T) {
		r := keeperLeaderWorker(t)
		keeper := teamRow(t, r, "claude:k", ledgerIdle)
		leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(r.testHub, keeper, leader)
		troubleReport(r.testHub, keeper)
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")
		next := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		next.SessionId = "claude:s1-next"
		leader.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
		leader.ContinuedBy = next.SessionId
		troubleReport(r.testHub, keeper, leader)
		troubleReport(r.testHub, keeper, next)
		if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() != nil || liveSummary(t, r.testHub, next.SessionId).GetTrouble() != nil {
			t.Fatal("the continued session left trouble on the predecessor or the successor")
		}
		troubleTask(t, r, next.SessionId, pb.TaskState_TASK_STATE_WORKING, "继续：")
	})
}

func TestScenarioMassRestart(t *testing.T) {
	t.Run("one push", func(t *testing.T) {
		r := newPushRig(t, nil)
		var rows []*pb.DaemonSession
		for _, id := range []string{"claude:a", "b", "c"} {
			row := troubleRow(id, pb.HostStatus_HOST_STATUS_WORKING)
			row.PaneId = "p-" + id
			rows = append(rows, row)
		}
		troubleReport(r.testHub, rows...)
		troubleReport(r.testHub)
		var batch string
		for _, row := range rows {
			tr := liveSummary(t, r.testHub, row.SessionId).GetTrouble()
			if tr.GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED || tr.GetBatchId() == "" || tr.GetBatchSize() != 3 {
				t.Fatalf("batch on %s = %+v", row.SessionId, tr)
			}
			if batch == "" {
				batch = tr.BatchId
			} else if tr.BatchId != batch {
				t.Fatalf("batch ids %s and %s", batch, tr.BatchId)
			}
			if liveSummary(t, r.testHub, row.SessionId).Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
				t.Fatalf("%s did not wait on the user", row.SessionId)
			}
		}
		got := waitTroublePushes(t, r.fs, 1, 13*time.Second)
		time.Sleep(200 * time.Millisecond)
		if later := troubleMessages(r.fs); len(later) != 1 {
			t.Fatalf("batch pushed %d times", len(later))
		}
		m := got[0]
		if m.Data["text"] != "3 个会话中断" || m.Data["trouble_kind"] != "interrupted" || m.Data["batch_size"] != "3" ||
			m.CollapseKey != "b:"+batch {
			t.Fatalf("batch push %+v", m)
		}
	})

	t.Run("window updates the size and counts a session once", func(t *testing.T) {
		h := newTestHub(t)
		h.connect(t)
		a := troubleRow("a", pb.HostStatus_HOST_STATUS_WORKING)
		b := troubleRow("b", pb.HostStatus_HOST_STATUS_WORKING)
		c := troubleRow("c", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(h, a, b, c)
		troubleReport(h, b, c)
		first := liveSummary(t, h, "a").GetTrouble()
		if first.GetBatchId() == "" || first.GetBatchSize() != 1 {
			t.Fatalf("first member %+v", first)
		}
		h.clock.add(3 * time.Second)
		troubleReport(h, c)
		for _, id := range []string{"a", "b"} {
			tr := liveSummary(t, h, id).GetTrouble()
			if tr.GetBatchId() != first.BatchId || tr.GetBatchSize() != 2 {
				t.Fatalf("after the second drop, %s = %+v", id, tr)
			}
		}
		troubleReport(h, a, c)
		if liveSummary(t, h, "a").GetTrouble() != nil {
			t.Fatal("resume left the interruption in place")
		}
		troubleReport(h, c)
		again := liveSummary(t, h, "a").GetTrouble()
		if again.GetBatchId() != first.BatchId || again.GetBatchSize() != 2 {
			t.Fatalf("the same session counted twice: %+v", again)
		}
		h.clock.add(11 * time.Second)
		troubleReport(h)
		third := liveSummary(t, h, "c").GetTrouble()
		if third.GetBatchId() == "" || third.GetBatchId() == first.BatchId || third.GetBatchSize() != 1 {
			t.Fatalf("a drop outside the 10s window joined the old batch: %+v", third)
		}
		if liveSummary(t, h, "a").GetTrouble().GetBatchSize() != 2 {
			t.Fatal("the closed batch changed size")
		}
	})

	t.Run("workers only", func(t *testing.T) {
		r := newPushRig(t, nil)
		parent := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
		parent.PaneId = "p1"
		parent.Title = "fix login"
		one := troubleRow("one", pb.HostStatus_HOST_STATUS_WORKING)
		one.Title = "one"
		one.TeamRole, one.TeamParentPane = pb.SessionRole_SESSION_ROLE_WORKER, parent.PaneId
		two := troubleRow("two", pb.HostStatus_HOST_STATUS_WORKING)
		two.Title = "two"
		two.TeamRole, two.TeamParentPane = pb.SessionRole_SESSION_ROLE_WORKER, parent.PaneId
		troubleReport(r.testHub, parent, one, two)
		troubleReport(r.testHub, parent)
		var batch string
		for _, id := range []string{"one", "two"} {
			s := liveSummary(t, r.testHub, id)
			tr := s.GetTrouble()
			if tr.GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED || !tr.GetParentTold() ||
				tr.GetBatchSize() != 2 || s.Attention != pb.Attention_ATTENTION_TEAM {
				t.Fatalf("worker %s: %+v attention %v", id, tr, s.Attention)
			}
			if batch == "" {
				batch = tr.BatchId
			} else if tr.BatchId != batch || batch == "" {
				t.Fatalf("worker batch %q vs %q", batch, tr.GetBatchId())
			}
		}
		if line := teamWaitLine(t, &teamRig{testHub: r.testHub, d: r.d}, parent.SessionId); !strings.Contains(line, "在工作中中断了") {
			t.Fatalf("parent TeamWait %q", line)
		}
		expectNoTroublePush(t, r.fs, 11*time.Second)
	})
}

func TestScenarioResolveAndNudge(t *testing.T) {
	t.Run("not owner and bad task state", func(t *testing.T) {
		r := keeperLeaderWorker(t)
		leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(r.testHub, leader)
		troubleReport(r.testHub)
		ref := sessionRefOf(t, r.testHub, leader.SessionId)
		limited := r.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
		if _, err := limited.call(t, resolveRequest(ref, pb.TaskState_TASK_STATE_DONE)); code(err) != protocol.CodeForbidden {
			t.Fatalf("limited resolve: %v", err)
		}
		if _, err := limited.call(t, nudgeRequest(ref)); code(err) != protocol.CodeForbidden {
			t.Fatalf("limited nudge: %v", err)
		}
		if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() == nil {
			t.Fatal("a refused resolve cleared the trouble")
		}
		owner := r.client(t, ledgerOwner)
		for _, state := range []pb.TaskState{
			pb.TaskState_TASK_STATE_WORKING,
			pb.TaskState_TASK_STATE_PLANNING,
			pb.TaskState_TASK_STATE_REVIEW,
			pb.TaskState_TASK_STATE_WAITING,
		} {
			if _, err := owner.call(t, resolveRequest(ref, state)); code(err) != protocol.CodeInvalid {
				t.Fatalf("task state %v: %v", state, err)
			}
			if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() == nil {
				t.Fatalf("invalid state %v cleared the trouble", state)
			}
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")

		if rep, err := owner.call(t, resolveRequest(ref, pb.TaskState_TASK_STATE_UNSPECIFIED)); err != nil || rep.GetOk() == nil {
			t.Fatal(rep, err)
		}
		if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() != nil {
			t.Fatal("acknowledging left the trouble")
		}
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")
		if rep, err := owner.call(t, resolveRequest(ref, 0)); err != nil || rep.GetOk() == nil {
			t.Fatalf("resolve with no trouble: %v %v", rep, err)
		}
		leader.HostStatus = pb.HostStatus_HOST_STATUS_WORKING
		troubleReport(r.testHub, leader)
		troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_WORKING, "继续：")
	})

	t.Run("done and failed settle the task", func(t *testing.T) {
		for _, tc := range []struct {
			state pb.TaskState
			line  string
		}{
			{pb.TaskState_TASK_STATE_DONE, "已完成："},
			{pb.TaskState_TASK_STATE_FAILED, "放弃："},
		} {
			t.Run(tc.line, func(t *testing.T) {
				r := keeperLeaderWorker(t)
				leader := teamRow(t, r, "claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
				troubleReport(r.testHub, leader)
				troubleReport(r.testHub)
				owner := r.client(t, ledgerOwner)
				ref := sessionRefOf(t, r.testHub, leader.SessionId)
				if rep, err := owner.call(t, resolveRequest(ref, tc.state)); err != nil || rep.GetOk() == nil {
					t.Fatal(rep, err)
				}
				if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() != nil {
					t.Fatal("settled trouble stayed")
				}
				troubleTask(t, r, leader.SessionId, tc.state, tc.line)
				troubleReport(r.testHub, leader)
				troubleTask(t, r, leader.SessionId, tc.state, tc.line)
				if liveSummary(t, r.testHub, leader.SessionId).GetTrouble() != nil {
					t.Fatal("coming back reopened a settled interruption")
				}
			})
		}
	})

	t.Run("acknowledged stall does not return", func(t *testing.T) {
		h := newTestHub(t)
		h.connect(t)
		row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
		since := h.now().Add(-time.Hour).UnixMilli()
		stallOn(row, since, 3)
		troubleReport(h, row)
		owner := h.client(t, ledgerOwner)
		ref := sessionRefOf(t, h, row.SessionId)
		if rep, err := owner.call(t, resolveRequest(ref, 0)); err != nil || rep.GetOk() == nil {
			t.Fatal(rep, err)
		}
		troubleReport(h, row)
		troubleReport(h, row)
		if liveSummary(t, h, row.SessionId).GetTrouble() != nil {
			t.Fatal("the same since_ms came back after it was acknowledged")
		}
		stallOn(row, since+1, 1)
		troubleReport(h, row)
		s := liveSummary(t, h, row.SessionId)
		if s.GetTrouble().GetSinceMs() != since+1 || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
			t.Fatalf("a new stall after an acknowledgement: %+v attention %v", s.GetTrouble(), s.Attention)
		}
	})

	t.Run("session not running", func(t *testing.T) {
		h := newTestHub(t)
		d := h.connect(t)
		interrupts := watchInterrupts(d, 0)
		row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
		troubleReport(h, row)
		troubleReport(h)
		owner := h.client(t, ledgerOwner)
		ref := sessionRefOf(t, h, row.SessionId)
		if _, err := owner.call(t, nudgeRequest(ref)); code(err) != protocol.CodeInvalid {
			t.Fatalf("nudge on a stopped session: %v", err)
		}
		missing := proto.Clone(ref).(*pb.SessionRef)
		missing.SessionId = "missing"
		if _, err := owner.call(t, nudgeRequest(missing)); code(err) != protocol.CodeInvalid {
			t.Fatalf("nudge on an unknown session: %v", err)
		}
		if rep, err := owner.call(t, resolveRequest(missing, 0)); err != nil || rep.GetOk() == nil {
			t.Fatalf("resolve with nothing to clear: %v %v", rep, err)
		}
		select {
		case got := <-interrupts:
			t.Fatalf("interrupt sent though the session is not running: %+v", got)
		default:
		}
	})

	t.Run("agent never stops", func(t *testing.T) {
		h := newTestHub(t)
		d := h.connect(t)
		var interrupts int
		d.mu.Lock()
		d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
			if req.GetInterrupt() != nil {
				interrupts++
				return okReply(nil)
			}
			return nil, nil
		}
		d.mu.Unlock()
		row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
		row.PaneId = "p1"
		troubleReport(h, row)
		owner := h.client(t, ledgerOwner)
		ref := sessionRefOf(t, h, row.SessionId)
		_, err := callSlow(t, owner, nudgeRequest(ref), 20*time.Second)
		if code(err) != protocol.CodeInternal {
			t.Fatalf("nudge while the agent keeps working: %v", err)
		}
		if interrupts != 1 {
			t.Fatalf("interrupts = %d, want 1", interrupts)
		}
		expectNoSend(t, d, 50*time.Millisecond)
	})

	t.Run("card keeps the input box", func(t *testing.T) {
		h := newTestHub(t)
		d := h.connect(t)
		interrupts := watchInterrupts(d, 0)
		row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
		row.PaneId = "p1"
		troubleReport(h, row)
		owner := h.client(t, ledgerOwner)
		ref := sessionRefOf(t, h, row.SessionId)
		result := make(chan error, 1)
		go func() {
			_, err := callSlow(t, owner, nudgeRequest(ref), 20*time.Second)
			result <- err
		}()
		select {
		case <-interrupts:
		case <-time.After(2 * time.Second):
			t.Fatal("no interrupt")
		}
		openQuestion(d, t, "q")
		waitFor(t, "card", func() bool { return liveSummary(t, h, row.SessionId).PendingInteractions == 1 })
		row.HostStatus = ledgerIdle
		troubleReport(h, row)
		expectNoSend(t, d, 200*time.Millisecond)
		d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId: "native", InteractionId: "q", Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY,
		}}})
		sent := takeSend(t, d)
		if sent.Text != "继续" || sent.ClientMsgId == "" || sent.Session.GetSessionId() != row.SessionId {
			t.Fatalf("continuation %+v", sent)
		}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	})
}
