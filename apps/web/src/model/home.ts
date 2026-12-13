import { sessionKey, type Fleet } from "@/net/fleet";
import {
  Attention, EnvStatus, HostStatus, InteractionState, InteractionVia, PermissionScope,
  SessionRole, SessionState, SessionTroubleKind, TodoStatus, WorktreeState,
  type Env, type Interaction, type PermissionRequest, type SessionSummary,
} from "@/protocol/bonfire/v1/types_pb";
import { isLiveOrUserTroubled } from "./trouble";
import type { HubSnapshot } from "./types";
import { WORKTREE_ASK_QUESTION } from "./worktree";

/** The Fire Keeper row used by the existing layouts, including interrupted sessions. */
export function fireKeeperForList(hub: HubSnapshot) {
  return hub.sessions.find((s) => s.role === "super" && isLiveOrUserTroubled(hub, s));
}

/** A running Fire Keeper whose pane cannot be verified (hidden, NOT ended). */
export function hiddenFireKeeperForList(hub: HubSnapshot) {
  return hub.sessions.find((s) => s.role === "super" && s.paneUnverified && !s.ended && s.attention !== "archived");
}

export type HomeMark = "error" | "needs" | "working" | "unread" | "none";
export type NeedKind = "error" | "destructive" | "approval" | "question" | "escalation" | "worktree" | "board";

export interface NeedRow {
  targetSessionId: string;
  kind: NeedKind;
  since: number;
  subtitle?: string;
  worker?: { id: string; title: string };
  interactionId?: string;
  interactionSessionId?: string;
  canAllowOnce: boolean;
}

export interface HomeProject {
  id: string;
  name: string;
  pinned: boolean;
  mark: HomeMark;
  keeperState: HomeMark;
  keeperSessionId?: string;
  runningLeaders: number;
  progress?: { done: number; total: number };
}

export interface HomeMachine {
  id: string;
  name: string;
  online: boolean;
  expandedByDefault: boolean;
  errors?: number;
  working: number;
  waiting: number;
  projects: HomeProject[];
  soloCount: number;
  soloSessionIds?: string[];
}

interface LocalSession {
  id: string;
  state: HomeMark | "offline";
  elapsedMs?: number;
  currentStep?: string;
}

interface LocalGroup {
  projectId?: string;
  projectName?: string;
  sessions: LocalSession[];
}

interface HostHealth {
  envId: string;
  state: "ready" | "starting" | "down";
  version?: string;
  error?: string;
}

export interface HomeModel {
  needYou: { visible: NeedRow[]; overflow: NeedRow[] };
  fireKeeper: { sessionId?: string; working: number; waiting: number };
  machines: HomeMachine[];
  localOverview?: {
    machineId: string;
    groups: LocalGroup[];
    health: {
      daemon?: { online: boolean; build: number; version?: string };
      herdr: HostHealth[];
      runtime: HostHealth[];
    };
  };
}

interface HomeOptions {
  now: number;
  localMachineId?: string;
  ledger: boolean;
  owner: boolean;
  worktrees: boolean;
  trouble: boolean;
  pinnedOverrides?: ReadonlyMap<string, boolean>;
  /** Cached cards can explain a row while disconnected. */
  canRespond?: boolean;
}

const NEED_PRIORITY: Record<NeedKind, number> = {
  error: 0, destructive: 0, approval: 1, question: 1, escalation: 2, worktree: 2, board: 3,
};
const MARK_PRIORITY: Record<HomeMark, number> = { error: 0, needs: 1, working: 2, unread: 3, none: 4 };
const compare = (a: string, b: string) => a < b ? -1 : a > b ? 1 : 0;
const rollup = (a: HomeMark, b: HomeMark) => MARK_PRIORITY[a] <= MARK_PRIORITY[b] ? a : b;
const singleLine = (text: string) => text.trim().split(/[\r\n\u0085\u2028\u2029]/u, 1)[0]?.trim() || undefined;
const updated = (s: SessionSummary) => Number(s.updatedAtMs || s.lastTurnEndedAtMs || s.turnStartedAtMs);
const activityAt = (s: SessionSummary) => Math.max(updated(s), Number(s.lastTurnEndedAtMs), Number(s.turnStartedAtMs), Number(s.activitySinceMs));
const archived = (s: SessionSummary) => s.attention === Attention.ARCHIVED
  || (s.attention === Attention.UNSPECIFIED && s.archivedAtMs > 0n);
