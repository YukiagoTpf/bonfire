package hub

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// startSpy captures the starts and launcher lists the hub forwards.
type startSpy struct {
	starts    chan *pb.StartSession
	launchers chan *pb.ListLaunchers
}

func started(d *fakeDaemon) *startSpy {
	got := &startSpy{make(chan *pb.StartSession, 8), make(chan *pb.ListLaunchers, 8)}
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		switch m := req.GetStartSession(); {
		case m != nil:
			got.starts <- m
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
				Ref: &pb.SessionRef{EnvId: m.EnvId, SessionId: "claude:" + ledgerID()}, Agent: "claude", Cwd: m.Cwd,
				HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
			}}}, nil
		case req.GetListLaunchers() != nil:
			got.launchers <- req.GetListLaunchers()
			return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: &pb.LauncherList{}}}, nil
		case req.GetCheckFolder() != nil:
			return &pb.Envelope{Body: &pb.Envelope_FolderCheck{FolderCheck: &pb.FolderCheck{Dir: req.GetCheckFolder().Dir}}}, nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	return got
}

func reportIn(env string, sessions ...*pb.DaemonSession) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: env, Sessions: sessions}}}
}

// One folder on one filesystem is one project, whichever environment it
// was added in and whichever its sessions run in.
func TestProjectsAreOnePerFilesystem(t *testing.T) {
	h := newTestHub(t)
	const root = "/home/me/code"
	d := folderDaemon(t, h, map[string]*pb.FolderCheck{root: {Dir: root, RepoRoot: root, RepoKey: "example.com/me/code"}})
	c := projectClient(t, h, ledgerOwner)
	viaRuntime := callLedger(t, c, addFolderRequest(h.dev.ID, "runtime", root)).GetProject()
	viaNative := callLedger(t, c, addFolderRequest(h.dev.ID, "native", root)).GetProject()
	want := []string{"dir:" + h.dev.ID + ":native:" + root}
	if viaRuntime.Id != viaNative.Id || len(viaRuntime.Locations) != 1 || viaRuntime.Locations[0].EnvId != "native" || !slices.Equal(viaRuntime.Keys, want) {
		t.Fatalf("added in both environments: %v, %v", viaRuntime, viaNative)
	}
	callLedger(t, c, addLedgerRequest(viaRuntime.Id, "a note from the app"))

	// Sessions of both environments are in it, by their working directory.
	d.send(t, reportIn("native", ledgerSession("claude:term", "", root+"/src")))
	d.send(t, reportIn("runtime", ledgerSession("claude:headless", "", root+"/app")))
	waitFor(t, "both sessions in the project", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		term, headless := h.sessions[h.dev.ID+"/native/claude:term"], h.sessions[h.dev.ID+"/runtime/claude:headless"]
		return term != nil && headless != nil && term.sum.ProjectId == viaRuntime.Id && headless.sum.ProjectId == viaRuntime.Id
	})

	// So are the project context and the commits the runtime reports.
	ctx, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ProjectContextRequest{ProjectContextRequest: &pb.ProjectContextRequest{
		EnvId: "runtime", Dir: root + "/app", RepoKey: "example.com/me/code",
	}}})
	if err != nil || !strings.Contains(ctx.GetProjectContextReply().GetBrief(), "a note from the app") {
		t.Fatalf("runtime project context: %v, %v", ctx.GetProjectContextReply(), err)
	}
	if _, err := d.conn.Call(t.Context(), &pb.Envelope{Body: &pb.Envelope_ReportGitCommits{ReportGitCommits: &pb.ReportGitCommits{
		EnvId: "runtime", RepoRoot: root, RepoKey: "example.com/me/code", Commits: []*pb.GitCommit{{Id: strings.Repeat("a", 40), Subject: "ship"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if got := callLedger(t, c, ledgerPageRequest(viaRuntime.Id, "", "", 0)).GetLedgerPageReply().Entries; len(got) != 2 {
		t.Fatalf("ledger of the one project: %v", got)
	}
}

// A WSL environment and its runtime share their filesystem; the Windows
// one is another.
func TestFilesEnvWSL(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs = append(m.Envs,
			&pb.EnvInfo{EnvId: "wsl:Ubuntu", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "linux", Arch: "amd64", HostKind: herdrHostKind},
			&pb.EnvInfo{EnvId: "wsl:Ubuntu:runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "linux", Arch: "amd64", HostKind: runtimeHostKind, FilesEnvId: "wsl:Ubuntu"})
	})
	got := started(d)
	wsl := seedProject(t, h, "wsl:Ubuntu", "/home/me/wsl/proj", "")
	seedProject(t, h, "native", "/home/me/win/proj", "")
	d.send(t, reportIn("native", ledgerSession("claude:win", "", "/home/me/wsl/proj")))
	d.send(t, reportIn("wsl:Ubuntu", ledgerSession("claude:wsl", "", "/home/me/wsl/proj/src")))
	d.send(t, reportIn("wsl:Ubuntu:runtime", ledgerSession("claude:wsl-headless", "", "/home/me/wsl/proj/app")))
	waitFor(t, "wsl sessions", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.sessions[h.dev.ID+"/wsl:Ubuntu/claude:wsl"] != nil && h.sessions[h.dev.ID+"/wsl:Ubuntu:runtime/claude:wsl-headless"] != nil
	})
	h.mu.Lock()
	for env, id := range map[string]string{"wsl:Ubuntu": "claude:wsl", "wsl:Ubuntu:runtime": "claude:wsl-headless"} {
		if got := h.sessions[h.dev.ID+"/"+env+"/"+id].sum.ProjectId; got != wsl.Id {
			t.Errorf("%s/%s in project %q, want %q", env, id, got, wsl.Id)
		}
	}
	if got := h.sessions[h.dev.ID+"/native/claude:win"].sum.ProjectId; got != "" {
		t.Errorf("a Windows session in the WSL project %q", got)
	}
	h.mu.Unlock()

	// Its keeper starts in the WSL runtime, not the Windows one.
	if _, err := h.askKeeper(&pb.AskKeeper{ProjectId: wsl.Id, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if st := <-got.starts; st.EnvId != "wsl:Ubuntu:runtime" || st.Cwd != "/home/me/wsl/proj" {
		t.Fatalf("wsl keeper started at %v", st)
	}
}

// A daemon that does not report files_env_id: its "runtime" sits beside
// "native".
func TestFilesEnvOldDaemon(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Capabilities = append(m.Capabilities, protocol.CapAddProject, protocol.CapLedgerSync)
		m.Envs = []*pb.EnvInfo{
			{EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", Caps: []string{protocol.EnvCapFolders}},
			{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, Os: "darwin", Arch: "arm64", HostKind: runtimeHostKind, Caps: []string{protocol.EnvCapFolders}},
		}
	})
	got := started(d)
	c := projectClient(t, h, ledgerOwner)
	const root = "/home/me/code"
	p := callLedger(t, c, addFolderRequest(h.dev.ID, "runtime", root)).GetProject()
	if p.Locations[0].EnvId != "native" || !slices.Equal(p.Keys, []string{"dir:" + h.dev.ID + ":native:" + root}) {
		t.Fatalf("old daemon's runtime project: %v", p)
	}
	if again := callLedger(t, c, addFolderRequest(h.dev.ID, "native", root)).GetProject(); again.Id != p.Id {
		t.Fatalf("added twice: %v, %v", p, again)
	}
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: h.dev.ID, EnvId: "native", Launcher: "claude", Cwd: root,
	}}}); err != nil {
		t.Fatal(err)
	}
	if st := <-got.starts; st.EnvId != "runtime" {
		t.Fatalf("started in %v", st)
	}
}

// What a client or a team starts runs in the runtime environment sharing
// the filesystem; a plugin's environment is its own.
func TestStartsGoToTheRuntime(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs = append(m.Envs, &pb.EnvInfo{EnvId: "plugin:board", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: "plugin"})
	})
	got := started(d)
	p := seedProject(t, h, "native", "/home/me/proj", "")
	owner := h.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	start := func(env string) *pb.StartSession {
		t.Helper()
		if _, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			MachineId: h.dev.ID, EnvId: env, Launcher: "claude", Cwd: "/home/me/proj",
		}}}); err != nil {
			t.Fatal(err)
		}
		return <-got.starts
	}
	if st := start("native"); st.EnvId != "runtime" {
		t.Fatalf("client start in %v", st)
	}
	if st := start("runtime"); st.EnvId != "runtime" {
		t.Fatalf("client start in %v", st)
	}
	if st := start("plugin:board"); st.EnvId != "plugin:board" {
		t.Fatalf("plugin start moved to %v", st)
	}
	if _, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{MachineId: h.dev.ID, EnvId: "native"}}}); err != nil {
		t.Fatal(err)
	}
	if l := <-got.launchers; l.EnvId != "runtime" {
		t.Fatalf("launchers of %v", l)
	}
	if _, err := h.askKeeper(&pb.AskKeeper{ProjectId: p.Id, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if st := <-got.starts; st.EnvId != "runtime" || st.Role != pb.SessionRole_SESSION_ROLE_KEEPER {
		t.Fatalf("keeper start %v", st)
	}
	// A keeper in a terminal spawns its leader in the runtime.
	h.mu.Lock()
	h.sessions[h.dev.ID+"/native/claude:k"] = &session{sum: &pb.SessionSummary{
		Ref: &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "claude:k"}, HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
		Role: pb.SessionRole_SESSION_ROLE_KEEPER, ProjectId: p.Id, Cwd: "/home/me/proj",
	}}
	h.mu.Unlock()
	if _, err := h.teamSpawn(h.dev.ID+"/native/claude:k", &pb.TeamSpawn{Prompt: "write the parser"}); err != nil {
		t.Fatal(err)
	}
	if st := <-got.starts; st.EnvId != "runtime" || st.Role != pb.SessionRole_SESSION_ROLE_LEADER {
		t.Fatalf("leader start %v", st)
	}
}

