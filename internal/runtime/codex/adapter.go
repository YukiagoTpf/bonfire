package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Adapter is the Codex app-server runtime adapter.
type Adapter struct{}

// New returns the Codex adapter.
func New() *Adapter { return &Adapter{} }

func (a *Adapter) Kind() runtime.Kind { return runtime.KindCodex }

func (a *Adapter) MinVersion() string { return MinVersion }

func (a *Adapter) Caps() runtime.Caps { return baseCaps() }

// Probe runs `codex --version`. It does not start app-server.
func (a *Adapter) Probe(ctx context.Context, host runtime.Host, launcher runtime.LauncherConfig) (runtime.ProbeResult, error) {
	res := runtime.ProbeResult{MinVersion: MinVersion}
	bin := commandBin(launcher.Command)
	stdout, stderr, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{bin, "--version"},
	})
	if err != nil {
		res.Notes = []string{err.Error()}
		return res, nil
	}
	if code != 0 {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = fmt.Sprintf("codex --version exited %d", code)
		}
		res.Notes = []string{msg}
		return res, nil
	}
	ver := parseVersion(string(stdout))
	if ver == "" {
		res.Notes = []string{"codex --version did not report a version"}
		return res, nil
	}
	res.Found = true
	res.Version = ver
	if versionLess(ver, MinVersion) {
		res.Notes = []string{fmt.Sprintf("codex %s is older than %s", ver, MinVersion)}
		return res, nil
	}
	res.OK = true
	return res, nil
}

// Models is passive. The live catalog is Runner.Models, which needs app-server.
func (a *Adapter) Models(context.Context, runtime.Host, runtime.ProbeScope) ([]runtime.Model, error) {
	return nil, nil
}

// Commands is passive. Skills are listed on the live runner via skills/list.
// There is no slash-command catalog (A-Cx-7).
func (a *Adapter) Commands(context.Context, runtime.Host, runtime.ProbeScope) ([]runtime.Command, error) {
	return nil, nil
}

