package hub

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	swapWaiting   = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_WAITING
	swapHandoff   = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_HANDOFF
	swapEnding    = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_ENDING
	swapStarting  = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_STARTING
	swapSucceeded = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_SUCCEEDED
	swapFailed    = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_FAILED
	swapUnknown   = pb.FireKeeperSwapPhase_FIRE_KEEPER_SWAP_PHASE_UNKNOWN

	swapWait      = pb.FireKeeperSwapHandoff_FIRE_KEEPER_SWAP_HANDOFF_WAIT
	swapInterrupt = pb.FireKeeperSwapHandoff_FIRE_KEEPER_SWAP_HANDOFF_INTERRUPT
	swapSkip      = pb.FireKeeperSwapHandoff_FIRE_KEEPER_SWAP_HANDOFF_SKIP

	swapMetaKey        = "fire_keeper_swap"
	swapHandoffTimeout = 5 * time.Minute
	swapEndTimeout     = 30 * time.Second
	swapHandoffPrompt  = "请在当前工作目录的 handoff.md 里写下你正在做的事、未完的线索和需要记住的事。只写到本地，不发送给项目或第三方。写好后回复「交接写好了」。"
	swapFirstPrompt    = "你接替了上一个 Fire Keeper。请先读当前工作目录里已有的笔记和 handoff.md（如果存在），再简短告诉我你从中了解到什么。"
)

func swapActive(s *pb.FireKeeperSwapStatus) bool {
	return s.GetPhase() >= swapWaiting && s.GetPhase() <= swapStarting
}

func swapBlocksStart(s *pb.FireKeeperSwapStatus) bool {
	return swapActive(s) || s.GetPhase() == swapUnknown
}

func (c *clientConn) checkFireKeeperSwap() error {
	if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return forbiddenf("only the owner may replace Fire Keeper")
	}
	if !c.fireKeeperSwap.Load() {
		return protocol.Errorf(protocol.CodeUnsupported, "Fire Keeper swap was not negotiated")
	}
	return nil
}

func swapEvent(s *pb.FireKeeperSwapStatus) *pb.Envelope {
	if s == nil {
		s = &pb.FireKeeperSwapStatus{}
	}
	return &pb.Envelope{Body: &pb.Envelope_FireKeeperSwapStatus{FireKeeperSwapStatus: s}}
}

func (c *clientConn) subscribeFireKeeperSwap() error {
	if err := c.checkFireKeeperSwap(); err != nil {
		return err
	}
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	c.fireKeeperSwapSub = true
	c.push(swapEvent(h.ledger.fireSwap))
	return nil
}

func (h *Hub) saveFireKeeperSwapLocked(s *pb.FireKeeperSwapStatus) error {
	data, err := proto.Marshal(s)
	if err != nil {
		return err
	}
	if err := h.store.SetMeta(swapMetaKey, base64.StdEncoding.EncodeToString(data)); err != nil {
		return err
	}
	h.ledger.fireSwap = proto.CloneOf(s)
	for c := range h.clients {
		if c.fireKeeperSwapSub {
			c.push(swapEvent(h.ledger.fireSwap))
		}
	}
	return nil
}

func (h *Hub) recoverFireKeeperSwapLocked() error {
	value, err := h.store.Meta(swapMetaKey)
	if err != nil || value == "" {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return err
	}
	s := &pb.FireKeeperSwapStatus{}
	if err := proto.Unmarshal(data, s); err != nil {
		return err
	}
	if !swapActive(s) {
		h.ledger.fireSwap = s
		return nil
	}
	if s.Phase == swapStarting {
		s.Phase, s.Problem = swapUnknown, "start_unknown"
	} else {
		s.Phase, s.Problem = swapFailed, "hub_restarted"
	}
	return h.saveFireKeeperSwapLocked(s)
}

func (h *Hub) swapEnvironmentLocked(machine, env string) bool {
	d := h.daemons[machine]
	e := h.envs[machine+"/"+env]
	return d != nil && d.link == nil && h.envOnlineLocked(machine, env) &&
		e.GetHostKind() == runtimeHostKind && protocol.HasCap(e.GetCaps(), protocol.CapFireKeeperSwap) &&
		protocol.HasCap(d.caps, protocol.CapRuntime) && protocol.HasCap(d.caps, protocol.CapLedger)
}

