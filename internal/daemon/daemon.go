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
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/pluginmanage"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	agentrt "github.com/YukiagoTpf/bonfire/internal/runtime"
	rtacp "github.com/YukiagoTpf/bonfire/internal/runtime/acp"
	rtclaude "github.com/YukiagoTpf/bonfire/internal/runtime/claude"
	rtcodex "github.com/YukiagoTpf/bonfire/internal/runtime/codex"
	rtpi "github.com/YukiagoTpf/bonfire/internal/runtime/pi"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// DefaultRuntimeAdapters returns the built-in headless runtime adapters, one
// per agent kind of the default launchers (docs/redesign.md §4.2). A var so
// tests can swap in fakes.
var DefaultRuntimeAdapters = func() []agentrt.Adapter {
	return []agentrt.Adapter{
		rtclaude.New(),
		rtcodex.New(),
		rtpi.New(),
		rtacp.NewAgyAdapter(),
		rtacp.NewGrokAdapter(),
	}
}

// DefaultHolderManager constructs the production HolderManager rooted at homeDir,
// backed by internal/holder/client and the bonfire-holder helper binary.
var DefaultHolderManager = func(homeDir string) runtimeenv.HolderManager {
	return runtimeenv.NewProcessHolderManager(homeDir, "")
}

// BuildRuntimeEnv constructs the headless runtime environment from daemon
// config, reusing the daemon.s file store, git diff/file listing, and team
// guides. envID names it to the hub; filesEnvID is the herdr environment
// it runs beside, whose folders it sees (docs/ledger.md §2.1.1).
func BuildRuntimeEnv(home string, cfg *Config, envID, filesEnvID string, files *Files, adapters []agentrt.Adapter, holders runtimeenv.HolderManager, log *slog.Logger) (*runtimeenv.Env, error) {
	return buildRuntimeEnv(home, cfg, envID, filesEnvID, files, adapters, holders, loadTeamState(filepath.Join(home, teamFile)), log)
}

