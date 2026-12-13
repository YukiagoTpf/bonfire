package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// items reports a session.s items in the environment it runs in.
func (r *teamRig) items(t *testing.T, id, prev, cur string, items []*pb.Item) *pb.ItemsAck {
	t.Helper()
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: r.envOf(id), SessionId: id, History: "h1", PrevCursor: prev, Cursor: cur, Items: items,
	}}})
	return <-r.d.acks
}

// sessionPlaces is a test hub and where its sessions run: herdr for a
// plain hub, each session.s own environment for a team rig.
type sessionPlaces interface {
	places() *testHub
	envOf(id string) string
	keyOf(id string) string
}

func (th *testHub) places() *testHub       { return th }
func (th *testHub) envOf(string) string    { return "native" }
func (th *testHub) keyOf(id string) string { return th.skey(id) }

func (r *teamRig) places() *testHub       { return r.testHub }
func (r *teamRig) keyOf(id string) string { return r.skey(id) }

// Apply a full report synchronously, through the connected fake daemon.s
// report handler, each environment with its own sessions. The next
// assertion can also check an unchanged revision.
func troubleReport(p sessionPlaces, rows ...*pb.DaemonSession) {
	h := p.places()
	h.mu.Lock()
	d := h.daemons[h.dev.ID]
	h.mu.Unlock()
	byEnv := map[string][]*pb.DaemonSession{}
	for _, row := range rows {
		env := p.envOf(row.SessionId)
		byEnv[env] = append(byEnv[env], row)
	}
	for _, env := range []string{"native", "runtime"} {
		report := &pb.SessionsReport{EnvId: env, Sessions: byEnv[env]}
		if env == "native" {
			report.HerdrInstanceId = h.herdrInstance
			if report.HerdrInstanceId == "" {
				report.HerdrInstanceId = "initial-herdr"
			}
		}
		d.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: report}})
	}
}

func restartTroubleHub(t *testing.T, h *testHub) *testHub {
	t.Helper()
	loaded := reloadHub(t, h.store)
	loaded.now = h.clock.now
	next := &testHub{Hub: loaded, store: loaded.store, dev: h.dev, fleet: newMirror(), clock: h.clock, herdrInstance: h.herdrInstance}
	if err := loaded.subscribeFleet(next.fleet, 0); err != nil {
		t.Fatal(err)
	}
	next.connect(t)
	return next
}

func troubleRow(id string, st pb.HostStatus) *pb.DaemonSession {
	return &pb.DaemonSession{SessionId: id, Title: id, HostStatus: st, Cwd: "/home/me/proj"}
}

func troubleTask(t *testing.T, r *teamRig, id string, state pb.TaskState, line string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	task := r.findTaskLocked(r.skey(id))
	if task.GetState() != state {
		t.Fatalf("task of %s = %v, want %v", id, task, state)
	}
	page, err := r.ledgerPageLocked(&pb.LedgerPage{ProjectId: task.ProjectId})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, entry := range page.Entries {
		if entry.Text == line+task.Goal {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("ledger has %d occurrences of %q: %v", count, line+task.Goal, page.Entries)
	}
}

func resolveRequest(ref *pb.SessionRef, state pb.TaskState) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_ResolveTrouble{ResolveTrouble: &pb.ResolveTrouble{Session: ref, TaskState: state}}}
}

