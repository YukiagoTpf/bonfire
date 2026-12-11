package hub

import (
	"fmt"
	"strconv"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type pendingTroublePush struct {
	timer   *time.Timer
	members []string
}

// A stall can pass from a parent to the user and back without a new
// since_ms. Keep its delivery mark even if the summary is cleared or
// the hub restarts. Interruption pushes instead follow the batch window.
func (p *pusher) scheduleTroubleLocked(s, prev *pb.SessionSummary, snapshot bool) {
	if paneUnverified(s) || p.h.paneUnverifiedNow(sessionKey(s.Ref)) {
		return
	}
	tr, old := s.Trouble, prev.GetTrouble()
	same := !paneUnverified(prev) && old.GetKind() == tr.Kind && old.GetSinceMs() == tr.SinceMs
	if tr.Kind == stalledTrouble {
		if !userTrouble(s) || (same && userTrouble(prev)) {
			return
		}
		if p.h.claimTroubleNotice("stall_push:"+sessionKey(s.Ref)+"/"+strconv.FormatInt(tr.SinceMs, 10), tr.SinceMs) {
			p.pushTroubleLocked(s)
		}
		return
	}
	if tr.Kind != interruptedTrouble || (same && old.GetBatchId() == tr.BatchId) {
		return
	}
	key := interruptPushKey(s)
	b := p.troubleBatches[key]
	if b == nil {
		// Start at the first member, including a Worker. Use the local
		// timer for live reports even when the source hub's clock differs.
		delay := interruptWindow
		if snapshot {
			delay = min(delay, delay-p.h.now().Sub(time.UnixMilli(tr.SinceMs)))
		}
		b = &pendingTroublePush{}
		b.timer = time.AfterFunc(delay, func() { p.pushInterrupted(key) })
		p.troubleBatches[key] = b
	}
	b.members = append(b.members, sessionKey(s.Ref))
}

func interruptPushKey(s *pb.SessionSummary) string {
	if s.Trouble.BatchId == "" {
		return "session/" + sessionKey(s.Ref) + "/" + strconv.FormatInt(s.Trouble.SinceMs, 10)
	}
	return "batch/" + s.Ref.MachineId + "/" + s.Ref.EnvId + "/" + s.Trouble.BatchId
}

func (p *pusher) pushInterrupted(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.troubleBatches[key]
	if b == nil {
		return
	}
	delete(p.troubleBatches, key)
	for _, member := range b.members {
		s := p.sessions[member]
		if s.GetTrouble().GetKind() == interruptedTrouble && interruptPushKey(s) == key &&
			!paneUnverified(s) && !p.h.paneUnverifiedNow(member) && userTrouble(s) {
			if p.h.claimTroubleNotice("interrupt_push:"+key, s.Trouble.SinceMs) {
				p.pushTroubleLocked(s)
			}
			return
		}
	}
}

func (p *pusher) pushTroubleLocked(s *pb.SessionSummary) {
	tr := s.Trouble
	size := tr.BatchSize
	if tr.Kind == interruptedTrouble && tr.BatchId != "" {
		key := interruptPushKey(s)
		for skey, member := range p.sessions {
			if size > 1 && member.GetTrouble().GetKind() == interruptedTrouble && interruptPushKey(member) == key &&
				(paneUnverified(member) || p.h.paneUnverifiedNow(skey)) {
				size--
			}
		}
	}
	data := p.base("trouble", s, p.machines[s.Ref.MachineId])
	data["agent"] = clip(redactSecrets(s.Agent))
	data["since_ms"] = strconv.FormatInt(tr.SinceMs, 10)
	data["batch_size"] = strconv.FormatUint(uint64(size), 10)
	collapse := "t:" + sessionKey(s.Ref)
	if tr.Kind == stalledTrouble {
		data["trouble_kind"] = "stalled"
		data["text"] = fmt.Sprintf("%d 分钟没有进展", stallMinutes(tr, p.h.now()))
	} else {
		data["trouble_kind"] = "interrupted"
		data["text"] = "工作中中断了"
		if size > 1 {
			data["text"] = fmt.Sprintf("%d 个会话中断", size)
			if tr.BatchId != "" {
				collapse = "b:" + tr.BatchId
			}
		}
	}
	p.h.sendPush(PushMessage{Data: data, CollapseKey: collapse, TTL: cardTTL}, func(t PushTarget) bool {
		return !t.Prefs.GetMuteNeedsYou()
	})
}
