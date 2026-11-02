package hub

import (
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A card that opens while someone has its session's page open in front
// is not pushed: they see it come (docs/architecture.md §9.1,
// ui-research.md R5). Once nobody has had the page open for
// cardUnwatched and it still waits, it is pushed after all, so a card
// left unanswered does not go unnoticed.

// Variables for tests.
var (
	cardUnwatched = 60 * time.Second
	watchedCheck  = 5 * time.Second
)

// watchedHold is a session's cards held back while it is watched.
type watchedHold struct {
	t     *time.Timer
	cards map[string]*pb.Interaction
	// When the page was last seen open; zero while it is.
	since time.Time
}

// sessionWatched reports whether a device that can answer has the
// session's page open in the foreground.
func (h *Hub) sessionWatched(skey string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	if s == nil {
		return false
	}
	for c := range s.subs {
		if cc, ok := c.(*clientConn); ok && cc.hello.Load() && cc.inFront() && canAnswer(cc.dev.Role) {
			return true
		}
	}
	return false
}

// holdWhileWatched holds a new card back if its session is watched,
// reporting whether it did.
func (p *pusher) holdWhileWatched(key string, ix *pb.Interaction) bool {
	if !p.h.sessionWatched(key) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.watched[key]
	if w == nil {
		w = &watchedHold{cards: map[string]*pb.Interaction{}}
		p.watched[key] = w
		w.t = time.AfterFunc(watchedCheck, func() { p.checkWatched(key, w) })
	}
	w.cards[ix.Id] = ix
	return true
}

// checkWatched looks again at a held session: still watched, or not for
// long enough, it waits; its cards answered, it lets go; else it pushes
// the oldest card still waiting.
func (p *pusher) checkWatched(key string, w *watchedHold) {
	watched := p.h.sessionWatched(key)
	now := p.h.now()
	p.mu.Lock()
	if p.watched[key] != w {
		p.mu.Unlock()
		return
	}
	var next *pb.Interaction
	for id, ix := range w.cards {
		if !p.cards[key][id] {
			delete(w.cards, id) // answered or gone
			continue
		}
		if next == nil || ix.CreatedAtMs < next.CreatedAtMs {
			next = ix
		}
	}
	switch {
	case next == nil || p.shown[key] != "":
		delete(p.watched, key)
		p.mu.Unlock()
		return
	case watched:
		w.since = time.Time{}
	case w.since.IsZero():
		w.since = now
	}
	if watched || now.Sub(w.since) < cardUnwatched {
		w.t = time.AfterFunc(watchedCheck, func() { p.checkWatched(key, w) })
		p.mu.Unlock()
		return
	}
	delete(p.watched, key)
	p.mu.Unlock()
	if p.needsYou(next) > 0 {
		p.mu.Lock()
		if p.shown[key] == "" {
			p.shown[key] = next.Id
		}
		p.mu.Unlock()
	}
}

// stopWatchedLocked forgets every held session.
func (p *pusher) stopWatchedLocked() {
	for key, w := range p.watched {
		w.t.Stop()
		delete(p.watched, key)
	}
}
