package daemon

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// layoutHerdr is a fake herdr that keeps workspaces, tabs and each tab's
// split tree, the way herdr does for team layouts.
type layoutHerdr struct {
	*fakeHost
	trees  map[string]*herdr.LayoutNode // by tab
	nextWS int
	nextP  int
	ratios []string // "tab path ratio" of layout.set_split_ratio
}

func newLayoutHerdr() *layoutHerdr {
	h := &layoutHerdr{fakeHost: newFakeHost(), trees: map[string]*herdr.LayoutNode{}, nextWS: 2, nextP: 2}
	h.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1", WorkspaceID: "w1", Number: 1, Label: "mine"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "claude",
			AgentStatus: herdr.StatusIdle, Cwd: "/home/me/proj"}},
	}
	h.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude", Argv: []string{"claude"}}}}
	h.trees["w1:t1"] = &herdr.LayoutNode{Type: "pane", PaneID: "w1:p1"}
	return h
}

// The caller holds h.mu.
func (h *layoutHerdr) addTabLocked(wsID, label string) (herdr.Tab, herdr.Pane) {
	n := 0
	for _, t := range h.snap.Tabs {
		if t.WorkspaceID == wsID {
			n++
		}
	}
	tab := herdr.Tab{TabID: fmt.Sprintf("%s:t%d", wsID, 100+len(h.snap.Tabs)), WorkspaceID: wsID, Number: n + 1, Label: label}
	if label == "" {
		tab.Label = fmt.Sprint(n + 1)
	}
	p := h.addPaneLocked(wsID, tab.TabID)
	h.snap.Tabs = append(h.snap.Tabs, tab)
	h.trees[tab.TabID] = &herdr.LayoutNode{Type: "pane", PaneID: p.PaneID}
	h.relayoutLocked()
	return tab, p
}

func (h *layoutHerdr) addPaneLocked(wsID, tabID string) herdr.Pane {
	p := herdr.Pane{PaneID: fmt.Sprintf("%s:p%d", wsID, h.nextP), WorkspaceID: wsID, TabID: tabID}
	h.nextP++
	h.snap.Panes = append(h.snap.Panes, p)
	return p
}

func (h *layoutHerdr) WorkspaceCreate(_ context.Context, p herdr.WorkspaceCreate) (*herdr.Created, error) {
	h.record("workspace " + p.Label)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lastEnv = p.Env
	ws := herdr.Workspace{WorkspaceID: fmt.Sprintf("w%d", h.nextWS), Label: p.Label}
	h.nextWS++
	h.snap.Workspaces = append(h.snap.Workspaces, ws)
	tab, pane := h.addTabLocked(ws.WorkspaceID, "")
	return &herdr.Created{Workspace: &ws, Tab: tab, RootPane: pane}, nil
}

func (h *layoutHerdr) TabCreate(_ context.Context, p herdr.TabCreate) (*herdr.Created, error) {
	h.record("tab " + p.WorkspaceID + " " + p.Label)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lastEnv = p.Env
	tab, pane := h.addTabLocked(p.WorkspaceID, p.Label)
	return &herdr.Created{Tab: tab, RootPane: pane}, nil
}

func (h *layoutHerdr) PaneSplit(_ context.Context, p herdr.PaneSplit) (*herdr.Pane, error) {
	h.record("split " + p.TargetPaneID + " " + p.Direction)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lastEnv = p.Env
	var target *herdr.Pane
	for i := range h.snap.Panes {
		if h.snap.Panes[i].PaneID == p.TargetPaneID {
			target = &h.snap.Panes[i]
		}
	}
	if target == nil {
		return nil, &herdr.Error{Code: "pane_not_found"}
	}
	tabID, wsID := target.TabID, target.WorkspaceID
	np := h.addPaneLocked(wsID, tabID)
	leaf := findLeaf(h.trees[tabID], p.TargetPaneID)
	old := *leaf
	*leaf = herdr.LayoutNode{Type: "split", Direction: p.Direction, Ratio: 0.5, First: &old, Second: &herdr.LayoutNode{Type: "pane", PaneID: np.PaneID}}
	h.relayoutLocked()
	return &np, nil
}

