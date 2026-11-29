package hub

import (
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A card whose session the hub cannot place yet (cardWaitsOnTeam) is not
// pushed at once: it may be a worker's, which goes to its leader once the
// hub knows (docs/protocol.md §11.12). After teamCardWait it is decided
// again: handed to a leader by then, no push; still the user's, pushed.

// teamCardWait is how long such a card waits (a variable for tests).
var teamCardWait = 60 * time.Second

// teamHold is a card held back for teamCardWait.
type teamHold struct{ t *time.Timer }

// holdForTeam holds a new card back for teamCardWait.
func (p *pusher) holdForTeam(key string, ix *pb.Interaction) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.teamHeld[ix.Id]; old != nil {
		old.t.Stop()
	}
	w := &teamHold{}
	w.t = time.AfterFunc(teamCardWait, func() { p.teamDecided(key, ix, w) })
	p.teamHeld[ix.Id] = w
}

// teamDecided pushes a held card if it is still the user's and its
// session's notification is not up.
func (p *pusher) teamDecided(key string, ix *pb.Interaction, w *teamHold) {
	p.mu.Lock()
	if p.teamHeld[ix.Id] != w {
		p.mu.Unlock()
		return
	}
	delete(p.teamHeld, ix.Id)
	push := p.cards[key][ix.Id] && p.shown[key].id == ""
	p.mu.Unlock()
	if push {
		p.pushCard(key, ix)
	}
}

// stopTeamHeldLocked forgets every held card.
func (p *pusher) stopTeamHeldLocked() {
	for id, w := range p.teamHeld {
		w.t.Stop()
		delete(p.teamHeld, id)
	}
}
