package hub

import (
	"slices"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type noticeRoute string

const (
	noticeNone    noticeRoute = "none"
	noticePhone   noticeRoute = "phone"
	noticeDesktop noticeRoute = "desktop"
)

// sendNotice chooses one channel for an event. Phone preferences also gate
// desktop delivery. A hub with no phone registrations uses the usual default
// preferences, so a relay-only space can still notify its owner.
func (h *Hub) sendNotice(ref *pb.SessionRef, m PushMessage, wants func(PushTarget) bool) noticeRoute {
	kind := m.Data["kind"]
	route := noticeNone
	targets, err := h.store.PushTargets()
	if err != nil {
		h.log.Warn("listing push targets failed", "err", err)
	} else {
		allowed := slices.ContainsFunc(targets, wants)
		if len(targets) == 0 {
			h.mu.Lock()
			desktop := h.desktopForNoticeLocked()
			h.mu.Unlock()
			allowed = desktop != nil && wants(PushTarget{})
		}
		if allowed && h.queueDesktopNotice(ref, m) {
			route = noticeDesktop
		} else if h.sendPhonePush(targets, m, wants) > 0 {
			route = noticePhone
		}
	}
	h.log.Debug("notification decision", "kind", kind, "route", route)
	return route
}

func (h *Hub) desktopForNoticeLocked() *clientConn {
	var selected *clientConn
	for c := range h.clients {
		if !c.desktopReady || c.dropped.Load() || len(c.out) == cap(c.out) {
			continue
		}
		select {
		case <-c.conn.Done():
			continue
		default:
		}
		if selected == nil || c.dev.ID < selected.dev.ID {
			selected = c
		}
	}
	return selected
}

func (h *Hub) queueDesktopNotice(ref *pb.SessionRef, m PushMessage) bool {
	ev := &pb.Envelope{Body: &pb.Envelope_DesktopNotification{DesktopNotification: &pb.DesktopNotification{
		Kind: m.Data["kind"], Session: ref, Title: m.Data["title"], Text: m.Data["text"],
	}}}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.paneUnverifiedLocked(sessionKey(ref)) {
		return false
	}
	// Preferences can require a round trip to the machine. Recheck the
	// connection now and never wait behind a full queue.
	c := h.desktopForNoticeLocked()
	if c == nil {
		return false
	}
	select {
	case <-c.conn.Done():
		return false
	default:
	}
	select {
	case c.out <- ev:
		return true
	default:
		return false
	}
}
