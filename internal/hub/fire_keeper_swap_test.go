package hub

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestSwapFireKeeperWaitsForOldSessionToStop(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Capabilities = append(m.Capabilities, protocol.CapRuntime, protocol.CapLedger)
		m.Envs[0].HostKind = runtimeHostKind
		m.Envs[0].Caps = []string{protocol.CapFireKeeperSwap}
	})
	hello := func(m *pb.ClientHello) {
		m.Capabilities = []string{protocol.CapLedger, protocol.CapFireKeeperSwap}
	}
	owner, welcome := h.clientWith(t, ledgerOwner, hello)
	if !protocol.HasCap(welcome.Capabilities, protocol.CapFireKeeperSwap) {
		t.Fatal("hub did not negotiate Fire Keeper swap")
	}
	old := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "agy:old"}
	didEnd := make(chan *pb.EndSession, 1)
	launch := make(chan *pb.StartSession, 1)
	startReply := func(id, agent, launcher, cwd string) *pb.Envelope {
		return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
			Ref: &pb.SessionRef{SessionId: id}, HostStatus: ledgerIdle, Agent: agent, Launcher: launcher, Cwd: cwd,
		}}}
	}
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if r := req.GetStartSession(); r != nil {
			if r.GetValidateFireKeeperSwap() {
				return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
			}
			if r.Launcher == "agy" {
				return startReply(old.SessionId, "agy", r.Launcher, "/home/me/notes"), nil
			}
			launch <- r
			return startReply("claude:new", "claude", r.Launcher, r.Cwd), nil
		}
		if r := req.GetEndSession(); r != nil {
			didEnd <- r
			return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	begin := &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: old.MachineId, EnvId: old.EnvId, Launcher: "agy", Role: fireKeeperRole,
	}}}
	callLedger(t, owner, begin)
	running := &pb.DaemonSession{SessionId: old.SessionId, Agent: "agy", Launcher: "agy", Cwd: "/home/me/notes", HostStatus: ledgerIdle}
	d.send(t, sessionsReport(running))
	waitFor(t, "old session reported", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.sessions[sessionKey(old)].teamStarted.IsZero()
	})
	request := &pb.Envelope{Body: &pb.Envelope_SwapFireKeeper{SwapFireKeeper: &pb.SwapFireKeeper{
		Previous: old, MachineId: old.MachineId, EnvId: old.EnvId, Launcher: "claude",
		Handoff: pb.FireKeeperSwapHandoff_FIRE_KEEPER_SWAP_HANDOFF_SKIP,
	}}}
	limited, limitedWelcome := h.clientWith(t, ledgerLimited, hello)
	if protocol.HasCap(limitedWelcome.Capabilities, protocol.CapFireKeeperSwap) {
		t.Fatal("limited device negotiated Fire Keeper swap")
	}
	if _, err := limited.call(t, request); code(err) != protocol.CodeForbidden {
		t.Fatalf("limited swap: %v", err)
	}
	if _, err := limited.call(t, subscribe(protocol.CapFireKeeperSwap, 0, "")); code(err) != protocol.CodeForbidden {
		t.Fatalf("limited subscription: %v", err)
	}
	callLedger(t, owner, request)
	select {
	case end := <-didEnd:
		if sessionKey(end.Session) != sessionKey(old) {
			t.Fatal(end)
		}
	case <-time.After(time.Second):
		t.Fatal("old session not asked to end")
	}
	if _, err := owner.call(t, request); code(err) != "conflict" {
		t.Fatalf("second swap: %v", err)
	}
	if _, err := owner.call(t, begin); code(err) != "conflict" {
		t.Fatalf("ordinary start during swap: %v", err)
	}
	select {
	case <-launch:
		t.Fatal("replacement started before old session stopped")
	case <-time.After(30 * time.Millisecond):
	}
	owner.conn.Close("phone left")
	d.send(t, sessionsReport())
	select {
	case m := <-launch:
		if m.Cwd != "/home/me/notes" || m.Role != fireKeeperRole || !strings.Contains(m.Prompt, "handoff.md") {
			t.Fatal(m)
		}
	case <-time.After(time.Second):
		t.Fatal("replacement not requested")
	}
	waitFor(t, "replacement linked", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		s := h.sessions[h.skey("claude:new")]
		return s != nil && s.sum.FireKeeperReplacedAgent == "agy" &&
			sessionKey(s.sum.FireKeeperReplaces) == sessionKey(old) &&
			h.sessions[sessionKey(old)].sum.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING
	})
	reconnected, _ := h.clientWith(t, ledgerOwner, hello)
	callLedger(t, reconnected, subscribe(protocol.CapFireKeeperSwap, 0, ""))
	waitFor(t, "persisted outcome", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.ledger.fireSwap.GetPhase() == swapSucceeded
	})
	for {
		status := reconnected.take(t, 1)[0].GetFireKeeperSwapStatus()
		if status.GetPhase() == swapSucceeded {
			if status.Agent != "claude" || status.GetReplacement().GetSessionId() != "claude:new" {
				t.Fatal(status)
			}
			break
		}
	}
}

func TestSwapFireKeeperHandoffAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mode          pb.FireKeeperSwapHandoff
		working       bool
		finishHandoff bool
		startErr      error
		validateErr   error
		phase         pb.FireKeeperSwapPhase
		problem       string
		warn          bool
	}{
		{name: "idle handoff", mode: swapWait, finishHandoff: true, phase: swapSucceeded},
		{name: "handoff timeout", mode: swapWait, phase: swapSucceeded, warn: true},
		{name: "working interrupt", mode: swapInterrupt, working: true, finishHandoff: true, phase: swapSucceeded},
		{name: "working wait timeout", mode: swapWait, working: true, phase: swapFailed, problem: "old_busy"},
		{name: "failed start", mode: swapSkip, startErr: protocol.Errorf(protocol.CodeInternal, "agent did not open"), phase: swapFailed, problem: "start_failed"},
		{name: "herdr missing", mode: swapSkip, validateErr: testHostUnavailable(pb.HostProblemKind_HOST_PROBLEM_KIND_MISSING), phase: swapFailed, problem: "herdr_missing"},
		{name: "herdr too old", mode: swapSkip, startErr: testHostUnavailable(pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD), phase: swapFailed, problem: "herdr_too_old"},
		{name: "herdr could not start", mode: swapSkip, startErr: testHostUnavailable(pb.HostProblemKind_HOST_PROBLEM_KIND_START_FAILED), phase: swapFailed, problem: "herdr_down"},
		{name: "herdr autostart off", mode: swapSkip, startErr: testHostUnavailable(pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF), phase: swapFailed, problem: "herdr_down"},
		{name: "unknown start", mode: swapSkip, startErr: &protocol.Error{Msg: &pb.Error{Code: protocol.CodeDisconnected, InFlight: true}}, phase: swapUnknown, problem: "start_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connectWith(t, func(m *pb.DaemonHello) {
				m.Capabilities = append(m.Capabilities, protocol.CapRuntime, protocol.CapLedger)
				m.Envs[0].HostKind, m.Envs[0].Caps = runtimeHostKind, []string{protocol.CapFireKeeperSwap}
			})
			ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "agy:old"}
			s := &pb.FireKeeperSwapStatus{
				Request: &pb.SwapFireKeeper{Previous: ref, MachineId: h.dev.ID, EnvId: "native", Launcher: "claude", Handoff: tc.mode},
				Phase:   swapWaiting, PreviousAgent: "agy",
			}
			h.mu.Lock()
			old := h.sessionLocked(ref).sum
			old.Role, old.Agent, old.Launcher, old.HostStatus = fireKeeperRole, "agy", "agy", ledgerIdle
			if tc.working {
				old.HostStatus = pb.HostStatus_HOST_STATUS_WORKING
			}
			err := h.saveFireKeeperSwapLocked(s)
			h.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			interrupted := make(chan struct{}, 1)
			ending := make(chan *pb.EndSession, 1)
			d.mu.Lock()
			d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				ok := &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}
				switch {
				case req.GetInterrupt() != nil:
					interrupted <- struct{}{}
					return ok, nil
				case req.GetEndSession() != nil:
					ending <- req.GetEndSession()
					return ok, nil
				case req.GetStartSession().GetValidateFireKeeperSwap():
					return ok, tc.validateErr
				case req.GetStartSession() != nil:
					return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
						Ref: &pb.SessionRef{SessionId: "claude:new"}, HostStatus: ledgerIdle, Launcher: "claude", Agent: "claude",
					}}}, tc.startErr
				default:
					return nil, nil
				}
			}
			d.mu.Unlock()
			done := make(chan struct{})
			timeout := time.Second
			if !tc.finishHandoff {
				timeout = 100 * time.Millisecond
			}
			go func() {
				defer close(done)
				h.runFireKeeperSwap(s, &pb.StartSession{
					MachineId: h.dev.ID, EnvId: "native", Launcher: "claude", Role: fireKeeperRole,
				}, timeout, time.Second)
			}()
			if tc.mode == swapInterrupt {
				select {
				case <-interrupted:
					d.send(t, sessionsReport(&pb.DaemonSession{SessionId: ref.SessionId, HostStatus: ledgerIdle, Agent: "agy", Launcher: "agy"}))
				case <-time.After(time.Second):
					t.Fatal("interrupt not requested")
				}
			}
			if tc.mode != swapSkip && tc.problem != "old_busy" {
				select {
				case handoff := <-d.sends:
					if handoff.Text != swapHandoffPrompt || handoff.Delivery != "now_if_idle" {
						t.Fatal(handoff)
					}
				case <-time.After(time.Second):
					t.Fatal("handoff not sent")
				}
			}
			if tc.finishHandoff {
				select {
				case <-ending:
					t.Fatal("ended before the handoff turn")
				case <-time.After(20 * time.Millisecond):
				}
				if ack := reportItems(d, t, ref.SessionId, "", "1", aTurn(swapHandoffPrompt, "交接写好了")); ack.Resync {
					t.Fatal(ack)
				}
			}
			oldMustKeepRunning := tc.problem == "old_busy" || tc.validateErr != nil
			if !oldMustKeepRunning {
				select {
				case end := <-ending:
					if end.Force != (tc.warn || tc.mode != swapWait) {
						t.Fatal(end)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("old session not asked to end")
				}
				d.send(t, sessionsReport())
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("swap did not finish")
			}
			h.mu.Lock()
			got := proto.CloneOf(h.ledger.fireSwap)
			stillRunning := running(h.sessions[sessionKey(ref)].sum)
			h.mu.Unlock()
			if got.Phase != tc.phase || got.Problem != tc.problem || got.HandoffUnconfirmed != tc.warn || stillRunning != oldMustKeepRunning {
				t.Fatalf("status %v, old session running: %t", got, stillRunning)
			}
			if tc.phase == swapUnknown {
				if _, err := h.startFireKeeper(&pb.StartSession{MachineId: h.dev.ID, EnvId: "native"}); code(err) != "conflict" {
					t.Fatalf("ambiguous startup let another keeper start: %v", err)
				}
				reloaded := reloadHub(t, h.store)
				if !swapBlocksStart(reloaded.ledger.fireSwap) {
					t.Fatal("uncertain state did not survive a restart")
				}
				d.send(t, sessionsReport(&pb.DaemonSession{
					SessionId: "claude:new", Agent: "claude", Launcher: "claude", HostStatus: ledgerIdle, TeamRole: fireKeeperRole,
				}))
				waitFor(t, "uncertain launch reconciled", func() bool {
					h.mu.Lock()
					defer h.mu.Unlock()
					return h.ledger.fireSwap.GetPhase() == swapSucceeded &&
						h.sessions[h.skey("claude:new")].sum.FireKeeperReplacedAgent == "agy"
				})
			}
		})
	}
}
