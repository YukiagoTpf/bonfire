package hub

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	headlessTestWaiting   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_WAITING
	headlessTestHandoff   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_HANDOFF
	headlessTestEnding    = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_ENDING
	headlessTestStarting  = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_STARTING
	headlessTestSucceeded = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_SUCCEEDED
	headlessTestFailed    = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_FAILED
	headlessTestUnknown   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_UNKNOWN
	headlessTestResume    = pb.HeadlessMoveMethod_HEADLESS_MOVE_METHOD_RESUME
	headlessTestByNote    = pb.HeadlessMoveMethod_HEADLESS_MOVE_METHOD_HANDOFF
	headlessTestWorking   = pb.HostStatus_HOST_STATUS_WORKING
	headlessTestStopped   = pb.HostStatus_HOST_STATUS_NOT_RUNNING
	headlessTestClaudeID  = "25c7fb55-6c1c-4ced-92f4-f5fda15731a0"
)

type headlessRig struct {
	*testHub
	d       *fakeDaemon
	owner   *fakeClient
	old     *pb.DaemonSession
	ref     *pb.SessionRef
	calls   chan *pb.Envelope
	replies chan headlessReply
}

type headlessReply struct {
	env *pb.Envelope
	err error
}

func headlessHello(m *pb.ClientHello) {
	m.Capabilities = []string{protocol.CapHeadlessMove}
}

func newHeadlessRig(t *testing.T, old *pb.DaemonSession) *headlessRig {
	t.Helper()
	h := newTestHub(t)
	owner, _ := h.clientWith(t, ledgerOwner, headlessHello)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Capabilities = append(m.Capabilities, protocol.CapRuntime)
		m.Envs[1].Caps = []string{protocol.CapHeadlessMove}
	})
	r := &headlessRig{testHub: h, owner: owner, d: d, old: old,
		ref:   &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: old.SessionId},
		calls: make(chan *pb.Envelope, 8), replies: make(chan headlessReply, 8)}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if req.GetStartSession() == nil && req.GetInterrupt() == nil && req.GetEndSession() == nil {
			return nil, nil
		}
		r.calls <- req
		select {
		case out := <-r.replies:
			return out.env, out.err
		case <-stop:
			return nil, protocol.Errorf(protocol.CodeInternal, "test ended")
		}
	}
	d.mu.Unlock()
	d.send(t, sessionsReport(old))
	waitFor(t, "terminal session", func() bool { return r.summary() != nil })
	return r
}

func headlessOld(agent, id string, status pb.HostStatus) *pb.DaemonSession {
	return &pb.DaemonSession{SessionId: id, Agent: agent, HostStatus: status,
		Cwd: "/home/me/project", Launcher: agent + "-custom", WorkspaceName: "work",
		TabName: "Implement parser", Settings: &pb.SessionMeta{
			Model: "chosen-model", Effort: "high", PermissionMode: "never", SandboxMode: "workspace-write",
		}}
}

func moveHeadlessRequest(ref *pb.SessionRef, interrupt, cancel bool) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_MoveToHeadless{MoveToHeadless: &pb.MoveToHeadless{
		Session: ref, Interrupt: interrupt, Cancel: cancel,
	}}}
}

func (r *headlessRig) summary() *pb.SessionSummary { return r.fleet.session(sessionKey(r.ref)) }

func (r *headlessRig) phase(t *testing.T, phase pb.HeadlessMovePhase) *pb.HeadlessMove {
	t.Helper()
	waitFor(t, phase.String(), func() bool {
		s := r.summary()
		return s != nil && s.GetHeadlessMove().GetPhase() == phase
	})
	return r.summary().GetHeadlessMove()
}

func (r *headlessRig) replacement(t *testing.T, id string) *pb.SessionRef {
	t.Helper()
	want := &pb.SessionRef{MachineId: r.ref.MachineId, EnvId: "runtime", SessionId: id}
	got := r.phase(t, headlessTestSucceeded).GetReplacement()
	if !proto.Equal(got, want) {
		t.Fatalf("replacement = %v, want %v", got, want)
	}
	old, next := r.summary(), r.fleet.session(sessionKey(want))
	if !proto.Equal(old.GetRef(), r.ref) || old.GetHostStatus() != headlessTestStopped ||
		!proto.Equal(next.GetRef(), want) || !running(next) ||
		!proto.Equal(next.GetHeadlessMove().GetMovedFrom(), r.ref) {
		t.Fatalf("terminal = %v, runtime = %v", old, next)
	}
	return want
}