func TestTroubleLeaderLifecycle(t *testing.T) {
	for _, mode := range []string{"vanished", "reported", "continued", "renamed", "clean", "team done", "forget"} {
		t.Run(mode, func(t *testing.T) {
			r := keeperLeaderWorker(t)
			leader := troubleRow("claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
			keeper := troubleRow("claude:k", ledgerIdle)
			troubleReport(r, keeper, leader)
			switch mode {
			case "team done":
				if _, err := r.team(t, leader.SessionId, &pb.TeamRequest{Op: &pb.TeamRequest_Done{Done: &pb.TeamDone{}}}); err != nil {
					t.Fatal(err)
				}
			case "clean":
				r.items(t, leader.SessionId, "", "1", chat("test", "passed"))
				leader.HostStatus = ledgerIdle
				troubleReport(r, keeper, leader)
			}
			switch mode {
			case "reported":
				leader.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
				troubleReport(r, keeper, leader)
			case "forget":
				r.mu.Lock()
				d := r.daemons[r.dev.ID]
				r.mu.Unlock()
				r.sessionsReport(d, &pb.SessionsReport{EnvId: "native", Sessions: []*pb.DaemonSession{keeper}})
				r.sessionsReport(d, &pb.SessionsReport{EnvId: r.envOf(leader.SessionId), Forget: []string{leader.SessionId}})
				troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")
				return
			default:
				troubleReport(r, keeper)
			}
			s := r.sum(leader.SessionId)
			if mode == "clean" || mode == "team done" {
				if s.GetTrouble() != nil {
					t.Fatal(s)
				}
				troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_DONE, "已完成：")
				return
			}
			if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED ||
				s.State != pb.SessionState_SESSION_STATE_OFFLINE || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
				t.Fatalf("mid-turn exit: state %v attention %v trouble %v", s.GetState(), s.GetAttention(), s.GetTrouble())
			}
			troubleTask(t, r, leader.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")
			next := troubleRow(leader.SessionId, ledgerIdle)
			switch mode {
			case "continued":
				next.SessionId += "-next"
				leader.HostStatus, leader.ContinuedBy = pb.HostStatus_HOST_STATUS_NOT_RUNNING, next.SessionId
				troubleReport(r, keeper, leader)
				// The successor may arrive in a later report.
			case "renamed":
				next.SessionId += "-new"
				next.RenamedFrom = leader.SessionId
			}
			r.follows(leader.SessionId, next.SessionId)
			troubleReport(r, keeper, next)
			troubleReport(r, keeper, next)
			if r.sum(leader.SessionId).GetTrouble() != nil || r.sum(next.SessionId).GetTrouble() != nil {
				t.Fatal("resuming left trouble on the predecessor or successor")
			}
			troubleTask(t, r, next.SessionId, pb.TaskState_TASK_STATE_WORKING, "继续：")
		})
	}
}

