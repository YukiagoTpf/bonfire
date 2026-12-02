package hub

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func tunnelOpen(port uint32, id string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_TunnelOpen{TunnelOpen: &pb.TunnelOpen{MachineId: "", EnvId: "native", Port: port, TunnelId: id}}}
}

func TestTunnels(t *testing.T) {
	th := newTestHub(t)
	open := func(c *fakeClient, port uint32, id string) error {
		ev := tunnelOpen(port, id)
		ev.GetTunnelOpen().MachineId = th.dev.ID
		_, err := c.call(t, ev)
		return err
	}
	owner := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	limited := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)

	// A daemon from before port forwarding.
	old := th.connect(t)
	if err := open(owner, 8000, "a"); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("old daemon: %v", err)
	}
	old.disconnect()
	if err := open(owner, 8000, "a"); protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("offline: %v", err)
	}

	d := th.connectWith(t, func(h *pb.DaemonHello) {
		h.Capabilities = append(h.Capabilities, protocol.CapTunnel)
		h.Envs[0].Status = pb.EnvStatus_ENV_STATUS_HOST_DOWN
	})
	if err := open(limited, 8000, "a"); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("limited: %v", err)
	}
	if err := open(owner, 1, "a"); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("closed port: %v", err)
	}
	<-d.tunnelOpens
	if err := open(owner, 8000, "a"); err != nil {
		t.Fatal(err)
	}
	o := <-d.tunnelOpens
	if o.Port != 8000 || o.EnvId != "native" || o.TunnelId == "a" {
		t.Fatalf("daemon asked %v", o)
	}
	if err := open(owner, 8000, "a"); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("same id twice: %v", err)
	}

	// Bytes both ways, under each end's own id.
	owner.conn.Notify(t.Context(), &pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: "a", Data: []byte("GET /")}}})
	owner.conn.Notify(t.Context(), &pb.Envelope{Body: &pb.Envelope_TunnelAck{TunnelAck: &pb.TunnelAck{TunnelId: "a", Received: 7}}})
	if ev := (<-d.tunnelEvs).GetTunnelData(); ev.TunnelId != o.TunnelId || string(ev.Data) != "GET /" || ev.EnvId != "native" {
		t.Fatalf("daemon got %v", ev)
	}
	if ev := (<-d.tunnelEvs).GetTunnelAck(); ev.TunnelId != o.TunnelId || ev.Received != 7 {
		t.Fatalf("daemon got %v", ev)
	}
	// Another phone cannot write into it.
	limited.conn.Notify(t.Context(), &pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: "a", Data: []byte("x")}}})
	d.send(t, &pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: o.TunnelId, Data: []byte("200 OK")}}})
	if ev := owner.take(t, 1)[0].GetTunnelData(); ev.GetTunnelId() != "a" || string(ev.GetData()) != "200 OK" {
		t.Fatalf("phone got %v", ev)
	}
	d.send(t, &pb.Envelope{Body: &pb.Envelope_TunnelClose{TunnelClose: &pb.TunnelClose{TunnelId: o.TunnelId, Reason: "closed"}}})
	if ev := owner.take(t, 1)[0].GetTunnelClose(); ev.GetTunnelId() != "a" {
		t.Fatalf("phone got %v", ev)
	}
	select {
	case ev := <-d.tunnelEvs:
		t.Fatalf("the other phone's bytes reached the daemon: %v", ev)
	default:
	}

	// The id is free again; the phone going away closes it at the machine,
	// the machine going away at the phone.
	if err := open(owner, 8000, "a"); err != nil {
		t.Fatal(err)
	}
	<-d.tunnelOpens
	other := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if err := open(other, 8000, "b"); err != nil {
		t.Fatal(err)
	}
	o2 := <-d.tunnelOpens
	other.conn.Close("bye")
	<-other.gone
	if ev := (<-d.tunnelEvs).GetTunnelClose(); ev.GetTunnelId() != o2.TunnelId {
		t.Fatalf("daemon got %v", ev)
	}
	d.disconnect()
	if ev := owner.take(t, 1)[0].GetTunnelClose(); ev.GetTunnelId() != "a" || ev.GetReason() != "machine gone" {
		t.Fatalf("phone got %v", ev)
	}
	th.unMu.Lock()
	n := len(th.tunnels) + len(th.tunnelIDs)
	th.unMu.Unlock()
	if n != 0 {
		t.Fatalf("%d tunnels left", n)
	}
}
