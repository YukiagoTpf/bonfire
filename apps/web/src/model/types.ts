// View types for the web client.
//
// Mapped from the generated protobuf types in src/protocol/ in src/net/mapping.ts
// (and mirrored by fixtures in src/dev/ for the preview gallery). Names follow
// the proto (SessionSummary, Brief, Attention, Turn, Interaction, Project,
// Task, LedgerEntry, LedgerNote, Handoff).

import type { Fleet } from "@/net/fleet";

/** The agents Bonfire runs (docs/redesign.md section 4.2). */
export type AgentKind = "claude" | "codex" | "pi" | "grok" | "agy";

/**
 * How a message sent while a turn runs reaches the agent (contract v4,
 * proto SendMessage.delivery): after the turn, from the daemon's queue,
 * or steered into the running turn.
 */
export type Delivery = "after_turn" | "steer";

/**
 * What a session can do, as its agent declares it (runtime Caps, the
 * planned proto AgentCaps). The screens show a control only when its cap
 * is true (ui-guidelines 1.11).
 */
export interface AgentCaps {
  resume: boolean;
  fork: boolean;
  interrupt: boolean;
  steer: boolean;
  steerWithAttachments: boolean;
  /** The daemon's own queue (contract v4): every agent has these three. */
  queueAfterTurn: boolean;
  withdrawQueued: boolean;
  clearQueue: boolean;
  /** Send a queued message now: it is steered in, so only where `steer` is. */
  queueSendNow: boolean;
  images: boolean;
  files: boolean;
  slashCommands: boolean;
  liveModelSwitch: boolean;
  liveEffortSwitch: boolean;
  livePermissionSwitch: boolean;
  /** The agent's own permission modes; empty: no permission mode at all (Pi). */
  permissionModes: string[];
  compact: boolean;
  rewindConversation: boolean;
  contextWindow: boolean;
  approval: boolean;
  approvalSessionScope: boolean;
  approvalAlwaysScope: boolean;
  questions: boolean;
  planReview: boolean;
  customDialog: boolean;
  subagents: boolean;
  backgroundTasks: boolean;
  stopSingleTask: boolean;
  workflows: boolean;
  scheduledWake: boolean;
}

/** Where a session stands for the user (proto Attention). */
export type Attention = "waiting" | "new" | "working" | "quiet" | "archived";

/**
 * A session's place in a team (proto SessionRole); "solo" is 独行.
 * "super" is the user's own SuperAgent (docs/redesign.md section 8): not
 * in any project, never a list row.
 */
export type Role = "keeper" | "leader" | "worker" | "solo" | "super";

/** A session in a few lines (proto Brief). */
export interface Brief {
  goal: string;
  now: string;
  outcome?: string;
  /** What the user has to decide; set while waiting. */
  ask?: string;
}

/**
 * What a session asks the user (proto Escalation): its own question, or
 * one passed up from below (a Worker's card through its Leader, a
 * Leader's question through its Keeper).
 */
export interface EscalationView {
  text: string;
  /** Passed up from this session (a Leader, for a Keeper). Workers are never named. */
  fromId?: string;
  /** The card it answers, in whichever session holds it; none: answered by a message. */
  card?: { sessionId: string; interactionId: string };
  /** Quick answers for a question with no card, sent as a message. */
  options?: string[];
  /** Files it came with (proto escalation.attachments): shown under it. */
  files?: Array<{ name: string; kind: "image" | "file" }>;
  at: number;
}

export type TroubleKind = "stalled" | "interrupted";

/** Stall or crash/restart interruption attached to a session summary (proto SessionTrouble). */
export interface TroubleView {
  kind: TroubleKind;
  sinceMs: number;
  step: number;
  parentTold: boolean;
  nudgedAtMs?: number;
  batchId?: string;
  batchSize?: number;
}

export type HeadlessMoveMethod = "resume" | "handoff";
export type HeadlessMovePhase = "waiting" | "handoff" | "ending" | "starting" | "succeeded" | "failed" | "unknown";

/** Moving a running terminal (herdr) session to the headless runtime (proto HeadlessMove, §5.11). */
export interface HeadlessMoveView {
  targetEnvId?: string;
  offerMethod?: HeadlessMoveMethod;
  phase?: HeadlessMovePhase;
  method?: HeadlessMoveMethod;
  interrupt?: boolean;
  problem?: string;
  detail?: string;
  oldRunning?: boolean;
  /** Session key ("machine/env/session") of the headless replacement once SUCCEEDED. */
  replacement?: string;
  handoffUnconfirmed?: boolean;
  startedAtMs?: number;
  updatedAtMs?: number;
  /** Session key ("machine/env/session") of the old terminal session on the new headless session. */
  movedFrom?: string;
}

