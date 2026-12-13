package hub

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Black-box checks for docs/protocol.md §5.11. The client sends
// MoveToHeadless; the fake daemon answers; the test reads the published
// SessionSummary. Nothing here calls hub move code.

const (
	hlUUID     = "11111111-1111-4111-8111-111111111111"
	hlResumeID = "claude:" + hlUUID
	hlLeader   = "claude:leader"
	hlMoved    = "claude:moved"
	hlFire     = "claude:fire"
	hlDir      = "/home/me/proj"
	hlModel    = "opus"
	hlEffort   = "high"
	hlMode     = "default"

	hlHerdr   = "native"
	hlRuntime = "runtime"

	hlPhaseWaiting   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_WAITING
	hlPhaseHandoff   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_HANDOFF
	hlPhaseSucceeded = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_SUCCEEDED
	hlPhaseFailed    = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_FAILED
	hlMethodResume   = pb.HeadlessMoveMethod_HEADLESS_MOVE_METHOD_RESUME
	hlMethodHandoff  = pb.HeadlessMoveMethod_HEADLESS_MOVE_METHOD_HANDOFF
)

type hlKind int

const (
	hlValidate hlKind = iota
	hlStart
	hlEnd
	hlInterrupt
	hlSend
)

type hlOp struct {
	kind      hlKind
	start     *pb.StartSession
	end       *pb.EndSession
	interrupt *pb.Interrupt
	send      *pb.SendMessage
}

func (op hlOp) String() string {
	switch op.kind {
	case hlValidate:
		return fmt.Sprintf("validate(env=%s resume=%q)", op.start.GetEnvId(), op.start.GetResumeAgentSessionId())
	case hlStart:
		return fmt.Sprintf("start(env=%s resume=%q role=%s prompt=%q)", op.start.GetEnvId(), op.start.GetResumeAgentSessionId(), op.start.GetRole(), op.start.GetPrompt())
	case hlEnd:
		return fmt.Sprintf("end(close_pane=%t force=%t session=%s)", op.end.GetClosePane(), op.end.GetForce(), sessionKey(op.end.GetSession()))
	case hlInterrupt:
		return fmt.Sprintf("interrupt(%s)", sessionKey(op.interrupt.GetSession()))
	case hlSend:
		return fmt.Sprintf("send(delivery=%s text=%q)", op.send.GetDelivery(), op.send.GetText())
	default:
		return "op"
	}
}

// hlScript is the fake daemon's reply policy for one scenario.
type hlScript struct {
	mu               sync.Mutex
	ops              []hlOp
	oldLive          bool
	earlyStart       bool
	notFoundOnResume bool
	validateErr      error
	startErr         error
}

func (s *hlScript) install(d *fakeDaemon) {
	d.mu.Lock()
	d.onRequest = s.on
	d.mu.Unlock()
}

func (s *hlScript) on(req *pb.Envelope) (*pb.Envelope, error) {
	switch {
	case req.GetStartSession() != nil:
		st := proto.CloneOf(req.GetStartSession())
		kind := hlStart
		if st.GetValidateHeadlessMove() {
			kind = hlValidate
		}
		s.mu.Lock()
		if kind == hlStart && st.GetRole() != fireKeeperRole && s.oldLive {
			s.earlyStart = true
		}
		s.ops = append(s.ops, hlOp{kind: kind, start: st})
		notFound := s.notFoundOnResume && st.GetResumeAgentSessionId() != ""
		vErr, startErr := s.validateErr, s.startErr
		s.mu.Unlock()
		if st.GetRole() == fireKeeperRole {
			return hlStarted(hlFire, st), nil
		}
		if st.GetValidateHeadlessMove() {
			if notFound {
				return nil, protocol.Errorf(protocol.CodeNotFound, "no such conversation")
			}
			if vErr != nil {
				return nil, vErr
			}
			return hlOK(), nil
		}
		if st.GetEnvId() == hlRuntime && startErr != nil {
			return nil, startErr
		}
		id := hlMoved
		if st.GetEnvId() == hlHerdr {
			id = hlUUID
		}
		return hlStarted(id, st), nil
	case req.GetEndSession() != nil:
		s.record(hlOp{kind: hlEnd, end: proto.CloneOf(req.GetEndSession())})
		return hlOK(), nil
	case req.GetInterrupt() != nil:
		s.record(hlOp{kind: hlInterrupt, interrupt: proto.CloneOf(req.GetInterrupt())})
		return hlOK(), nil
	case req.GetSendMessage() != nil:
		s.record(hlOp{kind: hlSend, send: proto.CloneOf(req.GetSendMessage())})
		return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: &pb.SendResult{Delivery: pb.Delivery_DELIVERY_YES}}}, nil
	default:
		return nil, nil
	}
}

