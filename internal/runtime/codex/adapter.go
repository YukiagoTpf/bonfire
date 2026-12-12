package codex

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
		Env:  launcher.Env,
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

// ListSessions asks app-server thread/list over a short Host.Exec.
// If that process cannot be started, it falls back to rollout filenames
// under $CODEX_HOME/sessions. It never calls plugin/list.
func (a *Adapter) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	got, err := listSessionsExec(ctx, host, filter)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return listSessionsFiles(host, filter)
	}
	return got, nil
}

func listSessionsFiles(host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	paths := listRollouts(sessionsDir(hostEnv(host, nil)))
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	out := make([]runtime.NativeSession, 0, limit)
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
		cwd, model, title := sniffRollout(p)
		if filter.Cwd != "" && cwd != "" && filepath.Clean(cwd) != filepath.Clean(filter.Cwd) {
			continue
		}
		out = append(out, runtime.NativeSession{
			Ref:       runtime.SessionRef{Agent: runtime.KindCodex, NativeID: id},
			Title:     title,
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

// ReadHistory loads one page of thread/turns/list through Host.Exec.
// An empty thread id returns an empty batch. Rollout files are not a transcript.
func (a *Adapter) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	id := ref.NativeID
	if id == "" {
		id = historyID
	}
	if id == "" {
		return &runtime.HistoryBatch{}, nil
	}
	return readHistoryExec(ctx, host, id, afterCursor)
}

// Open starts app-server, completes initialize, and starts or resumes one persistent thread.
func (a *Adapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	if _, err := canonicalCollab(req.Options.CollaborationMode); err != nil {
		return nil, err
	}
	if err := validOpenApproval(req.Options.PermissionMode); err != nil {
		return nil, err
	}
	argv := launchArgv(req.Launcher.Command)
	if req.MCP != nil {
		argv = append(argv, mcpFlags(req.MCP.Servers)...)
	}
	spawn, err := host.Spawn(ctx, req.SessionKey, runtime.LaunchSpec{
		Argv: argv,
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

func mcpFlags(servers []runtime.MCPServer) []string {
	var flags []string
	for _, server := range servers {
		command, _ := json.Marshal(server.Command)
		args, _ := json.Marshal(append([]string{}, server.Args...))
		flags = append(flags, "-c", fmt.Sprintf("mcp_servers.%s={command=%s,args=%s,required=false}", server.Name, command, args))
	}
	return flags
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
	// Later off-frame checkpoints must not report LastSeq 0 and replay this prefix.
	r.lastFrame = state.LastSeq
	if len(state.AdapterState) > 0 {
		var st storedState
		if err := json.Unmarshal(state.AdapterState, &st); err == nil {
			r.restore(st)
		}
	}
	// Collaboration mode decides whether questions can be asked; the stored
	// approval and sandbox policies decide which modes can be selected.
	r.caps.Questions = r.questionsLive
	r.permCapsLocked()
	// The final checkpoint already covered StreamExit. Replaying that frame
	// would be skipped, and a fresh read loop would report CloseDetached.
	if r.exited {
		reason := r.closeReason
		if reason == "" {
			reason = runtime.CloseCrashed
		}
		r.emit(runtime.SessionClosedEvent{
			EventMeta: r.meta(""),
			Reason:    reason,
			ExitCode:  r.exitCode,
			Err:       r.exitErr,
		})
		r.stop()
		return r, nil
	}
	// Re-announce pending cards before the read loop so a restarted daemon
	// sees the same interaction ids and option handles.
	r.reopenInteractions()
	go r.loop()
	return r, nil
}

func (r *runner) restore(st storedState) {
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
	r.explicitCollab = st.ExplicitCollab
	if _, ok := granularObject(st.Granular); ok {
		r.granular = append(json.RawMessage(nil), st.Granular...)
	}
	for mode, obj := range st.Sandboxes {
		if mode != "" && json.Valid(obj) {
			r.sandboxes[mode] = append(json.RawMessage(nil), obj...)
		}
	}
	r.profile = st.Profile
	r.noSteerTurn = st.NoSteerTurn
	r.interruptTurn = st.InterruptTurn
	for _, id := range st.Settled {
		if id != "" && len(r.settledTools) < maxSettledTools {
			r.settledTools = append(r.settledTools, id)
		}
	}
	for id, u := range st.Usage {
		if id != "" {
			u := u
			r.turnUsage[id] = &u
		}
	}
	r.usageOrder = append([]string(nil), st.UsageOrder...)
	if s := st.Send; s != nil && s.RPCKey != "" {
		r.send = &userSend{
			in:     runtime.TurnInput{ClientMsgID: s.ClientID, Text: s.Text, FromTeam: s.FromTeam},
			turnID: s.TurnID, rpcKey: s.RPCKey, written: true,
		}
	}
	r.closing = st.Closing
	r.forced = st.Forced
	for _, s := range st.Mcp {
		if s.Name == "" {
			continue
		}
		if _, ok := r.mcpStatus[s.Name]; !ok {
			r.mcpOrder = append(r.mcpOrder, s.Name)
		}
		r.mcpStatus[s.Name] = s
	}
	r.exited = st.Exited
	r.closeReason = runtime.CloseReason(st.CloseReason)
	r.exitCode = st.ExitCode
	r.exitErr = st.ExitErr
	if st.PartialB64 != "" {
		if raw, err := base64.StdEncoding.DecodeString(st.PartialB64); err == nil {
			r.partial = raw
		}
	}
	for _, ix := range st.Interactions {
		if ix.ID == "" {
			continue
		}
		card := loadCard(ix.Card, ix.Text, ix.Payload)
		if card.ID == "" {
			card.ID = ix.ID
		}
		r.openIxs[ix.ID] = &openIx{
			id:         ix.ID,
			rpcID:      json.RawMessage(ix.RPCID),
			itemID:     ix.ItemID,
			approvalID: ix.ApprovalID,
			kind:       runtime.InteractionKind(ix.Kind),
			detail:     ix.Detail,
			turnID:     ix.TurnID,
			payload:    append(json.RawMessage(nil), ix.Payload...),
			card:       card,
		}
	}
	for _, m := range st.Steers {
		if m.ID != "" && len(r.steers) < maxStoredSteers {
			r.steers = append(r.steers, steerMsg{id: m.ID, clientID: m.ClientID, turnID: m.TurnID, text: m.Text, atts: m.Attachments})
		}
	}
	for _, tool := range st.Tools {
		if tool.ID != "" {
			r.addOpenToolLocked(tool.ID, tool.TurnID)
			open := r.openTools[tool.ID]
			open.patchPaths, open.deletedPath = tool.PatchPaths, tool.DeletedPath
			r.openTools[tool.ID] = open
		}
	}
	r.childThread, r.childTools = st.ChildThread, st.ChildTools
	for _, task := range st.Tasks {
		if task.TaskID != "" {
			r.bgTasks[task.TaskID] = task
		}
	}
}

// reopenInteractions re-sends each pending card with its original id so a
// restarted daemon can answer it. Native handles stay on the restored openIx.
func (r *runner) reopenInteractions() {
	r.mu.Lock()
	cards := make([]runtime.InteractionOpenedEvent, 0, len(r.openIxs))
	for _, ix := range r.openIxs {
		if ix.card.ID == "" {
			continue
		}
		cards = append(cards, ix.card)
	}
	r.mu.Unlock()
	for _, card := range cards {
		turnID := card.TurnID
		card.EventMeta = r.meta(turnID)
		r.emit(card)
	}
}

func launchArgv(command []string) []string {
	if len(command) == 0 {
		command = []string{"codex"}
	}
	for _, a := range command {
		if a == "app-server" {
			return append([]string{}, command...)
		}
	}
	out := append([]string{}, command...)
	return append(out, "app-server", "--listen", "stdio://")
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

func hostEnv(host runtime.Host, overlay map[string]string) map[string]string {
	base := host.BaseEnv()
	out := make(map[string]string, len(base)+len(overlay))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		out[k] = v
	}
	return out
}

func sessionsDir(env map[string]string) string {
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

func listRollouts(root string) []string {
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
		}
		return nil
	})
	return paths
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

func sniffRollout(path string) (cwd, model, title string) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	found := map[string]string{"cwd": "", "model": "", "preview": "", "title": ""}
	for sc.Scan() && (found["cwd"] == "" || found["model"] == "" || (found["preview"] == "" && found["title"] == "")) {
		var v any
		if json.Unmarshal(sc.Bytes(), &v) != nil {
			continue
		}
		walkJSON(v, found)
		if found["cwd"] != "" && found["model"] != "" && (found["preview"] != "" || found["title"] != "") {
			break
		}
		// One session_meta line is enough when it parsed.
		if found["cwd"] != "" || found["model"] != "" {
			break
		}
	}
	title = found["title"]
	if title == "" {
		title = found["preview"]
	}
	return found["cwd"], found["model"], title
}

func walkJSON(v any, found map[string]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if s, ok := val.(string); ok {
				if _, want := found[k]; want && found[k] == "" {
					found[k] = s
				}
			} else {
				walkJSON(val, found)
			}
		}
	case []any:
		for _, el := range t {
			walkJSON(el, found)
		}
	}
}

// storedState is everything Attach needs besides RunnerState's own fields.
type storedState struct {
	ChildThread    bool     `json:"child_thread,omitempty"`
	ChildTools     []string `json:"child_tools,omitempty"`
	NextEventSeq   uint64   `json:"next_event_seq"`
	NextRPC        int      `json:"next_rpc"`
	PlanPending    bool     `json:"plan_pending"`
	Model          string   `json:"model,omitempty"`
	Effort         string   `json:"effort,omitempty"`
	QuestionsLive  bool     `json:"questions_live"`
	ExplicitCollab string   `json:"explicit_collab,omitempty"`
	// Granular is the {"granular":{...}} approval policy the session reported.
	Granular json.RawMessage `json:"granular,omitempty"`
	// Sandboxes holds, per sandbox mode, the last policy the session reported.
	Sandboxes map[string]json.RawMessage `json:"sandboxes,omitempty"`
	// Profile is the active user-defined permissions profile, if any.
	Profile string `json:"profile,omitempty"`
	// NoSteerTurn is the active compaction turn, which takes no steer.
	NoSteerTurn string `json:"no_steer_turn,omitempty"`
	// InterruptTurn is the turn the user interrupted.
	InterruptTurn string `json:"interrupt_turn,omitempty"`
	// Send is the user's turn/start written and not yet claimed.
	Send *storedSend `json:"send,omitempty"`
	// Settled are tools completed at turn end before Codex completed them.
	Settled []string `json:"settled,omitempty"`
	// Usage is token usage of turns not yet ended.
	Usage map[string]runtime.TurnUsage `json:"usage,omitempty"`
	// UsageOrder is turn ids in Usage, oldest first. The snapshot keeps the newest.
	UsageOrder   []string                  `json:"usage_order,omitempty"`
	Closing      bool                      `json:"closing,omitempty"`
	Forced       bool                      `json:"forced,omitempty"`
	PartialB64   string                    `json:"partial_b64,omitempty"`
	Exited       bool                      `json:"exited,omitempty"`
	CloseReason  string                    `json:"close_reason,omitempty"`
	ExitCode     int                       `json:"exit_code,omitempty"`
	ExitErr      string                    `json:"exit_err,omitempty"`
	Interactions []storedIx                `json:"interactions,omitempty"`
	Steers       []storedSteer             `json:"steers,omitempty"`
	Tools        []storedTool              `json:"tools,omitempty"`
	Tasks        []runtime.BackgroundTask  `json:"tasks,omitempty"`
	Mcp          []runtime.McpServerStatus `json:"mcp,omitempty"`
}

type storedIx struct {
	ID         string                         `json:"id"`
	RPCID      string                         `json:"rpc_id"`
	ItemID     string                         `json:"item_id"`
	ApprovalID string                         `json:"approval_id,omitempty"`
	Kind       string                         `json:"kind"`
	Detail     string                         `json:"detail"`
	TurnID     string                         `json:"turn_id"`
	Payload    json.RawMessage                `json:"payload,omitempty"`
	Card       runtime.InteractionOpenedEvent `json:"card"`
	Text       storedCardText                 `json:"text,omitempty"`
}

// storedCardText records which card text fields storeCard dropped because
// they repeat another stored field.
type storedCardText struct {
	InputIsPayload bool `json:"input_is_payload,omitempty"`
	SummaryIsInput bool `json:"summary_is_input,omitempty"`
}

// storedSend is the user's turn/start written and not yet claimed. Its turn,
// when it comes after Attach, is still the user's, with the ClientMsgID that
// tells RuntimeEnv the message went out. The prompt is cut.
type storedSend struct {
	RPCKey   string `json:"rpc_key"`
	TurnID   string `json:"turn_id,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Text     string `json:"text,omitempty"`
	FromTeam bool   `json:"from_team,omitempty"`
}

// storedSteer is a steer accepted and not yet read. Its text (cut and marked
// when long) and attachments are kept so a hand-back after Attach carries them.
type storedSteer struct {
	ID          string               `json:"id"`
	ClientID    string               `json:"client_id,omitempty"`
	TurnID      string               `json:"turn_id,omitempty"`
	Text        string               `json:"text,omitempty"`
	Attachments []runtime.Attachment `json:"attachments,omitempty"`
}

type storedTool struct {
	ID          string `json:"id"`
	TurnID      string `json:"turn_id,omitempty"`
	PatchPaths  string `json:"patch_paths,omitempty"`
	DeletedPath string `json:"deleted_path,omitempty"`
}