// A machine without a runtime environment starts nothing, and says how to
// get one.
func TestStartWithoutRuntimeFails(t *testing.T) {
	h := newTestHub(t)
	d := h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs = m.Envs[:1]
		m.Envs[0].HostKind = herdrHostKind
	})
	got := started(d)
	p := seedProject(t, h, "native", "/home/me/proj", "")
	owner := h.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: h.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj",
	}}})
	if code(err) != protocol.CodeUnsupported || !strings.Contains(err.Error(), "无界面运行时环境") || !strings.Contains(err.Error(), "[runtime]") {
		t.Fatalf("client start: %v", err)
	}
	if _, err := h.askKeeper(&pb.AskKeeper{ProjectId: p.Id, Text: "hi"}); code(err) != protocol.CodeUnsupported || !strings.Contains(err.Error(), "无界面运行时环境") {
		t.Fatalf("keeper start: %v", err)
	}
	if len(got.starts) != 0 {
		t.Fatal("fell back to herdr")
	}
	// The environment still answers what is not a start.
	if _, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{MachineId: h.dev.ID, EnvId: "native"}}}); err != nil {
		t.Fatal(err)
	}
	if l := <-got.launchers; l.EnvId != "native" {
		t.Fatalf("launchers of %v", l)
	}
}

// A machine that had a runtime environment and comes back without it
// (`[runtime] enabled = false`) has none: the start is refused with the
// reason, not sent to the environment the hub remembers as offline.
func TestTurnedOffRuntimeIsNoRuntime(t *testing.T) {
	h := newTestHub(t)
	h.connect(t).disconnect()
	d := h.connectWith(t, func(m *pb.DaemonHello) { m.Envs = m.Envs[:1] })
	got := started(d)
	p := seedProject(t, h, "native", "/home/me/proj", "")
	owner := h.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: h.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj",
	}}})
	if code(err) != protocol.CodeUnsupported || !strings.Contains(err.Error(), "无界面运行时环境") {
		t.Fatalf("client start: %v", err)
	}
	if _, err := h.askKeeper(&pb.AskKeeper{ProjectId: p.Id, Text: "hi"}); code(err) != protocol.CodeUnsupported {
		t.Fatalf("keeper start: %v", err)
	}
	if len(got.starts) != 0 {
		t.Fatal("started in an environment the machine no longer has")
	}
	if _, err := owner.call(t, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{MachineId: h.dev.ID, EnvId: "native"}}}); err != nil {
		t.Fatal(err)
	}
	if l := <-got.launchers; l.EnvId != "native" {
		t.Fatalf("launchers of %v", l)
	}
}

