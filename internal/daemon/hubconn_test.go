package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakeHub accepts daemon connections and records what they send.
type fakeHub struct {
	mu     sync.Mutex
	hellos int
	events []*pb.Envelope
	conns  []*protocol.Conn
	wss    []*websocket.Conn
}

func (h *fakeHub) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetDaemonHello() != nil {
		h.mu.Lock()
		h.hellos++
		h.mu.Unlock()
		return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: &pb.DaemonWelcome{HubId: "h1", MachineId: "m1"}}}, nil
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "")
}

func (h *fakeHub) HandleEvent(_ context.Context, ev *pb.Envelope) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, ev)
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bonfire machine-token" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c := protocol.NewConn(protocol.NewWebSocket(ws), h, nil)
	h.mu.Lock()
	h.conns = append(h.conns, c)
	h.wss = append(h.wss, ws)
	h.mu.Unlock()
	c.Run(r.Context())
}

func (h *fakeHub) latest() (*protocol.Conn, *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conns) == 0 {
		return nil, nil
	}
	return h.conns[len(h.conns)-1], h.wss[len(h.wss)-1]
}

func (h *fakeHub) count() (hellos int, sessionsReports int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ev := range h.events {
		if ev.GetSessionsReport() != nil {
			sessionsReports++
		}
	}
	return h.hellos, sessionsReports
}

func TestHubLink(t *testing.T) {
	r := newActionRig(t)
	hub := &fakeHub{}
	srv := httptest.NewServer(hub)
	defer srv.Close()

	dialogs := NewScreenDialogs(r.env, r.ix, r.act, nil)
	link := NewHubLink(&Credentials{HubURL: srv.URL, Token: "machine-token"}, r.env, r.ix, dialogs, r.act, nil, nil)
	done := make(chan error, 1)
	go func() { done <- link.Run(r.ctx) }()

	waitFor(t, "hello and a sessions report", func() bool { h, s := hub.count(); return h == 1 && s >= 1 })

	// The hub's requests reach the daemon.
	conn, ws := hub.latest()
	reply, err := conn.Call(r.ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{}}})
	if err != nil || len(reply.GetLauncherList().GetLaunchers()) == 0 {
		t.Fatalf("launchers: %v, %v", reply, err)
	}
	_, err = conn.Call(r.ctx, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_nope"}}})
	if protocol.CodeOf(err) != protocol.CodeExpired {
		t.Fatalf("unknown interaction: %v", err)
	}

	// A dropped connection comes back.
	ws.Close(websocket.StatusGoingAway, "restart")
	waitFor(t, "reconnect", func() bool { h, _ := hub.count(); return h == 2 })

	// A revoked machine stops trying.
	_, ws = hub.latest()
	ws.Close(protocol.CloseRevoked, "revoked")
	select {
	case err := <-done:
		if !errors.Is(err, errFatal) {
			t.Fatalf("run ended with %v, want errFatal", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("link kept reconnecting after revocation")
	}
}

func TestHubLinkBadToken(t *testing.T) {
	r := newActionRig(t)
	srv := httptest.NewServer(&fakeHub{})
	defer srv.Close()
	link := NewHubLink(&Credentials{HubURL: srv.URL, Token: "wrong"}, r.env, r.ix, NewScreenDialogs(r.env, r.ix, r.act, nil), r.act, nil, nil)
	ctx, cancel := context.WithTimeout(r.ctx, 1500*time.Millisecond)
	defer cancel()
	// A plain 401 is retried (the hub may be restarting); it must not crash.
	if err := link.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

// On SIGTERM the environment and the hub link stop together; tearing the
// link down must not wait for the stopped environment.
func TestHubLinkStopsWithTheDaemon(t *testing.T) {
	cfg, _, _ := claudeSetup(t, 0)
	hub := &fakeHub{}
	srv := httptest.NewServer(hub)
	defer srv.Close()

	ad := []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := NewEnv("native", newFakeHost(), ad, nil)
	envDone := make(chan struct{})
	go func() { env.Run(ctx); close(envDone) }()
	ix := NewInteractions(env, ad, nil)
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, ad, t.TempDir(), "hook", nil)
	link := NewHubLink(&Credentials{HubURL: srv.URL, Token: "machine-token"}, env, ix, NewScreenDialogs(env, ix, act, nil), act, nil, nil)
	done := make(chan error, 1)
	go func() { done <- link.Run(ctx) }()
	waitFor(t, "hello", func() bool { h, _ := hub.count(); return h == 1 })

	cancel()
	<-envDone
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the hub link hangs after the daemon was told to stop")
	}
}

func TestHubLinkReplacedStops(t *testing.T) {
	r := newActionRig(t)
	hub := &fakeHub{}
	srv := httptest.NewServer(hub)
	defer srv.Close()
	link := NewHubLink(&Credentials{HubURL: srv.URL, Token: "machine-token"}, r.env, r.ix, NewScreenDialogs(r.env, r.ix, r.act, nil), r.act, nil, nil)
	done := make(chan error, 1)
	go func() { done <- link.Run(r.ctx) }()
	waitFor(t, "hello", func() bool { h, _ := hub.count(); return h == 1 })
	_, ws := hub.latest()
	ws.Close(protocol.CloseReplaced, "replaced")
	select {
	case err := <-done:
		if !errors.Is(err, errFatal) {
			t.Fatalf("run ended with %v, want errFatal", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a replaced daemon must not reconnect")
	}
}

func TestEnvOf(t *testing.T) {
	wsl := &pb.SessionRef{EnvId: "wsl:Ubuntu", SessionId: "claude:s1"}
	for _, c := range []struct {
		env  *pb.Envelope
		want string
	}{
		{&pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{Session: wsl}}}, "wsl:Ubuntu"},
		{&pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{EnvId: "wsl:Ubuntu", Launcher: "claude"}}}, "wsl:Ubuntu"},
		{&pb.Envelope{Body: &pb.Envelope_PutFile{PutFile: &pb.PutFile{Session: wsl}}}, "wsl:Ubuntu"},
		{&pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "native"}}}, "native"},
		{&pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{}}}, ""},
	} {
		if got := envOf(c.env); got != c.want {
			t.Errorf("%T: %q, want %q", c.env.Body, got, c.want)
		}
	}
}

