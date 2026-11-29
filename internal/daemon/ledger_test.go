package daemon

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestLedgerRequiresSessionToken(t *testing.T) {
	rig := newTeamRig(t)
	hub := &hubFake{}
	if err := rig.env.Attach(rig.ctx, hub, nil); err != nil {
		t.Fatal(err)
	}
	rig.act.SetRuntimeCaller(func(token string) (string, string, bool) {
		return "runtime", "claude:caller", token == "test-session-token"
	})
	op := teamOp(t, &pb.TeamRequest{Op: &pb.TeamRequest_Ledger{Ledger: &pb.AgentLedgerRequest{
		Operation: &pb.AgentLedgerRequest_Page{Page: &pb.LedgerPage{}},
	}}})
	req := TeamLocalRequest{Pane: "w1:p1", EnvID: "native", SessionID: "forged", Op: op}
	if res := rig.act.Team(rig.ctx, req); !strings.Contains(res.Error, "require a session token") || hub.last() != nil {
		t.Fatal(res.Error)
	}
	req.SessionToken = "bad"
	if res := rig.act.Team(rig.ctx, req); !strings.Contains(res.Error, "invalid session token") || hub.last() != nil {
		t.Fatal(res.Error)
	}
	req.SessionToken = "test-session-token"
	if res := rig.act.Team(rig.ctx, req); res.Error != "" {
		t.Fatal(res.Error)
	}
	if got := hub.last(); got.GetEnvId() != "runtime" || got.GetSessionId() != "claude:caller" || got.GetLedger().GetPage() == nil {
		t.Fatal(got)
	}

	hub.reply = func(*pb.TeamRequest) (*pb.Envelope, error) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "only Fire Keeper")
	}
	if res := rig.act.Team(rig.ctx, req); res.ErrorCode != protocol.CodeForbidden || res.Error != "only Fire Keeper" {
		t.Fatalf("hub error: %+v", res)
	}
}
