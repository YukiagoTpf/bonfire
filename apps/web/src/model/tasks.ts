// Platform-neutral task view model contract shared by web, desktop, Android,
// and iOS (docs/multiplatform.md 4.3, docs/design-system.md 4.2, docs/layout.md 13).
//
// No React, no layout imports, and no platform-specific words beyond the
// canonical state words. Derived-rule vectors live in testdata/task-model/vectors.json.

import { homeSessions } from "./boards";
import { lastWords, projectById, sessionProjectKey } from "./selectors";
import { activeTrouble, hasUserTrouble } from "./trouble";
import type { HubSnapshot, InteractionView, SessionView, TaskView } from "./types";
import { hasWorktreeAsk } from "./worktree";

export type TaskViewState = "error" | "needs" | "working" | "new" | "idle" | "done";
export type WorkerViewState = "error" | "needs" | "working" | "stopped" | "done";
export type TaskNeedKind = "approval" | "plan" | "question" | "trouble" | "worktree";
export type TaskNeedLabel = "待批准" | "计划待批" | "待回答";

export interface WorkerCounts {
  total: number;
  /** Active work or attention: error + needs + working. */
  live: number;
  error: number;
  needs: number;
  working: number;
  stopped: number;
  done: number;
}

export interface TaskWorkerEntry {
  id: string;
  parentLeaderId: string;
  taskId: string;
  title: string;
  state: WorkerViewState;
  /** True once done; collapsed into 「已完成 N」 in lists. */
  closed: boolean;
  /** True when the Worker still needs attention or is running (error | needs | working). */
  live: boolean;
  elapsedSec: number;
  latestLine: string;
}

export interface TaskEntry {
  /** Canonical TaskView.id, or synthetic `session:<leaderId>` on legacy hubs without TaskView. */
  id: string;
  projectId?: string;
  projectName?: string;
  machineId?: string;
  title: string;
  /** True when started by a project Keeper rather than directly by the user. */
  byKeeper: boolean;
  /** Active Leaders in join order (Task.leaderSessionIds); falls back to allLeaderIds when done. */
  leaderIds: string[];
  /** All Leaders ever linked to the task (including individually finished ones). */
  allLeaderIds: string[];
  /** Visible Workers across all Leaders of this task, ordered error > needs > working > stopped > done. */
  workers: TaskWorkerEntry[];
  counts: WorkerCounts;
  state: TaskViewState;
  waitingForWorkers: boolean;
  branch?: string;
  diff?: { added: number; removed: number };
  previewLine: string;
  lastActivityAt: number;
  done: boolean;
}

export interface TaskNeedEntry {
  key: string;
  kind: TaskNeedKind;
  label: TaskNeedLabel;
  title: string;
  taskId?: string;
  taskTitle?: string;
  projectId?: string;
  sessionId: string;
  leaderId?: string;
  isWorker: boolean;
  since: number;
}

export interface TaskCapabilities {
  canTaskGroups: boolean;
  canUserLeaders: boolean;
  canUserWorkers: boolean;
  canFinish: boolean;
  canAddLeader: boolean;
  canAddWorker: boolean;
}

export interface TaskModelOptions {
  /** Optimistically hidden during the 5 s Finish undo window (multiplatform 5.1, layout 13.8). */
  finishingTaskIds?: ReadonlySet<string>;
  finishingSessionIds?: ReadonlySet<string>;
  /** Include this Fire Keeper's asks in the same queue on the phone home screen. */
  fireKeeperId?: string;
}

export interface TaskModel {
  /** Active tasks ordered error > needs > working > new > idle, then lastActivityAt desc, then id asc. */
  tasks: TaskEntry[];
  /** Finished tasks ordered lastActivityAt desc, then id asc. */
  doneTasks: TaskEntry[];
  /** Actionable items in design-system 4.3 priority order, oldest first within each tier. */
  needs: TaskNeedEntry[];
}

const WORKER_RANK: Record<WorkerViewState, number> = {
  error: 0,
  needs: 1,
  working: 2,
  stopped: 3,
  done: 4,
};

const TASK_RANK: Record<TaskViewState, number> = {
  error: 0,
  needs: 1,
  working: 2,
  new: 3,
  idle: 4,
  done: 5,
};

const EMPTY_SET: ReadonlySet<string> = new Set();

/** Code-unit order matching Swift `<` so both platforms break ties identically. */
const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