func TestTroubleResolve(t *testing.T) {
	for _, state := range []pb.TaskState{pb.TaskState_TASK_STATE_DONE, pb.TaskState_TASK_STATE_FAILED, pb.TaskState_TASK_STATE_UNSPECIFIED} {
		t.Run(state.String(), func(t *testing.T) {
			r := keeperLeaderWorker(t)
			leader := troubleRow("claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
			troubleReport(r, leader)
			_, err := r.team(t, leader.SessionId, &pb.TeamRequest{Op: &pb.TeamRequest_Ledger{Ledger: &pb.AgentLedgerRequest{
				Operation: &pb.AgentLedgerRequest_Task{Task: &pb.EditTask{Change: &pb.EditTask_State{State: pb.TaskState_TASK_STATE_INTERRUPTED}}},
			}}})
			if code(err) != protocol.CodeInvalid {
				t.Fatalf("Leader set hub-only task state: %v", err)
			}
			troubleReport(r.testHub)
			ref := r.sum(leader.SessionId).Ref
			limited, w := r.clientWith(t, pb.DeviceRole_DEVICE_ROLE_LIMITED, nil)
			if protocol.HasCap(w.Capabilities, protocol.CapTrouble) {
				t.Fatal("limited client advertised owner actions")
			}
			if _, err := limited.call(t, resolveRequest(ref, state)); code(err) != protocol.CodeForbidden {
				t.Fatalf("limited client resolved trouble: %v", err)
			}
			owner, w := r.clientWith(t, ledgerOwner, nil)
			if !protocol.HasCap(w.Capabilities, protocol.CapTrouble) {
				t.Fatal("owner welcome lacks trouble")
			}
			if _, err := owner.call(t, resolveRequest(ref, pb.TaskState_TASK_STATE_WORKING)); code(err) != protocol.CodeInvalid || r.sum(ref.SessionId).GetTrouble() == nil {
				t.Fatalf("invalid resolution: %v", err)
			}
			for range 2 {
				if rep, err := owner.call(t, resolveRequest(ref, state)); err != nil || rep.GetOk() == nil {
					t.Fatal(rep, err)
				}
				troubleReport(r, troubleRow(leader.SessionId, pb.HostStatus_HOST_STATUS_NOT_RUNNING))
				if r.sum(leader.SessionId).GetTrouble() != nil {
					t.Fatal("acknowledged trouble returned")
				}
			}
			switch state {
			case pb.TaskState_TASK_STATE_DONE:
				troubleTask(t, r, ref.SessionId, state, "已完成：")
			case pb.TaskState_TASK_STATE_FAILED:
				troubleTask(t, r, ref.SessionId, state, "放弃：")
			default:
				troubleTask(t, r, ref.SessionId, pb.TaskState_TASK_STATE_INTERRUPTED, "中断：")
				troubleReport(r, leader)
				troubleTask(t, r, ref.SessionId, pb.TaskState_TASK_STATE_WORKING, "继续：")
			}
		})
	}
}

func TestTroublePushAndAttention(t *testing.T) {
	r := newPushRig(t, nil)
	row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
	row.StallStep, row.StalledSinceMs = 1, r.now().Add(-12*time.Minute).UnixMilli()
	row.Title = "Authorization: Bearer secret-token"
	troubleReport(r, row)
	key := r.skey(row.SessionId)
	if s := r.fleet.session(key); s.GetTrouble().GetSinceMs() != row.StalledSinceMs || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatal(s)
	}
	waitFor(t, "stall push", func() bool { return len(r.fs.kinds()) > 0 })
	m := r.fs.last()
	if m.Data["kind"] != "trouble" || m.Data["trouble_kind"] != "stalled" || m.CollapseKey != "t:"+key ||
		m.Data["since_ms"] != fmt.Sprint(row.StalledSinceMs) || !strings.Contains(m.Data["text"], "12 分钟没有进展") {
		t.Fatal(m)
	}
	apple := m.ForAPNs(r.now())
	var payload struct {
		Aps struct{ Alert struct{ Body string } }
	}
	if apple.Type != "alert" || json.Unmarshal(apple.Payload, &payload) != nil || payload.Aps.Alert.Body != m.Data["text"] || strings.Contains(string(apple.Payload), "secret-token") {
		t.Fatalf("APNs payload %s", apple.Payload)
	}
	row.StallStep = 2
	troubleReport(r, row)
	cleared := proto.CloneOf(row)
	cleared.StallStep, cleared.StalledSinceMs = 0, 0
	troubleReport(r, cleared)
	if s := r.fleet.session(key); s.GetTrouble() != nil || s.Attention != pb.Attention_ATTENTION_RUNNING {
		t.Fatal(s)
	}
	troubleReport(r, row)
	row.StalledSinceMs++
	troubleReport(r, row)
	waitFor(t, "next stall push", func() bool { return r.fs.last().Data["since_ms"] == fmt.Sprint(row.StalledSinceMs) })
	if len(r.fs.kinds()) != 2 {
		t.Fatalf("same stall pushed twice: %v", r.fs.kinds())
	}
}

func TestTroubleRestartBatch(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(fmt.Sprint(split), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPushRig(t, nil)
				rows := []*pb.DaemonSession{}
				for _, id := range []string{"claude:a", "b", "c", "d"} {
					rows = append(rows, troubleRow(id, pb.HostStatus_HOST_STATUS_WORKING))
				}
				r.seedTeamMember(r.skey(rows[3].SessionId), pb.SessionRole_SESSION_ROLE_WORKER, "")
				troubleReport(r, rows...)
				restartTestHerdr(r.testHub, pb.EnvStatus_ENV_STATUS_HOST_DOWN)
				if split {
					// The parent handles the batch's first interruption.
					troubleReport(r, rows[:3]...)
					r.clock.add(3 * time.Second)
				}
				troubleReport(r.testHub)
				var batch string
				for _, row := range rows {
					s := r.fleet.session(r.skey(row.SessionId))
					tr := s.GetTrouble()
					if tr.GetBatchId() == "" || tr.GetBatchSize() != 4 || (batch != "" && tr.BatchId != batch) {
						t.Fatalf("batch on %s = %v", row.SessionId, tr)
					}
					batch = tr.BatchId
				}
				deadline := time.Now().Add(13 * time.Second)
				for len(r.fs.kinds()) == 0 && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if !slices.Equal(r.fs.kinds(), []string{"trouble"}) {
					t.Fatal(r.fs.kinds())
				}
				if m := r.fs.last(); m.Data["text"] != "4 个会话中断" || m.Data["trouble_kind"] != "interrupted" || m.Data["batch_size"] != "4" ||
					m.Data["session"] == r.skey("d") || m.CollapseKey != "b:"+batch {
					t.Fatal(m)
				}
			})
		})
	}
}

