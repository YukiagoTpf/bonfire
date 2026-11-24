// Package discovery reads and writes the holder metadata daemon restarts use
// to find live and completed-but-unacknowledged holders.
package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/security"
)

const MetadataName = "holder.json"

type Status string

const (
	StatusRunning           Status = "running"
	StatusCompletedUnacked  Status = "completed_unacked"
	defaultMetadataFilePerm        = 0o600
)

type StartConfig struct {
	Command       []string      `json:"command"`
	WorkingDir    string        `json:"working_dir"`
	OrphanTimeout time.Duration `json:"orphan_timeout"`
}

type Metadata struct {
	HolderID        string      `json:"holder_id"`
	PID             int         `json:"pid"`
	AgentPID        int         `json:"agent_pid"`
	Socket          string      `json:"socket"`
	HolderVersion   string      `json:"holder_version"`
	ProtocolVersion int         `json:"protocol_version"`
	StartedAt       time.Time   `json:"started_at"`
	Status          Status      `json:"status"`
	Config          StartConfig `json:"config"`
}

type Entry struct {
	SessionDir string
	Metadata   Metadata
}

func Path(sessionDir string) string {
	return filepath.Join(sessionDir, MetadataName)
}

func Load(path string) (Metadata, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Metadata{}, err
	}
	var metadata Metadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return Metadata{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if metadata.HolderID == "" || metadata.Socket == "" || metadata.Status == "" {
		return Metadata{}, fmt.Errorf("parse %s: missing holder identity, socket, or status", path)
	}
	return metadata, nil
}

func Write(path string, metadata Metadata) error {
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := security.MkdirAll(filepath.Dir(path)); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, defaultMetadataFilePerm); err != nil {
		return err
	}
	if err := security.RestrictFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return security.RestrictFile(path)
}

// Scan lists both running and completed_unacked holder metadata from the
// immediate session directories below sessionsRoot.
func Scan(sessionsRoot string) ([]Entry, error) {
	dirs, err := os.ReadDir(sessionsRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(dirs))
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		sessionDir := filepath.Join(sessionsRoot, dir.Name())
		metadata, err := Load(Path(sessionDir))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if metadata.Status != StatusRunning && metadata.Status != StatusCompletedUnacked {
			continue
		}
		entries = append(entries, Entry{SessionDir: sessionDir, Metadata: metadata})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Metadata.HolderID < entries[j].Metadata.HolderID
	})
	return entries, nil
}