func (s *hlScript) record(op hlOp) {
	s.mu.Lock()
	s.ops = append(s.ops, op)
	s.mu.Unlock()
}

func (s *hlScript) markStopped() {
	s.mu.Lock()
	s.oldLive = false
	s.mu.Unlock()
}

func (s *hlScript) resumeMissing() {
	s.mu.Lock()
	s.notFoundOnResume = true
	s.mu.Unlock()
}

func (s *hlScript) failValidate(err error) {
	s.mu.Lock()
	s.validateErr = err
	s.mu.Unlock()
}

func (s *hlScript) failStart(err error) {
	s.mu.Lock()
	s.startErr = err
	s.mu.Unlock()
}

func (s *hlScript) snapshot() ([]hlOp, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]hlOp(nil), s.ops...), s.earlyStart
}

type hlWorld struct {
	h      *testHub
	d      *fakeDaemon
	owner  *fakeClient
	script *hlScript
	old    *pb.SessionRef
}

func newHL(t *testing.T, runtimeCap bool, keeperStatus pb.HostStatus) *hlWorld {
	t.Helper()
	if keeperStatus == pb.HostStatus_HOST_STATUS_UNSPECIFIED {
		keeperStatus = ledgerIdle
	}
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Capabilities = append(m.Capabilities, protocol.CapRuntime, protocol.CapLedger)
		if !runtimeCap {
			return
		}
		for _, env := range m.Envs {
			if env.EnvId == hlRuntime {
				env.Caps = []string{protocol.CapHeadlessMove}
			}
		}
	})
	w := &hlWorld{
		h: h, d: d, script: &hlScript{oldLive: true},
		old: &pb.SessionRef{MachineId: h.dev.ID, EnvId: hlHerdr, SessionId: hlUUID},
	}
	w.script.install(d)
	owner, welcome := h.clientWith(t, ledgerOwner, func(m *pb.ClientHello) {
		m.Capabilities = []string{protocol.CapHeadlessMove, protocol.CapLedger}
	})
	w.owner = owner
	seedProject(t, h, hlHerdr, hlDir, "")
	h.seedTeamMember(sessionKey(w.old), pb.SessionRole_SESSION_ROLE_KEEPER, "")
	h.seedTeamMember(h.dev.ID+"/"+hlRuntime+"/"+hlLeader, pb.SessionRole_SESSION_ROLE_LEADER, sessionKey(w.old))
	d.send(t, sessionsOn(hlHerdr, w.keeperRow(keeperStatus)))
	waitFor(t, "keeper settings", func() bool {
		s := w.sum(hlHerdr, hlUUID)
		return s.GetRole() == pb.SessionRole_SESSION_ROLE_KEEPER && s.GetModel() == hlModel &&
			s.GetEffort() == hlEffort && s.GetPermissionMode() == hlMode && s.GetCwd() == hlDir
	})
	d.send(t, sessionsOn(hlRuntime, w.leaderRow()))
	waitFor(t, "leader parent", func() bool {
		s := w.sum(hlRuntime, hlLeader)
		p := s.GetParent()
		return s.GetRole() == pb.SessionRole_SESSION_ROLE_LEADER && s.GetHostStatus() == ledgerIdle &&
			p.GetSessionId() == hlUUID && p.GetEnvId() == hlHerdr
	})
	if !protocol.HasCap(welcome.Capabilities, protocol.CapHeadlessMove) {
		t.Fatalf("hub did not negotiate headless_move: %v", welcome.Capabilities)
	}
	return w
}

func (w *hlWorld) sum(env, id string) *pb.SessionSummary {
	return w.h.fleet.session(w.h.dev.ID + "/" + env + "/" + id)
}

