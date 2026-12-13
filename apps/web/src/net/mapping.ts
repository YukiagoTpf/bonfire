// The hub's messages turned into what the screens draw (src/model/types.ts),
// in one place. Pure; tests in mapping.test.ts. The iOS client reads the
// same fields in apps/apple/Bonfire/Data (Fleet, Home, SessionModel,
// ChatItems); where the two differ, this file says why.

import {
  TaskState as PTaskState,
  type FolderEntry as PFolderEntry,
  type FolderList as PFolderList,
  type Project as PProject,
  type Task as PTask,
  type TaskEvidence as PTaskEvidence,
} from "@/protocol/bonfire/v1/ledger_pb";
import {
  Attention as PAttention,
  EnvStatus,
  HandoffState as PHandoffState,
  HeadlessMoveMethod as PHeadlessMoveMethod,
  HeadlessMovePhase as PHeadlessMovePhase,
  HostStatus,
  InteractionState,
  InteractionVia,
  ItemKind,
  PermissionScope as PScope,
  Role as PRole,
  SessionRole,
  SessionState,
  SessionTroubleKind,
  StepKind,
  TodoStatus,
  ToolKind as PToolKind,
  TurnState,
  WorkerOutcome,
  WorktreeState as PWorktreeState,
  type AgentCaps as PAgentCaps,
  type ApiError,
  type Attachment,
  type BackgroundTask,
  type Compaction,
  type Draft,
  type Env,
  type Handoff as PHandoff,
  type Image as PImage,
  type Interaction,
  type Item,
  type PermissionRequest,
  type SessionSummary,
  type Step,
  type Turn,
} from "@/protocol/bonfire/v1/types_pb";

import { blobUrl } from "@/model/attachments";
import { FIRE_KEEPER_FAMILY, fireKeeperAvatarUrl } from "@/model/avatarImage";
import { boardsOf } from "@/model/boards";
import { compactedText } from "@/model/format";
import { personaImageUrl, pickProjectRepoAvatar } from "@/model/personas";
import type {
  AgentCaps,
  AgentKind,
  AcceptEditsMode,
  AttachmentView,
  Attention,
  BackgroundTaskView,
  Block,
  Brief,
  DeviceRole,
  DraftView,
  EnvHostState,
  EnvView,
  EscalationView,
  FireKeeperAvatarView,
  FirelinkUpdateView,
  FolderEntryView,
  FolderListView,
  HandoffState,
  HandoffView,
  HeadlessMoveMethod,
  HeadlessMovePhase,
  HeadlessMoveView,
  HubCapabilities,
  HubPluginToolApprovalView,
  HubSnapshot,
  InteractionView,
  MachineView,
  PermissionScope,
  PersonaView,
  PluginMachineStateView,
  ProjectLedgerState,
  ProjectView,
  Role,
  SessionDetail,
  SessionView,
  SessionWorktreeView,
  TaskEvidenceView,
  TaskState,
  TaskView,
  ToolCall,
  ToolKind,
  TroubleKind,
  TroubleView,
  TurnCause,
  TurnView,
  WorktreeState,
} from "@/model/types";

import { sessionKey, type Fleet } from "./fleet";
import { EMPTY_SESSION, type SessionData } from "./sessionData";
import { setupItems } from "./setup";

const ms = (v: bigint | number | undefined): number => Number(v ?? 0);

const KNOWN_AGENTS = new Set<string>(["claude", "codex", "pi", "grok", "agy"]);

const TOOL_KIND: Partial<Record<PToolKind, ToolKind>> = {
  [PToolKind.READ]: "read",
  [PToolKind.EDIT]: "edit",
  [PToolKind.RUN]: "run",
  [PToolKind.SEARCH]: "search",
  [PToolKind.WEB]: "web",
  [PToolKind.AGENT]: "agent",
  [PToolKind.TASKS]: "tasks",
};
const toolKind = (k: PToolKind): ToolKind => TOOL_KIND[k] ?? "other";

/** 「正在运行 npm test」: what the summary says it is doing (SessionSummary.activity). */
const DOING: Record<ToolKind, string> = {
  run: "正在运行",
  read: "正在读",
  edit: "正在改",
  search: "正在搜",
  web: "正在查网页",
  agent: "正在开子 agent",
  tasks: "正在更新待办",
  other: "正在用",
};

export function activityLine(s: SessionSummary): string | undefined {
  if (s.activityKind === PToolKind.UNSPECIFIED) return undefined;
  const kind = toolKind(s.activityKind);
  const subject = kind === "agent" || kind === "tasks" ? "" : s.activity.trim();
  return subject ? `${DOING[kind]} ${subject}` : DOING[kind];
}

// --- capabilities ------------------------------------------------------------

/** The efforts each agent offers when the summary does not say (iOS Controls.swift effortLevels). */
function effortLevels(agent: string): string[] {
  if (agent === "pi") return ["off", "minimal", "low", "medium", "high", "xhigh", "max"];
  return ["low", "medium", "high", "xhigh", "max"];
}

/** Claude's and Codex's modes a herdr session can switch to (docs/protocol.md §8.3). */
const LEGACY_MODES: Record<string, string[]> = {
  claude: ["default", "acceptEdits", "plan", "auto"],
  codex: ["on-request:workspace-write", "on-request:workspace-write:auto_review", "on-request:read-only"],
};

function fromAgentCaps(c: PAgentCaps): AgentCaps {
  return {
    resume: c.resume,
    fork: c.fork,
    interrupt: c.interrupt,
    steer: c.steer,
    steerWithAttachments: c.steerWithAttachments,
    queueAfterTurn: c.queueAfterTurn,
    withdrawQueued: c.withdrawQueued,
    clearQueue: c.clearQueue,
    queueSendNow: c.queueSendNow && c.steer,
    images: c.images,
    files: c.files,
    slashCommands: c.slashCommands,
    liveModelSwitch: c.liveModelSwitch,
    liveEffortSwitch: c.liveEffortSwitch,
    livePermissionSwitch: c.livePermissionSwitch,
    permissionModes: [...c.permissionModes],
    compact: c.compact,
    rewindConversation: c.rewindConversation,
    contextWindow: c.contextWindow || c.tokenUsage,
    approval: c.approval,
    // The scopes a card offers come with the card (PermissionRequest.scopes).
    approvalSessionScope: c.approval,
    approvalAlwaysScope: c.approval,
    questions: c.questions,
    planReview: c.planReview,
    customDialog: c.customDialog,
    subagents: c.subagents,
    backgroundTasks: c.backgroundTasks,
    stopSingleTask: c.stopSingleTask,
    workflows: c.workflows,
    scheduledWake: c.scheduledWake,
  };
}

/**
 * A daemon from before the runtime says no AgentCaps: what a herdr
 * session could do then, from AgentInfo.actions (docs/protocol.md §6.5–6.7;
 * no actions at all: Claude had the queue and going back, iOS Fleet.actions).
 * A plugin's environment (not herdr) only what it says.
 */
function legacyCaps(agent: string, env: Env | undefined, actions: readonly string[]): AgentCaps {
  const herdr = !env || env.hostKind === "" || env.hostKind === "herdr";
  const said = new Set(actions.length > 0 ? actions : herdr && agent === "claude" ? ["queue.send_now", "queue.withdraw", "rewind", "rewind.code"] : []);
  const known = herdr && KNOWN_AGENTS.has(agent);
  const modes = known ? (LEGACY_MODES[agent] ?? []) : [];
  return {
    resume: known,
    fork: false,
    interrupt: herdr,
    steer: false,
    steerWithAttachments: false,
    queueAfterTurn: herdr,
    withdrawQueued: said.has("queue.withdraw"),
    clearQueue: false,
    queueSendNow: false,
    images: known,
    files: known,
    slashCommands: known,
    liveModelSwitch: known,
    liveEffortSwitch: known,
    livePermissionSwitch: modes.length > 0,
    permissionModes: modes,
    compact: known,
    rewindConversation: said.has("rewind"),
    contextWindow: known,
    approval: herdr,
    approvalSessionScope: herdr,
    approvalAlwaysScope: herdr,
    questions: herdr,
    planReview: agent === "claude",
    customDialog: herdr,
    subagents: agent === "claude",
    backgroundTasks: said.has("background.stop") || said.has("background.stop_all"),
    stopSingleTask: said.has("background.stop"),
    workflows: false,
    scheduledWake: agent === "claude",
  };
}

export function capsOf(s: SessionSummary, env: Env | undefined): AgentCaps {
  const info = env?.agents.find((a) => a.kind === s.agent);
  return info?.caps ? fromAgentCaps(info.caps) : legacyCaps(s.agent, env, info?.actions ?? []);
}

// --- sessions ----------------------------------------------------------------

/** The project a session belongs to: its herdr workspace, else the last part of its directory (iOS projectName). */
export function projectOf(s: SessionSummary): string {
  const ws = s.workspaceName.trim();
  if (ws) return ws;
  return s.cwd.split(/[/\\]/u).findLast(Boolean) ?? "";
}

const ROLE: Partial<Record<SessionRole, Role>> = {
  [SessionRole.KEEPER]: "keeper",
  [SessionRole.LEADER]: "leader",
  [SessionRole.WORKER]: "worker",
  [SessionRole.FIRE_KEEPER]: "super",
};

const HANDOFF_STATE: Partial<Record<PHandoffState, HandoffState>> = {
  [PHandoffState.DRAFT]: "draft",
  [PHandoffState.SENDING]: "sending",
  [PHandoffState.SENT]: "sent",
  [PHandoffState.FAILED]: "failed",
};