func (h *Hub) beginFireKeeperSwap(m *pb.SwapFireKeeper) error {
	ref := m.GetPrevious()
	if !validID(ref.GetMachineId()) || !validID(ref.GetEnvId()) || !validID(ref.GetSessionId()) ||
		!validID(m.GetMachineId()) || !validID(m.GetEnvId()) || strings.TrimSpace(m.GetLauncher()) == "" ||
		len(m.GetLauncher()) > 256 || m.GetHandoff() < swapWait || m.GetHandoff() > swapSkip {
		return invalidf("invalid Fire Keeper swap")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ledger.fireStarting || swapBlocksStart(h.ledger.fireSwap) {
		return protocol.Errorf("conflict", "Fire Keeper is already starting or being replaced")
	}
	old := h.sessions[sessionKey(ref)]
	if old == nil || old.sum.Role != fireKeeperRole || !running(old.sum) || old.sum.ContinuedBy != "" {
		return protocol.Errorf("conflict", "Fire Keeper changed; check the current conversation")
	}
	for key, s := range h.sessions {
		if key != sessionKey(ref) && s.sum.Role == fireKeeperRole && running(s.sum) && s.sum.ContinuedBy == "" {
			return protocol.Errorf("conflict", "another Fire Keeper is already running")
		}
	}
	if !h.swapEnvironmentLocked(ref.MachineId, ref.EnvId) || !h.swapEnvironmentLocked(m.MachineId, m.EnvId) {
		return invalidf("Fire Keeper needs online environments that support replacement")
	}
	start := &pb.StartSession{
		MachineId: m.MachineId, EnvId: m.EnvId, Launcher: m.Launcher, Role: fireKeeperRole,
	}
	if m.MachineId == ref.MachineId && m.EnvId == ref.EnvId {
		if m.Launcher == old.sum.Launcher {
			return invalidf("choose a different launcher")
		}
		start.Cwd = old.sum.Cwd
	}
	s := &pb.FireKeeperSwapStatus{Request: proto.CloneOf(m), Phase: swapWaiting, PreviousAgent: old.sum.Agent}
	if err := h.saveFireKeeperSwapLocked(s); err != nil {
		return err
	}
	go h.runFireKeeperSwap(s, start, swapHandoffTimeout, swapEndTimeout)
	return nil
}

func (h *Hub) advanceFireKeeperSwap(s *pb.FireKeeperSwapStatus, phase pb.FireKeeperSwapPhase, problem string) bool {
	s.Phase, s.Problem = phase, problem
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.saveFireKeeperSwapLocked(s); err != nil {
		h.log.Error("writing Fire Keeper swap status failed", "err", err)
		return false
	}
	if phase == swapUnknown {
		h.reconcileFireKeeperSwapLocked()
	}
	return true
}

func (h *Hub) runFireKeeperSwap(s *pb.FireKeeperSwapStatus, start *pb.StartSession, handoffTimeout, endTimeout time.Duration) {
	ref := s.Request.Previous
	validate := proto.CloneOf(start)
	validate.ValidateFireKeeperSwap = true
	reply, err := h.forwardRuntime(start.MachineId, start.EnvId, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: validate},
	}, callTimeout)
	if err != nil || reply.GetOk() == nil {
		problem := fireKeeperHostProblem(err)
		if problem == "" {
			problem = "target_unavailable"
		}
		h.advanceFireKeeperSwap(s, swapFailed, problem)
		return
	}

	force := s.Request.Handoff != swapWait
	if s.Request.Handoff != swapSkip {
		if s.Request.Handoff == swapInterrupt && !h.fireKeeperCanHandoff(ref) {
			_, err := h.queueAction(ref, &pb.Envelope{Body: &pb.Envelope_Interrupt{
				Interrupt: &pb.Interrupt{Session: ref},
			}}, callTimeout)
			s.HandoffUnconfirmed = err != nil && !h.fireKeeperCanHandoff(ref)
		}
		if !s.HandoffUnconfirmed {
			ready := h.waitFireKeeper(ref, handoffTimeout, func(old *session) bool {
				return canSwapHandoff(old.sum) || !running(old.sum)
			})
			if !ready && s.Request.Handoff == swapWait {
				h.advanceFireKeeperSwap(s, swapFailed, "old_busy")
				return
			}
			s.HandoffUnconfirmed = !h.fireKeeperCanHandoff(ref)
		}
		if !s.HandoffUnconfirmed {
			if !h.advanceFireKeeperSwap(s, swapHandoff, "") {
				return
			}
			started, confirmed := h.writeFireKeeperHandoff(ref, handoffTimeout)
			s.HandoffUnconfirmed = !confirmed
			force = force || started && !confirmed
		}
	}
	if !h.advanceFireKeeperSwap(s, swapEnding, "") {
		return
	}
	stopped := func(old *session) bool { return !running(old.sum) }
	if !h.waitFireKeeper(ref, 0, stopped) {
		if err := h.endSession(ref, force); err != nil && !h.waitFireKeeper(ref, 0, stopped) {
			h.advanceFireKeeperSwap(s, swapFailed, "end_failed")
			return
		}
		if !h.waitFireKeeper(ref, endTimeout, stopped) {
			h.advanceFireKeeperSwap(s, swapFailed, "end_unconfirmed")
			return
		}
	}
	if !h.advanceFireKeeperSwap(s, swapStarting, "") {
		return
	}
	start.Prompt = swapFirstPrompt
	got, err := h.launchFireKeeper(start, true, s)
	if err != nil {
		var pe *protocol.Error
		if errors.As(err, &pe) && !pe.Msg.GetInFlight() && pe.Code() != protocol.CodeDisconnected {
			problem := fireKeeperHostProblem(err)
			if problem == "" {
				problem = "start_failed"
			}
			h.advanceFireKeeperSwap(s, swapFailed, problem)
		} else {
			h.advanceFireKeeperSwap(s, swapUnknown, "start_unknown")
		}
		return
	}
	s.Replacement, s.Agent = cloneRef(got.Ref), got.Agent
	h.advanceFireKeeperSwap(s, swapSucceeded, "")
}

