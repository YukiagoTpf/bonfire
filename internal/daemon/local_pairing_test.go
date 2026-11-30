package daemon

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type pairingHub struct {
	in chan *pb.RequestLocalPairing
}

func (h pairingHub) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	h.in <- req.GetRequestLocalPairing()
	return &pb.Envelope{Body: &pb.Envelope_LocalPairingTicket{LocalPairingTicket: &pb.LocalPairingTicket{
		RequestId: "fixture", Secret: "wait-secret", MatchCode: "0123",
	}}}, nil
}

func (pairingHub) HandleEvent(context.Context, *pb.Envelope) {}

func TestDesktopPairingOverLocalIPC(t *testing.T) {
	dir := ""
	if runtime.GOOS != "windows" {
		dir = "/tmp"
	}
	home, err := os.MkdirTemp(dir, "bf-pair-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	server, err := ListenLocal(SocketPath(home), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	hub := pairingHub{in: make(chan *pb.RequestLocalPairing, 1)}
	a, b := protocol.Pipe()
	out, in := protocol.NewConn(a, nil, nil), protocol.NewConn(b, hub, nil)
	go out.Run(ctx)
	go in.Run(ctx)
	address, pin := "https://hub.example.com", "sha256:"+strings.Repeat("a", 64)
	link := newHubLink(&Credentials{HubURL: address, Pin: pin, Token: "machine-token"}, nil, nil)
	server.pairing = link.requestLocalPairing
	go func() { defer close(done); server.Serve(ctx) }()
	for _, state := range []struct {
		conn *protocol.Conn
		cap  bool
		code string
	}{
		{nil, false, protocol.CodeDisconnected},
		{out, false, protocol.CodeUnsupported},
		{out, true, ""},
		{nil, false, protocol.CodeDisconnected},
	} {
		link.mu.Lock()
		link.pairingConn, link.pairRequests = state.conn, state.cap
		link.mu.Unlock()
		resp, err := RequestDesktopPairing(ctx, home, "My Desktop", "darwin")
		if err != nil || resp.Error != state.code {
			t.Fatalf("local pairing response: %v, %v", resp, err)
		}
		if state.code != "" {
			if resp.Ticket != nil || resp.HubURL != "" || resp.Pin != "" {
				t.Fatalf("denied request leaked the ticket or address: %v", resp)
			}
			continue
		}
		if resp.Ticket.GetMatchCode() != "0123" || resp.Ticket.GetSecret() != "wait-secret" ||
			resp.HubURL != address || resp.Pin != pin {
			t.Fatalf("local ticket: %v", resp)
		}
		req := <-hub.in
		if req.GetPlatform() != "desktop" || req.GetName() != "My Desktop" || req.GetOs() != "darwin" {
			t.Fatalf("hub request: %v", req)
		}
	}
}