func findLeaf(n *herdr.LayoutNode, pane string) *herdr.LayoutNode {
	if n == nil {
		return nil
	}
	if n.Type == "pane" {
		if n.PaneID == pane {
			return n
		}
		return nil
	}
	if l := findLeaf(n.First, pane); l != nil {
		return l
	}
	return findLeaf(n.Second, pane)
}

// removeLeaf takes a pane out of a tree; its sibling takes the split's
// place. It returns the new root.
func removeLeaf(n *herdr.LayoutNode, pane string) *herdr.LayoutNode {
	if n == nil || n.Type == "pane" && n.PaneID == pane {
		return nil
	}
	if n.Type != "split" {
		return n
	}
	f, s := removeLeaf(n.First, pane), removeLeaf(n.Second, pane)
	switch {
	case f == nil:
		return s
	case s == nil:
		return f
	}
	n.First, n.Second = f, s
	return n
}

func (h *layoutHerdr) PaneClose(_ context.Context, pane string) error {
	h.record("close " + pane)
	h.mu.Lock()
	defer h.mu.Unlock()
	for tab, t := range h.trees {
		if findLeaf(t, pane) != nil {
			if h.trees[tab] = removeLeaf(t, pane); h.trees[tab] == nil {
				delete(h.trees, tab)
				h.snap.Tabs = slices.DeleteFunc(h.snap.Tabs, func(x herdr.Tab) bool { return x.TabID == tab })
			}
		}
	}
	h.snap.Panes = slices.DeleteFunc(h.snap.Panes, func(p herdr.Pane) bool { return p.PaneID == pane })
	h.relayoutLocked()
	return nil
}

func (h *layoutHerdr) PaneRename(_ context.Context, pane, label string) error {
	h.record("rename " + pane + " " + label)
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.snap.Panes {
		if h.snap.Panes[i].PaneID == pane {
			h.snap.Panes[i].Label = label
		}
	}
	return nil
}

func (h *layoutHerdr) TabRename(_ context.Context, tab, label string) error {
	h.record("tabname " + tab + " " + label)
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.snap.Tabs {
		if h.snap.Tabs[i].TabID == tab {
			h.snap.Tabs[i].Label = label
		}
	}
	return nil
}

func (h *layoutHerdr) TabMove(_ context.Context, tab string, index int) error {
	h.record(fmt.Sprintf("move %s %d", tab, index))
	h.mu.Lock()
	defer h.mu.Unlock()
	var ws string
	for _, t := range h.snap.Tabs {
		if t.TabID == tab {
			ws = t.WorkspaceID
		}
	}
	tabs := workspaceTabs(&h.snap, ws)
	i := slices.IndexFunc(tabs, func(t herdr.Tab) bool { return t.TabID == tab })
	moved := tabs[i]
	tabs = slices.Insert(slices.Delete(tabs, i, i+1), index, moved)
	for n, t := range tabs {
		for j := range h.snap.Tabs {
			if h.snap.Tabs[j].TabID == t.TabID {
				h.snap.Tabs[j].Number = n + 1
			}
		}
	}
	return nil
}

func (h *layoutHerdr) TabClose(_ context.Context, tab string) error {
	h.record("tabclose " + tab)
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.trees, tab)
	h.snap.Tabs = slices.DeleteFunc(h.snap.Tabs, func(t herdr.Tab) bool { return t.TabID == tab })
	h.snap.Panes = slices.DeleteFunc(h.snap.Panes, func(p herdr.Pane) bool { return p.TabID == tab })
	h.relayoutLocked()
	return nil
}

func cloneNode(n *herdr.LayoutNode) *herdr.LayoutNode {
	if n == nil {
		return nil
	}
	c := *n
	c.First, c.Second = cloneNode(n.First), cloneNode(n.Second)
	return &c
}

func (h *layoutHerdr) LayoutExport(_ context.Context, tab string) (*herdr.LayoutTree, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return &herdr.LayoutTree{TabID: tab, Root: cloneNode(h.trees[tab])}, nil
}