func (r *headlessRig) begin(t *testing.T, interrupt bool) {
	t.Helper()
	if reply := callLedger(t, r.owner, moveHeadlessRequest(r.ref, interrupt, false)); reply.GetOk() == nil {
		t.Fatal(reply)
	}
}

func (r *headlessRig) next(t *testing.T) *pb.Envelope {
	t.Helper()
	select {
	case req := <-r.calls:
		return req
	case <-time.After(3 * time.Second):
		t.Fatal("missing daemon request")
		return nil
	}
}

func (r *headlessRig) quiet(t *testing.T) {
	t.Helper()
	select {
	case req := <-r.calls:
		t.Fatalf("unexpected daemon request %v", req)
	case <-time.After(30 * time.Millisecond):
	}
}

func (r *headlessRig) ok() {
	r.replies <- headlessReply{env: &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}}
}

func (r *headlessRig) started(m *pb.StartSession, id string) {
	r.replies <- headlessReply{env: &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
		Ref: &pb.SessionRef{SessionId: id}, HostStatus: ledgerIdle, Agent: m.Agent, Cwd: m.Cwd, Launcher: m.Launcher,
	}}}}
}

func (r *headlessRig) validate(t *testing.T, resume string) *pb.StartSession {
	t.Helper()
	m := r.next(t).GetStartSession()
	if !m.GetValidateHeadlessMove() || m.GetResumeAgentSessionId() != resume || m.EnvId != "runtime" ||
		m.MachineId != r.ref.MachineId || m.Agent != r.old.Agent || m.Launcher != r.old.Launcher ||
		m.Cwd != r.old.Cwd || m.Prompt != "" {
		t.Fatalf("preflight %v", m)
	}
	return m
}

func (r *headlessRig) endAndStop(t *testing.T) {
	t.Helper()
	m := r.next(t).GetEndSession()
	if m == nil || m.Force || !m.ClosePane || !proto.Equal(m.Session, r.ref) {
		t.Fatalf("end %v", m)
	}
	r.ok()
	r.quiet(t)
	r.d.send(t, sessionsReport())
}

func (r *headlessRig) runtimeReport(t *testing.T, sessions ...*pb.DaemonSession) {
	t.Helper()
	report := sessionsReport(sessions...)
	report.GetSessionsReport().EnvId = "runtime"
	r.d.send(t, report)
}

