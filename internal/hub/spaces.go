package hub

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// How long the remote hub waits to coalesce attention changes.
const attentionDebounce = 500 * time.Millisecond

const maxSpaceName = 64

func (h *Hub) waitingCountLocked() uint32 {
	seen := map[string]struct{}{}
	for _, it := range h.ixs {
		ix := it.ix
		if ix == nil || ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || ix.GetHandledBy() != nil {
			continue
		}
		if ref := ix.GetSession(); ref != nil {
			key := sessionKey(ref)
			if !h.paneUnverifiedLocked(key) {
				seen[key] = struct{}{}
			}
		}
	}
	for skey, s := range h.sessions {
		if paneUnverified(s.sum) {
			continue
		}
		waiting := s.sum.GetAttention() == pb.Attention_ATTENTION_WAITING_ON_YOU
		if s.sum.Escalation != nil {
			// The originating session can change without this row changing.
			waiting = h.waitsOnUserLocked(skey, s.sum)
		}
		if waiting {
			seen[skey] = struct{}{}
		}
	}
	return uint32(len(seen))
}

func (h *Hub) linkedSpacesLocked() []*pb.LinkedSpace {
	var out []*pb.LinkedSpace
	for _, u := range h.uplinks {
		if !u.cfg.Relay || u.remoteID == "" {
			continue
		}
		out = append(out, &pb.LinkedSpace{
			HubId:     u.remoteID,
			Name:      u.remoteName,
			Waiting:   u.waiting,
			Reachable: u.welcomed && u.relayAddr != "",
			Relay:     true,
		})
	}
	slices.SortFunc(out, func(a, b *pb.LinkedSpace) int {
		return strings.Compare(a.HubId, b.HubId)
	})
	return out
}

func (h *Hub) publishSpaces() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishSpacesLocked()
}

func (h *Hub) publishSpacesLocked() {
	spaces := h.linkedSpacesLocked()
	events := map[fleetCaps]*pb.Envelope{}
	for s := range h.fleet {
		f := fleetFeatures(s)
		if !f.spaces {
			continue
		}
		ev := events[f]
		if ev == nil {
			upd := &pb.FleetUpdate{Rev: h.rev, Spaces: spaces}
			ev = &pb.Envelope{Body: &pb.Envelope_FleetUpdate{FleetUpdate: h.fleetViewLocked(upd, f)}}
			events[f] = ev
		}
		s.push(ev)
	}
}

func (h *Hub) kickRelayAttentionLocked() {
	for p := range h.peers {
		if p.scope.Relay {
			p.kickAttention()
		}
	}
}

func (u *uplink) applyAttention(a *pb.LinkAttention) {
	if a == nil {
		return
	}
	h := u.h
	h.mu.Lock()
	if !u.welcomed || !validID(u.remoteID) {
		h.mu.Unlock()
		return
	}
	prev := u.waiting
	u.waiting = a.Waiting
	if a.HubName != "" {
		u.remoteName = clipTo(logText(a.HubName), maxSpaceName)
	}
	name, id := u.remoteName, u.remoteID
	relay := u.cfg.Relay
	h.mu.Unlock()
	if err := h.store.SetLinkWaiting(u.cfg.Name, a.Waiting); err != nil {
		u.log.Warn("recording link waiting failed", "err", err)
	}
	if !relay {
		return
	}
	h.publishSpaces()
	if a.Waiting > prev {
		h.pushSpaceWaiting(id, name, a.Waiting)
	}
}

func spaceWaitingText(n uint32) string {
	return fmt.Sprintf("有 %d 件事要你回答", n)
}

func (h *Hub) pushSpaceWaiting(spaceID, spaceName string, n uint32) {
	if n == 0 || spaceID == "" {
		return
	}
	devs, err := h.store.Devices()
	if err != nil {
		h.log.Warn("listing devices for space push failed", "err", err)
		return
	}
	owners := map[string]bool{}
	for _, d := range devs {
		if d.Role == pb.DeviceRole_DEVICE_ROLE_OWNER && !d.Revoked {
			owners[d.ID] = true
		}
	}
	title := redactSecrets(spaceName)
	if title == "" {
		title = spaceID
	}
	h.sendPush(PushMessage{
		Data: map[string]string{
			"v": "1", "kind": "space_waiting",
			"hub": spaceID, "hub_name": title,
			"title": title, "text": spaceWaitingText(n),
			"waiting": strconv.FormatUint(uint64(n), 10),
			"link":    "bonfire://space/" + spaceID,
			"ts":      strconv.FormatInt(h.now().UnixMilli(), 10),
		},
		CollapseKey: "space:" + spaceID,
		TTL:         cardTTL,
	}, func(t PushTarget) bool {
		return owners[t.DeviceID] && !t.Prefs.GetMuteNeedsYou()
	})
}

func (p *linkPeer) kickAttention() {
	p.attMu.Lock()
	defer p.attMu.Unlock()
	if p.attTimer != nil {
		p.attTimer.Reset(attentionDebounce)
		return
	}
	p.attTimer = time.AfterFunc(attentionDebounce, p.flushAttention)
}

func (p *linkPeer) stopAttention() {
	p.attMu.Lock()
	defer p.attMu.Unlock()
	if p.attTimer != nil {
		p.attTimer.Stop()
		p.attTimer = nil
	}
}

func (p *linkPeer) flushAttention() {
	if !p.welcomed.Load() {
		return
	}
	select {
	case <-p.conn.Done():
		return
	default:
	}
	h := p.h
	h.mu.Lock()
	n := h.waitingCountLocked()
	id, name := h.ID, h.Name
	h.mu.Unlock()
	p.attMu.Lock()
	skip := p.attSent && n == p.lastWaiting
	p.lastWaiting, p.attSent = n, true
	p.attMu.Unlock()
	if skip {
		return
	}
	p.notify(context.Background(), &pb.Envelope{Body: &pb.Envelope_LinkAttention{LinkAttention: &pb.LinkAttention{
		HubId: id, HubName: name, Waiting: n,
	}}})
}