func (h *layoutHerdr) LayoutSetSplitRatio(_ context.Context, tab string, path []bool, ratio float64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.trees[tab]
	for _, second := range path {
		if second {
			n = n.Second
		} else {
			n = n.First
		}
	}
	n.Ratio = ratio
	h.ratios = append(h.ratios, fmt.Sprintf("%s %v %.2f", tab, path, ratio))
	h.relayoutLocked()
	return nil
}

// relayoutLocked works out the panes' rectangles in a 200x50 tab.
func (h *layoutHerdr) relayoutLocked() {
	h.snap.Layouts = nil
	for tab, t := range h.trees {
		l := herdr.Layout{TabID: tab}
		var place func(n *herdr.LayoutNode, r herdr.Rect)
		place = func(n *herdr.LayoutNode, r herdr.Rect) {
			if n.Type == "pane" {
				l.Panes = append(l.Panes, herdr.LayoutPane{PaneID: n.PaneID, Rect: r})
				return
			}
			a, b := r, r
			if n.Direction == herdr.SplitRight {
				a.Width = int(float64(r.Width) * n.Ratio)
				b.X, b.Width = r.X+a.Width, r.Width-a.Width
			} else {
				a.Height = int(float64(r.Height) * n.Ratio)
				b.Y, b.Height = r.Y+a.Height, r.Height-a.Height
			}
			place(n.First, a)
			place(n.Second, b)
		}
		place(t, herdr.Rect{Width: 200, Height: 50})
		h.snap.Layouts = append(h.snap.Layouts, l)
	}
}

func (h *layoutHerdr) tree(tab string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return treeString(h.trees[tab])
}

func (h *layoutHerdr) rect(pane string) herdr.Rect {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, l := range h.snap.Layouts {
		for _, p := range l.Panes {
			if p.PaneID == pane {
				return p.Rect
			}
		}
	}
	return herdr.Rect{}
}

func (h *layoutHerdr) tabOrder(ws string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, t := range workspaceTabs(&h.snap, ws) {
		out = append(out, t.Label)
	}
	return out
}

func treeString(n *herdr.LayoutNode) string {
	if n == nil {
		return "-"
	}
	if n.Type == "pane" {
		return n.PaneID
	}
	d := "|"
	if n.Direction == herdr.SplitDown {
		d = "/"
	}
	return fmt.Sprintf("(%s %s%.2f %s)", treeString(n.First), d, n.Ratio, treeString(n.Second))
}

type teamRig struct {
	host *layoutHerdr
	env  *Env
	act  *Actions
	cfg  *Config
	ctx  context.Context
	// Claude's config directory the environment reads, and the daemon's
	// state directory.
	claudeDir, stateDir string
}