func TestHeadlessMoveNegotiationAndOffers(t *testing.T) {
	h := newTestHub(t)
	owner, welcome := h.clientWith(t, ledgerOwner, headlessHello)
	limited, limitedWelcome := h.clientWith(t, ledgerLimited, headlessHello)
	legacy, legacyWelcome := h.clientWith(t, ledgerOwner, nil)
	if !protocol.HasCap(welcome.Capabilities, protocol.CapHeadlessMove) ||
		protocol.HasCap(limitedWelcome.Capabilities, protocol.CapHeadlessMove) ||
		protocol.HasCap(legacyWelcome.Capabilities, protocol.CapHeadlessMove) {
		t.Fatal("wrong headless_move negotiation")
	}
	if _, err := owner.call(t, startEnvelopeForHeadlessTest(&pb.StartSession{ValidateHeadlessMove: true})); code(err) != protocol.CodeForbidden {
		t.Fatalf("owner could send hub-only preflight: %v", err)
	}
	ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "claude:old"}
	for _, check := range []struct {
		c    *fakeClient
		want string
	}{{limited, protocol.CodeForbidden}, {legacy, protocol.CodeUnsupported}, {owner, protocol.CodeInvalid}} {
		if _, err := check.c.call(t, moveHeadlessRequest(ref, false, false)); code(err) != check.want {
			t.Fatalf("request error %v, want %s", err, check.want)
		}
	}
	d := h.connect(t)
	update := func(env, host string, caps ...string) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{
			EnvId: env, HostKind: host, Caps: caps,
		}}}})
	}
	old := headlessOld("claude", ref.SessionId, ledgerIdle)
	pending := headlessOld("codex", "codex:pane-test", ledgerIdle)
	pending.AgentSessionId = "pane-test"
	keeper := headlessOld("claude", "claude:fire", ledgerIdle)
	keeper.TeamRole = fireKeeperRole
	unverified := headlessOld("codex", "codex:unverified", pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED)
	unverified.PaneId = ""
	d.send(t, sessionsReport(old, pending, keeper, unverified))
	move := func(id string) *pb.HeadlessMove { return h.fleet.session(h.skey(id)).GetHeadlessMove() }
	waitFor(t, "old session without runtime capability", func() bool { return h.fleet.session(h.skey(old.SessionId)) != nil })
	if move(old.SessionId).GetTargetEnvId() != "" {
		t.Fatal("offered without runtime capability")
	}
	update("runtime", runtimeHostKind, protocol.CapHeadlessMove)
	waitFor(t, "runtime offer without another session report", func() bool { return move(old.SessionId).GetTargetEnvId() == "runtime" })
	if move(old.SessionId).GetOfferMethod() != headlessTestResume || move(pending.SessionId).GetOfferMethod() != headlessTestByNote ||
		move(keeper.SessionId).GetTargetEnvId() != "" || move(unverified.SessionId).GetTargetEnvId() != "" {
		t.Fatal("wrong offer for known ID, provisional ID, Fire Keeper, or unverified pane")
	}
	update("native", pluginHostKind)
	waitFor(t, "plugin offer removed", func() bool { return move(old.SessionId).GetTargetEnvId() == "" })
	update("native", "")
	waitFor(t, "legacy herdr offer", func() bool { return move(old.SessionId).GetTargetEnvId() == "runtime" })
	d.disconnect()
	waitFor(t, "disconnected offer removed", func() bool { return move(old.SessionId).GetTargetEnvId() == "" })
	h.connectWith(t, func(m *pb.DaemonHello) { m.Envs[1].Caps = []string{protocol.CapHeadlessMove} })
	waitFor(t, "reconnected offer", func() bool { return move(old.SessionId).GetTargetEnvId() == "runtime" })
}

func TestHeadlessMoveNoOfferOverLink(t *testing.T) {
	h := newTestHub(t)
	d := &daemonConn{dev: h.dev, link: &uplink{}}
	h.mu.Lock()
	h.daemons[h.dev.ID] = d
	h.putEnvLocked(h.dev.ID, &pb.EnvInfo{EnvId: "native", HostKind: herdrHostKind})
	h.putEnvLocked(h.dev.ID, &pb.EnvInfo{EnvId: "runtime", HostKind: runtimeHostKind, FilesEnvId: "native",
		Caps: []string{protocol.CapHeadlessMove}})
	h.mu.Unlock()
	old := headlessOld("claude", "claude:remote", ledgerIdle)
	h.sessionsReport(d, sessionsReport(old).GetSessionsReport())
	owner, _ := h.clientWith(t, ledgerOwner, headlessHello)
	if _, err := owner.call(t, moveHeadlessRequest(h.fleet.session(h.skey(old.SessionId)).Ref, false, false)); code(err) != protocol.CodeInvalid {
		t.Fatalf("linked session accepted or not validated: %v", err)
	}
	if s := h.fleet.session(h.skey(old.SessionId)); s.GetHeadlessMove().GetTargetEnvId() != "" {
		t.Fatal(s)
	}
}

