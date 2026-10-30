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
	link := NewHubLink(&Credentials{HubURL: srv.URL, Token: "machine-token"}, r.env, r.ix, dialogs, r.act, nil)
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
	link := NewHubLink(&Credentials{HubURL: srv.URL, Token: "wrong"}, r.env, r.ix, NewScreenDialogs(r.env, r.ix, r.act, nil), r.act, nil)
	ctx, cancel := context.WithTimeout(r.ctx, 1500*time.Millisecond)
	defer cancel()
	// A plain 401 is retried (the hub may be restarting); it must not crash.
	if err := link.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}
