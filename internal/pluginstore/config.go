package pluginstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

func (s *Store) configPath() string {
	if s.hubConfig != "" {
		return s.hubConfig
	}
	return filepath.Join(s.Home, "config.toml")
}

func (s *Store) Sources() ([]Source, error) {
	base, err := readSources(s.configPath())
	if err != nil || s.hubConfig == "" {
		return base, err
	}
	edits, err := s.readSourceEdits()
	if err != nil {
		return nil, err
	}
	hidden := make(map[string]bool)
	for _, name := range edits.Removed {
		hidden[name] = true
	}
	for _, s := range edits.Added {
		hidden[s.Name] = true
	}
	base = slices.DeleteFunc(base, func(s Source) bool { return hidden[s.Name] })
	return append(base, edits.Added...), nil
}

func readSources(path string) ([]Source, error) {
	b, err := readRegular(path, maxManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Sources []Source `toml:"plugin_sources"`
	}
	metadata, err := toml.Decode(string(b), &cfg)
	if err != nil {
		return nil, errors.New("could not parse the plugin sources")
	}
	for _, key := range metadata.Undecoded() {
		if len(key) > 0 && key[0] == "plugin_sources" {
			return nil, fmt.Errorf("unknown source field %s", key)
		}
	}
	seen := make(map[string]bool)
	for i, src := range cfg.Sources {
		if seen[src.Name] {
			return nil, fmt.Errorf("duplicate source %q", src.Name)
		}
		valid, err := src.Validated()
		if err != nil {
			return nil, fmt.Errorf("source %q: %w", src.Name, err)
		}
		seen[src.Name] = true
		cfg.Sources[i] = valid
	}
	return cfg.Sources, nil
}

func (s *Store) AddSource(src Source) error {
	src, err := src.Validated()
	if err != nil {
		return err
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	sources, err := s.Sources()
	if err != nil {
		return err
	}
	for _, known := range sources {
		if known.Name == src.Name {
			return fmt.Errorf("source %s is already registered", src.Name)
		}
	}
	if s.hubConfig != "" {
		edits, err := s.readSourceEdits()
		if err != nil {
			return err
		}
		edits.Added = append(edits.Added, src)
		return s.changed(writeJSON(s.sourceEditsPath(), edits))
	}
	path := filepath.Join(s.Home, "config.toml")
	data, err := readRegular(path, maxManifest)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var tail bytes.Buffer
	tail.WriteString("\n")
	cfg := struct {
		Sources []Source `toml:"plugin_sources"`
	}{[]Source{src}}
	if err := toml.NewEncoder(&tail).Encode(cfg); err != nil {
		return err
	}
	combined := append(bytes.Clone(data), tail.Bytes()...)
	if _, err := toml.Decode(string(combined), &cfg); err != nil {
		// A valid inline array cannot be followed by an array-of-tables
		// declaration. Preserve its values by rewriting the table.
		return s.changed(writeSources(path, data, append(sources, src)))
	}
	return s.changed(atomicWrite(path, combined))
}

func (s *Store) RemoveSource(name string) error {
	if !ValidID(name) {
		return errors.New("invalid source name")
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	sources, err := s.Sources()
	if err != nil {
		return err
	}
	path := filepath.Join(s.Home, "config.toml")
	for i, src := range sources {
		if src.Name != name {
			continue
		}
		if s.hubConfig != "" {
			edits, err := s.readSourceEdits()
			if err != nil {
				return err
			}
			edits.Added = slices.DeleteFunc(edits.Added, func(s Source) bool { return s.Name == name })
			if !slices.Contains(edits.Removed, name) {
				edits.Removed = append(edits.Removed, name)
			}
			return s.changed(writeJSON(s.sourceEditsPath(), edits))
		}
		b, err := readRegular(path, maxManifest)
		if err != nil {
			return err
		}
		return s.changed(writeSources(path, b, append(sources[:i:i], sources[i+1:]...)))
	}
	return fmt.Errorf("unknown source %q", name)
}

// The service account can manage sources without replacing the root-owned
// firelink config. Explicit removals hide sources from the base config.
type sourceEdits struct {
	Added   []Source
	Removed []string
}

func (s *Store) sourceEditsPath() string { return filepath.Join(s.Home, "plugin-sources.json") }

func (s *Store) readSourceEdits() (sourceEdits, error) {
	var edits sourceEdits
	b, err := readRegular(s.sourceEditsPath(), maxManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return edits, nil
	}
	if err != nil {
		return edits, err
	}
	if err := json.Unmarshal(b, &edits); err != nil {
		return edits, errors.New("could not parse hub plugin source edits")
	}
	for i, s := range edits.Added {
		valid, err := s.Validated()
		if err != nil {
			return edits, err
		}
		edits.Added[i] = valid
	}
	return edits, nil
}

func writeSources(path string, old []byte, sources []Source) error {
	var cfg map[string]any
	if _, err := toml.Decode(string(old), &cfg); err != nil {
		return errors.New("could not parse the machine configuration")
	}
	if len(sources) == 0 {
		delete(cfg, "plugin_sources")
	} else {
		cfg["plugin_sources"] = sources
	}
	var data strings.Builder
	if err := toml.NewEncoder(&data).Encode(cfg); err != nil {
		return err
	}
	return atomicWrite(path, []byte(data.String()))
}

func (s *Store) legacyPlugin(id string) (bool, error) {
	b, err := readRegular(filepath.Join(s.Home, "config.toml"), maxManifest)
	if err != nil {
		return false, err
	}
	var cfg struct {
		Plugins []struct{ Name string }
	}
	if _, err := toml.Decode(string(b), &cfg); err != nil {
		return false, errors.New("could not parse the machine configuration")
	}
	for _, p := range cfg.Plugins {
		if p.Name == id {
			return true, nil
		}
	}
	return false, nil
}
