package daemon

import (
	"context"
	"math"
	"path/filepath"
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// herdr layouts for agent teams (docs/architecture.md §5.8): a project's
// workspace has the Keeper in tab 1, one tab per Leader after it, and each
// Leader's Workers split beside it, stacked on the right.

// LayoutHost is the part of herdr team layouts use; herdr itself has it.
type LayoutHost interface {
	PaneSplit(ctx context.Context, p herdr.PaneSplit) (*herdr.Pane, error)
	PaneRename(ctx context.Context, paneID, label string) error
	TabRename(ctx context.Context, tabID, label string) error
	TabMove(ctx context.Context, tabID string, index int) error
	TabClose(ctx context.Context, tabID string) error
	LayoutExport(ctx context.Context, tabID string) (*herdr.LayoutTree, error)
	LayoutSetSplitRatio(ctx context.Context, tabID string, path []bool, ratio float64) error
}

const (
	keeperTab = "Keeper"
	// Tab and pane titles are short task names.
	titleMax = 12
	// Workers stack in one column up to this many, then make a second.
	workersPerColumn = 4
)

func (a *Actions) layoutHost() (LayoutHost, error) {
	lh, ok := a.env.host.(LayoutHost)
	if !ok {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "this herdr cannot lay out agent teams")
	}
	return lh, nil
}

// openPane opens the pane a new session starts in: a tab of its own, or,
// for a team member, its place in the team's layout.
func (a *Actions) openPane(ctx context.Context, cwd string, m *pb.StartSession, env map[string]string) (string, error) {
	role := m.GetRole()
	if role == pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		paneID, err := a.openTab(ctx, cwd, m.GetWorkspace(), env)
		if err == nil {
			a.team.started(env["BONFIRE_LAUNCH"], paneID, nil)
		}
		return paneID, err
	}
	lh, err := a.layoutHost()
	if err != nil {
		return "", err
	}
	title := shortTitle(m.GetTaskTitle(), titleMax)
	var paneID string
	var tp *teamPane
	switch role {
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		paneID, tp, err = a.openKeeper(ctx, lh, cwd, m.GetWorkspace(), env)
	case pb.SessionRole_SESSION_ROLE_LEADER:
		if title == "" {
			title = "Leader"
		}
		paneID, tp, err = a.openLeader(ctx, lh, cwd, m.GetWorkspace(), title, env)
	case pb.SessionRole_SESSION_ROLE_WORKER:
		if title == "" {
			title = "Worker"
		}
		resumed := m.GetResumeAgentSessionId() != ""
		paneID, tp, err = a.openWorker(ctx, lh, cwd, m.GetWorkspace(), m.GetParentPaneId(), title, resumed, env)
	default:
		return "", protocol.Errorf(protocol.CodeInvalid, "unknown role")
	}
	if err != nil {
		return "", err
	}
	a.team.started(env["BONFIRE_LAUNCH"], paneID, tp)
	if role == pb.SessionRole_SESSION_ROLE_WORKER {
		if err := a.rebalance(ctx, lh, tp.Tab); err != nil {
			a.log.Warn("team layout not evened out", "tab", tp.Tab, "err", err)
		}
	}
	return paneID, nil
}

// projectWorkspace finds the project's workspace by label (default: the
// directory's name).
func projectWorkspace(snap *herdr.Snapshot, cwd, label string) (string, string) {
	if label == "" {
		label = filepath.Base(cwd)
	}
	for _, w := range snap.Workspaces {
		if w.Label == label {
			return w.WorkspaceID, label
		}
	}
	return "", label
}