func TestTroubleSingleInterruptionText(t *testing.T) {
	r := newPushRig(t, nil)
	p := &pusher{h: r.Hub}
	s := proto.CloneOf(r.fleet.session(r.skey("claude:a")))
	for _, size := range []uint32{0, 1} {
		s.Trouble = &pb.SessionTrouble{Kind: interruptedTrouble, BatchId: "batch", BatchSize: size, SinceMs: r.now().UnixMilli()}
		p.pushTroubleLocked(s)
		waitFor(t, "interruption push", func() bool { return len(r.fs.kinds()) == int(size)+1 })
		m := r.fs.last()
		if m.Data["text"] != "工作中中断了" || m.CollapseKey != "t:"+sessionKey(s.Ref) {
			t.Errorf("batch size %d: %v", size, m)
		}
	}
}

func TestTroublePushOnEscalation(t *testing.T) {
	r := newPushRig(t, nil)
	parent := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
	parent.PaneId = "p1"
	child := troubleRow("worker", pb.HostStatus_HOST_STATUS_WORKING)
	r.seedTeamMember(r.skey(child.SessionId), pb.SessionRole_SESSION_ROLE_WORKER, r.skey(parent.SessionId))
	child.StalledSinceMs, child.StallStep = r.now().Add(-12*time.Minute).UnixMilli(), 1
	troubleReport(r, parent, child)
	if !r.fleet.session(r.skey(child.SessionId)).GetTrouble().GetParentTold() {
		t.Fatal("the parent did not take the first step")
	}
	time.Sleep(50 * time.Millisecond)
	if got := r.fs.kinds(); len(got) != 0 {
		t.Fatal(got)
	}
	child.StallStep = 2
	troubleReport(r, parent, child)
	waitFor(t, "promoted stall push", func() bool { return len(r.fs.kinds()) != 0 })
	for _, step := range []uint32{1, 2} {
		child.StallStep = step
		troubleReport(r, parent, child)
	}
	time.Sleep(50 * time.Millisecond)
	if !slices.Equal(r.fs.kinds(), []string{"trouble"}) || r.fs.last().Data["session"] != r.skey(child.SessionId) {
		t.Fatal(r.fs.kinds(), r.fs.last())
	}
}

func TestTroubleWorkerRouting(t *testing.T) {
	r := keeperLeaderWorker(t)
	leader := troubleRow("claude:s1", pb.HostStatus_HOST_STATUS_WORKING)
	worker := troubleRow("claude:s2", pb.HostStatus_HOST_STATUS_WORKING)
	worker.StallStep, worker.StalledSinceMs = 1, r.now().Add(-12*time.Minute).UnixMilli()
	troubleReport(r, worker, leader)
	if s := r.sum(worker.SessionId); !s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_TEAM {
		t.Fatal(s)
	}
	checkWait := func(line string) {
		t.Helper()
		rep, err := r.team(t, leader.SessionId, &pb.TeamRequest{Op: &pb.TeamRequest_Wait{Wait: &pb.TeamWait{TimeoutS: 1}}})
		if err != nil || rep.GetMessage() != line {
			t.Fatalf("TeamWait = %q, %v; want %q", rep.GetMessage(), err, line)
		}
	}
	line := worker.Title + " 12 分钟没有进展"
	checkWait(line)
	leader.HostStatus = ledgerIdle
	for range 3 {
		troubleReport(r, worker, leader)
	}
	select {
	case sent := <-r.d.sends:
		if sent.Text != line || sent.Session.SessionId != leader.SessionId {
			t.Fatal(sent)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle parent did not receive stall")
	}
	worker.StallStep = 2
	troubleReport(r, worker, leader)
	if s := r.sum(worker.SessionId); s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
		t.Fatal(s)
	}
	troubleReport(r, leader)
	if s := r.sum(worker.SessionId); !s.GetTrouble().GetParentTold() || s.Attention != pb.Attention_ATTENTION_TEAM {
		t.Fatal(s)
	}
	checkWait(worker.Title + " 在工作中中断了")
	select {
	case msg := <-r.d.sends:
		if msg.Text == line {
			t.Fatalf("repeated the stall line: %v", msg)
		}
	case <-time.After(50 * time.Millisecond):
	}
}

