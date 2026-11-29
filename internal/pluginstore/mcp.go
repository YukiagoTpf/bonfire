package pluginstore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	agentrt "github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

type mcpLaunch struct {
	Plugin, Revision, SourceHash, ManifestHash, Server, Role string
}

// PrepareMCP gives agents only the Bonfire launcher and private file paths.
// Secret values reach a server through its child environment.
func (s *Store) PrepareMCP(ctx context.Context, role, dir string, log *slog.Logger) *agentrt.MCPConfig {
	if log == nil {
		log = slog.Default()
	}
	installed, err := s.Installed()
	if err != nil {
		log.Warn("some plugin manifests could not be loaded")
	}
	var cfg *agentrt.MCPConfig
	var launcher string
	seen := make(map[string]bool)
	for _, p := range installed {
		for _, server := range p.Manifest.AgentTools.MCP {
			if !slices.Contains(server.Roles, role) || ctx.Err() != nil {
				continue
			}
			if seen[server.Name] {
				log.Warn("skipping a duplicate MCP server", "plugin", p.ID, "server", server.Name)
				continue
			}
			_, err := p.resolve(server.Run, true, false)
			if err != nil {
				log.Warn("plugin MCP server unavailable", "plugin", p.ID, "server", server.Name, "reason", err.Error())
				continue
			}
			if cfg == nil {
				launcher, err = os.Executable()
				if err != nil || !filepath.IsAbs(launcher) {
					log.Warn("could not locate the Bonfire MCP launcher")
					return nil
				}
				cfg, err = newMCPConfig(dir)
				if err != nil {
					log.Warn("could not prepare plugin MCP files")
					return nil
				}
			}
			file := filepath.Join(cfg.Dir, server.Name+".json")
			ref := mcpLaunch{p.ID, p.Revision, p.SourceHash, p.ManifestHash, server.Name, role}
			if err := writeJSON(file, ref); err != nil {
				log.Warn("could not prepare plugin MCP server", "plugin", p.ID, "server", server.Name)
				continue
			}
			cfg.Servers = append(cfg.Servers, agentrt.MCPServer{Name: server.Name,
				Command: launcher, Args: []string{"plugin", "mcp-stdio", s.Home, file}})
			seen[server.Name] = true
		}
	}
	if cfg != nil && len(cfg.Servers) == 0 {
		_ = os.RemoveAll(cfg.Dir)
		return nil
	}
	return cfg
}

func newMCPConfig(dir string) (*agentrt.MCPConfig, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	out, err := os.MkdirTemp(dir, "open-")
	if err != nil {
		return nil, err
	}
	return &agentrt.MCPConfig{Dir: out}, nil
}

func (s *Store) RunMCP(ctx context.Context, file string, in io.Reader, out io.Writer) error {
	base := filepath.Join(s.Home, "runtime", "sessions")
	rel, err := filepath.Rel(base, file)
	if err != nil || !filepath.IsAbs(file) || !filepath.IsLocal(rel) {
		return errors.New("invalid MCP launch reference")
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 || !strings.HasSuffix(parts[0], ".tools") || !strings.HasPrefix(parts[1], "open-") ||
		!strings.HasSuffix(parts[2], ".json") || !ValidID(strings.TrimSuffix(parts[2], ".json")) {
		return errors.New("invalid MCP launch reference")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return errors.New("MCP launch is unavailable")
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return errors.New("MCP launch is unavailable")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return errors.New("MCP launch is unavailable")
	}
	b, err := readBounded(f, maxManifest)
	if err != nil {
		return errors.New("MCP launch is unavailable")
	}
	var ref mcpLaunch
	if json.Unmarshal(b, &ref) != nil || !ValidID(ref.Plugin) || !revisionName.MatchString(ref.Revision) {
		return errors.New("invalid MCP launch data")
	}
	launch, err := s.resolveMCP(ref)
	if err != nil {
		return errors.New("MCP server is unavailable")
	}
	cmd := exec.CommandContext(ctx, launch.Path, launch.Args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout = launch.Dir, in, out
	cmd.Env = os.Environ()
	for k, v := range launch.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	// The server's stderr may contain credentials.
	cmd.Stderr = io.Discard
	sysproc.HideWindow(cmd)
	if err := cmd.Run(); err != nil {
		return errors.New("MCP server stopped with an error")
	}
	return nil
}

func (s *Store) resolveMCP(ref mcpLaunch) (Command, error) {
	active, err := s.Get(ref.Plugin)
	if err != nil || active.SourceHash != ref.SourceHash {
		return Command{}, errors.New("approved plugin is no longer installed")
	}
	base := s.plugin(ref.Plugin)
	dir := filepath.Join(base, "revisions", ref.Revision)
	m, raw, err := loadManifest(dir)
	if err != nil || hashManifest(raw) != ref.ManifestHash || m.ID != ref.Plugin || m.Host != "machine" {
		return Command{}, errors.New("approved plugin revision is unavailable")
	}
	for _, server := range m.AgentTools.MCP {
		if server.Name == ref.Server && slices.Contains(server.Roles, ref.Role) {
			p := Installed{Manifest: m, Dir: dir, Data: filepath.Join(base, "data")}
			return p.Resolve(server.Run, true)
		}
	}
	return Command{}, errors.New("MCP server is not approved for this role")
}