export function handoffView(h: PHandoff): HandoffView {
  const smithId = h.smith?.sessionId ? sessionKey(h.smith) : undefined;
  return {
    id: h.id,
    projectId: h.projectId,
    text: h.text,
    state: HANDOFF_STATE[h.state] ?? "draft",
    createdAt: ms(h.createdAtMs),
    ...(h.error ? { error: h.error } : {}),
    ...(smithId ? { smithId } : {}),
  };
}

/**
 * Where the home page puts it, as the hub says; a hub from before briefs
 * says nothing, and then it follows the state (iOS Home.swift). A worker's
 * 「队伍里」 has no place of its own on the screens, which leave workers to
 * their Leader: it shows as working or quiet.
 */
export function attentionOf(s: SessionSummary): Attention {
  switch (s.attention) {
    case PAttention.WAITING_ON_YOU:
      return "waiting";
    case PAttention.NEW:
      return "new";
    case PAttention.RUNNING:
      return "working";
    case PAttention.QUIET:
      return "quiet";
    case PAttention.ARCHIVED:
      return "archived";
    case PAttention.TEAM:
      return s.state === SessionState.WORKING ? "working" : "quiet";
    default:
      break;
  }
  if (s.archivedAtMs > 0n || s.doneAtMs > 0n) return "archived";
  if (s.state === SessionState.NEEDS_YOU) return "waiting";
  if (s.muted) return "quiet";
  if (s.state === SessionState.WORKING) return "working";
  if (s.state === SessionState.UNREAD) return "new";
  return "quiet";
}

const TROUBLE_KIND: Partial<Record<SessionTroubleKind, TroubleKind>> = {
  [SessionTroubleKind.STALLED]: "stalled",
  [SessionTroubleKind.INTERRUPTED]: "interrupted",
};

function troubleOf(s: SessionSummary): TroubleView | undefined {
  const t = s.trouble;
  if (!t) return undefined;
  const kind = TROUBLE_KIND[t.kind];
  if (!kind) return undefined;
  const nudgedAtMs = ms(t.nudgedAtMs);
  return {
    kind,
    sinceMs: ms(t.sinceMs),
    step: t.step,
    parentTold: t.parentTold,
    ...(nudgedAtMs > 0 ? { nudgedAtMs } : {}),
    ...(t.batchId ? { batchId: t.batchId } : {}),
    ...(t.batchSize > 0 ? { batchSize: t.batchSize } : {}),
  };
}

const HEADLESS_MOVE_METHOD: Partial<Record<PHeadlessMoveMethod, HeadlessMoveMethod>> = {
  [PHeadlessMoveMethod.RESUME]: "resume",
  [PHeadlessMoveMethod.HANDOFF]: "handoff",
};

const HEADLESS_MOVE_PHASE: Partial<Record<PHeadlessMovePhase, HeadlessMovePhase>> = {
  [PHeadlessMovePhase.WAITING]: "waiting",
  [PHeadlessMovePhase.HANDOFF]: "handoff",
  [PHeadlessMovePhase.ENDING]: "ending",
  [PHeadlessMovePhase.STARTING]: "starting",
  [PHeadlessMovePhase.SUCCEEDED]: "succeeded",
  [PHeadlessMovePhase.FAILED]: "failed",
  [PHeadlessMovePhase.UNKNOWN]: "unknown",
};

const WORKTREE_STATE: Partial<Record<PWorktreeState, WorktreeState>> = {
  [PWorktreeState.ACTIVE]: "active",
  [PWorktreeState.ASK]: "ask",
  [PWorktreeState.KEPT]: "kept",
  [PWorktreeState.REMOVED]: "removed",
};

function worktreeOf(s: SessionSummary): SessionWorktreeView | undefined {
  const wt = s.worktree;
  if (!wt) return undefined;
  const dir = wt.dir.trim();
  const branch = wt.branch.trim();
  const base = wt.base.trim() || undefined;
  const repoRoot = wt.repoRoot.trim() || undefined;
  const state = WORKTREE_STATE[wt.state];
  if (!dir && !branch && !state) return undefined;
  return {
    dir,
    branch,
    ...(base ? { base } : {}),
    ...(repoRoot ? { repoRoot } : {}),
    state: state ?? "active",
  };
}

function headlessMoveOf(s: SessionSummary): HeadlessMoveView | undefined {
  const hm = s.headlessMove;
  if (!hm) return undefined;
  const targetEnvId = hm.targetEnvId.trim() || undefined;
  const offerMethod = HEADLESS_MOVE_METHOD[hm.offerMethod];
  const phase = HEADLESS_MOVE_PHASE[hm.phase];
  const method = HEADLESS_MOVE_METHOD[hm.method];
  const problem = hm.problem.trim() || undefined;
  const detail = hm.detail.trim() || undefined;
  const replacement = hm.replacement?.sessionId ? sessionKey(hm.replacement) : undefined;
  const movedFrom = hm.movedFrom?.sessionId ? sessionKey(hm.movedFrom) : undefined;
  const startedAtMs = ms(hm.startedAtMs) || undefined;
  const updatedAtMs = ms(hm.updatedAtMs) || undefined;
  if (!targetEnvId && !phase && !problem && !replacement && !movedFrom) return undefined;
  return {
    ...(targetEnvId ? { targetEnvId } : {}),
    ...(offerMethod ? { offerMethod } : {}),
    ...(phase ? { phase } : {}),
    ...(method ? { method } : {}),
    ...(hm.interrupt ? { interrupt: true } : {}),
    ...(problem ? { problem } : {}),
    ...(detail ? { detail } : {}),
    ...(phase === "failed" || hm.oldRunning ? { oldRunning: hm.oldRunning } : {}),
    ...(replacement ? { replacement } : {}),
    ...(hm.handoffUnconfirmed ? { handoffUnconfirmed: true } : {}),
    ...(startedAtMs ? { startedAtMs } : {}),
    ...(updatedAtMs ? { updatedAtMs } : {}),
    ...(movedFrom ? { movedFrom } : {}),
  };
}

function briefOf(s: SessionSummary): Brief | undefined {
  const b = s.brief;
  if (!b) return undefined;
  const goal = b.goal.trim();
  const now = b.now.trim();
  const outcome = b.outcome.trim();
  const ask = b.ask.trim();
  if (!goal && !now && !outcome && !ask) return undefined;
  return { goal, now, ...(outcome ? { outcome } : {}), ...(ask ? { ask } : {}) };
}

function fileKind(mime: string): "image" | "file" {
  return mime.startsWith("image/") ? "image" : "file";
}

/** What a card asks, in a line: its question (as iOS's cardText), else its title. */
function cardAsk(ix: Interaction): string {
  const c = ix.content;
  const words =
    c.case === "question"
      ? c.value.questions[0]?.question
      : c.case === "dialog"
        ? c.value.question || c.value.header
        : c.case === "permission"
          ? c.value.summary
          : c.case === "plan"
            ? "计划待批"
            : c.case === "form"
              ? [c.value.title.trim(), c.value.message.trim()].filter(Boolean).join("：")
              : "";
  return (words || ix.title || (c.case === "form" ? "待回答" : "")).trim();
}

/**
 * A session that waits on the user through its own card (no escalation:
 * those are the team's) asks with that card, as iOS's Home.userCard does,
 * so its row and home card can show and answer it.
 */
function ownCard(s: SessionSummary, fleet: Fleet): EscalationView | undefined {
  const key = sessionKey(s.ref);
  const waiting = [...fleet.interactions.values()]
    .filter((ix) => ix.state === InteractionState.PENDING && !ix.handledBy?.sessionId && sessionKey(ix.session) === key && interactionView(ix))
    .sort((a, b) => Number(a.createdAtMs - b.createdAtMs));
  const ix = waiting[0];
  if (!ix) return undefined;
  return { text: cardAsk(ix), card: { sessionId: key, interactionId: ix.id }, at: ms(ix.createdAtMs) || ms(s.updatedAtMs) };
}

function escalationOf(s: SessionSummary, fleet: Fleet): EscalationView | undefined {
  const e = s.escalation;
  if (!e || (!e.text.trim() && !e.interactionId)) return attentionOf(s) === "waiting" ? ownCard(s, fleet) : undefined;
  const key = sessionKey(s.ref);
  const from = e.from ? sessionKey(e.from) : "";
  // Passed up from a Leader is named; a Worker never is.
  const fromRole = fleet.sessions.get(from)?.role;
  const card = e.interactionId
    ? { sessionId: sessionKey(fleet.interactions.get(e.interactionId)?.session) || from || key, interactionId: e.interactionId }
    : undefined;
  return {
    text: e.text.trim(),
    ...(from && from !== key && fromRole !== SessionRole.WORKER ? { fromId: from } : {}),
    ...(card ? { card } : {}),
    ...(e.attachments.length ? { files: e.attachments.map((a) => ({ name: a.name, kind: fileKind(a.mime) })) } : {}),
    at: ms(e.atMs) || ms(s.updatedAtMs),
  };
}

const TODO: Record<TodoStatus, "pending" | "in_progress" | "done"> = {
  [TodoStatus.UNSPECIFIED]: "pending",
  [TodoStatus.PENDING]: "pending",
  [TodoStatus.IN_PROGRESS]: "in_progress",
  [TodoStatus.DONE]: "done",
};

export function draftView(draft: Draft | undefined): DraftView | undefined {
  return draft && { text: draft.text, deviceName: draft.deviceName, at: ms(draft.editedAtMs) };
}

/**
 * `now`: when nothing says when it last changed (a plugin may leave
 * updated_at_ms unset), the time it was seen, rather than 1970.
 * `ledgerCap`: when true, canonical `project_id` governs grouping (sessions
 * without `project_id` stay ungrouped in 独行, docs/layout.md 12.7).
 */