// workspaceTabs lists a workspace's tabs in order.
func workspaceTabs(snap *herdr.Snapshot, wsID string) []herdr.Tab {
	var out []herdr.Tab
	for _, t := range snap.Tabs {
		if t.WorkspaceID == wsID {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(x, y herdr.Tab) int { return x.Number - y.Number })
	return out
}

// newTab opens a tab with the title in the project's workspace, creating
// the workspace if there is none.
func (a *Actions) newTab(ctx context.Context, lh LayoutHost, cwd, workspace, title string, env map[string]string) (paneID, wsID, tabID string, created bool, err error) {
	snap, err := a.env.host.Snapshot(ctx)
	if err != nil {
		return "", "", "", false, err
	}
	wsID, label := projectWorkspace(snap, cwd, workspace)
	if wsID == "" {
		c, err := a.env.host.WorkspaceCreate(ctx, herdr.WorkspaceCreate{Cwd: cwd, Label: label, Env: env})
		if err != nil {
			return "", "", "", false, err
		}
		tabID = c.Tab.TabID
		if tabID == "" {
			tabID = c.RootPane.TabID
		}
		if c.Workspace != nil {
			wsID = c.Workspace.WorkspaceID
		}
		if err := lh.TabRename(ctx, tabID, title); err != nil {
			a.log.Warn("tab not renamed", "tab", tabID, "err", err)
		}
		return c.RootPane.PaneID, wsID, tabID, true, nil
	}
	c, err := a.env.host.TabCreate(ctx, herdr.TabCreate{WorkspaceID: wsID, Cwd: cwd, Label: title, Env: env})
	if err != nil {
		return "", "", "", false, err
	}
	tabID = c.Tab.TabID
	if tabID == "" {
		tabID = c.RootPane.TabID
	}
	return c.RootPane.PaneID, wsID, tabID, false, nil
}

// openKeeper opens the Keeper's tab and puts it first.
func (a *Actions) openKeeper(ctx context.Context, lh LayoutHost, cwd, workspace string, env map[string]string) (string, *teamPane, error) {
	paneID, wsID, tabID, created, err := a.newTab(ctx, lh, cwd, workspace, keeperTab, env)
	if err != nil {
		return "", nil, err
	}
	if !created {
		if err := lh.TabMove(ctx, tabID, 0); err != nil {
			a.log.Warn("keeper tab not moved first", "tab", tabID, "err", err)
		}
	}
	return paneID, &teamPane{Role: "keeper", Workspace: wsID, Tab: tabID}, nil
}

// openLeader opens a tab for the Leader, after the Keeper's and the other
// Leaders'; the user's own tabs stay after them.
func (a *Actions) openLeader(ctx context.Context, lh LayoutHost, cwd, workspace, title string, env map[string]string) (string, *teamPane, error) {
	paneID, wsID, tabID, created, err := a.newTab(ctx, lh, cwd, workspace, title, env)
	if err != nil {
		return "", nil, err
	}
	if !created {
		if snap, err := a.env.host.Snapshot(ctx); err == nil {
			if at, want := a.leaderTabIndex(snap, wsID, tabID); at >= 0 && want < at {
				if err := lh.TabMove(ctx, tabID, want); err != nil {
					a.log.Warn("leader tab not moved", "tab", tabID, "err", err)
				}
			}
		}
	}
	return paneID, &teamPane{Role: "leader", Workspace: wsID, Tab: tabID}, nil
}

// leaderTabIndex says where tabID is in its workspace and where a new
// Leader's tab goes: right after the Keeper's and the Leaders' tabs.
func (a *Actions) leaderTabIndex(snap *herdr.Snapshot, wsID, tabID string) (at, want int) {
	teamTabs := map[string]bool{}
	a.team.mu.Lock()
	for _, p := range a.team.Panes {
		if p.Role == "keeper" || p.Role == "leader" {
			teamTabs[p.Tab] = true
		}
	}
	a.team.mu.Unlock()
	at, want = -1, 0
	for i, t := range workspaceTabs(snap, wsID) {
		if t.TabID == tabID {
			at = i
			continue
		}
		if teamTabs[t.TabID] || t.Label == keeperTab && i == 0 {
			want = i + 1
		}
	}
	return at, want
}

// openWorker splits the leader's tab for a Worker: the first one to the
// right of the leader, the next ones under the last, past four beside the
// biggest. A Worker resumed whose leader is not running gets a tab of its
// own, with no parent.
func (a *Actions) openWorker(ctx context.Context, lh LayoutHost, cwd, workspace, parent, title string, resumed bool, env map[string]string) (string, *teamPane, error) {
	snap, err := a.env.host.Snapshot(ctx)
	if err != nil {
		return "", nil, err
	}
	var tabID, wsID string
	for _, p := range snap.Panes {
		if p.PaneID == parent {
			tabID, wsID = p.TabID, p.WorkspaceID
		}
	}
	if tabID == "" && resumed {
		paneID, wsID, tabID, _, err := a.newTab(ctx, lh, cwd, workspace, title, env)
		if err != nil {
			return "", nil, err
		}
		return paneID, &teamPane{Role: "worker", Workspace: wsID, Tab: tabID}, nil
	}
	if tabID == "" {
		return "", nil, protocol.Errorf(protocol.CodeInvalid, "pane %s is not here", parent)
	}
	target, dir := a.workerSpot(snap, tabID, parent)
	p, err := lh.PaneSplit(ctx, herdr.PaneSplit{TargetPaneID: target, Direction: dir, Cwd: cwd, Env: env})
	if err != nil {
		return "", nil, err
	}
	if err := lh.PaneRename(ctx, p.PaneID, title); err != nil {
		a.log.Warn("worker pane not renamed", "pane", p.PaneID, "err", err)
	}
	return p.PaneID, &teamPane{Role: "worker", Workspace: wsID, Tab: tabID, Parent: parent}, nil
}

// workerSpot picks the pane to split for the next Worker in a tab, and
// which way.
func (a *Actions) workerSpot(snap *herdr.Snapshot, tabID, parent string) (string, string) {
	here := map[string]bool{}
	for _, p := range snap.Panes {
		if p.TabID == tabID {
			here[p.PaneID] = true
		}
	}
	type w struct {
		id  string
		seq int
	}
	var workers []w
	a.team.mu.Lock()
	for id, p := range a.team.Panes {
		if p.Role == "worker" && p.Tab == tabID && here[id] {
			workers = append(workers, w{id, p.Seq})
		}
	}
	a.team.mu.Unlock()
	slices.SortFunc(workers, func(x, y w) int { return x.seq - y.seq })
	switch {
	case len(workers) == 0:
		return parent, herdr.SplitRight
	case len(workers) < workersPerColumn:
		return workers[len(workers)-1].id, herdr.SplitDown
	}
	rects := map[string]herdr.Rect{}
	for _, l := range snap.Layouts {
		if l.TabID == tabID {
			for _, p := range l.Panes {
				rects[p.PaneID] = p.Rect
			}
		}
	}
	// The oldest of the biggest (sizes differ by a row from rounding).
	most := 0
	for _, x := range workers {
		most = max(most, rects[x.id].Width*rects[x.id].Height)
	}
	best := workers[0].id
	for _, x := range workers {
		if r := rects[x.id]; r.Width*r.Height*10 >= most*9 {
			best = x.id
			break
		}
	}
	// A cell is about twice as tall as it is wide.
	if r := rects[best]; r.Width >= 2*r.Height {
		return best, herdr.SplitRight
	}
	return best, herdr.SplitDown
}

// rebalance evens out a team tab's splits: the leader keeps half, the
// workers share the rest equally.
func (a *Actions) rebalance(ctx context.Context, lh LayoutHost, tabID string) error {
	tree, err := lh.LayoutExport(ctx, tabID)
	if err != nil {
		return err
	}
	var walk func(n *herdr.LayoutNode, path []bool) error
	walk = func(n *herdr.LayoutNode, path []bool) error {
		if n == nil || n.Type != "split" || n.First == nil || n.Second == nil {
			return nil
		}
		ratio := float64(units(n.First, n.Direction)) / float64(units(n, n.Direction))
		if n.First.Type == "pane" {
			if p, ok := a.team.pane(n.First.PaneID); ok && p.Role != "worker" {
				ratio = 0.5
			}
		}
		if math.Abs(ratio-n.Ratio) > 0.01 {
			if err := lh.LayoutSetSplitRatio(ctx, tabID, path, ratio); err != nil {
				return err
			}
		}
		if err := walk(n.First, append(slices.Clone(path), false)); err != nil {
			return err
		}
		return walk(n.Second, append(slices.Clone(path), true))
	}
	return walk(tree.Root, []bool{})
}

// units counts the panes a node lines up along dir.
func units(n *herdr.LayoutNode, dir string) int {
	if n == nil {
		return 0
	}
	if n.Type != "split" {
		return 1
	}
	f, s := units(n.First, dir), units(n.Second, dir)
	if n.Direction == dir {
		return f + s
	}
	return max(f, s)
}

// EndTeamSession ends a session like EndSession; closing a team member's
// pane also tidies its tab: a Leader's tab closes, a Worker's tab is
// evened out again.
func (a *Actions) EndTeamSession(ctx context.Context, m *pb.EndSession) error {
	paneID, _, _, _ := a.env.lookup(m.GetSession().GetSessionId())
	tp, isTeam := a.team.pane(paneID)
	if err := a.EndSession(ctx, m); err != nil || !isTeam || !m.GetClosePane() {
		return err
	}
	a.tidyAfterEnd(ctx, paneID, tp)
	return nil
}

// tidyAfterEnd tidies a team tab once a member's pane is closed.
func (a *Actions) tidyAfterEnd(ctx context.Context, paneID string, tp teamPane) {
	a.team.forget(paneID)
	lh, err := a.layoutHost()
	if err != nil {
		return
	}
	switch tp.Role {
	case "leader":
		snap, err := a.env.host.Snapshot(ctx)
		if err != nil {
			return
		}
		if slices.ContainsFunc(snap.Tabs, func(t herdr.Tab) bool { return t.TabID == tp.Tab }) {
			if err := lh.TabClose(ctx, tp.Tab); err != nil {
				a.log.Warn("leader tab not closed", "tab", tp.Tab, "err", err)
			}
		}
	case "worker":
		if err := a.rebalance(ctx, lh, tp.Tab); err != nil {
			a.log.Warn("team layout not evened out", "tab", tp.Tab, "err", err)
		}
	}
}