const hidden = (s: SessionSummary) => s.hostStatus === HostStatus.PANE_UNVERIFIED;
const running = (s: SessionSummary) => !hidden(s) && s.hostStatus !== HostStatus.NOT_RUNNING && s.doneAtMs === 0n;
const isFireKeeper = (s: SessionSummary) => s.role === SessionRole.FIRE_KEEPER || s.ref?.sessionId === "claude:fire-keeper";
const isWorker = (s: SessionSummary) => s.role === SessionRole.WORKER;
const isTeamProject = (s: SessionSummary) => s.role === SessionRole.LEADER || s.role === SessionRole.KEEPER;

function isWaiting(s: SessionSummary): boolean {
  return s.attention === Attention.WAITING_ON_YOU
    || (s.attention === Attention.UNSPECIFIED && s.state === SessionState.NEEDS_YOU);
}

function baseMark(s: SessionSummary): HomeMark {
  if (s.attention === Attention.RUNNING
    || ((s.attention === Attention.TEAM || s.attention === Attention.UNSPECIFIED) && s.state === SessionState.WORKING)) return "working";
  if (s.attention === Attention.NEW || (s.attention === Attention.UNSPECIFIED && s.state === SessionState.UNREAD)) return "unread";
  return "none";
}

function projectName(s: SessionSummary): string {
  return s.workspaceName.trim() || s.cwd.split(/[/\\]/u).findLast(Boolean) || "";
}

/** The raw input, when it identifies a command the row can show in full. */
function commandFor(p: PermissionRequest, via: InteractionVia): string | undefined {
  const input = p.input.trim();
  if (!input || !/(bash|shell|exec|command|terminal|run)/iu.test(p.toolName)) return undefined;
  let command: string | undefined;
  try {
    const parsed: unknown = JSON.parse(input);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      const commands = Object.entries(parsed).filter(([key]) =>
        ["command", "cmd", "commandline", "command_line", "script", "argv"].includes(key.toLowerCase()));
      if (commands.length === 1) {
        const value: unknown = commands[0]?.[1];
        if (typeof value === "string") command = value.trim();
        // Joining argv would lose argument boundaries. Keep its JSON spelling.
        else if (Array.isArray(value) && value.length && value.every((arg) => typeof arg === "string")) command = JSON.stringify(value);
      }
    }
  } catch {
    // Screen cards store the command itself in both fields.
    if (via === InteractionVia.SCREEN && input === p.summary.trim()) command = input;
  }
  return command && command === singleLine(command) ? command : undefined;
}

function cardFields(ix: Interaction): Pick<NeedRow, "kind" | "subtitle" | "canAllowOnce"> {
  const c = ix.content;
  if (c.case === "permission") {
    const p = c.value;
    const destructive = p.destructive || p.options.some((option) => option.destructive);
    const once = p.options.length
      ? p.options.some((option) => option.kind === "allow_once")
      : ix.via !== InteractionVia.RUNTIME && p.scopes.includes(PermissionScope.ONCE);
    const command = commandFor(p, ix.via);
    return {
      kind: destructive ? "destructive" : "approval",
      subtitle: command ?? singleLine(p.summary || ix.title),
      canAllowOnce: !destructive && once && Boolean(command),
    };
  }
  const text = c.case === "question" ? c.value.questions[0]?.question
    : c.case === "dialog" ? c.value.question || c.value.header
    : c.case === "form" ? c.value.title || c.value.message
    : c.case === "plan" ? c.value.planMarkdown : undefined;
  return { kind: c.case === "plan" ? "approval" : "question", subtitle: singleLine(text || ix.title), canAllowOnce: false };
}

