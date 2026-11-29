package main

import (
	"context"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type contractHub struct {
	hello chan struct{}
	push  chan *pb.HubPluginNotify
}

func (h contractHub) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetHubPluginHello().GetProtocolVersion() == protocol.Version {
		close(h.hello)
		return &pb.Envelope{Body: &pb.Envelope_HubPluginWelcome{HubPluginWelcome: &pb.HubPluginWelcome{
			PluginId: "hub-echo", Permissions: []string{"fleet.read", "notify"}, Token: "test-permission-token",
			Config: map[string]string{"title": "Configured title"},
		}}}, nil
	}
	if q := req.GetHubPluginNotify(); q.GetToken() == "test-permission-token" {
		h.push <- q
		return nil, nil
	}
	return nil, protocol.Errorf(protocol.CodeForbidden, "unexpected echo request")
}

func (contractHub) HandleEvent(context.Context, *pb.Envelope) {}

func TestHubPluginContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	plug, host := protocol.Pipe()
	harness := contractHub{hello: make(chan struct{}), push: make(chan *pb.HubPluginNotify, 1)}
	conn := protocol.NewConn(host, harness, nil)
	go func() { _ = conn.Run(ctx) }()
	defer conn.Close("done")
	done := make(chan error, 1)
	go func() { done <- runPlugin(ctx, plug) }()
	select {
	case <-ctx.Done():
		t.Fatal("no plugin hello")
	case <-harness.hello:
	}
	if reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginPing{HubPluginPing: &pb.HubPluginPing{}}}); err != nil || reply.GetOk() == nil {
		t.Fatalf("plugin ping: %v", err)
	}
	ref := &pb.SessionRef{MachineId: "machine", EnvId: "native", SessionId: "session"}
	event := &pb.HubPluginEvent{Event: &pb.HubPluginEvent_TurnEnded{
		TurnEnded: &pb.HubPluginTurnEnded{Session: ref, Digest: "turn summary"},
	}}
	if err := conn.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginEvent{HubPluginEvent: event}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
		t.Fatal("no plugin notification")
	case push := <-harness.push:
		if push.GetTitle() != "Configured title" || push.GetBody() != "turn summary" ||
			push.GetSession().GetSessionId() != "session" {
			t.Fatalf("incorrect plugin notification: %v", push.GetTitle())
		}
	}
	reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginInvoke{
		HubPluginInvoke: &pb.HubPluginInvoke{Session: ref, Role: "solo", Command: "echo", Args: []string{"hello", "world"}},
	}})
	if err != nil || reply.GetHubPluginToolResult().GetOutput() != "hello world" {
		t.Fatalf("echo plugin tool: %v", err)
	}
	conn.Close("done")
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("example did not stop after stdio closed")
	}
}
