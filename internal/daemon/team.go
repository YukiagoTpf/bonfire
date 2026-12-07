package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/integrations/team"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Agent teams on this machine (docs/architecture.md §5.8): `bonfire team`
// requests from agents go to the hub, and the hub's StartSession with a
// role is held to the local [team] limits.

// TeamConfig is the [team] table of config.toml. The hub cannot loosen it.
type TeamConfig struct {
	// No teams here: `bonfire team` fails and the hub cannot start a
	// keeper, leader or worker on this machine.
	Disable bool `toml:"disable"`
	// Workers running at once on this machine; 0: 6.
	MaxWorkers int `toml:"max_workers"`
	// Workers running at once under one leader; 0: 4.
	MaxWorkersPerLeader int `toml:"max_workers_per_leader"`
	// Leaders and workers started here per day; 0: no limit (max_workers
	// and max_workers_per_leader keep a team from running away).
	MaxSpawnsPerDay int `toml:"max_spawns_per_day"`
	// Let a worker start workers of its own (one more level).
	AllowWorkerSpawn bool `toml:"allow_worker_spawn"`
	// Start keepers, leaders and workers in the permission mode they come
	// with; false: in the one of their agent that asks nothing
	// (teamPermissionMode).
	AskPermissions bool `toml:"ask_permissions"`
}

func (t TeamConfig) maxWorkers() int          { return orDefault(t.MaxWorkers, 6) }
func (t TeamConfig) maxWorkersPerLeader() int { return orDefault(t.MaxWorkersPerLeader, 4) }
func (t TeamConfig) maxSpawnsPerDay() int     { return max(t.MaxSpawnsPerDay, 0) }

func orDefault(n, def int) int {
	if n > 0 {
		return n
	}
	return def
}

// TeamLocalRequest is `bonfire team …` on the daemon socket
// (docs/protocol.md §12.4). Op is a TeamRequest in protojson, of which
// only the op is used.
type TeamLocalRequest struct {
	Kind         string          `json:"kind"`
	Launch       string          `json:"launch,omitempty"`
	Pane         string          `json:"pane,omitempty"`
	EnvID        string          `json:"env_id,omitempty"`
	SessionID    string          `json:"session_id,omitempty"`
	SessionToken string          `json:"session_token,omitempty"`
	Op           json.RawMessage `json:"op"`
}

// TeamLocalResponse carries the hub's TeamReply in protojson, or an error.
type TeamLocalResponse struct {
	Reply     json.RawMessage `json:"reply,omitempty"`
	Error     string          `json:"error,omitempty"`
	ErrorCode string          `json:"error_code,omitempty"`
	InFlight  bool            `json:"in_flight,omitempty"`
}

const (
	// The hub holds a wait at most this long (docs/protocol.md §11.12).
	teamWaitMax = 600 * time.Second
	teamFile    = "team.json"
)

// teamPane is a pane Bonfire started a keeper, leader or worker in.
type teamPane struct {
	Role      string `json:"role"` // keeper, leader, worker
	Workspace string `json:"workspace,omitempty"`
	Tab       string `json:"tab,omitempty"`
	// The pane of the session that started it (workers).
	Parent string `json:"parent,omitempty"`
	Seq    int    `json:"seq"`
}

// teamState is what the daemon keeps about teams, in ~/.bonfire/team.json:
// which launch token is in which pane, the team panes, and today's spawns.
type teamState struct {
	mu   sync.Mutex
	path string

	Launches map[string]string   `json:"launches"` // BONFIRE_LAUNCH -> pane
	Panes    map[string]teamPane `json:"panes"`
	Day      string              `json:"day,omitempty"`
	Spawns   int                 `json:"spawns,omitempty"`
	Seq      int                 `json:"seq,omitempty"`

	// When each entry was written, by started's count, so that a snapshot
	// taken before a spawn does not forget the pane it opened; in memory
	// only: what is loaded is older than any snapshot to come.
	writes int
	wrote  map[string]int // pane -> writes
}

func loadTeamState(path string) *teamState {
	t := &teamState{path: path}
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, t)
	}
	if t.Launches == nil {
		t.Launches = map[string]string{}
	}
	if t.Panes == nil {
		t.Panes = map[string]teamPane{}
	}
	t.wrote = map[string]int{}
	return t
}

