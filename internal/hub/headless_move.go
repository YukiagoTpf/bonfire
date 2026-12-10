package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	moveWaiting   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_WAITING
	moveHandoff   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_HANDOFF
	moveEnding    = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_ENDING
	moveStarting  = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_STARTING
	moveSucceeded = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_SUCCEEDED
	moveFailed    = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_FAILED
	moveUnknown   = pb.HeadlessMovePhase_HEADLESS_MOVE_PHASE_UNKNOWN

	moveResume = pb.HeadlessMoveMethod_HEADLESS_MOVE_METHOD_RESUME
	moveByNote = pb.HeadlessMoveMethod_HEADLESS_MOVE_METHOD_HANDOFF

	moveWritePrompt = "这个会话要从终端切到无头运行时。请在当前工作目录的 handoff.md 里写下你正在做的事、未完的线索和需要记住的事（不要提交进 git，只写到本地，不发送给项目或第三方）。写好后回复「交接写好了」。"
	moveReadPrompt  = "你接替了这个会话里之前在终端跑的 agent，现在在无头运行时里。请先读当前工作目录里的 handoff.md，再简短告诉我你从中了解到什么，然后接着做。"
	moveStartPrefix = "headless_start:"
)

type headlessMoveWaits struct {
	idle, handoff, end time.Duration
}

type headlessMove struct {
	cancel    context.CancelFunc
	interrupt chan struct{}
	daemon    *daemonConn
	restore   *pb.StartSession
}

// Stored with STARTING so reconciliation after restart uses the exact
// target and conversation. Known excludes sessions already seen before the
// start was sent, even if a later report makes one of them look new.
type headlessStart struct {
	Env, Agent, Dir, ResumeID string
	Known                     map[string]bool `json:",omitempty"`
}

func moveInProgress(m *pb.HeadlessMove) bool {
	phase := m.GetPhase()
	return phase >= moveWaiting && phase <= moveStarting || phase == moveUnknown
}

func headlessNativeID(s *session) string {
	agent := s.sum.Agent
	if !validID(agent) {
		return ""
	}
	for _, id := range []string{s.agentSessionID, s.sum.Ref.SessionId} {
		id = strings.TrimPrefix(id, agent+":")
		if validID(id) && !strings.HasPrefix(id, "pane:") && !strings.HasPrefix(id, "pane-") &&
			!strings.HasPrefix(id, "pending-") && validID(agent+":"+id) {
			return agent + ":" + id
		}
	}
	return ""
}

func (h *Hub) headlessOfferLocked(s *session) (string, pb.HeadlessMoveMethod) {
	sum, ref := s.sum, s.sum.Ref
	machine, env := ref.MachineId, ref.EnvId
	source := h.envs[machine+"/"+env].GetHostKind()
	d := h.daemons[machine]
	if d == nil || d.link != nil || !h.envOnlineLocked(machine, env) || source != "" && source != herdrHostKind ||
		sum.HostStatus == pb.HostStatus_HOST_STATUS_UNSPECIFIED || sum.HostStatus == pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED || !running(sum) || sum.ContinuedBy != "" ||
		sum.Role == fireKeeperRole || s.teamHint == fireKeeperRole ||
		moveInProgress(sum.HeadlessMove) || sum.GetHeadlessMove().GetPhase() == moveSucceeded {
		return "", 0
	}
	target := h.runtimeEnvLocked(machine, h.filesEnvLocked(machine, env))
	if !h.envOnlineLocked(machine, target) || !protocol.HasCap(h.envs[machine+"/"+target].GetCaps(), protocol.CapHeadlessMove) {
		return "", 0
	}
	if (sum.Agent == "claude" || sum.Agent == "codex") && headlessNativeID(s) != "" {
		return target, moveResume
	}
	return target, moveByNote
}

func (h *Hub) refreshHeadlessOfferLocked(s *session) bool {
	target, method := h.headlessOfferLocked(s)
	status := s.sum.HeadlessMove
	if status.GetTargetEnvId() == target && status.GetOfferMethod() == method {
		return false
	}
	if status == nil {
		status = &pb.HeadlessMove{}
	}
	status.TargetEnvId, status.OfferMethod = target, method
	if proto.Equal(status, &pb.HeadlessMove{}) {
		status = nil
	}
	s.sum.HeadlessMove = status
	return true
}

