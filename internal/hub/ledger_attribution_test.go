package hub

import (
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestLedgerAgentAndClientEntryAttribution(t *testing.T) {
	r := newTeamRig(t)
	s := ledgerSession("claude:writer", "example.com/team/repo", "/home/me/repo")
	s.Title = "Parser"
	seedProject(t, r.testHub, "native", s.Cwd, s.GetRepoKey())
	r.put(t, s)
	project := waitProject(t, r.testHub, s.SessionId)

	reply, err := r.team(t, s.SessionId, &pb.TeamRequest{Op: &pb.TeamRequest_Ledger{Ledger: &pb.AgentLedgerRequest{
		Operation: &pb.AgentLedgerRequest_Add{Add: &pb.AddLedgerEntry{Text: "agent note"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	agent := reply.GetLedger().GetEntry()
	if agent.GetSource() != pb.LedgerSource_LEDGER_SOURCE_SESSION || agent.GetRef() != r.skey(s.SessionId) || agent.GetText() != "Parser: agent note" {
		t.Fatalf("agent entry: %v", agent)
	}

	owner := ledgerClient(t, r.testHub, ledgerOwner)
	user := callLedger(t, owner, addLedgerRequest(project, "user note")).GetLedgerEntry()
	if user.GetSource() != pb.LedgerSource_LEDGER_SOURCE_USER || user.GetRef() != "" || user.GetText() != "user note" {
		t.Fatalf("client entry: %v", user)
	}
	page := callLedger(t, owner, ledgerPageRequest(project, "", "", 2)).GetLedgerPageReply()
	if len(page.Entries) != 2 || page.Entries[1].GetRef() != agent.GetRef() {
		t.Fatalf("persisted entries: %v", page)
	}
}
