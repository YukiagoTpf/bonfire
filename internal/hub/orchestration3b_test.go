package hub

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func orch3bDelivery(t *testing.T, r *teamRig) string {
	t.Helper()
	var state string
	if err := r.store.db.QueryRow("SELECT delivery FROM worker_delivery WHERE worker=?", r.skey(orchWorker)).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestOrch3bWakeDelivery(t *testing.T) {
	for _, tc := range []string{"draft", "unknown", "in-flight", "none"} {
		t.Run(tc, func(t *testing.T) {
			r := keeperLeaderWorker(t)
			// Exercise a terminal's idle gate, including its second check of the draft.
			ref := r.sum(orchLeader).Ref
			r.Hub.mu.Lock()
			r.Hub.envs[ref.MachineId+"/"+ref.EnvId].HostKind = "herdr"
			r.Hub.mu.Unlock()
			attempts := make(chan *pb.SendMessage, 8)
			var first sync.Once
			r.d.mu.Lock()
			prev := r.d.onRequest
			r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				if m := req.GetSendMessage(); m != nil {
					attempts <- m
					var fail bool
					first.Do(func() { fail = true })
					if fail {
						if tc == "none" {
							return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: &pb.SendResult{Delivery: pb.Delivery_DELIVERY_NONE}}}, nil
						}
						delivery := pb.Delivery_DELIVERY_NONE
						if tc == "unknown" {
							delivery = pb.Delivery_DELIVERY_UNKNOWN
						}
						return nil, &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, InFlight: tc == "in-flight", Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: delivery, Refusal: pb.Refusal_REFUSAL_INPUT_DRAFT}}}}
					}
				}
				return prev(req)
			}
			r.d.mu.Unlock()
			orchAnswer(r, t, orchWorker, "ready")
			orchStatus(r, t, orchWorker, pb.HostStatus_HOST_STATUS_IDLE)
			orchDispatch(r.Hub)
			waitFor(t, "wake receipt", func() bool {
				var n int
				return r.store.db.QueryRow("SELECT count(*) FROM commands WHERE kind='wake-send' AND status='done'").Scan(&n) == nil && n > 0
			})
			if len(attempts) != 1 {
				t.Fatalf("immediate attempts %d", len(attempts))
			}
			sent := <-attempts
			retry := tc == "draft" || tc == "none"
			if retry {
				if state := orch3bDelivery(t, r); state != "pending" {
					t.Fatalf("untyped result is %s", state)
				}
				orchStatus(r, t, orchLeader, pb.HostStatus_HOST_STATUS_WORKING)
				r.clock.add(10 * time.Second)
				orchDispatch(r.Hub)
				if len(attempts) != 0 {
					t.Fatal("typed over a busy terminal")
				}
				orchStatus(r, t, orchLeader, pb.HostStatus_HOST_STATUS_IDLE)
				orchDispatch(r.Hub)
				got := orchSent(t, r.d)
				if got.ClientMsgId == "" || got.ClientMsgId == sent.ClientMsgId || got.Text != sent.Text {
					t.Fatalf("retry did not form a fresh batch: %v", got)
				}
				sent = <-attempts
			} else if state := orch3bDelivery(t, r); state != "sent" {
				t.Fatalf("uncertain result is %s", state)
			}
			// Older terminals echo only text. A rejected batch must not shadow the retry.
			r.feed(t, orchLeader, false, said(sent.Text))
			if state := orch3bDelivery(t, r); state != "read" || len(r.turns(t, orchLeader)[0].WorkerNotices) != 1 {
				t.Fatalf("missing wake after echo: %s", state)
			}
			r.clock.add(5 * time.Minute)
			orchDispatch(r.Hub)
			waitFor(t, "automatic finish", func() bool { return r.sum(orchWorker).FinishedAtMs != 0 })
			if len(attempts) != 0 || len(r.d.sends) != 0 || len(r.ends) != 1 {
				t.Fatal("unexpected redelivery or close count")
			}
		})
	}
}