func TestHeadlessMoveResumeWaitsForStop(t *testing.T) {
	old := headlessOld("codex", "codex:old", ledgerIdle)
	old.AgentSessionId = "native-id"
	r := newHeadlessRig(t, old)
	r.begin(t, false)
	m := r.validate(t, "codex:native-id")
	if m.Model != "chosen-model" || m.Effort != "high" || m.PermissionMode != "never" || m.SandboxMode != "workspace-write" {
		t.Fatalf("launch options lost: %v", m)
	}
	persisted := reloadHub(t, r.store).sessions[sessionKey(r.ref)].sum.GetHeadlessMove()
	if persisted.GetProblem() != "hub_restarted" || persisted.GetStartedAtMs() == 0 {
		t.Fatalf("WAITING was not persisted before Ok: %v", persisted)
	}
	if got := r.phase(t, headlessTestWaiting); got.GetTargetEnvId() != "" {
		t.Fatal(got)
	}
	r.ok()
	r.endAndStop(t)
	start := r.next(t).GetStartSession()
	if start == nil || start.ValidateHeadlessMove || start.ResumeAgentSessionId != "codex:native-id" ||
		start.EnvId != "runtime" || start.Workspace != "work" || start.Prompt != "" {
		t.Fatalf("start %v", start)
	}
	r.started(start, "codex:native-id")
	got := r.phase(t, headlessTestSucceeded)
	if got.GetReplacement().GetSessionId() != "codex:native-id" || got.TargetEnvId != "" || r.summary().HostStatus != headlessTestStopped {
		t.Fatal(got)
	}
	r.runtimeReport(t)
	waitFor(t, "later empty runtime report", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		s := r.sessions[sessionKey(got.Replacement)]
		return s != nil && !s.teamStarted.IsZero() && running(s.sum) && proto.Equal(s.sum.GetHeadlessMove().GetMovedFrom(), r.ref)
	})
}

func TestHeadlessMoveClaudeResumeKeepsSessionEnvironmentsSeparate(t *testing.T) {
	const runtimeID = "claude:" + headlessTestClaudeID
	for _, tc := range []struct {
		name, sessionID, agentSessionID string
	}{
		{"prefixed", runtimeID, headlessTestClaudeID},
		{"bare", headlessTestClaudeID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := headlessOld("claude", tc.sessionID, ledgerIdle)
			old.AgentSessionId = tc.agentSessionID
			r := newHeadlessRig(t, old)
			if ack := reportItems(r.d, t, old.SessionId, "", "1", aTurn("terminal prompt", "terminal answer")); ack.Resync {
				t.Fatal(ack)
			}
			r.begin(t, false)
			r.validate(t, runtimeID)
			r.ok()
			r.endAndStop(t)
			start := r.next(t).GetStartSession()
			if start.GetEnvId() != "runtime" || start.GetResumeAgentSessionId() != runtimeID {
				t.Fatal(start)
			}
			r.started(start, runtimeID)
			ref := r.replacement(t, runtimeID)
			r.runtimeReport(t, headlessOld("claude", runtimeID, ledgerIdle))
			r.d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
				EnvId: ref.EnvId, SessionId: ref.SessionId, History: "runtime-history", Cursor: "1",
				Items: aTurn("runtime prompt", "runtime answer"),
			}}})
			select {
			case ack := <-r.d.acks:
				if ack.Resync || ack.EnvId != ref.EnvId || ack.NextSeq != 3 {
					t.Fatal(ack)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing runtime transcript acknowledgement")
			}
			r.replacement(t, runtimeID)
			for key, want := range map[string]string{
				sessionKey(r.ref): "terminal answer",
				sessionKey(ref):   "runtime answer",
			} {
				turns, err := r.store.Turns(key, 0, 2)
				if err != nil || len(turns) != 1 || turns[0].Answer != want {
					t.Fatalf("transcript for %s = %v, %v", key, turns, err)
				}
			}
		})
	}
}

func TestHeadlessMoveHandoffFallbackAndRename(t *testing.T) {
	r := newHeadlessRig(t, headlessOld("claude", "claude:old", ledgerIdle))
	r.begin(t, false)
	r.validate(t, "claude:old")
	r.replies <- headlessReply{err: protocol.Errorf(protocol.CodeNotFound, "missing history")}
	r.validate(t, "")
	r.ok()
	var prompt *pb.SendMessage
	select {
	case prompt = <-r.d.sends:
	case <-time.After(3 * time.Second):
		t.Fatal("no handoff prompt")
	}
	if prompt.Delivery != "now_if_idle" || prompt.Text != "这个会话要从终端切到无头运行时。请在当前工作目录的 handoff.md 里写下你正在做的事、未完的线索和需要记住的事（不要提交进 git，只写到本地，不发送给项目或第三方）。写好后回复「交接写好了」。" ||
		r.phase(t, headlessTestHandoff).Method != headlessTestByNote {
		t.Fatal(prompt)
	}
	r.quiet(t)
	if ack := reportItems(r.d, t, r.old.SessionId, "", "1", aTurn(prompt.Text, "交接写好了")); ack.Resync {
		t.Fatal(ack)
	}
	r.endAndStop(t)
	start := r.next(t).GetStartSession()
	if start.GetResumeAgentSessionId() != "" || start.GetPrompt() != "你接替了这个会话里之前在终端跑的 agent，现在在无头运行时里。请先读当前工作目录里的 handoff.md，再简短告诉我你从中了解到什么，然后接着做。" {
		t.Fatal(start)
	}
	r.started(start, "claude:pending-new")
	r.phase(t, headlessTestSucceeded)
	newSession := headlessOld("claude", "claude:new", ledgerIdle)
	newSession.RenamedFrom = "claude:pending-new"
	r.runtimeReport(t, newSession)
	waitFor(t, "replacement relinked after rename", func() bool {
		got := r.summary().GetHeadlessMove().GetReplacement()
		return got.GetSessionId() == "claude:new" &&
			proto.Equal(r.fleet.session(sessionKey(got)).GetHeadlessMove().GetMovedFrom(), r.ref)
	})
}