func newTeamRig(t *testing.T) *teamRig {
	t.Helper()
	cfgDir, _, _ := claudeSetup(t, 0)
	host := newLayoutHerdr()
	env := NewEnv("native", host, []agent.Adapter{&claude.Adapter{ConfigDir: cfgDir}}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go env.Run(ctx)
	waitFor(t, "session tracked", func() bool { return env.statusOfSession("claude:s1") != "" })
	cfg := &Config{Launchers: DefaultLaunchers()}
	stateDir := t.TempDir()
	act := NewActions(env, cfg, []agent.Adapter{&claude.Adapter{ConfigDir: t.TempDir()}}, stateDir, `'/opt/bonfire' hook`, nil)
	return &teamRig{host: host, env: env, act: act, cfg: cfg, ctx: ctx, claudeDir: cfgDir, stateDir: stateDir}
}

func (r *teamRig) start(t *testing.T, m *pb.StartSession) (*pb.SessionSummary, error) {
	t.Helper()
	m.EnvId = "native"
	if m.Launcher == "" {
		m.Launcher = "claude"
	}
	if m.Cwd == "" {
		m.Cwd = "/home/me/proj"
	}
	return r.act.StartSession(r.ctx, m)
}

func (r *teamRig) mustStart(t *testing.T, m *pb.StartSession) string {
	t.Helper()
	sum, err := r.start(t, m)
	if err != nil {
		t.Fatal(err)
	}
	return sum.PaneId
}

func lastTyped(log []string) string {
	for i := len(log) - 1; i >= 0; i-- {
		if strings.HasPrefix(log[i], "input ") {
			return log[i]
		}
	}
	return ""
}

func TestTeamLayout(t *testing.T) {
	r := newTeamRig(t)
	keeper := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER})
	if typed := lastTyped(r.host.sentLog()); !strings.Contains(typed, "--append-system-prompt") || !strings.Contains(typed, "Keeper") {
		t.Fatalf("keeper's command has no guide: %q", typed)
	}
	if got := r.host.tabOrder("w1"); !slices.Equal(got, []string{"Keeper", "mine"}) {
		t.Fatalf("tabs after the keeper: %v", got)
	}
	leader := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "parser rewrite now"})
	if got := r.host.tabOrder("w1"); !slices.Equal(got, []string{"Keeper", "parser rewri", "mine"}) {
		t.Fatalf("tabs after the leader: %v", got)
	}
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "docs"})
	if got := r.host.tabOrder("w1"); !slices.Equal(got, []string{"Keeper", "parser rewri", "docs", "mine"}) {
		t.Fatalf("tabs after two leaders: %v", got)
	}
	_ = keeper

	r.cfg.Team.MaxWorkersPerLeader = 8
	var workers []string
	for i := range 5 {
		workers = append(workers, r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: leader, TaskTitle: fmt.Sprintf("part %d", i+1)}))
	}
	if typed := lastTyped(r.host.sentLog()); strings.Contains(typed, "You are a Leader") {
		t.Fatalf("workers get no team guide: %q", typed)
	}
	tab := r.host.tabOf(leader)
	// Leader left half; four workers stacked on the right, the fifth beside
	// the first.
	lr := r.host.rect(leader)
	if lr.Width != 100 || lr.Height != 50 {
		t.Fatalf("leader %+v, tree %s", lr, r.host.tree(tab))
	}
	for i, w := range workers[1:4] {
		if got := r.host.rect(w); got.X != 100 || got.Width != 100 || got.Height < 12 || got.Height > 13 {
			t.Fatalf("worker %d %+v, tree %s", i+2, got, r.host.tree(tab))
		}
	}
	if a, b := r.host.rect(workers[0]), r.host.rect(workers[4]); a.Width != 50 || b.Width != 50 || a.Y != b.Y {
		t.Fatalf("fifth worker beside the first: %+v %+v, tree %s", a, b, r.host.tree(tab))
	}
	if n := countPrefix(r.host.sentLog(), "rename "+workers[2]+" part 3"); n != 1 {
		t.Fatalf("worker pane titles: %v", r.host.sentLog())
	}

	// A worker's pane closes: the others share the column again.
	r.host.PaneClose(r.ctx, workers[2])
	r.act.tidyAfterEnd(r.ctx, workers[2], teamPane{Role: "worker", Tab: tab})
	for _, w := range []string{workers[1], workers[3]} {
		if got := r.host.rect(w); got.Height < 16 || got.Height > 17 {
			t.Fatalf("after a worker left %s %+v, tree %s", w, got, r.host.tree(tab))
		}
	}
	// The leader ends: its tab goes, workers and all.
	r.host.PaneClose(r.ctx, leader)
	r.act.tidyAfterEnd(r.ctx, leader, teamPane{Role: "leader", Tab: tab})
	if got := r.host.tabOrder("w1"); !slices.Equal(got, []string{"Keeper", "docs", "mine"}) {
		t.Fatalf("tabs after the leader ended: %v", got)
	}
}

func (h *layoutHerdr) tabOf(pane string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.snap.Panes {
		if p.PaneID == pane {
			return p.TabID
		}
	}
	return ""
}