export function sessionView(s: SessionSummary, fleet: Fleet, now = Date.now(), ledgerCap = false): SessionView {
  const ref = s.ref;
  const env = ref ? fleet.envs.get(`${ref.machineId}/${ref.envId}`) : undefined;
  const machine = ref ? fleet.machines.get(ref.machineId) : undefined;
  const caps = capsOf(s, env);
  const efforts = s.efforts.length > 0 ? [...s.efforts] : caps.liveEffortSwitch ? effortLevels(s.agent) : [];
  const updatedAt = Math.max(ms(s.updatedAtMs), ms(s.lastTurnEndedAtMs), ms(s.turnStartedAtMs), ms(s.activitySinceMs)) || now;
  const team = s.team;
  const parent = s.parent && s.parent.sessionId ? sessionKey(s.parent) : undefined;
  const activity = s.state === SessionState.WORKING ? activityLine(s) : undefined;
  const canonicalProject = s.projectId ? fleet.projects.get(s.projectId) : undefined;
  const trouble = troubleOf(s);
  const headlessMove = headlessMoveOf(s);
  const worktree = worktreeOf(s);
  const project = ledgerCap
    ? (canonicalProject?.name || (s.projectId ? projectOf(s) : ""))
    : projectOf(s);
  const handoffs = s.handoffs.length > 0 ? s.handoffs.map(handoffView) : undefined;
  const key = sessionKey(ref);
  const repoAvatar = s.repoAvatar ? blobUrl(s.repoAvatar, key) : undefined;
  const view: SessionView = {
    id: key,
    title: s.title.trim() || s.agentTitle.trim() || project || projectOf(s),
    titleByUser: s.titleByUser,
    agentTitle: s.agentTitle || (s.titleByUser ? "" : s.title),
    project,
    ...(s.projectId ? { projectId: s.projectId } : {}),
    ...(s.repoKey ? { repoKey: s.repoKey } : {}),
    ...(repoAvatar ? { repoAvatar } : {}),
    ...(handoffs ? { handoffs } : {}),
    launcher: s.launcher || undefined,
    fireKeeperReplaces: sessionKey(s.fireKeeperReplaces) || undefined,
    fireKeeperReplacedAgent: (s.fireKeeperReplacedAgent || undefined) as AgentKind | undefined,
    fireKeeperBusy: s.state === SessionState.WORKING || s.pendingInteractions > 0 || s.queued.length > 0 || s.compacting,
    machine: machine?.name || ref?.machineId || "",
    ...(ref ? { machineId: ref.machineId, envId: ref.envId } : {}),
    ...(s.boardColumn ? { boardColumn: s.boardColumn } : {}),
    ...(s.group.trim() ? { group: s.group.trim() } : {}),
    ...(s.subgroup.trim() ? { subgroup: s.subgroup.trim() } : {}),
    ...(s.draft ? { draft: draftView(s.draft) } : {}),
    // An agent the screens have no name for keeps its own (the avatar shows its first letters).
    agent: s.agent as AgentKind,
    model: s.model,
    effort: s.effort || undefined,
    permissionMode: s.permissionMode || undefined,
    // The current model only: the list is ListModels (see the top of this file).
    models: s.model ? [s.model] : [],
    efforts,
    role: ROLE[s.role] ?? "solo",
    attention: attentionOf(s),
    emoji: s.emoji || undefined,
    brief: briefOf(s),
    escalation: escalationOf(s, fleet),
    pendingCards: s.pendingInteractions || undefined,
    parentId: parent,
    ...(s.taskId ? { taskId: s.taskId } : {}),
    ...(s.finishedAtMs ? { finishedAt: ms(s.finishedAtMs) } : {}),
    ...(s.waitingForWorkers ? { waitingForWorkers: true } : {}),
    activity,
    ...(s.lastText.trim() ? { lastText: s.lastText.trim() } : {}),
    cwd: s.cwd || undefined,
    startedAt: ms(s.turnStartedAtMs) || updatedAt,
    turnStartedAt: ms(s.turnStartedAtMs) || undefined,
    updatedAt,
    context: s.contextWindow > 0n ? { used: Number(s.contextTokens), window: Number(s.contextWindow) } : undefined,
    busyDefault: s.busyDefault === "steer" ? "steer" : "after_turn",
    caps,
    sleeping: s.sleeping || undefined,
    paneUnverified: s.hostStatus === HostStatus.PANE_UNVERIFIED || undefined,
    ended: s.hostStatus === HostStatus.NOT_RUNNING || s.doneAtMs > 0n || undefined,
    muted: s.muted,
    archived: s.archivedAtMs > 0n,
    working: s.state === SessionState.WORKING,
    ...(s.hostStatus === HostStatus.WORKING || s.hostStatus === HostStatus.BLOCKED ? { hostBusy: true } : {}),
    compacting: s.compacting,
    ...(trouble ? { trouble } : {}),
    ...(headlessMove ? { headlessMove } : {}),
    ...(s.userDriven ? { userDriven: true } : {}),
    ...(s.takenOver ? { takenOver: true } : {}),
    ...(worktree ? { worktree } : {}),
    workers: team && s.role === SessionRole.LEADER ? { total: team.workers, working: team.working, waiting: team.waiting, failed: team.failed } : undefined,
    todos: s.todos.length ? s.todos.map((t) => ({ text: t.text, status: TODO[t.status] ?? "pending", ...(t.id ? { id: t.id } : {}) })) : undefined,
    editedFiles: s.editedFiles || undefined,
    linesAdded: s.linesAdded || undefined,
    linesRemoved: s.linesRemoved || undefined,
    recent: s.recent.length ? [...s.recent] : undefined,
  };
  return view;
}

// --- interactions --------------------------------------------------------------

const SCOPE: Partial<Record<PScope, PermissionScope>> = {
  [PScope.ONCE]: "once",
  [PScope.SESSION]: "session",
  [PScope.ALWAYS]: "always",
};
const OPTION_SCOPE: Record<string, PermissionScope> = { allow_once: "once", allow_session: "session", allow_always: "always" };

// Permission cards carry the agent's own tool name, no kind: the names each
// agent uses for changing a file or running a command, herdr and runtime alike
// (Claude, Codex, Pi, ACP agents such as agy and grok).
const EDIT_TOOLS = new Set(["edit", "write", "multiedit", "notebookedit", "apply_patch", "write_file", "edit_file", "replace", "str_replace", "filechange"]);
const RUN_TOOLS = new Set(["shell", "bash", "powershell", "exec", "run_command", "execute", "commandexecution"]);

/** A permission card's tool as the screens group it: "edit", "shell", or the agent's name. */
function permissionTool(name: string): string {
  const n = name.toLowerCase();
  return EDIT_TOOLS.has(n) ? "edit" : RUN_TOOLS.has(n) ? "shell" : name;
}

/**
 * The ways a card can be allowed. A runtime agent's own options say it
 * all: only the scopes that have an allow_* option, perhaps not even once
 * (resolution.ts then names that option). Only legacy cards without options
 * fall back, as iOS
 * (Cards.swift permissionGrants): once, then the grants the agent
 * described, else 「这个会话里」 when its scopes have it; never
 * 「以后都允许」 from the scopes alone, as nothing says what it lets through.
 */
export function permissionScopes(p: PermissionRequest, via?: InteractionVia): Set<PermissionScope> {
  if (via === InteractionVia.RUNTIME || p.options.length > 0) {
    return new Set(p.options.flatMap((o) => (OPTION_SCOPE[o.kind] ? [OPTION_SCOPE[o.kind] as PermissionScope] : [])));
  }
  const scopes = new Set<PermissionScope>(["once"]);
  if (p.grants.length > 0) {
    for (const g of p.grants) {
      const v = SCOPE[g.scope];
      if (v) scopes.add(v);
    }
  } else if (p.scopes.includes(PScope.SESSION)) scopes.add("session");
  return scopes;
}

/** Whether a card still waits, and if not whether it ended with an answer the screens show. */
function settled(ix: Interaction): "pending" | "resolved" | undefined {
  if (ix.state === InteractionState.PENDING) return "pending";
  if (ix.state === InteractionState.RESOLVED) return "resolved";
  return undefined; // expired, cancelled, handed back: gone from the page
}