type fakeLocalEnv struct {
	id       string
	caps     []string
	ixs      map[string]bool
	mu       sync.Mutex
	cursors  []*pb.ItemCursor
	reqs     []*pb.Envelope
	evs      []*pb.Envelope
	attached bool
	detached bool
}

func (f *fakeLocalEnv) ID() string { return f.id }
func (f *fakeLocalEnv) Info() *pb.EnvInfo {
	return &pb.EnvInfo{EnvId: f.id, Name: f.id, Status: pb.EnvStatus_ENV_STATUS_ONLINE}
}
func (f *fakeLocalEnv) Capabilities() []string { return f.caps }
func (f *fakeLocalEnv) OwnsInteraction(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ixs[id]
}
func (f *fakeLocalEnv) Attach(_ context.Context, _ Uplink, cursors []*pb.ItemCursor) error {
	f.mu.Lock()
	f.attached = true
	f.cursors = cursors
	f.mu.Unlock()
	return nil
}
func (f *fakeLocalEnv) Detach(_ context.Context) {
	f.mu.Lock()
	f.detached = true
	f.mu.Unlock()
}
func (f *fakeLocalEnv) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	if req.GetListLaunchers() != nil {
		return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: &pb.LauncherList{
			Launchers: []*pb.Launcher{{Name: f.id + "-launcher"}},
		}}}, nil
	}
	return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
}
func (f *fakeLocalEnv) HandleEvent(_ context.Context, ev *pb.Envelope) {
	f.mu.Lock()
	f.evs = append(f.evs, ev)
	f.mu.Unlock()
}

