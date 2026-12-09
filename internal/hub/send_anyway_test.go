package hub

import (
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

func TestClientSendAnywayAfterRefusal(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	const sid = "agy:one"
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: sid, HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey(sid)) != nil })
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetSendMessage(); m != nil && !m.GetSendAnyway() {
			d.sends <- m
			return nil, &protocol.Error{Msg: &pb.Error{
				Code: protocol.CodeRefused,
				Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
					Refusal: pb.Refusal_REFUSAL_DIALOG_OPEN, Delivery: pb.Delivery_DELIVERY_NONE, ScreenUnrecognized: true,
				}},
			}}
		}
		return nil, nil
	}
	d.mu.Unlock()

	m := &pb.SendMessage{Session: splitKey(th.skey(sid)), Text: "hi", ClientMsgId: "same-id"}
	req := &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: m}}
	_, err := c.call(t, req)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused ||
		pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_DIALOG_OPEN ||
		pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_NONE || !pe.Msg.GetRefusal().GetScreenUnrecognized() {
		t.Fatalf("first send = %v; want unrecognized-screen refusal", err)
	}
	if got := <-d.sends; !proto.Equal(got, m) {
		t.Fatalf("first send forwarded %v, want %v", got, m)
	}
	m.SendAnyway = true
	for range 2 {
		reply, err := c.call(t, req)
		if err != nil || reply.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("send anyway = %v, %v", reply, err)
		}
	}
	select {
	case got := <-d.sends:
		if !proto.Equal(got, m) {
			t.Fatalf("send anyway forwarded %v, want %v", got, m)
		}
	default:
		t.Fatal("send anyway was not forwarded")
	}
	select {
	case got := <-d.sends:
		t.Fatalf("delivered request forwarded again: %v", got)
	default:
	}
}
