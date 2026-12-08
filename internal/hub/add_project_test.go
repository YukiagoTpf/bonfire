package hub

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

func projectClient(t *testing.T, h *testHub, role pb.DeviceRole) *fakeClient {
	t.Helper()
	c, _ := h.clientWith(t, role, func(m *pb.ClientHello) {
		m.Capabilities = []string{protocol.CapLedger, protocol.CapAddProject}
	})
	return c
}

func folderDaemon(t *testing.T, h *testHub, checks map[string]*pb.FolderCheck) *fakeDaemon {
	t.Helper()
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Capabilities = append(m.Capabilities, protocol.CapAddProject, protocol.CapLedgerSync)
		for _, env := range m.Envs {
			env.Caps = []string{protocol.EnvCapFolders}
		}
	})
	d.mu.Lock()
	d.onRequest = func(e *pb.Envelope) (*pb.Envelope, error) {
		if q := e.GetCheckFolder(); q != nil && (q.EnvId == "native" || q.EnvId == "runtime") {
			if f := checks[q.Dir]; f != nil {
				return &pb.Envelope{Body: &pb.Envelope_FolderCheck{FolderCheck: f}}, nil
			}
			return nil, protocol.Errorf(q.Dir, "folder check failed")
		}
		if q := e.GetBrowseFolders(); q != nil && q.MachineId == h.dev.ID && q.EnvId == "native" {
			return &pb.Envelope{Body: &pb.Envelope_FolderList{FolderList: &pb.FolderList{Folders: []*pb.FolderEntry{
				{Path: q.Path, Branch: "work"}, {Path: q.Path + "/child", ProjectId: "untrusted"},
			}}}}, nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	return d
}

func addFolderRequest(machine, env, dir string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_AddProject{AddProject: &pb.AddProject{MachineId: machine, EnvId: env, Dir: dir}}}
}

func browseFolderRequest(machine, env, dir string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_BrowseFolders{BrowseFolders: &pb.BrowseFolders{MachineId: machine, EnvId: env, Path: dir}}}
}

func TestAddProjectFolderIdentity(t *testing.T) {
	h := newTestHub(t)
	const root = "/home/me/code"
	checks := map[string]*pb.FolderCheck{
		root:          {Dir: root, RepoRoot: root, RepoKey: repogit.RemoteKey("git@Forge.Example.com:group/sub/repo.git")},
		root + "/app": {Dir: root + "/app", RepoRoot: root, RepoKey: "forge.example.com/group/sub/repo", Branch: "work"},
		"/copy":       {Dir: "/copy", RepoRoot: "/copy", RepoKey: "forge.example.com/group/sub/repo"},
		"/port":       {Dir: "/port", RepoRoot: "/port", RepoKey: repogit.RemoteKey("https://Forge.Example.com:8443/group/repo.git")},
		"/ssh":        {Dir: "/ssh", RepoRoot: "/ssh", RepoKey: repogit.RemoteKey("ssh://user@Forge.Example.com/group/another.git")},
		"/alias":      {Dir: "/alias", RepoRoot: "/physical/checkout", RepoKey: "forge.example.com/group/sub/repo"},
		"/bare":       {Dir: "/bare", RepoRoot: "/bare", RepoKey: "local:" + h.dev.ID + ":/bare"},
		"/notes":      {Dir: "/notes"},
	}
	folderDaemon(t, h, checks)
	c := projectClient(t, h, ledgerOwner)
	ids := map[string]bool{}
	for _, dir := range []string{root, root + "/app", "/copy", "/port", "/ssh", "/alias", "/bare", "/notes"} {
		p := callLedger(t, c, addFolderRequest(h.dev.ID, "native", dir)).GetProject()
		remote := map[string]string{root: "forge.example.com/group/sub/repo", root + "/app": "forge.example.com/group/sub/repo", "/copy": "forge.example.com/group/sub/repo", "/alias": "forge.example.com/group/sub/repo", "/port": "forge.example.com:8443/group/repo", "/ssh": "forge.example.com/group/another"}[dir]
		if p == nil || p.Name != dir[strings.LastIndex(dir, "/")+1:] || p.Remote != remote || ids[p.Id] ||
			!slices.Equal(p.Keys, []string{"dir:" + h.dev.ID + ":native:" + dir}) || len(p.Locations) != 1 || p.Locations[0].Dir != dir {
			t.Fatalf("added %q: %v", dir, p)
		}
		ids[p.Id] = true
		again := callLedger(t, c, addFolderRequest(h.dev.ID, "native", dir)).GetProject()
		if !proto.Equal(p, again) {
			t.Fatalf("retry changed %v to %v", p, again)
		}
		list := callLedger(t, c, browseFolderRequest(h.dev.ID, "native", dir)).GetFolderList()
		if len(list.GetFolders()) != 2 || list.Folders[0].ProjectId != p.Id || list.Folders[0].Branch != "work" || list.Folders[1].ProjectId != "" {
			t.Fatalf("folder listing for %s: %v", dir, list)
		}
	}
}