func TestOrch3bWakeBackoff(t *testing.T) {
	r := keeperLeaderWorker(t)
	const peer, otherWorker = "claude:s3", "claude:s4"
	if _, err := r.team(t, "claude:k", spawn(pb.SessionRole_SESSION_ROLE_LEADER, "peer", "")); err != nil {
		t.Fatal(err)
	}
	orchStatus(r, t, peer, pb.HostStatus_HOST_STATUS_IDLE)
	if _, err := r.team(t, peer, spawn(pb.SessionRole_SESSION_ROLE_WORKER, "check", "")); err != nil {
		t.Fatal(err)
	}

	// Hold a draft through the cap, accept one wake, then refuse again.
	delays := []int{1, 2, 4, 8, 16, 32, 60, 60}
	var calls atomic.Int32
	r.d.mu.Lock()
	prev := r.d.onRequest
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetSendMessage(); m != nil {
			if m.Session.SessionId == peer || int(calls.Add(1)) != len(delays)+1 {
				return nil, &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused,
					Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: pb.Delivery_DELIVERY_NONE, Refusal: pb.Refusal_REFUSAL_INPUT_DRAFT}}}}
			}
		}
		return prev(req)
	}
	r.d.mu.Unlock()

	checkRetry := func(parent string, seconds int) {
		t.Helper()
		orchDispatch(r.Hub)
		var due int64
		waitFor(t, "wake retry", func() bool {
			return r.store.db.QueryRow("SELECT available_at FROM outbox WHERE id=?", timerID("wake", "wake/"+r.skey(parent))).Scan(&due) == nil &&
				due > r.clock.now().UnixMilli()
		})
		if got := time.UnixMilli(due).Sub(r.clock.now().Truncate(time.Millisecond)); got != time.Duration(seconds)*time.Second {
			t.Fatalf("%s: retry in %s, want %ds", parent, got, seconds)
		}
	}

	orchAnswer(r, t, orchWorker, "ready")
	for i, seconds := range delays {
		checkRetry(orchLeader, seconds)
		if i == 6 {
			// An unrelated Leader starts at one second even while this one backs off.
			orchAnswer(r, t, otherWorker, "independent")
			checkRetry(peer, 1)
		}
		r.clock.add(time.Duration(seconds)*time.Second - time.Millisecond)
		orchDispatch(r.Hub)
		var n int
		if err := r.store.db.QueryRow("SELECT count(*) FROM commands WHERE kind='wake-send' AND session_key=?", r.skey(orchLeader)).Scan(&n); err != nil || n != i+1 {
			t.Fatalf("early retry: %d batches after %d refusals, err %v", n, i+1, err)
		}
		r.clock.add(time.Millisecond)
	}
	orchDispatch(r.Hub)
	if m := orchSent(t, r.d); m.Session.SessionId != orchLeader {
		t.Fatalf("delivered to %v", m.Session)
	}
	waitFor(t, "successful wake", func() bool { return orch3bDelivery(t, r) == "sent" })
	orchAnswer(r, t, orchWorker, "next")
	checkRetry(orchLeader, 1)
}

func orch3bInterrupt(r *teamRig) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.sum(orchLeader).Ref}}}
}

