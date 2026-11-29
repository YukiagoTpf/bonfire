package pluginstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/secret"
)

type Store struct {
	Home      string
	hubConfig string
}

func New(home string) (*Store, error) {
	dir, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	return &Store{Home: dir}, nil
}

func NewHub(home, config string) (*Store, error) {
	s, err := New(home)
	if err != nil {
		return nil, err
	}
	s.hubConfig, err = filepath.Abs(config)
	return s, err
}

func (s *Store) host() string {
	if s.hubConfig != "" {
		return "hub"
	}
	return "machine"
}

type Record struct {
	ID           string   `json:"id"`
	Source       string   `json:"source"`
	SourceHash   string   `json:"source_sha256"`
	Commit       string   `json:"commit,omitempty"`
	ManifestHash string   `json:"manifest_sha256"`
	Permissions  []string `json:"permissions"`
	Revision     string   `json:"revision"`
}

type Installed struct {
	Record
	Manifest *Manifest
	Dir      string
	Data     string
}

const (
	recordFile  = "installed.json"
	removedFile = "removed.json"
)

var revisionName = regexp.MustCompile("^revision-[0-9]+$")

func (s *Store) plugin(id string) string { return filepath.Join(s.Home, "plugins", id) }
func (s *Store) recordPath(id string) string {
	return filepath.Join(s.plugin(id), recordFile)
}

func loadManifest(dir string) (*Manifest, []byte, error) {
	data, err := readRegular(filepath.Join(dir, ManifestFile), maxManifest)
	if err != nil {
		return nil, nil, err
	}
	m, err := ParseManifest(data)
	return m, data, err
}

func hashManifest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Store) Get(id string) (*Installed, error) {
	if !ValidID(id) {
		return nil, errors.New("invalid plugin id")
	}
	if st, err := os.Lstat(s.plugin(id)); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, errors.New("invalid installed plugin directory")
	}
	data, err := readRegular(s.recordPath(id), maxManifest)
	if err != nil {
		return nil, err
	}
	var record Record
	if json.Unmarshal(data, &record) != nil || record.ID != id ||
		!ValidID(record.Source) || !revisionName.MatchString(record.Revision) {
		return nil, errors.New("invalid installed plugin record")
	}
	dir := filepath.Join(s.plugin(id), "revisions", record.Revision)
	m, raw, err := loadManifest(dir)
	if err != nil {
		return nil, err
	}
	if m.ID != id || m.Host != s.host() || hashManifest(raw) != record.ManifestHash ||
		!slices.Equal(m.Permissions, record.Permissions) {
		return nil, errors.New("installed manifest does not match the approved record")
	}
	return &Installed{Record: record, Manifest: m, Dir: dir, Data: filepath.Join(s.plugin(id), "data")}, nil
}

