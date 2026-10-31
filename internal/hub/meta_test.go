package hub

import (
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestSessionMeta(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("codex:a")
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "codex:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	cursor := ""
	report := func(rewritten bool, meta *pb.SessionMeta, items ...*pb.Item) {
		prev := cursor
		cursor += "x"
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "native", SessionId: "codex:a", History: "h1", PrevCursor: prev, Cursor: cursor, Items: items, Rewritten: rewritten, Meta: meta,
		}}})
		if a := <-d.acks; a.Resync {
			t.Fatalf("ack %v", a)
		}
	}
	week := func(used float64, at int64) *pb.Quota {
		return &pb.Quota{Agent: "codex", WindowMinutes: 10080, UsedPercent: used, ResetsAtMs: 1_900_000_000_000, Plan: "pro", UpdatedAtMs: at}
	}
	compacted := &pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "compacted",
		Compaction: &pb.Compaction{Manual: true, TokensBefore: 200_000, TokensAfter: 9_000, DurationMs: 30_000}}

	report(false, &pb.SessionMeta{Model: "gpt-6", Effort: "high", PermissionMode: "on-request:workspace-write", ContextTokens: 1000, ContextWindow: 258400, CostUsd: 0.25, Quotas: []*pb.Quota{week(30, 1000)}},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "hi", TurnStart: true})
	// Later lines change some of it; an older look at the limits does not count.
	report(false, &pb.SessionMeta{Effort: "xhigh", ContextTokens: 9_000, CostUsd: 0.5, Quotas: []*pb.Quota{week(10, 500)}}, compacted)
	waitFor(t, "summary", func() bool {
		s := th.fleet.session(key)
		return s.GetEffort() == "xhigh" && s.Model == "gpt-6" && s.PermissionMode == "on-request:workspace-write" &&
			s.ContextTokens == 9_000 && s.ContextWindow == 258400 && s.Compactions == 1 && s.CostUsd == 0.75
	})
	windows := func() []*pb.Quota {
		for _, u := range th.fleet.machine(th.dev.ID).GetUsage() {
			for _, a := range u.Accounts {
				if u.Agent == "codex" && a.Id == "" {
					return a.Windows
				}
			}
		}
		return nil
	}
	waitFor(t, "quota", func() bool {
		q := windows()
		return len(q) == 1 && q[0].UsedPercent == 30
	})
	report(false, &pb.SessionMeta{Quotas: []*pb.Quota{week(35, 2000), {Agent: "codex", WindowMinutes: 300, UsedPercent: 5, UpdatedAtMs: 2000}}})
	waitFor(t, "newer quotas", func() bool {
		q := windows()
		return len(q) == 2 && q[0].UsedPercent == 35 && q[1].WindowMinutes == 300
	})

	// The compaction shows in its turn.
	turns, _ := th.store.Turns(key, 0, 1)
	var step *pb.Step
	for _, s := range turns[0].Steps {
		if s.Kind == pb.StepKind_STEP_KIND_NOTICE {
			step = s
		}
	}
	if step.GetLabel() != "compacted" || step.GetCompaction().GetTokensAfter() != 9_000 {
		t.Fatalf("step %v", step)
	}

	// A rewritten transcript counts again from its start.
	cursor = ""
	report(true, &pb.SessionMeta{CostUsd: 0.1}, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "hi", TurnStart: true})
	waitFor(t, "rewritten", func() bool {
		s := th.fleet.session(key)
		return s.Compactions == 0 && s.CostUsd == 0.1 && s.Model == "gpt-6"
	})
}

// A gateway's accounts replace what the machine had for the agent; each
// session learns its account.
func TestUsageReport(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	key := th.skey("claude:a")
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })
	report := func(accounts ...*pb.Account) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_UsageReport{UsageReport: &pb.UsageReport{
			EnvId: "native", Usage: []*pb.AgentUsage{{Agent: "claude", Accounts: accounts, TodayCostUsd: 27.77}},
			SessionAccounts: map[string]string{"claude:a": "b1e"},
		}}})
	}
	max := &pb.Account{Id: "b1e", Provider: "claude", Plan: "max", State: "available",
		Windows: []*pb.Quota{{WindowMinutes: 300, UsedPercent: 6}, {WindowMinutes: 10080, UsedPercent: 44}, {WindowMinutes: 10080, UsedPercent: 0, Model: "Fable"}}}
	pro := &pb.Account{Id: "782", Provider: "claude", Plan: "pro", State: "restricted", AvailableAtMs: 1_900_000_000_000}
	report(max, pro)
	waitFor(t, "accounts", func() bool {
		u := th.fleet.machine(th.dev.ID).GetUsage()
		return len(u) == 1 && len(u[0].Accounts) == 2 && u[0].TodayCostUsd == 27.77 && th.fleet.session(key).AccountId == "b1e"
	})
	report(max)
	waitFor(t, "one account left", func() bool {
		u := th.fleet.machine(th.dev.ID).GetUsage()
		return len(u) == 1 && len(u[0].Accounts) == 1
	})
}