export type WorktreeState = "active" | "ask" | "kept" | "removed";

/** Git worktree owned by a session (proto SessionWorktree, docs/protocol.md §5.12). */
export interface SessionWorktreeView {
  dir: string;
  branch: string;
  base?: string;
  repoRoot?: string;
  state: WorktreeState;
}

export interface SessionView {
  /** "<agent>:<the agent's own id>". */
  id: string;
  title: string;
  titleByUser?: boolean;
  agentTitle?: string;
  /** Display project name (canonical Project.name when hub has ledger, else workspace/dir name). */
  project: string;
  /** Canonical project id assigned by an L1+ hub (proto SessionSummary.project_id); empty outside git or pre-L2 daemon. */
  projectId?: string;
  /** Repository identity reported by daemon (proto SessionSummary.repo_key). */
  repoKey?: string;
  /** Safe `/v1/blobs/{id}?session=...` URL for the session's repo avatar (proto SessionSummary.repo_avatar). */
  repoAvatar?: string;
  machine: string;
  /** Machine id from the session ref when known (client-only view field). */
  machineId?: string;
  /** Environment id from the session ref when known (client-only view field). */
  envId?: string;
  boardColumn?: string;
  group?: string;
  subgroup?: string;
  /** Empty text records that a draft was sent or deleted. */
  draft?: DraftView;
  /** Latest handoffs from a Fire Keeper session (proto SessionSummary.handoffs). */
  handoffs?: HandoffView[];
  launcher?: string;
  fireKeeperReplaces?: string;
  fireKeeperReplacedAgent?: AgentKind;
  fireKeeperBusy?: boolean;
  agent: AgentKind;
  /** The agent's own words (ui-guidelines 11.2). */
  model: string;
  effort?: string;
  permissionMode?: string;
  models: string[];
  efforts: string[];
  role: Role;
  attention: Attention;
  emoji?: string;
  brief?: Brief;
  /** Set while it waits on the user for something. */
  escalation?: EscalationView;
  /** Cards waiting on the user for it, as the Firelink counts them: also ones not here yet, or that its Leader handles. */
  pendingCards?: number;
  taskId?: string;
  waitingForWorkers?: boolean;
  finishedAt?: number;
  /** SessionSummary.done_at_ms. A stopped host alone does not imply this. */
  doneAt?: number;
  /** Leader of a worker, keeper of a leader. */
  parentId?: string;
  /** What it is doing right now, while working: 「正在跑 npm test」. */
  activity?: string;
  /** Latest assistant text excerpt from the fleet summary (proto SessionSummary.last_text). */
  lastText?: string;
  /** True while creating a worktree or booting the agent before the first turn starts producing output. */
  starting?: boolean;
  /** True when the user started this Leader or Worker from an app (proto SessionSummary.user_driven). */
  userDriven?: boolean;
  /** Git worktree created by the daemon for this session (proto SessionSummary.worktree). */
  worktree?: SessionWorktreeView;
  /** The directory it runs in (proto SessionSummary.cwd); tells two checkouts of one project apart. */
  cwd?: string;
  startedAt: number;
  turnStartedAt?: number;
  updatedAt: number;
  context?: { used: number; window: number };
  /** How a message sent while it works lands unless the user picks (proto busy_default; after_turn for every agent in contract v4). */
  busyDefault: Delivery;
  caps: AgentCaps;
  /** The process was let go while idle; the next message brings it back. */
  sleeping?: boolean;
  ended?: boolean;
  paneUnverified?: boolean;
  muted?: boolean;
  archived?: boolean;
  working?: boolean;
  /** Host reported WORKING or BLOCKED (proto HostStatus). */
  hostBusy?: boolean;
  compacting?: boolean;
  /** Non-progress stall or crash interruption tracked by the hub (proto SessionSummary.trouble). */
  trouble?: TroubleView;
  /** Offer, progress, or link for moving a terminal session to the headless runtime (proto SessionSummary.headless_move). */
  headlessMove?: HeadlessMoveView;
  /** The user took this worker over from its leader (TakeOver, proto SessionSummary.taken_over). */
  takenOver?: boolean;
  /** A leader's workers (proto TeamCounts). */
  workers?: { total: number; working: number; waiting: number; failed: number };
  /** The agent's to-do list as it last wrote it, in its order (proto SessionSummary.todos). */
  todos?: TodoView[];
  /** What it changed so far, over all its turns (proto edited_files, lines_added, lines_removed). */
  editedFiles?: number;
  linesAdded?: number;
  linesRemoved?: number;
  /** The last few things it did, oldest first, at most 3, one line each (proto SessionSummary.recent). */
  recent?: string[];
}

