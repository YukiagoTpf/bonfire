package runtimeenv

import (
	"context"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type settingsReplayUplink struct {
	reports []*pb.ItemsReport
}

func (u *settingsReplayUplink) Notify(_ context.Context, ev *pb.Envelope) error {
	if rep := ev.GetItemsReport(); rep != nil {
		u.reports = append(u.reports, rep)
	}
	return nil
}

func TestReplayStartupSettingsAfterHistoryBinds(t *testing.T) {
	ctx := context.Background()
	e, _, s := endingEnv(t, &endingAdapter{})
	delete(e.sessions, s.id)
	s.ref = runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "thread-1"}
	s.id, s.historyID = s.ref.SessionID(), s.key
	e.sessions[s.id] = s
	up := &settingsReplayUplink{}
	e.uplink = up

	// Codex can emit MCP startup status before the thread's history is bound.
	e.handleEvent(ctx, s, nil, nil, runtime.SessionMetaEvent{
		McpServers: []runtime.McpServerStatus{{Name: "server", Status: "connecting"}},
	})
	e.handleEvent(ctx, s, nil, nil, runtime.SessionBoundEvent{Ref: s.ref, HistoryID: s.ref.NativeID})
	e.handleEvent(ctx, s, nil, nil, runtime.SessionMetaEvent{
		Model:          "test-model",
		Effort:         "xhigh",
		PermissionMode: "untrusted",
		SandboxMode:    "danger-full-access",
		CostUSDDelta:   0.01,
	})
	if len(up.reports) != 2 || up.reports[0].History == up.reports[1].History {
		t.Fatalf("expected a metadata-only history transition, got %v", up.reports)
	}
	ack := &pb.ItemsAck{EnvId: e.id, SessionId: s.id, History: up.reports[0].History, Resync: true, NextSeq: 1}
	e.handleItemsAck(ctx, ack)
	if len(up.reports) != 3 {
		t.Fatalf("got %d reports, want a settings replay before the first turn", len(up.reports))
	}
	rep := up.reports[2]
	meta := rep.GetMeta()
	if rep.History != s.historyID || !rep.Rewritten || rep.Cursor != "" || len(rep.Items) != 0 ||
		meta.GetModel() != "test-model" || meta.GetEffort() != "xhigh" ||
		meta.GetPermissionMode() != "untrusted:danger-full-access" || meta.GetSandboxMode() != "danger-full-access" ||
		meta.GetCostUsd() != 0 {
		t.Fatalf("settings replay = %v", rep)
	}

	// A metadata-only replay must never erase items the hub already holds.
	ack.Cursor, ack.NextSeq = "3", 4
	e.handleItemsAck(ctx, ack)
	if len(up.reports) != 3 {
		t.Fatalf("metadata-only resync sent a rewrite over an existing transcript: %v", up.reports[3:])
	}
}
