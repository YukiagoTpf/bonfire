package hub

import (
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func errNotFound(what string) error {
	return protocol.Errorf(protocol.CodeNotFound, "%s not found", what)
}

// interactionOpened records a card from a machine (docs/protocol.md §11.3).
// A re-announced card keeps its state; one that already has an answer gets
// the answer again.
func (h *Hub) interactionOpened(d *daemonConn, r *pb.InteractionOpened) {
	ix := r.GetInteraction()
	if !validID(ix.GetId()) || !validID(r.EnvId) || !validID(ix.GetSession().GetSessionId()) {
		return
	}
	m := d.dev.ID
	ix.Session = &pb.SessionRef{MachineId: m, EnvId: r.EnvId, SessionId: ix.Session.SessionId}
	ix.ResolvedBy, ix.Resolution, ix.HandledBy = nil, nil, nil
	// A daemon too old to judge leaves the flag unset: judge it here, so
	// new apps still never allow it in one tap (docs/protocol.md §7.1).
	danger.Fill(ix.GetPermission(), "")

	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if it := h.ixs[ix.Id]; it != nil {
		if it.machine != m {
			d.log.Warn("interaction id belongs to another machine", "id", ix.Id)
			return
		}
		it.gen = d.gen
		switch it.ix.State {
		case pb.InteractionState_INTERACTION_STATE_PENDING:
			return
		case pb.InteractionState_INTERACTION_STATE_RESOLVED, pb.InteractionState_INTERACTION_STATE_HANDED_BACK:
			if res := it.ix.GetResolution(); res != nil {
				go h.deliver(d, it, res)
				return
			}
		}
		// Expired while the machine was away, but the agent still waits.
		it.ix = ix
		it.closedAt, it.delivered = time.Time{}, false
		if it.answerErr == nil {
			it.requestID = ""
		}
	} else {
		// Cards read off the screen or a transcript are in the terminal
		// already, and headless runtime cards have no terminal to hand back
		// to; the others hold the agent until answered. A chained hub
		// decided that already, knowing whether this one could answer
		// (LinkState).
		noHandBack := ix.Via == pb.InteractionVia_INTERACTION_VIA_SCREEN ||
			ix.Via == pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT ||
			ix.Via == pb.InteractionVia_INTERACTION_VIA_RUNTIME
		// A worker's leader answers it (team.go).
		if d.link == nil && !h.canAnswerLocked() && !noHandBack && h.cardLeaderLocked(ix) == nil {
			// Nobody could answer: let the agent ask in its terminal.
			go h.deliver(d, &interaction{ix: ix, machine: m}, &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}})
			return
		}
		h.ixs[ix.Id] = &interaction{ix: ix, machine: m, gen: d.gen}
	}
	ix.State = pb.InteractionState_INTERACTION_STATE_PENDING
	if ix.CreatedAtMs == 0 {
		ix.CreatedAtMs = now.UnixMilli()
	}
	h.routeCardLocked(ix, now)
	changed := []proto.Message{ix}
	if s := h.refreshLocked(sessionKey(ix.Session)); s != nil {
		changed = append(changed, s)
	}
	h.publishLocked(changed, nil)
}

// canAnswerLocked reports whether anyone could answer a card: a connected
// app or CLI, a device that gets pushes, or a hub chaining this one that
// says it has one of those. Telegram counts too once it exists.
func (h *Hub) canAnswerLocked() bool {
	if h.answerers > 0 || h.pushable > 0 {
		return true
	}
	for p := range h.peers {
		if p.canAnswer.Load() {
			return true
		}
	}
	return false
}

// deliver sends a resolution the hub already accepted to the machine.
func (h *Hub) deliver(d *daemonConn, it *interaction, res *pb.Resolution) {
	h.mu.Lock()
	id := it.ix.GetId()
	// A queued redelivery can outlive the saved answer. A direct
	// hand-back has no entry in ixs.
	stale := h.ixs[id] == it && it.ix.GetResolution() != res
	h.mu.Unlock()
	if stale {
		return
	}
	_, err := d.call(&pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: id, Resolution: res,
	}}})
	h.mu.Lock()
	if it.ix.GetResolution() == res {
		if err == nil {
			it.delivered = true
		} else {
			h.unconfirmedAnswerLocked(it, err)
		}
	}
	h.mu.Unlock()
	if err != nil {
		d.log.Info("delivering an answer failed", "interaction", id, "err", err)
	}
}

