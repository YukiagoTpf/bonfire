package hub

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The hub logs how an app says its last connections ended, and how this
// one ended.
func TestLinkLog(t *testing.T) {
	logs := &syncBuf{}
	store := openTestStore(t)
	h, err := New(store, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	code, _ := store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	got, _ := pairHTTP(t, srv.URL, code)

	ws := dialWS(t, srv.URL, "/v1/client", got.Token)
	conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
	go conn.Run(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now().UnixMilli()
	_, err = conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
		ProtocolVersion: protocol.Version, Platform: "ios", AppVersion: "1.0", DeviceId: got.DeviceID,
		Drops: []*pb.LinkDrop{{
			Conn: 3, OpenedAt: now - 95_000, ClosedAt: now - 5_000, Reason: "receive failed: " + strings.Repeat("x", 300),
			Network: "wifi+vpn->cellular+vpn", Welcomed: true,
		}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	ws.Close(4000, "bye")

	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "link closed") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	out := logs.String()
	for _, want := range []string{
		`msg="app drop"`, "conn=3", "lasted=1m30s", "network=wifi+vpn->cellular+vpn", "welcomed=true", "xxx…",
		`msg="link closed"`, "kind=client", `why="peer closed 4000 \"bye\""`, "platform=ios", "app=1.0", "foreground=true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %s:\n%s", want, out)
		}
	}
}

func TestMeterNamesItsEnd(t *testing.T) {
	a, _ := protocol.Pipe()
	m := newMeter(a, slog.New(slog.DiscardHandler), "192.0.2.1")
	if got := m.reason(websocket.CloseError{Code: websocket.StatusGoingAway, Reason: "away"}); got != `peer closed 1001 "away"` {
		t.Errorf("peer close: %s", got)
	}
	m.Close("write failed")
	m.CloseWith(protocol.CloseOverloaded, "too slow")
	if got := m.reason(nil); got != "hub: write failed" {
		t.Errorf("hub close: %s", got)
	}
}

func TestFrameBody(t *testing.T) {
	f, _ := proto.Marshal(&pb.Envelope{Body: &pb.Envelope_SessionItems{SessionItems: &pb.SessionItems{}}})
	if got := frameBody(f); got != "session_items" {
		t.Errorf("body %q", got)
	}
	if got := logText("短" + strings.Repeat("长", 100)); len(got) > maxDropText+len("…") || !strings.HasSuffix(got, "…") {
		t.Errorf("clipped %q", got)
	}
}

// An app keeps one connection: a new one ends the old, which may be dead
// and still count as in front.
func TestNewerConnectionReplacesOlder(t *testing.T) {
	h := newTestHub(t)
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	code, _ := h.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	got, _ := pairHTTP(t, srv.URL, code)
	hello := func(platform string) (*websocket.Conn, chan error) {
		ws := dialWS(t, srv.URL, "/v1/client", got.Token)
		conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
		done := make(chan error, 1)
		go func() { done <- conn.Run(context.Background()) }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
			ProtocolVersion: protocol.Version, Platform: platform, DeviceId: got.DeviceID,
		}}}); err != nil {
			t.Fatal(err)
		}
		return ws, done
	}

	_, cli := hello("cli/darwin")
	_, first := hello("ios")
	select {
	case err := <-cli:
		t.Fatalf("a command line's connection ended: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	_, second := hello("ios")
	select {
	case err := <-first:
		if c := websocket.CloseStatus(err); c != websocket.StatusGoingAway {
			t.Fatalf("older connection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("older connection stays open")
	}
	select {
	case err := <-second:
		t.Fatalf("newer connection ended: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}
