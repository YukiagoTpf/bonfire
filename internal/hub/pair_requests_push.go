package hub

import (
	"fmt"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) pushPairRequest(e *pairRequestEntry) {
	targets, err := h.store.PushTargets()
	if err != nil {
		h.log.Warn("listing push targets failed", "err", err)
		return
	}
	info := e.details
	machine := clip(redactSecrets(info.MachineName))
	hubName := clip(redactSecrets(h.Name))
	key := "p:" + info.RequestId
	alert := PushMessage{CollapseKey: key, expiresAt: time.UnixMilli(info.ExpiresAtMs), Data: map[string]string{
		"v": "1", "kind": "pair_request", "request_id": info.RequestId,
		"name": clip(redactSecrets(info.Name)), "os": info.Os, "machine": machine,
		"match_code": info.MatchCode, "hub": h.ID, "hub_name": hubName,
		"title": "登录请求", "text": fmt.Sprintf("%s 上的桌面端想登录 · 核对 %s", machine, info.MatchCode),
	}}
	dismiss := PushMessage{CollapseKey: key, TTL: pairRequestTTL, Data: map[string]string{
		"v": "1", "kind": "dismiss", "ix": key, "hub": h.ID, "hub_name": hubName,
	}}
	for _, target := range targets {
		h.mu.Lock()
		sender := h.senders[target.Platform]
		h.mu.Unlock()
		if target.Role != pb.DeviceRole_DEVICE_ROLE_OWNER || sender == nil {
			continue
		}
		go func() {
			if e.pending.Err() != nil {
				return
			}
			h.deliverPushContext(e.pending, sender, target, alert)
			<-e.pending.Done()
			// Dismiss even if the owner has the app open now.
			h.deliverPush(sender, target, dismiss)
		}()
	}
}
