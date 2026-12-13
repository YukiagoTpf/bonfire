package hub

import (
	"database/sql"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

var teamCardWait = 60 * time.Second

// Keep a card off devices until we know who answers it. Even a session
// reported before its launch reply may still be waiting for its binding.
func (h *Hub) schedulePushLocked(tx *sql.Tx, ix *pb.Interaction) error {
	key := sessionKey(ix.Session)
	s := h.sessions[key]
	wait := s == nil || s.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && !s.sum.TakenOver && h.liveLocked(s.sum.Parent) == nil && !h.escalatedLocked(ix.Id)
	if s != nil && s.sum.Role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM team_relations WHERE child_key IS NULL AND role=? AND env_key=?)", pb.SessionRole_SESSION_ROLE_WORKER, ix.Session.MachineId+"/"+ix.Session.EnvId).Scan(&wait)
		if err != nil {
			return err
		}
	}
	if wait {
		return scheduleTimer(tx, "push-card", ix.Id, "team", h.now().Add(teamCardWait))
	}
	if h.sessionWatchedLocked(key) {
		return scheduleTimer(tx, "push-card", ix.Id, "watched", h.now().Add(cardUnwatched))
	}
	return nil
}

func (p *pusher) deferred(id string) bool {
	var held bool
	if err := p.h.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM outbox WHERE id=?)", timerID("push-card", id)).Scan(&held); err != nil {
		p.h.log.Error("checking card push", "err", err)
		return true
	}
	return held
}

// Recheck the current card under the hub lock. A snapshot seeds p.cards,
// but only a committed timer can trigger a push for an existing card.
func (p *pusher) deliverCardTimers() {
	if !p.started {
		return
	}
	h := p.h
	timers, err := h.store.timers("push-card")
	if err != nil {
		h.log.Error("reading card deadlines", "err", err)
		return
	}
	for _, t := range timers {
		ix := p.ixs[t.key]
		if ix == nil {
			continue
		}
		key := sessionKey(ix.Session)
		h.mu.Lock()
		it := h.ixs[t.key]
		if it == nil || it.ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || it.ix.HandledBy != nil || it.ix.Rev != ix.Rev {
			h.mu.Unlock()
			continue
		}
		now := h.now()
		if t.due > now.UnixMilli() && t.payload == "team" {
			h.mu.Unlock()
			continue
		}
		if h.sessionWatchedLocked(key) {
			_, err = h.store.db.Exec("UPDATE outbox SET payload='watched',available_at=? WHERE id=?", now.Add(cardUnwatched).UnixMilli(), timerID("push-card", t.key))
			h.mu.Unlock()
			if err != nil {
				h.log.Error("extending watched card deadline", "err", err)
			}
			continue
		}
		if t.due > now.UnixMilli() {
			h.mu.Unlock()
			continue
		}
		claimed, err := h.store.claimPush("push-card", t)
		h.mu.Unlock()
		if err != nil {
			h.log.Error("consuming card deadline", "err", err)
			continue
		}
		if !claimed {
			continue
		}
		p.mu.Lock()
		if _, ok := p.cards[key][t.key]; ok {
			p.cards[key][t.key] = true
		}
		show := !paneUnverified(p.sessions[key])
		p.mu.Unlock()
		if show {
			p.showCard(key, ix)
		}
	}
}