func seedProject(t *testing.T, h *testHub, env, dir, remote string) *pb.Project {
	t.Helper()
	loc := &pb.ProjectLocation{MachineId: h.dev.ID, EnvId: env, Dir: dir}
	name := dir[strings.LastIndex(dir, "/")+1:]
	p := &pb.Project{Id: ledgerID(), Name: name, Keys: []string{"dir:" + h.dev.ID + ":" + env + ":" + dir}, Remote: remote, Locations: []*pb.ProjectLocation{loc}}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.publishWithLocked([]proto.Message{p}, nil, nil); err != nil {
		t.Fatal(err)
	}
	h.retainProject(&h.ledger.projectIndex, p)
	return p
}

func TestProjectSmithByID(t *testing.T) {
	r := newTeamRig(t)
	a := seedProject(t, r.testHub, "native", "/first/app", "")
	b := seedProject(t, r.testHub, "native", "/second/app", "")
	ask := func(project string) *pb.KeeperReply {
		t.Helper()
		res, err := r.askKeeper(&pb.AskKeeper{Project: project, Text: "work"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first, second := ask(a.Id), ask(b.Id)
	if !first.Started || !second.Started || first.Keeper.ProjectId != a.Id || second.Keeper.ProjectId != b.Id {
		t.Fatal(first, second)
	}
	if (<-r.starts).Cwd != "/first/app" || (<-r.starts).Cwd != "/second/app" {
		t.Fatal("wrong Smith location")
	}
	if next := ask(a.Id); next.Started || next.Keeper.Ref.SessionId != first.Keeper.Ref.SessionId {
		t.Fatal(next)
	}
	if _, err := r.askKeeper(&pb.AskKeeper{Project: "app", Text: "work"}); code(err) != protocol.CodeInvalid {
		t.Fatal("ambiguous name", err)
	}
}

func TestAskKeeperProjectIDOnWire(t *testing.T) {
	r := newTeamRig(t)
	first := seedProject(t, r.testHub, "native", "/first/app", "")
	second := seedProject(t, r.testHub, "native", "/second/app", "")
	c := ledgerClient(t, r.testHub, ledgerOwner)
	ask := func(id, name string) (*pb.KeeperReply, error) {
		reply, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_AskKeeper{AskKeeper: &pb.AskKeeper{ProjectId: id, Project: name, Text: "work"}}})
		return reply.GetKeeperReply(), err
	}
	for _, tc := range []struct {
		project    *pb.Project
		legacyName string
	}{{first, "app"}, {second, ""}} {
		t.Run(tc.project.Locations[0].Dir, func(t *testing.T) {
			got, err := ask(tc.project.Id, tc.legacyName)
			if err != nil || !got.GetStarted() || got.GetKeeper().GetProjectId() != tc.project.Id {
				t.Fatalf("start by project_id: %v, %v", got, err)
			}
			start := <-r.starts
			loc := tc.project.Locations[0]
			if start.MachineId != loc.MachineId || start.EnvId != "runtime" || start.Cwd != loc.Dir || start.Workspace != tc.project.Name {
				t.Fatalf("Smith started at %v, want %v", start, loc)
			}
		})
	}
	// Even a name containing the other project's valid id cannot redirect a message.
	got, err := ask(first.Id, second.Id)
	if err != nil || got.GetStarted() || got.GetKeeper().GetProjectId() != first.Id {
		t.Fatalf("reuse by project_id: %v, %v", got, err)
	}
	if sent := <-r.d.sends; sent.Session.SessionId != got.Keeper.Ref.SessionId || sent.Text != "work" {
		t.Fatal(sent)
	}
	if _, err := ask("missing-id", first.Id); code(err) != protocol.CodeNotFound {
		t.Fatalf("unknown id fell back to the legacy field: %v", err)
	}
}

func TestLegacyAskKeeperUnaddedFolder(t *testing.T) {
	r := newTeamRig(t)
	seedProject(t, r.testHub, "native", "/added/app", "")
	r.put(t, &pb.DaemonSession{SessionId: "writer", Cwd: "/unadded/app", WorkspaceName: "app", HostStatus: pb.HostStatus_HOST_STATUS_IDLE})
	waitFor(t, "unassigned session", func() bool { return r.sum("writer") != nil })
	c := ledgerClient(t, r.testHub, ledgerOwner)
	_, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_AskKeeper{AskKeeper: &pb.AskKeeper{Project: "app", MachineId: r.dev.ID, EnvId: "native", Cwd: "/unadded/app", Text: "work"}}})
	if code(err) != protocol.CodeInvalid || !strings.Contains(err.Error(), "add the folder as a project first") {
		t.Fatalf("legacy unadded folder: %v", err)
	}
	if len(r.starts) != 0 || len(r.d.sends) != 0 {
		t.Fatal("routed a request for an unadded folder")
	}
}

