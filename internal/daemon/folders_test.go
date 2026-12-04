package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

func browseRequest(env, path string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_BrowseFolders{BrowseFolders: &pb.BrowseFolders{EnvId: env, Path: path}}}
}

func checkRequest(env, dir string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_CheckFolder{CheckFolder: &pb.CheckFolder{EnvId: env, Dir: dir}}}
}

func TestFolderRequestsByEnvironment(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	nativeDir, runtimeDir := filepath.Join(home, "native"), filepath.Join(home, "runtime")
	for _, dir := range []string{nativeDir, runtimeDir} {
		if err := os.MkdirAll(filepath.Join(dir, "child"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	native, _ := newChildStack(t, "native")
	native.actions.cfg.Policy.AllowedDirs = []string{nativeDir}
	rt, err := runtimeenv.New(runtimeenv.Config{HomeDir: t.TempDir(), Policy: runtimeenv.Policy{AllowedDirs: []string{runtimeDir}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer rt.Shutdown(ctx)
	link := NewHubLinkWithEnvs(&Credentials{}, nil, native, rt)
	hello := link.hello()
	if !slices.Contains(hello.Capabilities, protocol.CapAddProject) {
		t.Errorf("daemon capabilities %v", hello.Capabilities)
	}
	for _, env := range hello.Envs {
		if !slices.Contains(env.Caps, protocol.EnvCapFolders) {
			t.Errorf("environment %q capabilities %v", env.EnvId, env.Caps)
		}
	}
	for id, dir := range map[string]string{"native": nativeDir, "runtime": runtimeDir} {
		reply, err := link.HandleRequest(ctx, browseRequest(id, dir+string(filepath.Separator)))
		list := reply.GetFolderList()
		if err != nil || list.GetHome() != home || list.GetDir() != dir || len(list.GetFolders()) != 1 || list.Folders[0].Name != "child" {
			t.Errorf("%s browse: %v, %v", id, list, err)
		}
		reply, err = link.HandleRequest(ctx, checkRequest(id, dir))
		if err != nil || reply.GetFolderCheck().GetDir() != dir {
			t.Errorf("%s check: %v, %v", id, reply, err)
		}
		_, err = link.HandleRequest(ctx, checkRequest(id, home))
		if protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Errorf("%s checked outside its policy: %v", id, err)
		}
	}
	single := NewHubLinkWithEnvs(&Credentials{}, nil, native)
	for _, req := range []*pb.Envelope{browseRequest("wsl:gone", nativeDir), checkRequest("wsl:gone", nativeDir)} {
		if _, err := single.HandleRequest(ctx, req); protocol.CodeOf(err) != protocol.CodeEnvOffline {
			t.Errorf("missing WSL environment: %v", err)
		}
	}
}

func TestHerdrFolderSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	makeDir := func(name string) string {
		dir := filepath.Join(home, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	running, workspace, recent := makeDir("active"), makeDir("shell"), makeDir("previous")
	host := newFakeHost()
	host.snap.Workspaces = []herdr.Workspace{{WorkspaceID: "w1", Label: "label"}}
	host.snap.Panes = []herdr.Pane{{WorkspaceID: "w1", PaneID: "w1:p1", Cwd: workspace}}
	env := NewEnv("native", host, nil, nil)
	st := &stack{env: env, actions: NewActions(env, &Config{}, nil, "", "", nil)}
	env.reconcile(t.Context())
	ad := &claude.Adapter{}
	env.sessions["active"] = &session{adapter: ad, ident: &agent.Identity{Cwd: running}, live: true, updatedAt: 30}
	env.sessions["ended"] = &session{adapter: ad, ident: &agent.Identity{Cwd: recent}, updatedAt: 20}
	reply, err := st.HandleRequest(t.Context(), browseRequest("native", ""))
	got := reply.GetFolderList().GetFolders()
	if err != nil || len(got) != 3 {
		t.Fatalf("suggestions = %v, %v", got, err)
	}
	if got[0].Path != running || got[0].Source != "running" || got[0].Agent != "claude" ||
		got[1].Path != workspace || got[1].Source != "workspace" ||
		got[2].Path != recent || got[2].Source != "recent" || got[2].UsedAtMs != 20 {
		t.Fatalf("suggestions = %v", got)
	}
}

func TestWorkspaceFoldersFromHerdrSnapshot(t *testing.T) {
	const snapshot = `{
		"workspaces":[
			{"workspace_id":"w1","worktree":{"checkout_path":"/work/linked"}},
			{"workspace_id":"w2","label":"label only"}],
		"tabs":[{"workspace_id":"w2","tab_id":"w2:t1"},{"workspace_id":"w2","tab_id":"w2:t2"}],
		"panes":[
			{"workspace_id":"w1","cwd":"/work/unrelated"},
			{"workspace_id":"w2","tab_id":"w2:t2","cwd":"/work/other-tab"},
			{"workspace_id":"w2","tab_id":"w2:t1","cwd":"/work/shell"},
			{"workspace_id":"w2","tab_id":"w2:t1","cwd":"/work/split"}]
	}`
	var snap herdr.Snapshot
	if err := json.Unmarshal([]byte(snapshot), &snap); err != nil {
		t.Fatal(err)
	}
	if got := workspaceFolders(&snap); !slices.Equal(got, []string{"/work/linked", "/work/shell"}) {
		t.Errorf("workspace folders = %v", got)
	}
}

type folderContextHub struct{ request *pb.ProjectContextRequest }

func (h *folderContextHub) HandleRequest(_ context.Context, e *pb.Envelope) (*pb.Envelope, error) {
	h.request = e.GetProjectContextRequest()
	return &pb.Envelope{Body: &pb.Envelope_ProjectContextReply{ProjectContextReply: &pb.ProjectContextReply{Brief: "brief"}}}, nil
}

func (*folderContextHub) HandleEvent(context.Context, *pb.Envelope) {}

func TestProjectContextSendsSessionDir(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		root := t.TempDir()
		dir := filepath.Join(root, "app")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		key := ""
		if checkout {
			if _, err := repogit.Run(t.Context(), root, "init", "-q"); err != nil {
				t.Fatal(err)
			}
			key = "local:m1:" + root
		}
		h := &folderContextHub{}
		a, b := protocol.Pipe()
		client := protocol.NewConn(a, nil, nil)
		server := protocol.NewConn(b, h, nil)
		ended := make(chan struct{})
		go client.Run(t.Context())
		go func() { server.Run(t.Context()); close(ended) }()
		u := &connUplink{conn: client, machine: "m1", ledger: repogit.NewTracker("", nil), syncLedger: true, local: map[string]bool{"runtime": true}}
		reply, err := u.ProjectContext(t.Context(), "runtime", dir, true, "prev")
		client.Close("done")
		server.Close("done")
		<-ended
		q := h.request
		if err != nil || reply.GetBrief() != "brief" || q.GetDir() != dir || q.GetRepoKey() != key || q.GetEnvId() != "runtime" || !q.GetDelta() || q.GetSinceId() != "prev" {
			t.Errorf("checkout=%t request=%v reply=%v err=%v", checkout, q, reply, err)
		}
	}
}

func TestPluginCannotOfferProjectFolders(t *testing.T) {
	const id = "plugin:example"
	up := &recUplink{}
	w := &Remotes{up: up}
	r := &remoteEnv{w: w, id: id, plugin: &Plugin{Name: "example"}, board: true}
	r.HandleEvent(t.Context(), envUpdate(&pb.EnvInfo{EnvId: id, Caps: []string{protocol.EnvCapBoard, protocol.EnvCapFolders}}))
	if !up.has(func(e *pb.Envelope) bool {
		return slices.Equal(e.GetEnvUpdate().GetEnv().GetCaps(), []string{protocol.EnvCapBoard})
	}) {
		t.Fatal("plugin advertised project folders")
	}
	for _, req := range []*pb.Envelope{browseRequest(id, "~/"), checkRequest(id, "~")} {
		if _, err := r.call(t.Context(), req); protocol.CodeOf(err) != protocol.CodeUnsupported {
			t.Errorf("plugin folder request: %v", err)
		}
	}
}

func TestCheckedCheckoutReportsCommitsWithoutSession(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if _, err := repogit.Run(t.Context(), root, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test Author")
	run("config", "user.email", "author@example.com")
	run("config", "commit.gpgsign", "false")
	run("commit", "--allow-empty", "-m", "baseline")
	child := filepath.Join(root, "selected")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "cursors.json")
	native, _ := newChildStack(t, "native")
	link := NewHubLinkWithEnvs(&Credentials{MachineID: "machine"}, nil, native)
	link.ledger = repogit.NewTracker(file, nil)
	reply, err := link.HandleRequest(t.Context(), checkRequest("native", child))
	wantKey := "local:machine:" + root
	if c := reply.GetFolderCheck(); err != nil || c.GetDir() != child || c.GetRepoRoot() != root || c.GetRepoKey() != wantKey {
		t.Fatalf("checked before attach: %v, %v", c, err)
	}
	runTracker := func(tracker *repogit.Tracker, report func(context.Context, *pb.ReportGitCommits) error) func() {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			tracker.Run(ctx, func(env string) bool { return env == "native" }, report)
		}()
		stop := func() { cancel(); <-done }
		t.Cleanup(stop)
		return stop
	}
	stop := runTracker(link.ledger, func(context.Context, *pb.ReportGitCommits) error {
		t.Error("reported commits from before the project was picked")
		return nil
	})
	waitFor(t, "initial Git cursor", func() bool {
		b, err := os.ReadFile(file)
		var locs []struct{ Head string }
		return err == nil && json.Unmarshal(b, &locs) == nil && len(locs) == 1 && locs[0].Head != ""
	})
	stop()
	run("commit", "--allow-empty", "-m", "after picking")
	reports := make(chan *pb.ReportGitCommits, 1)
	runTracker(repogit.NewTracker(file, nil), func(_ context.Context, report *pb.ReportGitCommits) error {
		reports <- report
		return nil
	})
	select {
	case r := <-reports:
		if r.RepoKey != wantKey || r.RepoRoot != root || r.EnvId != "native" || len(r.Commits) != 1 || r.Commits[0].Subject != "after picking" {
			t.Fatalf("commit report: %v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no commit report after restart")
	}
}

func TestWSLWelcomeMachineWithoutLedger(t *testing.T) {
	w := NewRemotes(t.TempDir(), false, &Config{}, nil)
	w.up = &connUplink{machine: "machine"}
	r := &remoteEnv{id: "wsl:Example", w: w}
	reply, err := r.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: &pb.DaemonHello{ProtocolVersion: protocol.Version}}})
	if err != nil || reply.GetDaemonWelcome().GetMachineId() != "machine" {
		t.Fatalf("WSL welcome: %v, %v", reply, err)
	}
}
