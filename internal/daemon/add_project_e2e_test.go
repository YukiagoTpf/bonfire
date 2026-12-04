package daemon

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// layoutFakeHost is the in-memory herdr plus the tab layout Smith startup
// calls. Nothing here execs an agent; StartSession only types into the fake.
type layoutFakeHost struct{ *fakeHost }

func (h *layoutFakeHost) PaneSplit(context.Context, herdr.PaneSplit) (*herdr.Pane, error) {
	return &herdr.Pane{PaneID: "w9:split"}, nil
}
func (h *layoutFakeHost) PaneRename(context.Context, string, string) error { return nil }
func (h *layoutFakeHost) TabRename(context.Context, string, string) error  { return nil }
func (h *layoutFakeHost) TabMove(context.Context, string, int) error       { return nil }
func (h *layoutFakeHost) TabClose(context.Context, string) error           { return nil }
func (h *layoutFakeHost) LayoutExport(context.Context, string) (*herdr.LayoutTree, error) {
	return &herdr.LayoutTree{}, nil
}
func (h *layoutFakeHost) LayoutSetSplitRatio(context.Context, string, []bool, float64) error {
	return nil
}

var (
	_ Host       = (*layoutFakeHost)(nil)
	_ LayoutHost = (*layoutFakeHost)(nil)
)

