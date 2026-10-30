// Package daemon is bonfire, the per-machine daemon: it follows the local
// herdr, reports sessions to the hub, runs agent hooks and carries out
// what clients ask for (docs/architecture.md §4, §5).
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/agent/pi"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

// Paths under the Bonfire home directory.
func ConfigPath(home string) string      { return filepath.Join(home, "config.toml") }
func CredentialsPath(home string) string { return filepath.Join(home, "credentials.json") }
func SocketPath(home string) string      { return filepath.Join(home, "run", "daemon.sock") }

// Run starts the daemon and blocks until ctx ends. Without credentials it
// runs locally only: hooks pass straight through to the terminal.
func Run(ctx context.Context, log *slog.Logger) error {
	home, err := Home()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(ConfigPath(home))
	if err != nil {
		return err
	}
	creds, err := LoadCredentials(CredentialsPath(home))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	sock := cfg.HerdrSocket
	if sock == "" {
		if sock, err = herdr.DefaultSocketPath(); err != nil {
			return err
		}
	}
	claudeDir, err := claude.ConfigDir()
	if err != nil {
		return err
	}
	codexHome, err := codex.Home()
	if err != nil {
		return err
	}
	piSessions, err := pi.SessionsDir()
	if err != nil {
		return err
	}
	adapters := []agent.Adapter{&claude.Adapter{ConfigDir: claudeDir}, &codex.Adapter{Home: codexHome}, &pi.Adapter{SessionsDir: piSessions}}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate bonfire binary: %w", err)
	}
	hookCmd := hookCommand(runtime.GOOS, exe) + " hook"

	hc := herdr.New(sock)
	env := NewEnv("native", NewHerdrHost(hc), adapters, log)
	ix := NewInteractions(env, adapters, log)
	actions := NewActions(env, cfg, adapters, home, hookCmd, log)
	dialogs := NewScreenDialogs(env, ix, actions, log)
	herdrBin := cfg.HerdrPath
	if herdrBin == "" {
		if herdrBin, err = herdr.FindBinary(); err != nil {
			log.Warn("terminal streams are off", "err", err)
		}
	}
	terms := NewTerminals(env, hc, herdrBin, cfg.HerdrSocket, func(ctx context.Context, sid string) (string, error) {
		paneID, _, err := actions.pane(ctx, sid)
		return paneID, err
	}, log)
	local, err := ListenLocal(SocketPath(home), ix, log)
	if err != nil {
		return fmt.Errorf("daemon socket: %w", err)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go env.Run(ctx)
	go dialogs.Run(ctx)
	go terms.Run(ctx)
	go local.Serve(ctx)

	if creds == nil {
		log.Warn("not paired with a hub (run `bonfire kindle`); hooks pass through to the terminal")
		<-ctx.Done()
		return nil
	}
	log.Info("bonfire daemon started", "hub", creds.HubURL, "herdr", sock)
	err = NewHubLink(creds, env, ix, dialogs, actions, terms, log).Run(ctx)
	if errors.Is(err, errFatal) {
		// Keep serving hooks (they pass through) rather than exit and get
		// restarted by the service manager in a loop.
		log.Error("running without a hub until restarted; pair again with `bonfire kindle` if this machine was revoked", "err", err)
		<-ctx.Done()
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