func fireKeeperHostProblem(err error) string {
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code() != protocol.CodeHostUnavailable || pe.Msg.GetInFlight() {
		return ""
	}
	switch pe.Msg.GetHostProblem().GetKind() {
	case pb.HostProblemKind_HOST_PROBLEM_KIND_MISSING:
		return "herdr_missing"
	case pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD:
		return "herdr_too_old"
	case pb.HostProblemKind_HOST_PROBLEM_KIND_START_FAILED, pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF:
		return "herdr_down"
	default:
		return ""
	}
}

func canSwapHandoff(s *pb.SessionSummary) bool {
	return idle(s) && s.GetPendingInteractions() == 0 && len(s.GetQueued()) == 0 && !s.GetCompacting()
}

func (h *Hub) fireKeeperCanHandoff(ref *pb.SessionRef) bool {
	return h.waitFireKeeper(ref, 0, func(s *session) bool { return canSwapHandoff(s.sum) })
}

// A missing row or disconnected machine never proves that the old agent exited.
func (h *Hub) waitFireKeeper(ref *pb.SessionRef, timeout time.Duration, check func(*session) bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	key := sessionKey(ref)
	for {
		h.mu.Lock()
		old := h.sessions[key]
		ok := old != nil && check(old)
		changed := h.team.changed
		h.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return false
		}
	}
}

func (h *Hub) writeFireKeeperHandoff(ref *pb.SessionRef, timeout time.Duration) (started, confirmed bool) {
	key := sessionKey(ref)
	h.mu.Lock()
	old := h.sessions[key]
	if old == nil || !canSwapHandoff(old.sum) || h.streamLocked(key, old) != nil {
		h.mu.Unlock()
		return false, false
	}
	history, nextSeq := old.stream.History, old.stream.NextSeq
	h.mu.Unlock()
	result, err := h.sendSessionMessage(&pb.SendMessage{
		Session: ref, Text: swapHandoffPrompt, Delivery: "now_if_idle", ClientMsgId: "swap:" + ledgerID(),
	}, true)
	if err != nil || result.GetDelivery() != pb.Delivery_DELIVERY_YES {
		return false, false
	}
	var acknowledged bool
	h.waitFireKeeper(ref, timeout, func(old *session) bool {
		if !running(old.sum) || history != "" && old.stream.History != history {
			return true
		}
		if !canSwapHandoff(old.sum) || old.stream.NextSeq <= nextSeq {
			return false
		}
		turns, err := h.store.Turns(key, 0, 4)
		if err != nil {
			return false
		}
		for _, turn := range turns {
			if turn.SeqFrom >= nextSeq && turn.Prompt == swapHandoffPrompt && !turn.Abandoned &&
				turn.State != pb.TurnState_TURN_STATE_RUNNING {
				acknowledged = turn.State == pb.TurnState_TURN_STATE_DONE && strings.Contains(turn.Answer, "交接写好了")
				return true
			}
		}
		return false
	})
	return true, acknowledged
}

func matchesFireKeeperSwap(s *pb.SessionSummary, swap *pb.FireKeeperSwapStatus) bool {
	m := swap.GetRequest()
	ref := s.GetRef()
	return (swap.GetPhase() == swapUnknown || swap.GetPhase() == swapStarting) &&
		ref.GetMachineId() == m.GetMachineId() && ref.GetEnvId() == m.GetEnvId() &&
		sessionKey(ref) != sessionKey(m.GetPrevious()) && s.GetLauncher() == m.GetLauncher() && running(s)
}

func (h *Hub) reportedFireKeeperSwapLocked(swap *pb.FireKeeperSwapStatus) *pb.SessionSummary {
	for _, s := range h.sessions {
		if s.sum.Role == fireKeeperRole && matchesFireKeeperSwap(s.sum, swap) {
			return s.sum
		}
	}
	return nil
}

func (h *Hub) reconcileFireKeeperSwapLocked() {
	s := h.ledger.fireSwap
	if s.GetPhase() != swapUnknown {
		return
	}
	if replacement := h.reportedFireKeeperSwapLocked(s); replacement != nil {
		out := proto.CloneOf(s)
		out.Phase, out.Problem = swapSucceeded, ""
		out.Replacement, out.Agent = cloneRef(replacement.Ref), replacement.Agent
		if err := h.saveFireKeeperSwapLocked(out); err != nil {
			h.log.Error("reconciling Fire Keeper swap failed", "err", err)
		}
	}
}
