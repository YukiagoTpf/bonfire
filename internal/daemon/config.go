package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/folders"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/secret"
)

// Config is ~/.bonfire/config.toml. Everything here is local policy: the hub
// cannot change it (docs/architecture.md §13.5).
type Config struct {
	// Launchers the hub may start. Clients pick one by name; they cannot
	// run arbitrary commands.
	Launchers []agent.Launcher `toml:"launchers"`
	Policy    Policy           `toml:"policy"`
	// herdr socket path; empty for herdr's default.
	HerdrSocket string `toml:"herdr_socket"`
	// Start herdr when the daemon starts or needs to open a pane. Default: on.
	HerdrAutostart *bool `toml:"herdr_autostart"`
	// herdr executable for startup and terminal streams; empty to look it up.
	HerdrPath string `toml:"herdr_path"`
	// Update to newer builds from the hub on its own; on unless set to
	// false (docs/architecture.md §14.2). `bonfire update` works either way.
	AutoUpdate *bool   `toml:"auto_update"`
	Avatars    Avatars `toml:"avatars"`
	Digest     Digest  `toml:"digest"`
	Stall      struct {
		// The first wait in minutes. Omitted uses 12; zero disables detection.
		Minutes *int `toml:"minutes"`
	} `toml:"stall"`
	// Programs that each serve one more environment of this machine
	// (docs/architecture.md §5.7). Only this file adds them; the hub
	// cannot.
	Plugins       []Plugin             `toml:"plugins"`
	PluginSources []pluginstore.Source `toml:"plugin_sources"`
	// Limits on agent teams started here (docs/architecture.md §5.8).
	Team TeamConfig `toml:"team"`
	// Headless runtime environment settings (docs/architecture.md §5.9).
	// On unless the configuration turns it off.
	Runtime RuntimeConfig `toml:"runtime"`
}

// RuntimeConfig is the [runtime] table of config.toml.
type RuntimeConfig struct {
	// Enabled registers the headless runtime environment alongside herdr.
	// Default: true. Set it to false to keep herdr only.
	Enabled *bool `toml:"enabled"`
	// EnvID names the runtime environment to the hub. Defaults to "runtime";
	// must not be "native".
	EnvID string `toml:"env_id"`
	// IdleTimeoutMinutes controls how long an idle runtime session stays live
	// before releasing its process while staying IDLE + sleeping. 0 uses 30m.
	IdleTimeoutMinutes int `toml:"idle_timeout_minutes"`
	// Launchers overrides the five default runtime launchers when non-empty.
	Launchers []RuntimeLauncher `toml:"launchers"`
}

// RuntimeLauncher configures one headless runtime launcher in config.toml.
type RuntimeLauncher struct {
	Name        string            `toml:"name"`
	Agent       string            `toml:"agent"`
	Command     []string          `toml:"command"`
	Env         map[string]string `toml:"env"`
	Description string            `toml:"description"`
}

// IsEnabled reports whether the headless runtime environment runs: on
// unless the configuration sets enabled = false.
func (r RuntimeConfig) IsEnabled() bool { return r.Enabled == nil || *r.Enabled }

// EffectiveEnvID returns the configured runtime env ID or runtimeenv.DefaultEnvID.
func (r RuntimeConfig) EffectiveEnvID() string {
	if r.EnvID != "" {
		return r.EnvID
	}
	return runtimeenv.DefaultEnvID
}

// EffectiveIdleTimeout returns the configured idle-release timeout (default 30m).
func (r RuntimeConfig) EffectiveIdleTimeout() time.Duration {
	if r.IdleTimeoutMinutes > 0 {
		return time.Duration(r.IdleTimeoutMinutes) * time.Minute
	}
	return 30 * time.Minute
}

// EffectiveLaunchers returns user-configured runtime launchers, or the five
// default runtime launchers from contract v2 §4.2 when none are configured.
func (r RuntimeConfig) EffectiveLaunchers() []runtime.LauncherConfig {
	if len(r.Launchers) == 0 {
		return runtimeenv.DefaultLaunchers()
	}
	out := make([]runtime.LauncherConfig, 0, len(r.Launchers))
	for _, l := range r.Launchers {
		out = append(out, runtime.LauncherConfig{
			Name:        l.Name,
			Agent:       runtime.Kind(l.Agent),
			Command:     append([]string(nil), l.Command...),
			Env:         l.Env,
			Description: l.Description,
		})
	}
	return out
}

// Avatars is how sessions get their pictures (docs/layout.md §5).
type Avatars struct {
	// Have this computer's Claude pick each session's task emoji; on
	// unless set to false. A small call per new title, on the account
	// Claude Code uses here.
	PickEmoji *bool `toml:"pick_emoji"`
	// Look for the picture of each session's repository: an icon in its
	// work tree, else its avatar or its owner's on GitHub, GitLab or
	// Gitea; on unless set to false.
	RepoAvatars *bool `toml:"repo_avatars"`
}

// PickingEmoji reports whether sessions get their task emoji here.
func (a Avatars) PickingEmoji() bool { return a.PickEmoji == nil || *a.PickEmoji }