func watchInterrupts(d *fakeDaemon, ackDelay time.Duration) <-chan *pb.Interrupt {
	interrupts := make(chan *pb.Interrupt, 8)
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if msg := req.GetInterrupt(); msg != nil {
			interrupts <- msg
			time.Sleep(ackDelay)
			return okReply(nil)
		}
		return nil, nil
	}
	d.mu.Unlock()
	return interrupts
}

func TestTroubleNudge(t *testing.T) {
	for _, mode := range []string{"manual", "keeper", "timeout", "card"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTeamRig(t)
				var ackDelay time.Duration
				if mode == "timeout" {
					// A slow acknowledgement shares the 15-second stop deadline.
					ackDelay = 8 * time.Second
				}
				interrupts := watchInterrupts(r.d, ackDelay)
				row := troubleRow("agent", pb.HostStatus_HOST_STATUS_WORKING)
				troubleReport(r, row)
				ref := r.sum(row.SessionId).Ref
				req := &pb.Envelope{Body: &pb.Envelope_NudgeSession{NudgeSession: &pb.NudgeSession{Session: ref}}}
				result := make(chan error, 1)
				if mode == "keeper" {
					r.seedTeamMember(r.skey(row.SessionId), pb.SessionRole_SESSION_ROLE_KEEPER, "")
					row.StallStep, row.StalledSinceMs = 1, r.now().Add(-12*time.Minute).UnixMilli()
					for range 3 {
						troubleReport(r, row)
					}
					if s := r.sum(row.SessionId); s.GetAttention() != pb.Attention_ATTENTION_RUNNING {
						t.Fatal(s)
					}
				} else {
					limited := r.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
					if _, err := limited.call(t, req); code(err) != protocol.CodeForbidden {
						t.Fatal(err)
					}
					owner := r.client(t, ledgerOwner)
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
						defer cancel()
						rep, err := owner.conn.Call(ctx, req)
						if err == nil && rep.GetOk() == nil {
							err = fmt.Errorf("expected Ok, got %v", rep)
						}
						result <- err
					}()
				}
				select {
				case got := <-interrupts:
					if !proto.Equal(got.Session, ref) {
						t.Fatal(got)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("no Interrupt")
				}
				select {
				case sent := <-r.d.sends:
					t.Fatalf("typed before idle: %v", sent)
				default:
				}
				if mode == "timeout" {
					if err := <-result; code(err) != protocol.CodeInternal {
						t.Fatal(err)
					}
				} else if mode == "card" {
					r.mu.Lock()
					d := r.daemons[r.dev.ID]
					r.mu.Unlock()
					r.interactionOpened(d, &pb.InteractionOpened{EnvId: "native", Interaction: &pb.Interaction{Id: "q", Session: ref}})
					row.HostStatus = ledgerIdle
					troubleReport(r, row)
					select {
					case m := <-r.d.sends:
						t.Fatal("typed into a pending card", m)
					case <-time.After(50 * time.Millisecond):
					}
					troubleReport(r.testHub)
					if err := <-result; err == nil {
						t.Fatal("typed into a pending card")
					}
				} else {
					row.HostStatus = ledgerIdle
					troubleReport(r, row)
					if mode == "manual" {
						if err := <-result; err != nil {
							t.Fatal(err)
						}
					}
					want := "继续"
					if mode == "keeper" {
						want = "继续（Bonfire：12 分钟没有进展，已自动打断）"
					}
					select {
					case m := <-r.d.sends:
						if m.Text != want || m.ClientMsgId == "" || !proto.Equal(m.Session, ref) {
							t.Fatal(m)
						}
					case <-time.After(2 * time.Second):
						t.Fatal("no continuation")
					}
					if mode == "keeper" {
						row.HostStatus = pb.HostStatus_HOST_STATUS_WORKING
						troubleReport(r, row)
						waitFor(t, "keeper nudge recorded", func() bool { return r.sum(row.SessionId).GetTrouble().GetNudgedAtMs() != 0 })
						row.StallStep = 2
						troubleReport(r, row)
						if r.sum(row.SessionId).Attention != pb.Attention_ATTENTION_WAITING_ON_YOU {
							t.Fatal("keeper's second step did not reach the owner")
						}
					}
				}
				select {
				case msg := <-r.d.sends:
					t.Fatal("unexpected send", msg)
				case msg := <-interrupts:
					t.Fatal("repeated interrupt", msg)
				case <-time.After(50 * time.Millisecond):
				}
			})
		})
	}
}

