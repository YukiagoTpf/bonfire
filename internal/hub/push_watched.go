package hub

import (
	"time"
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

// sessionWatched reports whether a device that can answer has the
// session's page open in the foreground.
func (h *Hub) sessionWatchedLocked(skey string) bool {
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
