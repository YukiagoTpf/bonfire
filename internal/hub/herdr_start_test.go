package hub

import (
	"errors"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

func testHostUnavailable(kind pb.HostProblemKind) *protocol.Error {
	return &protocol.Error{Msg: &pb.Error{
		Code: protocol.CodeHostUnavailable, Message: "Start herdr or check your configuration.",
		Detail: &pb.Error_HostProblem{HostProblem: &pb.HostProblem{
			Kind: kind, Version: "0.9.5", MinVersion: "0.9.2", Detail: "test detail",
		}},
	}}
}

func TestStartSessionForwardsHerdrProblem(t *testing.T) {
	for _, status := range []pb.EnvStatus{pb.EnvStatus_ENV_STATUS_HOST_DOWN, pb.EnvStatus_ENV_STATUS_HOST_STARTING} {
		t.Run(status.String(), func(t *testing.T) {
			th := newTestHub(t)
			d := th.connectWith(t, func(hello *pb.DaemonHello) { hello.Envs[0].Status = status })
			want := testHostUnavailable(pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF)
			d.mu.Lock()
			d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				if req.GetStartSession() != nil {
					return nil, want
				}
				return nil, protocol.Errorf(protocol.CodeInternal, "unexpected request")
			}
			d.mu.Unlock()
			c := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
			_, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
				MachineId: th.dev.ID, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj",
			}}})
			var pe *protocol.Error
			if !errors.As(err, &pe) || !proto.Equal(pe.Msg, want.Msg) {
				t.Fatalf("wanted unchanged daemon error, got %v", err)
			}
			_, err = c.call(t, &pb.Envelope{Body: &pb.Envelope_SendKeys{SendKeys: &pb.SendKeys{
				Session: &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "claude:old"},
			}}})
			if protocol.CodeOf(err) != protocol.CodeEnvOffline {
				t.Fatalf("unexpected forwarding of SendKeys: %v", err)
			}
		})
	}
}