func (w *hlWorld) keeperRow(status pb.HostStatus) *pb.DaemonSession {
	return &pb.DaemonSession{
		SessionId: hlUUID, Agent: "claude", AgentSessionId: hlUUID, Launcher: "claude",
		Cwd: hlDir, WorkspaceName: "proj", PaneId: "w1:p1", HostStatus: status,
		TeamRole: pb.SessionRole_SESSION_ROLE_KEEPER, UpdatedAtMs: 1,
		Settings: &pb.SessionMeta{Model: hlModel, Effort: hlEffort, PermissionMode: hlMode},
	}
}

func (w *hlWorld) leaderRow() *pb.DaemonSession {
	return &pb.DaemonSession{
		SessionId: hlLeader, Agent: "claude", Launcher: "claude", Cwd: hlDir,
		WorkspaceName: "proj", PaneId: "rt:p1", HostStatus: ledgerIdle,
		TeamRole: pb.SessionRole_SESSION_ROLE_LEADER, UpdatedAtMs: 1,
	}
}

func (w *hlWorld) reportOld(t *testing.T, status pb.HostStatus) {
	t.Helper()
	w.d.send(t, sessionsOn(hlHerdr, w.keeperRow(status)))
}

func (w *hlWorld) reportMoved(t *testing.T) {
	t.Helper()
	w.d.send(t, sessionsOn(hlRuntime, w.leaderRow(), &pb.DaemonSession{
		SessionId: hlMoved, Agent: "claude", Launcher: "claude", AgentSessionId: hlUUID,
		Cwd: hlDir, WorkspaceName: "proj", PaneId: "rt:moved", HostStatus: ledgerIdle,
	}))
}

func sessionsOn(env string, sessions ...*pb.DaemonSession) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: env, Sessions: sessions}}}
}

func hlOK() *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}
}

func hlStarted(id string, st *pb.StartSession) *pb.Envelope {
	launcher := st.GetLauncher()
	if launcher == "" {
		launcher = st.GetAgent()
	}
	if launcher == "" {
		launcher = "claude"
	}
	return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
		Ref: &pb.SessionRef{SessionId: id}, HostStatus: ledgerIdle, Agent: "claude",
		Launcher: launcher, Cwd: st.GetCwd(), Model: st.GetModel(), Role: st.GetRole(),
	}}}
}

func hlMove(ref *pb.SessionRef, interrupt, cancel bool) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_MoveToHeadless{MoveToHeadless: &pb.MoveToHeadless{
		Session: ref, Interrupt: interrupt, Cancel: cancel,
	}}}
}

// begin sends MoveToHeadless without blocking the test on the hub's later steps.
func (w *hlWorld) begin(t *testing.T, interrupt, cancel bool) <-chan error {
	t.Helper()
	ch := make(chan error, 1)
	ctx, cancelCtx := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancelCtx)
	req := hlMove(w.old, interrupt, cancel)
	go func() {
		rep, err := w.owner.conn.Call(ctx, req)
		if err == nil && rep.GetOk() == nil {
			err = fmt.Errorf("MoveToHeadless reply was not Ok: %v", rep)
		}
		ch <- err
	}()
	return ch
}

func takeCall(t *testing.T, ch <-chan error) {
	t.Helper()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("MoveToHeadless did not return Ok")
	}
}

func (w *hlWorld) waitOffer(t *testing.T) {
	t.Helper()
	waitFor(t, "headless offer", func() bool {
		m := w.sum(hlHerdr, hlUUID).GetHeadlessMove()
		return m.GetTargetEnvId() == hlRuntime && m.GetOfferMethod() == hlMethodResume
	})
}

func (w *hlWorld) waitPhase(t *testing.T, phase pb.HeadlessMovePhase) *pb.HeadlessMove {
	t.Helper()
	var got *pb.HeadlessMove
	waitFor(t, "phase "+phase.String(), func() bool {
		m := w.sum(hlHerdr, hlUUID).GetHeadlessMove()
		if m.GetPhase() != phase {
			return false
		}
		got = m
		return true
	})
	return got
}

func (w *hlWorld) validates(t *testing.T, n int) []*pb.StartSession {
	t.Helper()
	var got []*pb.StartSession
	waitFor(t, fmt.Sprintf("%d headless preflight", n), func() bool {
		got = nil
		ops, _ := w.script.snapshot()
		for _, op := range ops {
			if op.kind == hlValidate {
				got = append(got, op.start)
			}
		}
		return len(got) >= n
	})
	return got
}

