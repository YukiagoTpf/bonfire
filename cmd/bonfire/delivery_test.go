package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/coder/websocket"
)

type refusingHub struct{ reason pb.Refusal }

func (h refusingHub) HandleEvent(context.Context, *pb.Envelope) {}
func (h refusingHub) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetClientHello() != nil {
		return &pb.Envelope{Body: &pb.Envelope_Welcome{Welcome: &pb.Welcome{}}}, nil
	}
	return nil, &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, InFlight: true, Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: pb.Delivery_DELIVERY_UNKNOWN, Refusal: h.reason}}}}
}

func TestSendCmdUnconfirmed(t *testing.T) {
	for reason, want := range map[pb.Refusal]string{pb.Refusal_REFUSAL_NOT_SUBMITTED: "still in the agent's input box", pb.Refusal_REFUSAL_NOT_CONFIRMED: "could not be confirmed"} {
		t.Run(reason.String(), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				protocol.NewConn(protocol.NewWebSocket(ws), refusingHub{reason}, nil).Run(r.Context())
			}))
			defer server.Close()
			c, err := client.Dial(t.Context(), &client.Credentials{HubURL: server.URL, Token: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			fleet := client.NewFleet()
			fleet.Apply(&pb.FleetUpdate{Sessions: []*pb.SessionSummary{{Ref: &pb.SessionRef{MachineId: "m", EnvId: "native", SessionId: "claude:s"}}}})
			err = sendCmd(t.Context(), c, fleet, []string{"claude:s", "hello"})
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "not sent") {
				t.Fatalf("send output %v, want %q", err, want)
			}
		})
	}
}
