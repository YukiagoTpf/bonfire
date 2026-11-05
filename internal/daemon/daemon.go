// Package daemon is bonfire, the per-machine daemon: it follows the local
// herdr, reports sessions to the hub, runs agent hooks and carries out
// what clients ask for (docs/architecture.md §4, §5).
package daemon

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"runtime"

	"github.com/YukiagoTpf/bonfire/internal/version"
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

	st, err := buildStack("native", home, cfg, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st.run(ctx)

	if creds == nil {
		log.Warn("not paired with a hub (run `bonfire kindle`); hooks pass through to the terminal")
		<-ctx.Done()
		return nil
	}
	log.Info("bonfire daemon started", "hub", creds.HubURL, "version", version.Version, "build", version.Build)
	// The setup check for the app's checklist (docs/protocol.md §5.8).
	go runDoctor(ctx, NewDoctor(cfg.HerdrSocket, nil), st.env, log)
	upd := NewUpdater(creds, home, cancel, log)
	st.local.update = upd.Check
	link := newHubLink(creds, st, log)
	// With auto_update off, only `bonfire update` on the machine updates it.
	if cfg.AutoUpdate == nil || *cfg.AutoUpdate {
		go upd.Run(ctx)
		if upd.CanUpdate() {
			link.update = upd.Start
		}
	}
	// WSL distributions this machine follows (docs/architecture.md §12.2)
	// and plugins (§5.7).
	if wsl := runtime.GOOS == "windows"; wsl || len(cfg.Plugins) > 0 {
		link.remotes = NewRemotes(home, wsl, cfg, log)
	}
	err = link.Run(ctx)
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
