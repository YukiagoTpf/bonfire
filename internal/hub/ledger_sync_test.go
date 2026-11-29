package hub

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestLedgerSyncRootCommitsAndContext(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) { m.Capabilities = append(m.Capabilities, protocol.CapLedgerSync) })
	if !protocol.HasCap(d.welcome.Capabilities, protocol.CapLedgerSync) {
		t.Fatal(d.welcome)
	}
	const root, key = "/home/me/repo", "example.com/team/repo"
	s1, s2 := ledgerSession("claude:a", key, root+"/web"), ledgerSession("claude:b", key, root+"/server")
	s1.RepoRoot, s2.RepoRoot = proto.String(root), proto.String(root)
	d.send(t, sessionsReport(s1, s2))
	p := waitProject(t, h, s2.SessionId)
	h.mu.Lock()
	locs := h.ledger.projects[p].Locations
	h.mu.Unlock()
	if len(locs) != 1 || locs[0].Dir != root {
		t.Fatal(locs)
	}

	report := func(dir string) error {
		_, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ReportGitCommits{ReportGitCommits: &pb.ReportGitCommits{
			EnvId: "native", RepoKey: key, RepoRoot: dir, Commits: []*pb.GitCommit{
				{Id: strings.Repeat("a", 40), AtMs: 1234, Subject: "Add parser", Author: "Test Author"},
			},
		}}})
		return err
	}
	if err := report(root + "/web"); code(err) != protocol.CodeNotFound {
		t.Fatal(err)
	}
	for range 2 {
		if err := report(root); err != nil {
			t.Fatal(err)
		}
	}
	c := ledgerClient(t, h, ledgerOwner)
	entries := callLedger(t, c, ledgerPageRequest(p, "", "", 0)).GetLedgerPageReply().Entries
	if len(entries) != 1 || entries[0].Text != "Add parser (Test Author)" || entries[0].Source != pb.LedgerSource_LEDGER_SOURCE_GIT || entries[0].AtMs != 1234 {
		t.Fatal(entries)
	}
	for _, n := range []*pb.LedgerNote{
		{Title: "Reviewed first", Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Reviewed: true, Body: "durable facts"},
		{Title: "Draft second", Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_OPEN, Body: "pending facts"},
	} {
		callLedger(t, c, saveLedgerRequest(p, n))
	}
	context := func(delta bool, since string) *pb.ProjectContextReply {
		t.Helper()
		q := &pb.ProjectContextRequest{EnvId: "native", RepoKey: key, Delta: delta, SinceId: since}
		reply, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ProjectContextRequest{ProjectContextRequest: q}})
		if err != nil {
			t.Fatal(err)
		}
		return reply.GetProjectContextReply()
	}
	sum := context(false, "")
	want := "[reviewed note] Reviewed first: durable facts\n[note] Draft second: pending facts\n[git] Add parser (Test Author)"
	if sum.GetBrief() != want || sum.GetLastId() != entries[0].Id {
		t.Fatal(sum)
	}
	callLedger(t, c, saveLedgerRequest(p, &pb.LedgerNote{
		Title: "Large reviewed note", Kind: pb.LedgerNoteKind_LEDGER_NOTE_KIND_DECISION, Reviewed: true, Body: strings.Repeat("字", 2000),
	}))
	if got := context(false, "").GetBrief(); utf8.RuneCountInString(got) > 2000 {
		t.Fatalf("brief exceeded the cap: %d characters", utf8.RuneCountInString(got))
	}
	for i := range 33 {
		callLedger(t, c, addLedgerRequest(p, fmt.Sprintf("line %d", i)))
	}
	first := context(true, sum.LastId)
	if len(first.Entries) != 30 || first.Entries[0].Text != "line 0" || first.Entries[29].Text != "line 29" {
		t.Fatal(first)
	}
	rest := context(true, first.LastId)
	if len(rest.Entries) != 3 || rest.Entries[2].Text != "line 32" {
		t.Fatal(rest)
	}
	fromStale := context(true, "a-cursor-from-another-project")
	if len(fromStale.Entries) != 30 || fromStale.Entries[0].Text != "line 3" || fromStale.LastId != rest.LastId {
		t.Fatal(fromStale)
	}
}

func TestLedgerSyncProjectRootPaths(t *testing.T) {
	for _, p := range []string{"/home/me/repo", "/mnt/c/source", `C:\source\repo`, "D:/source/repo", `\\server\share\repo`} {
		if !validProjectRoot(p) {
			t.Errorf("rejected absolute repository root %q", p)
		}
	}
	for _, p := range []string{"", "source/repo", `C:relative`, "/path\nother"} {
		if validProjectRoot(p) {
			t.Errorf("accepted invalid repository root %q", p)
		}
	}
}
