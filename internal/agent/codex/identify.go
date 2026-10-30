package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

// Home is where Codex keeps its state: CODEX_HOME or ~/.codex.
func Home() (string, error) {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".codex"), nil
}

// FindTranscript returns the rollout file of a session id.
func FindTranscript(home, sessionID string) (string, error) {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\*?[`) {
		return "", fmt.Errorf("bad session id %q", sessionID)
	}
	matches, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+sessionID+".jsonl"))
	if len(matches) == 0 {
		return "", os.ErrNotExist
	}
	return matches[0], nil
}

// meta is the first record of a rollout file.
type meta struct {
	ID  string `json:"id"`
	Cwd string `json:"cwd"`
}

func readMeta(path string) (*meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	if !sc.Scan() {
		return nil, errors.New("empty rollout")
	}
	var r struct {
		Type    string `json:"type"`
		Payload meta   `json:"payload"`
	}
	if err := json.Unmarshal(sc.Bytes(), &r); err != nil || r.Type != "session_meta" || r.Payload.ID == "" {
		return nil, errors.New("no session_meta")
	}
	return &r.Payload, nil
}

// FindByCwd returns the most recently written rollout of a directory that
// changed since `since`. It is the fallback when herdr does not report the
// session (no herdr Codex integration).
func FindByCwd(home, cwd string, since time.Time) (path, sessionID string, err error) {
	type cand struct {
		path string
		mod  time.Time
	}
	var cands []cand
	// Rollouts live in the folder of the day the session started, and a
	// session can run for days: look back to `since` (at most a month).
	first := since.AddDate(0, 0, -1)
	for day, n := time.Now(), 0; !day.Before(first) && n < 31; day, n = day.AddDate(0, 0, -1), n+1 {
		dir := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
		files, _ := filepath.Glob(filepath.Join(dir, "rollout-*.jsonl"))
		for _, f := range files {
			if st, err := os.Stat(f); err == nil && !st.ModTime().Before(since) {
				cands = append(cands, cand{f, st.ModTime()})
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
	for _, c := range cands {
		if m, err := readMeta(c.path); err == nil && sameDir(m.Cwd, cwd) {
			return c.path, m.ID, nil
		}
	}
	return "", "", os.ErrNotExist
}

func sameDir(a, b string) bool {
	return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b)
}

// CodexPID picks the Codex process among a pane's foreground processes.
func CodexPID(info *herdr.ProcessInfo) int {
	if info == nil {
		return 0
	}
	for _, p := range info.Foreground {
		if isCodex(p.Argv0) || isCodex(p.Name) || (len(p.Argv) > 0 && isCodex(p.Argv[0])) {
			return p.PID
		}
	}
	return 0
}

func isCodex(s string) bool {
	base := strings.ToLower(filepath.Base(s))
	return base == "codex" || base == "codex.exe"
}

// resumedID returns the session a process resumes (`codex resume <id>`).
func resumedID(info *herdr.ProcessInfo, pid int) string {
	if info == nil {
		return ""
	}
	for _, p := range info.Foreground {
		if p.PID != pid {
			continue
		}
		for i, a := range p.Argv {
			if a == "resume" && i+1 < len(p.Argv) && !strings.HasPrefix(p.Argv[i+1], "-") {
				return p.Argv[i+1]
			}
		}
	}
	return ""
}

// Identity is what we know about the Codex session in a pane.
type Identity struct {
	SessionID  string
	Cwd        string
	PID        int
	Transcript string
	// Codex writes its rollout only when the first turn starts; until then
	// the session has no id of its own.
	Provisional bool
}

// recentWindow bounds the directory fallback when the process start time
// is unknown: a rollout untouched for this long belongs to an older session.
const recentWindow = 12 * time.Hour

// processStart asks ps how long a process has run. A rollout written
// before then belongs to an earlier session in the same directory.
func processStart(pid int) time.Time {
	if pid <= 0 {
		return time.Time{}
	}
	out, err := exec.Command("ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return time.Time{}
	}
	d, ok := parseEtime(strings.TrimSpace(string(out)))
	if !ok {
		return time.Time{}
	}
	return time.Now().Add(-d)
}

// parseEtime reads ps's elapsed time, "[[dd-]hh:]mm:ss".
func parseEtime(s string) (time.Duration, bool) {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0, false
		}
		days, s = n, rest
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var secs int
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, false
		}
		secs = secs*60 + n
	}
	return time.Duration(days*86400+secs) * time.Second, true
}

// Identify maps a pane to its Codex session: herdr's report first, then the
// command line (`codex resume <id>`), then the newest rollout written in
// the pane's directory.
func Identify(home string, pane *herdr.Pane, info *herdr.ProcessInfo) (*Identity, error) {
	id := &Identity{Cwd: pane.ForegroundCwd, PID: CodexPID(info)}
	if id.Cwd == "" {
		id.Cwd = pane.Cwd
	}
	// herdr's report is only a hint: Codex TUIs share one background
	// service, and herdr's hook runs there with the pane of whichever TUI
	// started it, so other panes' sessions get reported for that pane.
	// Use it only if the session's directory is the pane's.
	if s := pane.AgentSession; s != nil && s.Agent == "codex" && s.Value != "" {
		path := s.Value
		if s.Kind == "id" {
			path, _ = FindTranscript(home, s.Value)
		}
		if m, err := readMeta(path); err == nil && sameDir(m.Cwd, id.Cwd) && (s.Kind != "id" || m.ID == s.Value) {
			id.SessionID, id.Transcript = m.ID, path
			return id, nil
		}
	}
	if id.PID == 0 && pane.Agent != "codex" {
		return nil, fmt.Errorf("no codex process in pane %s", pane.PaneID)
	}
	if sid := resumedID(info, id.PID); sid != "" {
		id.SessionID = sid
		id.Transcript, _ = FindTranscript(home, sid)
		return id, nil
	}
	since := time.Now().Add(-recentWindow)
	if started := processStart(id.PID); !started.IsZero() {
		since = started.Add(-5 * time.Second)
	}
	if path, sid, err := FindByCwd(home, id.Cwd, since); err == nil {
		id.SessionID, id.Transcript = sid, path
		return id, nil
	}
	id.SessionID, id.Provisional = "pane-"+pane.PaneID, true
	return id, nil
}