func TestHubLinkMultiEnvironmentRouting(t *testing.T) {
	legacy := &fakeLocalEnv{id: "native", caps: []string{protocol.CapTerminal, protocol.CapTunnel}, ixs: map[string]bool{"ix_legacy": true}}
	rtEnv := &fakeLocalEnv{id: "runtime", caps: []string{protocol.CapRuntime, protocol.CapTunnel}, ixs: map[string]bool{"ix_rt": true}}

	link := NewHubLinkWithEnvs(&Credentials{}, nil, legacy, rtEnv)
	hello := link.hello()
	if len(hello.Envs) != 2 || hello.Envs[0].EnvId != "native" || hello.Envs[1].EnvId != "runtime" {
		t.Fatalf("hello envs = %v", hello.Envs)
	}
	// The environments' caps, deduplicated, plus the daemon's own hub_plugins
	// (it forwards `bonfire tool` calls to Firelink plugins).
	want := []string{protocol.CapTerminal, protocol.CapTunnel, protocol.CapRuntime, protocol.CapHubPlugins}
	if !slices.Equal(hello.Capabilities, want) {
		t.Fatalf("capabilities = %v, want %v", hello.Capabilities, want)
	}

	ctx := context.Background()
	// Route by explicit env_id.
	rep1, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: "runtime"}}})
	if err != nil || rep1.GetLauncherList().GetLaunchers()[0].GetName() != "runtime-launcher" {
		t.Fatalf("runtime launchers = %v, %v", rep1, err)
	}
	rep2, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: "native"}}})
	if err != nil || rep2.GetLauncherList().GetLaunchers()[0].GetName() != "native-launcher" {
		t.Fatalf("native launchers = %v, %v", rep2, err)
	}

	// Empty env_id falls back to primary (native).
	repDefault, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{}}})
	if err != nil || repDefault.GetLauncherList().GetLaunchers()[0].GetName() != "native-launcher" {
		t.Fatalf("default launchers = %v, %v", repDefault, err)
	}

	// Unknown env_id returns env_offline when multiple local envs exist.
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: "nope"}}}); protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("unknown env err = %v, want env_offline", err)
	}

	// Route ResolveInteraction by OwnsInteraction.
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_rt"}}}); err != nil {
		t.Fatalf("resolve ix_rt: %v", err)
	}
	if len(rtEnv.reqs) != 2 || rtEnv.reqs[1].GetResolveInteraction().GetInteractionId() != "ix_rt" {
		t.Fatalf("ix_rt did not route to runtime env: %v", rtEnv.reqs)
	}

	// Route HandleEvent by env_id and SessionRef.
	link.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{EnvId: "runtime", SessionId: "claude:1"}}})
	if len(rtEnv.evs) != 1 || len(legacy.evs) != 0 {
		t.Fatalf("event routing mismatch: rt=%d legacy=%d", len(rtEnv.evs), len(legacy.evs))
	}

	// Route new 800-range runtime requests by SessionRef.
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{
		Session: &pb.SessionRef{EnvId: "runtime", SessionId: "claude:1"},
	}}}); err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if len(rtEnv.reqs) != 3 || rtEnv.reqs[2].GetForkSession() == nil {
		t.Fatalf("ForkSession did not route to runtime env")
	}

	// Cursors are partitioned per local env.
	allCursors := []*pb.ItemCursor{
		{EnvId: "native", SessionId: "s1"},
		{EnvId: "runtime", SessionId: "s2"},
		{EnvId: "", SessionId: "s3"},
	}
	if got := cursorsForEnv(allCursors, legacy, true); len(got) != 2 {
		t.Fatalf("primary cursors = %v, want 2", got)
	}
	if got := cursorsForEnv(allCursors, rtEnv, false); len(got) != 1 || got[0].SessionId != "s2" {
		t.Fatalf("runtime cursors = %v, want [s2]", got)
	}

	// AddEnv succeeds before Run and fails once Run has started.
	extra := &fakeLocalEnv{id: "extra"}
	if err := link.AddEnv(extra); err != nil {
		t.Fatalf("AddEnv before Run: %v", err)
	}
	ctxRun, cancelRun := context.WithCancel(context.Background())
	cancelRun()
	_ = link.Run(ctxRun)
	if err := link.AddEnv(&fakeLocalEnv{id: "late"}); err == nil {
		t.Fatalf("AddEnv after Run unexpectedly succeeded")
	}
}