func (w *hlWorld) waitKind(t *testing.T, kind hlKind) hlOp {
	t.Helper()
	var got hlOp
	waitFor(t, kind.String(), func() bool {
		ops, _ := w.script.snapshot()
		for _, op := range ops {
			if op.kind == kind {
				got = op
				return true
			}
		}
		return false
	})
	return got
}

func (k hlKind) String() string {
	switch k {
	case hlValidate:
		return "validate"
	case hlStart:
		return "start"
	case hlEnd:
		return "end"
	case hlInterrupt:
		return "interrupt"
	case hlSend:
		return "send"
	default:
		return "op"
	}
}

func (w *hlWorld) assertNoEnd(t *testing.T) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	ops, early := w.script.snapshot()
	for _, op := range ops {
		if op.kind == hlEnd {
			t.Fatalf("EndSession before the old session was idle: %v", op)
		}
		if op.kind == hlStart {
			t.Fatalf("StartSession before the old session ended: %v", op)
		}
	}
	if early {
		t.Fatal("StartSession while the old session was still reported running")
	}
}

func usesClaude(st *pb.StartSession) bool {
	return st.GetLauncher() == "claude" || st.GetAgent() == "claude"
}

func checkPreflight(t *testing.T, st *pb.StartSession, resume string) {
	t.Helper()
	if !st.GetValidateHeadlessMove() || st.GetEnvId() != hlRuntime || st.GetResumeAgentSessionId() != resume ||
		st.GetCwd() != hlDir || !usesClaude(st) || st.GetModel() != hlModel || st.GetEffort() != hlEffort ||
		st.GetPermissionMode() != hlMode {
		t.Fatalf("preflight %+v", st)
	}
}

func checkSameOptions(t *testing.T, st *pb.StartSession) {
	t.Helper()
	if st.GetValidateHeadlessMove() || st.GetCwd() != hlDir || !usesClaude(st) || st.GetModel() != hlModel ||
		st.GetEffort() != hlEffort || st.GetPermissionMode() != hlMode ||
		st.GetRole() != pb.SessionRole_SESSION_ROLE_KEEPER {
		t.Fatalf("start options %+v", st)
	}
}

func (w *hlWorld) checkEnd(t *testing.T, end *pb.EndSession) {
	t.Helper()
	if !end.GetClosePane() || end.GetForce() || sessionKey(end.GetSession()) != sessionKey(w.old) {
		t.Fatalf("end %+v", end)
	}
}

// finishAfterEnd reports the old session gone, then the replacement, and waits
// until the published summary shows the move succeeded.
func (w *hlWorld) finishAfterEnd(t *testing.T, check func(*pb.StartSession)) {
	t.Helper()
	end := w.waitKind(t, hlEnd)
	w.checkEnd(t, end.end)
	time.Sleep(50 * time.Millisecond)
	if _, early := w.script.snapshot(); early {
		t.Fatal("StartSession while the old session was still reported running")
	}
	ops, _ := w.script.snapshot()
	for _, op := range ops {
		if op.kind == hlStart {
			t.Fatalf("StartSession before not_running: %v", op)
		}
	}
	w.script.markStopped()
	w.reportOld(t, pb.HostStatus_HOST_STATUS_NOT_RUNNING)
	var started *pb.StartSession
	waitFor(t, "replacement start", func() bool {
		ops, early := w.script.snapshot()
		if early {
			t.Fatal("StartSession while the old session was still reported running")
		}
		for _, op := range ops {
			if op.kind == hlStart && op.start.GetEnvId() == hlRuntime {
				started = op.start
				return true
			}
		}
		return false
	})
	check(started)
	w.reportMoved(t)
	w.waitSucceeded(t)
}

func (w *hlWorld) waitSucceeded(t *testing.T) {
	t.Helper()
	wantNew := sessionKey(&pb.SessionRef{MachineId: w.h.dev.ID, EnvId: hlRuntime, SessionId: hlMoved})
	waitFor(t, "move succeeded", func() bool {
		old := w.sum(hlHerdr, hlUUID)
		neu := w.sum(hlRuntime, hlMoved)
		leader := w.sum(hlRuntime, hlLeader)
		m := old.GetHeadlessMove()
		if m.GetPhase() != hlPhaseSucceeded || sessionKey(m.GetReplacement()) != wantNew {
			return false
		}
		if sessionKey(neu.GetHeadlessMove().GetMovedFrom()) != sessionKey(w.old) || neu.GetRole() != pb.SessionRole_SESSION_ROLE_KEEPER {
			return false
		}
		p := leader.GetParent()
		return p.GetSessionId() == hlMoved && p.GetEnvId() == hlRuntime && p.GetMachineId() == w.h.dev.ID
	})
}