func (h *Hub) unconfirmedAnswerLocked(it *interaction, err error) bool {
	if it.ix.Via != pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT || !remember(nil, err) {
		return false
	}
	// The daemon settled this answer because it may already have gone
	// in. Drop the saved resolution so a re-announcement or a restart
	// cannot automatically type it again.
	it.delivered, it.answerErr = true, err
	it.ix.Resolution = nil
	h.publishIxLocked(it)
	return true
}

// interactionClosed applies the machine's word that a card is over.
func (h *Hub) interactionClosed(d *daemonConn, r *pb.InteractionClosed) {
	h.mu.Lock()
	defer h.mu.Unlock()
	it := h.ixs[r.InteractionId]
	if it == nil || it.machine != d.dev.ID {
		return
	}
	now := h.now()
	cur := it.ix.State
	next := cur
	switch r.Reason {
	case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED:
		if cur == pb.InteractionState_INTERACTION_STATE_PENDING {
			next = pb.InteractionState_INTERACTION_STATE_RESOLVED
		}
	case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK:
		next = pb.InteractionState_INTERACTION_STATE_HANDED_BACK
	case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY:
		// The computer won, even if a remote answer was on its way.
		next = pb.InteractionState_INTERACTION_STATE_RESOLVED
		it.ix.ResolvedBy = &pb.ResolvedBy{DeviceId: localDeviceID, AtMs: now.UnixMilli()}
		it.ix.Resolution = nil
	case pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED:
		if cur == pb.InteractionState_INTERACTION_STATE_PENDING {
			next = pb.InteractionState_INTERACTION_STATE_EXPIRED
		}
	default: // hook exited, session gone
		if cur == pb.InteractionState_INTERACTION_STATE_PENDING || !it.delivered {
			next = pb.InteractionState_INTERACTION_STATE_CANCELLED
		}
	}
	if d.link != nil && r.ResolvedBy != nil && cur == pb.InteractionState_INTERACTION_STATE_PENDING {
		// Answered on the chained hub, by one of its own devices.
		it.ix.ResolvedBy, it.ix.Resolution = r.ResolvedBy, r.Resolution
	}
	it.delivered = true
	if next == cur && r.Reason != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		if it.closedAt.IsZero() {
			it.closedAt = now
		}
		return
	}
	h.closeLocked(it, next, now)
	if next == pb.InteractionState_INTERACTION_STATE_HANDED_BACK {
		h.noteHandedBackLocked(sessionKey(it.ix.Session))
	}
	changed := []proto.Message{it.ix}
	if s := h.refreshLocked(sessionKey(it.ix.Session)); s != nil {
		changed = append(changed, s)
	}
	h.publishLocked(changed, nil)
}

func (h *Hub) closeLocked(it *interaction, st pb.InteractionState, now time.Time) {
	it.ix.State = st
	it.closedAt = now
}

// resolve accepts the first answer to a card and hands it to the machine
// (docs/protocol.md §7.2).
func (h *Hub) resolve(dev *Device, req *pb.ResolveInteraction) error {
	return h.resolveFor(dev, req, true)
}

