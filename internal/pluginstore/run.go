package pluginstore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

type Command struct {
	Path string
	Args []string
	Dir  string
	Env  map[string]string
}

func (p *Installed) Resolve(r Run, lookup bool) (Command, error) {
	return p.resolve(r, lookup, true)
}

func (p *Installed) resolve(r Run, lookup, loadSecrets bool) (Command, error) {
	settings, err := p.ConfigValues()
	if err != nil {
		return Command{}, err
	}
	value := func(kind, name string) (string, error) {
		switch kind {
		case "config":
			if v, ok := settings[name]; ok {
				return v, nil
			}
			return "", fmt.Errorf("missing config %s", name)
		case "secret":
			if !loadSecrets {
				if p.SecretSet(name) {
					return "", nil
				}
				return "", fmt.Errorf("missing secret %s", name)
			}
			return p.readSecret(name)
		}
		return "", errors.New("invalid template")
	}
	renderPath := func(template string) (string, error) {
		out, err := expand(template, value)
		if err == nil {
			err = validatePathArg(out, p.Manifest.externalPath(template))
		}
		return out, err
	}
	command := r.Command
	if override := r.Platform[runtime.GOOS+"-"+runtime.GOARCH]; override != "" {
		command = override
	}
	expanded, err := renderPath(command)
	if err != nil {
		return Command{}, err
	}
	if expanded == "" {
		return Command{}, errors.New("no command for this platform")
	}
	path, err := p.resolveExecutable(expanded, lookup)
	if err != nil {
		return Command{}, err
	}
	cwd, err := renderPath(r.Cwd)
	if err != nil {
		return Command{}, err
	}
	cwd, err = p.resolvePath(cwd)
	if err != nil {
		return Command{}, errors.New("working directory is unavailable")
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return Command{}, errors.New("working directory is unavailable")
	}
	out := Command{Path: path, Dir: cwd, Env: map[string]string{}}
	for _, arg := range r.Args {
		got, err := renderPath(arg)
		if err != nil {
			return Command{}, err
		}
		out.Args = append(out.Args, got)
	}
	for _, name := range slices.Sorted(maps.Keys(r.Env)) {
		val, err := expand(r.Env[name], value)
		if err != nil {
			return Command{}, err
		}
		out.Env[name] = val
	}
	return out, nil
}

func (m *Manifest) externalPath(s string) bool {
	if strings.HasPrefix(s, "-") {
		if _, val, ok := strings.Cut(s, "="); ok {
			s = val
		}
	}
	key, _, closed := strings.Cut(strings.TrimPrefix(s, "$"+"{config."), "}")
	return strings.HasPrefix(s, "$"+"{config.") && closed && m.Config[key].Type == "path"
}

func (p *Installed) resolveExecutable(command string, lookup bool) (string, error) {
	candidate, err := p.resolvePath(command)
	if err == nil {
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() &&
			(runtime.GOOS == "windows" || st.Mode().Perm()&0o100 != 0) {
			return candidate, nil
		}
	}
	if lookup && !strings.ContainsAny(command, "\\/:") && !strings.HasPrefix(command, "-") {
		if path, err := exec.LookPath(command); err == nil && filepath.IsAbs(path) {
			return path, nil
		}
	}
	return "", errors.New("executable is unavailable")
}

func (p *Installed) resolvePath(name string) (string, error) {
	if filepath.IsAbs(name) {
		return name, nil
	}
	if name == "" {
		return p.Dir, nil
	}
	clean := filepath.Clean(filepath.FromSlash(strings.ReplaceAll(name, "\\", "/")))
	if !filepath.IsLocal(clean) {
		return "", errors.New("path escapes the plugin directory")
	}
	root, err := os.OpenRoot(p.Dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if _, err := root.Stat(clean); err != nil {
		return "", err
	}
	return filepath.Join(p.Dir, clean), nil
}

type Status struct {
	ID     string
	Source string
	Commit string
	Issues []string
}

func (s *Store) Check(ctx context.Context) ([]Status, error) {
	installed, installErr := s.Installed()
	if len(installed) == 0 {
		return nil, installErr
	}
	sources, configErr := s.Sources()
	var result []Status
	sourceErrors := map[string]error{}
	for _, p := range installed {
		st := Status{ID: p.ID, Source: p.Source, Commit: p.Commit}
		sourceErr, checked := sourceErrors[p.Source]
		if !checked && configErr == nil {
			sourceErr = s.reachable(ctx, sources, p.Source)
			sourceErrors[p.Source] = sourceErr
		}
		if sourceErr != nil || configErr != nil {
			st.Issues = append(st.Issues, "source is unreachable or is not registered")
		}
		values, err := p.ConfigValues()
		if err != nil {
			st.Issues = append(st.Issues, "invalid configuration")
		}
		for _, name := range slices.Sorted(maps.Keys(p.Manifest.Config)) {
			if _, ok := values[name]; !ok {
				st.Issues = append(st.Issues, "missing config "+name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(p.Manifest.Secrets)) {
			if _, err := p.readSecret(name); err != nil {
				st.Issues = append(st.Issues, err.Error())
			}
		}
		if len(st.Issues) == 0 {
			if p.Manifest.Run != nil {
				if _, err := p.Resolve(*p.Manifest.Run, false); err != nil {
					st.Issues = append(st.Issues, "run: "+err.Error())
				}
			}
			for _, tool := range p.Manifest.AgentTools.MCP {
				if _, err := p.Resolve(tool.Run, true); err != nil {
					st.Issues = append(st.Issues, tool.Name+": "+err.Error())
				}
			}
		}
		result = append(result, st)
	}
	return result, errors.Join(installErr, configErr)
}

func (s *Store) reachable(ctx context.Context, sources []Source, from string) error {
	selected, err := selectSources(sources, from)
	if err != nil {
		return err
	}
	src := selected[0]
	if src.Kind == "dir" {
		if st, err := os.Stat(src.Path); err == nil && st.IsDir() {
			return nil
		}
		return errors.New("directory source is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return gitCommand(ctx, "", "ls-remote", "--exit-code", "--", src.URL, src.Ref).Run()
}