// TestAddProjectWire is the owner path for adding a folder, over a real hub
// and a real daemon. The herdr behind the daemon is the in-memory fake; HOME
// and BONFIRE_HOME stay under the test temp dir.
func TestAddProjectWire(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	root := t.TempDir()
	home := filepath.Join(root, "home")
	state := filepath.Join(root, "state")
	for _, dir := range []string{home, state} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			cancel()
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("BONFIRE_HOME", state)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(state, "claude"))
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(state, "herdr.sock"))

	remoteDir := filepath.Join(home, "with-remote")
	subDir := filepath.Join(remoteDir, "pkg")
	localDir := filepath.Join(home, "no-remote")
	plainDir := filepath.Join(home, "notes")
	insideDir := filepath.Join(plainDir, "inside")
	unaddedDir := filepath.Join(home, "elsewhere")
	initGit(t, remoteDir, "git@gitlab.example.com:group/sub/x.git")
	initGit(t, localDir, "")
	for _, dir := range []string{subDir, plainDir, insideDir, unaddedDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			cancel()
			t.Fatal(err)
		}
	}

	base := newFakeHost()
	base.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w-notes", Label: "notes"}},
		Tabs:       []herdr.Tab{{TabID: "w-notes:t1", WorkspaceID: "w-notes", Label: "1"}},
		Panes: []herdr.Pane{{
			PaneID: "w-notes:p1", WorkspaceID: "w-notes", TabID: "w-notes:t1", Cwd: plainDir,
		}},
	}
	host := &layoutFakeHost{fakeHost: base}
	adapters := []agent.Adapter{&claude.Adapter{ConfigDir: filepath.Join(state, "claude")}}
	env := NewEnv("native", host, adapters, nil)
	env.files = NewFiles(state)
	actions := NewActions(env, &Config{Launchers: DefaultLaunchers()}, adapters, state, "bonfire hook", nil)
	ix := NewInteractions(env, adapters, nil)
	st := &stack{
		env: env, ix: ix, actions: actions,
		dialogs: NewScreenDialogs(env, ix, actions, nil),
		live:    NewLiveTails(env, nil),
		files:   env.files,
		ledger:  repogit.NewTracker(filepath.Join(state, "ledger-git.json"), nil),
	}
	go env.Run(ctx)

	logger := slog.New(slog.DiscardHandler)
	db, err := hub.OpenStore(filepath.Join(state, "hub.sqlite"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	h, err := hub.New(db, logger)
	if err != nil {
		cancel()
		db.Close()
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(h.Handler())
	pin := certpin.Of(server.Certificate().Raw)
	pair := func(role pb.DeviceRole, name string) (*hub.Device, string) {
		t.Helper()
		code, err := db.CreatePairCode(role, name, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		dev, token, err := db.RedeemPairCode(code, "test")
		if err != nil {
			t.Fatal(err)
		}
		return dev, token
	}
	machine, machineToken := pair(pb.DeviceRole_DEVICE_ROLE_MACHINE, "machine")
	link := NewHubLinkWithEnvs(&Credentials{
		HubURL: server.URL, Pin: pin, MachineID: machine.ID, Token: machineToken,
	}, logger, st)
	link.ledger = st.ledger
	daemonDone := make(chan error, 1)
	go func() { daemonDone <- link.Run(ctx) }()

	var owner, guest *wireClient
	defer func() {
		cancel()
		if owner != nil {
			owner.Close()
		}
		if guest != nil {
			guest.Close()
		}
		<-daemonDone
		<-env.stopped
		server.Close()
		h.Drain(5 * time.Second)
		db.Close()
	}()

	ownerDev, ownerToken := pair(pb.DeviceRole_DEVICE_ROLE_OWNER, "owner")
	owner = dialWire(ctx, t, server.URL, pin, ownerDev.ID, ownerToken)
	if !slices.Contains(owner.welcome.GetCapabilities(), protocol.CapAddProject) {
		t.Fatalf("Welcome capabilities %v, want add_project", owner.welcome.GetCapabilities())
	}
	fleet := newWireFleet()
	go applyWireFleet(ctx, owner.events, fleet)
	if err := owner.Subscribe(ctx, "fleet"); err != nil {
		t.Fatal(err)
	}
	until(t, ctx, "environment online with folders", func() bool {
		e := fleet.env("native")
		return e != nil && e.GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE &&
			slices.Contains(e.GetCaps(), protocol.EnvCapFolders)
	})

	const wantRemote = "gitlab.example.com/group/sub/x"
	var suggestions *pb.FolderList
	until(t, ctx, "folder suggestions", func() bool {
		suggestions = owner.browse(t, ctx, machine.ID, "")
		if suggestions.GetHome() != home {
			t.Fatalf("suggestions used home %q, want the temp home", suggestions.GetHome())
		}
		return folderAt(suggestions, remoteDir) != nil && folderAt(suggestions, localDir) != nil && folderAt(suggestions, plainDir) != nil
	})
	remoteEntry := folderAt(suggestions, remoteDir)
	localEntry := folderAt(suggestions, localDir)
	plainEntry := folderAt(suggestions, plainDir)
	if !remoteEntry.GetGit() || remoteEntry.GetBranch() != "main" || remoteEntry.GetRemote() != wantRemote ||
		remoteEntry.GetSource() != "scan" || remoteEntry.GetProjectId() != "" {
		t.Fatalf("remote checkout suggestion: %+v", remoteEntry)
	}
	if !localEntry.GetGit() || localEntry.GetBranch() != "main" || localEntry.GetRemote() != "" ||
		localEntry.GetSource() != "scan" || localEntry.GetProjectId() != "" {
		t.Fatalf("local checkout suggestion: %+v", localEntry)
	}
	if plainEntry.GetGit() || plainEntry.GetRemote() != "" || plainEntry.GetSource() != "workspace" || plainEntry.GetProjectId() != "" {
		t.Fatalf("plain folder suggestion: %+v", plainEntry)
	}

	children := owner.browse(t, ctx, machine.ID, "~/")
	if children.GetHome() != home || children.GetDir() != home {
		t.Fatalf("typed home: dir %q home %q", children.GetDir(), children.GetHome())
	}
	for _, tc := range []struct {
		path string
		git  bool
	}{
		{remoteDir, true},
		{localDir, true},
		{plainDir, false},
	} {
		f := folderAt(children, tc.path)
		if f == nil || f.GetGit() != tc.git || f.GetSource() != "child" || f.GetProjectId() != "" {
			t.Fatalf("completion of %q: %+v", tc.path, f)
		}
	}

	sub := owner.add(t, ctx, machine.ID, subDir)
	again := owner.add(t, ctx, machine.ID, subDir)
	if !proto.Equal(sub, again) {
		t.Fatalf("re-adding %s changed %v to %v", subDir, sub, again)
	}
	localProject := owner.add(t, ctx, machine.ID, localDir)
	if !proto.Equal(localProject, owner.add(t, ctx, machine.ID, localDir)) {
		t.Fatal("re-adding the no-remote checkout changed the project")
	}
	plain := owner.add(t, ctx, machine.ID, plainDir)
	if !proto.Equal(plain, owner.add(t, ctx, machine.ID, plainDir)) {
		t.Fatal("re-adding the plain folder changed the project")
	}
	assertAdded := func(p *pb.Project, dir, name, remote string) {
		t.Helper()
		wantKey := "dir:" + machine.ID + ":native:" + dir
		if p.GetId() == "" || p.GetName() != name || p.GetRemote() != remote ||
			!slices.Equal(p.GetKeys(), []string{wantKey}) || len(p.GetLocations()) != 1 ||
			p.Locations[0].GetMachineId() != machine.ID || p.Locations[0].GetEnvId() != "native" ||
			p.Locations[0].GetDir() != dir {
			t.Fatalf("added %s: %+v", dir, p)
		}
	}
	assertAdded(sub, subDir, "pkg", wantRemote)
	assertAdded(localProject, localDir, "no-remote", "")
	assertAdded(plain, plainDir, "notes", "")
	if sub.GetId() == localProject.GetId() || sub.GetId() == plain.GetId() || localProject.GetId() == plain.GetId() {
		t.Fatal("distinct folders became one project")
	}

	listed := owner.browse(t, ctx, machine.ID, "")
	if got := folderAt(listed, plainDir); got.GetProjectId() != plain.GetId() {
		t.Fatalf("plain folder project_id: %+v", got)
	}
	if got := folderAt(listed, localDir); got.GetProjectId() != localProject.GetId() {
		t.Fatalf("local checkout project_id: %+v", got)
	}
	if got := folderAt(listed, remoteDir); got.GetProjectId() != "" {
		t.Fatalf("checkout root was marked as the subfolder project: %+v", got)
	}
	pkgList := owner.browse(t, ctx, machine.ID, "~/with-remote/")
	pkg := folderAt(pkgList, subDir)
	if pkg == nil || pkg.GetProjectId() != sub.GetId() || pkg.GetName() != "pkg" || pkg.GetGit() {
		t.Fatalf("subfolder completion: %+v", pkg)
	}

	added := []string{sub.GetId(), localProject.GetId(), plain.GetId()}
	until(t, ctx, "added projects published", func() bool {
		return sameIDs(added, fleet.projectIDs())
	})
	reply, err := owner.Call(ctx, &pb.Envelope{Body: &pb.Envelope_AskKeeper{AskKeeper: &pb.AskKeeper{
		ProjectId: plain.GetId(), Text: "work",
	}}})
	if err != nil {
		t.Fatalf("AskKeeper: %v", err)
	}
	keeper := reply.GetKeeperReply()
	if !keeper.GetStarted() || keeper.GetKeeper().GetCwd() != plainDir ||
		keeper.GetKeeper().GetProjectId() != plain.GetId() ||
		keeper.GetKeeper().GetRole() != pb.SessionRole_SESSION_ROLE_KEEPER ||
		keeper.GetKeeper().GetRef().GetMachineId() != machine.ID ||
		keeper.GetKeeper().GetRef().GetEnvId() != "native" ||
		keeper.GetKeeper().GetRef().GetSessionId() == "" {
		t.Fatalf("Smith start: %+v", keeper)
	}
	if !sameIDs(added, fleet.projectIDs()) {
		t.Fatalf("AskKeeper created a project: %v", fleet.projectIDs())
	}

	host.mu.Lock()
	host.snap.Workspaces = append(host.snap.Workspaces,
		herdr.Workspace{WorkspaceID: "w-in", Label: "inside"},
		herdr.Workspace{WorkspaceID: "w-out", Label: "elsewhere"},
	)
	host.snap.Tabs = append(host.snap.Tabs,
		herdr.Tab{TabID: "w-in:t1", WorkspaceID: "w-in"},
		herdr.Tab{TabID: "w-out:t1", WorkspaceID: "w-out"},
	)
	host.snap.Panes = append(host.snap.Panes,
		herdr.Pane{
			PaneID: "w-in:p1", WorkspaceID: "w-in", TabID: "w-in:t1", Cwd: insideDir,
			Agent: "claude", AgentStatus: herdr.StatusIdle,
			AgentSession: &herdr.AgentSession{Agent: "claude", Kind: "id", Value: "in-notes"},
		},
		herdr.Pane{
			PaneID: "w-out:p1", WorkspaceID: "w-out", TabID: "w-out:t1", Cwd: unaddedDir,
			Agent: "claude", AgentStatus: herdr.StatusIdle,
			AgentSession: &herdr.AgentSession{Agent: "claude", Kind: "id", Value: "elsewhere"},
		},
	)
	host.mu.Unlock()
	env.Kick()
	until(t, ctx, "sessions attached by folder", func() bool {
		in := fleet.sessionAt(insideDir)
		out := fleet.sessionAt(unaddedDir)
		return in.GetProjectId() == plain.GetId() && in.GetRef().GetSessionId() == "claude:in-notes" &&
			out != nil && out.GetProjectId() == "" && out.GetRef().GetSessionId() == "claude:elsewhere" &&
			sameIDs(added, fleet.projectIDs())
	})

	missing := filepath.Join(home, "missing-folder")
	_, err = owner.Call(ctx, addProjectEnv(machine.ID, missing))
	if protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("missing folder: %v, want not_found", err)
	}
	guestDev, guestToken := pair(pb.DeviceRole_DEVICE_ROLE_LIMITED, "guest")
	guest = dialWire(ctx, t, server.URL, pin, guestDev.ID, guestToken)
	for _, req := range []*pb.Envelope{addProjectEnv(machine.ID, plainDir), browseEnv(machine.ID, "")} {
		_, err := guest.Call(ctx, req)
		if protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Fatalf("non-owner %T: %v, want forbidden", req.GetBody(), err)
		}
	}
}

func initGit(t *testing.T, dir, remote string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		if _, err := repogit.Run(t.Context(), dir, args...); err != nil {
			t.Fatalf("git %v in %s: %v", args, dir, err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test Author")
	run("config", "user.email", "author@example.com")
	run("config", "commit.gpgsign", "false")
	run("commit", "--allow-empty", "-m", "baseline")
	if remote != "" {
		run("remote", "add", "origin", remote)
	}
}

func addProjectEnv(machine, dir string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_AddProject{AddProject: &pb.AddProject{MachineId: machine, EnvId: "native", Dir: dir}}}
}

func browseEnv(machine, path string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_BrowseFolders{BrowseFolders: &pb.BrowseFolders{MachineId: machine, EnvId: "native", Path: path}}}
}

func folderAt(list *pb.FolderList, path string) *pb.FolderEntry {
	for _, f := range list.GetFolders() {
		if f.GetPath() == path {
			return f
		}
	}
	return nil
}

func until(t *testing.T, ctx context.Context, what string, cond func() bool) {
	t.Helper()
	for {
		if cond() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s: %v", what, ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	left, right := slices.Clone(a), slices.Clone(b)
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(left, right)
}

type wireClient struct {
	conn    *protocol.Conn
	events  chan *pb.Envelope
	welcome *pb.Welcome
}

func dialWire(ctx context.Context, t *testing.T, hubURL, pin, deviceID, token string) *wireClient {
	t.Helper()
	u := hubURL
	if len(u) >= 8 && u[:8] == "https://" {
		u = "wss://" + u[8:]
	} else {
		u = "ws://" + u[len("http://"):]
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dctx, u+"/v1/client", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bonfire " + token}},
		HTTPClient: certpin.Client(pin),
	})
	if err != nil {
		t.Fatal(err)
	}
	cl := &wireClient{events: make(chan *pb.Envelope, 4096)}
	cl.conn = protocol.NewConn(protocol.NewWebSocket(ws), cl, slog.New(slog.DiscardHandler))
	go cl.conn.Run(context.WithoutCancel(ctx))
	reply, err := cl.conn.Call(dctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
		ProtocolVersion: protocol.Version, AppVersion: version.Version, Platform: "test", DeviceId: deviceID,
		Capabilities: []string{protocol.CapAddProject, protocol.CapLedger},
	}}})
	if err != nil {
		cl.Close()
		t.Fatal(err)
	}
	cl.welcome = reply.GetWelcome()
	if cl.welcome == nil {
		cl.Close()
		t.Fatal("handshake reply was not Welcome")
	}
	return cl
}

