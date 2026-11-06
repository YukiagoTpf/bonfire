package hub

// The team's own words (docs/protocol.md §11.12): what the hub types into
// a member's input box is remembered under the member for a while, and
// the turns, interjections and queued messages it becomes are marked as
// the team's (Turn.from_team, team_interjections,
// SessionSummary.team_queued). The marks are stored with the turns.

import (
	"slices"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// teamSaidTTL is how long the hub remembers a line it typed for the team.
const teamSaidTTL = 10 * time.Minute

// saidLine is a line the hub typed for the team, and when.
type saidLine struct {
	text string
	at   time.Time
}

// sayForTeam types the team's words into a member's input box,
// remembering them first: the transcript can come back before the reply.
func (h *Hub) sayForTeam(ref *pb.SessionRef, text string) (*pb.SendResult, error) {
	h.mu.Lock()
	h.noteSaidLocked(sessionKey(ref), text)
	h.mu.Unlock()
	return h.sendMessage(&pb.SendMessage{Session: ref, Text: text})
}

func (h *Hub) noteSaidLocked(skey, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	h.team.said[skey] = append(h.saidLocked(skey), saidLine{text: text, at: h.now()})
}

// saidLocked is what the hub still remembers typing into a session.
func (h *Hub) saidLocked(skey string) []saidLine {
	now := h.now()
	q := slices.DeleteFunc(h.team.said[skey], func(l saidLine) bool { return now.Sub(l.at) >= teamSaidTTL })
	if len(q) == 0 {
		delete(h.team.said, skey)
		return nil
	}
	h.team.said[skey] = q
	return q
}

// spawnedLocked has a session's first turn count as the team's: the task
// a spawn started it with.
func (h *Hub) spawnedLocked(skey string) {
	h.team.spawned[skey] = h.now()
}

// saidMatch tells whether what came back in the transcript is a line the
// team said: the same once trimmed, or holding it at its start or end (a
// file list after it, a team guide before it). A queued message is cut
// to maxQueuedText, so the line may be longer than it.
func saidMatch(got, said string) bool {
	got = strings.TrimSpace(got)
	if got == "" || said == "" {
		return false
	}
	return got == said || strings.HasPrefix(got, said) || strings.HasSuffix(got, said) || got == clipRunes(said, maxQueuedText)
}

// takeSaidLocked tells whether a prompt (or an interjection) is the
// team's, and then forgets the line it matched. A spawned session's first
// prompt always is.
func (h *Hub) takeSaidLocked(skey, text string, prompt bool) bool {
	if at, ok := h.team.spawned[skey]; ok && prompt {
		delete(h.team.spawned, skey)
		if h.now().Sub(at) < teamSaidTTL {
			h.dropSaidLocked(skey, text)
			return true
		}
	}
	return h.dropSaidLocked(skey, text)
}

func (h *Hub) dropSaidLocked(skey, text string) bool {
	q := h.saidLocked(skey)
	i := slices.IndexFunc(q, func(l saidLine) bool { return saidMatch(text, l.text) })
	if i < 0 {
		return false
	}
	if q = slices.Delete(q, i, i+1); len(q) == 0 {
		delete(h.team.said, skey)
	} else {
		h.team.said[skey] = q
	}
	return true
}

// teamQueuedLocked lists which queued messages are the team's, as indexes
// into the queue; each remembered line marks one. They stay remembered
// for the turn or interjection they become.
func (h *Hub) teamQueuedLocked(skey string, queued []string) []uint32 {
	said := slices.Clone(h.saidLocked(skey))
	var out []uint32
	for i, q := range queued {
		if j := slices.IndexFunc(said, func(l saidLine) bool { return saidMatch(q, l.text) }); j >= 0 {
			said = slices.Delete(said, j, j+1)
			out = append(out, uint32(i))
		}
	}
	return out
}

// keepTeamWordsLocked remembers again the team's words of a session's
// stored turns, before they are folded anew from a rewritten transcript,
// so the new turns get the marks back.
func (h *Hub) keepTeamWordsLocked(skey string) {
	turns, err := h.store.Turns(skey, 0, -1)
	if err != nil {
		h.log.Warn("reading turns failed", "session", skey, "err", err)
		return
	}
	for _, t := range turns {
		if t.FromTeam {
			h.noteSaidLocked(skey, t.Prompt)
		}
		for _, i := range t.TeamInterjections {
			if int(i) < len(t.Interjections) {
				h.noteSaidLocked(skey, t.Interjections[i])
			}
		}
	}
}

// quietTurn tells a turn that ends without news for the user: the team
// put it in, and it is not the turn a leader called done in (that one is
// the outcome of the work).
func quietTurn(s *pb.SessionSummary, t *pb.Turn) bool {
	return t.FromTeam && !(s.Role == pb.SessionRole_SESSION_ROLE_LEADER && s.DoneAtMs != 0)
}

// quietTurnEnd tells the pusher whether a session's turn end at endedAt
// was a quiet one (quietTurn).
func (h *Hub) quietTurnEnd(skey string, endedAt int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[skey]
	return s != nil && endedAt != 0 && s.quietEnd == endedAt
}

// markFirstTurnLocked marks a spawned session's first turn as the team's
// if it was folded before the spawn's reply came back; else the next
// items report does (spawnedLocked).
func (h *Hub) markFirstTurnLocked(skey string, s *session) {
	if !s.loaded || s.fold == nil || s.fold.cur == nil {
		return
	}
	turns, err := h.store.Turns(skey, 0, -1)
	if err != nil || len(turns) == 0 {
		return
	}
	t := turns[0]
	delete(h.team.spawned, skey)
	h.dropSaidLocked(skey, t.Prompt)
	if t.FromTeam {
		return
	}
	t.FromTeam = true
	t.Rev++
	if s.fold.cur.TurnId == t.TurnId {
		s.fold.cur.FromTeam = true
		s.fold.cur.Rev = t.Rev
	}
	if err := h.store.PutTurn(skey, t); err != nil {
		h.log.Warn("marking a turn as the team's failed", "session", skey, "err", err)
		return
	}
	if len(s.subs) > 0 {
		s.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{Session: splitKey(skey), Turns: []*pb.Turn{t}}}})
	}
}