export interface DraftView {
  text: string;
  deviceName: string;
  at: number;
}

/** One entry of an agent's to-do list (proto TodoItem). */
export interface TodoView {
  text: string;
  status: "pending" | "in_progress" | "done";
  /** The agent's own id for it, when its tool keeps one. */
  id?: string;
}

export type ToolKind = "read" | "edit" | "run" | "search" | "web" | "agent" | "tasks" | "other";

export interface ToolCall {
  id: string;
  kind: ToolKind;
  /** A command, a path, a query. */
  summary: string;
  /** Edits: Item.diff, and its line counts. */
  diff?: string;
  added?: number;
  removed?: number;
  output?: string;
  failed?: boolean;
  running?: boolean;
  /** When the step started and ended (the hub's Step times, U2). */
  startedAt?: number;
  endedAt?: number;
}

export type PermissionScope = "once" | "session" | "always";
export type AcceptEditsMode = "acceptEdits" | "accept-edits";

export type InteractionView =
  | {
      kind: "permission";
      id: string;
      tool: string;
      /** One line: the command, the file. */
      summary: string;
      reason?: string;
      scopes: PermissionScope[];
      /** What allowing beyond once lets through, in the agent's words. */
      alwaysNote?: string;
      /**
       * Cannot be undone (proto PermissionRequest.destructive, or any
       * option's): never allowed for good, nor in one tap.
       */
      destructive?: boolean;
      /** Why, in a few words for the card (proto destructive_reason). */
      destructiveReason?: string;
      /** The agent takes a reason with a denial (allow_reject_message). */
      rejectWithMessage?: boolean;
      /** Non-runtime pending card can be returned to the computer (proto Resolution.hand_back). */
      canHandBack?: boolean;
      state: "pending" | "allowed" | "denied";
      /** Once answered: the scope allowed, the reason given with a denial. */
      scope?: PermissionScope;
      message?: string;
    }
  | {
      kind: "question";
      id: string;
      questions: Array<{
        header: string;
        question: string;
        multiSelect: boolean;
        /**
         * `recommended` is for the protocol's field once it has one. Until
         * then it is read from the label's "(Recommended)", which is taken
         * out of the label for display (model/choices.ts).
         */
        options: Array<{ label: string; description?: string; recommended?: boolean; preview?: string }>;
      }>;
      canHandBack?: boolean;
      state: "pending" | "answered";
      answer?: string;
    }
  | { kind: "plan"; id: string; markdown: string; acceptEditsMode?: AcceptEditsMode; canHandBack?: boolean; state: "pending" | "approved" | "rejected" }
  | {
      kind: "dialog";
      id: string;
      title: string;
      detail?: string;
      options: Array<{ key: string; label: string }>;
      canHandBack?: boolean;
      state: "pending" | "chosen";
      chosen?: string;
    }
  | {
      kind: "form";
      id: string;
      title: string;
      message?: string;
      schemaJson: string;
      canHandBack?: boolean;
      state: "pending" | "accepted" | "declined" | "cancelled";
      contentJson?: string;
    };

export interface WorkflowStep {
  label: string;
  state: "done" | "running" | "pending" | "failed";
}

/** One image, video or file in a turn (protocol Attachment / Image, §6.1). */
export interface AttachmentView {
  id: string;
  /** Filename when known; empty for raw transcript images. */
  name: string;
  mime: string;
  /** Size in bytes when known. */
  size?: number;
  width?: number;
  height?: number;
  /** Same-origin /v1/blobs/{id}?session=... URL when bytes are available. */
  url?: string;
}