func TestTeamLayoutNewWorkspace(t *testing.T) {
	r := newTeamRig(t)
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER, Cwd: "/home/me/other"})
	if got := r.host.tabOrder("w2"); !slices.Equal(got, []string{"Keeper"}) {
		t.Fatalf("new project workspace: %v (%v)", got, r.host.sentLog())
	}
	if countPrefix(r.host.sentLog(), "workspace other") != 1 {
		t.Fatalf("workspace named after the project: %v", r.host.sentLog())
	}
}

func TestTeamLimits(t *testing.T) {
	r := newTeamRig(t)
	leader := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a"})
	r.cfg.Team.MaxWorkersPerLeader = 2
	worker := pb.SessionRole_SESSION_ROLE_WORKER
	w1 := r.mustStart(t, &pb.StartSession{Role: worker, ParentPaneId: leader})
	r.mustStart(t, &pb.StartSession{Role: worker, ParentPaneId: leader})
	if _, err := r.start(t, &pb.StartSession{Role: worker, ParentPaneId: leader}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("third worker of a leader: %v", err)
	}
	r.cfg.Team.MaxWorkersPerLeader = 0
	if _, err := r.start(t, &pb.StartSession{Role: worker, ParentPaneId: w1}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("a worker's worker: %v", err)
	}
	r.cfg.Team.AllowWorkerSpawn = true
	r.mustStart(t, &pb.StartSession{Role: worker, ParentPaneId: w1})
	r.cfg.Team.MaxWorkers = 3
	if _, err := r.start(t, &pb.StartSession{Role: worker, ParentPaneId: leader}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("past max_workers: %v", err)
	}
	if _, err := r.start(t, &pb.StartSession{Role: worker, ParentPaneId: "w9:p9"}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("a worker without its leader's pane: %v", err)
	}
	r.cfg.Team.MaxSpawnsPerDay = 4 // 1 leader + 3 workers so far
	if _, err := r.start(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "b"}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("past max_spawns_per_day: %v", err)
	}
	// Keepers do not count, but teams can be off altogether.
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER})
	r.cfg.Team.Disable = true
	if _, err := r.start(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("teams off: %v", err)
	}
	// Sessions without a role are not affected.
	if _, err := r.start(t, &pb.StartSession{}); err != nil {
		t.Fatal(err)
	}
}

func TestWithGuide(t *testing.T) {
	if got := withGuide("", "hi"); got != "hi" {
		t.Fatal(got)
	}
	if got := withGuide("G", ""); got != "G" {
		t.Fatal(got)
	}
	if got := withGuide("G", "hi"); !strings.HasPrefix(got, "G\n") || !strings.HasSuffix(got, "\nhi") {
		t.Fatal(got)
	}
	if teamGuide(pb.SessionRole_SESSION_ROLE_WORKER) != "" || !strings.Contains(teamGuide(pb.SessionRole_SESSION_ROLE_LEADER), "bonfire team done") {
		t.Fatal("guides")
	}
}

// launchTyped is the agent command typed into the pane last.
func launchTyped(log []string) string {
	for i := len(log) - 1; i >= 0; i-- {
		if strings.HasPrefix(log[i], "input ") && strings.Contains(log[i], "--session-id") {
			return log[i]
		}
	}
	return ""
}

// Team sessions start in the mode that asks nothing, whatever they came
// with, unless [team] ask_permissions; the user's own are left alone.
func TestTeamSessionsAskNoPermissions(t *testing.T) {
	r := newTeamRig(t)
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a", PermissionMode: "acceptEdits"})
	if got := launchTyped(r.host.sentLog()); !strings.Contains(got, "--permission-mode bypassPermissions") || !strings.Contains(got, "claude-hooks-bypass.json") {
		t.Fatalf("leader launch %q", got)
	}
	if _, err := r.start(t, &pb.StartSession{PermissionMode: "acceptEdits"}); err != nil {
		t.Fatal(err)
	}
	if got := launchTyped(r.host.sentLog()); !strings.Contains(got, "--permission-mode acceptEdits") {
		t.Fatalf("user's launch %q", got)
	}
	// A keeper (AskKeeper sends no mode) whose launcher starts Claude in
	// auto: bypass all the same, in the command line.
	r.cfg.Launchers[0].Command = []string{"claude", "--permission-mode", "auto"}
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER})
	if got := launchTyped(r.host.sentLog()); strings.Count(got, "--permission-mode") != 1 || !strings.Contains(got, "--permission-mode bypassPermissions") {
		t.Fatalf("keeper launch over an auto launcher %q", got)
	}
	r.cfg.Team.AskPermissions = true
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER, PermissionMode: "plan"})
	if got := launchTyped(r.host.sentLog()); !strings.Contains(got, "--permission-mode plan") {
		t.Fatalf("keeper launch with ask_permissions %q", got)
	}
}