func TestTroubleHubLink(t *testing.T) {
	p := newLinkPair(t, ownScope)
	p.linked(t)
	row := troubleRow("claude:a", pb.HostStatus_HOST_STATUS_WORKING)
	p.daemon.send(t, sessionsReport(row))
	waitFor(t, "linked working session", func() bool { return p.agg.fleet.session(p.key).GetHostStatus() == row.HostStatus })
	p.daemon.send(t, sessionsReport())
	waitFor(t, "linked interruption", func() bool {
		source := p.remote.fleet.session(p.remote.skey(row.SessionId)).GetTrouble()
		copy := p.agg.fleet.session(p.key)
		return source != nil && proto.Equal(copy.GetTrouble(), source) && copy.Attention == pb.Attention_ATTENTION_WAITING_ON_YOU
	})
	if _, err := p.agg.client(t, ledgerOwner).call(t, resolveRequest(splitKey(p.key), 0)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resolution on both hubs", func() bool {
		return p.remote.fleet.session(p.remote.skey(row.SessionId)).GetTrouble() == nil && p.agg.fleet.session(p.key).GetTrouble() == nil
	})
}

func TestTroubleNudgeDelivery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		delivery pb.Delivery
		refusal  bool
		wantCode string
	}{
		{"unknown result", pb.Delivery_DELIVERY_UNKNOWN, false, ""},
		{"unknown refusal", pb.Delivery_DELIVERY_UNKNOWN, true, ""},
		{"unspecified result", pb.Delivery_DELIVERY_UNSPECIFIED, false, ""},
		{"none result", pb.Delivery_DELIVERY_NONE, false, protocol.CodeInternal},
		{"none refusal", pb.Delivery_DELIVERY_NONE, true, protocol.CodeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connect(t)
			row := troubleRow("agent", ledgerIdle)
			troubleReport(h, row)
			d.mu.Lock()
			d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				if req.GetInterrupt() != nil {
					return okReply(nil)
				}
				if msg := req.GetSendMessage(); msg != nil {
					d.sends <- msg
					if tc.refusal {
						return nil, &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, InFlight: tc.delivery == pb.Delivery_DELIVERY_UNKNOWN,
							Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: tc.delivery}}}}
					}
					return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: &pb.SendResult{Delivery: tc.delivery}}}, nil
				}
				return nil, nil
			}
			d.mu.Unlock()
			ref := splitKey(h.skey(row.SessionId))
			reply, err := h.client(t, ledgerOwner).call(t, &pb.Envelope{Body: &pb.Envelope_NudgeSession{NudgeSession: &pb.NudgeSession{Session: ref}}})
			if code(err) != tc.wantCode || (tc.wantCode == "" && reply.GetOk() == nil) {
				t.Fatalf("nudge reply: %v, %v", reply, err)
			}
			if len(d.sends) != 1 || (<-d.sends).Text != "继续" {
				t.Fatal("expected exactly one continuation")
			}
		})
	}
}

func TestTroubleLimitedHubLink(t *testing.T) {
	p := newLinkPair(t, func(h *testHub) LinkScope {
		scope := ownScope(h)
		scope.Limited = true
		return scope
	})
	p.linked(t)
	ref := splitKey(p.key)
	owner := p.agg.client(t, ledgerOwner)
	for _, req := range []*pb.Envelope{
		resolveRequest(ref, pb.TaskState_TASK_STATE_DONE),
		{Body: &pb.Envelope_NudgeSession{NudgeSession: &pb.NudgeSession{Session: ref}}},
	} {
		if _, err := owner.call(t, req); code(err) != protocol.CodeForbidden {
			t.Fatalf("limited link accepted %T: %v", req.Body, err)
		}
	}
}

