// Package discovery reads and writes the holder metadata daemon restarts use
// to find live and completed-but-unacknowledged holders.
package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/security"
)

const MetadataName = "holder.json"

// SpoolName is the holder's output spool beside its metadata.
const SpoolName = "records.log"

type Status string

const (
	StatusRunning          Status = "running"
	StatusCompletedUnacked Status = "completed_unacked"
	StatusTerminated       Status = "terminated"
	// StatusAcknowledged is a holder whose output the daemon acknowledged
	// to the end and whose spool is gone, left only when removing
	// holder.json failed. Scan skips it; there is nothing to recover.
	StatusAcknowledged      Status = "acknowledged"
	defaultMetadataFilePerm        = 0o600
)

type StartConfig struct {
	Command       []string      `json:"command"`
	WorkingDir    string        `json:"working_dir"`
	OrphanTimeout time.Duration `json:"orphan_timeout"`
}

type Metadata struct {
	HolderID         string    `json:"holder_id"`
	PID              int       `json:"pid"`
	AgentPID         int       `json:"agent_pid"`
	Socket           string    `json:"socket"`
	HolderVersion    string    `json:"holder_version"`
	ProtocolVersion  int       `json:"protocol_version"`
	StartedAt        time.Time `json:"started_at"`
	ProcessStartedAt time.Time `json:"process_started_at,omitempty"`
	// ProcessStartID is the kernel's start record of the holder process
	// where it has one (ProcessStartID); liveness compares it instead of
	// ProcessStartedAt, which moves when a Linux wall clock is set.
	ProcessStartID string `json:"process_start_id,omitempty"`
	// AgentProcessStartedAt and AgentProcessStartID are the start record
	// of the agent process (AgentPID), read like ProcessStartedAt and
	// ProcessStartID while the holder still has the agent as its unreaped
	// child. A daemon cleaning up after a holder that died compares them
	// before signaling AgentPID, which may belong to another process by
	// then. Both are empty in holder.json written by an older holder.
	AgentProcessStartedAt time.Time   `json:"agent_process_started_at,omitzero"`
	AgentProcessStartID   string      `json:"agent_process_start_id,omitempty"`
	Executable            string      `json:"executable,omitempty"`
	EndedAt               time.Time   `json:"ended_at,omitempty"`
	Status                Status      `json:"status"`
	Error                 string      `json:"error,omitempty"`
	Config                StartConfig `json:"config"`
}

// ClearAgent forgets the agent process once it is gone, so nothing reads a
// pid the system may give to another process.
func (m *Metadata) ClearAgent() {
	m.AgentPID = 0
	m.AgentProcessStartedAt = time.Time{}
	m.AgentProcessStartID = ""
}

type Entry struct {
	SessionDir string
	Metadata   Metadata
}

type ScanIssue struct {
	SessionDir string
	Err        error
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
	return WriteWith(path, metadata, os.Rename)
}

// WriteWith is Write putting the file in place with rename, for a caller
// that must retry while a reader has the old one open on Windows.
func WriteWith(path string, metadata Metadata, rename func(from, to string) error) error {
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
	if err := rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return security.RestrictFile(path)
}

// Scan lists usable holder metadata and skips malformed entries. Call
// ScanWithIssues when the caller needs per-session diagnostics.
func Scan(sessionsRoot string) ([]Entry, error) {
	entries, _, err := ScanWithIssues(sessionsRoot)
	return entries, err
}

// ScanWithIssues lists holder metadata and reports malformed or stale entries
// independently so one bad session cannot hide all other holders.
func ScanWithIssues(sessionsRoot string) ([]Entry, []ScanIssue, error) {
	dirs, err := os.ReadDir(sessionsRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	entries := make([]Entry, 0, len(dirs))
	var issues []ScanIssue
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
			issues = append(issues, ScanIssue{SessionDir: sessionDir, Err: err})
			continue
		}
		if metadata.Status == StatusRunning && !HolderAlive(metadata) {
			if _, err := os.Stat(filepath.Join(sessionDir, SpoolName)); errors.Is(err, fs.ErrNotExist) {
				// Acknowledged to the end and its spool removed, but
				// holder.json could be neither removed nor marked so (the
				// holder logged that): there is nothing to recover.
				continue
			}
			metadata.Status = StatusTerminated
			metadata.PID = 0
			metadata.ClearAgent()
			metadata.EndedAt = time.Now().UTC()
			metadata.Error = "holder process is not running"
		}
		if metadata.Status != StatusRunning && metadata.Status != StatusCompletedUnacked && metadata.Status != StatusTerminated {
			continue
		}
		entries = append(entries, Entry{SessionDir: sessionDir, Metadata: metadata})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Metadata.HolderID < entries[j].Metadata.HolderID
	})
	return entries, issues, nil
}

// ProcessMatches verifies whether metadata.PID still refers to the same holder
// process recorded in metadata (matching ProcessStartID / ProcessStartedAt so a
// recycled PID is never misidentified as the holder).
func ProcessMatches(metadata Metadata) bool {
	return processMatches(metadata.PID, metadata.ProcessStartedAt, metadata.ProcessStartID)
}

// HolderAlive verifies the process identity and the local socket. Checking
// both prevents a recycled PID from hiding a dead holder whose spool can be
// replayed offline.
func HolderAlive(metadata Metadata) bool {
	if metadata.Status != StatusRunning || !ProcessMatches(metadata) {
		return false
	}
	conn, err := net.DialTimeout("unix", metadata.Socket, 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