func TestHeadlessMoveScenarioResume(t *testing.T) {
	w := newHL(t, true, ledgerIdle)
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	vs := w.validates(t, 1)
	checkPreflight(t, vs[0], hlResumeID)
	w.finishAfterEnd(t, func(st *pb.StartSession) {
		checkSameOptions(t, st)
		if st.GetEnvId() != hlRuntime || st.GetResumeAgentSessionId() != hlResumeID || st.GetPrompt() != "" {
			t.Fatalf("resume start %+v", st)
		}
	})
	takeCall(t, ch)
	ops, early := w.script.snapshot()
	if early {
		t.Fatal("StartSession while the old session was still reported running")
	}
	for _, op := range ops {
		if op.kind == hlStart && op.start.GetEnvId() == hlHerdr {
			t.Fatalf("brought the old session back: %v", op)
		}
	}
}

func TestHeadlessMoveScenarioHandoff(t *testing.T) {
	w := newHL(t, true, ledgerIdle)
	w.script.resumeMissing()
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	vs := w.validates(t, 2)
	checkPreflight(t, vs[0], hlResumeID)
	checkPreflight(t, vs[1], "")
	send := w.waitKind(t, hlSend)
	if send.send.GetDelivery() != "now_if_idle" || sessionKey(send.send.GetSession()) != sessionKey(w.old) ||
		!strings.Contains(send.send.GetText(), "handoff.md") || !strings.Contains(send.send.GetText(), "交接写好了") {
		t.Fatalf("handoff prompt %+v", send.send)
	}
	if phase := w.waitPhase(t, hlPhaseHandoff); phase.GetMethod() != hlMethodHandoff {
		t.Fatalf("handoff phase %v", phase)
	}
	if ack := reportItems(w.d, t, hlUUID, "", "1", aTurn(send.send.GetText(), "交接写好了")); ack.Resync {
		t.Fatal(ack)
	}
	w.finishAfterEnd(t, func(st *pb.StartSession) {
		checkSameOptions(t, st)
		if st.GetEnvId() != hlRuntime || st.GetResumeAgentSessionId() != "" || !strings.Contains(st.GetPrompt(), "handoff.md") {
			t.Fatalf("handoff start %+v", st)
		}
	})
	takeCall(t, ch)
}

func TestHeadlessMoveScenarioBusy(t *testing.T) {
	w := newHL(t, true, pb.HostStatus_HOST_STATUS_WORKING)
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	vs := w.validates(t, 1)
	checkPreflight(t, vs[0], hlResumeID)
	if phase := w.waitPhase(t, hlPhaseWaiting); phase.GetInterrupt() {
		t.Fatal(phase)
	}
	w.assertNoEnd(t)
	if w.sum(hlHerdr, hlUUID).GetHeadlessMove().GetPhase() != hlPhaseWaiting {
		t.Fatal("left WAITING while the session was working")
	}
	ops, _ := w.script.snapshot()
	for _, op := range ops {
		if op.kind == hlInterrupt {
			t.Fatal("interrupted without being asked")
		}
	}
	w.reportOld(t, ledgerIdle)
	w.finishAfterEnd(t, func(st *pb.StartSession) {
		checkSameOptions(t, st)
		if st.GetResumeAgentSessionId() != hlResumeID || st.GetEnvId() != hlRuntime {
			t.Fatalf("resume start %+v", st)
		}
	})
	takeCall(t, ch)
}

