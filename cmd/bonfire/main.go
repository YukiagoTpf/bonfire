// Command bonfire is the per-machine daemon, its CLI, and the agent hook
// helper (docs/architecture.md §3).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

const usage = `usage:
  bonfire version
  bonfire hook --agent <agent> --event <event>   (called by agent hooks)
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
	return daemon.RunHook(filepath.Join(home, "run", "daemon.sock"), *agentKind, *event, os.Stdin, os.Stdout)
}
