package daemon

import (
	"context"
	"errors"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (a *Actions) PluginTool(ctx context.Context, req TeamLocalRequest) TeamLocalResponse {
	fail := func(code, message string) TeamLocalResponse {
		return TeamLocalResponse{ErrorCode: code, Error: message}
	}
	resolve := a.getRuntimeCaller()
	if req.SessionToken == "" || resolve == nil {
		return fail(protocol.CodeForbidden, "plugin tools require an active session token")
	}
	env, session, ok := resolve(req.SessionToken)
	if !ok || env == "" || session == "" {
		return fail(protocol.CodeForbidden, "invalid plugin tool session token")
	}
	var input pb.HubPluginAgentCall
	if err := protojson.Unmarshal(req.Op, &input); err != nil ||
		!protocol.ValidHubToolCall(input.GetPluginId(), input.GetCommand(), input.GetArgs()) {
		return fail(protocol.CodeInvalid, "invalid hub plugin tool call")
	}
	input.Session = &pb.SessionRef{EnvId: env, SessionId: session}
	caller := a.env.hubCaller()
	if caller == nil {
		return fail(protocol.CodeEnvOffline, "not connected to the hub")
	}
	cctx, cancel := context.WithTimeout(ctx, protocol.HubPluginApprovalWait+protocol.HubPluginCallTimeout+callTimeout)
	defer cancel()
	reply, err := caller.Call(cctx, &pb.Envelope{Body: &pb.Envelope_HubPluginAgentCall{HubPluginAgentCall: &input}})
	if err != nil {
		var wire *protocol.Error
		if errors.As(err, &wire) {
			return TeamLocalResponse{Error: wire.Msg.GetMessage(), ErrorCode: wire.Code(), InFlight: wire.Msg.GetInFlight()}
		}
		return TeamLocalResponse{Error: "hub did not return a tool result", ErrorCode: protocol.CodeEnvOffline, InFlight: true}
	}
	result := reply.GetHubPluginToolResult()
	if result == nil {
		return fail(protocol.CodeInvalid, "invalid hub plugin tool result")
	}
	data, err := protojson.Marshal(result)
	if err != nil {
		return fail(protocol.CodeInternal, "could not read tool result")
	}
	return TeamLocalResponse{Reply: data}
}
