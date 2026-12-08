package hub

import (
	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// applyMeta takes what a report's lines say of the session's settings and
// use into its summary (docs/protocol.md §5).
func applyMeta(sum *pb.SessionSummary, m *pb.SessionMeta, items []*pb.Item) {
	for _, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_NOTICE && it.NoticeKind == "compacted" {
			sum.Compactions++
		}
	}
	if m == nil {
		return
	}
	for dst, v := range map[*string]string{&sum.Model: m.Model, &sum.Effort: m.Effort, &sum.PermissionMode: m.PermissionMode, &sum.SandboxMode: m.SandboxMode} {
		if v != "" {
			*dst = v
		}
	}
	if len(m.Efforts) > 0 {
		sum.Efforts = m.Efforts
	}
	if m.HasCompacting {
		sum.Compacting = m.Compacting
	}
	if m.ContextTokens > 0 {
		sum.ContextTokens = m.ContextTokens
	}
	if m.ContextWindow > 0 {
		sum.ContextWindow = m.ContextWindow
	}
	sum.CostUsd += m.CostUsd
}

// mergeQuotas keeps the newest report of each of an agent's own limits
// (Codex's, from its transcript) on the machine, and tells whether that
// changed anything.
func mergeQuotas(m *pb.Machine, quotas []*pb.Quota) bool {
	changed := false
	for _, q := range quotas {
		u := usageOf(m, q.Agent)
		acc := ownAccount(u)
		i := -1
		for k, old := range acc.Windows {
			if old.WindowMinutes == q.WindowMinutes && old.Model == q.Model {
				i = k
			}
		}
		switch {
		case i < 0:
			acc.Windows = append(acc.Windows, proto.Clone(q).(*pb.Quota))
			changed = true
		case q.UpdatedAtMs >= acc.Windows[i].UpdatedAtMs && !proto.Equal(q, acc.Windows[i]):
			acc.Windows[i] = proto.Clone(q).(*pb.Quota)
			changed = true
		}
		if q.Plan != "" && acc.Plan != q.Plan {
			acc.Plan, changed = q.Plan, true
		}
		u.UpdatedAtMs = max(u.UpdatedAtMs, q.UpdatedAtMs)
	}
	return changed
}

// applyUsage takes a gateway's report of agents' accounts in place of what
// the machine had for them.
func applyUsage(m *pb.Machine, reports []*pb.AgentUsage) bool {
	changed := false
	for _, r := range reports {
		u := usageOf(m, r.Agent)
		if !proto.Equal(u, r) {
			proto.Reset(u)
			proto.Merge(u, r)
			changed = true
		}
	}
	return changed
}

// usageOf finds or adds an agent's usage on the machine.
func usageOf(m *pb.Machine, agent string) *pb.AgentUsage {
	for _, u := range m.Usage {
		if u.Agent == agent {
			return u
		}
	}
	u := &pb.AgentUsage{Agent: agent}
	m.Usage = append(m.Usage, u)
	return u
}

// ownAccount finds or adds the agent's own account (no gateway).
func ownAccount(u *pb.AgentUsage) *pb.Account {
	for _, a := range u.Accounts {
		if a.Id == "" {
			return a
		}
	}
	a := &pb.Account{}
	u.Accounts = append(u.Accounts, a)
	return a
}

// usageReport takes a machine's accounts from its gateways, and which
// account each of its sessions is on.
func (h *Hub) usageReport(d *daemonConn, r *pb.UsageReport) {
	if !validID(r.EnvId) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var changed []proto.Message
	if m := h.machines[d.dev.ID]; m != nil && applyUsage(m, r.Usage) {
		changed = append(changed, m)
	}
	for sid, acc := range r.SessionAccounts {
		s := h.sessions[sessionKey(&pb.SessionRef{MachineId: d.dev.ID, EnvId: r.EnvId, SessionId: sid})]
		if s != nil && s.sum.AccountId != acc {
			s.sum.AccountId = acc
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
}