/** One thing in a turn, in order. */
export type Block =
  | { kind: "text"; id: string; text: string; streaming?: boolean }
  | { kind: "thinking"; id: string; text: string; seconds: number; streaming?: boolean }
  | { kind: "tools"; id: string; calls: ToolCall[] }
  | {
      kind: "subagent";
      id: string;
      /** The Agent call that started it: joins the session's task list (BackgroundTaskView.id). */
      toolUseId?: string;
      name: string;
      task: string;
      state: "running" | "done" | "failed";
      calls: ToolCall[];
      /** Its report: the Agent call's result, full. */
      result?: string;
      /** The agent's kind of subagent: 「Explore」. */
      agentType?: string;
      /** Its latest step while it runs: 「Running List repo structure」. */
      progress?: string;
      toolUses?: number;
      totalTokens?: number;
      /** Runs in the background: it outlives its turn. */
      background?: boolean;
      startedAt?: number;
      endedAt?: number;
    }
  | { kind: "interaction"; id: string; interaction: InteractionView }
  | { kind: "notice"; id: string; tone: "info" | "warning" | "error"; text: string; compaction?: CompactionView }
  | { kind: "rawNotice"; id: string; event: string; payload?: string }
  | { kind: "workflow"; id: string; name: string; steps: WorkflowStep[] }
  /** Images, videos or shared files produced during a turn (Turn.images, Turn.shared, Item.image). */
  | { kind: "files"; id: string; files: AttachmentView[] }
  /** Words the user sent while it worked: a steer, or a queued one taken in. */
  | { kind: "interjection"; id: string; text: string; attachments?: AttachmentView[]; clientMsgId?: string }
  /** Words the team passed between its members (docs/layout.md 11.3). */
  | { kind: "team"; id: string; texts: string[] }
  /** A Keeper opened this Leader here: shown as its brief card (docs/layout.md 11.3). */
  | { kind: "leader"; id: string; sessionId: string }
  /**
   * The SuperAgent's words for a project's Keeper, written for the user to
   * send with one tap (docs/layout.md 12.4): it never sends them itself.
   * `draft` until sent; `sentAt` once the user sent it. No proto yet.
   */
  | {
      kind: "handoff";
      id: string;
      project: string;
      /** The Keeper it goes to; none when the project has none yet (one is started on `machine`). */
      keeperId?: string;
      machine: string;
      text: string;
      files?: Array<{ name: string; kind: "image" | "file" }>;
      sentAt?: number;
    };

/** What started a turn (docs/layout.md 11.3, 按事分组). */
export type TurnCause = "you" | "background" | "wake" | "continue" | "team";

export interface CompactionView {
  /** Transcript sequence shared by the notice item and its summary step. */
  seq: number;
  manual?: boolean;
  before?: number;
  after?: number;
  error?: string;
}

export interface WorkerNoticeView {
  workerId: string;
  outcome: "done" | "failed" | "needs_you" | "stopped" | "unknown";
  at: number;
  launchTurnId?: string;
}

export interface TurnView {
  launchedWorkers?: string[];
  workerNotices?: WorkerNoticeView[];
  id: string;
  seqTo?: number;
  cause: TurnCause;
  /** Client-assigned id of the user prompt item when echoed from transcript. */
  clientMsgId?: string;
  /** Your words, or what woke it. */
  prompt: string;
  /** Images and files sent with your prompt (proto Turn.prompt_attachments). */
  attachments?: AttachmentView[];
  /** "<what you asked> → <what came of it>" (proto Turn.digest). */
  digest?: string;
  startedAt: number;
  endedAt?: number;
  state: "running" | "done" | "interrupted";
  blocks: Block[];
  /** Ended after you last looked: a small 「新」. */
  unseen?: boolean;
}

export interface QueuedMessage {
  id: string;
  text: string;
}

export interface BackgroundTaskView {
  id: string;
  kind: "shell" | "agent" | "monitor" | "workflow" | "schedule";
  description: string;
  summary?: string;
  state: "running" | "completed" | "failed" | "stopped";
  startedAt: number;
  endedAt?: number;
  /** Subagents (docs/protocol.md §6.7): what kind, its latest step, its use so far, a preview of its report. */
  agentType?: string;
  progress?: string;
  toolUses?: number;
  totalTokens?: number;
  report?: string;
  /** A subagent its turn waits on (not in the background). */
  foreground?: boolean;
}