func (c *wireClient) HandleRequest(context.Context, *pb.Envelope) (*pb.Envelope, error) {
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported")
}

func (c *wireClient) HandleEvent(_ context.Context, ev *pb.Envelope) {
	// The reader must not wait here: a full buffer would stall replies.
	select {
	case c.events <- ev:
	default:
	}
}

func (c *wireClient) Call(ctx context.Context, body *pb.Envelope) (*pb.Envelope, error) {
	return c.conn.Call(ctx, body)
}

func (c *wireClient) Subscribe(ctx context.Context, topic string) error {
	_, err := c.Call(ctx, &pb.Envelope{Body: &pb.Envelope_Subscribe{Subscribe: &pb.Subscribe{Topic: topic}}})
	return err
}

func (c *wireClient) Close() { c.conn.Close("bye") }

func (c *wireClient) browse(t *testing.T, ctx context.Context, machine, path string) *pb.FolderList {
	t.Helper()
	reply, err := c.Call(ctx, browseEnv(machine, path))
	if err != nil {
		t.Fatalf("browse %q: %v", path, err)
	}
	return reply.GetFolderList()
}

func (c *wireClient) add(t *testing.T, ctx context.Context, machine, dir string) *pb.Project {
	t.Helper()
	reply, err := c.Call(ctx, addProjectEnv(machine, dir))
	if err != nil {
		t.Fatalf("add %s: %v", dir, err)
	}
	p := reply.GetProject()
	if p == nil {
		t.Fatalf("add %s: empty project", dir)
	}
	return p
}

