package hub

import (
	"fmt"
	"strings"
	"testing"
	"time"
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
	seedProject(t, h, "native", root, key)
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

func TestLedgerSyncGitDedupeIsPerProject(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) { m.Capabilities = append(m.Capabilities, protocol.CapLedgerSync) })
	upstream := ledgerSession("claude:upstream", "example.com/team/upstream", "/home/me/upstream")
	fork := ledgerSession("claude:fork", "example.com/team/fork", "/home/me/fork")
	seedProject(t, h, "native", upstream.Cwd, upstream.GetRepoKey())
	seedProject(t, h, "native", fork.Cwd, fork.GetRepoKey())
	d.send(t, sessionsReport(upstream, fork))
	upstreamID, forkID := waitProject(t, h, upstream.SessionId), waitProject(t, h, fork.SessionId)
	owner := ledgerClient(t, h, ledgerOwner)
	entries := func(project string) []*pb.LedgerEntry {
		return callLedger(t, owner, ledgerPageRequest(project, "", "", 0)).GetLedgerPageReply().GetEntries()
	}
	report := func(s *pb.DaemonSession, hash string) {
		t.Helper()
		m := &pb.ReportGitCommits{EnvId: "native", RepoKey: s.GetRepoKey(), RepoRoot: s.GetCwd(),
			Commits: []*pb.GitCommit{{Id: hash, Subject: "Shared commit"}}}
		if _, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ReportGitCommits{ReportGitCommits: m}}); err != nil {
			t.Fatal(err)
		}
	}

	shared, legacy, sourceOnly := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	h.mu.Lock()
	old := h.entry(upstreamID, pb.LedgerSource_LEDGER_SOURCE_GIT, "Legacy commit", legacy)
	err := h.appendLedgerLocked(old, "git:"+legacy)
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for _, s := range []*pb.DaemonSession{upstream, fork} {
			report(s, shared)
			report(s, legacy)
		}
	}
	if a, b := entries(upstreamID), entries(forkID); len(a) != 2 || len(b) != 2 || a[1].Id != old.Id {
		t.Fatalf("expected two entries per project and the legacy ID preserved, upstream=%v fork=%v", a, b)
	}
	report(upstream, sourceOnly)
	callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{
		SourceId: upstreamID, TargetId: forkID,
	}}})
	report(fork, sourceOnly)
	// The merged checkout no longer has a project at its old root.
	if got := entries(forkID); len(got) != 5 || got[0].Ref != sourceOnly {
		t.Fatalf("merged entries should be retained and replays ignored: %v", got)
	}
}

func TestLedgerSyncProjectContextRequiresRegisteredLocation(t *testing.T) {
	h := newTestHub(t)
	capable := func(m *pb.DaemonHello) { m.Capabilities = append(m.Capabilities, protocol.CapLedgerSync) }
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		capable(m)
		m.Envs = append(m.Envs, &pb.EnvInfo{EnvId: "wsl:Ubuntu", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: herdrHostKind, Os: "linux"})
	})
	const key = "example.com/team/project"
	s := ledgerSession("claude:project", key, "/home/me/project")
	seedProject(t, h, "native", s.Cwd, key)
	d.send(t, sessionsReport(s))
	p := waitProject(t, h, s.SessionId)
	owner := ledgerClient(t, h, ledgerOwner)
	callLedger(t, owner, addLedgerRequest(p, "project entry"))
	d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{
		EnvId: "native", Forget: []string{s.SessionId},
	}}})
	waitFor(t, "session forgotten", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.sessions[h.skey(s.SessionId)] == nil
	})

	pair, err := h.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "other machine", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := h.store.RedeemPairCode(pair, "linux")
	if err != nil {
		t.Fatal(err)
	}
	otherDaemon := h.connectDev(t, other, capable)

	for _, tt := range []struct {
		name, env, key string
		daemon         *fakeDaemon
		allowed        bool
	}{
		{"registered location with no session", "native", key, d, true},
		{"the runtime beside it, same filesystem", "runtime", key, d, true},
		{"same machine, another filesystem", "wsl:Ubuntu", key, d, false},
		{"different machine, same environment", "native", key, otherDaemon, false},
		{"unknown repository", "native", "example.com/team/unknown", d, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, delta := range []bool{false, true} {
				q := &pb.ProjectContextRequest{EnvId: tt.env, RepoKey: tt.key, Delta: delta}
				reply, err := tt.daemon.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ProjectContextRequest{ProjectContextRequest: q}})
				if err != nil {
					t.Fatal(err)
				}
				got := reply.GetProjectContextReply()
				if got == nil || (got.GetBrief() != "" || len(got.GetEntries()) != 0 || got.GetLastId() != "") != tt.allowed {
					t.Errorf("delta=%v: project context data allowed=%v, got %v", delta, tt.allowed, got)
				}
			}
		})
	}
}