func TestTroubleMidTurnEvidence(t *testing.T) {
	for _, evidence := range []string{"blocked", "open turn", "card before session", "started"} {
		t.Run(evidence, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connect(t)
			row := troubleRow("claude:a", ledgerIdle)
			row.DigestBrief = &pb.Brief{Kind: pb.BriefKind_BRIEF_KIND_TEST}
			if evidence == "blocked" {
				row.HostStatus = pb.HostStatus_HOST_STATUS_BLOCKED
			}
			if evidence == "card before session" {
				d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
					EnvId: "native", Interaction: &pb.Interaction{Id: "q", Session: &pb.SessionRef{SessionId: row.SessionId}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN},
				}}})
				waitFor(t, "pending question", func() bool { return h.fleet.ix("q") != nil })
			}
			troubleReport(h, row)
			key := h.skey(row.SessionId)
			switch evidence {
			case "open turn":
				reportItems(d, t, row.SessionId, "", "1", []*pb.Item{{TurnStart: true, Role: pb.Role_ROLE_USER, Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "go"}})
			case "started":
				h.mu.Lock()
				h.sessions[key].sum.TurnStartedAtMs = h.now().UnixMilli()
				h.mu.Unlock()
			}
			troubleReport(h)
			troubleReport(h)
			d.disconnect()
			h.clock.add(48 * time.Hour)
			h.sweepAttention()
			s := h.fleet.session(key)
			if s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED || s.GetAttention() != pb.Attention_ATTENTION_WAITING_ON_YOU || s.GetArchivedAtMs() != 0 {
				t.Fatalf("missed %s: %v", evidence, s)
			}
			owner := h.client(t, ledgerOwner)
			_, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_NudgeSession{NudgeSession: &pb.NudgeSession{Session: splitKey(key)}}})
			if code(err) != protocol.CodeInvalid {
				t.Fatalf("nudge on offline session: %v", err)
			}
		})
	}
}

func TestTroubleKeepsOnlyTheCurrentBatch(t *testing.T) {
	h := newTestHub(t)
	h.connect(t)
	a, b := troubleRow("a", pb.HostStatus_HOST_STATUS_WORKING), troubleRow("b", pb.HostStatus_HOST_STATUS_WORKING)
	troubleReport(h, a, b)
	restartTestHerdr(h, pb.EnvStatus_ENV_STATUS_HOST_DOWN)
	troubleReport(h, b)
	first := h.fleet.session(h.skey("a")).GetTrouble().GetBatchId()
	h.clock.add(11 * time.Second)
	restartTestHerdr(h, pb.EnvStatus_ENV_STATUS_HOST_STARTING)
	troubleReport(h)
	second := h.fleet.session(h.skey("b")).GetTrouble()
	if first == "" || second.GetBatchId() == first || second.GetBatchSize() != 1 {
		t.Fatalf("merged separate restarts: %q, %v", first, second)
	}
	troubleReport(h, b)
	troubleReport(h)
	if n := h.fleet.session(h.skey("b")).GetTrouble().GetBatchSize(); n != 1 {
		t.Fatalf("counted one session %d times in a batch", n)
	}
}

func TestTroubleRestartRecovery(t *testing.T) {
	h := newTestHub(t)
	h.connect(t)
	a := troubleRow("a", pb.HostStatus_HOST_STATUS_WORKING)
	b := troubleRow("b", pb.HostStatus_HOST_STATUS_WORKING)
	stalled := troubleRow("stuck", pb.HostStatus_HOST_STATUS_WORKING)
	stalled.StalledSinceMs, stalled.StallStep = h.now().Add(-time.Hour).UnixMilli(), 3
	troubleReport(h, a, b, stalled)
	if rep, err := h.client(t, ledgerOwner).call(t, resolveRequest(splitKey(h.skey("stuck")), 0)); err != nil || rep.GetOk() == nil {
		t.Fatal(rep, err)
	}
	restartTestHerdr(h, pb.EnvStatus_ENV_STATUS_HOST_DOWN)
	troubleReport(h, b, stalled)
	first := h.fleet.session(h.skey("a")).GetTrouble()
	if first == nil || h.fleet.session(h.skey("stuck")).GetTrouble() != nil {
		t.Fatal("missing interruption or repeated acknowledged stall")
	}
	restarted := restartTroubleHub(t, h)
	restarted.clock.add(5 * time.Second)
	troubleReport(restarted, stalled)
	after := restarted.fleet.session(restarted.skey("b")).GetTrouble()
	if after.GetBatchId() != first.BatchId || after.GetBatchSize() != 2 || restarted.fleet.session(h.skey("stuck")).GetTrouble() != nil {
		t.Fatalf("lost the open batch or acknowledgement after restart: %v", after)
	}
}