/** A card as the screens draw it; undefined for one no longer there or of an unknown kind. */
export function interactionView(ix: Interaction, permissionModes: readonly string[] = []): InteractionView | undefined {
  const state = settled(ix);
  if (!state) return undefined;
  const canHandBack = state === "pending" && ix.via !== InteractionVia.RUNTIME;
  const decision = ix.resolution?.decision;
  const c = ix.content;
  switch (c.case) {
    case "permission": {
      const p = c.value;
      const scopes = permissionScopes(p, ix.via);
      const order: PermissionScope[] = ["once", "session", "always"];
      const alwaysNote = p.grants.find((g) => g.scope === PScope.ALWAYS)?.note || p.options.find((o) => o.kind === "allow_always")?.scopeNote;
      const answer = decision?.case === "permission" ? decision.value : undefined;
      return {
        kind: "permission",
        id: ix.id,
        tool: permissionTool(p.toolName),
        summary: p.summary,
        ...(p.reason ? { reason: p.reason } : {}),
        scopes: order.filter((s) => scopes.has(s)),
        ...(alwaysNote ? { alwaysNote } : {}),
        ...(p.destructive || p.options.some((o) => o.destructive) ? { destructive: true } : {}),
        ...(p.destructive && p.destructiveReason ? { destructiveReason: p.destructiveReason } : {}),
        ...(p.allowRejectMessage ? { rejectWithMessage: true } : {}),
        ...(canHandBack ? { canHandBack: true } : {}),
        state: state === "pending" ? "pending" : answer?.allow ? "allowed" : "denied",
        ...(answer?.allow ? { scope: SCOPE[answer.scope] ?? "once" } : {}),
        ...(answer?.message ? { message: answer.message } : {}),
      };
    }
    case "question": {
      const answers = decision?.case === "answers" ? decision.value.answers : [];
      return {
        kind: "question",
        id: ix.id,
        questions: c.value.questions.map((q) => ({
          header: q.header,
          question: q.question,
          multiSelect: q.multiSelect,
          options: q.options.map((o) => ({
            label: o.label,
            ...(o.description ? { description: o.description } : {}),
            ...(o.preview ? { preview: o.preview } : {}),
          })),
        })),
        ...(canHandBack ? { canHandBack: true } : {}),
        state: state === "pending" ? "pending" : "answered",
        ...(state === "resolved" ? { answer: answers.map((a) => [...a.selected, ...(a.text.trim() ? [a.text.trim()] : [])].join("、")).join("；") } : {}),
      };
    }
    case "plan": {
      const answer = decision?.case === "plan" ? decision.value : undefined;
      const approved = answer ? answer.action === "approve" || (answer.action === "" && answer.approve) : false;
      const { planMarkdown, allowModeSwitch, allowedModes } = c.value;
      const acceptEditsMode = ix.via !== InteractionVia.RUNTIME || allowModeSwitch
        ? permissionModes.find((mode): mode is AcceptEditsMode =>
          (mode === "acceptEdits" || mode === "accept-edits") && (!allowedModes.length || allowedModes.includes(mode)))
        : undefined;
      return {
        kind: "plan",
        id: ix.id,
        markdown: planMarkdown,
        ...(acceptEditsMode ? { acceptEditsMode } : {}),
        ...(canHandBack ? { canHandBack: true } : {}),
        state: state === "pending" ? "pending" : approved ? "approved" : "rejected",
      };
    }
    case "dialog": {
      const d = c.value;
      const answer = decision?.case === "dialog" ? decision.value : undefined;
      return {
        kind: "dialog",
        id: ix.id,
        title: d.question || d.header || ix.title,
        ...(d.detail ? { detail: d.detail } : {}),
        options: d.options.map((o) => ({ key: o.key, label: o.label })),
        ...(canHandBack ? { canHandBack: true } : {}),
        state: state === "pending" ? "pending" : "chosen",
        ...(answer ? { chosen: d.options.find((o) => o.key === answer.optionKey)?.label ?? answer.text ?? answer.optionKey } : {}),
      };
    }
    case "form": {
      const f = c.value;
      const answer = decision?.case === "form" ? decision.value : undefined;
      const formState =
        state === "pending" ? "pending" : answer?.action === "decline" ? "declined" : answer?.action === "cancel" ? "cancelled" : "accepted";
      return {
        kind: "form",
        id: ix.id,
        title: f.title.trim() || ix.title.trim() || "表单",
        ...(f.message.trim() ? { message: f.message.trim() } : {}),
        schemaJson: f.schemaJson,
        ...(canHandBack ? { canHandBack: true } : {}),
        state: formState,
        ...(formState === "accepted" && answer?.contentJson ? { contentJson: answer.contentJson } : {}),
      };
    }
    default:
      return undefined;
  }
}

// --- turns -----------------------------------------------------------------------

const API_REASON: Record<string, string> = {
  auth: "登录过期或密钥不对",
  billing: "余额或额度不够",
  rate_limit: "被限流了",
  overloaded: "模型那边过载",
  server: "模型服务出错",
  network: "连不上模型服务",
  context: "上下文太长",
  request: "请求被拒",
};

function apiErrorText(e: ApiError | undefined, text: string): string {
  const reason = (e && API_REASON[e.kind]) || text.split("\n", 1)[0]?.trim() || "出错了";
  return `模型 API 出错：${reason}`;
}

/** A notice in a turn, by what happened (Item.notice_kind, Step.label); undefined: not shown. */
function noticeBlock(
  id: string,
  seq: number,
  kind: string,
  text: string,
  apiError: ApiError | undefined,
  compacted: Compaction | undefined,
  rawJson = "",
): Block | undefined {
  if (kind.startsWith("raw:")) {
    const payload = rawJson.trim() ? rawJson : text;
    return { kind: "rawNotice", id, event: kind.slice(4), ...(payload.trim() ? { payload } : {}) };
  }
  const t = text.trim();
  switch (kind) {
    case "interrupted": // the turn's own state says it (ui-guidelines 9.7)
    case "unchanged":
    case "wakeup": // the turn's prompt
    case "queue_add":
    case "queue_take":
    case "branch":
      return undefined;
    case "api_error":
      return { kind: "notice", id, tone: "error", text: apiErrorText(apiError, t) };
    case "error": // a failed turn without a model API error (runtime agents)
      return { kind: "notice", id, tone: "error", text: t || "这一轮出错了" };
    case "compacted": {
      const before = Number(compacted?.tokensBefore) || undefined;
      const after = Number(compacted?.tokensAfter) || undefined;
      const error = compacted?.error.trim() || undefined;
      return {
        kind: "notice",
        id,
        tone: error ? "error" : "info",
        text: error ? `上下文没压缩：${error}` : compacted ? compactedText(before, after) : "上下文压缩过了",
        compaction: { seq, manual: compacted?.manual, before, after, error },
      };
    }
    default:
      return t ? { kind: "notice", id, tone: "info", text: t } : undefined;
  }
}

const seconds = (from: number, to: number) => (from > 0 && to > from ? Math.round((to - from) / 1000) : 0);

function promptClientMsgId(t: Turn, items: ReadonlyMap<number, Item>): string | undefined {
  const from = Number(t.seqFrom);
  const to = Math.max(from, Number(t.seqTo));
  const interjectionSeqs = new Set(t.interjectionSeqs.map(Number));
  for (let seq = from; seq <= to; seq++) {
    if (interjectionSeqs.has(seq)) continue;
    const item = items.get(seq);
    if (item && item.role === PRole.USER && !item.toolUseId && item.clientMsgId) return item.clientMsgId;
  }
  return undefined;
}

function interjectionClientMsgId(seq: number, items: ReadonlyMap<number, Item>): string | undefined {
  const item = items.get(seq);
  return item && item.role === PRole.USER && !item.toolUseId && item.clientMsgId ? item.clientMsgId : undefined;
}

/** Even as the first item, these notices are events inside the turn. */
const showOpeningNotice = (kind: string): boolean => kind === "compacted" || kind.startsWith("raw:");

/** What started a turn (docs/layout.md 11.3): you, the team, or nobody (a wake-up, a background task, the agent going on). */
function causeOf(t: Turn, items: ReadonlyMap<number, Item>): { cause: TurnCause; prompt: string } {
  if (t.fromTeam) return { cause: "team", prompt: t.prompt };
  if (t.prompt.trim() || t.promptAttachments.length > 0) return { cause: "you", prompt: t.prompt };
  let kind = "";
  let text = "";
  const first = items.get(Number(t.seqFrom));
  if (first?.kind === ItemKind.NOTICE) {
    kind = first.noticeKind;
    text = first.text;
  } else {
    const step = t.steps[0];
    if (step?.kind === StepKind.NOTICE) {
      kind = step.label;
      text = step.text;
    }
  }
  if (kind === "wakeup") return { cause: "wake", prompt: text.trim() };
  if (kind === "task_notification") return { cause: "background", prompt: text.trim() };
  return { cause: "continue", prompt: showOpeningNotice(kind) ? "" : text.trim() };
}

/** The items cover the turn: its first and last are here. */
function covered(t: Turn, items: ReadonlyMap<number, Item>): boolean {
  return items.has(Number(t.seqFrom)) && items.has(Number(t.seqTo));
}

function inputDescription(json: string): string {
  try {
    const v = JSON.parse(json) as Record<string, unknown>;
    const d = v.description ?? v.prompt ?? "";
    return typeof d === "string" ? d.split("\n", 1)[0] ?? "" : "";
  } catch {
    return "";
  }
}

/** The steps that hold a seq: thinking times come from them. */
function stepAt(t: Turn, seq: number): Step | undefined {
  return t.steps.find((s) => Number(s.seqFrom) <= seq && seq <= Number(s.seqTo));
}

function attachmentView(a: Attachment, session: string, fallbackId: string): AttachmentView {
  const url = a.blobId ? blobUrl(a.blobId, session) : undefined;
  return {
    id: a.blobId || fallbackId,
    name: a.name,
    mime: a.mime || "application/octet-stream",
    ...(a.size > 0n ? { size: Number(a.size) } : {}),
    ...(a.width > 0 ? { width: a.width } : {}),
    ...(a.height > 0 ? { height: a.height } : {}),
    ...(url ? { url } : {}),
  };
}

function imageItemView(img: PImage, seq: number, session: string): AttachmentView {
  const url = img.blobId ? blobUrl(img.blobId, session) : undefined;
  return {
    id: img.blobId || `img-${seq}`,
    name: "",
    mime: img.mime || "image/png",
    ...(img.size > 0n ? { size: Number(img.size) } : {}),
    ...(img.width > 0 ? { width: img.width } : {}),
    ...(img.height > 0 ? { height: img.height } : {}),
    ...(url ? { url } : {}),
  };
}

