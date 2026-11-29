package main

import (
	"errors"
	"fmt"
	"os"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func hubPluginToolCmd(args []string) error {
	const usage = "usage: bonfire tool <plugin> <command> [args...]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		return nil
	}
	if len(args) < 2 || !protocol.ValidHubToolCall(args[0], args[1], args[2:]) {
		return errors.New(usage)
	}
	if os.Getenv("BONFIRE_SESSION_TOKEN") == "" {
		return errors.New("plugin tools require a Bonfire agent session token")
	}
	input, err := protojson.Marshal(&pb.HubPluginAgentCall{PluginId: args[0], Command: args[1], Args: args[2:]})
	if err != nil {
		return err
	}
	socket, req, err := teamTarget(input)
	if err != nil {
		return err
	}
	resp, err := daemon.CallPluginTool(socket, req)
	if err != nil {
		return err
	}
	if resp.InFlight {
		return fmt.Errorf("%s (the tool may have run)", resp.Error)
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	var result pb.HubPluginToolResult
	if err := protojson.Unmarshal(resp.Reply, &result); err != nil {
		return errors.New("invalid hub plugin tool result")
	}
	_, err = fmt.Fprintln(os.Stdout, result.GetOutput())
	return err
}
