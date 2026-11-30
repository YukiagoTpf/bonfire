package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// LocalPairingRequest starts desktop sign-in over the same-user socket.
type LocalPairingRequest struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	OS   string `json:"os"`
}

type LocalPairingResponse struct {
	Ticket *pb.LocalPairingTicket `json:"ticket,omitempty"`
	HubURL string                 `json:"hub_url,omitempty"`
	Pin    string                 `json:"pin,omitempty"`
	Error  string                 `json:"error,omitempty"`
}

// DesktopPairingAddress exposes only the HTTPS origin and its certificate pin.
func (c *Credentials) DesktopPairingAddress() (string, string) {
	u, err := url.Parse(c.HubURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(c.Pin != "" && !certpin.Valid(c.Pin)) {
		return "", ""
	}
	return u.Scheme + "://" + u.Host, c.Pin
}

func (h *HubLink) requestLocalPairing(ctx context.Context, input *LocalPairingRequest) LocalPairingResponse {
	address, pin := h.creds.DesktopPairingAddress()
	if address == "" {
		return LocalPairingResponse{Error: protocol.CodeUnsupported}
	}
	h.mu.RLock()
	conn, supported := h.pairingConn, h.pairRequests
	h.mu.RUnlock()
	if conn == nil {
		return LocalPairingResponse{Error: protocol.CodeDisconnected}
	}
	if !supported {
		return LocalPairingResponse{Error: protocol.CodeUnsupported}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_RequestLocalPairing{
		RequestLocalPairing: &pb.RequestLocalPairing{Name: input.Name, Platform: "desktop", Os: input.OS},
	}})
	if err != nil {
		code := protocol.CodeOf(err)
		if code == "" {
			code = protocol.CodeDisconnected
		}
		return LocalPairingResponse{Error: code}
	}
	if ticket := reply.GetLocalPairingTicket(); ticket != nil {
		return LocalPairingResponse{Ticket: ticket, HubURL: address, Pin: pin}
	}
	return LocalPairingResponse{Error: protocol.CodeUnsupported}
}

// RequestDesktopPairing asks the local daemon without loading its credentials.
func RequestDesktopPairing(ctx context.Context, home, name, os string) (LocalPairingResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	c, err := dialLocal(ctx, SocketPath(home))
	if err != nil {
		return LocalPairingResponse{}, err
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	if err := c.SetDeadline(deadline); err != nil {
		return LocalPairingResponse{}, err
	}
	if err := writeJSON(c, LocalPairingRequest{Kind: "request_pairing", Name: name, OS: os}); err != nil {
		return LocalPairingResponse{}, err
	}
	var result LocalPairingResponse
	err = json.NewDecoder(io.LimitReader(c, 16<<10)).Decode(&result)
	return result, err
}