function pushFiles(blocks: Block[], id: string, files: AttachmentView[]): void {
  if (files.length === 0) return;
  const last = blocks.at(-1);
  if (last?.kind === "files") last.files.push(...files);
  else blocks.push({ kind: "files", id, files: [...files] });
}

function mergeToolItem(call: Item, update: Item): Item {
  const result = update.kind === ItemKind.TOOL_RESULT;
  const hasDiff = update.diff || update.linesAdded || update.linesRemoved;
  return {
    ...call,
    toolName: (!result && update.toolName) || call.toolName,
    toolInput: (!result && update.toolInput) || call.toolInput,
    toolKind: (!result && update.toolKind) || call.toolKind,
    toolSummary: (!result && update.toolSummary) || call.toolSummary,
    filePath: update.filePath || call.filePath,
    ...(hasDiff ? { diff: update.diff, linesAdded: update.linesAdded, linesRemoved: update.linesRemoved } : {}),
  };
}

type SubagentBlock = Extract<Block, { kind: "subagent" }>;

function subagentState(state: string): SubagentBlock["state"] {
  return state === "running" ? "running" : state === "failed" || state === "stopped" ? "failed" : "done";
}

/** What a structured task update adds to a subagent's row (docs/protocol.md §6.7). */
function subagentFacts(task: BackgroundTask): Partial<SubagentBlock> {
  return {
    ...(task.agentType || task.agentName ? { agentType: task.agentType || task.agentName } : {}),
    ...(task.progress && task.state === "running" ? { progress: task.progress } : {}),
    ...(task.toolUses ? { toolUses: task.toolUses } : {}),
    ...(task.totalTokens ? { totalTokens: Number(task.totalTokens) } : {}),
    ...(task.foreground ? {} : { background: true }),
    ...(task.startedAtMs ? { startedAt: ms(task.startedAtMs) } : {}),
    ...(task.endedAtMs ? { endedAt: ms(task.endedAtMs) } : {}),
  };
}

/**
 * The session's task list is the latest word on each subagent (the hub merges every update, after
 * its turn too): a background one keeps running, and finishes, in the turn that started it.
 */
function withSubagentTasks(turns: TurnView[], tasks: readonly BackgroundTask[]): TurnView[] {
  const byCall = new Map(tasks.filter((b) => b.kind === "agent" && b.toolUseId).map((b) => [b.toolUseId, b]));
  if (byCall.size === 0) return turns;
  return turns.map((turn) => {
    if (!turn.blocks.some((b) => b.kind === "subagent" && b.toolUseId && byCall.has(b.toolUseId))) return turn;
    return {
      ...turn,
      blocks: turn.blocks.map((b) => {
        const task = b.kind === "subagent" && b.toolUseId ? byCall.get(b.toolUseId) : undefined;
        if (!task || b.kind !== "subagent") return b;
        const state = b.result !== undefined ? b.state : subagentState(task.state);
        const facts = subagentFacts(task);
        return { ...b, ...facts, state, ...(state === "running" ? {} : { progress: undefined }) };
      }),
    };
  });
}

function blocksFromItems(t: Turn, items: ReadonlyMap<number, Item>, running: boolean, toolOutput?: { id: string; text: string }, session = ""): Block[] {
  const from = Number(t.seqFrom);
  const to = Number(t.seqTo);
  const list: Item[] = [];
  for (let seq = from; seq <= to; seq++) {
    const item = items.get(seq);
    if (item) list.push(item);
  }
  const results = new Map<string, Item>();
  const calls = new Map<string, Item>();
  const children = new Map<string, Item[]>();
  // The latest structured update of each subagent seen in this turn (Item.background_task).
  const tasks = new Map<string, BackgroundTask>();
  for (const item of list) {
    const task = item.backgroundTask;
    if (task?.toolUseId) tasks.set(task.toolUseId, task);
    if (item.kind === ItemKind.TOOL_RESULT && item.toolUseId) results.set(item.toolUseId, item);
    if (item.kind === ItemKind.TOOL_USE && item.toolUseId) {
      const first = calls.get(item.toolUseId);
      calls.set(item.toolUseId, first ? mergeToolItem(first, item) : item);
    }
  }
  for (const raw of list) {
    if (!raw.parentToolUseId || raw.kind !== ItemKind.TOOL_USE) continue;
    const item = calls.get(raw.toolUseId) ?? raw;
    if (item.seq !== raw.seq) continue;
    const group = children.get(item.parentToolUseId);
    if (group) group.push(item);
    else children.set(item.parentToolUseId, [item]);
  }
  const interjectionAt = new Map<number, number[]>();
  t.interjectionSeqs.forEach((seq, i) => interjectionAt.set(Number(seq), [...(interjectionAt.get(Number(seq)) ?? []), i]));
  const fromTeam = new Set(t.teamInterjections);
  const promptBlobs = new Set(t.promptAttachments.map((a) => a.blobId).filter(Boolean));
  const interjFilesAt = new Map<number, AttachmentView[]>();
  t.interjectionAttachments.forEach((a, i) => {
    const s = Number(a.seq);
    interjFilesAt.set(s, [...(interjFilesAt.get(s) ?? []), attachmentView(a, session, `${t.turnId}-ja${i}`)]);
  });
  const sharedBySeq = new Map<number, AttachmentView[]>();
  t.shared.forEach((a, i) => {
    const s = Number(a.seq);
    sharedBySeq.set(s, [...(sharedBySeq.get(s) ?? []), attachmentView(a, session, `${t.turnId}-sh${i}`)]);
  });
  const seenImageBlobs = new Set<string>();

  const call = (item: Item): ToolCall => {
    const result = results.get(item.toolUseId);
    if (result) item = mergeToolItem(item, result);
    const id = item.toolUseId || `seq-${item.seq}`;
    const live = toolOutput?.id === item.toolUseId ? toolOutput.text : undefined;
    const output = result?.text ?? live;
    return {
      id,
      kind: toolKind(item.toolKind),
      summary: item.toolSummary || item.filePath || item.toolName,
      ...(item.diff ? { diff: item.diff } : {}),
      // Lines changed only once the edit went through (a Write waiting for permission changed nothing yet).
      ...(result && !result.isError && item.linesAdded ? { added: item.linesAdded } : {}),
      ...(result && !result.isError && item.linesRemoved ? { removed: item.linesRemoved } : {}),
      ...(output ? { output } : {}),
      ...(result?.isError ? { failed: true } : {}),
      ...(!result && running ? { running: true } : {}),
      ...(item.tsMs ? { startedAt: ms(item.tsMs) } : {}),
      ...(result?.tsMs ? { endedAt: ms(result.tsMs) } : {}),
    };
  };

  const blocks: Block[] = [];
  let tools: ToolCall[] | undefined;
  let pendingShared: AttachmentView[] = [];
  let sharedSeq = 0;
  const close = () => {
    tools = undefined;
    if (pendingShared.length > 0) {
      pushFiles(blocks, `${t.turnId}-sh${sharedSeq}`, pendingShared);
      pendingShared = [];
    }
  };
  for (const raw of list) {
    const item = raw.kind === ItemKind.TOOL_USE ? calls.get(raw.toolUseId) ?? raw : raw;
    if (item.seq !== raw.seq) continue;
    const seq = Number(item.seq);
    for (const i of interjectionAt.get(seq) ?? []) {
      close();
      const text = t.interjections[i] ?? "";
      const attachments = interjFilesAt.get(seq);
      const clientMsgId = interjectionClientMsgId(seq, items);
      if (fromTeam.has(i)) blocks.push({ kind: "team", id: `${t.turnId}-j${i}`, texts: [text] });
      else blocks.push({ kind: "interjection", id: `${t.turnId}-j${i}`, text, ...(attachments?.length ? { attachments } : {}), ...(clientMsgId ? { clientMsgId } : {}) });
    }
    if (item.parentToolUseId) continue; // in its subagent's block
    switch (item.kind) {
      case ItemKind.TEXT: {
        if (item.role !== PRole.ASSISTANT || !item.text.trim()) break;
        close();
        const last = blocks.at(-1);
        if (last?.kind === "text") last.text = `${last.text}\n\n${item.text}`;
        else blocks.push({ kind: "text", id: `${t.turnId}-t${seq}`, text: item.text });
        break;
      }
      case ItemKind.THINKING: {
        close();
        const step = stepAt(t, seq);
        const secs = step ? Math.round(seconds(ms(step.startedAtMs), ms(step.endedAtMs)) / Math.max(1, step.count)) : 0;
        blocks.push({ kind: "thinking", id: `${t.turnId}-th${seq}`, text: item.text, seconds: secs });
        break;
      }
      case ItemKind.TOOL_USE: {
        // Every subagent gets its own row, outside the turn's fold (design-system 6), even before its first step.
        if (item.toolKind === PToolKind.AGENT) {
          close();
          const result = results.get(item.toolUseId);
          const kids = children.get(item.toolUseId) ?? [];
          const task = tasks.get(item.toolUseId);
          const state = result ? (result.isError ? "failed" : "done") : task ? subagentState(task.state) : running ? "running" : "done";
          blocks.push({
            kind: "subagent",
            id: `${t.turnId}-a${seq}`,
            ...(item.toolUseId ? { toolUseId: item.toolUseId } : {}),
            name: item.toolSummary || item.toolName,
            task: inputDescription(item.toolInput),
            state,
            calls: kids.map(call),
            ...(result?.text ? { result: result.text } : {}),
            ...(item.tsMs ? { startedAt: ms(item.tsMs) } : {}),
            ...(result?.tsMs ? { endedAt: ms(result.tsMs) } : {}),
            ...(task ? subagentFacts(task) : {}),
          });
          break;
        }
        if (!tools) {
          tools = [];
          blocks.push({ kind: "tools", id: `${t.turnId}-tools${seq}`, calls: tools });
        }
        tools.push(call(item));
        break;
      }
      case ItemKind.IMAGE: {
        const img = item.image;
        if (!img) break;
        if ((img.blobId && promptBlobs.has(img.blobId)) || (item.role === PRole.USER && !item.toolUseId && blocks.length === 0)) break;
        close();
        if (img.blobId) seenImageBlobs.add(img.blobId);
        pushFiles(blocks, `${t.turnId}-img${seq}`, [imageItemView(img, seq, session)]);
        break;
      }
      case ItemKind.NOTICE: {
        if (seq === from && !t.prompt.trim() && !showOpeningNotice(item.noticeKind)) break; // what started it: the turn's prompt
        const block = noticeBlock(`${t.turnId}-n${seq}`, seq, item.noticeKind, item.text, item.apiError, item.compaction, item.rawJson);
        if (block) {
          close();
          blocks.push(block);
        }
        break;
      }
      default:
        break; // user words (the prompt, interjections), results, markers
    }
    const sharedHere = sharedBySeq.get(seq);
    if (sharedHere) {
      sharedBySeq.delete(seq);
      if (pendingShared.length === 0) sharedSeq = seq;
      pendingShared.push(...sharedHere);
    }
  }
  close();
  for (const [seq, files] of sharedBySeq) pushFiles(blocks, `${t.turnId}-sh${seq}`, files);
  const extraImages = t.images.filter((a) => !a.blobId || !seenImageBlobs.has(a.blobId)).map((a, i) => attachmentView(a, session, `${t.turnId}-ti${i}`));
  pushFiles(blocks, `${t.turnId}-imgs`, extraImages);
  return blocks;
}

