// Package pluginstore installs and configures machine and hub plugins.
package pluginstore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

const ManifestFile = "bonfire-plugin.toml"
const IndexFile = "bonfire-plugins.toml"
const maxManifest = 1 << 20

var idPattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,31}$")
var keyPattern = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")
var versionPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$")
var networkPattern = regexp.MustCompile("^network:[A-Za-z0-9][A-Za-z0-9.-]{0,252}$")
var drivePattern = regexp.MustCompile("^[A-Za-z]:")

func ValidID(id string) bool { return idPattern.MatchString(id) }

type Manifest struct {
	ID          string
	Version     string
	Protocol    int
	Host        string
	Provides    []string
	Run         *Run
	Permissions []string
	Config      map[string]Setting
	Secrets     map[string]Secret
	AgentTools  struct{ MCP []MCP } `toml:"agent_tools"`
	Tools       []Tool
}

type Run struct {
	Command  string
	Args     []string
	Cwd      string
	Env      map[string]string
	Platform map[string]string
}

type MCP struct {
	Name  string
	Roles []string
	Run
}

type Setting struct {
	Type        string
	Description string
	Default     any
}

type Secret struct{ Description string }

type Tool struct {
	Name        string
	Description string
	Roles       []string
	Write       bool
}

var points = []string{"environment", "agent", "ledger_source", "tools", "agent_tools", "ui", "events", "notify"}
var roles = []string{"fire_keeper", "keeper", "leader", "worker", "solo"}
var permissions = []string{"fleet.read", "session.send", "ledger.write", "notify", "device.calendar.read", "device.health.read"}
var hubPermissions = []string{"fleet.read", "ledger.read", "ledger.write", "notify", "session.send"}

func ParseManifest(data []byte) (*Manifest, error) {
	if len(data) > maxManifest {
		return nil, errors.New("manifest exceeds the size limit")
	}
	m := new(Manifest)
	if err := decodeStrict(data, m); err != nil {
		return nil, err
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}

func decodeStrict(data []byte, out any) error {
	meta, err := toml.NewDecoder(bytes.NewReader(data)).Decode(out)
	if err != nil {
		return err
	}
	if unknown := meta.Undecoded(); len(unknown) != 0 {
		return fmt.Errorf("unknown field %s", unknown[0])
	}
	return nil
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("file exceeds the size limit")
	}
	return b, err
}

func (m *Manifest) ProvidesPoint(name string) bool { return slices.Contains(m.Provides, name) }

func (m *Manifest) validate() error {
	if !ValidID(m.ID) || !versionPattern.MatchString(m.Version) || m.Protocol != 1 {
		return errors.New("invalid plugin id, version or protocol (expected protocol 1)")
	}
	if m.Host != "machine" && m.Host != "hub" {
		return errors.New("host must be machine or hub")
	}
	if len(m.Provides) == 0 {
		return errors.New("at least one provides entry is required")
	}
	for _, p := range m.Provides {
		if !slices.Contains(points, p) {
			return fmt.Errorf("unknown extension point %q", p)
		}
	}
	for _, p := range m.Permissions {
		if m.Host == "machine" && !slices.Contains(permissions, p) && !networkPattern.MatchString(p) {
			return fmt.Errorf("unknown permission %q", p)
		}
	}
	if m.Host == "hub" {
		if err := m.validateHub(); err != nil {
			return err
		}
	} else if len(m.Tools) != 0 {
		return errors.New("plugin commands require the hub host")
	}
	for name, cfg := range m.Config {
		if !keyPattern.MatchString(name) || !slices.Contains([]string{"string", "path", "bool", "int"}, cfg.Type) {
			return fmt.Errorf("invalid config declaration %q", name)
		}
		if cfg.Default != nil {
			if _, err := cfg.defaultValue(); err != nil {
				return fmt.Errorf("invalid default for config %q", name)
			}
		}
	}
	for name := range m.Secrets {
		if !keyPattern.MatchString(name) {
			return fmt.Errorf("invalid secret name %q", name)
		}
	}
	if m.Run == nil {
		if len(m.Provides) != 1 || m.Provides[0] != "agent_tools" {
			return errors.New("run is required")
		}
	} else if err := m.validateRun(*m.Run); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	if len(m.AgentTools.MCP) != 0 && (m.Host != "machine" || !m.ProvidesPoint("agent_tools")) {
		return errors.New("MCP tools require machine host and agent_tools")
	}
	seen := make(map[string]bool)
	for _, server := range m.AgentTools.MCP {
		if !ValidID(server.Name) || seen[server.Name] || len(server.Roles) == 0 {
			return fmt.Errorf("invalid or duplicate MCP server %q", server.Name)
		}
		seen[server.Name] = true
		for _, role := range server.Roles {
			if !slices.Contains(roles, role) {
				return fmt.Errorf("invalid MCP role %q", role)
			}
		}
		if err := m.validateRun(server.Run); err != nil {
			return fmt.Errorf("MCP server %s: %w", server.Name, err)
		}
	}
	return nil
}