// ListSessions reads persisted rollout filenames under $CODEX_HOME/sessions.
// It does not start app-server (plugin/list on startup can hang).
func (a *Adapter) ListSessions(_ context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	paths := listRollouts(sessionsDir(host), limit)
	out := make([]runtime.NativeSession, 0, len(paths))
	for _, p := range paths {
		id := rolloutID(p)
		if id == "" {
			continue
		}
		info, err := os.Stat(p)
		var updated time.Time
		if err == nil {
			updated = info.ModTime()
		}
		cwd, model := sniffRollout(p)
		if filter.Cwd != "" && cwd != "" && filepath.Clean(cwd) != filepath.Clean(filter.Cwd) {
			continue
		}
		out = append(out, runtime.NativeSession{
			Ref:       runtime.SessionRef{Agent: runtime.KindCodex, NativeID: id},
			Cwd:       cwd,
			UpdatedAt: updated,
			Model:     model,
		})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// ReadHistory locates the rollout file for ref. The file is Codex's internal
// transcript, not app-server events, so the batch carries the path as HistoryID
// and no normalized events. Catch-up of app-server items uses a live thread/resume.
func (a *Adapter) ReadHistory(_ context.Context, host runtime.Host, ref runtime.SessionRef, historyID, _ string) (*runtime.HistoryBatch, error) {
	if ref.NativeID == "" && historyID == "" {
		return &runtime.HistoryBatch{}, nil
	}
	path := historyID
	if path == "" || !fileExists(path) {
		path = findRollout(sessionsDir(host), ref.NativeID)
	}
	if path == "" {
		return &runtime.HistoryBatch{HistoryID: ref.NativeID}, nil
	}
	return &runtime.HistoryBatch{HistoryID: path}, nil
}

// Open starts app-server, completes initialize, and starts or resumes one persistent thread.
func (a *Adapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	spawn, err := host.Spawn(ctx, req.SessionKey, runtime.LaunchSpec{
		Argv: launchArgv(req.Launcher.Command),
		Cwd:  req.Cwd,
		Env:  req.Launcher.Env,
	})
	if err != nil {
		return nil, err
	}
	r := newRunner(host, spawn.Transport, spawn.HolderID, req)
	if err := r.handshake(ctx, req); err != nil {
		_ = spawn.Transport.Terminate(ctx, true)
		r.stop()
		return nil, err
	}
	return r, nil
}

// Attach continues a live app-server after the daemon reconnects.
func (a *Adapter) Attach(_ context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	if state.Ref.NativeID == "" {
		return nil, fmt.Errorf("codex: attach missing thread id")
	}
	r := newRunner(host, tr, state.HolderID, runtime.OpenReq{
		Cwd:      state.Cwd,
		Launcher: state.Launcher,
		Options:  state.Options,
	})
	r.ref = state.Ref
	r.historyID = state.HistoryID
	r.activeTurn = state.ActiveTurnID
	r.skipSeq = state.LastSeq
	if len(state.AdapterState) > 0 {
		var st storedState
		if err := json.Unmarshal(state.AdapterState, &st); err == nil {
			if st.NextEventSeq > 0 {
				r.eventSeq = st.NextEventSeq
			}
			if st.NextRPC > 0 {
				r.nextRPC = st.NextRPC
			}
			r.planPending = st.PlanPending
			r.model = st.Model
			r.effort = st.Effort
			r.questionsLive = st.QuestionsLive
			for _, id := range st.ClosedIDs {
				r.closedIx[id] = struct{}{}
			}
		}
	}
	if !r.questionsLive {
		caps := r.caps
		caps.Questions = false
		r.caps = caps
	}
	go r.loop()
	return r, nil
}

func launchArgv(command []string) []string {
	if len(command) == 0 {
		return []string{"codex", "app-server", "--listen", "stdio://"}
	}
	if len(command) == 1 {
		return append([]string{command[0]}, "app-server", "--listen", "stdio://")
	}
	return command
}

func commandBin(command []string) string {
	if len(command) == 0 {
		return "codex"
	}
	return command[0]
}

func parseVersion(out string) string {
	fields := strings.Fields(out)
	for i, f := range fields {
		if strings.Contains(f, ".") && (i == 0 || strings.Contains(strings.ToLower(fields[0]), "codex") || isDigits(f)) {
			return strings.Trim(f, "v")
		}
	}
	if len(fields) >= 2 {
		return strings.Trim(fields[len(fields)-1], "v")
	}
	return ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c != '.' && (c < '0' || c > '9') {
			return false
		}
	}
	return strings.Contains(s, ".")
}

func versionLess(got, min string) bool {
	gp := versionParts(got)
	mp := versionParts(min)
	for i := 0; i < len(gp) || i < len(mp); i++ {
		var g, m int
		if i < len(gp) {
			g = gp[i]
		}
		if i < len(mp) {
			m = mp[i]
		}
		if g < m {
			return true
		}
		if g > m {
			return false
		}
	}
	return false
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	raw := strings.Split(v, ".")
	out := make([]int, 0, len(raw))
	for _, p := range raw {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

func sessionsDir(host runtime.Host) string {
	env := host.BaseEnv()
	root := env["CODEX_HOME"]
	if root == "" {
		if home := env["HOME"]; home != "" {
			root = filepath.Join(home, ".codex")
		}
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, "sessions")
}

func listRollouts(root string, limit int) []string {
	if root == "" {
		return nil
	}
	var paths []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.Contains(d.Name(), "rollout-") && strings.HasSuffix(d.Name(), ".jsonl") {
			paths = append(paths, path)
			if len(paths) >= limit*4 && limit > 0 {
				return fs.SkipAll
			}
		}
		return nil
	})
	if limit > 0 && len(paths) > limit {
		paths = paths[len(paths)-limit:]
	}
	return paths
}

func findRollout(root, id string) string {
	if root == "" || id == "" {
		return ""
	}
	var found string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.Contains(d.Name(), id) && strings.HasSuffix(d.Name(), ".jsonl") {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// rollout files look like rollout-<timestamp>-<uuid>.jsonl. The timestamp also
// contains dashes, and the thread id is a UUID, so the id is the last UUID.
var rolloutUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func rolloutID(path string) string {
	matches := rolloutUUID.FindAllString(filepath.Base(path), -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

func sniffRollout(path string) (cwd, model string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	text := string(buf[:n])
	cwd = jsonStringField(text, "cwd")
	model = jsonStringField(text, "model")
	return cwd, model
}

func jsonStringField(text, key string) string {
	needle := `"` + key + `":"`
	i := strings.Index(text, needle)
	if i < 0 {
		return ""
	}
	rest := text[i+len(needle):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// storedState is the AdapterState blob required to resume event numbering.
type storedState struct {
	NextEventSeq  uint64   `json:"next_event_seq"`
	NextRPC       int      `json:"next_rpc"`
	PlanPending   bool     `json:"plan_pending"`
	Model         string   `json:"model,omitempty"`
	Effort        string   `json:"effort,omitempty"`
	QuestionsLive bool     `json:"questions_live"`
	ClosedIDs     []string `json:"closed_ids,omitempty"`
}
