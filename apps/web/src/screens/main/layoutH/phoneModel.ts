// Platform-neutral phone home grouping model built on apps/web/src/model/tasks.ts
// (docs/layout.md 14.1, docs/design-system.md D7 & 7.1, docs/multiplatform.md 4.3).
//
// No React, no DOM, and no layout imports. Shared derived-rule vectors live in
// testdata/task-model/phone-vectors.json so React and Swift tests run the same cases.

import { homeSessions } from "@/model/boards";
import { splitProjects } from "@/model/projectGroups";
import { projectById, sessionProjectKey } from "@/model/selectors";
import {
  buildTaskModel,
  isSessionBusy,
  isSessionFinished,
  pendingInteractionsOf,
  type TaskEntry,
  type TaskModel,
  type TaskModelOptions,
  type TaskNeedKind,
  type TaskNeedLabel,
} from "@/model/tasks";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { HubSnapshot, InteractionView, SessionView } from "@/model/types";
import { InteractionVia, PermissionScope, type PermissionRequest } from "@/protocol/bonfire/v1/types_pb";

export interface PhoneCounts {
  error: number;
  needs: number;
  working: number;
}

export interface PhoneNeedEntry {
  key: string;
  kind: TaskNeedKind;
  label: TaskNeedLabel;
  title: string;
  machineId?: string;
  machineName: string;
  /** Secondary context line: "<computer> · <task>" (Worker) or "<computer> · <project>" (Leader/Keeper) or "<computer> · 其他会话". */
  context: string;
  taskId?: string;
  taskTitle?: string;
  projectId?: string;
  projectName?: string;
  sessionId: string;
  leaderId?: string;
  isWorker: boolean;
  since: number;
  interactionId?: string;
  /** True only for safe, single-step once-scoped visible command approvals (ui-guidelines 6.4). */
  canAllowOnce: boolean;
}

export interface PhoneProjectGroup {
  id: string;
  name: string;
  machineId: string;
  pinned: boolean;
  hasUnread: boolean;
  keeperSessionId?: string;
  activeTaskIds: string[];
  doneTaskIds: string[];
}

export interface PhoneMachineGroup {
  id: string;
  name: string;
  online: boolean;
  lastSeenAt?: number;
  counts: PhoneCounts;
  projects: PhoneProjectGroup[];
  quietProjects: PhoneProjectGroup[];
  otherSessionIds: string[];
  lastActivityAt: number;
}

export interface PhoneFireKeeper {
  sessionId?: string;
  hidden: boolean;
  state: "needs" | "working" | "unread" | "idle";
}

export interface PhoneHomeOptions extends TaskModelOptions {
  /** Selected computer filter: `"all"` (default) or a machineId. */
  selectedMachineId?: string;
}

export interface PhoneHomeModel {
  machines: PhoneMachineGroup[];
  selectedMachineId: string;
  visibleMachineIds: string[];
  needs: {
    visible: PhoneNeedEntry[];
    overflow: PhoneNeedEntry[];
    total: number;
  };
  fireKeeper: PhoneFireKeeper;
  tasks: TaskEntry[];
  doneTasks: TaskEntry[];
}

const EMPTY_SET: ReadonlySet<string> = new Set();

/** Code-unit order matching Swift `<` so both platforms break ties identically. */
const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

function singleLine(text: string | undefined): string {
  if (!text) return "";
  return text.trim().split(/[\r\n\u0085\u2028\u2029]/u, 1)[0]?.trim() ?? "";
}

function commandFromWirePermission(p: PermissionRequest, via: InteractionVia): string | undefined {
  const input = p.input.trim();
  if (!input || !/(bash|shell|exec|command|terminal|run)/iu.test(p.toolName)) return undefined;
  let command: string | undefined;
  try {
    const parsed: unknown = JSON.parse(input);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      const commands = Object.entries(parsed).filter(([key]) =>
        ["command", "cmd", "commandline", "command_line", "script", "argv"].includes(key.toLowerCase()),
      );
      if (commands.length === 1) {
        const value: unknown = commands[0]?.[1];
        if (typeof value === "string") command = value.trim();
        else if (Array.isArray(value) && value.length && value.every((arg) => typeof arg === "string")) {
          command = JSON.stringify(value);
        }
      }
    }
  } catch {
    if (via === InteractionVia.SCREEN && input === p.summary.trim()) command = input;
  }
  return command && command === singleLine(command) ? command : undefined;
}