function singleLine(text: string | undefined): string {
  if (!text) return "";
  return text.trim().split(/[\r\n\u0085\u2028\u2029]/u, 1)[0]?.trim() ?? "";
}

function singleLinePlain(text: string | undefined): string {
  return singleLine(text).replace(/[*`#>_]/gu, "").trim();
}

export function taskSessionTitle(session: SessionView): string {
  if (session.role === "super") return "Fire Keeper";
  if (session.role === "keeper") {
    if (session.project) return `${session.project} Keeper`;
    return (session.titleByUser ? session.title : session.brief?.goal || session.title).trim() || "Keeper";
  }
  return (session.titleByUser ? session.title : session.brief?.goal || session.title).trim() || session.id;
}

export function taskCapabilities(hub: HubSnapshot): TaskCapabilities {
  const owner = hub.hub.role === "owner";
  const canTaskGroups = owner && Boolean(hub.hub.caps.taskGroups);
  const canUserLeaders = owner && Boolean(hub.hub.caps.userLeaders);
  const canUserWorkers = owner && Boolean(hub.hub.caps.userWorkers);
  return {
    canTaskGroups,
    canUserLeaders,
    canUserWorkers,
    canFinish: canTaskGroups,
    canAddLeader: canTaskGroups && canUserLeaders,
    canAddWorker: canUserWorkers,
  };
}

/** Pending user-facing interactions for a session (excludes Leader-handled and expired cards). */
export function pendingInteractionsOf(hub: HubSnapshot, sessionId: string): InteractionView[] {
  const out: InteractionView[] = [];
  for (const turn of hub.details[sessionId]?.turns ?? []) {
    for (const block of turn.blocks) {
      if (block.kind !== "interaction" || block.interaction.state !== "pending") continue;
      const wire = hub.homeFleet?.interactions.get(block.interaction.id);
      if (wire) {
        if (wire.handledBy?.sessionId) continue;
        if (wire.expiresAtMs > 0n && Number(wire.expiresAtMs) <= hub.now) continue;
      }
      out.push(block.interaction);
    }
  }
  return out;
}

function lastTurn(hub: HubSnapshot, sessionId: string) {
  return hub.details[sessionId]?.turns.at(-1);
}

export function lastTurnFailed(hub: HubSnapshot, session: SessionView): boolean {
  const turn = lastTurn(hub, session.id);
  return Boolean(turn?.blocks.some((b) => b.kind === "notice" && b.tone === "error"));
}

function lastTurnErrorLine(hub: HubSnapshot, session: SessionView): string {
  const turn = lastTurn(hub, session.id);
  const notice = turn?.blocks.findLast((b) => b.kind === "notice" && b.tone === "error");
  if (notice?.kind === "notice") return singleLine(notice.text);
  return "";
}

function lastTurnInterrupted(hub: HubSnapshot, session: SessionView): boolean {
  return lastTurn(hub, session.id)?.state === "interrupted";
}

export function isSessionFinished(
  session: SessionView,
  finishingSessionIds: ReadonlySet<string> = EMPTY_SET,
  hub?: HubSnapshot,
): boolean {
  // Live snapshots fold done_at_ms and NOT_RUNNING into ended. Only the timestamp finishes a Leader.
  const doneAt = session.doneAt ?? hub?.homeFleet?.sessions.get(session.id)?.doneAtMs ?? 0;
  return (
    finishingSessionIds.has(session.id) ||
    session.finishedAt != null ||
    (session.role === "leader" && doneAt > 0) ||
    session.attention === "archived" ||
    Boolean(session.archived)
  );
}

export function isSessionBusy(session: SessionView): boolean {
  if (session.ended || isSessionFinished(session)) return false;
  return session.attention === "working" || Boolean(session.starting) || Boolean(session.working);
}

function rawActivity(hub: HubSnapshot, session: SessionView): string {
  const wire = hub.homeFleet?.sessions.get(session.id);
  if (wire) return singleLine(wire.activity);
  return singleLine(session.activity);
}

function interactionLabel(interaction: InteractionView): { kind: TaskNeedKind; label: TaskNeedLabel } {
  if (interaction.kind === "permission") return { kind: "approval", label: "待批准" };
  if (interaction.kind === "plan") return { kind: "plan", label: "计划待批" };
  return { kind: "question", label: "待回答" };
}

function interactionSummary(interaction: InteractionView): string {
  if (interaction.kind === "permission") return singleLine(interaction.summary);
  if (interaction.kind === "question") return singleLine(interaction.questions[0]?.question);
  if (interaction.kind === "plan") return "计划待批";
  if (interaction.kind === "dialog") return singleLine(interaction.title);
  return singleLine(interaction.title || interaction.message);
}

function cardSince(hub: HubSnapshot, session: SessionView, cardId: string): number {
  const wire = hub.homeFleet?.interactions.get(cardId);
  if (wire && wire.createdAtMs > 0n) return Number(wire.createdAtMs);
  const turn = (hub.details[session.id]?.turns ?? []).find((t) =>
    t.blocks.some((b) => b.kind === "interaction" && b.interaction.id === cardId),
  );
  return turn?.startedAt ?? session.escalation?.at ?? session.updatedAt;
}

function sessionNeedsNow(
  hub: HubSnapshot,
  session: SessionView,
  finishingSessionIds: ReadonlySet<string>,
): boolean {
  if (session.paneUnverified || isSessionFinished(session, finishingSessionIds, hub)) return false;
  if (hasUserTrouble(hub, session) || hasWorktreeAsk(hub, session)) return true;
  if (session.ended) return false;
  if (pendingInteractionsOf(hub, session.id).length > 0) return true;
  return session.attention === "waiting" || (session.pendingCards ?? 0) > 0;
}

export interface OtherSessionSummary {
  counts: Pick<WorkerCounts, "error" | "needs" | "working">;
  expandedByDefault: boolean;
  previewIds: string[];
}

/** One mark per session, even when it has several pending interactions. */
export function otherSessionState(hub: HubSnapshot, session: SessionView): "error" | "needs" | "working" | "idle" {
  if (lastTurnFailed(hub, session) || (session.workers?.failed ?? 0) > 0) return "error";
  if (sessionNeedsNow(hub, session, EMPTY_SET)) return "needs";
  if (isSessionBusy(session)) return "working";
  return "idle";
}

/** Layout 13.1 keeps the full order for search and the all-sessions list. */
export function groupOtherSessions(hub: HubSnapshot, sessions: readonly SessionView[]) {
  const counts = { error: 0, needs: 0, working: 0 };
  const rows = sessions.map((session) => {
    const state = otherSessionState(hub, session);
    if (state !== "idle") counts[state]++;
    return { id: session.id, state, lastActivityAt: Math.max(session.updatedAt, session.turnStartedAt ?? 0) };
  });
  const otherSessionIds = sortTasksByPriority(rows).map((row) => row.id);
  const otherSessionSummary: OtherSessionSummary = {
    counts,
    expandedByDefault: counts.error + counts.needs + counts.working > 0,
    previewIds: otherSessionIds.slice(0, 5),
  };
  return { otherSessionIds, otherSessionSummary };
}

export function workerStateOf(
  hub: HubSnapshot,
  worker: SessionView,
  finishingSessionIds: ReadonlySet<string> = EMPTY_SET,
): WorkerViewState {
  if (isSessionFinished(worker, finishingSessionIds)) return "done";
  if (lastTurnFailed(hub, worker)) return "error";
  const trouble = activeTrouble(hub, worker);
  if (trouble?.kind === "interrupted" || lastTurnInterrupted(hub, worker)) return "stopped";
  if (sessionNeedsNow(hub, worker, finishingSessionIds)) return "needs";
  if (isSessionBusy(worker)) return "working";
  return "done";
}

function workerLatestLine(hub: HubSnapshot, worker: SessionView, state: WorkerViewState): string {
  if (state === "error") {
    return lastTurnErrorLine(hub, worker) || singleLinePlain(worker.lastText) || singleLinePlain(worker.brief?.now) || "出错";
  }
  if (state === "needs") {
    const card = pendingInteractionsOf(hub, worker.id)[0];
    if (card) return interactionSummary(card) || singleLine(worker.brief?.ask) || "待批准";
    return singleLine(worker.brief?.ask) || singleLine(worker.escalation?.text) || "待批准";
  }
  if (state === "working") {
    return rawActivity(hub, worker) || singleLine(worker.recent?.at(-1)) || singleLinePlain(worker.brief?.now);
  }
  if (state === "stopped") return "";
  return singleLinePlain(worker.lastText) || lastWords(hub, worker.id) || singleLinePlain(worker.brief?.now);
}

function workerElapsedSec(hub: HubSnapshot, worker: SessionView, state: WorkerViewState): number {
  const start = worker.turnStartedAt ?? worker.updatedAt;
  const end = state === "working" ? hub.now : Math.max(worker.updatedAt, start);
  return Math.max(0, Math.floor((end - start) / 1000));
}

export function workerCountsOf(workers: readonly Pick<TaskWorkerEntry, "state">[]): WorkerCounts {
  let error = 0;
  let needs = 0;
  let working = 0;
  let stopped = 0;
  let done = 0;
  for (const w of workers) {
    if (w.state === "error") error++;
    else if (w.state === "needs") needs++;
    else if (w.state === "working") working++;
    else if (w.state === "stopped") stopped++;
    else done++;
  }
  return {
    total: workers.length,
    live: error + needs + working,
    error,
    needs,
    working,
    stopped,
    done,
  };
}

/** True when a Leader finished its turn while its Workers are still active (design-system 4.2, layout 13.5). */
export function leaderWaitingForWorkers(
  hub: HubSnapshot,
  leader: SessionView,
  workers?: readonly Pick<TaskWorkerEntry, "parentLeaderId" | "closed" | "live">[],
): boolean {
  if (leader.role !== "leader" || leader.ended || isSessionFinished(leader, EMPTY_SET, hub)) {
    return false;
  }
  if (isSessionBusy(leader)) return false;
  if (leader.waitingForWorkers) return true;
  if (workers) return workers.some((w) => w.parentLeaderId === leader.id && !w.closed && w.live);
  if ((leader.workers?.working ?? 0) + (leader.workers?.waiting ?? 0) > 0) return true;
  return hub.sessions.some(
    (s) =>
      s.role === "worker" &&
      s.parentId === leader.id &&
      !s.paneUnverified &&
      !s.ended &&
      !isSessionFinished(s) &&
      (s.attention === "working" || s.attention === "waiting" || Boolean(s.starting)),
  );
}

/** Sort active tasks: error > needs > working > new > idle, then lastActivityAt desc, then id asc. */
export function sortTasksByPriority<T extends { state: TaskViewState; lastActivityAt: number; id: string }>(
  tasks: readonly T[],
): T[] {
  return [...tasks].sort(
    (a, b) =>
      TASK_RANK[a.state] - TASK_RANK[b.state] ||
      b.lastActivityAt - a.lastActivityAt ||
      compare(a.id, b.id),
  );
}

function aggregateDiff(task: TaskView | undefined, leaders: readonly SessionView[]): { added: number; removed: number } | undefined {
  if (task?.edits && task.edits.length > 0) {
    let added = 0;
    let removed = 0;
    for (const e of task.edits) {
      added += e.added;
      removed += e.removed;
    }
    return added + removed > 0 ? { added, removed } : undefined;
  }
  let added = 0;
  let removed = 0;
  for (const leader of leaders) {
    added += leader.linesAdded ?? 0;
    removed += leader.linesRemoved ?? 0;
  }
  return added + removed > 0 ? { added, removed } : undefined;
}

function taskPreviewLine(
  hub: HubSnapshot,
  leaders: readonly SessionView[],
  workers: readonly TaskWorkerEntry[],
  finishingSessionIds: ReadonlySet<string>,
  done: boolean,
): string {
  if (!done) {
    for (const leader of leaders) {
      if (isSessionFinished(leader, finishingSessionIds, hub)) continue;
      const card = pendingInteractionsOf(hub, leader.id)[0];
      if (card) return interactionLabel(card).label;
    }
    const primary = leaders[0];
    if (primary && isSessionBusy(primary)) {
      const step = rawActivity(hub, primary);
      if (step) return step;
    }
    const openWorkers = workers.filter((w) => !w.closed);
    const pressing =
      openWorkers.find((w) => w.state === "error") ??
      openWorkers.find((w) => w.state === "needs") ??
      openWorkers.find((w) => w.state === "working");
    if (pressing) {
      if (pressing.state === "needs") {
        const card = pendingInteractionsOf(hub, pressing.id)[0];
        const label = card ? interactionLabel(card).label : "待批准";
        return `${pressing.title} · ${label}`;
      }
      if (pressing.state === "error") {
        return `${pressing.title} · ${pressing.latestLine || "出错"}`;
      }
      if (pressing.latestLine) return pressing.latestLine;
    }
  }
  const primary = leaders[0];
  for (const leader of leaders) {
    const excerpt = singleLinePlain(leader.lastText) || lastWords(hub, leader.id);
    if (excerpt) return excerpt;
  }
  return singleLinePlain(primary?.brief?.now);
}

function leaderIsKeeperStarted(hub: HubSnapshot, leader: SessionView): boolean {
  if (leader.userDriven) return false;
  const parent = leader.parentId ? hub.sessions.find((s) => s.id === leader.parentId) : undefined;
  return parent?.role === "keeper";
}

// A destructive approval still opens the ordinary approval UI. Keep priority out of the shared JSON.
type RankedNeed = { priority: number; entry: TaskNeedEntry };

function needPriority(kind: TaskNeedKind | "error" | "destructive" | "escalation"): number {
  if (kind === "error" || kind === "destructive") return 0;
  if (kind === "approval" || kind === "plan" || kind === "question") return 1;
  if (kind === "escalation" || kind === "trouble" || kind === "worktree") return 2;
  return 3;
}

function collectSessionNeeds(
  hub: HubSnapshot,
  session: SessionView,
  meta: { taskId?: string; taskTitle?: string; projectId?: string; leaderId?: string; taskDone?: boolean },
  finishingSessionIds: ReadonlySet<string>,
  out: RankedNeed[],
) {
  if (session.paneUnverified || finishingSessionIds.has(session.id)) return;
  const finished = meta.taskDone || isSessionFinished(session, finishingSessionIds, hub);
  // A completed Leader can still have a worktree decision (layout 12.11), but no pending turn cards.
  const worktreeAsk = !session.archived && hasWorktreeAsk(hub, session);
  if (finished && (session.role !== "leader" || !worktreeAsk)) return;

  const isWorker = session.role === "worker";
  const failed = !finished && lastTurnFailed(hub, session);
  const add = (
    fields: Pick<TaskNeedEntry, "key" | "kind" | "label" | "since">,
    source: TaskNeedKind | "destructive" | "escalation" = fields.kind,
  ) => {
    out.push({
      priority: needPriority(failed ? "error" : source),
      entry: {
        ...fields,
        title: isWorker ? taskSessionTitle(session) : meta.taskTitle || taskSessionTitle(session),
        ...(meta.taskId ? { taskId: meta.taskId } : {}),
        ...(meta.taskTitle ? { taskTitle: meta.taskTitle } : {}),
        ...(meta.projectId ? { projectId: meta.projectId } : {}),
        ...(meta.leaderId ? { leaderId: meta.leaderId } : {}),
        sessionId: session.id,
        isWorker,
      },
    });
  };

  const cards = finished ? [] : pendingInteractionsOf(hub, session.id);
  if (cards.length > 0) {
    for (const card of cards) {
      const { kind, label } = interactionLabel(card);
      add(
        { key: `${session.id}:${card.id}`, kind, label, since: cardSince(hub, session, card.id) },
        card.kind === "permission" && card.destructive ? "destructive" : kind,
      );
    }
    return;
  }
  if (!finished && hasUserTrouble(hub, session)) {
    add({
      key: `${session.id}:trouble`,
      kind: "trouble",
      label: "待回答",
      since: session.trouble?.sinceMs ?? session.updatedAt,
    });
    return;
  }
  if (worktreeAsk) {
    add({ key: `${session.id}:worktree`, kind: "worktree", label: "待回答", since: session.updatedAt });
    return;
  }
  if (!session.ended && (session.attention === "waiting" || (session.pendingCards ?? 0) > 0)) {
    if (session.role === "leader" && session.escalation?.card) {
      const cardOwner = hub.sessions.find((s) => s.id === session.escalation?.card?.sessionId);
      if (cardOwner?.role === "worker" && !cardOwner.paneUnverified) return;
    }
    const kind = isWorker ? "approval" : "question";
    add(
      {
        key: `${session.id}:waiting`,
        kind,
        label: isWorker ? "待批准" : "待回答",
        since: session.escalation?.at ?? session.updatedAt,
      },
      session.escalation ? "escalation" : kind,
    );
  }
}

/**
 * Derives the platform-neutral TaskModel from a HubSnapshot.
 * Groups Leaders by Task.leaderSessionIds / Session.taskId (falling back to one
 * synthetic task per Leader on legacy hubs), attaches Workers by parent Leader,
 * computes task/worker states, counts, preview lines, waitingForWorkers, and needs.
 */
export function buildTaskModel(hub: HubSnapshot, options: TaskModelOptions = {}): TaskModel {
  const finishingTaskIds = options.finishingTaskIds ?? EMPTY_SET;
  const finishingSessionIds = options.finishingSessionIds ?? EMPTY_SET;

  const visibleSessions = homeSessions(hub).filter((s) => !s.paneUnverified);
  const allLeaders = visibleSessions.filter((s) => s.role === "leader");
  const visibleWorkers = visibleSessions.filter((s) => s.role === "worker");
  const leaderById = new Map(allLeaders.map((s) => [s.id, s]));

  interface RawGroup {
    id: string;
    task?: TaskView;
    leaders: SessionView[];
  }
  const rawGroups: RawGroup[] = [];
  const claimedLeaders = new Set<string>();

  for (const task of hub.tasks) {
    const orderedIds = task.leaderSessionIds?.length
      ? task.leaderSessionIds
      : task.leaderSessionId
        ? [task.leaderSessionId]
        : [];
    const members: SessionView[] = [];
    for (const lid of orderedIds) {
      const leader = leaderById.get(lid);
      if (leader && !claimedLeaders.has(leader.id)) {
        members.push(leader);
        claimedLeaders.add(leader.id);
      }
    }
    const extra = allLeaders
      .filter((s) => s.taskId === task.id && !claimedLeaders.has(s.id))
      .sort((a, b) => a.updatedAt - b.updatedAt || compare(a.id, b.id));
    for (const leader of extra) {
      members.push(leader);
      claimedLeaders.add(leader.id);
    }
    if (members.length > 0) {
      rawGroups.push({ id: task.id, task, leaders: members });
    }
  }

  for (const leader of allLeaders) {
    if (claimedLeaders.has(leader.id)) continue;
    claimedLeaders.add(leader.id);
    const sameTask = leader.taskId
      ? allLeaders
          .filter((s) => s.taskId === leader.taskId && !claimedLeaders.has(s.id))
          .sort((a, b) => a.updatedAt - b.updatedAt || compare(a.id, b.id))
      : [];
    for (const other of sameTask) claimedLeaders.add(other.id);
    const id = leader.taskId || `session:${leader.id}`;
    rawGroups.push({ id, leaders: [leader, ...sameTask] });
  }

  const activeTasks: TaskEntry[] = [];
  const doneTasks: TaskEntry[] = [];
  const needs: RankedNeed[] = [];
  const coveredSessionIds = new Set<string>();

  for (const group of rawGroups) {
    const optimisticallyDone = finishingTaskIds.has(group.id);
    const activeLeaders = optimisticallyDone
      ? []
      : group.leaders.filter((l) => !isSessionFinished(l, finishingSessionIds, hub));
    const displayLeaders = activeLeaders.length > 0 ? activeLeaders : group.leaders;
    const primary = displayLeaders[0] ?? group.leaders[0]!;
    const leaderSet = new Set(group.leaders.map((l) => l.id));

    for (const leader of group.leaders) coveredSessionIds.add(leader.id);

    const groupWorkers = visibleWorkers.filter((w) => w.parentId && leaderSet.has(w.parentId));
    for (const w of groupWorkers) coveredSessionIds.add(w.id);

    const workers: TaskWorkerEntry[] = groupWorkers
      .map((worker) => {
        const state: WorkerViewState = optimisticallyDone ? "done" : workerStateOf(hub, worker, finishingSessionIds);
        const closed = state === "done";
        return {
          id: worker.id,
          parentLeaderId: worker.parentId!,
          taskId: group.id,
          title: taskSessionTitle(worker),
          state,
          closed,
          live: state === "error" || state === "needs" || state === "working",
          elapsedSec: workerElapsedSec(hub, worker, state),
          latestLine: workerLatestLine(hub, worker, state),
        };
      })
      .sort((a, b) => {
        const sa = groupWorkers.find((w) => w.id === a.id)!;
        const sb = groupWorkers.find((w) => w.id === b.id)!;
        return WORKER_RANK[a.state] - WORKER_RANK[b.state] || sb.updatedAt - sa.updatedAt || compare(a.id, b.id);
      });

    const counts = workerCountsOf(workers);
    const done = group.task?.state === "done" || activeLeaders.length === 0;

    const activeWorkerSessions = groupWorkers.filter((w) => {
      const entry = workers.find((e) => e.id === w.id);
      return entry && !entry.closed;
    });

    let state: TaskViewState = "idle";
    if (done) {
      state = "done";
    } else if (
      counts.error > 0 ||
      group.task?.state === "failed" ||
      activeLeaders.some((l) => lastTurnFailed(hub, l) || (l.workers?.failed ?? 0) > 0)
    ) {
      state = "error";
    } else if (
      counts.needs > 0 ||
      activeWorkerSessions.some((w) => hasUserTrouble(hub, w)) ||
      activeLeaders.some((l) => sessionNeedsNow(hub, l, finishingSessionIds))
    ) {
      state = "needs";
    } else if (
      counts.working > 0 ||
      activeLeaders.some((l) => isSessionBusy(l) || leaderWaitingForWorkers(hub, l, workers))
    ) {
      state = "working";
    } else if (activeLeaders.some((l) => l.attention === "new")) {
      state = "new";
    }

    const waitingForWorkers = !done && activeLeaders.some((l) => leaderWaitingForWorkers(hub, l, workers));
    const projectId = group.task?.projectId || sessionProjectKey(hub, primary) || undefined;
    const projectName = (projectId ? projectById(hub, projectId)?.name : undefined) || primary.project || undefined;
    const machineId = primary.machineId || undefined;
    const branch = group.task?.branch || displayLeaders.find((l) => l.worktree?.branch)?.worktree?.branch || undefined;
    const diff = aggregateDiff(group.task, displayLeaders);
    const lastActivityAt = Math.max(
      group.task?.updatedAt ?? 0,
      ...group.leaders.map((l) => Math.max(l.updatedAt, l.turnStartedAt ?? 0)),
      ...groupWorkers.map((w) => Math.max(w.updatedAt, w.turnStartedAt ?? 0)),
    );
    const title = group.task?.goal?.trim() || taskSessionTitle(primary);

    const entry: TaskEntry = {
      id: group.id,
      ...(projectId ? { projectId } : {}),
      ...(projectName ? { projectName } : {}),
      ...(machineId ? { machineId } : {}),
      title,
      byKeeper: leaderIsKeeperStarted(hub, primary),
      leaderIds: displayLeaders.map((l) => l.id),
      allLeaderIds: group.leaders.map((l) => l.id),
      workers,
      counts,
      state,
      waitingForWorkers,
      ...(branch ? { branch } : {}),
      ...(diff ? { diff } : {}),
      previewLine: taskPreviewLine(hub, displayLeaders, workers, finishingSessionIds, done),
      lastActivityAt,
      done,
    };

    if (done) {
      doneTasks.push(entry);
    } else {
      activeTasks.push(entry);
      for (const worker of workers) {
        if (worker.closed) continue;
        const session = groupWorkers.find((w) => w.id === worker.id);
        if (!session) continue;
        collectSessionNeeds(
          hub,
          session,
          { taskId: entry.id, taskTitle: entry.title, projectId: entry.projectId, leaderId: worker.parentLeaderId },
          finishingSessionIds,
          needs,
        );
      }
    }
    if (!optimisticallyDone) {
      for (const leader of group.leaders) {
        collectSessionNeeds(
          hub,
          leader,
          { taskId: entry.id, taskTitle: entry.title, projectId: entry.projectId, taskDone: done },
          finishingSessionIds,
          needs,
        );
      }
    }
  }

  for (const session of visibleSessions) {
    if (coveredSessionIds.has(session.id)) continue;
    if (session.role === "keeper") {
      const projectId = sessionProjectKey(hub, session);
      collectSessionNeeds(hub, session, { projectId }, finishingSessionIds, needs);
    } else if (session.role === "solo" || session.role === "worker" || session.id === options.fireKeeperId) {
      // Detached visible Workers (whose parent Leader is hidden/missing) still surface user asks.
      collectSessionNeeds(hub, session, {}, finishingSessionIds, needs);
    }
  }

  needs.sort((a, b) =>
    a.priority - b.priority || a.entry.since - b.entry.since || compare(a.entry.key, b.entry.key),
  );
  doneTasks.sort((a, b) => b.lastActivityAt - a.lastActivityAt || compare(a.id, b.id));

  return {
    tasks: sortTasksByPriority(activeTasks),
    doneTasks,
    needs: needs.map(({ entry }) => entry),
  };
}