export interface SessionDetail {
  turns: TurnView[];
  /** Older turns or turn items can be paged on demand via Transport.loadEarlier (protocol §6.3). */
  hasEarlier?: boolean;
  /** While it waits: what it suggests saying next (LiveTail.suggestion); two at most are shown. */
  suggestions?: string[];
  queued: QueuedMessage[];
  background: BackgroundTaskView[];
}

// Projects, tasks, ledger and Fire Keeper handoffs (mapped from proto/bonfire/v1/ledger.proto & types.proto).

export type DeviceRole = "owner" | "limited" | "readonly";

export interface HubCapabilities {
  ledger: boolean;
  teams: boolean;
  runtime: boolean;
  terminal: boolean;
  plugins: boolean;
  /** Owner-only Firelink plugin target and tool-call approvals (protocol §11.14). */
  hubPlugins: boolean;
  addProject?: boolean;
  removeProject?: boolean;
  fireKeeperSwap?: boolean;
  pairRequests?: boolean;
  invites?: boolean;
  titles?: boolean;
  briefs?: boolean;
  trouble?: boolean;
  headlessMove?: boolean;
  userLeaders?: boolean;
  userWorkers?: boolean;
  taskGroups?: boolean;
}

export type InviteTarget = "device" | "machine";

export interface InviteView {
  code: string;
  expiresAtMs: number;
  link: string;
  installSh: string;
  installPs1: string;
  cli: string;
}

export interface AttentionRulesView {
  archiveIdleHours: number;
  archiveTests: boolean;
  escalateAfterMinutes: number;
}

export interface PairRequestView {
  requestId: string;
  name: string;
  platform: string;
  os: string;
  fromMachine: boolean;
  machineName: string;
  remoteIp: string;
  matchCode: string;
  expiresAtMs: number;
}

export type FireKeeperSwapChoice = "wait" | "interrupt" | "skip";

export interface FireKeeperSwapRequest {
  previous: string;
  machineId: string;
  envId: string;
  launcher: string;
  handoff: FireKeeperSwapChoice;
}

export interface FireKeeperSwapView {
  phase: "waiting" | "handoff" | "ending" | "starting" | "succeeded" | "failed" | "unknown";
  agent?: AgentKind;
  handoffUnconfirmed?: boolean;
  problem?: string;
}

export type EnvHostState = "ready" | "starting" | "down";

export interface EnvView {
  machineId: string;
  machineName: string;
  envId: string;
  name: string;
  online: boolean;
  /** Host availability for display and on-demand herdr startup. */
  hostState: EnvHostState;
  /** Machine online and either ONLINE, or a herdr env in HOST_DOWN / HOST_STARTING. */
  launchable: boolean;
  /** "runtime", "herdr", or a plugin host name. */
  hostKind: string;
  /** True when the machine belongs to a chained hub (Fire Keeper runs only on local runtimes). */
  chained?: boolean;
  /** Environment capabilities reported by the daemon (e.g. "ledger", "folders", "worktrees"). */
  caps: string[];
  /** Per-agent permission modes reported by Env.agents (matching session caps). */
  agentPermissionModes?: Record<string, string[]>;
  /** Per-agent sandbox modes reported by Env.agents (e.g. Codex runtime). */
  agentSandboxModes?: Record<string, string[]>;
  boardColumns?: BoardColumnView[];
}

export interface BoardColumnView {
  id: string;
  name: string;
  terminal: boolean;
  droppable: boolean;
  confirm: boolean;
}

export interface BoardLaneView {
  column: BoardColumnView;
  cards: SessionView[];
  waiting: number;
}

export interface BoardView {
  /** "machine/env", within this space. */
  id: string;
  machineId: string;
  envId: string;
  name: string;
  columns: BoardColumnView[];
  lanes: BoardLaneView[];
  groups: string[];
  total: number;
  waiting: number;
}

export interface ProjectLocationView {
  machineId: string;
  machineName: string;
  envId: string;
  dir: string;
}

export interface ProjectView {
  id: string;
  name: string;
  keys: string[];
  /** Display-only normalized repository remote (proto Project.remote). */
  remote?: string;
  locations: ProjectLocationView[];
  /** Distinct machine names across locations (derived from locations). */
  machines: string[];
  /** Distinct directories across locations (derived from locations). */
  dirs: string[];
  /** Most recently updated session's repo avatar URL (`/v1/blobs/{id}?session=...`), if any. */
  repoAvatar?: string;
  /** Optional git metadata for the start page (phase-1 mockup; falls back to `Boolean(remote)`). */
  git?: boolean;
  /** Current git branch name when known (e.g. `main`). */
  branch?: string;
  /** Known branches offered as worktree base branch choices. */
  branches?: string[];
  /** Optional hint that worktree defaults OFF for large repos (phase-1 fixture). */
  defaultWorktreeOff?: boolean;
  createdAt: number;
  pinned?: boolean;
  rev: number;
}