func TestAskKeeperProjectStartFolder(t *testing.T) {
	r := newTeamRig(t)
	for _, tc := range []struct {
		label        string
		machine, cwd bool
		wantSubdir   bool
	}{
		{"machine only", true, false, false},
		{"cwd only", false, true, false},
		{"machine and cwd", true, true, true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			root := "/projects/" + strings.ReplaceAll(tc.label, " ", "-")
			project := seedProject(t, r.testHub, "native", root, "")
			q := &pb.AskKeeper{ProjectId: project.Id, Text: "work"}
			if tc.machine {
				q.MachineId = r.dev.ID
			}
			if tc.cwd {
				q.Cwd = root + "/subdir"
			}
			got, err := r.askKeeper(q)
			if err != nil || !got.GetStarted() {
				t.Fatalf("start: %v, %v", got, err)
			}
			want := root
			if tc.wantSubdir {
				want = q.Cwd
			}
			start := <-r.starts
			if start.Cwd != want || start.EnvId != "runtime" || start.MachineId != r.dev.ID {
				t.Fatalf("started at %v, want %s", start, want)
			}
		})
	}
}

func TestMergeProjectKeepsOnlyTargetFolder(t *testing.T) {
	h := newTestHub(t)
	a := seedProject(t, h, "native", "/a", "")
	b := seedProject(t, h, "native", "/b", "")
	got := callLedger(t, ledgerClient(t, h, ledgerOwner), &pb.Envelope{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{SourceId: a.Id, TargetId: b.Id}}}).GetProject()
	if len(got.Locations) != 1 || got.Locations[0].Dir != "/b" || !slices.Equal(got.Keys, b.Keys) {
		t.Fatal(got)
	}
}

func TestAddProjectNegotiationAndErrors(t *testing.T) {
	h := newTestHub(t)
	for _, tc := range []struct {
		role pb.DeviceRole
		caps []string
		want bool
	}{
		{ledgerOwner, []string{protocol.CapAddProject, protocol.CapLedger}, true},
		{ledgerLimited, []string{protocol.CapAddProject, protocol.CapLedger}, false},
		{ledgerOwner, []string{protocol.CapLedger}, false},
	} {
		_, w := h.clientWith(t, tc.role, func(m *pb.ClientHello) { m.Capabilities = tc.caps })
		if protocol.HasCap(w.Capabilities, protocol.CapAddProject) != tc.want {
			t.Errorf("Welcome for %v/%v: %v", tc.role, tc.caps, w.Capabilities)
		}
	}
	check := func(c *fakeClient, env, want string) {
		t.Helper()
		for _, q := range []*pb.Envelope{addFolderRequest(h.dev.ID, env, "/one"), browseFolderRequest(h.dev.ID, env, "")} {
			if _, err := c.call(t, q); code(err) != want {
				t.Errorf("%T: got %v, want %s", q.Body, err, want)
			}
		}
	}
	owner := projectClient(t, h, ledgerOwner)
	check(projectClient(t, h, ledgerLimited), "native", protocol.CodeForbidden)
	check(owner, "native", protocol.CodeEnvOffline)
	old := h.connectWith(t, func(m *pb.DaemonHello) { m.Envs[0].Caps = []string{protocol.EnvCapFolders} })
	check(owner, "native", protocol.CodeUnsupported)
	old.disconnect()
	noFolders := h.connectWith(t, func(m *pb.DaemonHello) { m.Capabilities = []string{protocol.CapAddProject} })
	check(owner, "native", protocol.CodeUnsupported)
	noFolders.disconnect()
	folderDaemon(t, h, nil)
	check(owner, "missing-env", protocol.CodeEnvOffline)
	check(ledgerClient(t, h, ledgerOwner), "native", protocol.CodeUnsupported)
	for _, want := range []string{protocol.CodeForbidden, protocol.CodeNotFound, protocol.CodeInvalid} {
		if _, err := owner.call(t, addFolderRequest(h.dev.ID, "native", want)); code(err) != want {
			t.Errorf("CheckFolder: %v, want %s", err, want)
		}
	}
}