// A team spawned on another machine goes to that machine's runtime
// environment, never into a plugin's.
func TestTeamSpawnSkipsPluginEnvironments(t *testing.T) {
	h := newTestHub(t)
	h.connect(t)
	p := seedProject(t, h, "native", "/home/me/proj", "")
	caller := h.dev.ID + "/native/claude:k"
	h.mu.Lock()
	h.sessions[caller] = &session{sum: &pb.SessionSummary{
		Ref: &pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "claude:k"}, HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
		Role: pb.SessionRole_SESSION_ROLE_KEEPER, ProjectId: p.Id, Cwd: "/home/me/proj",
	}}
	h.mu.Unlock()
	for _, tc := range []struct {
		name    string
		envs    []*pb.EnvInfo
		wantEnv string // empty: nothing may start
	}{
		{"runtime beside a plugin", []*pb.EnvInfo{
			{EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_HOST_DOWN, HostKind: herdrHostKind},
			{EnvId: "plugin:board", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: pluginHostKind},
			{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: runtimeHostKind, FilesEnvId: "native"},
		}, "runtime"},
		{"a plugin and herdr only", []*pb.EnvInfo{
			{EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_HOST_DOWN, HostKind: herdrHostKind},
			{EnvId: "plugin:board", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: pluginHostKind},
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair, _ := h.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "box", time.Minute)
			dev, _, err := h.store.RedeemPairCode(pair, "linux")
			if err != nil {
				t.Fatal(err)
			}
			got := started(h.connectDev(t, dev, func(m *pb.DaemonHello) { m.Envs = tc.envs }))
			_, err = h.teamSpawn(caller, &pb.TeamSpawn{Machine: dev.ID, Prompt: "write the parser"})
			if tc.wantEnv == "" {
				if err == nil {
					t.Fatal("spawned with no runtime environment")
				}
			} else if err != nil {
				t.Fatal(err)
			} else if st := <-got.starts; st.EnvId != tc.wantEnv || st.MachineId != dev.ID {
				t.Fatalf("spawned at %v", st)
			}
			if len(got.starts) != 0 {
				t.Fatal("started somewhere else too")
			}
		})
	}
}