func (t *teamState) saveLocked() {
	if t.path == "" {
		return
	}
	if b, err := json.Marshal(t); err == nil {
		os.WriteFile(t.path, b, 0o600)
	}
}

func (t *teamState) launchPane(token string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Launches[token]
}

// knownLaunch tells whether this daemon started an agent with the token.
func (a *Actions) knownLaunch(token string) bool {
	return token != "" && a.team.launchPane(token) != ""
}

func (t *teamState) pane(id string) (teamPane, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.Panes[id]
	return p, ok
}

// started records a launch, and the pane if it is a team member.
func (t *teamState) started(token, paneID string, p *teamPane) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.writes++
	t.wrote[paneID] = t.writes
	if token != "" {
		t.Launches[token] = paneID
	}
	if p != nil {
		t.Seq++
		p.Seq = t.Seq
		t.Panes[paneID] = *p
	}
	t.saveLocked()
}

// place is the team place the daemon gave a pane, for its session's
// report (DaemonSession.team_role, team_parent_pane): the role, and the
// pane of the session above it; none for a pane the team did not open.
func (t *teamState) place(paneID string) (pb.SessionRole, string) {
	p, ok := t.pane(paneID)
	if !ok {
		return pb.SessionRole_SESSION_ROLE_UNSPECIFIED, ""
	}
	return roleOf(p.Role), p.Parent
}

// mark is a point to prune as of: take it before the snapshot.
func (t *teamState) mark() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.writes
}

// prune forgets panes herdr no longer has, of those written by the mark;
// panes opened since may be missing from the snapshot.
func (t *teamState) prune(mark int, live func(paneID string) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	gone := func(paneID string) bool { return t.wrote[paneID] <= mark && !live(paneID) }
	changed := false
	for tok, p := range t.Launches {
		if gone(p) {
			delete(t.Launches, tok)
			changed = true
		}
	}
	for id := range t.Panes {
		if gone(id) {
			delete(t.Panes, id)
			changed = true
		}
	}
	for id := range t.wrote {
		if gone(id) {
			delete(t.wrote, id)
		}
	}
	if changed {
		t.saveLocked()
	}
}

func (t *teamState) forget(paneID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.Panes, paneID)
	t.saveLocked()
}

// spawn counts one leader or worker today; it fails past the day's limit,
// if there is one (limit > 0).
func (t *teamState) spawn(now time.Time, limit int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	day := now.Format("2006-01-02")
	if t.Day != day {
		t.Day, t.Spawns = day, 0
	}
	if limit > 0 && t.Spawns >= limit {
		return protocol.Errorf(protocol.CodeForbidden, "this machine started %d team agents today, its limit ([team] max_spawns_per_day)", t.Spawns)
	}
	t.Spawns++
	t.saveLocked()
	return nil
}

// roleName is the role as team.json and logs write it.
func roleName(r pb.SessionRole) string {
	switch r {
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		return "keeper"
	case pb.SessionRole_SESSION_ROLE_LEADER:
		return "leader"
	case pb.SessionRole_SESSION_ROLE_WORKER:
		return "worker"
	}
	return ""
}

// roleOf reads a role as team.json writes it.
func roleOf(name string) pb.SessionRole {
	switch name {
	case "keeper":
		return pb.SessionRole_SESSION_ROLE_KEEPER
	case "leader":
		return pb.SessionRole_SESSION_ROLE_LEADER
	case "worker":
		return pb.SessionRole_SESSION_ROLE_WORKER
	}
	return pb.SessionRole_SESSION_ROLE_UNSPECIFIED
}

// teamGuide selects the optional role prompt from integrations/team.
func teamGuide(r pb.SessionRole) string {
	switch r {
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		return team.Keeper
	case pb.SessionRole_SESSION_ROLE_LEADER:
		return team.Leader
	case pb.SessionRole_SESSION_ROLE_FIRE_KEEPER:
		return team.FireKeeper
	}
	return ""
}

