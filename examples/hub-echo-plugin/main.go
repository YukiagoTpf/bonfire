// The hub echo plugin shows the stdio handshake, events, pushes and tools.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func main() {
	flag.Parse()
	if err := runPlugin(context.Background(), protocol.NewStream(os.Stdin, os.Stdout, nil)); err != nil {
		fmt.Fprintln(os.Stderr, "hub echo plugin disconnected")
		os.Exit(1)
	}
}

type echoPlugin struct {
	events chan *pb.HubPluginTurnEnded
}

func runPlugin(ctx context.Context, t protocol.Transport) error {
	p := &echoPlugin{events: make(chan *pb.HubPluginTurnEnded, 1)}
	c := protocol.NewConn(t, p, slog.New(slog.DiscardHandler))
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer c.Close("echo plugin done")
	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	reply, err := c.Call(startup, &pb.Envelope{Body: &pb.Envelope_HubPluginHello{
		HubPluginHello: &pb.HubPluginHello{ProtocolVersion: protocol.Version},
	}})
	cancel()
	if err != nil {
		return err
	}
	welcome := reply.GetHubPluginWelcome()
	if welcome.GetToken() == "" {
		return protocol.Errorf(protocol.CodeForbidden, "hub did not grant a plugin token")
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return nil
		case turn := <-p.events:
			body := turn.GetDigest()
			if body == "" {
				body = "A turn ended"
			}
			title := welcome.GetConfig()["title"]
			if title == "" {
				title = "Echo"
			}
			notify, cancel := context.WithTimeout(ctx, protocol.HubPluginCallTimeout)
			_, _ = c.Call(notify, &pb.Envelope{Body: &pb.Envelope_HubPluginNotify{HubPluginNotify: &pb.HubPluginNotify{
				Token: welcome.GetToken(), Title: title, Body: body,
				Level:  pb.HubPluginNotificationLevel_HUB_PLUGIN_NOTIFICATION_LEVEL_INFO,
				Target: &pb.HubPluginNotify_Session{Session: turn.GetSession()},
			}}})
			cancel()
		}
	}
}

func (p *echoPlugin) HandleRequest(_ context.Context, env *pb.Envelope) (*pb.Envelope, error) {
	if env.GetHubPluginPing() != nil {
		return nil, nil
	}
	if call := env.GetHubPluginInvoke(); call.GetCommand() == "echo" {
		return &pb.Envelope{Body: &pb.Envelope_HubPluginToolResult{HubPluginToolResult: &pb.HubPluginToolResult{
			Output: strings.Join(call.GetArgs(), " "),
		}}}, nil
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unknown echo plugin operation")
}

func (p *echoPlugin) HandleEvent(_ context.Context, env *pb.Envelope) {
	if turn := env.GetHubPluginEvent().GetTurnEnded(); turn != nil {
		select {
		case p.events <- turn:
		default:
		}
	}
}