func TestOrch3bInterrupt(t *testing.T) {
	for _, mode := range []string{"waiting", "idle-worker", "race", "failed-child", "refused", "offline"} {
		t.Run(mode, func(t *testing.T) {
			r := keeperLeaderWorker(t)
			owner := r.client(t, ledgerOwner)
			if mode == "offline" {
				r.d.disconnect()
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if _, err := owner.conn.Call(ctx, orch3bInterrupt(r)); code(err) != protocol.CodeEnvOffline {
					t.Errorf("offline interrupt: %v", err)
				}
			} else {
				if mode == "waiting" {
					if !r.sum(orchLeader).WaitingForWorkers {
						t.Fatal("expected a waiting Leader")
					}
				} else {
					orchStatus(r, t, orchLeader, pb.HostStatus_HOST_STATUS_WORKING)
				}
				if mode == "idle-worker" || mode == "race" || mode == "failed-child" {
					if _, err := r.team(t, orchLeader, spawn(pb.SessionRole_SESSION_ROLE_WORKER, "second", "")); err != nil {
						t.Fatal(err)
					}
					orchStatus(r, t, "claude:s3", pb.HostStatus_HOST_STATUS_WORKING)
					if mode == "idle-worker" {
						orchStatus(r, t, orchWorker, pb.HostStatus_HOST_STATUS_IDLE)
					}
				}
				if mode == "refused" {
					orchAnswer(r, t, orchWorker, "retain me")
				}
				interrupts := make(chan string, 8)
				r.d.mu.Lock()
				r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
					if msg := req.GetInterrupt(); msg != nil {
						id := msg.Session.SessionId
						interrupts <- id
						switch {
						case mode == "waiting" && id == orchLeader, (mode == "idle-worker" || mode == "race") && id == orchWorker:
							return nil, protocol.Errorf(protocol.CodeInvalid, "当前没有正在进行的对话")
						case mode == "refused" && id == orchLeader, mode == "failed-child" && id == orchWorker:
							return nil, protocol.Errorf(protocol.CodeInvalid, "unsupported target")
						}
						return okReply(nil)
					}
					return nil, nil
				}
				r.d.mu.Unlock()
				_, err := owner.call(t, orch3bInterrupt(r))
				if mode == "refused" || mode == "failed-child" {
					if code(err) != protocol.CodeInvalid {
						t.Errorf("expected refusal, got %v", err)
					}
				} else if err != nil {
					t.Error(err)
				}
				var got []string
				for len(interrupts) > 0 {
					got = append(got, <-interrupts)
				}
				want := []string{orchLeader, orchWorker}
				switch mode {
				case "refused":
					want = want[:1]
					if state := orch3bDelivery(t, r); state != "pending" {
						t.Errorf("refusal discarded a result: %s", state)
					}
				case "idle-worker":
					want[1] = "claude:s3"
				case "race", "failed-child":
					want = append(want, "claude:s3")
				}
				if !slices.Equal(got, want) {
					t.Errorf("interrupts %v want %v", got, want)
				}
				if mode == "waiting" {
					orchAnswer(r, t, orchWorker, "late")
					if state := orch3bDelivery(t, r); state != "void" {
						t.Errorf("late result: %s", state)
					}
					r.Hub.mu.Lock()
					r.noteSaidLocked(r.skey(orchLeader), "next assignment")
					r.Hub.mu.Unlock()
					r.feed(t, orchLeader, false, said("next assignment"))
					if !r.turns(t, orchLeader)[0].FromTeam {
						t.Fatal("expected a Keeper prompt")
					}
					orchAnswer(r, t, orchWorker, "fresh")
					if state := orch3bDelivery(t, r); state != "pending" {
						t.Errorf("Keeper could not rearm: %s", state)
					}
				}
			}
			var n int
			if err := r.store.db.QueryRow("SELECT count(*) FROM commands WHERE kind='stop-leader'").Scan(&n); err != nil || n != 0 {
				t.Errorf("durable interrupt commands: %d %v", n, err)
			}
		})
	}
}

func TestOrch3bUndeliverableEscalation(t *testing.T) {
	for _, mode := range []string{"taken", "stopped", "finished", "done"} {
		t.Run(mode, func(t *testing.T) {
			r := keeperLeaderWorker(t)
			switch mode {
			case "taken":
				if err := r.takeOver(r.sum(orchWorker).Ref); err != nil {
					t.Fatal(err)
				}
			case "stopped":
				if _, err := r.store.db.Exec("INSERT INTO worker_stops(parent) VALUES(?)", r.skey(orchLeader)); err != nil {
					t.Fatal(err)
				}
			default:
				r.Hub.mu.Lock()
				s := r.sessions[r.skey(orchLeader)].sum
				if mode == "done" {
					s.DoneAtMs = 1
				} else {
					s.FinishedAtMs = 1
				}
				r.Hub.mu.Unlock()
			}
			reply, err := r.team(t, orchWorker, &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: "need review"}}})
			if err == nil || reply.GetMessage() != "" {
				t.Fatalf("undeliverable request reported success: %v %v", reply, err)
			}
		})
	}
}

