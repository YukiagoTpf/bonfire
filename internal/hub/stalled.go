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
		s.stoppedAt = time.Time{}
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
		if s.stoppedAt.IsZero() || now.Sub(s.stoppedAt) < stallGrace || now.Sub(s.itemsAt) < stallGrace {
			continue
		}
		s.stoppedAt = time.Time{}
		if !stopped(s.sum.HostStatus) {
			continue
		}
		if err := h.streamLocked(skey, s); err != nil {
			h.log.Warn("loading stream failed", "session", skey, "err", err)
			continue
		}
		t := s.fold.cur
		if t.GetState() != pb.TurnState_TURN_STATE_RUNNING {
			continue
		}
		t.State, t.EndedAtMs = pb.TurnState_TURN_STATE_INTERRUPTED, now.UnixMilli()
		t.Rev++
		// No new item: seq_to stays put. state_seq is the next item seq, so a
		// client whose since is seq_to still sees this turn on re-subscribe.
		t.StateSeq = s.stream.NextSeq
		setActivity(t, nil, 0)
		s.fold.open, s.fold.pending, s.fold.guessed = nil, nil, true
		if err := h.store.PutTurn(skey, t); err != nil {
			h.log.Warn("storing a stalled turn failed", "session", skey, "err", err)
		}
		h.log.Info("turn left open by a stopped agent: interrupted", "session", skey, "turn", t.TurnId)
		sum := s.sum
		sum.ActivityKind, sum.Activity, sum.ActivitySinceMs, sum.TurnStartedAtMs = pb.ToolKind_TOOL_KIND_UNSPECIFIED, "", 0, 0
		sum.LastTurnEndedAtMs = t.EndedAtMs
		if s.watchedLocked() {
			sum.SeenAtMs = sum.LastTurnEndedAtMs
		}
		sum.State = h.stateLocked(sum)
		changed = append(changed, sum)
		if len(s.subs) > 0 {
			s.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{
				Session: splitKey(skey), Turns: []*pb.Turn{proto.Clone(t).(*pb.Turn)},
			}}})
			h.clearLiveLocked(s)
		}
	}
	h.publishLocked(changed, nil)
}