// A project merged a second time takes the ids that resolved to it along.
func TestMergedProjectIdsFollowChains(t *testing.T) {
	h := newTestHub(t)
	a := seedProject(t, h, "native", "/a", "")
	b := seedProject(t, h, "native", "/b", "")
	c := seedProject(t, h, "native", "/c", "")
	owner := ledgerClient(t, h, ledgerOwner)
	callLedger(t, owner, addLedgerRequest(a.Id, "from a"))
	callLedger(t, owner, addLedgerRequest(b.Id, "from b"))
	merge := func(src, dst *pb.Project) {
		t.Helper()
		callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_MergeProjects{MergeProjects: &pb.MergeProjects{SourceId: src.Id, TargetId: dst.Id}}})
	}
	merge(a, b)
	merge(b, c)
	for _, id := range []string{a.Id, b.Id, c.Id} {
		if got := callLedger(t, owner, ledgerPageRequest(id, "", "", 0)).GetLedgerPageReply().Entries; len(got) != 2 {
			t.Errorf("%s: %d entries, want 2", id, len(got))
		}
	}
	// A subscriber of the first project's topic follows it, and leaves with it.
	callLedger(t, owner, subscribe("ledger/"+a.Id, 0, ""))
	callLedger(t, owner, addLedgerRequest(a.Id, "after"))
	if ev := owner.take(t, 1)[0].GetLedgerUpdate(); ev.GetProjectId() != c.Id || len(ev.GetEntries()) != 1 {
		t.Fatalf("ledger update %v", ev)
	}
	callLedger(t, owner, &pb.Envelope{Body: &pb.Envelope_Unsubscribe{Unsubscribe: &pb.Unsubscribe{Topic: "ledger/" + a.Id}}})
	h.mu.Lock()
	left := len(h.ledger.subscribers[c.Id])
	byName, nameErr := h.projectByNameLocked(a.Id)
	asked, _, askErr := h.askedProjectLocked(&pb.AskKeeper{Project: a.Id})
	h.mu.Unlock()
	if left != 0 {
		t.Errorf("%d subscribers left on the project", left)
	}
	if nameErr != nil || byName.Id != c.Id {
		t.Errorf("Fire Keeper's project %v, %v", byName, nameErr)
	}
	if askErr != nil || asked.Id != c.Id {
		t.Errorf("an old client's project %v, %v", asked, askErr)
	}
	if err := h.pluginNotification(context.Background(), &pb.HubPluginNotify{
		Title: "build", Body: "done", Level: pb.HubPluginNotificationLevel_HUB_PLUGIN_NOTIFICATION_LEVEL_INFO,
		Target: &pb.HubPluginNotify_ProjectId{ProjectId: a.Id},
	}); err != nil {
		t.Errorf("plugin notification: %v", err)
	}
}