func TestHeadlessMoveHandoffSendRechecksIdle(t *testing.T) {
	r := newHeadlessRig(t, headlessOld("claude", "claude:old", headlessTestWorking))
	_, err := r.sendSessionMessage(&pb.SendMessage{Session: r.ref, Text: "write the handoff", Delivery: "now_if_idle"}, true)
	if code(err) != protocol.CodeRefused {
		t.Fatalf("handoff reached a busy terminal: %v", err)
	}
	select {
	case got := <-r.d.sends:
		t.Fatalf("unexpected send: %v", got)
	default:
	}
}

func TestHeadlessMoveReadsCompactionFromTranscript(t *testing.T) {
	r := newHeadlessRig(t, headlessOld("codex", "codex:old", ledgerIdle))
	var prev string
	for _, stage := range []struct {
		cursor     string
		compacting bool
	}{{"1", true}, {"2", false}} {
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: r.ref.EnvId, SessionId: r.ref.SessionId, History: "test", PrevCursor: prev, Cursor: stage.cursor,
			Meta: &pb.SessionMeta{SandboxMode: "read-only", HasCompacting: true, Compacting: stage.compacting},
		}}})
		select {
		case ack := <-r.d.acks:
			if ack.Resync {
				t.Fatal(ack)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing metadata acknowledgement")
		}
		s := r.summary()
		if s.Compacting != stage.compacting || s.SandboxMode != "read-only" {
			t.Fatal(s)
		}
		prev = stage.cursor
	}
}

func TestHeadlessMoveBusyInterruptAndCancel(t *testing.T) {
	for _, action := range []string{"idle", "interrupt", "cancel", "old stopped"} {
		t.Run(action, func(t *testing.T) {
			old := headlessOld("claude", "claude:old", headlessTestWorking)
			r := newHeadlessRig(t, old)
			r.begin(t, false)
			r.validate(t, "claude:old")
			r.ok()
			r.quiet(t)
			if _, err := r.owner.call(t, moveHeadlessRequest(r.ref, false, false)); code(err) != "conflict" {
				t.Fatalf("second move: %v", err)
			}
			switch action {
			case "interrupt":
				r.begin(t, true)
				if got := r.next(t).GetInterrupt(); !proto.Equal(got.GetSession(), r.ref) {
					t.Fatal(got)
				}
				r.ok()
			case "cancel":
				callLedger(t, r.owner, moveHeadlessRequest(r.ref, false, true))
				if got := r.phase(t, 0); got.GetTargetEnvId() != "runtime" {
					t.Fatal(got)
				}
				r.quiet(t)
				return
			case "old stopped":
				r.d.send(t, sessionsReport())
				if got := r.phase(t, headlessTestFailed); got.Problem != "old_changed" || got.OldRunning {
					t.Fatal(got)
				}
				r.quiet(t)
				return
			}
			idle := proto.CloneOf(r.old)
			idle.HostStatus = ledgerIdle
			if action == "idle" {
				idle.Settings.HasCompacting, idle.Settings.Compacting = true, true
				r.d.send(t, sessionsReport(idle))
				waitFor(t, "idle report still compacting", func() bool { return r.summary().GetCompacting() })
				r.quiet(t)
				idle.Settings.Compacting = false
			}
			r.d.send(t, sessionsReport(idle))
			r.endAndStop(t)
			start := r.next(t).GetStartSession()
			r.started(start, "claude:old")
			got := r.phase(t, headlessTestSucceeded)
			if got.Interrupt != (action == "interrupt") {
				t.Fatal(got)
			}
		})
	}
}