// withGuide puts the guide before the first message, for agents that take
// no extra system prompt (Codex, Pi).
func withGuide(guide, prompt string) string {
	if guide == "" {
		return prompt
	}
	if prompt == "" {
		return guide
	}
	return guide + "\n\n---\n\n" + prompt
}

// firstText is the first message a new session gets: for an agent that
// took no system prompt, the guide goes before it, in a new conversation
// only; a resumed one has the guide in it already.
func firstText(guide, prompt string, tookSystemPrompt, resumed bool) string {
	if tookSystemPrompt || resumed {
		return prompt
	}
	return withGuide(guide, prompt)
}

// teamPermissionMode is the permission mode a session starts in: for a
// keeper, leader or worker, the one of its agent that asks nothing, unless
// [team] ask_permissions (docs/architecture.md §5.8); Pi asks nothing
// anyway. Cards would hold the team up as they go up it.
func (t TeamConfig) teamPermissionMode(role pb.SessionRole, agent, mode string) string {
	if role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED || t.AskPermissions {
		return mode
	}
	switch agent {
	case "claude":
		return "bypassPermissions"
	case "codex":
		return "never:danger-full-access"
	}
	return mode
}

// checkTeam holds a StartSession with a role to the [team] limits; it
// counts the spawn when it passes. A member resumed is one the user brings
// back, not a new one: no limits, no count.
func (a *Actions) checkTeam(ctx context.Context, m *pb.StartSession) error {
	role := m.GetRole()
	if role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		return nil
	}
	tc := a.cfg.Team
	if tc.Disable {
		return protocol.Errorf(protocol.CodeForbidden, "agent teams are off on this machine ([team] disable)")
	}
	if role == pb.SessionRole_SESSION_ROLE_KEEPER || m.GetResumeAgentSessionId() != "" {
		return nil
	}
	mark := a.team.mark()
	snap, err := a.env.host.Snapshot(ctx)
	if err != nil {
		return err
	}
	panes := map[string]bool{}
	for _, p := range snap.Panes {
		panes[p.PaneID] = true
	}
	a.team.prune(mark, func(id string) bool { return panes[id] })
	if role == pb.SessionRole_SESSION_ROLE_WORKER {
		parent := m.GetParentPaneId()
		if parent == "" || !panes[parent] {
			return protocol.Errorf(protocol.CodeInvalid, "a worker needs its leader's pane, and pane %q is not here", parent)
		}
		if p, ok := a.team.pane(parent); ok && p.Role == "worker" && !tc.AllowWorkerSpawn {
			return protocol.Errorf(protocol.CodeForbidden, "workers cannot start workers on this machine ([team] allow_worker_spawn)")
		}
		all, under := 0, 0
		a.team.mu.Lock()
		for _, p := range a.team.Panes {
			if p.Role == "worker" {
				all++
				if p.Parent == parent {
					under++
				}
			}
		}
		a.team.mu.Unlock()
		if all >= tc.maxWorkers() {
			return protocol.Errorf(protocol.CodeForbidden, "%d workers are running on this machine, its limit ([team] max_workers)", all)
		}
		if under >= tc.maxWorkersPerLeader() {
			return protocol.Errorf(protocol.CodeForbidden, "this leader has %d workers running, the limit ([team] max_workers_per_leader)", under)
		}
	}
	return a.team.spawn(time.Now(), tc.maxSpawnsPerDay())
}

// teamCaller finds the session running `bonfire team`: by its launch
// token, else by its herdr pane.
func (a *Actions) teamCaller(launch, pane string) string {
	if launch != "" {
		if p := a.team.launchPane(launch); p != "" {
			if sid := a.env.sessionInPane(p); sid != "" {
				return sid
			}
		}
	}
	if pane != "" {
		return a.env.sessionInPane(pane)
	}
	return ""
}