export type FolderSource = "running" | "workspace" | "recent" | "scan" | "child" | string;

export interface FolderEntryView {
  path: string;
  name: string;
  git: boolean;
  source: FolderSource;
  usedAt?: number;
  projectId?: string;
  branch?: string;
  remote?: string;
  agent?: string;
}

export interface FolderListView {
  folders: FolderEntryView[];
  dir: string;
  home: string;
  more: boolean;
}

export type TaskState = "planning" | "working" | "waiting" | "review" | "done" | "failed" | "interrupted";

export interface TaskCriterionView {
  text: string;
  met: boolean;
}

export interface TaskEvidenceView {
  blobId: string;
  /** Same-origin /v1/blobs/{id}?session=<leader_session_id> attachment for MediaBlock/Lightbox. */
  attachment: AttachmentView;
  kind: string;
  note: string;
  reviewed: boolean;
}

export interface TaskView {
  id: string;
  projectId: string;
  goal: string;
  state: TaskState;
  /** Full session key: machine/env/session (proto Task.leader_session_id). */
  leaderSessionId: string;
  leaderSessionIds?: string[];
  /** Where the work happens, usually a git worktree (proto Task.dir). */
  dir: string;
  /** The leader's worktree branch when it started in one (proto Task.branch). */
  branch?: string;
  acceptance: {
    criteria: TaskCriterionView[];
    tools: string[];
    evidence: TaskEvidenceView[];
  };
  createdAt: number;
  updatedAt: number;
  rev: number;
  /** Optional per-file diff summary when present in fixtures. */
  edits?: Array<{ path: string; added: number; removed: number }>;
}

export type LedgerSource = "session" | "task" | "git" | "user" | "plugin";
export type LedgerNoteKind = "decision" | "convention" | "open" | "pitfall";

/** 流水: what happened, one line each, append-only (proto LedgerEntry). */
export interface LedgerEntry {
  id: string;
  projectId: string;
  at: number;
  source: LedgerSource;
  text: string;
  /** A session key, task id, commit hash, or opaque internal ref. */
  ref?: string;
}

/** 沉淀: what was decided and learned, written by Keeper or user (proto LedgerNote). */
export interface LedgerNote {
  id: string;
  projectId: string;
  kind: LedgerNoteKind;
  title: string;
  body: string;
  updatedAt: number;
  reviewed: boolean;
  rev: number;
  deleted?: boolean;
}

/** Per-project subscribed ledger state (LedgerPage + LedgerNotes + LedgerUpdate). */
export interface ProjectLedgerState {
  entries: LedgerEntry[];
  moreBefore: boolean;
  notes: LedgerNote[];
  loaded: boolean;
  loading?: boolean;
  error?: string;
  cachedAt?: number;
  /** Set when hub pushed LedgerUpdate.merged_into so the open project page switches to the target project. */
  mergedInto?: string;
}

export type HandoffState = "draft" | "sending" | "sent" | "failed";

/** A Fire Keeper handoff to a project's Keeper (proto Handoff). */
export interface HandoffView {
  id: string;
  projectId: string;
  text: string;
  state: HandoffState;
  createdAt: number;
  error?: string;
  /** Full session key of the target Keeper session once known (proto Handoff.smith). */
  smithId?: string;
}

export interface MachineView {
  id: string;
  name: string;
  online: boolean;
  /** True when the machine belongs to a chained hub (plugin management is direct-only). */
  chained?: boolean;
  build: number;
  latestBuild: number;
  updatesItself: boolean;
  behind: boolean;
  canUpdate: boolean;
  setup?: SetupItem[];
  setupProblems: number;
}

export interface SetupItem {
  name: string;
  ok: boolean;
  detail: string;
  fix: string;
}

// Machine plugin management (mapped from proto/bonfire/v1/plugins.proto).

export type PluginSourceKind = "git" | "dir";
export type PluginSourceTrust = "ask" | "pinned";
export type PluginSettingType = "string" | "path" | "bool" | "int";