func (s *Store) Installed() ([]*Installed, error) {
	entries, err := os.ReadDir(filepath.Join(s.Home, "plugins"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var plugins []*Installed
	var problems []error
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !ValidID(id) {
			continue
		}
		if _, err := os.Lstat(s.recordPath(id)); errors.Is(err, fs.ErrNotExist) {
			continue // legacy environment or removed plugin's data
		}
		p, err := s.Get(id)
		if err == nil {
			plugins = append(plugins, p)
		} else {
			problems = append(problems, fmt.Errorf("plugin %s: %w", id, err))
		}
	}
	return plugins, errors.Join(problems...)
}

func (s *Store) Available(ctx context.Context, sources []Source, from string) ([]Candidate, error) {
	sources, err := selectSources(sources, from)
	if err != nil {
		return nil, err
	}
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	var out []Candidate
	var problems []error
	for _, source := range sources {
		if err := s.scan(ctx, source, func(c Candidate) error {
			if c.Manifest.Host != s.host() {
				return nil
			}
			c.dir = ""
			out = append(out, c)
			return nil
		}); err != nil {
			problems = append(problems, err)
		}
	}
	return out, errors.Join(problems...)
}

func selectSources(sources []Source, from string) ([]Source, error) {
	if from == "" {
		return sources, nil
	}
	for _, source := range sources {
		if source.Name == from {
			return []Source{source}, nil
		}
	}
	return nil, fmt.Errorf("unknown source %q", from)
}

// Review presents the manifest and says whether explicit confirmation is due.
// Returning an error leaves the active installation untouched.
type Review func(manifest *Manifest, confirmationRequired bool) error

// Change is the package staged under the store lock, immediately before
// activation. Both previews and approvals inspect this same structure.
type Change struct {
	Before       *Installed
	Manifest     *Manifest
	Source       string
	Commit       string
	SourcePolicy string
	ManifestHash string
	PackageHash  string
}

type ChangeReview func(Change, bool) error

func manifestReview(review Review) ChangeReview {
	if review == nil {
		return nil
	}
	return func(c Change, required bool) error { return review(c.Manifest, required) }
}

func (s *Store) Install(ctx context.Context, id, from string, review Review) (*Installed, error) {
	return s.InstallWithReview(ctx, id, from, manifestReview(review))
}

func (s *Store) InstallWithReview(ctx context.Context, id, from string, review ChangeReview) (*Installed, error) {
	if !ValidID(id) || !ValidID(from) {
		return nil, errors.New("install requires a plugin id and --from <source>")
	}
	return s.change(ctx, id, from, false, review)
}

func (s *Store) Upgrade(ctx context.Context, id string, review Review) (*Installed, error) {
	return s.UpgradeWithReview(ctx, id, manifestReview(review))
}

func (s *Store) UpgradeWithReview(ctx context.Context, id string, review ChangeReview) (*Installed, error) {
	if !ValidID(id) {
		return nil, errors.New("invalid plugin id")
	}
	return s.change(ctx, id, "", true, review)
}

func (s *Store) change(ctx context.Context, id, from string, upgrade bool, review ChangeReview) (*Installed, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	old, err := s.Get(id)
	switch {
	case upgrade && err != nil:
		return nil, err
	case upgrade:
		from = old.Source
	case err == nil:
		return nil, errors.New("plugin is installed; use upgrade")
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	sources, err := s.Sources()
	if err != nil {
		return nil, err
	}
	sources, err = selectSources(sources, from)
	if err != nil {
		return nil, err
	}
	var installed *Installed
	source := sources[0]
	if old != nil && old.SourceHash != source.fingerprint() {
		return nil, errors.New("the installed plugin's source was changed; reinstall explicitly")
	}
	if old == nil {
		if err := s.checkInstallData(id, source.fingerprint()); err != nil {
			return nil, err
		}
	}
	err = s.scan(ctx, source, func(c Candidate) error {
		if c.Manifest.ID != id {
			return nil
		}
		p, err := s.activate(ctx, c, source, old, review)
		installed = p
		return err
	})
	if err == nil && installed == nil {
		err = fmt.Errorf("plugin %s was not found in source %s", id, from)
	}
	return installed, err
}

func (s *Store) checkInstallData(id, sourceHash string) error {
	if s.hubConfig == "" {
		legacy, err := s.legacyPlugin(id)
		if err != nil {
			return err
		}
		if legacy {
			return errors.New("plugin id is already used by a legacy environment")
		}
	}
	dir := s.plugin(id)
	b, err := readRegular(filepath.Join(dir, removedFile), maxManifest)
	if err == nil {
		var previous Record
		if json.Unmarshal(b, &previous) != nil || previous.ID != id || previous.SourceHash != sourceHash {
			return errors.New("retained plugin data belongs to another source; purge before reinstalling")
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || (entry.Name() != "revisions" && entry.Name() != "data") {
			return errors.New("plugin directory already contains unmanaged files")
		}
		children, err := os.ReadDir(filepath.Join(dir, entry.Name()))
		if err != nil || len(children) != 0 {
			return errors.New("plugin directory already contains unmanaged files")
		}
	}
	return nil
}

func (s *Store) activate(ctx context.Context, c Candidate, source Source, old *Installed, review ChangeReview) (*Installed, error) {
	id := c.Manifest.ID
	dir := s.plugin(id)
	revisions := filepath.Join(dir, "revisions")
	if err := os.MkdirAll(revisions, 0o700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(revisions, "revision-")
	if err != nil {
		return nil, err
	}
	activated := false
	defer func() {
		if !activated {
			_ = os.RemoveAll(stage)
		}
	}()
	digest, err := copyPackage(ctx, c.dir, stage)
	if err != nil {
		return nil, err
	}
	m, raw, err := loadManifest(stage)
	if err != nil {
		return nil, err
	}
	if id != m.ID || m.Host != s.host() {
		return nil, errors.New("only the selected plugin for this host can be installed")
	}
	required := old == nil || requiresReview(old.Manifest, m)
	if review == nil && required {
		return nil, errors.New("plugin permissions require confirmation")
	}
	if review != nil {
		policy := append([]string{source.fingerprint(), source.Trust}, slices.Sorted(slices.Values(source.Commits))...)
		plan := Change{Before: old, Manifest: m, Source: c.Source, Commit: c.Commit,
			SourcePolicy: hashManifest([]byte(strings.Join(policy, "\x00"))), ManifestHash: hashManifest(raw), PackageHash: digest}
		if err := review(plan, required); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	record := Record{ID: id, Source: c.Source, SourceHash: source.fingerprint(), Commit: c.Commit, ManifestHash: hashManifest(raw),
		Permissions: m.Permissions, Revision: filepath.Base(stage)}
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	if err := writeJSON(s.recordPath(id), record); err != nil {
		return nil, err
	}
	activated = true
	_ = os.Remove(filepath.Join(dir, removedFile))
	s.recordChange()
	return &Installed{Record: record, Manifest: m, Dir: stage, Data: data}, nil
}

func requiresReview(old, updated *Manifest) bool {
	grants := func(m *Manifest) map[string]bool {
		out := map[string]bool{}
		for _, p := range m.Permissions {
			out["permission:"+p] = true
		}
		for _, p := range m.Provides {
			out["extension:"+p] = true
		}
		for _, server := range m.AgentTools.MCP {
			for _, role := range server.Roles {
				out["role:"+server.Name+":"+role] = true
			}
		}
		for _, tool := range m.Tools {
			for _, role := range tool.Roles {
				out["tool:"+tool.Name+":"+role] = true
				if !tool.Write {
					out["tool-without-confirmation:"+tool.Name+":"+role] = true
				}
			}
		}
		return out
	}
	before := grants(old)
	for grant := range grants(updated) {
		if !before[grant] {
			return true
		}
	}
	return false
}

func copyPackage(ctx context.Context, source, dest string) (string, error) {
	root, err := os.OpenRoot(source)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var total int64
	var n int
	digest := sha256.New()
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		n++
		if n > maxFiles || !localPath(name) {
			return errors.New("unsafe or oversized plugin package")
		}
		dst := filepath.Join(dest, filepath.FromSlash(name))
		if entry.IsDir() {
			fmt.Fprintf(digest, "d%d:%s", len(name), name)
			return os.Mkdir(dst, 0o700)
		}
		if !entry.Type().IsRegular() {
			return errors.New("plugin package contains a symlink or special file")
		}
		f, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() || st.Size() > maxPackageBytes-total {
			return errors.New("unsafe or oversized plugin file")
		}
		total += st.Size()
		fmt.Fprintf(digest, "f%d:%s:%d:%d\n", len(name), name, st.Size(), st.Mode()&0o100)
		in := &io.LimitedReader{R: f, N: st.Size()}
		if err := copyFile(dst, io.TeeReader(in, digest), st.Mode()); err != nil {
			return err
		}
		if in.N != 0 {
			return errors.New("plugin file changed while copying")
		}
		return nil
	})
	return hex.EncodeToString(digest.Sum(nil)), err
}

func (s *Store) Remove(id string, purge bool) error {
	if !ValidID(id) {
		return errors.New("invalid plugin id")
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	dir := s.plugin(id)
	if st, err := os.Lstat(dir); err != nil {
		return err
	} else if !st.IsDir() {
		return errors.New("invalid installed plugin directory")
	}
	removed := filepath.Join(dir, removedFile)
	if b, err := readRegular(s.recordPath(id), maxManifest); err == nil {
		var rec Record
		if json.Unmarshal(b, &rec) != nil || rec.ID != id || !revisionName.MatchString(rec.Revision) || rec.SourceHash == "" {
			return errors.New("invalid installed plugin record")
		}
		if err := os.Rename(s.recordPath(id), removed); err != nil {
			return err
		}
	} else if !purge || !errors.Is(err, fs.ErrNotExist) {
		return err
	} else {
		b, err := readRegular(removed, maxManifest)
		var rec Record
		if err != nil || json.Unmarshal(b, &rec) != nil || rec.ID != id {
			return errors.New("plugin has no retained data")
		}
	}
	defer s.recordChange() // the visible record can be gone even if cleanup fails
	err = os.RemoveAll(filepath.Join(dir, "revisions"))
	if purge {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, "data")))
		if err == nil {
			err = os.Remove(removed)
		}
	}
	return err
}

func (p *Installed) settings() (map[string]string, error) {
	data, err := readRegular(filepath.Join(p.Data, "config.json"), maxManifest)
	values := map[string]string{}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && json.Unmarshal(data, &values) != nil {
		return nil, errors.New("invalid plugin settings")
	}
	if values == nil {
		values = map[string]string{}
	}
	return values, nil
}

func (s *Store) SetConfig(id, name, value string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	p, err := s.Get(id)
	if err != nil {
		return err
	}
	cfg, ok := p.Manifest.Config[name]
	if !ok {
		return errors.New("unknown plugin setting")
	}
	value, err = cfg.validateValue(value)
	if err != nil {
		return err
	}
	values, err := p.settings()
	if err != nil {
		return err
	}
	values[name] = value
	return s.settingChanged(p, writeJSON(filepath.Join(p.Data, "config.json"), values))
}

const MaxSecret = 64 << 10

func (s *Store) SetSecret(id, name string, in io.Reader) error {
	data, err := readBounded(in, MaxSecret)
	if err != nil {
		return errors.New("could not read plugin secret from stdin")
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if value == "" || strings.IndexByte(value, 0) >= 0 || !utf8.ValidString(value) {
		return errors.New("secret is empty or invalid")
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	p, err := s.Get(id)
	if err != nil {
		return err
	}
	if _, ok := p.Manifest.Secrets[name]; !ok {
		return errors.New("unknown plugin secret")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.settingChanged(p, secret.WriteFile(p.secretPath(name), encoded))
}

func (s *Store) settingChanged(p *Installed, err error) error {
	if err == nil && s.hubConfig != "" {
		_ = atomicWrite(filepath.Join(p.Data, ".revision"), []byte(rand.Text()))
	}
	return s.changed(err)
}

func (p *Installed) RuntimeRevision() string {
	change, _ := readRegular(filepath.Join(p.Data, ".revision"), 128)
	stamp := p.Revision + "/" + string(change)
	if st, err := os.Stat(filepath.Join(p.Data, "config.json")); err == nil {
		stamp += fmt.Sprintf("/%d/%d", st.ModTime().UnixNano(), st.Size())
	}
	return stamp
}

func (s *Store) changed(err error) error {
	if err == nil {
		s.recordChange()
	}
	return err
}

// A local CLI and its daemon share the store without sharing a process.
// The stamp carries no plugin data and is only a hint to refresh.
func (s *Store) recordChange() {
	_ = atomicWrite(filepath.Join(s.Home, ".plugins-revision"), []byte(rand.Text()))
}

func (s *Store) Revision() string {
	b, _ := readRegular(filepath.Join(s.Home, ".plugins-revision"), 128)
	// Also notice manual edits to the source configuration.
	if st, err := os.Stat(s.configPath()); err == nil {
		return fmt.Sprintf("%s/%d/%d", b, st.ModTime().UnixNano(), st.Size())
	}
	return string(b)
}

func (p *Installed) readSecret(name string) (string, error) {
	sealed, err := readRegular(p.secretPath(name), 10*MaxSecret)
	if err == nil {
		raw, err := secret.Open(sealed)
		var value string
		if err == nil && json.Unmarshal(raw, &value) == nil && value != "" && !strings.ContainsRune(value, 0) {
			return value, nil
		}
	}
	return "", fmt.Errorf("missing or unreadable secret %s", name)
}

func (p *Installed) secretPath(name string) string {
	return filepath.Join(p.Data, "secrets", name)
}

func (p *Installed) SecretSet(name string) bool {
	st, err := os.Lstat(p.secretPath(name))
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func (p *Installed) ConfigValues() (map[string]string, error) {
	stored, err := p.settings()
	if err != nil {
		return nil, err
	}
	resolved := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(p.Manifest.Config)) {
		cfg := p.Manifest.Config[name]
		if v, ok := stored[name]; ok {
			value, err := cfg.validateValue(v)
			if err != nil {
				return nil, fmt.Errorf("invalid config %s", name)
			}
			resolved[name] = value
		} else if cfg.Default != nil {
			value, err := cfg.defaultValue()
			if err != nil {
				return nil, fmt.Errorf("invalid default for config %s", name)
			}
			resolved[name] = value
		}
	}
	return resolved, nil
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return atomicWrite(path, append(data, '\n'))
}

func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".plugin-write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