func (h *Hub) refreshSessionEnvironmentLocked(s *session) bool {
	changed := h.refreshHeadlessOfferLocked(s)
	if state := h.stateLocked(s.sum); state != s.sum.State {
		s.sum.State = state
		return true
	}
	return changed
}

func (h *Hub) resumingMovingSessionLocked(m *pb.StartSession) bool {
	if m.ResumeAgentSessionId == "" {
		return false
	}
	files := h.filesEnvLocked(m.MachineId, m.EnvId)
	for _, key := range h.sessionsOfLocked(m.MachineId + "/") {
		s := h.sessions[key]
		if !moveInProgress(s.sum.HeadlessMove) || h.filesEnvLocked(m.MachineId, s.sum.Ref.EnvId) != files {
			continue
		}
		id := headlessNativeID(s)
		if s.headlessStart != nil && s.headlessStart.ResumeID != "" {
			id = s.headlessStart.ResumeID
		}
		if m.ResumeAgentSessionId == s.sum.Ref.SessionId || id != "" &&
			(m.ResumeAgentSessionId == id || m.ResumeAgentSessionId == strings.TrimPrefix(id, s.sum.Agent+":")) {
			return true
		}
	}
	return false
}

func (h *Hub) movingKeeperLocked(m *pb.StartSession) bool {
	files, project := h.filesEnvLocked(m.MachineId, m.EnvId), h.deepestLocked(m.MachineId, m.EnvId, m.Cwd)
	for _, key := range h.sessionsOfLocked(m.MachineId + "/") {
		s := h.sessions[key].sum
		if s.Role == pb.SessionRole_SESSION_ROLE_KEEPER && s.ProjectId == project &&
			h.filesEnvLocked(m.MachineId, s.Ref.EnvId) == files && moveInProgress(s.HeadlessMove) {
			return true
		}
	}
	return false
}