type projectMirror struct{ *mirror }

func (*projectMirror) supportsLedger() bool { return true }
func watchProjects(t *testing.T, h *testHub) *projectMirror {
	t.Helper()
	m := &projectMirror{newMirror()}
	if err := h.subscribeFleet(m, 0); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestProjectDirectoryAttach(t *testing.T) {
	h := newTestHub(t)
	fleet := watchProjects(t, h)
	const root = "/work/app"
	child := root + "/pkg"
	d := folderDaemon(t, h, map[string]*pb.FolderCheck{root: {Dir: root}, child: {Dir: child}})
	s := ledgerSession("one", "example.com/team/repo", child+"/src")
	sibling := ledgerSession("two", "", root+"le")
	plain := ledgerSession("three", "", root)
	plain.RepoKey = nil
	ended := ledgerSession("ended", "", child+"/history")
	ended.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
	fire := ledgerSession("fire-history", "", child)
	fire.HostStatus, fire.TeamRole = pb.HostStatus_HOST_STATUS_NOT_RUNNING, fireKeeperRole
	d.send(t, sessionsReport(s, sibling, plain, ended, fire))
	waitFor(t, "initial report", func() bool { return fleet.session(h.skey("three")) != nil })
	h.mu.Lock()
	if len(h.ledger.projects) != 0 {
		t.Errorf("session report created %d projects", len(h.ledger.projects))
	}
	h.mu.Unlock()
	c := projectClient(t, h, ledgerOwner)
	parent := callLedger(t, c, addFolderRequest(h.dev.ID, "native", root)).GetProject()
	nested := callLedger(t, c, addFolderRequest(h.dev.ID, "native", child)).GetProject()
	for id, want := range map[string]string{"one": nested.Id, "two": "", "three": parent.Id, "ended": nested.Id, "fire-history": ""} {
		sum := fleet.session(h.skey(id))
		if sum.ProjectId != want {
			t.Errorf("%s project %q, want %q", id, sum.ProjectId, want)
		}
	}
	if fleet.session(h.skey("one")).RepoKey != s.GetRepoKey() {
		t.Fatal("lost repository info")
	}
	restarted := reloadHub(t, h.store)
	if got := restarted.sessions[h.skey("ended")].sum; got.ProjectId != nested.Id || running(got) {
		t.Fatalf("persisted ended session: %v", got)
	}
	restarted.sessionsReport(&daemonConn{dev: h.dev}, &pb.SessionsReport{EnvId: "native", Sessions: []*pb.DaemonSession{{SessionId: "new", Cwd: child + "/deep"}, {SessionId: "fire", Cwd: child, TeamRole: fireKeeperRole}}})
	if got := restarted.sessions[h.skey("new")].sum.ProjectId; got != nested.Id {
		t.Errorf("after restart: %q", got)
	}
	if got := restarted.sessions[h.skey("fire")].sum.ProjectId; got != "" {
		t.Errorf("Fire Keeper attached: %q", got)
	}
}

func TestProjectWindowsPaths(t *testing.T) {
	h := newTestHub(t)
	fleet := watchProjects(t, h)
	const root = `C:\Work\App`
	const unc = `\\server\Share\Work`
	d := folderDaemon(t, h, map[string]*pb.FolderCheck{root: {Dir: root}, "c:/WORK/app": {Dir: "c:/WORK/app"}, unc: {Dir: unc}})
	c := projectClient(t, h, ledgerOwner)
	p := callLedger(t, c, addFolderRequest(h.dev.ID, "native", root)).GetProject()
	if again := callLedger(t, c, addFolderRequest(h.dev.ID, "native", "c:/WORK/app")).GetProject(); again.Id != p.Id {
		t.Fatal(again)
	}
	share := callLedger(t, c, addFolderRequest(h.dev.ID, "native", unc)).GetProject()
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "win", Cwd: "c:/WORK/app/sub"}, &pb.DaemonSession{SessionId: "unc", Cwd: "//SERVER/Share/work/sub"}, &pb.DaemonSession{SessionId: "other", Cwd: `c:\work\application`}))
	waitFor(t, "windows sessions", func() bool { return fleet.session(h.skey("other")) != nil })
	if fleet.session(h.skey("win")).ProjectId != p.Id || fleet.session(h.skey("unc")).ProjectId != share.Id || fleet.session(h.skey("other")).ProjectId != "" {
		t.Fatal("Windows directory membership")
	}
	dirs := projectDirs{
		projectDir{"m", "e", directoryPath("C:/")}:            "drive",
		projectDir{"m", "e", directoryPath("/")}:              "posix",
		projectDir{"m", "e", directoryPath("//SERVER/Share")}: "share",
	}
	for dir, want := range map[string]string{"C:/../notes": "drive", "D:/notes": "", "//server/share/../notes": "share", "//other/volume": "", "/other": "posix"} {
		if id := dirs.deepest("m", "e", dir); id != want {
			t.Errorf("owner for %q: got %q, want %q", dir, id, want)
		}
	}
}

