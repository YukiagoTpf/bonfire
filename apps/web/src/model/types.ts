// TEMPORARY view types for the web client.
//
// Projects, tasks and the ledger have no proto yet (docs/redesign.md
// sections 6, 7), and the runtime's sessions, items and capabilities are
// being added to it (stage 2.0). Until they land, the screens and the
// fixtures share these shapes. When the proto has them, the hub's messages
// (src/protocol/) are turned into these in one place, or these are
// replaced by the generated types; the screens should not need to change
// much. Names follow the proto where it already has the thing
// (SessionSummary, Brief, Attention, Turn, Interaction, BackgroundTask).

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

export interface SessionView {
  /** "<agent>:<the agent's own id>". */
  id: string;
  title: string;
  project: string;
  machine: string;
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
  /** Leader of a worker, keeper of a leader. */
  parentId?: string;
  /** What it is doing right now, while working: 「正在跑 npm test」. */
  activity?: string;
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
  muted?: boolean;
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
        options: Array<{ label: string; description?: string; recommended?: boolean }>;
      }>;
      state: "pending" | "answered";
      answer?: string;
    }
  | { kind: "plan"; id: string; markdown: string; state: "pending" | "approved" | "rejected" }
  | {
      kind: "dialog";
      id: string;
      title: string;
      detail?: string;
      options: Array<{ key: string; label: string }>;
      state: "pending" | "chosen";
      chosen?: string;
    }
  | {
      kind: "form";
      id: string;
      title: string;
      message?: string;
      schemaJson: string;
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
      name: string;
      task: string;
      state: "running" | "done" | "failed";
      calls: ToolCall[];
      result?: string;
    }
  | { kind: "interaction"; id: string; interaction: InteractionView }
  | { kind: "notice"; id: string; tone: "info" | "warning" | "error"; text: string }
  | { kind: "workflow"; id: string; name: string; steps: WorkflowStep[] }
  /** Images, videos or shared files produced during a turn (Turn.images, Turn.shared, Item.image). */
  | { kind: "files"; id: string; files: AttachmentView[] }
  /** Words the user sent while it worked: a steer, or a queued one taken in. */
  | { kind: "interjection"; id: string; text: string; attachments?: AttachmentView[] }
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

export interface TurnView {
  id: string;
  cause: TurnCause;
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
  kind: "shell" | "agent" | "monitor";
  description: string;
  state: "running" | "completed" | "failed" | "stopped";
  startedAt: number;
  endedAt?: number;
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

// Projects, tasks and the ledger: no proto yet (docs/redesign.md 6, 7).

export interface ProjectView {
  id: string;
  name: string;
  machines: string[];
  dirs: string[];
  pinned?: boolean;
}

export type TaskState = "planning" | "working" | "waiting" | "review" | "done" | "failed";

export interface EvidenceView {
  id: string;
  kind: "screenshot" | "recording" | "report";
  title: string;
  /** What it shows, one line. */
  note: string;
  /** Has a human looked at it. */
  checked?: boolean;
}

export interface TaskView {
  id: string;
  projectId: string;
  goal: string;
  state: TaskState;
  leaderId?: string;
  sessionIds: string[];
  /** Where the work happens, usually a git worktree. */
  dir: string;
  acceptance: { criteria: Array<{ text: string; met?: boolean }>; tools: string[]; evidence: EvidenceView[] };
  edits: Array<{ path: string; added: number; removed: number }>;
  updatedAt: number;
}

export type LedgerSource = "session" | "task" | "git" | "user" | "plugin";

/** 流水: what happened, one line each, append-only. */
export interface LedgerEntry {
  id: string;
  projectId: string;
  at: number;
  source: LedgerSource;
  text: string;
  /** A session, task or commit it points at. */
  ref?: string;
}

/** 沉淀: what was decided and learned, written by a Keeper, reviewed by the user. */
export interface LedgerNote {
  id: string;
  projectId: string;
  kind: "decision" | "convention" | "open" | "pitfall";
  title: string;
  body: string;
  updatedAt: number;
  reviewed: boolean;
}

export interface MachineView {
  id: string;
  name: string;
  online: boolean;
}

/** Everything a screen draws, as the hub sends it (computed there, principle 5). */
export interface HubSnapshot {
  hub: { name: string; connected: boolean; cachedAt?: number };
  now: number;
  machines: MachineView[];
  projects: ProjectView[];
  tasks: TaskView[];
  sessions: SessionView[];
  details: Record<string, SessionDetail>;
  ledger: { entries: LedgerEntry[]; notes: LedgerNote[] };
}