function blocksFromSteps(t: Turn, items: ReadonlyMap<number, Item>, session = ""): Block[] {
  const blocks: Block[] = [];
  const pending = t.interjectionSeqs.map((seq, i) => ({ seq: Number(seq), i }));
  const fromTeam = new Set(t.teamInterjections);
  const interjFilesAt = new Map<number, AttachmentView[]>();
  t.interjectionAttachments.forEach((a, i) => {
    const s = Number(a.seq);
    interjFilesAt.set(s, [...(interjFilesAt.get(s) ?? []), attachmentView(a, session, `${t.turnId}-ja${i}`)]);
  });
  const unplacedShared = t.shared.map((a, i) => ({ seq: Number(a.seq), file: attachmentView(a, session, `${t.turnId}-sh${i}`) }));
  const placedShared = new Set<number>();
  const lastToolsStep = t.steps.findLastIndex((s) => s.kind === StepKind.TOOLS);
  const turnImages = t.images.map((a, i) => attachmentView(a, session, `${t.turnId}-ti${i}`));
  let imagesPlaced = false;

  const putInterjections = (before: number) => {
    while (pending.length && (pending[0]?.seq ?? Infinity) <= before) {
      const { seq, i } = pending.shift() ?? { seq: 0, i: 0 };
      const text = t.interjections[i] ?? "";
      const attachments = interjFilesAt.get(seq);
      const clientMsgId = interjectionClientMsgId(seq, items);
      blocks.push(
        fromTeam.has(i)
          ? { kind: "team", id: `${t.turnId}-j${i}`, texts: [text] }
          : { kind: "interjection", id: `${t.turnId}-j${i}`, text, ...(attachments?.length ? { attachments } : {}), ...(clientMsgId ? { clientMsgId } : {}) },
      );
    }
  };
  t.steps.forEach((step, n) => {
    putInterjections(Number(step.seqFrom));
    const id = `${t.turnId}-s${n}`;
    switch (step.kind) {
      case StepKind.TEXT:
        if (step.text.trim()) blocks.push({ kind: "text", id, text: step.text });
        break;
      case StepKind.THINKING:
        blocks.push({ kind: "thinking", id, text: "", seconds: seconds(ms(step.startedAtMs), ms(step.endedAtMs)) });
        break;
      case StepKind.TOOLS: {
        const calls: ToolCall[] = [];
        for (const tally of step.tools) {
          for (let k = 0; k < tally.count; k++) calls.push({ id: `${id}-${tally.kind}-${k}`, kind: toolKind(tally.kind), summary: step.label });
        }
        if (calls.length) blocks.push({ kind: "tools", id, calls });
        break;
      }
      case StepKind.NOTICE: {
        if (n === 0 && !t.prompt.trim() && !showOpeningNotice(step.label)) break;
        const block = noticeBlock(id, Number(step.seqFrom), step.label, step.text, step.apiError, step.compaction);
        if (block) blocks.push(block);
        break;
      }
      default:
        break;
    }
    const stepFrom = Number(step.seqFrom);
    const stepTo = Number(step.seqTo);
    const sharedHere: AttachmentView[] = [];
    unplacedShared.forEach((entry, idx) => {
      if (!placedShared.has(idx) && entry.seq >= stepFrom && entry.seq <= stepTo) {
        placedShared.add(idx);
        sharedHere.push(entry.file);
      }
    });
    if (sharedHere.length) pushFiles(blocks, `${id}-sh`, sharedHere);
    if (n === lastToolsStep && turnImages.length) {
      pushFiles(blocks, `${t.turnId}-imgs`, turnImages);
      imagesPlaced = true;
    }
  });
  putInterjections(Infinity);
  const restShared = unplacedShared.filter((_, idx) => !placedShared.has(idx)).map((e) => e.file);
  if (restShared.length) pushFiles(blocks, `${t.turnId}-sh`, restShared);
  if (!imagesPlaced && turnImages.length) pushFiles(blocks, `${t.turnId}-imgs`, turnImages);
  // A turn from before steps: its answer, whole (iOS ChatItems).
  if (!blocks.some((b) => b.kind === "text") && t.answer.trim()) blocks.push({ kind: "text", id: `${t.turnId}-answer`, text: t.answer });
  return blocks;
}

export function turnView(t: Turn, data: SessionData, seenAt: number, session = ""): TurnView {
  const running = t.state === TurnState.RUNNING;
  const live = running && data.live && (!data.live.turnId || data.live.turnId === t.turnId) ? data.live : undefined;
  const toolOutput = live?.toolUseId && live.toolOutput ? { id: live.toolUseId, text: live.toolOutput } : undefined;
  const blocks = covered(t, data.items) ? blocksFromItems(t, data.items, running, toolOutput, session) : blocksFromSteps(t, data.items, session);
  if (live?.thinking) blocks.push({ kind: "thinking", id: `${t.turnId}-live-th`, text: live.thinking, seconds: 0, streaming: true });
  if (live?.text) blocks.push({ kind: "text", id: `${t.turnId}-live`, text: live.text, streaming: true });
  const { cause, prompt } = causeOf(t, data.items);
  const clientMsgId = cause === "you" ? promptClientMsgId(t, data.items) : undefined;
  const attachments = t.promptAttachments.map((a, i) => attachmentView(a, session, `${t.turnId}-pa${i}`));
  const endedAt = ms(t.endedAtMs) || undefined;
  const digest = t.digest.replace(/^你：/u, "").trim();
  return {
    id: t.turnId,
    ...(t.launchedWorkers.length ? { launchedWorkers: t.launchedWorkers.map(sessionKey) } : {}),
    ...(t.workerNotices.length ? {
      workerNotices: t.workerNotices.map((notice) => ({
        workerId: sessionKey(notice.worker),
        outcome: notice.outcome === WorkerOutcome.DONE ? "done"
          : notice.outcome === WorkerOutcome.FAILED ? "failed"
          : notice.outcome === WorkerOutcome.NEEDS_YOU ? "needs_you"
          : notice.outcome === WorkerOutcome.STOPPED ? "stopped" : "unknown",
        at: ms(notice.atMs),
        launchTurnId: notice.launchTurnId || undefined,
      })),
    } : {}),
    seqTo: Number(t.seqTo),
    cause,
    ...(clientMsgId ? { clientMsgId } : {}),
    prompt,
    ...(attachments.length ? { attachments } : {}),
    ...(digest ? { digest } : {}),
    startedAt: ms(t.startedAtMs) || ms(t.steps[0]?.startedAtMs),
    ...(endedAt ? { endedAt } : {}),
    state: running ? "running" : t.state === TurnState.INTERRUPTED ? "interrupted" : "done",
    blocks,
    ...(!running && endedAt && endedAt > seenAt ? { unseen: true } : {}),
  };
}

// --- details and the snapshot -----------------------------------------------------

const TASK_KIND = new Map<string, BackgroundTaskView["kind"]>([
  ["agent", "agent"],
  ["monitor", "monitor"],
  ["workflow", "workflow"],
  ["schedule", "schedule"],
]);
const TASK_STATE: Record<string, BackgroundTaskView["state"]> = { running: "running", completed: "completed", failed: "failed", stopped: "stopped" };

/** A queued message's id on the screens: its place and words, which QueueAction names (docs/protocol.md §6.5). */
export function queuedId(index: number, text: string): string {
  return `${index}:${text}`;
}

export function parseQueuedId(id: string): { index: number; text: string } {
  const at = id.indexOf(":");
  return { index: Number(id.slice(0, at)), text: id.slice(at + 1) };
}

/** A card made this long after its turn's end still belongs to it (the daemon's and the hub's clocks, the end written after). */
const CARD_SLACK = 2_000;

/**
 * The turn a card came up in, by its time: the last that started before
 * it. `within`: and had not ended long before (a waiting card that came
 * after the turns here goes in the latest instead). An answered card takes
 * the nearest earlier turn anyway: a turn's end is its last item, and a
 * dialog can come up after it, between turns.
 */