// FindingRepoAvatars reports whether sessions' repositories get their
// pictures here.
func (a Avatars) FindingRepoAvatars() bool { return a.RepoAvatars == nil || *a.RepoAvatars }

// Digest is the sessions' briefs written at each turn's end
// (docs/protocol.md §5.7).
type Digest struct {
	// Have this computer's Claude write each session's brief and a line
	// per turn; on unless set to false. A small call per turn, on the
	// account Claude Code uses here.
	Enabled *bool `toml:"enabled"`
}

// Digesting reports whether turns get their digests here.
func (d Digest) Digesting() bool { return d.Enabled == nil || *d.Enabled }

// Policy limits what remote devices can do on this machine.
type Policy struct {
	DisableStartSession bool `toml:"disable_start_session"`
	DisableSend         bool `toml:"disable_send"`
	// New sessions only under these directories; empty allows any.
	AllowedDirs []string `toml:"allowed_dirs"`
	// No forwarding of local ports to phones (docs/protocol.md §9.6).
	DisablePortForward bool `toml:"disable_port_forward"`
}

// Credentials is ~/.bonfire/credentials.json, written by `bonfire kindle`.
type Credentials struct {
	HubURL    string `json:"hub_url"`
	HubID     string `json:"hub_id"`
	MachineID string `json:"machine_id"`
	Token     string `json:"token"`
	// The hub's certificate pin, for a self-signed hub.
	Pin string `json:"pin,omitempty"`
}

// Home is BONFIRE_HOME or ~/.bonfire.
func Home() (string, error) {
	if h := os.Getenv("BONFIRE_HOME"); h != "" {
		return h, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".bonfire"), nil
}

// DefaultLaunchers start each supported agent plainly.
func DefaultLaunchers() []agent.Launcher {
	return []agent.Launcher{
		{Name: "claude", Agent: "claude", Command: []string{"claude"}, Description: "Claude Code"},
		{Name: "codex", Agent: "codex", Command: []string{"codex"}, Description: "Codex"},
		{Name: "pi", Agent: "pi", Command: []string{"pi"}, Description: "Pi"},
		{Name: "agy", Agent: "agy", Command: []string{"agy"}, Description: "Antigravity CLI"},
	}
}

// LoadConfig reads the config; a missing file means defaults.
func LoadConfig(path string) (*Config, error) {
	cfg := &Config{}
	if _, err := toml.DecodeFile(path, cfg); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	if len(cfg.Launchers) == 0 {
		cfg.Launchers = DefaultLaunchers()
	}
	if cfg.Stall.Minutes != nil && *cfg.Stall.Minutes < 0 {
		return nil, fmt.Errorf("config %s: [stall] minutes must be nonnegative", path)
	}
	seen := map[string]bool{}
	for _, l := range cfg.Launchers {
		if l.Name == "" || l.Agent == "" || len(l.Command) == 0 {
			return nil, fmt.Errorf("config %s: launcher needs name, agent and command", path)
		}
		if seen[l.Name] {
			return nil, fmt.Errorf("config %s: duplicate launcher %q", path, l.Name)
		}
		seen[l.Name] = true
	}
	if cfg.Runtime.EnvID == "native" {
		return nil, fmt.Errorf("config %s: [runtime] env_id must not be %q", path, "native")
	}
	seenRT := map[string]bool{}
	for _, l := range cfg.Runtime.Launchers {
		if l.Name == "" || l.Agent == "" || len(l.Command) == 0 {
			return nil, fmt.Errorf("config %s: runtime launcher needs name, agent and command", path)
		}
		if seenRT[l.Name] {
			return nil, fmt.Errorf("config %s: duplicate runtime launcher %q", path, l.Name)
		}
		seenRT[l.Name] = true
	}
	return cfg, nil
}

// Launcher finds a launcher by name.
func (c *Config) Launcher(name string) (agent.Launcher, bool) {
	for _, l := range c.Launchers {
		if l.Name == name {
			return l, true
		}
	}
	return agent.Launcher{}, false
}

// LauncherOf finds the first launcher of an agent.
func (c *Config) LauncherOf(kind string) (agent.Launcher, bool) {
	for _, l := range c.Launchers {
		if l.Agent == kind {
			return l, true
		}
	}
	return agent.Launcher{}, false
}

// DirAllowed reports whether a new session may start in dir.
func (p Policy) DirAllowed(dir string) bool {
	return folders.PathAllowed(p.AllowedDirs, dir)
}

// LoadCredentials reads the credentials written by `bonfire kindle`.
func LoadCredentials(path string) (*Credentials, error) {
	b, err := secret.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Credentials
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("credentials %s: %w", path, err)
	}
	if c.HubURL == "" || c.Token == "" {
		return nil, fmt.Errorf("credentials %s: incomplete", path)
	}
	return &c, nil
}

// SaveCredentials writes credentials readable only by the user.
func SaveCredentials(path string, c *Credentials) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return secret.WriteFile(path, b)
}
