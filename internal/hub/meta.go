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
	for dst, v := range map[*string]string{&sum.Model: m.Model, &sum.Effort: m.Effort, &sum.PermissionMode: m.PermissionMode} {
		if v != "" {
			*dst = v
		}
	}
	if m.ContextTokens > 0 {
		sum.ContextTokens = m.ContextTokens
	}
	if m.ContextWindow > 0 {
		sum.ContextWindow = m.ContextWindow
	}
	sum.CostUsd += m.CostUsd
}

// mergeQuotas keeps the newest report of each of an account's limits on
// the machine, and tells whether that changed anything.
func mergeQuotas(m *pb.Machine, quotas []*pb.Quota) bool {
	changed := false
	for _, q := range quotas {
		i := -1
		for k, old := range m.Quotas {
			if old.Agent == q.Agent && old.WindowMinutes == q.WindowMinutes {
				i = k
			}
		}
		switch {
		case i < 0:
			m.Quotas = append(m.Quotas, proto.Clone(q).(*pb.Quota))
			changed = true
		case q.UpdatedAtMs >= m.Quotas[i].UpdatedAtMs && !proto.Equal(q, m.Quotas[i]):
			m.Quotas[i] = proto.Clone(q).(*pb.Quota)
			changed = true
		}
	}
	return changed
}