func buildRuntimeEnv(home string, cfg *Config, envID, filesEnvID string, files *Files, adapters []agentrt.Adapter, holders runtimeenv.HolderManager, team *teamState, log *slog.Logger) (*runtimeenv.Env, error) {
	if holders == nil {
		holders = DefaultHolderManager(home)
	}
	plugins, err := pluginstore.New(home)
	if err != nil {
		return nil, err
	}
	return runtimeenv.New(runtimeenv.Config{
		EnvID:      envID,
		FilesEnvID: filesEnvID,
		HomeDir:    home,
		SocketPath: SocketPath(home),
		StateDir:   filepath.Join(home, "runtime"),
		Holders:    holders,
		Adapters:   adapters,
		Launchers:  cfg.Runtime.EffectiveLaunchers(),
		Files:      files,
		Policy: runtimeenv.Policy{
			DisableStartSession: cfg.Policy.DisableStartSession,
			DisableSend:         cfg.Policy.DisableSend,
			AllowedDirs:         cfg.Policy.AllowedDirs,
		},
		Team: runtimeenv.TeamLimits{
			Disabled:            cfg.Team.Disable,
			AllowWorkerSpawn:    cfg.Team.AllowWorkerSpawn,
			MaxWorkers:          cfg.Team.maxWorkers(),
			MaxWorkersPerLeader: cfg.Team.maxWorkersPerLeader(),
			CountSpawn: func(now time.Time) error {
				return team.spawn(now, cfg.Team.maxSpawnsPerDay())
			},
		},
		IdleTimeout:  cfg.Runtime.EffectiveIdleTimeout(),
		StallMinutes: cfg.Stall.Minutes,
		ListChanges:  gitChanges,
		ListFiles: func(ctx context.Context, cwd, query string) (*pb.FileList, error) {
			return &pb.FileList{Paths: matchFiles(dirFiles.get(ctx, cwd, time.Now()), query)}, nil
		},
		TeamGuide: teamGuide,
		PrepareMCP: func(ctx context.Context, role pb.SessionRole, dir string) *agentrt.MCPConfig {
			return plugins.PrepareMCP(ctx, protocol.PluginRole(role), dir, log)
		},
		Log: log,
	})
}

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

	// Build headless runtime before st.run so st.actions.SetRuntimeCaller is
	// registered before the local socket accepts team requests (B14).
	// Do NOT run rtEnv.Start synchronously before st.run: a wedged holder in
	// runtimeenv must never block herdr startup or hub connection (R4 #4).
	var rtEnv *runtimeenv.Env
	if cfg.Runtime.IsEnabled() {
		candidate, rerr := buildRuntimeEnv(home, cfg, cfg.Runtime.EffectiveEnvID(), "native", st.files, DefaultRuntimeAdapters(), DefaultHolderManager(home), st.actions.team, log)
		if rerr != nil {
			log.Error("headless runtime env init failed; continuing with herdr only", "err", rerr)
		} else {
			rtEnv = candidate
			st.actions.SetRuntimeCaller(rtEnv.ResolveCaller)
			defer func() {
				sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer scancel()
				rtEnv.Shutdown(sctx)
			}()
		}
	}

	identity, localRuntime := localIdentity(creds), rtEnv
	st.local.status = func() LocalStatus {
		status := identity
		counts := st.env.localAgentCounts()
		if localRuntime != nil {
			working, waiting := localRuntime.LocalAttention()
			counts.Working += working
			counts.Waiting += waiting
		}
		status.Agents = &counts
		return status
	}
	if creds == nil {
		st.runNative(ctx)
		if rtEnv != nil {
			go func(env *runtimeenv.Env) {
				if serr := env.Start(ctx); serr != nil {
					log.Error("headless runtime env start failed; continuing with herdr only", "err", serr)
				}
			}(rtEnv)
		}
		log.Warn("not paired with a hub (run `bonfire kindle`); hooks pass through to the terminal")
		<-ctx.Done()
		return nil
	}
	log.Info("bonfire daemon started", "hub", creds.HubURL, "version", version.Version, "build", version.Build)
	upd := NewUpdater(creds, home, cancel, log)
	upd.life = ctx
	st.local.update = upd.CheckNow
	link := newHubLink(creds, st, log)
	st.local.pairing = link.requestLocalPairing
	st.runNative(ctx)
	link.ledger = st.ledger
	if store, err := pluginstore.New(home); err == nil {
		link.plugins = pluginmanage.New(store, nil)
	} else {
		log.Warn("machine plugin management is unavailable")
	}
	if rtEnv != nil {
		if err := link.AddEnv(rtEnv); err != nil {
			log.Error("failed to register headless runtime env on hub link; continuing with herdr only", "err", err)
			st.actions.SetRuntimeCaller(nil)
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			rtEnv.Shutdown(sctx)
			scancel()
			rtEnv = nil
		} else {
			go func(env *runtimeenv.Env) {
				if serr := env.Start(ctx); serr != nil {
					log.Error("headless runtime env start failed; continuing with herdr only", "err", serr)
				}
			}(rtEnv)
			// Updates restart the daemon only once the sessions are idle
			// (contract v4), up to the longest wait.
			env := rtEnv
			upd.SetRestartGate(func(ctx context.Context) {
				env.WaitIdleForRestart(ctx, agentrt.DefaultUpdateIdleWaitMax)
			})
			upd.gateClosed = env.ShuttingDown
		}
	}
	// The setup check for the app's checklist (docs/protocol.md §5.8).
	// Keep herdr's Doctor free of runtime adapters; rtEnv refreshes its own SetupCheck & AgentInfo versions (B10).
	// Start after AddEnv so a failed/shut-down rtEnv is never passed to runDoctor.
	doc := NewDoctor(cfg, nil)
	go runDoctor(ctx, doc, st.env, rtEnv, log)
	// With auto_update off, only `bonfire update` on the machine updates it.
	if cfg.AutoUpdate == nil || *cfg.AutoUpdate {
		go upd.Run(ctx)
		if upd.CanUpdate() {
			link.update = upd.Start
		}
	}
	// WSL distributions this machine follows (docs/architecture.md §12.2)
	// and plugins (§5.7).
	wsl := runtime.GOOS == "windows"
	if remotes := NewRemotes(home, wsl, cfg, log); wsl || len(remotes.plugins) > 0 {
		link.remotes = remotes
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
