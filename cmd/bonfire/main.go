// Command bonfire is the per-machine daemon, its CLI, and the agent hook
// helper (docs/architecture.md §3).
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

const usage = `usage:
  bonfire daemon                                  run the daemon (foreground)
  bonfire version
  bonfire hook --agent <agent> --event <event>   (called by agent hooks)

Environment: BONFIRE_HOME (default ~/.bonfire), BONFIRE_LOG=debug.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Println("bonfire", version.Version)
	case "hook":
		os.Exit(hookCmd(os.Args[2:]))
	case "daemon":
		if err := daemonCmd(); err != nil {
			fmt.Fprintln(os.Stderr, "bonfire:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

// hookCmd never fails loudly: any problem means "no answer", and the agent
// asks in its own terminal.
func hookCmd(args []string) int {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	agentKind := fs.String("agent", "", "agent kind")
	event := fs.String("event", "", "hook event name")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil || *agentKind == "" {
		return 0
	}
	home, err := daemon.Home()
	if err != nil {
		return 0
	}
	return daemon.RunHook(daemon.SocketPath(home), *agentKind, *event, os.Stdin, os.Stdout)
}

func daemonCmd() error {
	level := slog.LevelInfo
	if os.Getenv("BONFIRE_LOG") == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return daemon.Run(ctx, log)
}
