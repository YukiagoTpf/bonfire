// Command bonfire is the per-machine daemon, its CLI, and the agent hook
// helper (docs/architecture.md §3).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

const usage = `usage:
  bonfire kindle <hub url> <code>                 pair this machine with a hub
  bonfire kindle -device <hub url> <code>         pair the command-line client
  bonfire daemon [-log <file>]                    run the daemon (foreground)
  bonfire install [--fresh]                       run the daemon at login
  bonfire status [--json]                         check the local daemon
  bonfire start-daemon                            start the installed local service
  bonfire uninstall
  bonfire doctor                                  check herdr, the agents and their hooks, the hub
  bonfire plugin <command> ...                    manage machine-local plugins
  bonfire tool <plugin> <command> [args...]       call a hub plugin from an agent session
  bonfire wsl install|remove|list ...             follow WSL distributions (Windows)
  bonfire release [-version v] android|ios <file> publish an app build to the hub (owner)
  bonfire release dist <dir>                      publish bonfire for machines to update to (owner)
  bonfire update                                  update this machine's bonfire from its hub now
  bonfire version
  bonfire share <file>...                         attach files to the current Bonfire session
  bonfire warp [session]                          show a session used on the phone in herdr here
  bonfire team <command> ...                      manage an agent team (see below)
  bonfire project|task|handoff ...               use the project ledger as an agent
  bonfire hook --agent <agent> --event <event>   (called by agent hooks)

` + clientUsage + `
` + teamUsage + `
` + ledgerUsage + `
Environment: BONFIRE_HOME (default ~/.bonfire), BONFIRE_LOG=debug.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		if version.Build != "" {
			fmt.Printf("bonfire %s (build %s)\n", version.Version, version.Build)
		} else {
			fmt.Println("bonfire", version.Version)
		}
	case "hook":
		os.Exit(hookCmd(os.Args[2:]))
	case "daemon":
		exit(daemonCmd(os.Args[2:]))
	case "kindle":
		exit(kindleCmd(os.Args[2:]))
	case "install":
		exit(installCmd(os.Args[2:]))
	case "status":
		exit(statusCmd(os.Args[2:], os.Stdout))
	case "desktop-pairing":
		exit(desktopPairingCmd(os.Args[2:], os.Stdout))
	case "start-daemon":
		exit(startDaemonCmd(os.Args[2:]))
	case "uninstall":
		exit(uninstallCmd(os.Args[2:]))
	case "doctor":
		exit(doctorCmd(os.Args[2:]))
	case "plugin":
		exit(pluginCmd(os.Args[2:]))
	case "plugins":
		exit(pluginsCmd(os.Args[2:]))
	case "tool":
		exit(hubPluginToolCmd(os.Args[2:]))
	case "env":
		exit(envCmd(os.Args[2:]))
	case "wsl":
		exit(wslCmd(os.Args[2:]))
	case "release":
		exit(releaseCmd(os.Args[2:]))
	case "share":
		exit(shareCmd(os.Args[2:]))
	case "update":
		exit(updateCmd(os.Args[2:]))
	case "warp":
		exit(warpCmd(os.Args[2:]))
	case "team":
		exit(teamCmd(os.Args[2:]))
	case "project", "task", "handoff":
		exit(ledgerCmd(os.Args[1], os.Args[2:]))
	case "fleet":
		exit(fleetCommand(os.Args[2:]))
	case "help", "-h", "--help":
		fmt.Print(usage)
	case "watch", "send", "answer", "keys", "interrupt", "end", "screen", "term", "launchers", "models", "start", "keeper":
		exit(clientCmd(os.Args[1], os.Args[2:]))
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "bonfire:", err)
		os.Exit(1)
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

func daemonCmd(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	logFile := fs.String("log", "", "log to this file (the Windows task has no console)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	level := slog.LevelInfo
	if os.Getenv("BONFIRE_LOG") == "debug" {
		level = slog.LevelDebug
	}
	var out io.Writer = os.Stderr
	if *logFile != "" {
		f, err := openLog(*logFile)
		if err != nil {
			return err
		}
		defer f.Close()
		// Crashes too, not only slog.
		debug.SetCrashOutput(f, debug.CrashOptions{})
		out = f
	}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := daemon.Run(ctx, log)
	if daemon.Updated() {
		// The service manager starts the new build (docs/architecture.md §14.2).
		log.Info("exiting for the new build")
		os.Exit(daemon.ExitUpdated)
	}
	if err != nil {
		// Under the Windows task there is no stderr: say it in the log.
		log.Error("daemon stopped", "err", err)
	}
	return err
}

// openLog appends to a log file, starting it afresh (the old one kept as
// .old) once it grows past logMax.
func openLog(path string) (*os.File, error) {
	const logMax = 10 << 20
	if st, err := os.Stat(path); err == nil && st.Size() > logMax {
		os.Rename(path, path+".old")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