function compareRows(a: NeedRow, b: NeedRow): number {
  return NEED_PRIORITY[a.kind] - NEED_PRIORITY[b.kind] || a.since - b.since
    || compare(a.targetSessionId, b.targetSessionId) || compare(a.interactionId ?? "", b.interactionId ?? "")
    || compare(a.worker?.id ?? "", b.worker?.id ?? "");
}

function attention(
  fleet: Fleet, sessions: SessionSummary[], options: HomeOptions,
): { rows: NeedRow[]; marks: Map<string, HomeMark> } {
  const rows = new Map<string, NeedRow>();
  const marks = new Map<string, HomeMark>();
  const cards = new Map<string, Interaction[]>();
  const userCardIds = new Set<string>();
  for (const card of fleet.interactions.values()) {
    if (card.state !== InteractionState.PENDING || !card.content.case
      || (card.expiresAtMs > 0n && Number(card.expiresAtMs) <= options.now)) continue;
    const id = sessionKey(card.session);
    const list = cards.get(id) ?? [];
    list.push(card);
    cards.set(id, list);
    if (!card.handledBy?.sessionId) userCardIds.add(card.id);
  }

  // The hub writes the user-facing escalation on the Leader or Keeper.
  // Its original Worker can then be opened directly from its own row.
  const escalatedWorkers = new Set<string>();
  for (const session of sessions) {
    const escalation = session.escalation;
    if (!escalation || (!escalation.interactionId && !escalation.text.trim())) continue;
    const card = fleet.interactions.get(escalation.interactionId);
    if (card && !userCardIds.has(card.id)) continue;
    const id = sessionKey(card?.session ?? escalation.from ?? session.ref);
    const worker = fleet.sessions.get(id);
    if (worker && !hidden(worker) && worker.role === SessionRole.WORKER) escalatedWorkers.add(id);
  }
  const mark = (id: string, value: HomeMark) => marks.set(id, rollup(marks.get(id) ?? "none", value));
  const leaderOf = (s: SessionSummary) => {
    const parentId = sessionKey(s.parent);
    const parent = fleet.sessions.get(parentId);
    return isWorker(s) && parent && !hidden(parent) && parent.role === SessionRole.LEADER ? parentId : undefined;
  };
  for (const session of sessions) {
    const id = sessionKey(session.ref);
    const offer = (fields: Omit<NeedRow, "targetSessionId" | "worker">, source = session) => {
      const sourceId = sessionKey(source.ref);
      const targetSessionId = source.takenOver || escalatedWorkers.has(sourceId) ? sourceId : leaderOf(source) ?? sourceId;
      const sourceMachine = fleet.machines.get(source.ref?.machineId ?? "");
      const row: NeedRow = {
        ...fields, targetSessionId,
        canAllowOnce: options.canRespond !== false && sourceMachine?.online !== false && fields.canAllowOnce,
        ...(isWorker(source) ? { worker: { id: sourceId, title: singleLine(source.title) ?? source.ref?.sessionId ?? id } } : {}),
      };
      const old = rows.get(targetSessionId);
      if (!old || compareRows(row, old) < 0) rows.set(targetSessionId, row);
    };
    const live = running(session);
    const waiting = isWaiting(session);
    const pending = cards.get(id) ?? [];
    const trouble = options.trouble && (session.trouble?.kind === SessionTroubleKind.STALLED
      || session.trouble?.kind === SessionTroubleKind.INTERRUPTED) ? session.trouble : undefined;
    const interrupted = trouble?.kind === SessionTroubleKind.INTERRUPTED;
    const worktree = options.owner && options.worktrees && !live && session.worktree?.state === WorktreeState.ASK;
    const escalation = session.escalation;
    const plainAsk = Boolean(escalation && !escalation.interactionId && escalation.text.trim());
    const unresolvedEscalation = Boolean(escalation?.interactionId && !fleet.interactions.has(escalation.interactionId));
    const escalated = escalatedWorkers.has(id);
    const fallback = (live || session.attention === Attention.WAITING_ON_YOU)
      && waiting && session.state !== SessionState.OFFLINE && pending.length === 0
      && !trouble && !plainAsk && !escalation?.interactionId && !escalated && session.worktree?.state !== WorktreeState.ASK;
    const leader = leaderOf(session);
    if (live) mark(id, baseMark(session));
    if (trouble || (live && (session.team?.failed ?? 0) > 0)) mark(id, "error");
    if ((live && pending.length) || worktree || plainAsk || unresolvedEscalation || escalated || fallback) mark(id, "needs");
    if (leader) mark(leader, marks.get(id) ?? "none");

    if (trouble && !trouble.parentTold && (interrupted || (live && waiting))) {
      offer({
        kind: "error", since: Number(trouble.sinceMs) || updated(session),
        subtitle: interrupted ? "已中断" : "没有进展", canAllowOnce: false,
      });
    }
    for (const card of pending) {
      // Only the hub can hand a team card to the user (including on timeout).
      if (!live || card.handledBy?.sessionId || session.state === SessionState.OFFLINE) continue;
      offer({
        ...cardFields(card), since: Number(card.createdAtMs) || updated(session),
        interactionId: card.id, interactionSessionId: id,
      });
    }
    if (plainAsk || unresolvedEscalation) {
      const from = fleet.sessions.get(sessionKey(escalation?.from));
      offer({
        kind: "escalation", since: Number(escalation?.atMs) || updated(session),
        subtitle: singleLine(escalation?.text ?? "") ?? "请求协助", canAllowOnce: false,
      }, from && !hidden(from) && isWorker(from) ? from : session);
    }
    if (worktree) offer({ kind: "worktree", since: updated(session), subtitle: WORKTREE_ASK_QUESTION, canAllowOnce: false });
    // WAITING alone does not distinguish a failure from a blocked host or a missing card.
    if (fallback) {
      offer({
        kind: "question", since: updated(session),
        subtitle: singleLine(session.brief?.ask ?? "") ?? "待回答", canAllowOnce: false,
      });
    }
  }
  return { rows: [...rows.values()].sort(compareRows), marks };
}

