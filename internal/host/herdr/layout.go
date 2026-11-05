package herdr

import "context"

// Tab and split methods for agent teams' layouts (docs/architecture.md
// §5.8). layout.apply is not used: it rebuilds the tab and ends the
// processes running in it.

// Split directions for pane.split and layout nodes.
const (
	SplitRight = "right"
	SplitDown  = "down"
)

// PaneSplit asks pane.split for a new pane beside target.
type PaneSplit struct {
	TargetPaneID string            `json:"target_pane_id"`
	Direction    string            `json:"direction"`
	Cwd          string            `json:"cwd,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	// Always sent explicitly: Bonfire never takes focus on the desktop.
	Focus bool `json:"focus"`
}

// LayoutNode is a tab's split tree, as layout.export gives it: a pane
// (Type "pane") or a split of First and Second (Type "split").
type LayoutNode struct {
	Type      string      `json:"type"`
	PaneID    string      `json:"pane_id,omitempty"`
	Label     string      `json:"label,omitempty"`
	Direction string      `json:"direction,omitempty"`
	Ratio     float64     `json:"ratio,omitempty"`
	First     *LayoutNode `json:"first,omitempty"`
	Second    *LayoutNode `json:"second,omitempty"`
}

// LayoutTree is a tab's layout from layout.export.
type LayoutTree struct {
	WorkspaceID string      `json:"workspace_id"`
	TabID       string      `json:"tab_id"`
	Root        *LayoutNode `json:"root"`
}

// PaneSplit opens a pane beside target and returns it.
func (c *Client) PaneSplit(ctx context.Context, p PaneSplit) (*Pane, error) {
	var out struct {
		Pane Pane `json:"pane"`
	}
	if err := c.call(ctx, "pane.split", p, &out); err != nil {
		return nil, err
	}
	return &out.Pane, nil
}

// PaneRename sets a pane's title.
func (c *Client) PaneRename(ctx context.Context, paneID, label string) error {
	return c.call(ctx, "pane.rename", map[string]any{"pane_id": paneID, "label": label}, nil)
}

// TabRename sets a tab's title.
func (c *Client) TabRename(ctx context.Context, tabID, label string) error {
	return c.call(ctx, "tab.rename", map[string]any{"tab_id": tabID, "label": label}, nil)
}

// TabMove puts a tab at index (0: first) in its workspace.
func (c *Client) TabMove(ctx context.Context, tabID string, index int) error {
	return c.call(ctx, "tab.move", map[string]any{"tab_id": tabID, "insert_index": index}, nil)
}

// TabClose closes a tab and the panes in it.
func (c *Client) TabClose(ctx context.Context, tabID string) error {
	return c.call(ctx, "tab.close", map[string]any{"tab_id": tabID}, nil)
}

// LayoutExport returns a tab's split tree.
func (c *Client) LayoutExport(ctx context.Context, tabID string) (*LayoutTree, error) {
	var out struct {
		Layout LayoutTree `json:"layout"`
	}
	if err := c.call(ctx, "layout.export", map[string]any{"tab_id": tabID}, &out); err != nil {
		return nil, err
	}
	return &out.Layout, nil
}

// LayoutSetSplitRatio sets the share of the first side of the split at
// path (false: first, true: second, from the root) in a tab.
func (c *Client) LayoutSetSplitRatio(ctx context.Context, tabID string, path []bool, ratio float64) error {
	if path == nil {
		path = []bool{}
	}
	return c.call(ctx, "layout.set_split_ratio", map[string]any{"tab_id": tabID, "path": path, "ratio": ratio}, nil)
}