func (h *Hub) moveToHeadless(m *pb.MoveToHeadless) error {
	ref := m.GetSession()
	if !validID(ref.GetMachineId()) || !validID(ref.GetEnvId()) || !validID(ref.GetSessionId()) {
		return invalidf("invalid session")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	key := sessionKey(ref)
	s := h.sessions[key]
	if s == nil {
		return invalidf("this session cannot move to headless")
	}
	status := s.sum.GetHeadlessMove()
	if op := h.headlessMoves[key]; op != nil && status.GetPhase() == moveWaiting {
		switch {
		case m.Cancel:
			if err := h.saveHeadlessMoveLocked(s, &pb.HeadlessMove{}, nil); err != nil {
				return err
			}
			delete(h.headlessMoves, key)
			op.cancel()
			return nil
		case m.Interrupt:
			if !status.Interrupt {
				next := proto.CloneOf(status)
				next.Interrupt = true
				if err := h.saveHeadlessMoveLocked(s, next, nil); err != nil {
					return err
				}
			}
			select {
			case op.interrupt <- struct{}{}:
			default:
			}
			return nil
		}
	}
	if moveInProgress(status) || h.headlessMoves[key] != nil || m.Cancel && status.GetPhase() != 0 {
		return protocol.Errorf("conflict", "this session is already moving or can no longer be cancelled")
	}
	target, method := h.headlessOfferLocked(s)
	if target == "" || m.Cancel {
		return invalidf("this session cannot move to headless")
	}
	old := s.sum
	restore := &pb.StartSession{
		MachineId: ref.MachineId, EnvId: ref.EnvId, Cwd: old.Cwd, Launcher: old.Launcher,
		Model: old.Model, Effort: old.Effort, PermissionMode: old.PermissionMode, SandboxMode: old.SandboxMode,
		Workspace: old.WorkspaceName, ResumeAgentSessionId: headlessNativeID(s),
	}
	h.sessionStartPlaceLocked(restore, old)
	start := proto.CloneOf(restore)
	start.EnvId, start.Agent, start.ParentPaneId = target, old.Agent, ""
	if method != moveResume {
		start.ResumeAgentSessionId = ""
	}
	next := &pb.HeadlessMove{Phase: moveWaiting, Interrupt: m.Interrupt, StartedAtMs: h.now().UnixMilli()}
	if err := h.saveHeadlessMoveLocked(s, next, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &headlessMove{cancel: cancel, interrupt: make(chan struct{}, 1), daemon: h.daemons[ref.MachineId], restore: restore}
	if m.Interrupt {
		op.interrupt <- struct{}{}
	}
	h.headlessMoves[key] = op
	waits := h.headlessWaits
	h.serving.Add(1)
	go func() {
		defer h.serving.Done()
		defer cancel()
		h.runHeadlessMove(ctx, cloneRef(ref), op, start, method, waits)
		h.mu.Lock()
		if h.headlessMoves[key] == op {
			delete(h.headlessMoves, key)
		}
		h.mu.Unlock()
	}()
	return nil
}

func (h *Hub) saveHeadlessMoveLocked(s *session, next *pb.HeadlessMove, write func(*sql.Tx) error) error {
	before, rev := s.sum.HeadlessMove, s.sum.Rev
	next.TargetEnvId, next.OfferMethod = "", 0
	if next.Phase != 0 {
		next.UpdatedAtMs = h.now().UnixMilli()
	}
	s.sum.HeadlessMove = next
	h.refreshHeadlessOfferLocked(s)
	if proto.Equal(s.sum.HeadlessMove, &pb.HeadlessMove{}) {
		s.sum.HeadlessMove = nil
	}
	if err := h.publishWithLocked([]proto.Message{s.sum}, nil, write); err != nil {
		s.sum.HeadlessMove, s.sum.Rev = before, rev
		return err
	}
	if before.GetPhase() != next.Phase {
		h.logHeadlessPhase(s)
	}
	return nil
}

func (h *Hub) logHeadlessPhase(s *session) {
	m := s.sum.HeadlessMove
	h.log.Info("headless move phase", "session", sessionKey(s.sum.Ref), "phase", m.GetPhase(),
		"method", m.GetMethod(), "problem", m.GetProblem())
}

func (h *Hub) currentHeadlessMoveLocked(ref *pb.SessionRef, op *headlessMove) *session {
	key := sessionKey(ref)
	if h.headlessMoves[key] != op {
		return nil
	}
	return h.sessions[key]
}

func (op *headlessMove) call(ctx context.Context, req *pb.Envelope, timeout time.Duration) (*pb.Envelope, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return op.daemon.callCtx(ctx, req)
}

func (op *headlessMove) validate(ctx context.Context, start *pb.StartSession) error {
	check := proto.CloneOf(start)
	check.ValidateHeadlessMove = true
	check.Workspace, check.TaskTitle = "", ""
	reply, err := op.call(ctx, startEnvelope(check), callTimeout)
	if err == nil && reply.GetOk() == nil {
		err = errors.New("the machine did not confirm preflight")
	}
	return err
}

func startEnvelope(m *pb.StartSession) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}}
}

func (h *Hub) runHeadlessMove(ctx context.Context, ref *pb.SessionRef, op *headlessMove, start *pb.StartSession, method pb.HeadlessMoveMethod, waits headlessMoveWaits) {
	err := op.validate(ctx, start)
	if protocol.CodeOf(err) == protocol.CodeNotFound && method == moveResume && ctx.Err() == nil {
		method, start.ResumeAgentSessionId = moveByNote, ""
		err = op.validate(ctx, start)
	}
	if err != nil {
		h.failHeadlessMove(ref, op, method, "target_unavailable", err)
		return
	}
	if !h.setHeadlessMoveMethod(ref, op, method) {
		return
	}
	if problem := h.waitHeadlessReady(ctx, ref, op, start, waits.idle); problem != "" {
		h.failHeadlessMove(ref, op, method, problem, nil)
		return
	}
	if method == moveByNote {
		if !h.advanceHeadlessMove(ref, op, moveHandoff, method, start) {
			return
		}
		if _, confirmed := h.writeSessionHandoff(ref, moveWritePrompt, waits.handoff); !confirmed {
			h.failHeadlessMove(ref, op, method, "handoff_failed", nil)
			return
		}
		start.Prompt = moveReadPrompt
	}
	if !h.advanceHeadlessMove(ref, op, moveEnding, method, start) {
		return
	}
	end := &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, ClosePane: true}}}
	reply, err := op.call(ctx, end, callTimeout)
	if err != nil || reply.GetOk() == nil {
		h.failHeadlessMove(ref, op, method, "end_failed", err)
		return
	}
	stopped := func(old *session) bool { return !running(old.sum) }
	if !h.waitSession(ref, waits.end, stopped) {
		h.failHeadlessMove(ref, op, method, "end_unconfirmed", nil)
		return
	}
	if !h.advanceHeadlessMove(ref, op, moveStarting, method, start) {
		return
	}
	reply, err = op.call(ctx, startEnvelope(start), startTimeout)
	got := reply.GetSessionSummary()
	if err == nil && validID(got.GetRef().GetSessionId()) {
		h.finishHeadlessStart(ref, op, start, got)
		return
	}
	var pe *protocol.Error
	if errors.As(err, &pe) && !pe.Msg.GetInFlight() && pe.Code() != protocol.CodeDisconnected {
		h.restoreHeadlessSource(ctx, ref, op, method, err)
		return
	}
	h.failHeadlessMove(ref, op, method, "start_unknown", err)
}