func TestHeadlessMoveScenarioInterrupt(t *testing.T) {
	w := newHL(t, true, pb.HostStatus_HOST_STATUS_WORKING)
	w.waitOffer(t)
	ch := w.begin(t, true, false)
	vs := w.validates(t, 1)
	checkPreflight(t, vs[0], hlResumeID)
	got := w.waitKind(t, hlInterrupt)
	if sessionKey(got.interrupt.GetSession()) != sessionKey(w.old) {
		t.Fatal(got)
	}
	w.assertNoEnd(t)
	if w.sum(hlHerdr, hlUUID).GetHeadlessMove().GetPhase() != hlPhaseWaiting {
		t.Fatal("interrupt left WAITING before the turn ended")
	}
	ops, _ := w.script.snapshot()
	seenValidate := false
	for _, op := range ops {
		switch op.kind {
		case hlValidate:
			seenValidate = true
		case hlInterrupt:
			if !seenValidate {
				t.Fatal("interrupt before the preflight")
			}
		case hlEnd, hlStart:
			t.Fatalf("moved before the turn ended: %v", op)
		}
	}
	w.reportOld(t, ledgerIdle)
	w.finishAfterEnd(t, func(st *pb.StartSession) {
		checkSameOptions(t, st)
		if st.GetResumeAgentSessionId() != hlResumeID {
			t.Fatalf("resume start %+v", st)
		}
	})
	takeCall(t, ch)
}

func TestHeadlessMoveScenarioBusyTimeout(t *testing.T) {
	// §5.11 waits 5 minutes, then FAILED / old_busy, and does not end the old
	// session. Enable this when that wait is injectable and shorter than
	// waitFor; do not sleep 5 minutes here.
	t.Skip("needs an injectable wait shorter than 5 minutes; then assert FAILED old_busy, old_running, and no EndSession")
	w := newHL(t, true, pb.HostStatus_HOST_STATUS_WORKING)
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	w.waitPhase(t, hlPhaseWaiting)
	waitFor(t, "old_busy", func() bool {
		m := w.sum(hlHerdr, hlUUID).GetHeadlessMove()
		return m.GetPhase() == hlPhaseFailed && m.GetProblem() == "old_busy" && m.GetOldRunning()
	})
	w.assertNoEnd(t)
	if w.sum(hlHerdr, hlUUID).GetHostStatus() == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		t.Fatal("timeout ended the old session")
	}
	takeCall(t, ch)
}

func TestHeadlessMoveScenarioValidateFails(t *testing.T) {
	w := newHL(t, true, ledgerIdle)
	w.script.failValidate(protocol.Errorf(protocol.CodeForbidden, "folder is not allowed"))
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	m := w.waitPhase(t, hlPhaseFailed)
	if m.GetProblem() != "target_unavailable" || !m.GetOldRunning() || !strings.Contains(m.GetDetail(), "folder is not allowed") {
		t.Fatalf("failure %v", m)
	}
	w.assertNoEnd(t)
	if w.sum(hlHerdr, hlUUID).GetHostStatus() == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		t.Fatal("validate failure ended the old session")
	}
	takeCall(t, ch)
	ops, _ := w.script.snapshot()
	n := 0
	for _, op := range ops {
		if op.kind == hlValidate {
			n++
			checkPreflight(t, op.start, hlResumeID)
		}
		if op.kind == hlEnd || op.kind == hlStart {
			t.Fatalf("validate failure continued: %v", op)
		}
	}
	if n != 1 {
		t.Fatalf("preflights %d", n)
	}
}

func TestHeadlessMoveScenarioStartFails(t *testing.T) {
	w := newHL(t, true, ledgerIdle)
	w.script.failStart(protocol.Errorf(protocol.CodeInternal, "agent did not open"))
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	vs := w.validates(t, 1)
	checkPreflight(t, vs[0], hlResumeID)
	end := w.waitKind(t, hlEnd)
	w.checkEnd(t, end.end)
	time.Sleep(50 * time.Millisecond)
	if _, early := w.script.snapshot(); early {
		t.Fatal("StartSession while the old session was still reported running")
	}
	w.script.markStopped()
	w.reportOld(t, pb.HostStatus_HOST_STATUS_NOT_RUNNING)
	var runtimeStart, bringBack *pb.StartSession
	waitFor(t, "runtime start failed", func() bool {
		ops, early := w.script.snapshot()
		if early {
			t.Fatal("StartSession while the old session was still reported running")
		}
		for _, op := range ops {
			if op.kind == hlStart && op.start.GetEnvId() == hlRuntime {
				runtimeStart = op.start
				return true
			}
		}
		return false
	})
	checkSameOptions(t, runtimeStart)
	if runtimeStart.GetResumeAgentSessionId() != hlResumeID {
		t.Fatalf("runtime start %+v", runtimeStart)
	}
	waitFor(t, "bring back", func() bool {
		ops, _ := w.script.snapshot()
		for _, op := range ops {
			if op.kind == hlStart && op.start.GetEnvId() == hlHerdr {
				bringBack = op.start
				return true
			}
		}
		return false
	})
	checkSameOptions(t, bringBack)
	if bringBack.GetEnvId() != hlHerdr || bringBack.GetResumeAgentSessionId() != hlResumeID {
		t.Fatalf("bring back %+v", bringBack)
	}
	w.reportOld(t, ledgerIdle)
	waitFor(t, "start_failed", func() bool {
		m := w.sum(hlHerdr, hlUUID).GetHeadlessMove()
		return m.GetPhase() == hlPhaseFailed && m.GetProblem() == "start_failed" && m.GetOldRunning() &&
			strings.Contains(m.GetDetail(), "agent did not open") &&
			w.sum(hlHerdr, hlUUID).GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING
	})
	takeCall(t, ch)
}

