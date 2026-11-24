// Command bonfire-holder owns one agent process across bonfire daemon restarts.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	holderprocess "github.com/YukiagoTpf/bonfire/internal/holder/process"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

type options struct {
	holderID       string
	sessionKey     string
	sessionsDir    string
	runDir         string
	workingDir     string
	orphanTimeout  time.Duration
	terminateGrace time.Duration
	worker         bool
	scopeLauncher  bool
	showVersion    bool
	command        []string
}

func main() {
	options, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "bonfire-holder:", err)
		os.Exit(2)
	}
	if options.showVersion {
		fmt.Printf("bonfire-holder %s (holder %s, protocol %d)\n", version.Version, protocol.HolderVersion, protocol.Version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, options); err != nil {
		fmt.Fprintln(os.Stderr, "bonfire-holder:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, options options) error {
	sessionDir := filepath.Join(options.sessionsDir, options.sessionKey)
	logPath := holderLogPath(sessionDir, options.holderID)
	config := holder.Config{
		HolderID:       options.holderID,
		SessionDir:     sessionDir,
		RunDir:         options.runDir,
		WorkingDir:     options.workingDir,
		Command:        options.command,
		OrphanTimeout:  options.orphanTimeout,
		TerminateGrace: options.terminateGrace,
		LogPath:        logPath,
		Logger:         slog.Default(),
	}
	if options.worker {
		return holder.Run(ctx, config)
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	processConfig := holderprocess.Config{
		Executable:     executable,
		WorkerArgs:     childArgs(options, "worker"),
		ScopeArgs:      childArgs(options, "scope-launcher"),
		HolderID:       options.holderID,
		MetadataPath:   discovery.Path(sessionDir),
		LogPath:        logPath,
		StartupTimeout: 10 * time.Second,
		Logger:         slog.Default(),
	}
	if options.scopeLauncher {
		return holderprocess.LaunchDetached(ctx, processConfig)
	}
	return holderprocess.Launch(ctx, processConfig)
}

func holderLogPath(sessionDir, holderID string) string {
	return filepath.Join(sessionDir, "holder-"+holderID+".log")
}

func parseOptions(args []string) (options, error) {
	stateDir, err := defaultStateDir()
	if err != nil {
		return options{}, err
	}
	workingDir, err := os.Getwd()
	if err != nil {
		return options{}, err
	}
	var opts options
	flags := flag.NewFlagSet("bonfire-holder", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&opts.holderID, "id", "", "holder identity")
	flags.StringVar(&opts.sessionKey, "session", "", "session directory key")
	flags.StringVar(&opts.sessionsDir, "sessions-dir", filepath.Join(stateDir, "sessions"), "holder metadata directory")
	flags.StringVar(&opts.runDir, "run-dir", filepath.Join(stateDir, "run"), "holder socket directory")
	flags.StringVar(&opts.workingDir, "cwd", workingDir, "agent working directory")
	flags.DurationVar(&opts.orphanTimeout, "orphan-timeout", 24*time.Hour, "retention after an unacknowledged agent exit")
	flags.DurationVar(&opts.terminateGrace, "terminate-grace", 5*time.Second, "graceful termination timeout")
	flags.BoolVar(&opts.worker, "worker", false, "internal worker mode")
	flags.BoolVar(&opts.scopeLauncher, "scope-launcher", false, "internal systemd scope launcher mode")
	flags.BoolVar(&opts.showVersion, "version", false, "print version")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if opts.showVersion {
		return opts, nil
	}
	opts.command = flags.Args()
	if opts.worker && opts.scopeLauncher {
		return options{}, errors.New("worker and scope-launcher are mutually exclusive")
	}
	if !validSessionKey(opts.sessionKey) {
		return options{}, errors.New("session must be one non-empty path component")
	}
	if opts.holderID == "" {
		opts.holderID, err = holder.NewID()
		if err != nil {
			return options{}, err
		}
	}
	if !validHolderID(opts.holderID) {
		return options{}, errors.New("id must be 32 lowercase hexadecimal characters")
	}
	if len(opts.command) == 0 {
		return options{}, errors.New("agent command is required after --")
	}
	if opts.orphanTimeout <= 0 || opts.terminateGrace <= 0 {
		return options{}, errors.New("timeouts must be positive")
	}
	if opts.sessionsDir, err = filepath.Abs(opts.sessionsDir); err != nil {
		return options{}, err
	}
	if opts.runDir, err = filepath.Abs(opts.runDir); err != nil {
		return options{}, err
	}
	if opts.workingDir, err = filepath.Abs(opts.workingDir); err != nil {
		return options{}, err
	}
	return opts, nil
}

func childArgs(options options, mode string) []string {
	args := []string{
		"-id", options.holderID,
		"-session", options.sessionKey,
		"-sessions-dir", options.sessionsDir,
		"-run-dir", options.runDir,
		"-cwd", options.workingDir,
		"-orphan-timeout", options.orphanTimeout.String(),
		"-terminate-grace", options.terminateGrace.String(),
	}
	switch mode {
	case "worker":
		args = append(args, "-worker")
	case "scope-launcher":
		args = append(args, "-scope-launcher")
	}
	args = append(args, "--")
	return append(args, options.command...)
}

func defaultStateDir() (string, error) {
	if home := os.Getenv("BONFIRE_HOME"); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".bonfire"), nil
}

func validSessionKey(key string) bool {
	return key != "" && key != "." && key != ".." && !strings.ContainsAny(key, `/\\`)
}

func validHolderID(id string) bool {
	if len(id) != 32 || strings.ToLower(id) != id {
		return false
	}
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == 16
}