function canAllowCardOnce(hub: HubSnapshot, card: InteractionView | undefined): boolean {
  if (!hub.hub.connected || !card || card.kind !== "permission") return false;
  const wire = hub.homeFleet?.interactions.get(card.id);
  if (wire && wire.content.case === "permission") {
    const p = wire.content.value;
    const destructive = p.destructive || p.options.some((o) => o.destructive);
    const once = p.options.length
      ? p.options.some((o) => o.kind === "allow_once")
      : wire.via !== InteractionVia.RUNTIME && p.scopes.includes(PermissionScope.ONCE);
    return !destructive && once && Boolean(commandFromWirePermission(p, wire.via));
  }
  return !card.destructive && card.scopes.includes("once") && Boolean(singleLine(card.summary)) && card.tool !== "other";
}

function machineIdOfSession(hub: HubSnapshot, session: SessionView | undefined): string | undefined {
  if (!session) return undefined;
  if (session.machineId) return session.machineId;
  const matched = hub.machines.find((m) => m.name === session.machine || m.id === session.machine);
  return matched?.id || session.machine || undefined;
}

function machineNameOf(hub: HubSnapshot, machineId: string | undefined, fallback?: string): string {
  if (machineId) {
    const m = hub.machines.find((item) => item.id === machineId);
    if (m?.name) return m.name;
    const env = hub.envs.find((item) => item.machineId === machineId && item.machineName);
    if (env?.machineName) return env.machineName;
  }
  return fallback || machineId || "";
}

function lastTurnFailed(hub: HubSnapshot, sessionId: string): boolean {
  const turn = hub.details[sessionId]?.turns.at(-1);
  return Boolean(turn?.blocks.some((b) => b.kind === "notice" && b.tone === "error"));
}

function needContext(
  machineName: string,
  opts: { isWorker: boolean; taskTitle?: string; projectName?: string; isFireKeeper?: boolean },
): string {
  const tail = opts.isFireKeeper
    ? ""
    : opts.isWorker && opts.taskTitle
      ? opts.taskTitle
      : opts.projectName
        ? opts.projectName
        : "其他会话";
  if (machineName && tail) return `${machineName} · ${tail}`;
  return machineName || tail;
}

function findCardForNeed(
  hub: HubSnapshot,
  sessionId: string,
  needKey: string,
): InteractionView | undefined {
  const prefix = `${sessionId}:`;
  if (!needKey.startsWith(prefix)) return undefined;
  const suffix = needKey.slice(prefix.length);
  if (suffix === "trouble" || suffix === "worktree" || suffix === "waiting") return undefined;
  return pendingInteractionsOf(hub, sessionId).find((c) => c.id === suffix);
}

/**
 * Derives the platform-neutral phone home model (layout 14.1, design-system 7.1)
 * on top of `buildTaskModel`. Groups tasks by computer then project, builds the
 * cross-computer 待处理 queue, computes consistent machine counts, and applies the
 * computer strip filter.
 */
