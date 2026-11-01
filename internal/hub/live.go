package hub

import (
	"context"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Live tails (docs/protocol.md §6.4): while a session has subscribers, its
// machine reads what the agent is writing from the screen, and the hub
// passes the latest on until the transcript has it.

const (
	// The daemon drops a watch not renewed for 75 seconds.
	liveRenewEvery = 20 * time.Second
	maxLiveText    = 8 << 10
	maxSuggestion  = 500 // runes of a suggested next message
)

// watchLiveLocked tells the session's machine to start (or renew) or stop
// reading it.
func (h *Hub) watchLiveLocked(skey string, on bool) {
	ref := splitKey(skey)
	d := h.daemons[ref.MachineId]
	if d == nil {
		return
	}
	go d.notify(&pb.Envelope{Body: &pb.Envelope_WatchLive{WatchLive: &pb.WatchLive{Session: ref, On: on}}})
}

// unfollowedLocked stops the live tail of a session nobody follows any more.
func (h *Hub) unfollowedLocked(skey string, s *session) {
	if len(s.subs) > 0 {
		return
	}
	s.live = nil
	h.watchLiveLocked(skey, false)
}

// renewLiveWatches renews the watches of the sessions followed, of one
// machine or ("") of all.
func (h *Hub) renewLiveWatches(machineID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for skey, s := range h.sessions {
		if len(s.subs) > 0 && (machineID == "" || splitKey(skey).MachineId == machineID) {
			h.watchLiveLocked(skey, true)
		}
	}
}

func (h *Hub) runLiveWatches(ctx context.Context) {
	t := time.NewTicker(liveRenewEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.renewLiveWatches("")
		}
	}
}

// liveTail passes what an agent is writing on to the session's subscribers.
func (h *Hub) liveTail(d *daemonConn, t *pb.LiveTail) {
	r := t.GetSession()
	if !validID(r.GetEnvId()) || !validID(r.GetSessionId()) {
		return
	}
	ref := &pb.SessionRef{MachineId: d.dev.ID, EnvId: r.EnvId, SessionId: r.SessionId}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(ref)]
	if s == nil || len(s.subs) == 0 {
		return
	}
	text := tailOf(t.GetText(), maxLiveText)
	sugg := clipRunes(strings.TrimSpace(t.GetSuggestion()), maxSuggestion)
	if text == "" && sugg == "" {
		h.clearLiveLocked(s)
		return
	}
	if s.live != nil && text == s.live.Text && sugg == s.live.Suggestion {
		return
	}
	turnID := ""
	if s.fold != nil && s.fold.cur.GetState() == pb.TurnState_TURN_STATE_RUNNING {
		turnID = s.fold.cur.TurnId
	}
	s.live = &pb.LiveTail{Session: ref, TurnId: turnID, Text: text, Suggestion: sugg, TsMs: h.now().UnixMilli()}
	s.pushLocked(&pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: s.live}})
}

// clearLiveLocked drops a session's live tail, and tells its subscribers.
func (h *Hub) clearLiveLocked(s *session) {
	if s.live == nil {
		return
	}
	ref := s.live.Session
	s.live = nil
	s.pushLocked(&pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{Session: ref, TsMs: h.now().UnixMilli()}}})
}

// hasAnswer reports whether items hold words of the agent: what a live
// tail shows ends up as one of them.
func hasAnswer(items []*pb.Item) bool {
	for _, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_ASSISTANT {
			return true
		}
	}
	return false
}

// tailOf keeps the last n bytes of s, at a character boundary: the end is
// what is being written.
func tailOf(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && s[i]&0xC0 == 0x80 {
		i++
	}
	return "…" + s[i:]
}