func TestProjectContextAndCommitFanout(t *testing.T) {
	h := newTestHub(t)
	const remote = "example.com/group/repo"
	longLocal := "/local" + strings.Repeat("/abcdefghij", 100)
	localKey := "local:" + h.dev.ID + ":" + longLocal
	d := folderDaemon(t, h, map[string]*pb.FolderCheck{"/repo": {Dir: "/repo", RepoRoot: "/repo", RepoKey: remote}, "/repo/sub": {Dir: "/repo/sub", RepoRoot: "/repo", RepoKey: remote}, "/repo2": {Dir: "/repo2", RepoRoot: "/repo2", RepoKey: remote}, longLocal: {Dir: longLocal, RepoRoot: longLocal, RepoKey: localKey}})
	c := projectClient(t, h, ledgerOwner)
	add := func(dir string) string {
		return callLedger(t, c, addFolderRequest(h.dev.ID, "native", dir)).GetProject().Id
	}
	brief := func(dir, key string) string {
		t.Helper()
		resp, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ProjectContextRequest{ProjectContextRequest: &pb.ProjectContextRequest{EnvId: "native", Dir: dir, RepoKey: key}}})
		if err != nil {
			t.Fatal(err)
		}
		return resp.GetProjectContextReply().GetBrief()
	}
	callLedger(t, c, addLedgerRequest(add(longLocal), "local note"))
	if !strings.Contains(brief(longLocal, localKey), "local note") {
		t.Fatal("local repository key hid the project")
	}
	a := add("/repo")
	callLedger(t, c, addLedgerRequest(a, "root note"))
	if !strings.Contains(brief("", remote), "root note") {
		t.Fatal("legacy unique remote")
	}
	b, other := add("/repo/sub"), add("/repo2")
	callLedger(t, c, addLedgerRequest(b, "sub note"))
	if brief("", remote) != "" || !strings.Contains(brief("/repo/sub/edit", ""), "sub note") || brief("/else", remote) != "" {
		t.Fatal("directory or ambiguous legacy context")
	}
	for range 2 {
		_, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ReportGitCommits{ReportGitCommits: &pb.ReportGitCommits{EnvId: "native", RepoRoot: "/repo", RepoKey: remote, Commits: []*pb.GitCommit{{Id: strings.Repeat("a", 40), Subject: "commit"}}}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]int{a: 2, b: 2, other: 0} {
		if n := len(callLedger(t, c, ledgerPageRequest(id, "", "", 0)).GetLedgerPageReply().Entries); n != want {
			t.Errorf("project %s has %d entries, want %d", id, n, want)
		}
	}
}