export function buildPhoneHomeModel(hub: HubSnapshot, options: PhoneHomeOptions = {}): PhoneHomeModel {
  const finishingSessionIds = options.finishingSessionIds ?? EMPTY_SET;
  const liveFk = hub.sessions.find((s) => s.role === "super" && isLiveOrUserTroubled(hub, s));
  const taskModel: TaskModel = buildTaskModel(hub, { ...options, fireKeeperId: liveFk?.id });
  const sessionById = new Map(hub.sessions.map((s) => [s.id, s]));

  interface MachineAcc {
    id: string;
    name: string;
    online: boolean;
    lastSeenAt?: number;
    lastActivityAt: number;
    errorCount: number;
    needsCount: number;
    workingCount: number;
    projects: Map<
      string,
      {
        id: string;
        name: string;
        pinned: boolean;
        hasUnread: boolean;
        keeperWorking: boolean;
        hasNeeds: boolean;
        keeperSessionId?: string;
        activeTaskIds: string[];
        doneTaskIds: string[];
        lastActivityAt: number;
      }
    >;
    otherSessionIds: string[];
  }

  const machineMap = new Map<string, MachineAcc>();
  const ensureMachine = (id: string, fallbackName?: string): MachineAcc => {
    const existing = machineMap.get(id);
    if (existing) return existing;
    const view = hub.machines.find((m) => m.id === id);
    const wire = hub.homeFleet?.machines.get(id);
    const online = view ? view.online : hub.envs.some((e) => e.machineId === id && e.online);
    const lastSeenRaw = wire && wire.lastSeenMs > 0n ? Number(wire.lastSeenMs) : undefined;
    const acc: MachineAcc = {
      id,
      name: machineNameOf(hub, id, fallbackName),
      online,
      ...(!online && lastSeenRaw ? { lastSeenAt: lastSeenRaw } : {}),
      lastActivityAt: 0,
      errorCount: 0,
      needsCount: 0,
      workingCount: 0,
      projects: new Map(),
      otherSessionIds: [],
    };
    machineMap.set(id, acc);
    return acc;
  };

  const ensureProject = (machineId: string, projectId: string, fallbackName?: string) => {
    const machine = ensureMachine(machineId);
    const existing = machine.projects.get(projectId);
    if (existing) return existing;
    const canonical = hub.hub.caps.ledger ? projectById(hub, projectId) : undefined;
    const entry = {
      id: projectId,
      name: canonical?.name || fallbackName || projectId,
      pinned: Boolean(canonical?.pinned),
      hasUnread: false,
      keeperWorking: false,
      hasNeeds: false,
      keeperSessionId: undefined as string | undefined,
      activeTaskIds: [] as string[],
      doneTaskIds: [] as string[],
      lastActivityAt: canonical?.createdAt ?? 0,
    };
    machine.projects.set(projectId, entry);
    return entry;
  };

  // Seed all known machines (including offline ones) and registered project locations.
  for (const m of hub.machines) ensureMachine(m.id, m.name);
  for (const env of hub.envs) ensureMachine(env.machineId, env.machineName);
  if (hub.hub.caps.ledger) {
    for (const p of hub.projects) {
      for (const loc of p.locations) {
        if (loc.machineId) ensureProject(loc.machineId, p.id, p.name);
      }
    }
  }

  // Attach active and finished tasks from the shared TaskModel.
  const otherSessionsByMachine = new Map<string, SessionView[]>();
  const addOtherSession = (mId: string, session: SessionView) => {
    const list = otherSessionsByMachine.get(mId) ?? [];
    if (list.some((s) => s.id === session.id)) return;
    list.push(session);
    otherSessionsByMachine.set(mId, list);
  };

  const allTasks = [...taskModel.tasks, ...taskModel.doneTasks];
  for (const task of allTasks) {
    const firstLeader = sessionById.get(task.leaderIds[0] ?? task.allLeaderIds[0] ?? "");
    const mId = task.machineId || machineIdOfSession(hub, firstLeader);
    if (!mId) continue;
    const machine = ensureMachine(mId, firstLeader?.machine);
    machine.lastActivityAt = Math.max(machine.lastActivityAt, task.lastActivityAt);
    const pKey = task.projectId || task.projectName || "";
    const hasCanonicalProject = Boolean(pKey && projectById(hub, pKey));
    if (!pKey || (hub.hub.caps.ledger && !hasCanonicalProject)) {
      // Ungrouped or removed-project live Leaders surface in 其他会话 rather than creating a phantom project.
      if (!task.done) {
        for (const lid of task.leaderIds) {
          const ls = sessionById.get(lid);
          if (!ls || isSessionFinished(ls, finishingSessionIds, hub) || !isLiveOrUserTroubled(hub, ls)) continue;
          addOtherSession(mId, ls);
          if (isSessionBusy(ls)) machine.workingCount++;
          if (lastTurnFailed(hub, ls.id)) machine.errorCount++;
        }
      }
      continue;
    }
    const proj = ensureProject(mId, pKey, task.projectName);
    proj.lastActivityAt = Math.max(proj.lastActivityAt, task.lastActivityAt);
    if (task.done) {
      proj.doneTaskIds.push(task.id);
    } else {
      proj.activeTaskIds.push(task.id);
      if (task.state === "new") proj.hasUnread = true;
      if (task.state === "error") machine.errorCount++;
      if (task.state === "working" || task.counts.working > 0) machine.workingCount++;
    }
  }

  // Attach project Keepers and live other (solo/orphaned) sessions.
  const visibleSessions = homeSessions(hub).filter((s) => !s.paneUnverified);
  const coveredLeaderOrWorker = new Set<string>();
  for (const t of allTasks) {
    for (const id of t.allLeaderIds) coveredLeaderOrWorker.add(id);
    for (const w of t.workers) coveredLeaderOrWorker.add(w.id);
  }

  for (const session of visibleSessions) {
    if (session.role === "super" || session.role === "worker") continue;
    if (coveredLeaderOrWorker.has(session.id)) continue;
    if (isSessionFinished(session, finishingSessionIds)) continue;
    const mId = machineIdOfSession(hub, session);
    if (!mId) continue;
    const machine = ensureMachine(mId, session.machine);
    const actAt = Math.max(session.updatedAt, session.turnStartedAt ?? 0);
    machine.lastActivityAt = Math.max(machine.lastActivityAt, actAt);

    const pKey = sessionProjectKey(hub, session);
    const hasCanonicalProject = Boolean(pKey && projectById(hub, pKey));
    const isProjectKeeper = session.role === "keeper" && (hub.hub.caps.ledger ? hasCanonicalProject : Boolean(pKey));

    if (isProjectKeeper && pKey) {
      const proj = ensureProject(mId, pKey, session.project);
      proj.lastActivityAt = Math.max(proj.lastActivityAt, actAt);
      if (!session.ended) {
        if (!proj.keeperSessionId || compare(session.id, proj.keeperSessionId) < 0) {
          proj.keeperSessionId = session.id;
        }
        if (session.attention === "new") proj.hasUnread = true;
        if (isSessionBusy(session)) {
          proj.keeperWorking = true;
          machine.workingCount++;
        }
        if (lastTurnFailed(hub, session.id)) machine.errorCount++;
      }
      continue;
    }

    if (isLiveOrUserTroubled(hub, session)) {
      addOtherSession(mId, session);
      if (isSessionBusy(session)) machine.workingCount++;
      if (lastTurnFailed(hub, session.id)) machine.errorCount++;
    }
  }

  for (const [mId, list] of otherSessionsByMachine) {
    list.sort((a, b) => b.updatedAt - a.updatedAt || compare(a.id, b.id));
    ensureMachine(mId).otherSessionIds = list.map((s) => s.id);
  }

  // Enrich cross-computer 待处理 items from TaskModel.needs.
  const phoneNeeds: PhoneNeedEntry[] = taskModel.needs.map((need) => {
    const session = sessionById.get(need.sessionId);
    const mId = machineIdOfSession(hub, session);
    const mName = machineNameOf(hub, mId, session?.machine);
    const pName =
      (need.projectId ? projectById(hub, need.projectId)?.name : undefined) ||
      session?.project ||
      undefined;
    const card = findCardForNeed(hub, need.sessionId, need.key);
    const context = needContext(mName, {
      isWorker: need.isWorker,
      taskTitle: need.taskTitle,
      projectName: pName,
      isFireKeeper: session?.role === "super",
    });
    if (mId) {
      const machine = ensureMachine(mId, mName);
      machine.needsCount++;
      // A detached Worker may have no task metadata. Keep its project visible too.
      const id = need.projectId ?? (session && sessionProjectKey(hub, session));
      const project = id && machine.projects.get(id);
      if (project) {
        project.hasNeeds = true;
        project.lastActivityAt = Math.max(project.lastActivityAt, need.since, session?.updatedAt ?? 0);
      }
    }
    return {
      key: need.key,
      kind: need.kind,
      label: need.label,
      title: need.title,
      ...(mId ? { machineId: mId } : {}),
      machineName: mName,
      context,
      ...(need.taskId ? { taskId: need.taskId } : {}),
      ...(need.taskTitle ? { taskTitle: need.taskTitle } : {}),
      ...(need.projectId ? { projectId: need.projectId } : {}),
      ...(pName ? { projectName: pName } : {}),
      sessionId: need.sessionId,
      ...(need.leaderId ? { leaderId: need.leaderId } : {}),
      isWorker: need.isWorker,
      since: need.since,
      ...(card ? { interactionId: card.id } : {}),
      canAllowOnce: canAllowCardOnce(hub, card),
    };
  });

  // Fire Keeper asks already participate in the shared priority order.
  const hiddenFk = liveFk
    ? undefined
    : hub.sessions.find((s) => s.role === "super" && s.paneUnverified && !s.ended && s.attention !== "archived");
  let fkState: PhoneFireKeeper["state"] = "idle";
  if (liveFk && !isSessionFinished(liveFk, finishingSessionIds)) {
    if (phoneNeeds.some((need) => need.sessionId === liveFk.id)) {
      fkState = "needs";
    } else if (isSessionBusy(liveFk) || liveFk.fireKeeperBusy) {
      fkState = "working";
    } else if (liveFk.attention === "new") {
      fkState = "unread";
    }
  }

  // Finalize sorted machines and projects.
  const machines: PhoneMachineGroup[] = [...machineMap.values()]
    .sort(
      (a, b) =>
        Number(b.online) - Number(a.online) ||
        (b.lastActivityAt || b.lastSeenAt || 0) - (a.lastActivityAt || a.lastSeenAt || 0) ||
        compare(a.id, b.id),
    )
    .map((m) => ({
      id: m.id,
      name: m.name,
      online: m.online,
      ...(m.lastSeenAt !== undefined ? { lastSeenAt: m.lastSeenAt } : {}),
      counts: {
        error: m.errorCount,
        needs: m.needsCount,
        working: m.workingCount,
      },
      ...splitProjects([...m.projects.values()].map(({ lastActivityAt, keeperWorking, hasNeeds, ...project }) => ({
        project: { ...project, machineId: m.id },
        id: project.id,
        lastActivityAt,
        hasUnfinishedTasks: project.activeTaskIds.length > 0,
        hasNeeds,
        hasUnread: project.hasUnread,
        keeperWorking,
      }))),
      otherSessionIds: m.otherSessionIds,
      lastActivityAt: m.lastActivityAt,
    }));

  const requested = options.selectedMachineId;
  const selectedMachineId =
    requested && requested !== "all" && machines.some((m) => m.id === requested) ? requested : "all";
  const visibleMachineIds =
    selectedMachineId === "all" ? machines.map((m) => m.id) : [selectedMachineId];

  return {
    machines,
    selectedMachineId,
    visibleMachineIds,
    needs: {
      visible: phoneNeeds.slice(0, 3),
      overflow: phoneNeeds.slice(3),
      total: phoneNeeds.length,
    },
    fireKeeper: {
      ...(liveFk ? { sessionId: liveFk.id } : {}),
      hidden: Boolean(hiddenFk),
      state: fkState,
    },
    tasks: taskModel.tasks,
    doneTasks: taskModel.doneTasks,
  };
}

/** Search and completed-task navigation include projects hidden behind the home disclosure. */
export function allPhoneProjects(machine: PhoneMachineGroup): PhoneProjectGroup[] {
  return [...machine.projects, ...machine.quietProjects];
}

export interface TaskSessionMatch {
  task: TaskEntry;
  leaderId?: string;
  workerId?: string;
}

/** Look up the active or done TaskEntry owning a Leader or Worker session. */
export function findTaskForSession(
  model: Pick<PhoneHomeModel, "tasks" | "doneTasks">,
  sessionId: string,
): TaskSessionMatch | undefined {
  for (const list of [model.tasks, model.doneTasks]) {
    for (const task of list) {
      if (task.allLeaderIds.includes(sessionId)) {
        return { task, leaderId: sessionId };
      }
      const worker = task.workers.find((w) => w.id === sessionId);
      if (worker) {
        return { task, leaderId: worker.parentLeaderId, workerId: worker.id };
      }
    }
  }
  return undefined;
}
