package hub

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Port forwarding (docs/protocol.md §9.6): the hub pairs a phone's TCP
// connection with the daemon's, under an id of its own, and passes bytes
// both ways. It holds at most the daemon's window of them for a phone.

type tunnel struct {
	id string // the hub's, towards the daemon
	// The phone's connection, or a link from a hub chaining this one.
	c   sink
	cid string // the client's
	d   *daemonConn
	env string
}

type tunnelKey struct {
	c   sink
	cid string
}

// openTunnel connects a phone to a port on a machine.
func (h *Hub) openTunnel(c sink, m *pb.TunnelOpen) (*pb.TunnelOpened, error) {
	if m.GetPort() == 0 || m.GetPort() > 65535 || m.GetTunnelId() == "" {
		return nil, protocol.Errorf(protocol.CodeInvalid, "a tunnel needs a port and an id")
	}
	h.mu.Lock()
	d := h.daemons[m.GetMachineId()]
	online := h.envOnlineLocked(m.GetMachineId(), m.GetEnvId())
	can := d != nil && protocol.HasCap(d.caps, protocol.CapTunnel)
	h.mu.Unlock()
	if d == nil || !online {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	if !can {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "this machine does not forward ports")
	}
	b := make([]byte, 8)
	rand.Read(b)
	t := &tunnel{id: "tn" + hex.EncodeToString(b), c: c, cid: m.GetTunnelId(), d: d, env: m.GetEnvId()}
	h.unMu.Lock()
	if h.tunnelIDs[tunnelKey{c, t.cid}] != "" {
		h.unMu.Unlock()
		return nil, protocol.Errorf(protocol.CodeInvalid, "tunnel %s is open already", t.cid)
	}
	// Known before the daemon answers: its first bytes may come right after.
	h.tunnels[t.id] = t
	h.tunnelIDs[tunnelKey{c, t.cid}] = t.id
	h.unMu.Unlock()
	_, err := d.call(&pb.Envelope{Body: &pb.Envelope_TunnelOpen{TunnelOpen: &pb.TunnelOpen{
		MachineId: m.GetMachineId(), EnvId: t.env, Port: m.GetPort(), TunnelId: t.id,
	}}})
	if err != nil {
		h.forgetTunnel(t)
		return nil, err
	}
	return &pb.TunnelOpened{TunnelId: t.cid}, nil
}

func (h *Hub) forgetTunnel(t *tunnel) {
	h.unMu.Lock()
	defer h.unMu.Unlock()
	delete(h.tunnels, t.id)
	delete(h.tunnelIDs, tunnelKey{t.c, t.cid})
}

// tunnelFromClient passes a phone's bytes, acknowledgement or close on.
func (h *Hub) tunnelFromClient(c sink, ev *pb.Envelope) {
	var cid string
	switch b := ev.Body.(type) {
	case *pb.Envelope_TunnelData:
		cid = b.TunnelData.GetTunnelId()
	case *pb.Envelope_TunnelAck:
		cid = b.TunnelAck.GetTunnelId()
	case *pb.Envelope_TunnelClose:
		cid = b.TunnelClose.GetTunnelId()
	}
	h.unMu.Lock()
	t := h.tunnels[h.tunnelIDs[tunnelKey{c, cid}]]
	h.unMu.Unlock()
	if t == nil {
		return
	}
	out := &pb.Envelope{}
	switch b := ev.Body.(type) {
	case *pb.Envelope_TunnelData:
		out.Body = &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: t.id, Data: b.TunnelData.GetData(), EnvId: t.env}}
	case *pb.Envelope_TunnelAck:
		out.Body = &pb.Envelope_TunnelAck{TunnelAck: &pb.TunnelAck{TunnelId: t.id, Received: b.TunnelAck.GetReceived(), EnvId: t.env}}
	case *pb.Envelope_TunnelClose:
		h.forgetTunnel(t)
		out.Body = &pb.Envelope_TunnelClose{TunnelClose: &pb.TunnelClose{TunnelId: t.id, Reason: b.TunnelClose.GetReason(), EnvId: t.env}}
	}
	t.d.notify(out)
}

// tunnelFromDaemon passes a machine's bytes or close on to the phone.
func (h *Hub) tunnelFromDaemon(d *daemonConn, ev *pb.Envelope) {
	var id string
	switch b := ev.Body.(type) {
	case *pb.Envelope_TunnelData:
		id = b.TunnelData.GetTunnelId()
	case *pb.Envelope_TunnelClose:
		id = b.TunnelClose.GetTunnelId()
	}
	h.unMu.Lock()
	t := h.tunnels[id]
	h.unMu.Unlock()
	if t == nil || t.d != d {
		return
	}
	switch b := ev.Body.(type) {
	case *pb.Envelope_TunnelData:
		t.c.push(&pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: t.cid, Data: b.TunnelData.GetData()}}})
	case *pb.Envelope_TunnelClose:
		h.forgetTunnel(t)
		t.c.push(&pb.Envelope{Body: &pb.Envelope_TunnelClose{TunnelClose: &pb.TunnelClose{TunnelId: t.cid, Reason: b.TunnelClose.GetReason()}}})
	}
}

// closeTunnels ends the tunnels of a phone or a machine that went away,
// telling the other end.
func (h *Hub) closeTunnels(c sink, d *daemonConn) {
	h.unMu.Lock()
	var gone []*tunnel
	for _, t := range h.tunnels {
		if (c != nil && t.c == c) || (d != nil && t.d == d) {
			gone = append(gone, t)
			delete(h.tunnels, t.id)
			delete(h.tunnelIDs, tunnelKey{t.c, t.cid})
		}
	}
	h.unMu.Unlock()
	for _, t := range gone {
		if c != nil {
			go t.d.notify(&pb.Envelope{Body: &pb.Envelope_TunnelClose{TunnelClose: &pb.TunnelClose{TunnelId: t.id, Reason: "phone gone", EnvId: t.env}}})
		} else {
			t.c.push(&pb.Envelope{Body: &pb.Envelope_TunnelClose{TunnelClose: &pb.TunnelClose{TunnelId: t.cid, Reason: "machine gone"}}})
		}
	}
}
