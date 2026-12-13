package protocol

import "slices"

// Capabilities announced in the handshake (docs/protocol.md §2.3). A side
// sends the messages of a capability only when the other side announced it.
const (
	// Terminal streams (§9): TerminalOpen and the messages that follow.
	CapTerminal = "terminal"
	// Updating itself from the hub (docs/architecture.md §14.2):
	// UpdateDaemon.
	CapUpdate = "update"
	// Port forwarding (§9.6): TunnelOpen and the messages that follow.
	CapTunnel = "tunnel"
	// The hub sends summary pushes to Android phones that ask
	// (PushPrefs.summary, §13.4).
	CapSummaryPush = "summary_push"
	// The hub can route an alert to an opted-in desktop (§13.6).
	CapDesktopNotify = "desktop_notify"
	// The hub keeps the iPhone's Live Activity up to date over APNs
	// (§13.5): RegisterLiveActivity.
	CapLiveActivity = "live_activity"
	// The hub keeps session avatars (§5.2, §5.3): SetSessionEmoji, and
	// persona images over HTTP.
	CapAvatars = "avatars"
	// The hub keeps the user's names for sessions (§5.5): SetSessionTitle.
	CapTitles = "titles"
	// The hub runs agent teams (docs/architecture.md §5.8): StopTeam,
	// AskKeeper, TakeOver from apps, TeamRequest from daemons.
	CapTeams = "teams"
	// The daemon persists StartSession and SendMessage effect receipts.
	CapEffectIDs = "effect_ids"
	// The hub accepts prompts restored after a terminal interrupt (§8.4).
	CapRestoreDraft = "restore_draft"
	// The hub keeps briefs and works out the home page (§5.7):
	// SessionSummary.brief and attention, Turn.digest, SetSessionMuted,
	// ArchiveSession, AttentionRules.
	CapBriefs = "briefs"
	// The hub makes pairing codes for owners (§9.7): CreateInvite, and the
	// install scripts over HTTP.
	CapInvites = "invites"
	// The app shows a newer firelink to its owner (§3.6): the hub sends
	// HubUpdate events.
	CapHubUpdate = "hub_update"
	// Headless runtime environment support (§2.4): structured AgentCaps,
	// INTERACTION_VIA_RUNTIME, FormRequest, and 800–849 runtime requests.
	CapRuntime = "runtime"
	// Projects, tasks, ledger, and Fire Keeper (docs/protocol.md §5.9).
	CapLedger = "ledger"
	// Bounded replay of the fleet change log (docs/protocol.md §5).
	CapFleetResume = "fleet_resume"
	// Daemon ledger sync: project startup briefs, deltas and Git commits.
	CapLedgerSync = "ledger_sync"
	// Fire Keeper replacement, also advertised by supporting runtime environments.
	CapFireKeeperSwap = "fire_keeper_swap"
	// Sign-in requests a new device makes and an owner approves (docs/protocol.md §9.8).
	CapPairRequests = "pair_requests"
	// Owner-only machine plugin management and state (docs/protocol.md §11.13).
	CapPlugins = "plugins"
	// The local hub plugin host, tool calls and owner approvals (§11.14).
	CapHubPlugins = "hub_plugins"
	// Linked spaces this hub relays to (docs/spaces.md): FleetUpdate.spaces
	// and LinkAttention.
	CapSpaces = "spaces"
	// Adding a project from an app (docs/ledger.md §2): BrowseFolders,
	// AddProject. The hub announces it to owners that announced it; the
	// daemon announces it when it answers CheckFolder.
	CapAddProject = "add_project"
	// Stall reports (docs/protocol.md §5.10): the daemon reports
	// DaemonSession.stalled_since_ms and stall_step.
	CapStall = "stall"
	// Stalls and interruptions (docs/protocol.md §5.10): the hub fills
	// SessionSummary.trouble and TASK_STATE_INTERRUPTED and takes
	// NudgeSession and ResolveTrouble.
	CapTrouble = "trouble"
	// Removing a project from an app (docs/ledger.md §2.8): RemoveProject.
	// A hub with ledger support announces it to owners that requested it.
	CapRemoveProject = "remove_project"
	// Moving a terminal session to the headless runtime (docs/protocol.md
	// §5.11): MoveToHeadless and SessionSummary.headless_move. The hub
	// announces it to owners that announced it; a runtime environment lists
	// it in EnvInfo.caps when it answers StartSession.validate_headless_move
	// and StartSession.agent.
	CapHeadlessMove = "headless_move"
	// Leaders the user starts and drives from an app, and worktrees for
	// app starts (docs/protocol.md §5.12): StartSession.role LEADER and
	// .worktree from owners, SessionSummary.user_driven and .worktree,
	// ResolveWorktree. The hub announces it to owners that announced it.
	CapUserLeaders = "user_leaders"
	// Workers the owner starts under a Leader (docs/protocol.md §5.12).
	CapUserWorkers = "user_workers"
	CapTaskGroups  = "task_groups"
)

// What clients may do in an environment whose host is not herdr: a
// plugin's (EnvInfo.caps, docs/protocol.md §11.11). A herdr environment
// does all of them and lists none.
const (
	EnvCapStart     = "start"     // StartSession, ListLaunchers
	EnvCapSend      = "send"      // SendMessage, PutFile
	EnvCapInterrupt = "interrupt" // Interrupt
	EnvCapEnd       = "end"       // EndSession
	EnvCapTerminal  = "terminal"  // TerminalOpen, SendKeys, ReadScreen
	EnvCapOptions   = "options"   // SetSessionOptions, ListModels, Compact
	EnvCapFiles     = "files"     // ListFiles, FetchFile, ListChanges
	EnvCapCommands  = "commands"  // ListCommands
	EnvCapFocus     = "focus"     // FocusSession
	// A board of its sessions (EnvInfo.board, DaemonSession.board_column):
	// MoveCard. A plugin offering one also announces CapBoard in its
	// DaemonHello.
	EnvCapBoard = "board"
	// BrowseFolders and CheckFolder (docs/ledger.md §2). Listed by herdr
	// and runtime environments too, unlike the caps above.
	EnvCapFolders = "folders"
	// StartSession.worktree and RemoveWorktree (docs/protocol.md §5.12).
	// Listed by runtime environments whose daemon makes worktrees.
	EnvCapWorktrees = "worktrees"
	// The runtime enforces [team] limits for team starts.
	EnvCapTeamLimits = "team_limits"
)

// CapBoard is what a plugin announces in DaemonHello.capabilities when it
// reports a board (docs/protocol.md §11.11).
const CapBoard = "board"

// HasCap reports whether a capability list contains c.
func HasCap(caps []string, c string) bool { return slices.Contains(caps, c) }
