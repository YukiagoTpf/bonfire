package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// Plugin is a program that serves one more environment of this machine
// over its stdin and stdout (docs/architecture.md §5.7, docs/protocol.md
// §11.11): sessions that live somewhere other than herdr. It runs while
// the hub is connected, as the user, in its own directory. In config.toml:
//
//	[[plugins]]
//	name = "echo"
//	command = ["/home/me/.bonfire/plugins/echo/echo-plugin"]
type Plugin struct {
	// Lower-case letters, digits and dashes; its environment is
	// "plugin:<name>".
	Name string `toml:"name"`
	// Shown until it runs and names its environment itself; the name if
	// empty.
	Title string `toml:"title"`
	// The program and its arguments, run without a shell.
	Command []string `toml:"command"`
	// Added to its environment variables.
	Env       map[string]string `toml:"env"`
	installed bool
}

func pluginRole(role pb.SessionRole) string {
	switch role {
	case pb.SessionRole_SESSION_ROLE_FIRE_KEEPER:
		return "fire_keeper"
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		return "keeper"
	case pb.SessionRole_SESSION_ROLE_LEADER:
		return "leader"
	case pb.SessionRole_SESSION_ROLE_WORKER:
		return "worker"
	case pb.SessionRole_SESSION_ROLE_UNSPECIFIED:
		return "solo"
	default:
		return ""
	}
}

var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// PluginEnvID is the environment id of a plugin.
func PluginEnvID(name string) string { return "plugin:" + name }

// PluginDir is where a plugin runs and keeps its own files.
func PluginDir(home, name string) string { return filepath.Join(home, "plugins", name) }

func (p Plugin) check() error {
	if !pluginName.MatchString(p.Name) {
		return fmt.Errorf("name %q: use lower-case letters, digits and dashes", p.Name)
	}
	if len(p.Command) == 0 || p.Command[0] == "" {
		return errors.New("no command")
	}
	return nil
}

func (p Plugin) title() string {
	if p.Title != "" {
		return p.Title
	}
	return p.Name
}

// spawnPlugin starts a plugin in its directory. It learns its environment
// id and directory from BONFIRE_ENV_ID and BONFIRE_PLUGIN_DIR.
func (w *Remotes) spawnPlugin(ctx context.Context, p *Plugin, envID string) (*envProcess, error) {
	if p.installed {
		return w.spawnInstalledPlugin(ctx, p.Name, envID)
	}
	dir := PluginDir(w.home, p.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, p.Command[0], p.Command[1:]...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for _, k := range slices.Sorted(maps.Keys(p.Env)) {
		cmd.Env = append(cmd.Env, k+"="+p.Env[k])
	}
	// Last, so the configuration cannot change them.
	cmd.Env = append(cmd.Env, "BONFIRE_ENV_ID="+envID, "BONFIRE_PLUGIN_DIR="+dir)
	sysproc.HideWindow(cmd)
	return w.start(cmd, "plugin "+p.Name)
}

func (w *Remotes) spawnInstalledPlugin(ctx context.Context, id, envID string) (*envProcess, error) {
	store, err := pluginstore.New(w.home)
	if err != nil {
		return nil, err
	}
	p, err := store.Get(id)
	if err != nil || p.Manifest.Run == nil || !p.Manifest.ProvidesPoint("environment") {
		return nil, errors.New("installed environment plugin is unavailable")
	}
	launch, err := p.Resolve(*p.Manifest.Run, false)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, launch.Path, launch.Args...)
	cmd.Dir, cmd.Env = launch.Dir, os.Environ()
	for _, key := range slices.Sorted(maps.Keys(launch.Env)) {
		cmd.Env = append(cmd.Env, key+"="+launch.Env[key])
	}
	cmd.Env = append(cmd.Env, "BONFIRE_ENV_ID="+envID, "BONFIRE_PLUGIN_DIR="+p.Data)
	sysproc.HideWindow(cmd)
	proc, err := w.start(cmd, "")
	if err != nil {
		return nil, errors.New("could not start installed environment plugin")
	}
	return proc, nil
}

// allows applies this machine's policy to a request for a plugin's
// environment, as the native environment applies it to its own: the plugin
// is not trusted to (docs/architecture.md §5.7).
func (p Policy) allows(req *pb.Envelope) error {
	switch b := req.Body.(type) {
	case *pb.Envelope_StartSession:
		if p.DisableStartSession {
			return protocol.Errorf(protocol.CodeForbidden, "starting sessions is disabled on this machine")
		}
		if cwd := b.StartSession.GetCwd(); cwd != "" && !p.DirAllowed(cwd) {
			return protocol.Errorf(protocol.CodeForbidden, "directory %s is not allowed", cwd)
		}
	case *pb.Envelope_SendMessage, *pb.Envelope_SendKeys, *pb.Envelope_QueueAction, *pb.Envelope_Rewind,
		*pb.Envelope_StopBackgroundTask, *pb.Envelope_SetSessionOptions, *pb.Envelope_Compact, *pb.Envelope_EndSession,
		*pb.Envelope_MoveCard:
		if p.DisableSend {
			return protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
		}
	case *pb.Envelope_TunnelOpen:
		if p.DisablePortForward {
			return protocol.Errorf(protocol.CodeForbidden, "port forwarding is disabled on this machine")
		}
	}
	return nil
}

// withoutBoard takes the board out of a report from a plugin that did not
// announce one (protocol.CapBoard): its columns, its "board" cap, its
// sessions' columns.
func withoutBoard(ev *pb.Envelope) {
	if env := ev.GetEnvUpdate().GetEnv(); env != nil {
		env.Board = nil
		env.Caps = slices.DeleteFunc(env.Caps, func(c string) bool { return c == protocol.EnvCapBoard })
	}
	for _, s := range ev.GetSessionsReport().GetSessions() {
		s.BoardColumn = ""
	}
}