type wireFleet struct {
	mu       sync.Mutex
	envs     map[string]*pb.Env
	sessions map[string]*pb.SessionSummary
	projects map[string]*pb.Project
}

func newWireFleet() *wireFleet {
	return &wireFleet{
		envs: map[string]*pb.Env{}, sessions: map[string]*pb.SessionSummary{}, projects: map[string]*pb.Project{},
	}
}

func applyWireFleet(ctx context.Context, events <-chan *pb.Envelope, fleet *wireFleet) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if u := ev.GetFleetUpdate(); u != nil {
				fleet.apply(u)
			}
		}
	}
}

func (f *wireFleet) apply(u *pb.FleetUpdate) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u.GetFull() {
		f.envs = map[string]*pb.Env{}
		f.sessions = map[string]*pb.SessionSummary{}
		f.projects = map[string]*pb.Project{}
	}
	for _, e := range u.GetEnvs() {
		f.envs[e.GetMachineId()+"/"+e.GetEnvId()] = proto.Clone(e).(*pb.Env)
	}
	for _, s := range u.GetSessions() {
		f.sessions[s.GetRef().GetMachineId()+"/"+s.GetRef().GetEnvId()+"/"+s.GetRef().GetSessionId()] = proto.Clone(s).(*pb.SessionSummary)
	}
	for _, p := range u.GetProjects() {
		f.projects[p.GetId()] = proto.Clone(p).(*pb.Project)
	}
	for _, d := range u.GetDeleted() {
		switch d.GetKind() {
		case "env":
			delete(f.envs, d.GetKey())
		case "session":
			delete(f.sessions, d.GetKey())
		case "project":
			delete(f.projects, d.GetKey())
		}
	}
}

func (f *wireFleet) env(id string) *pb.Env {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.envs {
		if e.GetEnvId() == id {
			return e
		}
	}
	return nil
}

func (f *wireFleet) sessionAt(cwd string) *pb.SessionSummary {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sessions {
		if s.GetCwd() == cwd {
			return s
		}
	}
	return nil
}

func (f *wireFleet) projectIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.projects))
	for id := range f.projects {
		out = append(out, id)
	}
	return out
}