func (h *Hub) resolveFor(dev *Device, req *pb.ResolveInteraction, runtimeOK bool) error {
	res := req.GetResolution()
	if res.GetDecision() == nil {
		return protocol.Errorf(protocol.CodeInvalid, "missing resolution")
	}
	h.mu.Lock()
	it := h.ixs[req.InteractionId]
	if it == nil {
		h.mu.Unlock()
		return errNotFound("interaction")
	}
	if it.answerErr != nil && req.RequestId != "" && req.RequestId == it.requestID {
		// A re-announced question accepts a new answer, but a replay
		// of the unknown request must still return its original error.
		err := it.answerErr
		h.mu.Unlock()
		return err
	}
	switch it.ix.State {
	case pb.InteractionState_INTERACTION_STATE_PENDING:
	case pb.InteractionState_INTERACTION_STATE_RESOLVED:
		if req.RequestId != "" && req.RequestId == it.requestID {
			h.mu.Unlock()
			return nil // a retry of the answer that won
		}
		err := alreadyResolved(it.ix, runtimeOK)
		h.mu.Unlock()
		return err
	default:
		h.mu.Unlock()
		return protocol.Errorf(protocol.CodeExpired, "the question is no longer open")
	}
	if res.GetHandBack() != nil && it.ix.Via == pb.InteractionVia_INTERACTION_VIA_RUNTIME {
		h.mu.Unlock()
		return protocol.Errorf(protocol.CodeUnsupported, "这个问题要在新版 App 里回答")
	}
	// What cannot be undone is allowed once at most, whoever answers.
	if p := it.ix.GetPermission(); danger.Of(p) && danger.WiderThanOnce(p, res.GetPermission()) {
		h.mu.Unlock()
		return protocol.Errorf(protocol.CodeInvalid, danger.OnlyOnce)
	}
	d := h.daemons[it.machine]
	if d == nil {
		h.mu.Unlock()
		return protocol.Errorf(protocol.CodeEnvOffline, "the machine is offline")
	}
	// Compare-and-swap: from here on, later answers are refused.
	now := h.now()
	st := pb.InteractionState_INTERACTION_STATE_RESOLVED
	if res.GetHandBack() != nil {
		st = pb.InteractionState_INTERACTION_STATE_HANDED_BACK
	}
	it.ix.ResolvedBy = &pb.ResolvedBy{DeviceId: dev.ID, DeviceName: dev.Name, AtMs: now.UnixMilli()}
	it.ix.Resolution = res
	it.requestID, it.answerErr, it.delivered = req.RequestId, nil, false
	h.closeLocked(it, st, now)
	h.publishIxLocked(it)
	h.mu.Unlock()

	_, err := d.call(&pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: req.InteractionId, Resolution: res,
	}}})

	h.mu.Lock()
	defer h.mu.Unlock()
	if it.ix.GetResolution() != res {
		// The machine closed the card meanwhile (e.g. answered on the computer).
		if err == nil {
			return nil
		}
		if it.ix.State == pb.InteractionState_INTERACTION_STATE_RESOLVED {
			return alreadyResolved(it.ix, runtimeOK)
		}
		return protocol.Errorf(protocol.CodeExpired, "the question is no longer open")
	}
	if err == nil {
		it.delivered = true
		return nil
	}
	if h.unconfirmedAnswerLocked(it, err) {
		return err
	}
	switch protocol.CodeOf(err) {
	case protocol.CodeAlreadyResolved:
		it.delivered = true
		var pe *protocol.Error
		if d.link != nil && errors.As(err, &pe) && pe.Msg.GetAlreadyResolved() != nil {
			// A device of the chained hub answered first: its answer
			// stands, not this one.
			ar := pe.Msg.GetAlreadyResolved()
			it.ix.ResolvedBy, it.ix.Resolution = ar.GetResolvedBy(), ar.GetResolution()
			h.publishIxLocked(it)
			return alreadyResolved(it.ix, runtimeOK)
		}
		return nil
	case protocol.CodeDisconnected, "":
		// Lost on the way or timed out; the hub sends it again when the
		// machine re-announces the card.
		return nil
	case protocol.CodePromptChanged, protocol.CodeExpired, protocol.CodeNotFound:
		// The machine builds a new card for whatever the screen shows now.
		h.closeLocked(it, pb.InteractionState_INTERACTION_STATE_EXPIRED, h.now())
		it.ix.ResolvedBy, it.ix.Resolution = nil, nil
		h.publishIxLocked(it)
		return err
	}
	// Not taken (e.g. the answer does not fit): open again.
	it.ix.State = pb.InteractionState_INTERACTION_STATE_PENDING
	it.ix.ResolvedBy, it.ix.Resolution = nil, nil
	it.closedAt, it.requestID = time.Time{}, ""
	h.publishIxLocked(it)
	return err
}

// publishIxLocked publishes a card and its session's pending count.
func (h *Hub) publishIxLocked(it *interaction) {
	changed := []proto.Message{it.ix}
	if s := h.refreshLocked(sessionKey(it.ix.Session)); s != nil {
		changed = append(changed, s)
	}
	h.publishLocked(changed, nil)
}

func alreadyResolved(ix *pb.Interaction, runtimeOK bool) error {
	res := cloneMsg(ix.GetResolution())
	if !runtimeOK && res.GetForm() != nil {
		res = nil
	}
	return &protocol.Error{Msg: &pb.Error{
		Code:    protocol.CodeAlreadyResolved,
		Message: "already answered",
		Detail: &pb.Error_AlreadyResolved{AlreadyResolved: &pb.AlreadyResolved{
			ResolvedBy: cloneMsg(ix.GetResolvedBy()),
			Resolution: res,
		}},
	}}
}

func cloneMsg[M interface {
	comparable
	proto.Message
}](m M) M {
	var zero M
	if m == zero {
		return zero
	}
	return proto.Clone(m).(M)
}
