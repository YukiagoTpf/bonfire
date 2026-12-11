import { normalizePathKey } from "@/model/addProject";
import { homeSessions } from "@/model/boards";
import { rowTime } from "@/model/format";
import { runsOnMachine } from "@/model/localMachine";
import { scopeForLocation, scopeForSession } from "@/model/machine";
import { projectById, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { EnvView, HubSnapshot, MachineView, SessionView as Session, ToolKind } from "@/model/types";
import type { ActivityItem, ActivityTone, RhythmBar, RhythmKind, StatusMarkState } from "@/ui/agent";

import { nameOf } from "../layoutH/names";
import { sessionState, type IState } from "./model";

export interface OverviewMachineSelection {
  machine?: MachineView;
  /** True when the desktop/Electron shell has a paired local daemon machine id in this space. */
  isLocal: boolean;
  /** True only in a browser without a local daemon (false inside the Electron desktop shell). */
  isBrowser: boolean;
  /** True when local machine id is known in this space but the daemon is offline or missing from fleet. */
  daemonOffline: boolean;
}

const latestActivityCache = new WeakMap<HubSnapshot, Map<string, number>>();

function latestActivityByMachine(hub: HubSnapshot): Map<string, number> {
  const cached = latestActivityCache.get(hub);
  if (cached) return cached;
  const latest = new Map<string, number>();
  const machineIdByName = new Map(hub.machines.map((m) => [m.name, m.id]));

  for (const s of homeSessions(hub)) {
    if (s.attention === "archived" || s.role === "super" || s.role === "worker") continue;
    const mid = s.machineId ?? machineIdByName.get(s.machine);
    if (!mid) continue;
    const ts = Math.max(s.updatedAt, s.startedAt);
    latest.set(mid, Math.max(latest.get(mid) ?? 0, ts));
  }
  for (const project of hub.projects) {
    for (const loc of project.locations) {
      const mid = loc.machineId || machineIdByName.get(loc.machineName);
      if (!mid) continue;
      latest.set(mid, Math.max(latest.get(mid) ?? 0, project.createdAt));
    }
  }
  latestActivityCache.set(hub, latest);
  return latest;
}

const overviewSelectionCache = new WeakMap<HubSnapshot, Map<string, OverviewMachineSelection>>();

/**
 * Pick which computer the desktop 「本机」 overview and sidebar pin (D3, design-system 7.4):
 * - With a local daemon id in the active space: always pick that local machine (and report offline when down).
 * - Without a local daemon in this space (another space in Electron, unknown daemon, or browser web):
 *   pick the most recently active online computer (falling back to the first computer in fleet) so
 *   the landing page is never blank; only mark `isBrowser` when outside the Electron desktop shell.
 */
export function pickOverviewMachine(
  hub: HubSnapshot,
  localMachineId?: string,
  opts?: { inDesktop?: boolean },
): OverviewMachineSelection {
  const inDesktop = Boolean(opts?.inDesktop);
  const cacheKey = `${localMachineId ?? ""}|${inDesktop ? "1" : "0"}`;
  let perHub = overviewSelectionCache.get(hub);
  const hit = perHub?.get(cacheKey);
  if (hit) return hit;

  let result: OverviewMachineSelection;
  if (localMachineId) {
    const local = hub.machines.find((m) => m.id === localMachineId && !m.chained);
    result = {
      machine: local,
      isLocal: true,
      isBrowser: false,
      daemonOffline: !local || !local.online,
    };
  } else {
    const latest = latestActivityByMachine(hub);
    const sorted = [...hub.machines].sort((a, b) =>
      Number(b.online) - Number(a.online)
      || (latest.get(b.id) ?? 0) - (latest.get(a.id) ?? 0)
      || a.name.localeCompare(b.name),
    );
    result = {
      machine: sorted[0],
      isLocal: false,
      isBrowser: !inDesktop,
      daemonOffline: false,
    };
  }

  if (!perHub) {
    perHub = new Map();
    overviewSelectionCache.set(hub, perHub);
  }
  perHub.set(cacheKey, result);
  return result;
}

export interface LocalHealthInfo {
  daemonOnline: boolean;
  daemonBuild?: number;
  herdrEnvs: EnvView[];
  runtimeEnvs: EnvView[];
  herdrLabel: string;
  runtimeLabel: string;
}

function describeHost(list: EnvView[], online: boolean, label: string): string {
  if (!online) return `${label} 离线`;
  if (list.length === 0) return `${label} 未配置`;
  if (list.some((e) => e.online || e.hostState === "ready")) return `${label} 正常`;
  if (list.some((e) => e.hostState === "starting")) return `${label} 启动中`;
  return `${label} 未运行`;
}

const healthCache = new WeakMap<HubSnapshot, Map<string, LocalHealthInfo>>();

export function localHealthSummary(hub: HubSnapshot, machine?: MachineView): LocalHealthInfo {
  const cacheKey = machine?.id ?? "";
  let perHub = healthCache.get(hub);
  const hit = perHub?.get(cacheKey);
  if (hit) return hit;

  const envs = machine ? hub.envs.filter((e) => e.machineId === machine.id && !e.chained) : [];
  const herdrEnvs = envs.filter((e) => e.hostKind === "herdr");
  const runtimeEnvs = envs.filter((e) => e.hostKind === "runtime");

  const online = Boolean(machine?.online);
  const result: LocalHealthInfo = {
    daemonOnline: online,
    daemonBuild: machine?.build,
    herdrEnvs,
    runtimeEnvs,
    herdrLabel: describeHost(herdrEnvs, online, "herdr"),
    runtimeLabel: describeHost(runtimeEnvs, online, "运行时"),
  };

  if (!perHub) {
    perHub = new Map();
    healthCache.set(hub, perHub);
  }
  perHub.set(cacheKey, result);
  return result;
}

function sessionBelongsToMachine(session: Session, machine: MachineView): boolean {
  if (session.machineId) return session.machineId === machine.id;
  if (runsOnMachine(session.id, machine.id)) return true;
  return session.machine === machine.name;
}

const STATE_ORDER: Record<IState, number> = {
  asks: 0,
  error: 1,
  working: 2,
  unseen: 3,
  idle: 4,
  ended: 5,
};

const runningCache = new WeakMap<HubSnapshot, Map<string, Session[]>>();

/** Live sessions running on `machine` for the 「本机」 overview cards (state computed once before sorting). */
export function runningSessionsOnMachine(hub: HubSnapshot, machine?: MachineView): Session[] {
  if (!machine || !machine.online) return [];
  let perHub = runningCache.get(hub);
  const hit = perHub?.get(machine.id);
  if (hit) return hit;

  const ranked = homeSessions(hub)
    .filter(
      (s) =>
        isLiveOrUserTroubled(hub, s)
        && s.role !== "super"
        && s.role !== "worker"
        && sessionBelongsToMachine(s, machine),
    )
    .map((session) => ({ session, rank: STATE_ORDER[sessionState(hub, session)] }));

  ranked.sort((a, b) => a.rank - b.rank || b.session.updatedAt - a.session.updatedAt || a.session.id.localeCompare(b.session.id));
  const result = ranked.map((entry) => entry.session);

  if (!perHub) {
    perHub = new Map();
    runningCache.set(hub, perHub);
  }
  perHub.set(machine.id, result);
  return result;
}

function toolKindToRhythm(kind: ToolKind): RhythmKind {
  switch (kind) {
    case "edit":
      return "edit";
    case "run":
      return "run";
    case "read":
    case "search":
    case "web":
      return "read";
    default:
      return "think";
  }
}

/** Derive a concise rhythm strip from a session's recent tool calls and live status. */
export function sessionRhythmBars(hub: HubSnapshot, session: Session): RhythmBar[] {
  const turns = hub.details[session.id]?.turns ?? [];
  const bars: RhythmBar[] = [];
  for (const turn of turns.slice(-4)) {
    for (const block of turn.blocks) {
      if (block.kind === "tools") {
        for (const call of block.calls) {
          bars.push({
            id: call.id,
            kind: call.failed ? "error" : toolKindToRhythm(call.kind),
            label: call.summary || call.kind,
            live: Boolean(call.running),
          });
        }
      } else if (block.kind === "thinking") {
        bars.push({
          id: block.id,
          kind: "think",
          label: "思考",
          live: Boolean(block.streaming),
        });
      } else if (block.kind === "notice" && block.tone === "error") {
        bars.push({
          id: block.id,
          kind: "error",
          label: "出错",
        });
      }
    }
  }
  const trimmed = bars.slice(-14);
  if (session.attention === "working") {
    const last = trimmed.at(-1);
    if (last && !last.live) {
      trimmed.push({
        id: `${session.id}:live`,
        kind: last.kind === "error" ? "run" : last.kind,
        label: session.activity || "工作中",
        live: true,
      });
    } else if (trimmed.length === 0) {
      trimmed.push({
        id: `${session.id}:live`,
        kind: "think",
        label: session.activity || "工作中",
        live: true,
      });
    }
  } else if (trimmed.length === 0) {
    const state = sessionState(hub, session);
    trimmed.push({
      id: `${session.id}:idle`,
      kind: state === "error" ? "error" : "think",
      label: session.brief?.now || "最近活动",
    });
  }
  return trimmed;
}

export interface RecentFolder {
  key: string;
  name: string;
  dir: string;
  projectId?: string;
  machineId: string;
  envId?: string;
  machineKey?: string;
  wsl?: string;
  branch?: string;
  lastActiveAt: number;
}

function folderBasename(dir: string): string {
  const clean = dir.replace(/[\\/]+$/u, "");
  return clean.split(/[\\/]/u).at(-1) || dir;
}

const foldersCache = new WeakMap<HubSnapshot, Map<string, RecentFolder[]>>();

/** Recent folders on `machine` (including local WSL envs) for the 「最近文件夹」 quick-start grid. */
export function recentFoldersOnMachine(hub: HubSnapshot, machine?: MachineView, limit = 6): RecentFolder[] {
  if (!machine) return [];
  const cacheKey = `${machine.id}:${limit}`;
  let perHub = foldersCache.get(hub);
  const hit = perHub?.get(cacheKey);
  if (hit) return hit;

  const byKey = new Map<string, RecentFolder>();
  const latestByProjectScope = new Map<string, number>();

  for (const s of hub.sessions) {
    if (s.paneUnverified || !sessionBelongsToMachine(s, machine)) continue;
    const pid = sessionProjectKey(hub, s);
    const ts = Math.max(s.updatedAt, s.startedAt);
    if (pid) {
      const scope = scopeForSession(hub, s);
      const pKey = `${pid}|${scope.key}`;
      latestByProjectScope.set(pKey, Math.max(latestByProjectScope.get(pKey) ?? 0, ts));
      latestByProjectScope.set(pid, Math.max(latestByProjectScope.get(pid) ?? 0, ts));
    }
  }

  for (const project of hub.projects) {
    for (const loc of project.locations) {
      if (loc.machineId !== machine.id && loc.machineName !== machine.name) continue;
      const dir = loc.dir.trim();
      if (!dir) continue;
      const scope = scopeForLocation(loc);
      const dedupeKey = `${scope.key}|${normalizePathKey(dir)}`;
      if (byKey.has(dedupeKey)) continue;
      byKey.set(dedupeKey, {
        key: `${project.id}:${scope.key}:${dir}`,
        name: project.name,
        dir,
        projectId: project.id,
        machineId: machine.id,
        envId: loc.envId,
        machineKey: scope.key,
        ...(scope.wsl ? { wsl: scope.wsl } : {}),
        branch: project.branch,
        lastActiveAt: latestByProjectScope.get(`${project.id}|${scope.key}`) ?? latestByProjectScope.get(project.id) ?? project.createdAt,
      });
    }
  }

  for (const s of hub.sessions) {
    if (s.paneUnverified || !sessionBelongsToMachine(s, machine) || !s.cwd || s.role === "super") continue;
    const dir = s.cwd.trim();
    if (!dir) continue;
    const scope = scopeForSession(hub, s);
    const dedupeKey = `${scope.key}|${normalizePathKey(dir)}`;
    if (byKey.has(dedupeKey)) continue;
    const pid = sessionProjectKey(hub, s);
    const proj = pid ? projectById(hub, pid) : undefined;
    byKey.set(dedupeKey, {
      key: `${scope.key}:${dir}`,
      name: proj?.name ?? (s.project || folderBasename(dir)),
      dir,
      projectId: proj?.id,
      machineId: machine.id,
      ...(s.envId ? { envId: s.envId } : {}),
      machineKey: scope.key,
      ...(scope.wsl ? { wsl: scope.wsl } : {}),
      branch: s.worktree?.branch ?? proj?.branch,
      lastActiveAt: Math.max(s.updatedAt, s.startedAt),
    });
  }

  const result = [...byKey.values()]
    .sort((a, b) => b.lastActiveAt - a.lastActiveAt || a.name.localeCompare(b.name))
    .slice(0, limit);

  if (!perHub) {
    perHub = new Map();
    foldersCache.set(hub, perHub);
  }
  perHub.set(cacheKey, result);
  return result;
}

function sessionActivityItem(hub: HubSnapshot, s: Session): ActivityItem & { at: number } {
  const state = sessionState(hub, s, true);
  const pid = sessionProjectKey(hub, s);
  const projName = (pid ? projectById(hub, pid)?.name : undefined) ?? s.project;
  const actor = s.role === "worker"
    ? nameOf(s)
    : s.role === "keeper"
      ? `${projName || "项目"} Keeper`
      : nameOf(s);
  const tone: ActivityTone =
    state === "error"
      ? "error"
      : state === "asks"
        ? "needs"
        : state === "working"
          ? "working"
          : "neutral";

  const action =
    state === "error"
      ? "遇到错误"
      : state === "asks"
        ? "需要你确认"
        : state === "working"
          ? "正在处理"
          : state === "unseen"
            ? "完成了新一轮"
            : s.ended
              ? "已结束"
              : "更新了进展";

  const target =
    state === "asks"
      ? (s.escalation?.text ?? s.brief?.ask ?? s.activity)
      : (s.activity || s.brief?.now || s.brief?.outcome || undefined);

  const at = Math.max(s.updatedAt, s.turnStartedAt ?? 0, s.startedAt);
  return {
    id: `act:${s.id}:${at}`,
    actor,
    action,
    target: target ? target.split(/[\r\n]/u, 1)[0]?.trim() : undefined,
    tone,
    time: rowTime(at, hub.now),
    at,
  };
}

const activityCache = new WeakMap<HubSnapshot, Map<string, ActivityItem[]>>();

/** Recent team activity timeline for the 「本机」 overview page. */
export function teamActivityForMachine(hub: HubSnapshot, machine?: MachineView, limit = 10): ActivityItem[] {
  if (!machine) return [];
  const cacheKey = `${machine.id}:${limit}`;
  let perHub = activityCache.get(hub);
  const hit = perHub?.get(cacheKey);
  if (hit) return hit;

  const candidates = hub.sessions.filter(
    (s) => !s.paneUnverified && s.role !== "super" && s.attention !== "archived" && sessionBelongsToMachine(s, machine),
  );
  const result = candidates
    .map((s) => sessionActivityItem(hub, s))
    .sort((a, b) => b.at - a.at || a.id.localeCompare(b.id))
    .slice(0, limit)
    .map(({ at: _at, ...item }) => item);

  if (!perHub) {
    perHub = new Map();
    activityCache.set(hub, perHub);
  }
  perHub.set(cacheKey, result);
  return result;
}

/** Recent team activity timeline scoped to a session's project / team for the inspector. */
export function teamActivityForSession(hub: HubSnapshot, session: Session, limit = 8): ActivityItem[] {
  const leaderId = session.role === "worker" ? session.parentId : session.id;
  const projectKey = sessionProjectKey(hub, session);
  const seen = new Set<string>();
  const related: Session[] = [];
  const add = (s: Session | undefined) => {
    if (!s || seen.has(s.id) || s.attention === "archived" || s.paneUnverified) return;
    seen.add(s.id);
    related.push(s);
  };
  add(session);
  if (leaderId) {
    for (const w of workersOf(hub, leaderId)) add(w);
  }
  if (projectKey) {
    for (const s of hub.sessions) {
      if (s.role === "super") continue;
      if (sessionProjectKey(hub, s) === projectKey) add(s);
    }
  }
  return related
    .map((s) => sessionActivityItem(hub, s))
    .sort((a, b) => b.at - a.at || a.id.localeCompare(b.id))
    .slice(0, limit)
    .map(({ at: _at, ...item }) => item);
}

/** Task completion counts for a session's TaskRing, when todos or acceptance criteria exist. */
export function sessionProgress(hub: HubSnapshot, session: Session): { done: number; total: number } | undefined {
  const todos = session.todos ?? [];
  if (todos.length > 0) {
    const done = todos.filter((t) => t.status === "done").length;
    return { done, total: todos.length };
  }
  const task = taskOfSession(hub, session);
  const criteria = task?.acceptance.criteria ?? [];
  if (criteria.length > 0) {
    const done = criteria.filter((c) => c.met).length;
    return { done, total: criteria.length };
  }
  return undefined;
}

/** Map a session to its unified StatusMarkState. */
export function sessionStatusMark(hub: HubSnapshot, session: Session): StatusMarkState {
  const state = sessionState(hub, session);
  switch (state) {
    case "asks":
      return "needs";
    case "error":
      return "error";
    case "working":
      return "working";
    case "unseen":
      return "unread";
    case "ended":
      return "done";
    case "idle":
      return "idle";
  }
}