func (h *Hub) setHeadlessMoveMethod(ref *pb.SessionRef, op *headlessMove, method pb.HeadlessMoveMethod) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.currentHeadlessMoveLocked(ref, op)
	if old == nil {
		return false
	}
	next := proto.CloneOf(old.sum.HeadlessMove)
	next.Method = method
	if err := h.saveHeadlessMoveLocked(old, next, nil); err != nil {
		h.log.Error("writing headless move method failed", "err", err)
		return false
	}
	return true
}

func (h *Hub) waitHeadlessReady(ctx context.Context, ref *pb.SessionRef, op *headlessMove, start *pb.StartSession, timeout time.Duration) string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// A send accepted before WAITING may still be typing into the terminal.
	if lock := h.sendLock(sessionKey(ref)); lock != nil {
		lock.Lock()
		lock.Unlock()
	}
	for {
		h.mu.Lock()
		old := h.currentHeadlessMoveLocked(ref, op)
		changed := h.team.changed
		same := old != nil && running(old.sum) && old.sum.ContinuedBy == "" &&
			old.sum.Agent == start.Agent && old.sum.Cwd == start.Cwd
		ready := same && canSwapHandoff(old.sum)
		h.mu.Unlock()
		if !same {
			return "old_changed"
		}
		if ready {
			return ""
		}
		select {
		case <-ctx.Done():
			return "old_busy"
		case <-changed:
		case <-op.interrupt:
			_, _ = op.call(ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}}, callTimeout)
		}
	}
}

func (h *Hub) advanceHeadlessMove(ref *pb.SessionRef, op *headlessMove, phase pb.HeadlessMovePhase, method pb.HeadlessMoveMethod, start *pb.StartSession) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.currentHeadlessMoveLocked(ref, op)
	if old == nil {
		return false
	}
	next := proto.CloneOf(old.sum.HeadlessMove)
	next.Phase, next.Method = phase, method
	if old.sum.ContinuedBy != "" || running(old.sum) == (phase == moveStarting) ||
		old.sum.Agent != start.Agent || old.sum.Cwd != start.Cwd {
		h.failHeadlessMoveLocked(old, method, "old_changed", nil, running(old.sum))
		return false
	}
	if phase != moveStarting && !canSwapHandoff(old.sum) {
		h.failHeadlessMoveLocked(old, method, "old_busy", nil, true)
		return false
	}
	target := h.envs[ref.MachineId+"/"+start.EnvId]
	sameFiles := h.filesEnvLocked(ref.MachineId, ref.EnvId) == h.filesEnvLocked(ref.MachineId, start.EnvId)
	if h.daemons[ref.MachineId] != op.daemon || !h.envOnlineLocked(ref.MachineId, start.EnvId) ||
		target.GetHostKind() != runtimeHostKind || !sameFiles || !protocol.HasCap(target.GetCaps(), protocol.CapHeadlessMove) {
		h.failHeadlessMoveLocked(old, method, "target_unavailable", nil, running(old.sum))
		return false
	}
	var plan *headlessStart
	var write func(*sql.Tx) error
	if phase == moveStarting {
		plan = h.headlessStartLocked(start)
		data, err := json.Marshal(plan)
		if err != nil {
			h.log.Error("encoding headless move target failed", "err", err)
			return false
		}
		write = func(tx *sql.Tx) error {
			_, err := tx.Exec("INSERT INTO meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
				moveStartPrefix+sessionKey(ref), string(data))
			return err
		}
	}
	if err := h.saveHeadlessMoveLocked(old, next, write); err != nil {
		h.log.Error("writing headless move status failed", "err", err)
		return false
	}
	old.headlessStart = plan
	return true
}