func TestHeadlessMoveScenarioCancel(t *testing.T) {
	w := newHL(t, true, pb.HostStatus_HOST_STATUS_WORKING)
	w.waitOffer(t)
	ch := w.begin(t, false, false)
	w.waitPhase(t, hlPhaseWaiting)
	takeCall(t, ch)
	w.assertNoEnd(t)
	if _, err := w.owner.call(t, hlMove(w.old, false, true)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cancel cleared the phase", func() bool {
		return w.sum(hlHerdr, hlUUID).GetHeadlessMove().GetPhase() == pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_UNSPECIFIED
	})
	w.reportOld(t, ledgerIdle)
	w.assertNoEnd(t)
	w.waitOffer(t)
	ops, _ := w.script.snapshot()
	for _, op := range ops {
		if op.kind == hlEnd || op.kind == hlStart {
			t.Fatalf("cancel ended the session: %v", op)
		}
	}
}

func TestHeadlessMoveScenarioNotOffered(t *testing.T) {
	t.Run("fire keeper", func(t *testing.T) {
		w := newHL(t, true, ledgerIdle)
		w.waitOffer(t)
		// A Fire Keeper the daemon reports in a terminal pane (team_role):
		// the hub never offers it a move, it has its own swap.
		w.d.send(t, sessionsOn(hlHerdr, w.keeperRow(ledgerIdle), &pb.DaemonSession{
			SessionId: hlFire, Agent: "claude", AgentSessionId: "fire", Launcher: "claude",
			Cwd: "/home/me/fire-keeper", PaneId: "w2:p1", HostStatus: ledgerIdle,
			TeamRole: fireKeeperRole, UpdatedAtMs: 1,
		}))
		fire := &pb.SessionRef{MachineId: w.h.dev.ID, EnvId: hlHerdr, SessionId: hlFire}
		// The daemon's word alone (team_role) does not make it a Fire Keeper
		// in the summary, but it does keep the offer away.
		waitFor(t, "fire keeper", func() bool { return running(w.sum(hlHerdr, hlFire)) })
		if w.sum(hlHerdr, hlFire).GetHeadlessMove().GetTargetEnvId() != "" {
			t.Fatal("Fire Keeper was offered a move")
		}
		if _, err := w.owner.call(t, hlMove(fire, false, false)); code(err) != protocol.CodeInvalid {
			t.Fatalf("move Fire Keeper: %v", err)
		}
	})
	t.Run("runtime without cap", func(t *testing.T) {
		w := newHL(t, false, ledgerIdle)
		if w.sum(hlHerdr, hlUUID).GetHeadlessMove().GetTargetEnvId() != "" {
			t.Fatal("offered a runtime that did not announce headless_move")
		}
		if _, err := w.owner.call(t, hlMove(w.old, false, false)); code(err) != protocol.CodeInvalid {
			t.Fatalf("move without the runtime cap: %v", err)
		}
	})
	t.Run("client without capability", func(t *testing.T) {
		w := newHL(t, true, ledgerIdle)
		w.waitOffer(t)
		plain, welcome := w.h.clientWith(t, ledgerOwner, func(m *pb.ClientHello) {
			m.Capabilities = []string{protocol.CapLedger}
		})
		if protocol.HasCap(welcome.Capabilities, protocol.CapHeadlessMove) {
			t.Fatal("client negotiated headless_move without asking")
		}
		if _, err := plain.call(t, hlMove(w.old, false, false)); code(err) != protocol.CodeUnsupported {
			t.Fatalf("client without headless_move: %v", err)
		}
	})
}