export interface PluginSourceView {
  name: string;
  kind: PluginSourceKind;
  url: string;
  path: string;
  ref: string;
  trust: PluginSourceTrust;
  commits: string[];
}

export interface PluginToolView {
  name: string;
  roles: string[];
}

export interface PluginManifestView {
  pluginId: string;
  version: string;
  source: string;
  commit: string;
  provides: string[];
  permissions: string[];
  mcpServers: PluginToolView[];
  description: string;
}

export interface PluginSettingView {
  name: string;
  type: PluginSettingType;
  description: string;
  defaultValue?: string;
  value?: string;
}

export interface PluginSecretView {
  name: string;
  description: string;
  set: boolean;
}

export interface InstalledPluginView {
  manifest: PluginManifestView;
  config: PluginSettingView[];
  secrets: PluginSecretView[];
  problems: string[];
}

export interface PluginMachineStateView {
  machineId: string;
  revision: number;
  online: boolean;
  supported: boolean;
  sources: PluginSourceView[];
  installed: InstalledPluginView[];
  problems: string[];
  /** True when this catalog is Firelink's own (PluginState.hub). */
  hub?: boolean;
}

export interface PluginApprovalView {
  token: string;
  expiresAtMs: number;
  before?: PluginManifestView;
  after: PluginManifestView;
  manifestSha256: string;
  packageSha256: string;
}

export interface PluginAuditEntryView {
  id: number;
  tsMs: number;
  deviceId: string;
  machineId: string;
  pluginId: string;
  action: string;
  result: string;
  /** True when the action targeted Firelink itself (PluginAuditEntry.hub). */
  hub?: boolean;
}

/** A pending Firelink plugin write-tool call waiting for an owner (protocol §11.14). */
export interface HubPluginToolApprovalView {
  id: string;
  pluginId: string;
  command: string;
  args: string[];
  /** "machine/env/session" when the call named a session. */
  sessionKey: string;
  expiresAtMs: number;
  pending: boolean;
}

export interface PluginAuditPageView {
  entries: PluginAuditEntryView[];
  nextBeforeId: number;
}

/** Synced custom avatar for the Fire Keeper (hub persona family `fire_keeper`). */
export interface FireKeeperAvatarView {
  imageId: string;
  /** Same-origin `/v1/personas/fire_keeper?v=<imageId>` or a `data:` URL in fixtures. */
  url: string;
  size?: number;
  updatedAt?: number;
}

/** Synced persona image for a model family or `fire_keeper` (docs/protocol.md §5.3). */
export interface PersonaView {
  family: string;
  imageId: string;
  /** Same-origin `/v1/personas/{family}?v=<imageId>` or a `data:` URL in fixtures. */
  url: string;
  size?: number;
  updatedAt?: number;
}

export interface FirelinkUpdateView {
  version: string;
  build: number;
}

export interface HubView {
  name: string;
  connected: boolean;
  cachedAt?: number;
  role: DeviceRole;
  caps: HubCapabilities;
  serverVersion?: string;
  firelinkUpdate?: FirelinkUpdateView;
  canEditPersonas: boolean;
}

/** Everything a screen draws, as the hub sends it (computed there, principle 5). */
export interface HubSnapshot {
  /** Active space's protocol data for selectors that need card routing and native permission options. */
  homeFleet?: Fleet;
  fireKeeperSwap?: FireKeeperSwapView;
  pairRequests?: readonly PairRequestView[];
  hub: HubView;
  now: number;
  /** Custom Fire Keeper avatar when set on the hub; omitted when using the default app icon. */
  fireKeeperAvatar?: FireKeeperAvatarView;
  /** All synced persona images on the hub, keyed by family (`claude`, `gpt`, ..., `fire_keeper`). */
  personas?: Record<string, PersonaView>;
  machines: MachineView[];
  envs: EnvView[];
  boards: BoardView[];
  projects: ProjectView[];
  tasks: TaskView[];
  sessions: SessionView[];
  details: Record<string, SessionDetail>;
  ledgers: Record<string, ProjectLedgerState>;
  /** Per-machine plugin catalogs pushed over the owner-only `plugins` topic. Firelink's own catalog is keyed `@hub`. */
  plugins: Record<string, PluginMachineStateView>;
  /** Pending Firelink plugin tool-call approvals (owner + hub_plugins, not pushed). */
  pluginApprovals?: HubPluginToolApprovalView[];
}