func (h *Hub) headlessStartLocked(start *pb.StartSession) *headlessStart {
	p := &headlessStart{Env: start.EnvId, Agent: start.Agent, Dir: directoryPath(start.Cwd), ResumeID: start.ResumeAgentSessionId}
	if p.ResumeID == "" {
		p.Known = map[string]bool{}
		for _, key := range h.sessionsOfLocked(start.MachineId + "/" + start.EnvId + "/") {
			s := h.sessions[key].sum
			if s.Agent == p.Agent || s.Agent == "" {
				p.Known[s.Ref.SessionId] = true
			}
		}
	}
	return p
}

func (h *Hub) failHeadlessMove(ref *pb.SessionRef, op *headlessMove, method pb.HeadlessMoveMethod, problem string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := h.currentHeadlessMoveLocked(ref, op); old != nil {
		h.failHeadlessMoveLocked(old, method, problem, err, running(old.sum))
	}
}

func (h *Hub) failHeadlessMoveLocked(old *session, method pb.HeadlessMoveMethod, problem string, err error, oldRunning bool) {
	next := proto.CloneOf(old.sum.HeadlessMove)
	next.Phase, next.Method, next.Problem = moveFailed, method, problem
	next.Detail, next.OldRunning = headlessDetail(err), oldRunning
	next.HandoffUnconfirmed = problem == "handoff_failed"
	var write func(*sql.Tx) error
	if problem == "start_unknown" {
		next.Phase, next.OldRunning = moveUnknown, false
	} else if old.headlessStart != nil {
		write = clearHeadlessStart(old.sum.Ref)
	}
	if err := h.saveHeadlessMoveLocked(old, next, write); err != nil {
		h.log.Error("writing headless move failure failed", "err", err)
		return
	}
	delete(h.headlessMoves, sessionKey(old.sum.Ref))
	if next.Phase == moveUnknown {
		if plan := old.headlessStart; plan != nil {
			h.reconcileHeadlessMovesLocked(old.sum.Ref.MachineId, plan.Env)
		}
	} else {
		old.headlessStart = nil
		h.taskAfterReportLocked(old.sum)
	}
}

func headlessDetail(err error) string {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return pe.Msg.GetMessage()
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func clearHeadlessStart(ref *pb.SessionRef) func(*sql.Tx) error {
	return func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM meta WHERE key = ?", moveStartPrefix+sessionKey(ref))
		return err
	}
}

