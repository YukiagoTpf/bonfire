package daemon

import (
	"context"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type pluginToolUplink struct {
	got *pb.HubPluginAgentCall
}

func (*pluginToolUplink) Notify(context.Context, *pb.Envelope) error { return nil }

func (u *pluginToolUplink) Call(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	u.got = req.GetHubPluginAgentCall()
	return &pb.Envelope{Body: &pb.Envelope_HubPluginToolResult{HubPluginToolResult: &pb.HubPluginToolResult{Output: "result"}}}, nil
}

func TestHubPluginToolRequiresSessionToken(t *testing.T) {
	rig := newTeamRig(t)
	up := &pluginToolUplink{}
	if err := rig.env.Attach(rig.ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rig.act.SetRuntimeCaller(func(token string) (string, string, bool) {
		return "runtime", "claude:caller", token == "fixture-token"
	})
	op, err := protojson.Marshal(&pb.HubPluginAgentCall{
		Session:  &pb.SessionRef{MachineId: "forged", EnvId: "forged", SessionId: "forged"},
		PluginId: "echo", Command: "echo", Args: []string{"value"},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := TeamLocalRequest{Pane: "w1:p1", EnvID: "forged", SessionID: "forged", Op: op}
	for _, token := range []string{"", "wrong"} {
		req.SessionToken = token
		if got := rig.act.PluginTool(t.Context(), req); got.ErrorCode != protocol.CodeForbidden || up.got != nil {
			t.Fatal("unverified caller reached the hub")
		}
	}
	req.SessionToken = "fixture-token"
	if got := rig.act.PluginTool(t.Context(), req); got.Error != "" {
		t.Fatal(got.Error)
	}
	if ref := up.got.GetSession(); ref.GetMachineId() != "" || ref.GetEnvId() != "runtime" ||
		ref.GetSessionId() != "claude:caller" {
		t.Fatal("daemon forwarded a caller-supplied identity")
	}
}