// A project removed while the hub knew a machine's runtime environment
// only is found again after a restart, when the folder is added in the
// herdr environment.
func TestArchivedProjectFollowsTheFilesystemAfterRestart(t *testing.T) {
	h := newTestHub(t)
	folderDaemon(t, h, map[string]*pb.FolderCheck{"/home/me/proj": {Dir: "/home/me/proj"}})
	p := &pb.Project{Id: "p1", Name: "proj", Keys: []string{"dir:" + h.dev.ID + ":runtime:/home/me/proj"},
		Locations: []*pb.ProjectLocation{{MachineId: h.dev.ID, EnvId: "runtime", Dir: "/home/me/proj"}}}
	h.mu.Lock()
	if err := h.publishWithLocked(nil, []*pb.Deleted{{Kind: kindProject, Key: p.Id}}, func(tx *sql.Tx) error { return archiveProject(tx, p) }); err != nil {
		h.mu.Unlock()
		t.Fatal(err)
	}
	h.retainProject(&h.ledger.archived, p)
	h.mu.Unlock()

	restarted := reloadHub(t, h.store)
	th := &testHub{Hub: restarted, store: restarted.store, dev: h.dev, clock: h.clock, fleet: newMirror()}
	folderDaemon(t, th, map[string]*pb.FolderCheck{"/home/me/proj": {Dir: "/home/me/proj"}})
	got := callLedger(t, projectClient(t, th, ledgerOwner), addFolderRequest(h.dev.ID, "native", "/home/me/proj")).GetProject()
	if got.Id != p.Id {
		t.Fatalf("added %s instead of restoring %s", got.Id, p.Id)
	}
}

// A project added while the hub knew a machine's runtime environment only
// moves to the filesystem once the machine reports its herdr environment.
func TestLateEnvironmentReindexesProjects(t *testing.T) {
	h := newTestHub(t)
	p := seedProject(t, h, "runtime", "/home/me/proj", "")
	d := h.connect(t)
	d.send(t, sessionsReport(ledgerSession("claude:a", "", "/home/me/proj/src")))
	waitFor(t, "the session in the project", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		s := h.sessions[h.dev.ID+"/native/claude:a"]
		return s != nil && s.sum.ProjectId == p.Id
	})
}

// A handoff reaches a keeper the user keeps in a terminal; it starts one
// only when the project has none running.
func TestHandoffGoesToAKeeperInATerminal(t *testing.T) {
	r := newTeamRig(t)
	p := seedProject(t, r.testHub, "native", "/home/me/proj", "")
	r.put(t, &pb.DaemonSession{SessionId: "claude:k", Agent: "claude", Launcher: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", HostStatus: ledgerIdle})
	waitFor(t, "keeper", func() bool { return r.sum("claude:k") != nil })
	r.setRole(t, "claude:k", pb.SessionRole_SESSION_ROLE_KEEPER)
	r.Hub.mu.Lock()
	fire := r.sessionLocked(&pb.SessionRef{MachineId: r.dev.ID, EnvId: "runtime", SessionId: "fire"})
	fire.sum.Role = fireKeeperRole
	draft, err := r.draftHandoffLocked(fire.sum, &pb.DraftHandoff{Project: p.Id, Text: "please do X"})
	r.Hub.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	ref, err := r.sendProjectHandoff(draft.Id)
	if err != nil || ref.GetEnvId() != "native" || ref.GetSessionId() != "claude:k" {
		t.Fatalf("handoff went to %v, %v", ref, err)
	}
	if m := <-r.d.sends; m.Session.SessionId != "claude:k" || !strings.Contains(m.Text, "please do X") {
		t.Fatalf("sent %v", m)
	}
	if len(r.starts) != 0 {
		t.Fatal("started a second keeper")
	}
}

// With no keeper running and no runtime environment to start one in, a
// handoff says how to get one.
func TestHandoffWithoutRuntimeSaysSo(t *testing.T) {
	h := newTestHub(t)
	h.connectWith(t, func(m *pb.DaemonHello) {
		m.Envs = m.Envs[:1]
		m.Envs[0].HostKind = herdrHostKind
	})
	p := seedProject(t, h, "native", "/home/me/proj", "")
	h.mu.Lock()
	fire := h.sessionLocked(&pb.SessionRef{MachineId: h.dev.ID, EnvId: "native", SessionId: "fire"})
	fire.sum.Role = fireKeeperRole
	draft, err := h.draftHandoffLocked(fire.sum, &pb.DraftHandoff{Project: p.Id, Text: "please do X"})
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.sendProjectHandoff(draft.Id); code(err) != protocol.CodeUnsupported || !strings.Contains(err.Error(), "无界面运行时环境") {
		t.Fatalf("handoff without a runtime environment: %v", err)
	}
}