func TestTeamPermissionMode(t *testing.T) {
	leader := pb.SessionRole_SESSION_ROLE_LEADER
	for _, c := range []struct {
		tc        TeamConfig
		role      pb.SessionRole
		agent, in string
		want      string
	}{
		{TeamConfig{}, leader, "claude", "", "bypassPermissions"},
		{TeamConfig{}, pb.SessionRole_SESSION_ROLE_WORKER, "codex", "on-request:workspace-write", "never:danger-full-access"},
		{TeamConfig{}, leader, "pi", "", ""},
		{TeamConfig{}, pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "claude", "plan", "plan"},
		{TeamConfig{AskPermissions: true}, leader, "codex", "on-request:workspace-write", "on-request:workspace-write"},
	} {
		if got := c.tc.teamPermissionMode(c.role, c.agent, c.in); got != c.want {
			t.Errorf("%v %s %q: %q, want %q", c.role, c.agent, c.in, got, c.want)
		}
	}
}

func (r *teamRig) spawns() int {
	r.act.team.mu.Lock()
	defer r.act.team.mu.Unlock()
	return r.act.team.Spawns
}

// A keeper, leader or worker the user ended comes back in its place in the
// team, asking nothing, without counting as a new one.
func TestTeamResume(t *testing.T) {
	r := newTeamRig(t)
	leader := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a"})
	spawns := r.spawns()
	r.cfg.Team.MaxWorkers, r.cfg.Team.MaxSpawnsPerDay = 1, spawns

	resumed := func(m *pb.StartSession, id string) (pane string, typed string) {
		t.Helper()
		m.ResumeAgentSessionId, m.PermissionMode = "claude:"+id, "default"
		pane = r.mustStart(t, m)
		typed = lastTyped(r.host.sentLog())
		if !strings.Contains(typed, "--resume "+id) || !strings.Contains(typed, "--permission-mode bypassPermissions") || !strings.Contains(typed, "claude-hooks-bypass.json") {
			t.Fatalf("%v resumed with %q", m.Role, typed)
		}
		if tok := r.host.lastEnv["BONFIRE_LAUNCH"]; tok == "" || r.act.team.launchPane(tok) != pane {
			t.Fatalf("%v's launch not kept: %q", m.Role, tok)
		}
		return pane, typed
	}
	keeper, typed := resumed(&pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_KEEPER}, "k1")
	if !strings.Contains(typed, "--append-system-prompt") || !strings.Contains(typed, "Keeper") {
		t.Fatalf("resumed keeper has no guide: %q", typed)
	}
	leader2, typed := resumed(&pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "parser"}, "l1")
	if !strings.Contains(typed, "You are a Leader") {
		t.Fatalf("resumed leader has no guide: %q", typed)
	}
	if got := r.host.tabOrder("w1"); !slices.Equal(got, []string{"Keeper", "a", "parser", "mine"}) {
		t.Fatalf("tabs after the keeper and leader came back: %v", got)
	}
	// Past max_workers, but a worker brought back is not a new one.
	w1, _ := resumed(&pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: leader, TaskTitle: "b"}, "w1")
	w2, _ := resumed(&pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: leader, TaskTitle: "c"}, "w2")
	for _, w := range []string{w1, w2} {
		if r.host.tabOf(w) != r.host.tabOf(leader) {
			t.Fatalf("worker %s not beside its leader: %s", w, r.host.tree(r.host.tabOf(leader)))
		}
	}
	// Its leader is not running: a tab of its own, with no parent.
	lone, _ := resumed(&pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: "w9:p9", TaskTitle: "lexer"}, "w3")
	orphan, _ := resumed(&pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER}, "w4")
	if got := r.host.tabOrder("w1"); !slices.Equal(got, []string{"Keeper", "a", "parser", "mine", "lexer", "Worker"}) {
		t.Fatalf("tabs after lone workers came back: %v", got)
	}
	if r.spawns() != spawns {
		t.Fatalf("resumes counted as spawns: %d, was %d", r.spawns(), spawns)
	}

	kept := loadTeamState(filepath.Join(r.stateDir, teamFile))
	for pane, want := range map[string]teamPane{
		keeper: {Role: "keeper"}, leader2: {Role: "leader"},
		w1: {Role: "worker", Parent: leader}, w2: {Role: "worker", Parent: leader},
		lone: {Role: "worker"}, orphan: {Role: "worker"},
	} {
		got, ok := kept.pane(pane)
		if !ok || got.Role != want.Role || got.Parent != want.Parent || got.Tab != r.host.tabOf(pane) {
			t.Errorf("team.json for %s: %+v (%v), want %+v", pane, got, ok, want)
		}
	}
}

