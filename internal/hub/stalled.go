package hub

import (
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A turn left open while its agent no longer works (F27). Claude stopped
// with Esc before it answered puts the prompt back in its input box and
// writes nothing to its transcript, so no item ever ends the turn; the
// apps showed it thinking until the next prompt. herdr does see the agent
// stop: a turn still open stallGrace after that, with nothing new from
// the transcript either, is taken as interrupted. Should the agent write
// on after all, the turn opens again (folder.guessed).
//
// An agent waiting on a card is not stopped, whatever herdr says: agy's
// question form and permission prompts show as done. The grace starts
// again once the card is gone; a card handed back to the computer keeps
// the turn open until the agent writes or works again.
const (
	stallGrace = 5 * time.Second
	stallEvery = 2 * time.Second
)

// stopped tells host statuses in which the agent runs no turn.
func stopped(st pb.HostStatus) bool {
	return st == pb.HostStatus_HOST_STATUS_IDLE || st == pb.HostStatus_HOST_STATUS_DONE
}

// noteStoppedLocked follows a session's reported host status, for
// closeStalledLocked.
func (s *session) noteStoppedLocked(prev pb.HostStatus, now time.Time) {
	switch {
	case !stopped(s.sum.HostStatus):
		s.stoppedAt, s.handedBack = time.Time{}, false
	case s.stoppedAt.IsZero() && (prev != s.sum.HostStatus || s.fold == nil || s.fold.cur.GetState() == pb.TurnState_TURN_STATE_RUNNING):
		// Newly stopped, or met stopped with a turn that may be open
		// (after a hub restart the folder is read when needed).
		s.stoppedAt = now
	}
}

func (h *Hub) closeStalled() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeStalledLocked()
}

// closeStalledLocked ends the open turns of agents stopped for a while.
func (h *Hub) closeStalledLocked() {
	now := h.now()
	var changed []proto.Message
	for skey, s := range h.sessions {
		// Transcript items can arrive after the report that ended this
		// session. Only inspect a cached open turn in that case.
		gone := s.sum.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING && s.hasOpenTurn()
		if !gone && (s.sum.PendingInteractions > 0 || s.handedBack) {
			if !s.stoppedAt.IsZero() {
				s.stoppedAt = now
			}
			continue
		}
		if !gone && (!stopped(s.sum.HostStatus) || s.stoppedAt.IsZero() || now.Sub(s.stoppedAt) < stallGrace) {
			continue
		}
		if now.Sub(s.itemsAt) < stallGrace {
			continue
		}
		s.stoppedAt = time.Time{}
		if h.interruptOpenTurnLocked(skey, s, now) {
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
}

// noteHandedBackLocked: the open turn's card went back to the computer.
func (h *Hub) noteHandedBackLocked(skey string) {
	if s := h.sessions[skey]; s != nil && s.hasOpenTurn() {
		s.handedBack = true
	}
}

func (s *session) hasOpenTurn() bool {
	return s.fold != nil && s.fold.cur.GetState() == pb.TurnState_TURN_STATE_RUNNING
}

// Close on the transition to NOT_RUNNING. A repeat report after restart
// can leave its stream on disk.
func (h *Hub) closeGoneTurnLocked(skey string, s *session, prev pb.HostStatus, at time.Time) bool {
	if prev == pb.HostStatus_HOST_STATUS_NOT_RUNNING && !s.hasOpenTurn() {
		return false
	}
	return h.interruptOpenTurnLocked(skey, s, at)
}

func (h *Hub) interruptOpenTurnLocked(skey string, s *session, at time.Time) bool {
	if err := h.streamLocked(skey, s); err != nil {
		h.log.Warn("loading stream failed", "session", skey, "err", err)
		return false
	}
	if !s.hasOpenTurn() {
		return false
	}
	t := proto.CloneOf(s.fold.cur)
	t.State, t.EndedAtMs = pb.TurnState_TURN_STATE_INTERRUPTED, at.UnixMilli()
	t.Rev++
	// The next item sequence makes this change visible to a client
	// resubscribing at seq_to, even though no new item arrived.
	t.StateSeq = s.stream.NextSeq
	setActivity(t, nil, 0)
	if err := h.store.PutTurn(skey, t); err != nil {
		h.log.Warn("storing an interrupted turn failed", "session", skey, "err", err)
		return false
	}
	s.fold.cur, s.fold.guessed = t, true
	h.log.Info("interrupted open turn of stopped agent", "session", skey, "turn", t.TurnId)
	sum := s.sum
	sum.ActivityKind, sum.Activity, sum.ActivitySinceMs, sum.TurnStartedAtMs = pb.ToolKind_TOOL_KIND_UNSPECIFIED, "", 0, 0
	s.queueTurnPush = t.EndedAtMs > sum.LastTurnEndedAtMs && !s.watchedLocked()
	sum.LastTurnEndedAtMs = t.EndedAtMs
	if s.watchedLocked() {
		sum.SeenAtMs = t.EndedAtMs
	}
	sum.State = h.stateLocked(sum)
	if len(s.subs) > 0 {
		s.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{
			Session: splitKey(skey), Turns: []*pb.Turn{proto.CloneOf(t)},
		}}})
	}
	h.clearLiveLocked(s)
	return true
}