// Team carries out `bonfire team …`: the hub does the work, as the session
// that asked.
func (a *Actions) Team(ctx context.Context, req TeamLocalRequest) TeamLocalResponse {
	fail := func(msg string) TeamLocalResponse { return TeamLocalResponse{Error: msg} }
	if a.cfg.Team.Disable {
		return fail("agent teams are off on this machine ([team] disable in the bonfire config)")
	}
	var tr pb.TeamRequest
	if err := protojson.Unmarshal(req.Op, &tr); err != nil || tr.Op == nil {
		return fail("bad team request")
	}
	if tr.GetLedger() != nil && req.SessionToken == "" {
		return fail("ledger commands require a session token")
	}
	envID, sid := "", ""
	if req.SessionToken != "" {
		if caller := a.getRuntimeCaller(); caller != nil {
			if re, rs, ok := caller(req.SessionToken); ok {
				envID, sid = re, rs
			}
		}
		if sid == "" {
			return fail("bonfire team: invalid session token")
		}
	} else {
		sid = a.teamCaller(req.Launch, req.Pane)
		envID = a.env.ID
	}
	if sid == "" {
		return fail("bonfire team works only from an agent session that Bonfire knows")
	}
	tr.EnvId, tr.SessionId = envID, sid
	caller := a.env.hubCaller()
	if caller == nil {
		return fail("not connected to the hub")
	}
	cctx, cancel := context.WithTimeout(ctx, callTimeout+TeamWaitFor(&tr))
	defer cancel()
	resp, err := caller.Call(cctx, &pb.Envelope{Body: &pb.Envelope_TeamRequest{TeamRequest: &tr}})
	if err != nil {
		var pe *protocol.Error
		if errors.As(err, &pe) {
			msg := pe.Msg.GetMessage()
			if msg == "" {
				msg = pe.Error()
			}
			return TeamLocalResponse{Error: msg, ErrorCode: pe.Code()}
		}
		return fail(err.Error())
	}
	reply := resp.GetTeamReply()
	if reply == nil {
		return fail("unexpected reply from the hub")
	}
	b, err := protojson.Marshal(reply)
	if err != nil {
		return fail(err.Error())
	}
	return TeamLocalResponse{Reply: b}
}

// hubCaller sends requests to the hub; connections to the hub (and to a
// parent daemon, for WSL) are.
type hubCaller interface {
	Call(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error)
}

func (e *Env) hubCaller() hubCaller {
	e.mu.Lock()
	up := e.uplink
	e.mu.Unlock()
	c, _ := up.(hubCaller)
	return c
}

func (u *connUplink) Call(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetHubPluginAgentCall() != nil && !u.hubPlugins {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "hub plugin tools are unavailable")
	}
	if req.GetRestoreDraft() != nil && !u.restoreDraft {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "draft restore is unavailable")
	}
	return u.conn.Call(ctx, req)
}

// forwardTeam passes a WSL environment's team request on to the hub.
func (r *remoteEnv) forwardTeam(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if r.plugin != nil || !r.owns(req.GetTeamRequest().GetEnvId()) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "team requests only for the environment's own sessions")
	}
	c, _ := r.w.uplink().(hubCaller)
	if c == nil {
		return nil, protocol.Errorf(protocol.CodeDisconnected, "not connected to the hub")
	}
	return c.Call(ctx, req)
}

// Team asks the daemon at socketPath for `bonfire team`; wait is how long
// the hub may take.
func Team(socketPath string, req TeamLocalRequest, wait time.Duration) (*TeamLocalResponse, error) {
	req.Kind = "team"
	return callLocalAgent(socketPath, req, wait)
}

func CallPluginTool(socketPath string, req TeamLocalRequest) (*TeamLocalResponse, error) {
	req.Kind = "plugin_tool"
	return callLocalAgent(socketPath, req, protocol.HubPluginApprovalWait+protocol.HubPluginCallTimeout)
}

func callLocalAgent(socketPath string, req TeamLocalRequest, wait time.Duration) (*TeamLocalResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	c, err := dialLocal(ctx, socketPath)
	cancel()
	if err != nil {
		return nil, errors.New("the bonfire daemon is not running")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(wait + 2*callTimeout))
	if err := writeJSON(c, req); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp TeamLocalResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// TeamWaitFor is how long a team request may take at the hub.
func TeamWaitFor(op *pb.TeamRequest) time.Duration {
	if w := op.GetWait(); w != nil {
		d := time.Duration(w.GetTimeoutS()) * time.Second
		if d <= 0 || d > teamWaitMax {
			d = teamWaitMax
		}
		return d
	}
	return 0
}

// shortTitle keeps a task title to n characters.
func shortTitle(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
