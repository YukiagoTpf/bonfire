package pi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/proc"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

// SessionsDir is where Pi stores sessions: PI_CODING_AGENT_SESSION_DIR,
// the sessionDir setting, or <agent dir>/sessions, where the agent dir is
// PI_CODING_AGENT_DIR or ~/.pi/agent.
func SessionsDir() (string, error) {
	if d := os.Getenv("PI_CODING_AGENT_SESSION_DIR"); d != "" {
		return d, nil
	}
	agentDir, err := AgentDir()
	if err != nil {
		return "", err
	}
	if b, err := os.ReadFile(filepath.Join(agentDir, "settings.json")); err == nil {
		var s struct {
			SessionDir string `json:"sessionDir"`
		}
		// A relative setting depends on each session's directory; only an
		// absolute one names a single place.
		if json.Unmarshal(b, &s) == nil && filepath.IsAbs(s.SessionDir) {
			return s.SessionDir, nil
		}
	}
	return filepath.Join(agentDir, "sessions"), nil
}

// AgentDir is Pi's own directory: PI_CODING_AGENT_DIR or ~/.pi/agent.
func AgentDir() (string, error) {
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		return d, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".pi", "agent"), nil
}

// projectDir names a working directory's session folder: "--<path>--" with
// the leading separator dropped and separators and colons as "-".
func projectDir(cwd string) string {
	p := strings.TrimLeft(cwd, `/\`)
	p = strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(p)
	return "--" + p + "--"
}

// FindTranscript returns the session file of an id: in the folder of cwd,
// or in any folder.
func FindTranscript(dir, cwd, sessionID string) (string, error) {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\*?[`) {
		return "", fmt.Errorf("bad session id %q", sessionID)
	}
	if cwd != "" {
		if m, _ := filepath.Glob(filepath.Join(dir, projectDir(cwd), "*_"+sessionID+".jsonl")); len(m) > 0 {
			return m[0], nil
		}
	}
	m, _ := filepath.Glob(filepath.Join(dir, "*", "*_"+sessionID+".jsonl"))
	if len(m) == 0 {
		return "", os.ErrNotExist
	}
	return m[0], nil
}

// FindByCwd returns the most recently written session of a directory that
// changed since `since`, other than those taken.
func FindByCwd(dir, cwd string, since time.Time, taken map[string]bool) (path, sessionID string, err error) {
	files, _ := filepath.Glob(filepath.Join(dir, projectDir(cwd), "*.jsonl"))
	type cand struct {
		path string
		mod  time.Time
	}
	var cands []cand
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && !st.ModTime().Before(since) {
			cands = append(cands, cand{f, st.ModTime()})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
	for _, c := range cands {
		if h, err := readHeader(c.path); err == nil && sameDir(h.Cwd, cwd) && !taken[h.ID] {
			return c.path, h.ID, nil
		}
	}
	return "", "", os.ErrNotExist
}

func sameDir(a, b string) bool {
	return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b)
}

// PiPID picks the Pi process among a pane's foreground processes. Pi runs
// on Node and renames its process to "pi", which also hides its arguments.
func PiPID(info *herdr.ProcessInfo) int {
	if info == nil {
		return 0
	}
	for _, p := range info.Foreground {
		if isPi(p.Argv0) || isPi(p.Name) || (len(p.Argv) > 0 && isPi(p.Argv[0])) || (len(p.Argv) > 1 && isPi(p.Argv[1])) {
			return p.PID
		}
	}
	return 0
}

func isPi(s string) bool {
	base := strings.ToLower(filepath.Base(s))
	return base == "pi" || base == "pi.exe" || base == "pi.cmd"
}

// Identity is what we know about the Pi session in a pane.
type Identity struct {
	SessionID  string
	Cwd        string
	PID        int
	Transcript string
	// No session file was found yet: Pi writes it with the first message.
	// SessionID is a stand-in derived from the pane (the daemon knows the
	// real id for sessions it started).
	Provisional bool
}

// Identify maps a pane to its Pi session: herdr's report (with herdr's Pi
// integration) if its directory matches the pane's, then the newest session
// written in the pane's directory since the process started, but for those
// taken by other panes.
func Identify(dir string, pane *herdr.Pane, info *herdr.ProcessInfo, taken map[string]bool) (*Identity, error) {
	id := &Identity{Cwd: pane.ForegroundCwd, PID: PiPID(info)}
	if id.Cwd == "" {
		id.Cwd = pane.Cwd
	}
	if id.PID == 0 && pane.Agent != "pi" {
		return nil, fmt.Errorf("no pi process in pane %s", pane.PaneID)
	}
	if s := pane.AgentSession; s != nil && s.Agent == "pi" && s.Value != "" {
		path := s.Value
		if s.Kind == "id" {
			path, _ = FindTranscript(dir, id.Cwd, s.Value)
		}
		if h, err := readHeader(path); err == nil && sameDir(h.Cwd, id.Cwd) && (s.Kind != "id" || h.ID == s.Value) {
			id.SessionID, id.Transcript = h.ID, path
			return id, nil
		}
	}
	since := time.Now().Add(-12 * time.Hour)
	if started := proc.StartTime(id.PID); !started.IsZero() {
		since = started.Add(-5 * time.Second)
	}
	if path, sid, err := FindByCwd(dir, id.Cwd, since, taken); err == nil {
		id.SessionID, id.Transcript = sid, path
		return id, nil
	}
	id.SessionID, id.Provisional = "pane-"+pane.PaneID, true
	return id, nil
}