func TestHeadlessMoveFailures(t *testing.T) {
	for _, tc := range []struct {
		problem string
		status  pb.HostStatus
		agent   string
	}{
		{"target_unavailable", ledgerIdle, "claude"},
		{"old_busy", headlessTestWorking, "claude"},
		{"handoff_failed", ledgerIdle, "pi"},
		{"end_failed", ledgerIdle, "claude"},
		{"end_unconfirmed", ledgerIdle, "claude"},
		{"start_failed", ledgerIdle, "claude"},
	} {
		t.Run(tc.problem, func(t *testing.T) {
			r := newHeadlessRig(t, headlessOld(tc.agent, tc.agent+":old", tc.status))
			setHeadlessTestWaits(r.Hub)
			r.begin(t, tc.problem == "old_busy")
			resume := r.old.SessionId
			if tc.agent == "pi" {
				resume = ""
			}
			r.validate(t, resume)
			denied := protocol.Errorf(protocol.CodeRefused, "machine refused")
			if tc.problem == "target_unavailable" {
				r.replies <- headlessReply{err: denied}
			} else {
				r.ok()
			}
			switch tc.problem {
			case "old_busy":
				if r.next(t).GetInterrupt() == nil {
					t.Fatal("initial interrupt missing")
				}
				r.ok()
			case "handoff_failed":
				select {
				case <-r.d.sends:
				case <-time.After(3 * time.Second):
					t.Fatal("handoff was not attempted")
				}
			case "end_failed", "end_unconfirmed":
				if r.next(t).GetEndSession() == nil {
					t.Fatal("missing end")
				}
				if tc.problem == "end_failed" {
					r.replies <- headlessReply{err: denied}
				} else {
					r.ok()
				}
			case "start_failed":
				r.endAndStop(t)
				if start := r.next(t).GetStartSession(); start.GetEnvId() != "runtime" {
					t.Fatal(start)
				}
				r.replies <- headlessReply{err: denied}
				restore := r.next(t).GetStartSession()
				if restore.GetEnvId() != "native" || restore.GetLauncher() != r.old.Launcher ||
					restore.GetResumeAgentSessionId() != r.old.SessionId || restore.GetCwd() != r.old.Cwd ||
					restore.GetWorkspace() != r.old.WorkspaceName {
					t.Fatal(restore)
				}
				r.started(restore, r.old.SessionId)
			}
			got := r.phase(t, headlessTestFailed)
			if got.Problem != tc.problem || !got.OldRunning || got.TargetEnvId != "runtime" ||
				(tc.problem == "handoff_failed" && !got.HandoffUnconfirmed) {
				t.Fatal(got)
			}
			if (tc.problem == "target_unavailable" || tc.problem == "end_failed" || tc.problem == "start_failed") &&
				got.Detail != "machine refused" {
				t.Fatalf("machine detail lost: %v", got)
			}
			r.quiet(t)
		})
	}
}

func setHeadlessTestWaits(h *Hub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.headlessWaits = headlessMoveWaits{idle: 120 * time.Millisecond, handoff: 120 * time.Millisecond, end: 120 * time.Millisecond}
}