// With [team] ask_permissions, a member comes back in the mode it brings.
func TestTeamResumeAskPermissions(t *testing.T) {
	r := newTeamRig(t)
	r.cfg.Team.AskPermissions = true
	r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a",
		ResumeAgentSessionId: "claude:l1", PermissionMode: "plan"})
	if got := lastTyped(r.host.sentLog()); !strings.Contains(got, "--resume l1") || !strings.Contains(got, "--permission-mode plan") {
		t.Fatalf("leader resumed with ask_permissions %q", got)
	}
}

// With teams off, a member comes back as a session of its own.
func TestTeamResumeTeamsOff(t *testing.T) {
	r := newTeamRig(t)
	leader := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a"})
	r.cfg.Team.Disable = true
	pane := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: leader, TaskTitle: "b",
		ResumeAgentSessionId: "claude:w1", PermissionMode: "acceptEdits"})
	if got := lastTyped(r.host.sentLog()); !strings.Contains(got, "--resume w1") || !strings.Contains(got, "--permission-mode acceptEdits") {
		t.Fatalf("worker resumed with teams off %q", got)
	}
	if r.host.tabOf(pane) == r.host.tabOf(leader) {
		t.Fatal("placed in the team with teams off")
	}
	if _, ok := r.act.team.pane(pane); ok {
		t.Fatal("a team pane with teams off")
	}
	// New members are still refused.
	if _, err := r.start(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: leader}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("a new worker with teams off: %v", err)
	}
}

func TestTeamResumeCodex(t *testing.T) {
	r := newTeamRig(t)
	r.act = NewActions(r.env, r.cfg, []agent.Adapter{&claude.Adapter{ConfigDir: t.TempDir()}, &codex.Adapter{Home: t.TempDir()}}, r.stateDir, `'/opt/bonfire' hook`, nil)
	r.mustStart(t, &pb.StartSession{Launcher: "codex", Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a",
		ResumeAgentSessionId: "codex:c1", PermissionMode: "on-request:workspace-write"})
	if got := lastTyped(r.host.sentLog()); !strings.Contains(got, "resume c1") || !strings.Contains(got, "-a never -s danger-full-access") {
		t.Fatalf("codex leader resumed with %q", got)
	}
}

func TestFirstText(t *testing.T) {
	for _, c := range []struct {
		took, resumed bool
		prompt, want  string
	}{
		{false, false, "hi", "G\n\n---\n\nhi"},
		{false, false, "", "G"},
		{true, false, "hi", "hi"},
		// Resumed: the guide is in the conversation already.
		{false, true, "hi", "hi"},
		{false, true, "", ""},
	} {
		if got := firstText("G", c.prompt, c.took, c.resumed); got != c.want {
			t.Errorf("took %v resumed %v %q: %q, want %q", c.took, c.resumed, c.prompt, got, c.want)
		}
	}
}
