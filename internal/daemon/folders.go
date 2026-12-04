package daemon

import (
	"cmp"
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/folders"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

// A managed workspace names its checkout. Otherwise use the first pane
// directory in its first tab, the closest the snapshot gives to herdr's
// root pane (the tab does not include the root pane ID).
func workspaceFolders(snap *herdr.Snapshot) []string {
	firstTab := map[string]string{}
	for _, tab := range snap.Tabs {
		if _, ok := firstTab[tab.WorkspaceID]; !ok {
			firstTab[tab.WorkspaceID] = tab.TabID
		}
	}
	paneDir := map[string]string{}
	for _, p := range snap.Panes {
		if first := firstTab[p.WorkspaceID]; first != "" && first != p.TabID {
			continue
		}
		if paneDir[p.WorkspaceID] == "" {
			paneDir[p.WorkspaceID] = cmp.Or(p.Cwd, p.ForegroundCwd)
		}
	}
	var dirs []string
	for _, ws := range snap.Workspaces {
		dir := paneDir[ws.WorkspaceID]
		if ws.Worktree != nil && ws.Worktree.CheckoutPath != "" {
			dir = ws.Worktree.CheckoutPath
		}
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func (e *Env) folderSources() ([]folders.Session, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sessions := make([]folders.Session, 0, len(e.sessions))
	for _, s := range e.sessions {
		if s.ident != nil {
			sessions = append(sessions, folders.Session{
				Dir: s.ident.Cwd, Agent: s.adapter.Kind(), UsedAt: s.updatedAt, Running: e.hostUp && s.live,
			})
		}
	}
	return sessions, slices.Clone(e.workspaceDirs)
}