func TestHeadlessMoveUnknownReconciles(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "pi"} {
		t.Run(agent, func(t *testing.T) {
			old := headlessOld(agent, agent+":old", ledgerIdle)
			if agent == "claude" {
				old.SessionId, old.AgentSessionId = "claude:"+headlessTestClaudeID, headlessTestClaudeID
			}
			r := newHeadlessRig(t, old)
			newID, resume := r.old.SessionId, r.old.SessionId
			if agent == "pi" {
				newID, resume = "pi:new", ""
				alreadyRunning := headlessOld(agent, "pi:existing", ledgerIdle)
				r.runtimeReport(t, alreadyRunning)
				waitFor(t, "preexisting runtime session", func() bool {
					return r.fleet.session(r.dev.ID+"/runtime/"+alreadyRunning.SessionId) != nil
				})
			}
			r.begin(t, false)
			r.validate(t, resume)
			r.ok()
			if agent == "pi" {
				select {
				case prompt := <-r.d.sends:
					reportItems(r.d, t, r.old.SessionId, "", "1", aTurn(prompt.Text, "交接写好了"))
				case <-time.After(3 * time.Second):
					t.Fatal("missing handoff")
				}
			}
			r.endAndStop(t)
			if got := r.next(t).GetStartSession(); got.GetEnvId() != "runtime" {
				t.Fatal(got)
			}
			// Simulate a hub dying after sending StartSession and before
			// receiving its reply. The replacement reports to the new hub.
			loaded := reloadHub(t, r.store)
			after := &headlessRig{testHub: &testHub{Hub: loaded, store: loaded.store, dev: r.dev, fleet: newMirror()}, ref: r.ref}
			if err := loaded.subscribeFleet(after.fleet, 0); err != nil {
				t.Fatal(err)
			}
			after.d = after.connectWith(t, func(m *pb.DaemonHello) {
				m.Envs[1].Caps = []string{protocol.CapHeadlessMove}
			})
			after.phase(t, headlessTestUnknown)
			r.replies <- headlessReply{err: &protocol.Error{Msg: &pb.Error{Code: protocol.CodeDisconnected, InFlight: true}}}
			if got := r.phase(t, headlessTestUnknown); got.Problem != "start_unknown" || got.TargetEnvId != "" {
				t.Fatal(got)
			}
			r.clock.add(time.Second)
			if agent == "pi" {
				alreadyRunning := headlessOld(agent, "pi:existing", headlessTestWorking)
				r.runtimeReport(t, alreadyRunning)
				after.runtimeReport(t, alreadyRunning)
				r.quiet(t)
				r.phase(t, headlessTestUnknown)
				after.phase(t, headlessTestUnknown)
			}
			r.runtimeReport(t, headlessOld(agent, newID, ledgerIdle))
			after.runtimeReport(t, headlessOld(agent, newID, ledgerIdle))
			r.replacement(t, newID)
			after.replacement(t, newID)
			r.quiet(t)
		})
	}
}

func TestHeadlessMoveRestartRecovery(t *testing.T) {
	h := newTestHub(t)
	for _, phase := range []pb.HeadlessMovePhase{headlessTestWaiting, headlessTestHandoff, headlessTestEnding, headlessTestStarting} {
		ref := &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: phase.String()}
		h.mu.Lock()
		s := h.sessionLocked(ref).sum
		s.HostStatus = ledgerIdle
		s.HeadlessMove = &pb.HeadlessMove{Phase: phase, TargetEnvId: "runtime"}
		if phase == headlessTestStarting {
			s.HostStatus = headlessTestStopped
		}
		h.publishLocked([]proto.Message{s}, nil)
		h.mu.Unlock()
	}
	reloaded := reloadHub(t, h.store)
	for _, phase := range []pb.HeadlessMovePhase{headlessTestWaiting, headlessTestHandoff, headlessTestEnding, headlessTestStarting} {
		got := reloaded.sessions[h.skey(phase.String())].sum.GetHeadlessMove()
		if got.TargetEnvId != "" {
			t.Fatal(got)
		}
		if phase == headlessTestStarting {
			if got.Phase != headlessTestUnknown || got.Problem != "start_unknown" {
				t.Fatal(got)
			}
		} else if got.Phase != headlessTestFailed || got.Problem != "hub_restarted" || !got.OldRunning {
			t.Fatal(got)
		}
	}
}