func (h *Hub) restoreHeadlessSource(ctx context.Context, ref *pb.SessionRef, op *headlessMove, method pb.HeadlessMoveMethod, startErr error) {
	var got *pb.SessionSummary
	if op.restore.ResumeAgentSessionId != "" {
		if reply, err := op.call(ctx, startEnvelope(op.restore), startTimeout); err == nil {
			got = reply.GetSessionSummary()
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.currentHeadlessMoveLocked(ref, op)
	if old == nil {
		return
	}
	restored := running(old.sum)
	if validID(got.GetRef().GetSessionId()) && running(got) {
		s := h.recordHeadlessStartLocked(op.restore, got)
		if !running(s.sum) {
			s.sum.HostStatus, s.teamStarted = got.HostStatus, h.now()
			s.sum.State = h.stateLocked(s.sum)
		}
		restored = true
		if s != old {
			s.sum.Role, s.sum.Parent = old.sum.Role, cloneRef(old.sum.Parent)
			carryHeadlessPreferences(old.sum, s.sum)
			changes := h.teamCarryLocked(old.sum, s.sum)
			if s.sum.Role == pb.SessionRole_SESSION_ROLE_LEADER {
				h.moveTaskLocked(sessionKey(old.sum.Ref), sessionKey(s.sum.Ref))
			}
			h.publishLocked(append(changes, s.sum), nil)
		}
	}
	h.failHeadlessMoveLocked(old, method, "start_failed", startErr, restored)
}

func (h *Hub) recordHeadlessStartLocked(m *pb.StartSession, got *pb.SessionSummary) *session {
	ref := &pb.SessionRef{MachineId: m.MachineId, EnvId: m.EnvId, SessionId: got.Ref.SessionId}
	s := h.sessions[sessionKey(ref)]
	if s == nil && strings.Contains(ref.SessionId, ":pending-") {
		for _, key := range h.sessionsOfLocked(ref.MachineId + "/" + ref.EnvId + "/") {
			if candidate := h.sessions[key]; candidate.reportRenamedFrom == ref.SessionId {
				s = candidate
				break
			}
		}
	}
	if s == nil || s.sum.HostStatus == pb.HostStatus_HOST_STATUS_UNSPECIFIED {
		s = h.sessionLocked(ref)
		s.sum = proto.CloneOf(got)
		s.sum.Ref = ref
		s.teamStarted = h.now()
		if s.sum.UpdatedAtMs == 0 {
			s.sum.UpdatedAtMs = h.now().UnixMilli()
		}
	}
	s.sum.Cwd = orElse(s.sum.Cwd, m.Cwd)
	s.sum.Agent = orElse(s.sum.Agent, m.Agent)
	s.sum.ProjectId = h.deepestLocked(ref.MachineId, ref.EnvId, s.sum.Cwd)
	s.sum.State = h.stateLocked(s.sum)
	return s
}

func (h *Hub) finishHeadlessStart(ref *pb.SessionRef, op *headlessMove, start *pb.StartSession, got *pb.SessionSummary) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := h.currentHeadlessMoveLocked(ref, op); old != nil {
		h.completeHeadlessMoveLocked(old, h.recordHeadlessStartLocked(start, got))
	}
}

func carryHeadlessPreferences(old, next *pb.SessionSummary) {
	if old.TitleByUser {
		next.Title, next.TitleByUser = old.Title, true
	}
	if old.EmojiByUser || next.Emoji == "" {
		next.Emoji, next.EmojiByUser, next.AgentEmoji = old.Emoji, old.EmojiByUser, old.AgentEmoji
	}
	if old.Draft.GetEditedAtMs() > next.Draft.GetEditedAtMs() || next.Draft == nil {
		next.Draft = proto.CloneOf(old.Draft)
	}
	next.Muted, next.ArchivedAtMs = old.Muted, 0
	if next.Brief == nil {
		next.Brief = proto.CloneOf(old.Brief)
	}
	if next.Escalation == nil {
		next.Escalation = proto.CloneOf(old.Escalation)
	}
}

func (h *Hub) completeHeadlessMoveLocked(old, next *session) {
	from, to := old.sum, next.sum
	status, previous := proto.CloneOf(from.HeadlessMove), to.HeadlessMove
	status.Phase, status.Problem, status.Detail = moveSucceeded, "", ""
	status.UpdatedAtMs, status.Replacement = h.now().UnixMilli(), cloneRef(to.Ref)
	before := from.HeadlessMove
	from.HeadlessMove, to.HeadlessMove = status, &pb.HeadlessMove{MovedFrom: cloneRef(from.Ref)}
	to.Role, to.Parent = from.Role, cloneRef(from.Parent)
	carryHeadlessPreferences(from, to)
	changed := h.teamCarryLocked(from, to)
	var t *pb.Task
	if from.Role == pb.SessionRole_SESSION_ROLE_LEADER {
		t = h.movedTaskLocked(sessionKey(from.Ref), sessionKey(to.Ref))
	}
	if t != nil {
		changed = append(changed, t)
	}
	if err := h.publishWithLocked(append(changed, from, to), nil, clearHeadlessStart(from.Ref)); err != nil {
		from.HeadlessMove, to.HeadlessMove = before, previous
		for _, obj := range changed {
			switch o := obj.(type) {
			case *pb.SessionSummary:
				o.Parent = cloneRef(from.Ref)
			case *pb.Interaction:
				o.HandledBy = cloneRef(from.Ref)
			}
		}
		h.log.Error("completing headless move failed", "err", err)
		return
	}
	if t != nil {
		h.ledger.retainTask(t)
	}
	old.headlessStart = nil
	delete(h.headlessMoves, sessionKey(from.Ref))
	h.logHeadlessPhase(old)
}

func (h *Hub) relinkHeadlessMoveLocked(old, next *pb.SessionSummary) []proto.Message {
	movedFrom := old.GetHeadlessMove().GetMovedFrom()
	if movedFrom == nil {
		return nil
	}
	next.HeadlessMove = &pb.HeadlessMove{MovedFrom: cloneRef(movedFrom)}
	carryHeadlessPreferences(old, next)
	original := h.sessions[sessionKey(movedFrom)]
	if original == nil || !proto.Equal(original.sum.GetHeadlessMove().GetReplacement(), old.Ref) {
		return nil
	}
	original.sum.HeadlessMove.Replacement = cloneRef(next.Ref)
	return []proto.Message{original.sum}
}

func (h *Hub) reconcileHeadlessMovesLocked(machine, env string) {
	if !h.envOnlineLocked(machine, env) || h.envs[machine+"/"+env].GetHostKind() != runtimeHostKind {
		return
	}
	type lookup struct{ agent, resume, dir string }
	pending := map[lookup]*session{}
	for _, key := range h.sessionsOfLocked(machine + "/") {
		old := h.sessions[key]
		plan := old.headlessStart
		if plan == nil || plan.Env != env || running(old.sum) || !moveInProgress(old.sum.HeadlessMove) {
			continue
		}
		at := lookup{agent: plan.Agent, resume: plan.ResumeID}
		if plan.ResumeID == "" {
			at.dir = plan.Dir
		}
		// When two moves could have created the same session, wait for
		// more evidence instead of assigning a conversation by map order.
		if _, exists := pending[at]; exists {
			pending[at] = nil
		} else {
			pending[at] = old
		}
	}
	if len(pending) == 0 {
		return
	}
	matches := map[*session]*session{}
	for _, key := range h.sessionsOfLocked(machine + "/" + env + "/") {
		candidate := h.sessions[key]
		s := candidate.sum
		if !running(s) || s.HostStatus == pb.HostStatus_HOST_STATUS_UNSPECIFIED || s.GetHeadlessMove().GetMovedFrom() != nil {
			continue
		}
		id := s.Ref.SessionId
		old, exact := pending[lookup{agent: s.Agent, resume: id}]
		if !exact {
			dir := directoryPath(s.Cwd)
			old = pending[lookup{agent: s.Agent, dir: dir}]
			if old == nil || dir == "" || old.headlessStart.Known[id] || old.headlessStart.Known[candidate.reportRenamedFrom] {
				continue
			}
		}
		if old == nil {
			continue
		}
		if _, found := matches[old]; found {
			matches[old] = nil
		} else {
			matches[old] = candidate
		}
	}
	for old, next := range matches {
		if next != nil && old.sum.GetHeadlessMove().GetPhase() == moveUnknown {
			h.completeHeadlessMoveLocked(old, next)
		}
	}
}

func (h *Hub) recoverHeadlessMovesLocked() error {
	for key, s := range h.sessions {
		status := s.sum.GetHeadlessMove()
		switch status.GetPhase() {
		case moveStarting, moveUnknown:
			data, err := h.store.Meta(moveStartPrefix + key)
			if err != nil {
				return err
			}
			if data != "" {
				s.headlessStart = &headlessStart{}
				if err := json.Unmarshal([]byte(data), s.headlessStart); err != nil {
					return err
				}
			}
			if status.Phase == moveStarting {
				next := proto.CloneOf(status)
				next.Phase, next.Problem = moveUnknown, "start_unknown"
				if err := h.saveHeadlessMoveLocked(s, next, nil); err != nil {
					return err
				}
			}
		case moveWaiting, moveHandoff, moveEnding:
			next := proto.CloneOf(status)
			next.Phase, next.Problem, next.OldRunning = moveFailed, "hub_restarted", running(s.sum)
			if err := h.saveHeadlessMoveLocked(s, next, nil); err != nil {
				return err
			}
		default:
			if h.refreshHeadlessOfferLocked(s) {
				if err := h.publishWithLocked([]proto.Message{s.sum}, nil, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
