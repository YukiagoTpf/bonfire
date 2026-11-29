package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/plugincli"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const pluginsUsage = `usage:
  bonfire plugins list <machine-id>
  bonfire plugins show <machine-id> <id>
  bonfire plugins available <machine-id> --from <source>
  bonfire plugins install <machine-id> <id> --from <source> [--yes]
  bonfire plugins upgrade <machine-id> <id> [--yes]
  bonfire plugins remove <machine-id> <id> [--purge]
  bonfire plugins config set <machine-id> <id> <name> <value>
  bonfire plugins secret set <machine-id> <id> <NAME>  (reads stdin)
  bonfire plugins source list <machine-id>
  bonfire plugins source add <machine-id> <name> --kind git --url <url> [--ref <ref>] [--trust ask|pinned] [--commit <hash>]...
  bonfire plugins source add <machine-id> <name> --kind dir --path <absolute path>
  bonfire plugins source remove <machine-id> <name>
  bonfire plugins audit [--before <row-id>] [--limit <count>]
  bonfire plugins approvals
  bonfire plugins approve <approval-id> [--yes]
  bonfire plugins deny <approval-id>
Use hub in place of <machine-id> to manage plugins running on Firelink.`

func pluginsCmd(args []string) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		fmt.Println(pluginsUsage)
		return nil
	}
	switch args[0] {
	case "approvals", "approve", "deny":
		return pluginApprovalCmd(args)
	}
	request, err := parsePluginCommand(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	secret := request.request.GetSetSecret()
	c, err := connectClient(ctx, secret != nil)
	if err != nil {
		return err
	}
	defer c.Close()
	if c.Welcome.GetRole() != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return errors.New("only owners can manage machine plugins")
	}
	if !protocol.HasCap(c.Welcome.GetCapabilities(), protocol.CapPlugins) {
		return errors.New("hub does not support plugin management")
	}
	if request.request.GetHub() && !protocol.HasCap(c.Welcome.GetCapabilities(), protocol.CapHubPlugins) {
		return errors.New("hub-side plugin management is unavailable")
	}
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	if secret != nil {
		if err := readRemotePluginSecret(secret, interactive); err != nil {
			return err
		}
		defer clear(secret.Value)
	}
	return runPluginCommand(ctx, c, request, os.Stdin, os.Stdout, os.Stderr, interactive)
}

type pluginCommand struct {
	request *pb.PluginRequest
	audit   *pb.PluginAudit
	showID  string
	sources bool
	yes     bool
}

func parsePluginCommand(args []string) (pluginCommand, error) {
	var command pluginCommand
	req := &pb.PluginRequest{}
	command.request = req
	usageErr := errors.New(pluginsUsage)
	switch args[0] {
	case "audit":
		pos, opt, err := plugincli.Options(args[1:], "before limit", "")
		if err != nil || len(pos) != 0 {
			return command, usageErr
		}
		before, limit := int64(0), uint64(0)
		if v := plugincli.One(opt, "before"); v != "" {
			before, err = strconv.ParseInt(v, 10, 64)
			if err != nil || before < 0 {
				return command, usageErr
			}
		}
		if v := plugincli.One(opt, "limit"); v != "" {
			limit, err = strconv.ParseUint(v, 10, 32)
			if err != nil || limit == 0 || limit > 100 {
				return command, usageErr
			}
		}
		command.audit = &pb.PluginAudit{BeforeId: before, Limit: uint32(limit)}
		return command, nil
	case "list", "show":
		if args[0] == "list" && len(args) != 2 || args[0] == "show" && len(args) != 3 {
			return command, usageErr
		}
		req.MachineId, req.Action = args[1], &pb.PluginRequest_State{State: &pb.PluginGetState{}}
		if args[0] == "show" {
			command.showID = args[2]
			if !protocol.ValidPluginID(command.showID) {
				return command, usageErr
			}
		}
	case "available", "install", "upgrade", "remove":
		var values, toggles string
		switch args[0] {
		case "available":
			values = "from"
		case "install":
			values, toggles = "from", "yes"
		case "upgrade":
			toggles = "yes"
		case "remove":
			toggles = "purge"
		}
		pos, opt, err := plugincli.Options(args[1:], values, toggles)
		if err != nil {
			return command, usageErr
		}
		if args[0] == "available" {
			if len(pos) != 1 {
				return command, usageErr
			}
			req.MachineId = pos[0]
			req.Action = &pb.PluginRequest_Available{Available: &pb.PluginListAvailable{Source: plugincli.One(opt, "from")}}
			break
		}
		if len(pos) != 2 {
			return command, usageErr
		}
		req.MachineId, command.yes = pos[0], plugincli.One(opt, "yes") != ""
		switch args[0] {
		case "install":
			req.Action = &pb.PluginRequest_Install{Install: &pb.PluginInstall{PluginId: pos[1], Source: plugincli.One(opt, "from")}}
		case "upgrade":
			req.Action = &pb.PluginRequest_Upgrade{Upgrade: &pb.PluginUpgrade{PluginId: pos[1]}}
		case "remove":
			req.Action = &pb.PluginRequest_Remove{Remove: &pb.PluginRemove{PluginId: pos[1], Purge: plugincli.One(opt, "purge") != ""}}
		}
	case "config":
		if len(args) != 6 || args[1] != "set" {
			return command, usageErr
		}
		req.MachineId = args[2]
		req.Action = &pb.PluginRequest_SetConfig{SetConfig: &pb.PluginSetConfig{PluginId: args[3], Name: args[4], Value: args[5]}}
	case "secret":
		if len(args) != 5 || args[1] != "set" {
			return command, usageErr
		}
		req.MachineId = args[2]
		req.Action = &pb.PluginRequest_SetSecret{SetSecret: &pb.PluginSetSecret{PluginId: args[3], Name: args[4]}}
	case "source":
		if len(args) < 3 {
			return command, usageErr
		}
		switch args[1] {
		case "list":
			if len(args) != 3 {
				return command, usageErr
			}
			command.sources, req.MachineId = true, args[2]
			req.Action = &pb.PluginRequest_State{State: &pb.PluginGetState{}}
		case "add":
			pos, opt, err := plugincli.Options(args[2:], "kind url path ref trust commit", "")
			if err != nil || len(pos) != 2 {
				return command, usageErr
			}
			req.MachineId = pos[0]
			req.Action = &pb.PluginRequest_AddSource{AddSource: &pb.PluginAddSource{Source: &pb.PluginSource{
				Name: pos[1], Kind: plugincli.One(opt, "kind"), Url: plugincli.One(opt, "url"), Path: plugincli.One(opt, "path"),
				Ref: plugincli.One(opt, "ref"), Trust: plugincli.One(opt, "trust"), Commits: opt["commit"],
			}}}
		case "remove":
			if len(args) != 4 {
				return command, usageErr
			}
			req.MachineId = args[2]
			req.Action = &pb.PluginRequest_RemoveSource{RemoveSource: &pb.PluginRemoveSource{Source: args[3]}}
		default:
			return command, usageErr
		}
	default:
		return command, usageErr
	}
	if req.MachineId == "hub" {
		req.MachineId, req.Hub = "", true
	}
	return command, nil
}

func readRemotePluginSecret(secret *pb.PluginSetSecret, interactive bool) error {
	var value []byte
	var err error
	if interactive {
		fmt.Fprint(os.Stderr, "Plugin secret: ")
		value, err = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		value, err = io.ReadAll(io.LimitReader(os.Stdin, protocol.MaxPluginSecretBytes+1))
	}
	if err != nil || len(value) == 0 || len(value) > protocol.MaxPluginSecretBytes {
		clear(value)
		return errors.New("could not read a nonempty plugin secret within the size limit")
	}
	secret.Value = value
	return nil
}

func runPluginCommand(ctx context.Context, c *client.Client, command pluginCommand, in io.Reader, out, diagnostics io.Writer, interactive bool) error {
	if command.audit != nil {
		reply, err := pluginCall(ctx, c, &pb.Envelope{Body: &pb.Envelope_PluginAudit{PluginAudit: command.audit}})
		if err != nil {
			return err
		}
		return printPluginJSON(out, reply.GetPluginAuditPage())
	}
	req := command.request
	if !protocol.ValidPluginRequest(req) {
		return errors.New("invalid machine plugin request")
	}
	env := &pb.Envelope{Body: &pb.Envelope_PluginRequest{PluginRequest: req}}
	reply, err := pluginCall(ctx, c, env)
	if err != nil {
		return err
	}
	if req.GetState() != nil {
		return printRemotePluginState(out, command, reply.GetPluginState())
	}
	result := reply.GetPluginReply()
	if result == nil {
		return errors.New("unexpected plugin reply")
	}
	if req.GetAvailable() != nil {
		return printPluginJSON(out, result.GetAvailable())
	}
	if req.GetSetSecret() != nil {
		if result.GetSecretStatus() == nil {
			return errors.New("missing plugin secret status")
		}
		return printPluginJSON(out, result.GetSecretStatus())
	}
	if approval := result.GetApproval(); approval != nil {
		fmt.Fprintln(out, "Before:")
		if approval.GetBefore() == nil {
			fmt.Fprintln(out, "(not installed)")
		} else if err := printPluginJSON(out, approval.GetBefore()); err != nil {
			return err
		}
		fmt.Fprintln(out, "After:")
		if err := printPluginJSON(out, approval.GetAfter()); err != nil {
			return err
		}
		if !command.yes {
			if err := approveRemotePlugin(ctx, in, diagnostics, interactive); err != nil {
				return err
			}
		}
		next := proto.Clone(req).(*pb.PluginRequest)
		switch {
		case next.GetInstall() != nil:
			next.GetInstall().ConfirmationToken = approval.GetToken()
		case next.GetUpgrade() != nil:
			next.GetUpgrade().ConfirmationToken = approval.GetToken()
		default:
			return errors.New("unexpected plugin confirmation")
		}
		if approval.GetToken() == "" || !protocol.ValidPluginRequest(next) {
			return errors.New("hub returned an invalid plugin confirmation")
		}
		reply, err = pluginCall(ctx, c, &pb.Envelope{Body: &pb.Envelope_PluginRequest{PluginRequest: next}})
		if err != nil {
			return err
		}
		if reply.GetPluginReply() == nil || reply.GetPluginReply().GetResult() != nil {
			return errors.New("plugin activation was not acknowledged")
		}
	}
	fmt.Fprintln(out, "OK")
	return nil
}

func pluginCall(ctx context.Context, c *client.Client, env *pb.Envelope) (*pb.Envelope, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	reply, err := c.Call(ctx, env)
	var wire *protocol.Error
	if errors.As(err, &wire) && wire.Msg.GetInFlight() ||
		(errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) && env.GetPluginRequest() != nil {
		return nil, fmt.Errorf("%w (the operation may have gone through; check plugin state or audit)", err)
	}
	return reply, err
}

func approveRemotePlugin(ctx context.Context, in io.Reader, out io.Writer, interactive bool) error {
	if !interactive {
		return errors.New("confirmation required; review the change and use --yes")
	}
	fmt.Fprint(out, "Approve this change? [y/N] ")
	read := make(chan string, 1)
	go func() {
		answer, _ := bufio.NewReader(io.LimitReader(in, 4096)).ReadString('\n')
		read <- strings.TrimSpace(strings.ToLower(answer))
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case answer := <-read:
		if answer != "y" && answer != "yes" {
			return errors.New("plugin change was not approved")
		}
	}
	return nil
}

func printRemotePluginState(out io.Writer, command pluginCommand, state *pb.PluginState) error {
	if state == nil {
		return errors.New("missing machine plugin catalog")
	}
	if command.sources {
		state = &pb.PluginState{MachineId: state.GetMachineId(), Revision: state.GetRevision(),
			Hub: state.GetHub(), Online: state.GetOnline(), Supported: state.GetSupported(),
			Sources: state.GetSources(), Problems: state.GetProblems()}
	}
	if command.showID != "" {
		for _, installed := range state.GetInstalled() {
			if installed.GetManifest().GetPluginId() == command.showID {
				return printPluginJSON(out, installed)
			}
		}
		return errors.New("plugin is missing from the machine catalog")
	}
	return printPluginJSON(out, state)
}

func pluginApprovalCmd(args []string) error {
	pos, opt, err := plugincli.Options(args[1:], "", "yes")
	list, approve := args[0] == "approvals", args[0] == "approve"
	yes := plugincli.One(opt, "yes") != ""
	if err != nil || list && len(pos) != 0 || !list && len(pos) != 1 || yes && !approve {
		return errors.New(pluginsUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if c.Welcome.GetRole() != pb.DeviceRole_DEVICE_ROLE_OWNER ||
		!protocol.HasCap(c.Welcome.GetCapabilities(), protocol.CapHubPlugins) {
		return errors.New("hub plugin approvals require a supported hub and an owner device")
	}
	if list || approve {
		reply, err := pluginCall(ctx, c, &pb.Envelope{Body: &pb.Envelope_HubPluginApprovals{
			HubPluginApprovals: &pb.HubPluginApprovals{},
		}})
		if err != nil {
			return err
		}
		page := reply.GetHubPluginApprovalPage()
		if list {
			return printPluginJSON(os.Stdout, page)
		}
		var pending *pb.HubPluginToolApproval
		for _, item := range page.GetApprovals() {
			if item.GetId() == pos[0] {
				pending = item
				break
			}
		}
		if pending == nil {
			return errors.New("tool approval expired")
		}
		if err := printPluginJSON(os.Stdout, pending); err != nil {
			return err
		}
		if !yes {
			if err := approveRemotePlugin(ctx, os.Stdin, os.Stderr, term.IsTerminal(int(os.Stdin.Fd()))); err != nil {
				return err
			}
		}
	}
	_, err = pluginCall(ctx, c, &pb.Envelope{Body: &pb.Envelope_HubPluginDecide{
		HubPluginDecide: &pb.HubPluginDecide{Id: pos[0], Approve: approve},
	}})
	return err
}

func printPluginJSON(out io.Writer, message proto.Message) error {
	if !message.ProtoReflect().IsValid() {
		return errors.New("missing plugin reply")
	}
	data, err := (protojson.MarshalOptions{Indent: "  ", UseProtoNames: true, EmitDefaultValues: true}).Marshal(message)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}