func (m *Manifest) validateHub() error {
	for _, point := range m.Provides {
		if !slices.Contains([]string{"events", "notify", "tools"}, point) {
			return fmt.Errorf("unsupported hub extension point %q", point)
		}
	}
	for _, permission := range m.Permissions {
		if !slices.Contains(hubPermissions, permission) {
			return fmt.Errorf("unknown hub permission %q", permission)
		}
	}
	if m.ProvidesPoint("events") && !slices.Contains(m.Permissions, "fleet.read") {
		return errors.New("events require fleet.read")
	}
	if m.ProvidesPoint("notify") && !slices.Contains(m.Permissions, "notify") {
		return errors.New("notify requires its permission")
	}
	if m.ProvidesPoint("tools") != (len(m.Tools) != 0) || len(m.Tools) > 64 {
		return errors.New("tools require between one and 64 commands")
	}
	seen := map[string]bool{}
	for _, tool := range m.Tools {
		if !ValidID(tool.Name) || seen[tool.Name] || len(tool.Description) > 2048 ||
			len(tool.Roles) == 0 || len(tool.Roles) > len(roles) {
			return errors.New("invalid or duplicate command")
		}
		seen[tool.Name] = true
		for _, role := range tool.Roles {
			if !slices.Contains(roles, role) {
				return fmt.Errorf("invalid tool role %q", role)
			}
		}
	}
	return nil
}

func (m *Manifest) validateRun(r Run) error {
	if r.Command == "" && len(r.Platform) == 0 {
		return errors.New("command is required")
	}
	for platform, command := range r.Platform {
		osName, arch, ok := strings.Cut(platform, "-")
		if !ok || osName == "" || arch == "" || command == "" || !idPattern.MatchString(platform) {
			return fmt.Errorf("invalid platform %q", platform)
		}
		if err := m.validateTemplate(command, true, false); err != nil {
			return err
		}
	}
	for _, part := range []string{r.Command, r.Cwd} {
		if err := m.validateTemplate(part, true, false); err != nil {
			return err
		}
	}
	for _, arg := range r.Args {
		if err := m.validateTemplate(arg, true, false); err != nil {
			return err
		}
	}
	for key, val := range r.Env {
		if !keyPattern.MatchString(key) {
			return fmt.Errorf("invalid environment variable name %q", key)
		}
		if err := m.validateTemplate(val, false, true); err != nil {
			return err
		}
	}
	return nil
}

// expand parses placeholders once. Substituted values are opaque.
func expand(s string, value func(string, string) (string, error)) (string, error) {
	if strings.IndexByte(s, 0) >= 0 {
		return "", errors.New("NUL in template")
	}
	var b strings.Builder
	for {
		head, rest, ok := strings.Cut(s, "$"+"{")
		b.WriteString(head)
		if !ok {
			return b.String(), nil
		}
		ref, tail, closed := strings.Cut(rest, "}")
		kind, name, dotted := strings.Cut(ref, ".")
		if !closed || !dotted || !keyPattern.MatchString(name) {
			return "", errors.New("invalid template reference")
		}
		repl, err := value(kind, name)
		if err != nil {
			return "", err
		}
		b.WriteString(repl)
		s = tail
	}
}

func (m *Manifest) validateTemplate(s string, checkPath, allowSecret bool) error {
	rendered, err := expand(s, func(kind, name string) (string, error) {
		switch kind {
		case "config":
			if _, ok := m.Config[name]; ok {
				return "setting", nil
			}
		case "secret":
			if !allowSecret {
				return "", errors.New("secrets are only allowed in environment values")
			}
			if _, ok := m.Secrets[name]; ok {
				return "secret", nil
			}
		}
		return "", fmt.Errorf("undeclared template reference %s.%s", kind, name)
	})
	if err == nil && checkPath {
		err = validatePathArg(rendered, false)
	}
	return err
}

func validatePathArg(s string, allowAbs bool) error {
	if strings.HasPrefix(s, "-") {
		if _, val, ok := strings.Cut(s, "="); ok {
			s = val
		}
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if (!allowAbs && (strings.HasPrefix(s, "/") || drivePattern.MatchString(s) || strings.HasPrefix(s, "~/"))) ||
		slices.Contains(strings.Split(s, "/"), "..") {
		return errors.New("path escapes the plugin directory")
	}
	return nil
}

func localPath(s string) bool {
	return s != "." && fs.ValidPath(s) && filepath.IsLocal(filepath.FromSlash(s)) && !strings.ContainsAny(s, "\\:") &&
		validatePathArg(s, false) == nil
}

func (s Setting) defaultValue() (string, error) {
	var value string
	switch v := s.Default.(type) {
	case string:
		if s.Type != "path" && s.Type != "string" {
			return "", errors.New("default has the wrong type")
		}
		value = v
	case int64:
		if s.Type != "int" {
			return "", errors.New("default has the wrong type")
		}
		value = strconv.FormatInt(v, 10)
	case bool:
		if s.Type != "bool" {
			return "", errors.New("default has the wrong type")
		}
		value = strconv.FormatBool(v)
	default:
		return "", errors.New("default has the wrong type")
	}
	return s.validateValue(value)
}

// DefaultValue returns the canonical spelling accepted by SetConfig.
func (s Setting) DefaultValue() (string, bool) {
	if s.Default == nil {
		return "", false
	}
	value, err := s.defaultValue()
	return value, err == nil
}

func (s Setting) validateValue(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 || len(value) > 16<<10 {
		return "", errors.New("invalid setting value")
	}
	switch s.Type {
	case "bool":
		if value != "true" && value != "false" {
			return "", errors.New("expected true or false")
		}
	case "int":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return "", errors.New("expected an integer")
		}
		return strconv.FormatInt(n, 10), nil
	case "path":
		if !filepath.IsAbs(value) {
			return "", errors.New("expected an absolute path")
		}
		return filepath.Clean(value), nil
	}
	return value, nil
}
