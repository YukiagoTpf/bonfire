package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

// ConfigDir is where Claude Code keeps its state: CLAUDE_CONFIG_DIR or
// ~/.claude.
func ConfigDir() (string, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

// projectDirName encodes a working directory the way Claude names its
// project folders: every non-alphanumeric character becomes "-".
func projectDirName(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// FindTranscript returns the transcript of a session. It tries the folder
// derived from cwd first, then searches all project folders (Claude
// shortens very long folder names).
func FindTranscript(configDir, cwd, sessionID string) (string, error) {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\`) {
		return "", fmt.Errorf("bad session id %q", sessionID)
	}
	name := sessionID + ".jsonl"
	if cwd != "" {
		p := filepath.Join(configDir, "projects", projectDirName(cwd), name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	matches, _ := filepath.Glob(filepath.Join(configDir, "projects", "*", name))
	if len(matches) == 0 {
		return "", os.ErrNotExist
	}
	return matches[0], nil
}

// PIDSession is Claude Code's own record of a running process,
// sessions/<pid>.json. It follows /clear to the new session id.
type PIDSession struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Status    string `json:"status"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	UpdatedAt int64  `json:"updatedAt"`
}

// ReadPIDSession reads sessions/<pid>.json.
func ReadPIDSession(configDir string, pid int) (*PIDSession, error) {
	b, err := os.ReadFile(filepath.Join(configDir, "sessions", fmt.Sprintf("%d.json", pid)))
	if err != nil {
		return nil, err
	}
	var s PIDSession
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.PID != pid || s.SessionID == "" {
		return nil, fmt.Errorf("sessions/%d.json does not describe pid %d", pid, pid)
	}
	return &s, nil
}

// ClaudePID picks the Claude Code process among a pane's foreground
// processes. The native binary renames itself to its version, so match on
// argv0 and argv.
func ClaudePID(info *herdr.ProcessInfo) int {
	for _, p := range info.Foreground {
		if isClaude(p.Argv0) || isClaude(p.Name) || (len(p.Argv) > 0 && isClaude(p.Argv[0])) {
			return p.PID
		}
	}
	return 0
}

func isClaude(s string) bool {
	base := strings.ToLower(filepath.Base(s))
	return base == "claude" || base == "claude.exe"
}

// argvSessionID returns the --session-id a Claude process was started with.
func argvSessionID(info *herdr.ProcessInfo, pid int) string {
	for _, p := range info.Foreground {
		if p.PID != pid {
			continue
		}
		for i, a := range p.Argv {
			if v, ok := strings.CutPrefix(a, "--session-id="); ok {
				return v
			}
			if a == "--session-id" && i+1 < len(p.Argv) {
				return p.Argv[i+1]
			}
		}
	}
	return ""
}

// Identity is what we know about the Claude session in a pane.
type Identity struct {
	SessionID  string
	Cwd        string
	PID        int
	Transcript string
	// "herdr", "pid_file" or "argv".
	Source string
}

// Identify maps a pane to its Claude session: herdr's report first (needs
// herdr's Claude integration), then Claude's per-process file.
func Identify(configDir string, pane *herdr.Pane, info *herdr.ProcessInfo) (*Identity, error) {
	id := &Identity{Cwd: pane.ForegroundCwd}
	if id.Cwd == "" {
		id.Cwd = pane.Cwd
	}
	if info != nil {
		id.PID = ClaudePID(info)
	}
	if s := pane.AgentSession; s != nil && s.Agent == "claude" && s.Kind == "id" && s.Value != "" {
		id.SessionID, id.Source = s.Value, "herdr"
	} else if id.PID != 0 {
		ps, err := ReadPIDSession(configDir, id.PID)
		switch {
		case err == nil:
			id.SessionID, id.Source = ps.SessionID, "pid_file"
			if ps.Cwd != "" {
				id.Cwd = ps.Cwd
			}
		case argvSessionID(info, id.PID) != "":
			// Claude writes its file only once the folder is trusted. A
			// session Bonfire started names its id on the command line, so
			// the trust dialog can still be answered remotely.
			id.SessionID, id.Source = argvSessionID(info, id.PID), "argv"
		default:
			return nil, fmt.Errorf("claude session for pane %s: %w", pane.PaneID, err)
		}
	} else {
		return nil, fmt.Errorf("no claude process in pane %s", pane.PaneID)
	}
	if p, err := FindTranscript(configDir, id.Cwd, id.SessionID); err == nil {
		id.Transcript = p
	}
	return id, nil
}