function turnAt(turns: TurnView[], at: number, within: boolean): string | undefined {
  if (at <= 0) return undefined;
  for (let i = turns.length - 1; i >= 0; i--) {
    const t = turns[i];
    if (!t || t.startedAt > at) continue;
    if (!within || t.state === "running" || t.endedAt === undefined || at <= t.endedAt + CARD_SLACK) return t.id;
    return undefined;
  }
  return undefined;
}

/**
 * The cards of a session, each in the turn it came up in (by its time; the
 * protocol gives a card no turn). One still waiting with no such turn goes
 * in the latest: it is what the agent waits on now. One answered with no
 * such turn (older than the turns here) is left out, not piled into the
 * latest. `placed` keeps where each went, so an answered card stays where
 * it was. iOS shows only the waiting ones. A card its Leader handles
 * (handled_by) shows only on its own open page: the home page leaves it to
 * the Leader (docs/protocol.md §5.7).
 */
function placeCards(key: string, turns: TurnView[], fleet: Fleet, placed: Map<string, string>, open: boolean, permissionModes: readonly string[]): TurnView[] {
  const cards: Array<{ ix: Interaction; view: InteractionView }> = [];
  for (const ix of fleet.interactions.values()) {
    if (sessionKey(ix.session) !== key) continue;
    if (ix.handledBy?.sessionId && !open && ix.state === InteractionState.PENDING) continue;
    const view = interactionView(ix, permissionModes);
    if (view) cards.push({ ix, view });
  }
  if (cards.length === 0) return turns;
  cards.sort((a, b) => Number(a.ix.createdAtMs - b.ix.createdAtMs));
  if (turns.length === 0) {
    // Nobody follows the session: its waiting cards, for the home page.
    const waiting = cards.filter(({ view }) => view.state === "pending");
    if (waiting.length === 0) return turns;
    return [
      {
        id: `cards-${key}`,
        cause: "continue",
        prompt: "",
        startedAt: ms(waiting[0]?.ix.createdAtMs),
        state: "done",
        blocks: waiting.map(({ view }) => ({ kind: "interaction", id: `ix-${view.id}`, interaction: view })),
      },
    ];
  }
  const byId = new Map(turns.map((t) => [t.id, { ...t, blocks: [...t.blocks] }]));
  const last = turns.at(-1)?.id ?? "";
  for (const { ix, view } of cards) {
    let at = placed.get(view.id);
    if (!at || !byId.has(at)) {
      at = view.state === "pending" ? (turnAt(turns, ms(ix.createdAtMs), true) ?? last) : turnAt(turns, ms(ix.createdAtMs), false);
      if (!at) continue;
      placed.set(view.id, at);
    }
    byId.get(at)?.blocks.push({ kind: "interaction", id: `ix-${view.id}`, interaction: view });
  }
  return turns.map((t) => byId.get(t.id) ?? t);
}

/** A command that changed nothing (e.g. closing /model after ListModels): left out (protocol §8.3, iOS TurnView.isUnchanged). */
function isUnchangedTurn(t: Turn): boolean {
  return t.steps.length > 0 && t.steps.every((s) => s.kind === StepKind.NOTICE && s.label === "unchanged");
}

export function sessionDetail(s: SessionSummary, data: SessionData | undefined, fleet: Fleet, placed: Map<string, string>, open: boolean): SessionDetail {
  const ref = s.ref;
  const key = sessionKey(ref);
  const env = ref ? fleet.envs.get(`${ref.machineId}/${ref.envId}`) : undefined;
  const { permissionModes } = capsOf(s, env);
  const seenAt = ms(s.seenAtMs);
  const turns = withSubagentTasks(
    (data?.turns ?? []).filter((t) => !t.abandoned && !isUnchangedTurn(t)).map((t) => turnView(t, data ?? EMPTY_SESSION, seenAt, key)),
    s.background,
  );
  const suggestion = data?.live?.suggestion?.trim();
  const hasEarlier = Boolean(data && (data.hasEarlier || data.itemsCapped));
  return {
    turns: placeCards(key, turns, fleet, placed, open, permissionModes),
    ...(hasEarlier ? { hasEarlier: true } : {}),
    ...(suggestion ? { suggestions: [suggestion] } : {}),
    queued: s.queued.map((text, i) => ({ id: queuedId(i, text), text })),
    background: s.background.map((b) => {
      const description = b.description || b.summary;
      const summary = b.summary.trim();
      return {
        id: b.toolUseId,
        kind: TASK_KIND.get(b.kind) ?? "shell",
        description,
        ...(summary && summary !== description.trim() ? { summary } : {}),
        state: TASK_STATE[b.state] ?? "completed",
        startedAt: ms(b.startedAtMs),
        ...(b.endedAtMs ? { endedAt: ms(b.endedAtMs) } : {}),
        ...(b.agentType || b.agentName ? { agentType: b.agentType || b.agentName } : {}),
        ...(b.progress ? { progress: b.progress } : {}),
        ...(b.toolUses ? { toolUses: b.toolUses } : {}),
        ...(b.totalTokens ? { totalTokens: Number(b.totalTokens) } : {}),
        ...(b.report ? { report: b.report } : {}),
        ...(b.foreground ? { foreground: true } : {}),
      };
    }),
  };
}

export interface SnapshotInput {
  fleet: Fleet;
  sessions: ReadonlyMap<string, SessionData>;
  /** Sessions with a page open. */
  open: ReadonlySet<string>;
  /** Where each card was first shown; kept by the caller. */
  placed: Map<string, string>;
  hubName: string;
  connected: boolean;
  /** While not connected: when what is shown last came from the hub. */
  cachedAt?: number;
  now: number;
  role?: DeviceRole;
  serverVersion?: string;
  firelinkUpdate?: FirelinkUpdateView;
  personaWriteAvailable?: boolean;
  caps?: Partial<HubCapabilities>;
  ledgers?: ReadonlyMap<string, ProjectLedgerState>;
  pinnedOverrides?: ReadonlyMap<string, boolean>;
  plugins?: Readonly<Record<string, PluginMachineStateView>>;
  pluginApprovals?: readonly HubPluginToolApprovalView[];
  /** Sessions recently launched from this client still waiting for first output. */
  startingSessions?: ReadonlySet<string>;
}

const DEFAULT_CAPS: HubCapabilities = {
  ledger: false,
  teams: true,
  runtime: false,
  terminal: false,
  plugins: false,
  hubPlugins: false,
  addProject: false,
  removeProject: false,
  trouble: false,
  headlessMove: false,
  userLeaders: false,
  userWorkers: false,
  taskGroups: false,
};

const PROTO_TASK_STATE: Partial<Record<PTaskState, TaskState>> = {
  [PTaskState.PLANNING]: "planning",
  [PTaskState.WORKING]: "working",
  [PTaskState.WAITING]: "waiting",
  [PTaskState.REVIEW]: "review",
  [PTaskState.DONE]: "done",
  [PTaskState.FAILED]: "failed",
  [PTaskState.INTERRUPTED]: "interrupted",
};

export function projectView(p: PProject, fleet: Fleet, pinnedOverride?: boolean, repoAvatar?: string): ProjectView {
  const locations = p.locations.map((loc) => ({
    machineId: loc.machineId,
    machineName: fleet.machines.get(loc.machineId)?.name || loc.machineId,
    envId: loc.envId,
    dir: loc.dir,
  }));
  const machines = [...new Set(locations.map((l) => l.machineName).filter(Boolean))];
  const dirs = [...new Set(locations.map((l) => l.dir).filter(Boolean))];
  const pinned = pinnedOverride ?? p.pinned;
  return {
    id: p.id,
    name: p.name,
    keys: [...p.keys],
    ...(p.remote ? { remote: p.remote } : {}),
    locations,
    machines,
    dirs,
    ...(repoAvatar ? { repoAvatar } : {}),
    createdAt: ms(p.createdAtMs),
    ...(pinned ? { pinned: true } : {}),
    rev: Number(p.rev),
  };
}

export function folderEntryView(entry: PFolderEntry): FolderEntryView {
  return {
    path: entry.path,
    name: entry.name,
    git: entry.git,
    source: entry.source,
    ...(entry.usedAtMs > 0n ? { usedAt: ms(entry.usedAtMs) } : {}),
    ...(entry.projectId ? { projectId: entry.projectId } : {}),
    ...(entry.branch ? { branch: entry.branch } : {}),
    ...(entry.remote ? { remote: entry.remote } : {}),
    ...(entry.agent ? { agent: entry.agent } : {}),
  };
}

export function folderListView(list: PFolderList): FolderListView {
  return {
    folders: list.folders.map(folderEntryView),
    dir: list.dir,
    home: list.home,
    more: list.more,
  };
}

function taskEvidenceView(ev: PTaskEvidence, leaderSessionId: string): TaskEvidenceView {
  const blob = ev.blob;
  const blobId = blob?.blobId ?? "";
  const url = blobId && leaderSessionId ? blobUrl(blobId, leaderSessionId) : undefined;
  const attachment: AttachmentView = {
    id: blobId || `${ev.kind}-${ev.note}`,
    name: blob?.name || ev.kind || "证据",
    mime: blob?.mime || "application/octet-stream",
    ...(blob && blob.size > 0n ? { size: Number(blob.size) } : {}),
    ...(blob?.width ? { width: blob.width } : {}),
    ...(blob?.height ? { height: blob.height } : {}),
    ...(url ? { url } : {}),
  };
  return {
    blobId,
    attachment,
    kind: ev.kind,
    note: ev.note,
    reviewed: ev.reviewed,
  };
}

