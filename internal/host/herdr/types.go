package herdr

// Types mirror the herdr JSON API (protocol 22, herdr 0.9.x). Only the fields
// Bonfire uses are declared; unknown fields are ignored.

// Agent status values reported by herdr.
const (
	StatusIdle    = "idle"
	StatusWorking = "working"
	StatusBlocked = "blocked"
	StatusDone    = "done"
	StatusUnknown = "unknown"
)

type Pong struct {
	Version      string         `json:"version"`
	Protocol     int            `json:"protocol"`
	Capabilities map[string]any `json:"capabilities"`
}

type AgentSession struct {
	Source string `json:"source"`
	Agent  string `json:"agent"`
	// "id" or "path".
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type Scroll struct {
	OffsetFromBottom    int `json:"offset_from_bottom"`
	MaxOffsetFromBottom int `json:"max_offset_from_bottom"`
	ViewportRows        int `json:"viewport_rows"`
}

type Workspace struct {
	WorkspaceID string `json:"workspace_id"`
	Number      int    `json:"number"`
	Label       string `json:"label"`
	Focused     bool   `json:"focused"`
	PaneCount   int    `json:"pane_count"`
	TabCount    int    `json:"tab_count"`
	ActiveTabID string `json:"active_tab_id"`
	AgentStatus string `json:"agent_status"`
	Worktree    *struct {
		CheckoutPath string `json:"checkout_path"`
	} `json:"worktree,omitempty"`
}

type Tab struct {
	TabID       string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
	Number      int    `json:"number"`
	Label       string `json:"label"`
	Focused     bool   `json:"focused"`
	PaneCount   int    `json:"pane_count"`
	AgentStatus string `json:"agent_status"`
}

type Pane struct {
	PaneID                string        `json:"pane_id"`
	TerminalID            string        `json:"terminal_id"`
	WorkspaceID           string        `json:"workspace_id"`
	TabID                 string        `json:"tab_id"`
	Label                 string        `json:"label"`
	Focused               bool          `json:"focused"`
	Cwd                   string        `json:"cwd"`
	ForegroundCwd         string        `json:"foreground_cwd"`
	Agent                 string        `json:"agent"`
	AgentStatus           string        `json:"agent_status"`
	AgentSession          *AgentSession `json:"agent_session"`
	TerminalTitle         string        `json:"terminal_title"`
	TerminalTitleStripped string        `json:"terminal_title_stripped"`
	Scroll                *Scroll       `json:"scroll"`
	Revision              int64         `json:"revision"`
}

type Agent struct {
	PaneID                string        `json:"pane_id"`
	TerminalID            string        `json:"terminal_id"`
	WorkspaceID           string        `json:"workspace_id"`
	TabID                 string        `json:"tab_id"`
	Name                  string        `json:"name"`
	Agent                 string        `json:"agent"`
	AgentStatus           string        `json:"agent_status"`
	AgentSession          *AgentSession `json:"agent_session"`
	Focused               bool          `json:"focused"`
	Cwd                   string        `json:"cwd"`
	ForegroundCwd         string        `json:"foreground_cwd"`
	TerminalTitle         string        `json:"terminal_title"`
	TerminalTitleStripped string        `json:"terminal_title_stripped"`
	// Monotonic per pane; changes whenever the status changes.
	StateChangeSeq int64 `json:"state_change_seq"`
	// Monotonic per pane; changes when a turn completes.
	CompletionSeq    int64 `json:"completion_seq"`
	LaunchPending    bool  `json:"launch_pending"`
	InteractiveReady bool  `json:"interactive_ready"`
	Revision         int64 `json:"revision"`
}

type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type LayoutPane struct {
	PaneID  string `json:"pane_id"`
	Focused bool   `json:"focused"`
	Rect    Rect   `json:"rect"`
}

type Layout struct {
	WorkspaceID   string       `json:"workspace_id"`
	TabID         string       `json:"tab_id"`
	Zoomed        bool         `json:"zoomed"`
	FocusedPaneID string       `json:"focused_pane_id"`
	Panes         []LayoutPane `json:"panes"`
}

type Snapshot struct {
	ServerIdentity     string      `json:"-"` // observed on the snapshot connection
	Version            string      `json:"version"`
	Protocol           int         `json:"protocol"`
	FocusedWorkspaceID string      `json:"focused_workspace_id"`
	FocusedTabID       string      `json:"focused_tab_id"`
	FocusedPaneID      string      `json:"focused_pane_id"`
	Workspaces         []Workspace `json:"workspaces"`
	Tabs               []Tab       `json:"tabs"`
	Panes              []Pane      `json:"panes"`
	Layouts            []Layout    `json:"layouts"`
	Agents             []Agent     `json:"agents"`
}

type Process struct {
	PID     int      `json:"pid"`
	Name    string   `json:"name"`
	Argv0   string   `json:"argv0"`
	Argv    []string `json:"argv"`
	Cmdline string   `json:"cmdline"`
	Cwd     string   `json:"cwd"`
}

type ProcessInfo struct {
	PaneID                   string    `json:"pane_id"`
	ShellPID                 int       `json:"shell_pid"`
	ForegroundProcessGroupID int       `json:"foreground_process_group_id"`
	Foreground               []Process `json:"foreground_processes"`
	TTY                      string    `json:"tty"`
}

// Read sources and formats for pane.read.
const (
	SourceVisible = "visible"
	SourceRecent  = "recent"
	FormatText    = "text"
	FormatANSI    = "ansi"
)

type ReadRequest struct {
	PaneID string `json:"pane_id"`
	Source string `json:"source"`
	Format string `json:"format,omitempty"`
	// herdr caps this at 1000.
	Lines int `json:"lines,omitempty"`
}

type ReadResult struct {
	PaneID    string `json:"pane_id"`
	Source    string `json:"source"`
	Format    string `json:"format"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

type WorkspaceCreate struct {
	Cwd   string            `json:"cwd,omitempty"`
	Label string            `json:"label,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
	// Always sent explicitly: Bonfire never takes focus on the desktop.
	Focus bool `json:"focus"`
}

type TabCreate struct {
	WorkspaceID string            `json:"workspace_id,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	Label       string            `json:"label,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Focus       bool              `json:"focus"`
}

// Created is the result of workspace.create and tab.create.
type Created struct {
	Workspace *Workspace `json:"workspace"`
	Tab       Tab        `json:"tab"`
	RootPane  Pane       `json:"root_pane"`
}
