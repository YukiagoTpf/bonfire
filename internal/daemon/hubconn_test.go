package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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