export function taskView(t: PTask): TaskView {
  return {
    id: t.id,
    projectId: t.projectId,
    goal: t.goal,
    state: PROTO_TASK_STATE[t.state] ?? "planning",
    leaderSessionId: t.leaderSessionId,
    leaderSessionIds: t.leaderSessionIds.length ? [...t.leaderSessionIds] : t.leaderSessionId ? [t.leaderSessionId] : [],
    dir: t.dir,
    ...(t.branch ? { branch: t.branch } : {}),
    acceptance: {
      criteria: (t.acceptance?.criteria ?? []).map((c) => ({ text: c.text, met: c.met })),
      tools: [...(t.acceptance?.tools ?? [])],
      evidence: (t.acceptance?.evidence ?? []).map((ev) => taskEvidenceView(ev, t.leaderSessionId)),
    },
    createdAt: ms(t.createdAtMs),
    updatedAt: ms(t.updatedAtMs),
    rev: Number(t.rev),
  };
}

function envView(e: Env, fleet: Fleet): EnvView {
  const machine = fleet.machines.get(e.machineId);
  const machineOnline = machine?.online ?? true;
  const online = e.status === EnvStatus.ONLINE && machineOnline;
  const herdr = e.hostKind === "herdr";
  const hostState: EnvHostState = online
    ? "ready"
    : machineOnline && herdr && e.status === EnvStatus.HOST_STARTING
      ? "starting"
      : "down";
  const launchable = machineOnline && (
    e.status === EnvStatus.ONLINE ||
    (herdr && (e.status === EnvStatus.HOST_DOWN || e.status === EnvStatus.HOST_STARTING))
  );
  const agentPermissionModes: Record<string, string[]> = {};
  const agentSandboxModes: Record<string, string[]> = {};
  for (const agent of e.agents) {
    if (!agent.kind) continue;
    if (agent.caps) {
      agentPermissionModes[agent.kind] = [...agent.caps.permissionModes];
      if (agent.caps.sandboxModes.length > 0) {
        agentSandboxModes[agent.kind] = [...agent.caps.sandboxModes];
      }
    } else if (herdr && KNOWN_AGENTS.has(agent.kind)) {
      agentPermissionModes[agent.kind] = LEGACY_MODES[agent.kind] ?? [];
    }
  }
  return {
    machineId: e.machineId,
    machineName: machine?.name || e.machineId,
    envId: e.envId,
    name: e.name || (e.board?.columns.length ? e.envId.replace(/^plugin:/u, "") : e.envId),
    online,
    hostState,
    launchable,
    hostKind: e.hostKind,
    ...(machine?.hubId ? { chained: true } : {}),
    caps: [...e.caps],
    ...(Object.keys(agentPermissionModes).length > 0 ? { agentPermissionModes } : {}),
    ...(Object.keys(agentSandboxModes).length > 0 ? { agentSandboxModes } : {}),
    ...(e.board?.columns.length ? {
      boardColumns: e.board.columns.map(({ id, name, terminal, droppable, confirm }) => ({ id, name, terminal, droppable, confirm })),
    } : {}),
  };
}

/** Legacy projects derived from sessions when hub lacks `ledger` capability. */
function legacyProjectsOf(sessions: SessionView[], pinnedOverrides?: ReadonlyMap<string, boolean>): ProjectView[] {
  const byName = new Map<string, { machines: Set<string>; dirs: Set<string>; sessions: SessionView[] }>();
  for (const s of sessions) {
    if (!s.project || s.role === "super") continue;
    const p = byName.get(s.project) ?? { machines: new Set(), dirs: new Set(), sessions: [] };
    if (s.machine) p.machines.add(s.machine);
    if (s.cwd) p.dirs.add(s.cwd);
    p.sessions.push(s);
    byName.set(s.project, p);
  }
  return [...byName]
    .map(([name, p]): ProjectView => {
      const pinned = pinnedOverrides?.get(name) ?? false;
      const repoAvatar = pickProjectRepoAvatar(p.sessions);
      return {
        id: name,
        name,
        keys: [],
        locations: [],
        machines: [...p.machines].sort(),
        dirs: [...p.dirs].sort(),
        ...(repoAvatar ? { repoAvatar } : {}),
        createdAt: 0,
        ...(pinned ? { pinned: true } : {}),
        rev: 0,
      };
    })
    .sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)) || a.name.localeCompare(b.name));
}

export function toSnapshot(input: SnapshotInput): HubSnapshot {
  const { fleet } = input;
  const caps: HubCapabilities = { ...DEFAULT_CAPS, ...input.caps };
  const role: DeviceRole = input.role ?? "owner";
  const summaries = [...fleet.sessions.values()];
  const details: Record<string, SessionDetail> = {};
  for (const s of summaries) {
    const key = sessionKey(s.ref);
    // A session nobody watches any more is not drawn from turns that stopped updating.
    const data = input.sessions.get(key);
    details[key] = sessionDetail(s, data?.stale ? undefined : data, fleet, input.placed, input.open.has(key));
  }
  const sessions = summaries.map((s) => {
    const view = sessionView(s, fleet, input.now, caps.ledger);
    if (input.startingSessions?.has(view.id) && !view.ended) {
      const detail = details[view.id];
      const hasOutput = Boolean(s.lastText.trim()) || Boolean(detail?.turns.some((t) => t.blocks.length > 0));
      if (!hasOutput) {
        return { ...view, starting: true };
      }
    }
    return view;
  });
  const machines: MachineView[] = [...fleet.machines.values()]
    .map((m) => {
      const check = fleet.envs.get(`${m.machineId}/native`)?.setup;
      const setup = check ? setupItems(check) : undefined;
      const newer = m.latestBuild > m.daemonBuild;
      return {
        id: m.machineId, name: m.name || m.machineId, online: m.online, ...(m.hubId ? { chained: true } : {}),
        build: Number(m.daemonBuild), latestBuild: Number(m.latestBuild), updatesItself: m.updatesItself,
        behind: m.daemonBuild > 0n && newer && (!m.updatesItself || input.now - ms(m.latestAtMs) > 40 * 60_000),
        canUpdate: role === "owner" && input.connected && m.online && m.updatesItself && newer,
        ...(setup ? { setup } : {}),
        setupProblems: setup?.filter((item) => !item.ok && item.fix).length ?? 0,
      };
    })
    .sort((a, b) => a.name.localeCompare(b.name));
  const envs: EnvView[] = [...fleet.envs.values()]
    .map((e) => envView(e, fleet))
    .sort((a, b) => a.machineName.localeCompare(b.machineName) || a.envId.localeCompare(b.envId));
  const sessionsByProjectId = new Map<string, SessionView[]>();
  if (caps.ledger) {
    for (const s of sessions) {
      if (!s.projectId) continue;
      const list = sessionsByProjectId.get(s.projectId);
      if (list) list.push(s);
      else sessionsByProjectId.set(s.projectId, [s]);
    }
  }
  const projects: ProjectView[] = caps.ledger
    ? [...fleet.projects.values()]
        .map((p) => projectView(p, fleet, input.pinnedOverrides?.get(p.id), pickProjectRepoAvatar(sessionsByProjectId.get(p.id) ?? [])))
        .sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)) || a.name.localeCompare(b.name))
    : legacyProjectsOf(sessions, input.pinnedOverrides);
  const tasks: TaskView[] = caps.ledger ? [...fleet.tasks.values()].map(taskView) : [];
  const ledgers: Record<string, ProjectLedgerState> = {};
  if (input.ledgers) {
    for (const [id, state] of input.ledgers) ledgers[id] = state;
  }
  const personas: Record<string, PersonaView> = {};
  for (const [family, p] of fleet.personas) {
    if (!p.imageId) continue;
    const url = personaImageUrl(family, p.imageId);
    if (!url) continue;
    personas[family] = {
      family,
      imageId: p.imageId,
      url,
      ...(p.size > 0n ? { size: Number(p.size) } : {}),
      ...(ms(p.updatedAtMs) ? { updatedAt: ms(p.updatedAtMs) } : {}),
    };
  }
  const fkPersona = fleet.personas.get(FIRE_KEEPER_FAMILY);
  const fireKeeperAvatar: FireKeeperAvatarView | undefined = fkPersona?.imageId
    ? {
        imageId: fkPersona.imageId,
        url: fireKeeperAvatarUrl(fkPersona.imageId),
        ...(fkPersona.size > 0n ? { size: Number(fkPersona.size) } : {}),
        ...(ms(fkPersona.updatedAtMs) ? { updatedAt: ms(fkPersona.updatedAtMs) } : {}),
      }
    : undefined;
  return {
    homeFleet: fleet,
    hub: {
      name: input.hubName,
      connected: input.connected,
      ...(!input.connected && input.cachedAt ? { cachedAt: input.cachedAt } : {}),
      role,
      caps,
      canEditPersonas: role === "owner" && Boolean(input.personaWriteAvailable),
      serverVersion: input.serverVersion,
      firelinkUpdate: role === "owner" ? input.firelinkUpdate : undefined,
    },
    now: input.now,
    ...(fireKeeperAvatar ? { fireKeeperAvatar } : {}),
    ...(Object.keys(personas).length > 0 ? { personas } : {}),
    machines,
    envs,
    boards: boardsOf(envs, input.connected ? sessions : [], (session) => ms(fleet.sessions.get(session.id)?.updatedAtMs)),
    projects,
    tasks,
    sessions,
    details,
    ledgers,
    plugins: input.plugins ? { ...input.plugins } : {},
    pluginApprovals: input.pluginApprovals ? [...input.pluginApprovals] : [],
  };
}