func TestHeadlessMoveCarriesIdentity(t *testing.T) {
	for _, role := range []pb.SessionRole{pb.SessionRole_SESSION_ROLE_KEEPER, pb.SessionRole_SESSION_ROLE_LEADER} {
		t.Run(role.String(), func(t *testing.T) {
			r := newHeadlessRig(t, headlessOld("claude", "claude:old", ledgerIdle))
			p := seedProject(t, r.testHub, "native", r.old.Cwd, "")
			r.mu.Lock()
			s := r.sessions[sessionKey(r.ref)].sum
			s.ProjectId = p.Id
			s.Role, s.Title, s.TitleByUser, s.Muted = role, "My title", true, true
			s.Emoji, s.EmojiByUser, s.TakenOver, s.ArchivedAtMs = "K", true, true, 1
			s.Draft = &pb.Draft{Text: "draft in progress", EditedAtMs: 1}
			if role == pb.SessionRole_SESSION_ROLE_LEADER {
				s.Parent = splitKey(r.skey("claude:keeper"))
				if err := r.createTaskLocked(s, "Ship the fix"); err != nil {
					r.mu.Unlock()
					t.Fatal(err)
				}
			}
			parent := cloneRef(s.Parent)
			child := r.sessionLocked(splitKey(r.skey("claude:child"))).sum
			child.Parent, child.Role, child.HostStatus = r.ref, below(role), ledgerIdle
			card := &pb.Interaction{Id: "child-card", Session: child.Ref, HandledBy: r.ref,
				State: pb.InteractionState_INTERACTION_STATE_PENDING}
			r.ixs[card.Id] = &interaction{ix: card}
			r.publishLocked([]proto.Message{s, child, card}, nil)
			r.mu.Unlock()
			r.begin(t, false)
			if got := r.validate(t, r.old.SessionId); got.Role != role {
				t.Fatal(got)
			}
			r.ok()
			end := r.next(t).GetEndSession()
			if end == nil {
				t.Fatal("missing end")
			}
			r.ok()
			stopped := proto.CloneOf(r.old)
			stopped.HostStatus = headlessTestStopped
			childReport := headlessOld("claude", "claude:child", ledgerIdle)
			r.d.send(t, sessionsReport(stopped, childReport))
			start := r.next(t).GetStartSession()
			title := keeperTitle
			if role == pb.SessionRole_SESSION_ROLE_LEADER {
				title = clipTitle(r.old.TabName, teamTitleMax)
			}
			if start.GetRole() != role || start.TaskTitle != title {
				t.Fatal(start)
			}
			if _, err := r.owner.call(t, moveHeadlessRequest(r.ref, false, true)); code(err) != "conflict" {
				t.Fatalf("cancel after ending: %v", err)
			}
			if _, err := r.owner.call(t, startEnvelopeForHeadlessTest(&pb.StartSession{
				MachineId: r.dev.ID, EnvId: "native", ResumeAgentSessionId: r.old.SessionId,
			})); code(err) != "conflict" {
				t.Fatalf("duplicate resume while moving: %v", err)
			}
			if role == pb.SessionRole_SESSION_ROLE_KEEPER {
				if _, err := r.askKeeper(&pb.AskKeeper{ProjectId: p.Id, Text: "continue"}); code(err) != "conflict" {
					t.Fatalf("AskKeeper opened a duplicate during the move: %v", err)
				}
			}
			r.started(start, r.old.SessionId)
			ref := r.phase(t, headlessTestSucceeded).Replacement
			r.mu.Lock()
			got := proto.CloneOf(r.sessions[sessionKey(ref)].sum)
			r.mu.Unlock()
			if got.Role != role || !proto.Equal(got.Parent, parent) || !got.TakenOver || got.ProjectId != p.Id ||
				got.Title != "My title" || !got.TitleByUser || !got.Muted || got.Emoji != "K" || !got.EmojiByUser ||
				got.ArchivedAtMs != 0 || got.GetDraft().GetText() != "draft in progress" ||
				!proto.Equal(r.fleet.session(r.skey("claude:child")).Parent, ref) ||
				!proto.Equal(r.fleet.ix("child-card").HandledBy, ref) {
				t.Fatal(got)
			}
			if role == pb.SessionRole_SESSION_ROLE_LEADER {
				r.mu.Lock()
				task := proto.CloneOf(r.findTaskLocked(sessionKey(ref)))
				r.mu.Unlock()
				if task.GetGoal() != "Ship the fix" || task.GetState() != pb.TaskState_TASK_STATE_PLANNING {
					t.Fatalf("task was not moved intact: %v", task)
				}
			} else {
				reply, err := r.askKeeper(&pb.AskKeeper{ProjectId: p.Id, Text: "continue"})
				if err != nil || reply.GetStarted() || !proto.Equal(reply.GetKeeper().GetRef(), ref) {
					t.Fatalf("AskKeeper did not find replacement: %v %v", reply, err)
				}
			}
		})
	}
}

func startEnvelopeForHeadlessTest(m *pb.StartSession) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}}
}
