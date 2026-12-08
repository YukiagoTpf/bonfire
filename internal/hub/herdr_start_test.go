package hub

import (
	"errors"
	"fmt"
	"testing"
	"time"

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
	// What the daemon answers to a start reaches the client unchanged.
	// The start itself goes to the runtime environment beside herdr.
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

func TestForwardsWithoutHerdr(t *testing.T) {
	for _, status := range []pb.EnvStatus{
		pb.EnvStatus_ENV_STATUS_HOST_DOWN,
		pb.EnvStatus_ENV_STATUS_HOST_STARTING,
		pb.EnvStatus_ENV_STATUS_SLEEPING,
		pb.EnvStatus_ENV_STATUS_OFFLINE,
	} {
		t.Run(status.String(), func(t *testing.T) {
			th := newTestHub(t)
			const envID = "native"
			ref := &pb.SessionRef{MachineId: th.dev.ID, EnvId: envID, SessionId: "claude:old"}
			d := th.connectWith(t, func(hello *pb.DaemonHello) { hello.Envs[0].Status = status })
			want := &pb.LauncherList{Launchers: []*pb.Launcher{{Name: "claude", Agent: "claude"}}}
			d.mu.Lock()
			d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
				if req.GetListLaunchers() != nil {
					return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: want}}, nil
				}
				return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
			}
			d.mu.Unlock()
			client := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
			peer := &linkPeer{h: th.Hub, scope: LinkScope{All: true}, dev: &Device{Role: pb.DeviceRole_DEVICE_ROLE_OWNER}}
			peer.welcomed.Store(true)
			awake := status == pb.EnvStatus_ENV_STATUS_HOST_DOWN || status == pb.EnvStatus_ENV_STATUS_HOST_STARTING
			check := func(t *testing.T, err error, forwarded bool) {
				t.Helper()
				if forwarded && err != nil || !forwarded && protocol.CodeOf(err) != protocol.CodeEnvOffline {
					t.Fatalf("forwarded=%t, got %v", forwarded, err)
				}
			}
			t.Run("client launchers", func(t *testing.T) {
				reply, err := client.call(t, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{
					ListLaunchers: &pb.ListLaunchers{MachineId: th.dev.ID, EnvId: envID},
				}})
				// The session would start in the runtime environment, so
				// that one answers, whatever herdr is doing.
				check(t, err, true)
				if !proto.Equal(reply.GetLauncherList(), want) {
					t.Fatalf("launcher list: %v", reply)
				}
			})
			t.Run("linked launchers", func(t *testing.T) {
				reply, err := peer.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_ListLaunchers{
					ListLaunchers: &pb.ListLaunchers{MachineId: th.dev.ID, EnvId: envID},
				}})
				// Over a hub link too: the machine's own hub answers with
				// the environment the session would run in.
				check(t, err, true)
				if !proto.Equal(reply.GetLauncherList(), want) {
					t.Fatalf("linked launcher list: %v", reply)
				}
			})
			t.Run("client models for a new session", func(t *testing.T) {
				_, err := client.call(t, &pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{MachineId: th.dev.ID, EnvId: envID, Launcher: "claude"}}})
				check(t, err, true)
			})
			for _, req := range []*pb.Envelope{
				{Body: &pb.Envelope_ListCommands{ListCommands: &pb.ListCommands{Session: ref}}},
				{Body: &pb.Envelope_ListFiles{ListFiles: &pb.ListFiles{Session: ref}}},
				{Body: &pb.Envelope_ListChanges{ListChanges: &pb.ListChanges{Session: ref}}},
				{Body: &pb.Envelope_FetchFile{FetchFile: &pb.FetchFile{Session: ref}}},
			} {
				t.Run(fmt.Sprintf("%T", req.GetBody()), func(t *testing.T) {
					_, err := client.call(t, req)
					check(t, err, awake)
				})
			}
			for _, req := range []*pb.Envelope{
				{Body: &pb.Envelope_SourceItemsRequest{SourceItemsRequest: &pb.SourceItemsRequest{Session: ref}}},
				{Body: &pb.Envelope_SourceItemFull{SourceItemFull: &pb.SourceItemFull{Session: ref}}},
				{Body: &pb.Envelope_PutFile{PutFile: &pb.PutFile{Session: ref}}},
				{Body: &pb.Envelope_ReadBlob{ReadBlob: &pb.ReadBlob{Session: ref}}},
				{Body: &pb.Envelope_InputIdleRequest{InputIdleRequest: &pb.InputIdleRequest{}}},
			} {
				t.Run(fmt.Sprintf("%T", req.GetBody()), func(t *testing.T) {
					_, err := th.forward(th.dev.ID, envID, req, time.Second)
					check(t, err, awake)
				})
			}
			t.Run("session models still require a pane", func(t *testing.T) {
				_, err := client.call(t, &pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{Session: ref}}})
				check(t, err, false)
			})
		})
	}
}