func TestOrch3bBusyRefusal(t *testing.T) {
	r := keeperLeaderWorker(t)
	id := r.sum(orchLeader).TaskId
	if err := r.publishBusyTest(id); err != nil {
		t.Fatal(err)
	}
	owner := taskOwner(t, r)
	_, err := owner.call(t, finishRequest(&pb.Finish{RequestId: "blocked", TaskId: id, Confirm: true}))
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused || pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_BUSY || pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_NONE {
		t.Fatalf("missing busy refusal: %v", err)
	}
}

func (r *teamRig) publishBusyTest(id string) error {
	r.Hub.mu.Lock()
	defer r.Hub.mu.Unlock()
	return r.publishWithLocked(nil, nil, func(tx *sql.Tx) error {
		c := command{ID: "joining", Kind: "start", Key: r.skey(orchLeader)}
		if err := c.save(tx, "pending", nil); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO task_operations(command_id,task_id,finishing) VALUES(?,?,0)", c.ID, id)
		return err
	})
}

func TestOrch3bEndRefused(t *testing.T) {
	r := keeperLeaderWorker(t)
	owner := r.client(t, ledgerOwner)
	orchAnswer(r, t, orchWorker, "keep this")
	ref := r.sum(orchLeader).Ref
	r.Hub.mu.Lock()
	r.sessions[sessionKey(ref)].sum.PendingInteractions = 1
	r.Hub.mu.Unlock()
	r.d.mu.Lock()
	r.d.onRequest = func(*pb.Envelope) (*pb.Envelope, error) { return nil, protocol.Errorf(protocol.CodeRefused, "draft") }
	r.d.mu.Unlock()
	_, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref}}})
	if code(err) != protocol.CodeRefused || orch3bDelivery(t, r) != "pending" {
		t.Fatalf("failed end lost a result: %v", err)
	}
}

// Persist a previously admitted step without waking the dispatcher.
func orch3bStoredStep(t *testing.T, r *teamRig, req *pb.Envelope, p *stopPlan) *effect {
	t.Helper()
	r.Hub.mu.Lock()
	defer r.Hub.mu.Unlock()
	tr := &transition{command: command{ID: ledgerID(), Kind: "stop-leader"}}
	tr.enqueue(r.skey(orchWorker), "stop", req, effectPlan{Stop: p})
	if err := tr.finishLocked(r.Hub, nil, nil); err != nil {
		t.Fatal(err)
	}
	e, err := r.store.readEffect(tr.next.id)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestOrch3bExpiredInterrupt(t *testing.T) {
	r := keeperLeaderWorker(t)
	calls := watchInterrupts(r.d, 0)
	req := &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: r.sum(orchWorker).Ref}}}
	e := orch3bStoredStep(t, r, req, &stopPlan{})
	if err := r.attemptEffect(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	status, _, err := r.store.receipt(e.ID)
	if len(calls) != 0 || status != "done" || code(err) != protocol.CodeExpired {
		t.Fatalf("replayed an old interrupt: %d %s %v", len(calls), status, err)
	}
}

func TestOrch3bFinishRecheck(t *testing.T) {
	for _, auto := range []string{"", "obsolete"} {
		r := keeperLeaderWorker(t)
		req := &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: r.sum(orchWorker).Ref}}}
		e := orch3bStoredStep(t, r, req, &stopPlan{Finish: true, Auto: auto})
		if err := r.attemptEffect(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		_, _, err := r.store.receipt(e.ID)
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused || pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_BUSY || len(r.ends) > 0 {
			t.Errorf("auto=%q: expected busy refusal, got %v", auto, err)
		}
	}
}