function healthOf(envs: Env[], online: boolean | undefined, host: string): HostHealth[] {
  return envs.filter((env) => env.hostKind === host).map((env) => ({
    envId: env.envId,
    state: online === false ? "down"
      : env.status === EnvStatus.ONLINE ? "ready"
      : env.status === EnvStatus.HOST_STARTING ? "starting" : "down",
    ...(env.hostVersion ? { version: env.hostVersion } : {}),
    ...(env.error ? { error: env.error } : {}),
  }));
}

/** Derive an active space's home from the same fleet used to build its app snapshot. */
export function buildHomeModel(fleet: Fleet, options: HomeOptions): HomeModel {
  const { localMachineId, now } = options;
  const sessions = [...fleet.sessions.values()].filter((s) => s.ref?.sessionId && s.ref.machineId && !archived(s) && !hidden(s));
  const runningSessions = sessions.filter(running);
  const onBoard = (s: SessionSummary) => Boolean(fleet.envs.get(`${s.ref?.machineId}/${s.ref?.envId}`)?.board?.columns.length);
  const inHome = sessions.filter((s) => !onBoard(s));
  const { rows: sessionRows, marks } = attention(fleet, inHome, options);
  const boardWaiting = new Map<string, { count: number; since: number }>();
  for (const s of sessions) {
    if (!onBoard(s) || !isWaiting(s)) continue;
    const boardId = `${s.ref!.machineId}/${s.ref!.envId}`;
    const at = updated(s);
    const cur = boardWaiting.get(boardId);
    if (cur) {
      cur.count++;
      if (at > 0 && (cur.since === 0 || at < cur.since)) cur.since = at;
    } else {
      boardWaiting.set(boardId, { count: 1, since: at });
    }
  }
  const boardRows: NeedRow[] = [...boardWaiting.entries()].map(([boardId, info]) => ({
    targetSessionId: boardId,
    kind: "board",
    since: info.since,
    subtitle: `${info.count} 项待处理`,
    canAllowOnce: false,
  }));
  const rows = [...sessionRows, ...boardRows].sort(compareRows);
  const mark = (s: SessionSummary) => marks.get(sessionKey(s.ref)) ?? baseMark(s);
  const projectId = (s: SessionSummary): string | undefined => {
    const key = options.ledger ? s.projectId : projectName(s);
    if (key && (!options.ledger || fleet.projects.has(key))) return key;
    const parent = isWorker(s) ? fleet.sessions.get(sessionKey(s.parent)) : undefined;
    const inherited = options.ledger ? parent?.projectId : parent && projectName(parent);
    return inherited && (!options.ledger || fleet.projects.has(inherited)) ? inherited : undefined;
  };
  const projects = new Map<string, Map<string, HomeProject & { last: number }>>();
  const machines = new Map<string, HomeMachine & { last: number; seen: number; errorCount: number; soloIds: string[] }>();
  const ensureMachine = (id: string) => {
    const known = machines.get(id);
    if (known) return known;
    const machine = fleet.machines.get(id);
    const item = {
      id, name: machine?.name || id, online: machine?.online ?? false, seen: Number(machine?.lastSeenMs ?? 0n),
      expandedByDefault: false, errorCount: 0, working: 0, waiting: 0, projects: [], soloCount: 0, soloIds: [] as string[], last: 0,
    };
    machines.set(id, item);
    return item;
  };
  const ensureProject = (machineId: string, id: string) => {
    const items = projects.get(machineId) ?? new Map<string, HomeProject & { last: number }>();
    projects.set(machineId, items);
    const known = items.get(id);
    if (known) return known;
    const p = options.ledger ? fleet.projects.get(id) : undefined;
    const item: HomeProject & { last: number } = {
      id, name: p?.name || id, pinned: options.pinnedOverrides?.get(id) ?? p?.pinned ?? false,
      mark: "none", keeperState: "none", runningLeaders: 0, last: Number(p?.createdAtMs ?? 0n),
    };
    ensureMachine(machineId);
    items.set(id, item);
    return item;
  };
  for (const machine of fleet.machines.values()) ensureMachine(machine.machineId);
  for (const env of fleet.envs.values()) {
    const machine = ensureMachine(env.machineId);
    if (!fleet.machines.has(env.machineId) && env.status === EnvStatus.ONLINE) machine.online = true;
  }
  if (options.ledger) {
    for (const p of fleet.projects.values()) for (const loc of p.locations) {
      if (loc.machineId) ensureProject(loc.machineId, p.id);
    }
  }
  const userTroubled = (s: SessionSummary) =>
    options.trouble
    && !s.trouble?.parentTold
    && (s.trouble?.kind === SessionTroubleKind.STALLED || s.trouble?.kind === SessionTroubleKind.INTERRUPTED);
  for (const session of inHome) {
    const machine = ensureMachine(session.ref!.machineId);
    machine.last = Math.max(machine.last, activityAt(session));
    const live = running(session);
    if (live && baseMark(session) === "working") machine.working++;
    if (userTroubled(session)) machine.errorCount++;
    if (isFireKeeper(session)) continue;
    const pid = projectId(session);
    const team = isTeamProject(session) || isWorker(session);
    if (pid && team) {
      const item = ensureProject(machine.id, pid);
      item.last = Math.max(item.last, activityAt(session));
      item.mark = rollup(item.mark, mark(session));
      if (session.role === SessionRole.KEEPER) {
        item.keeperState = rollup(item.keeperState, mark(session));
        const id = sessionKey(session.ref);
        if (live && (!item.keeperSessionId || compare(id, item.keeperSessionId) < 0)) item.keeperSessionId = id;
      }
      if (live && session.role === SessionRole.LEADER) item.runningLeaders++;
      if (live && session.todos.length) {
        const progress = item.progress ?? { done: 0, total: 0 };
        progress.total += session.todos.length;
        progress.done += session.todos.filter((todo) => todo.status === TodoStatus.DONE).length;
        item.progress = progress;
      }
    } else if ((live || userTroubled(session)) && !isWorker(session)) {
      machine.soloCount++;
      machine.soloIds.push(sessionKey(session.ref));
    }
  }
  for (const row of rows) {
    const machineId = row.kind === "board"
      ? fleet.envs.get(row.targetSessionId)?.machineId
      : fleet.sessions.get(row.targetSessionId)?.ref?.machineId;
    if (machineId) ensureMachine(machineId).waiting++;
  }
  const local = localMachineId && !fleet.machines.get(localMachineId)?.hubId ? localMachineId : undefined;
  const sorted = [...machines.values()].sort((a, b) =>
    Number(b.id === local) - Number(a.id === local) || Number(b.online) - Number(a.online)
    || (b.last || b.seen) - (a.last || a.seen) || compare(a.id, b.id));
  const phoneDefault = local ? undefined : sorted.find((machine) => machine.online && machine.last > 0)?.id;

  const fireKeeper = runningSessions.filter(isFireKeeper).sort((a, b) =>
    activityAt(b) - activityAt(a) || compare(sessionKey(a.ref), sessionKey(b.ref)))[0];
  const model: HomeModel = {
    needYou: { visible: rows.slice(0, 3), overflow: rows.slice(3) },
    fireKeeper: {
      ...(fireKeeper ? { sessionId: sessionKey(fireKeeper.ref) } : {}),
      working: inHome.filter((s) => running(s) && baseMark(s) === "working").length,
      waiting: rows.length,
    },
    machines: sorted.map(({ last: _last, seen: _seen, errorCount, soloIds, ...machine }) => ({
      ...machine,
      ...(errorCount > 0 ? { errors: errorCount } : {}),
      expandedByDefault: machine.id === local || machine.id === phoneDefault || machine.waiting > 0,
      projects: [...(projects.get(machine.id)?.values() ?? [])]
        .sort((a, b) => Number(b.pinned) - Number(a.pinned) || b.last - a.last || compare(a.id, b.id))
        .map(({ last: _projectLast, ...project }) => project),
      ...(soloIds.length ? { soloSessionIds: [...soloIds].sort(compare) } : {}),
    })),
  };
  if (local) {
    const groups = new Map<string, LocalGroup>();
    for (const session of runningSessions) {
      if (session.ref?.machineId !== local) continue;
      const pid = projectId(session);
      const group = groups.get(pid ?? "") ?? {
        ...(pid ? { projectId: pid, projectName: fleet.projects.get(pid)?.name || pid } : {}), sessions: [],
      };
      const start = Number(session.turnStartedAtMs);
      const step = singleLine(session.activity || session.brief?.now || "");
      group.sessions.push({
        id: sessionKey(session.ref), state: session.state === SessionState.OFFLINE ? "offline" : mark(session),
        ...(start > 0 ? { elapsedMs: Math.max(0, now - start) } : {}),
        ...(step ? { currentStep: step } : {}),
      });
      groups.set(pid ?? "", group);
    }
    const machine = fleet.machines.get(local);
    const envs = [...fleet.envs.values()].filter((env) => env.machineId === local).sort((a, b) => compare(a.envId, b.envId));
    model.localOverview = {
      machineId: local,
      groups: [...groups.values()].sort((a, b) => compare(a.projectId ?? "\uffff", b.projectId ?? "\uffff")).map((group) => ({
        ...group, sessions: group.sessions.sort((a, b) => compare(a.id, b.id)),
      })),
      health: {
        ...(machine ? { daemon: {
          online: machine.online, build: Number(machine.daemonBuild),
          ...(machine.daemonVersion ? { version: machine.daemonVersion } : {}),
        } } : {}),
        herdr: healthOf(envs, machine?.online, "herdr"),
        runtime: healthOf(envs, machine?.online, "runtime"),
      },
    };
  }
  return model;
}
