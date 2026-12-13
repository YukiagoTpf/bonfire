package hub

// Where a worker's cards go (docs/architecture.md §5.8): to its leader
// first (Interaction.handled_by), up to the keeper and then the user when
// nobody answers in time or the leader escalates, straight to the user once
// the user took the worker over.

import (
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// memberName is how agents and the user read a team member: its title, or
// its id.
func memberName(s *pb.SessionSummary) string {
	if t := sessionTitle(s); t != "" {
		return t
	}
	return s.GetRef().GetSessionId()
}

// cardHandlerLocked is who answers a new card of the session first: a
// worker's leader while it runs and the user has not taken the worker
// over; nil: the user.
func (h *Hub) cardHandlerLocked(skey string) *session {
	s := h.sessions[skey]
	if s == nil || s.sum.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.sum.TakenOver {
		return nil
	}
	return h.liveLocked(s.sum.Parent)
}

// cardLeaderLocked is who answers this card first: its session's handler,
// except that a permission which cannot be undone goes to the user alone
// (docs/architecture.md §5.8).
func (h *Hub) cardLeaderLocked(ix *pb.Interaction) *session {
	if danger.Of(ix.GetPermission()) {
		return nil
	}
	return h.cardHandlerLocked(sessionKey(ix.Session))
}

// routeCardLocked hands a card just opened to its session's leader.
func (h *Hub) routeCardLocked(ix *pb.Interaction, now time.Time) {
	if hd := h.cardLeaderLocked(ix); hd != nil {
		h.handToLocked(ix, hd, now)
	}
}

// Route cards already open when the hub learns who leads a Worker.
func (h *Hub) routeUnassignedWorkerCardsLocked(changed []proto.Message, skey string, now time.Time) []proto.Message {
	hd := h.cardHandlerLocked(skey)
	if hd == nil {
		return changed
	}
	for _, ix := range h.unassignedWorkerCardsLocked(skey) {
		h.handToLocked(ix, hd, now)
		changed = append(changed, ix)
	}
	return changed
}

func (h *Hub) unassignedWorkerCardsLocked(skey string) []*pb.Interaction {
	var cards []*pb.Interaction
	for _, it := range h.ixs {
		ix := it.ix
		if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && ix.HandledBy == nil &&
			sessionKey(ix.Session) == skey && !danger.Of(ix.GetPermission()) && !h.escalatedLocked(ix.Id) {
			cards = append(cards, ix)
		}
	}
	return cards
}

func (h *Hub) handToLocked(ix *pb.Interaction, hd *session, now time.Time) {
	ix.HandledBy = cloneRef(hd.sum.Ref)
	h.team.routedAt[ix.Id] = now
	delete(h.team.told, ix.Id)
	h.tellIfIdleLocked(ix, hd)
}

// tellIfIdleLocked types a line about the card into its handler's input
// box, once, if the handler sits idle; a busy one sees it in TeamWait or
// is told when it is idle (teamSweep).
func (h *Hub) tellIfIdleLocked(ix *pb.Interaction, hd *session) {
	hk := sessionKey(hd.sum.Ref)
	if !idle(hd.sum) || h.team.told[ix.Id] == hk {
		return
	}
	h.team.told[ix.Id] = hk
	who := ix.GetSession().GetSessionId()
	if s := h.sessions[sessionKey(ix.Session)]; s != nil {
		who = memberName(s.sum)
	}
	text := fmt.Sprintf("Worker %s 问：%s（bonfire team answer %s …）", who, clipTo(plain(cardText(ix)), 200), ix.Id)
	go h.teamTell(cloneRef(hd.sum.Ref), text)
}

// teamTell types a line from the hub into an agent's input box.
func (h *Hub) teamTell(ref *pb.SessionRef, text string) {
	if _, err := h.sayForTeam(ref, text); err != nil {
		h.log.Info("telling a team member failed", "session", sessionKey(ref), "err", err)
	}
}

// passUpLocked gives a card from its handler to the one above: a leader's
// keeper, else the user, in which case the handler shows the card as its
// question for the user (escalation). It returns what changed.
func (h *Hub) passUpLocked(ix *pb.Interaction, from *pb.SessionRef, text string, now time.Time) []proto.Message {
	f := h.sessions[sessionKey(from)]
	if next := h.escalationParentLocked(f); next != nil {
		h.handToLocked(ix, next, now)
		return []proto.Message{ix}
	}
	ix.HandledBy = nil
	delete(h.team.routedAt, ix.Id)
	delete(h.team.told, ix.Id)
	out := []proto.Message{ix}
	if f != nil {
		if text == "" {
			who := ix.GetSession().GetSessionId()
			if w := h.sessions[sessionKey(ix.Session)]; w != nil {
				who = memberName(w.sum)
			}
			text = fmt.Sprintf("Worker %s 问：%s", who, clipTo(plain(cardText(ix)), 200))
		}
		f.sum.Escalation = &pb.Escalation{Text: text, From: cloneRef(ix.Session), InteractionId: ix.Id, AtMs: now.UnixMilli()}
		out = append(out, f.sum)
	}
	return out
}

// teamSweep passes up the cards nobody answered in time, and those whose
// handler ended, and tells handlers that became idle about their cards.
func (h *Hub) teamSweep() {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	after := h.escalateAfterLocked()
	var changed []proto.Message
	for id, it := range h.ixs {
		ix := it.ix
		if ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || ix.HandledBy == nil {
			continue
		}
		at, ok := h.team.routedAt[id]
		if !ok {
			// Routed before the hub restarted: the clock starts again.
			h.team.routedAt[id], at = now, now
		}
		hd := h.liveLocked(ix.HandledBy)
		if hd == nil || (after > 0 && now.Sub(at) >= after) {
			changed = append(changed, h.passUpLocked(ix, ix.HandledBy, "", now)...)
			continue
		}
		h.tellIfIdleLocked(ix, hd)
	}
	// A parent may become idle on another machine, between child reports.
	for _, s := range h.sessions {
		if s.sum.Trouble.GetParentTold() {
			h.tellTroubleIfIdleLocked(s)
		}
	}
	h.publishLocked(changed, nil)
}

// answeredEscalation takes back a session's plain question for the user
// once the user wrote to it.
func (h *Hub) answeredEscalation(skey string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil || s.sum.Escalation == nil || s.sum.Escalation.InteractionId != "" {
		return
	}
	s.sum.Escalation = nil
	h.publishLocked([]proto.Message{s.sum}, nil)
}

// takeOver gives a worker's cards to the user from now on (TakeOver) and
// tells its leader.
func (h *Hub) takeOver(ref *pb.SessionRef) error {
	h.mu.Lock()
	s := h.sessions[sessionKey(ref)]
	if s == nil {
		h.mu.Unlock()
		return errNotFound("session")
	}
	if s.sum.Role != pb.SessionRole_SESSION_ROLE_WORKER {
		h.mu.Unlock()
		return invalidf("only a worker can be taken over")
	}
	var changed []proto.Message
	if !s.sum.TakenOver {
		s.sum.TakenOver = true
		changed = append(changed, s.sum)
	}
	skey := sessionKey(s.sum.Ref)
	for id, it := range h.ixs {
		if it.ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && it.ix.HandledBy != nil && sessionKey(it.ix.Session) == skey {
			it.ix.HandledBy = nil
			delete(h.team.routedAt, id)
			delete(h.team.told, id)
			changed = append(changed, it.ix)
		}
	}
	leader := h.liveLocked(s.sum.Parent)
	name, id := memberName(s.sum), s.sum.Ref.SessionId
	tell := len(changed) > 0 && leader != nil
	var lref *pb.SessionRef
	if tell {
		lref = cloneRef(leader.sum.Ref)
	}
	h.publishLocked(changed, nil)
	h.mu.Unlock()
	if tell {
		go h.teamTell(lref, fmt.Sprintf("用户接管了 Worker %s（%s），它的卡片以后直接给用户，你不用再管它。", name, id))
	}
	return nil
}

// cardWaitsOnTeam reports whether a card's push is to wait for the hub to
// know who answers it (push_team.go): its session is not known yet, or its
// daemon says it is in a team but the hub cannot hand it on yet (no role,
// or a worker whose leader is not found running). A card the hub handed on
// meanwhile waits too: the fleet update saying so is on its way.
func (h *Hub) cardWaitsOnTeam(ix *pb.Interaction) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if it := h.ixs[ix.Id]; it != nil && it.ix.HandledBy != nil {
		return true
	}
	s := h.sessions[sessionKey(ix.Session)]
	if s == nil {
		return true
	}
	if s.teamHint == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		return false
	}
	switch s.sum.Role {
	case pb.SessionRole_SESSION_ROLE_UNSPECIFIED:
		return true
	case pb.SessionRole_SESSION_ROLE_WORKER:
		return !s.sum.TakenOver && h.liveLocked(s.sum.Parent) == nil
	}
	return false
}
