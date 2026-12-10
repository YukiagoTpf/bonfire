import { homeSessions } from "@/model/boards";
import { rowTime } from "@/model/format";
import { runsOnMachine } from "@/model/localMachine";
import { projectById, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { EnvView, HubSnapshot, MachineView, SessionView as Session, ToolKind } from "@/model/types";
import type { ActivityItem, ActivityTone, RhythmBar, RhythmKind, StatusMarkState } from "@/ui/agent";

import { nameOf } from "../layoutH/names";
import { sessionState, type IState } from "./model";

export interface OverviewMachineSelection {
  machine?: MachineView;
  /** True when the desktop/Electron shell has a paired local daemon machine id. */
  isLocal: boolean;
  /** True when local machine id is known but the daemon is offline or missing from fleet. */
  daemonOffline: boolean;
}

/**
 * Pick which computer the desktop 「本机」 overview displays (D3, design-system 7.4):
 * - With a local daemon id: always show that local machine (and report offline when down).
 * - Without a local daemon (web in a browser): pick the most recently active online computer
 *   (falling back to the first computer in fleet) so the landing page is never blank.
 */
export function pickOverviewMachine(hub: HubSnapshot, localMachineId?: string): OverviewMachineSelection {
  if (localMachineId) {
    const local = hub.machines.find((m) => m.id === localMachineId && !m.chained);
    return {
      machine: local,
      isLocal: true,
      daemonOffline: !local || !local.online,
    };
  }
  const lastActivity = new Map<string, number>();
  for (const s of hub.sessions) {
    if (s.ended || s.attention === "archived") continue;
    const mid = s.machineId ?? hub.machines.find((m) => m.name === s.machine)?.id;
    if (!mid) continue;
    const ts = Math.max(s.updatedAt, s.turnStartedAt ?? 0, s.startedAt);
    lastActivity.set(mid, Math.max(lastActivity.get(mid) ?? 0, ts));
  }
  const sorted = [...hub.machines].sort((a, b) =>
    Number(b.online) - Number(a.online)
    || (lastActivity.get(b.id) ?? 0) - (lastActivity.get(a.id) ?? 0)
    || a.name.localeCompare(b.name),
  );
  return {
    machine: sorted[0],
    isLocal: false,
    daemonOffline: false,
  };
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

export function localHealthSummary(hub: HubSnapshot, machine?: MachineView): LocalHealthInfo {
  const envs = machine ? hub.envs.filter((e) => e.machineId === machine.id && !e.chained) : [];
  const herdrEnvs = envs.filter((e) => e.hostKind === "herdr");
  const runtimeEnvs = envs.filter((e) => e.hostKind === "runtime");

  const online = Boolean(machine?.online);
  return {
    daemonOnline: online,
    daemonBuild: machine?.build,
    herdrEnvs,
    runtimeEnvs,
    herdrLabel: describeHost(herdrEnvs, online, "herdr"),
    runtimeLabel: describeHost(runtimeEnvs, online, "运行时"),
  };
}

function sessionBelongsToMachine(hub: HubSnapshot, session: Session, machine: MachineView): boolean {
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

/** Live sessions running on `machine` for the 「本机」 overview cards. */
export function runningSessionsOnMachine(hub: HubSnapshot, machine?: MachineView): Session[] {
  if (!machine || !machine.online) return [];
  const sessions = homeSessions(hub).filter(
    (s) =>
      isLiveOrUserTroubled(hub, s)
      && s.role !== "super"
      && s.role !== "worker"
      && sessionBelongsToMachine(hub, s, machine),
  );
  return sessions.sort((a, b) => {
    const sa = STATE_ORDER[sessionState(hub, a)];
    const sb = STATE_ORDER[sessionState(hub, b)];
    return sa - sb || b.updatedAt - a.updatedAt || a.id.localeCompare(b.id);
  });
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
  branch?: string;
  lastActiveAt: number;
}

function folderBasename(dir: string): string {
  const clean = dir.replace(/[\\/]+$/u, "");
  return clean.split(/[\\/]/u).at(-1) || dir;
}

/** Recent folders on `machine` for the 「最近文件夹」 quick-start grid. */
export function recentFoldersOnMachine(hub: HubSnapshot, machine?: MachineView, limit = 6): RecentFolder[] {
  if (!machine) return [];
  const byDir = new Map<string, RecentFolder>();
  const latestByProject = new Map<string, number>();

  for (const s of hub.sessions) {
    if (!sessionBelongsToMachine(hub, s, machine)) continue;
    const pid = sessionProjectKey(hub, s);
    const ts = Math.max(s.updatedAt, s.startedAt);
    if (pid) latestByProject.set(pid, Math.max(latestByProject.get(pid) ?? 0, ts));
  }

  for (const project of hub.projects) {
    for (const loc of project.locations) {
      if (loc.machineId !== machine.id && loc.machineName !== machine.name) continue;
      const dir = loc.dir.trim();
      if (!dir || byDir.has(dir)) continue;
      byDir.set(dir, {
        key: `${project.id}:${dir}`,
        name: project.name,
        dir,
        projectId: project.id,
        machineId: machine.id,
        branch: project.branch,
        lastActiveAt: latestByProject.get(project.id) ?? project.createdAt,
      });
    }
  }

  for (const s of hub.sessions) {
    if (!sessionBelongsToMachine(hub, s, machine) || !s.cwd || s.role === "super") continue;
    const dir = s.cwd.trim();
    if (!dir || byDir.has(dir)) continue;
    const pid = sessionProjectKey(hub, s);
    const proj = pid ? projectById(hub, pid) : undefined;
    byDir.set(dir, {
      key: `${machine.id}:${dir}`,
      name: proj?.name ?? (s.project || folderBasename(dir)),
      dir,
      projectId: proj?.id,
      machineId: machine.id,
      branch: s.worktree?.branch ?? proj?.branch,
      lastActiveAt: Math.max(s.updatedAt, s.startedAt),
    });
  }

  return [...byDir.values()]
    .sort((a, b) => b.lastActiveAt - a.lastActiveAt || a.name.localeCompare(b.name))
    .slice(0, limit);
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

/** Recent team activity timeline for the 「本机」 overview page. */
export function teamActivityForMachine(hub: HubSnapshot, machine?: MachineView, limit = 10): ActivityItem[] {
  if (!machine) return [];
  const candidates = hub.sessions.filter(
    (s) => s.role !== "super" && s.attention !== "archived" && sessionBelongsToMachine(hub, s, machine),
  );
  return candidates
    .map((s) => sessionActivityItem(hub, s))
    .sort((a, b) => b.at - a.at || a.id.localeCompare(b.id))
    .slice(0, limit)
    .map(({ at: _at, ...item }) => item);
}

/** Recent team activity timeline for a session's inspector 「团队」 tab. */
export function teamActivityForSession(hub: HubSnapshot, session: Session, limit = 8): ActivityItem[] {
  const leader = session.role === "worker"
    ? hub.sessions.find((s) => s.id === session.parentId) ?? session
    : session;
  const projectKey = sessionProjectKey(hub, leader);
  const related = new Map<string, Session>();
  related.set(leader.id, leader);
  for (const w of workersOf(hub, leader.id)) related.set(w.id, w);
  if (projectKey) {
    for (const s of hub.sessions) {
      if (s.role !== "super" && s.attention !== "archived" && sessionProjectKey(hub, s) === projectKey) {
        related.set(s.id, s);
      }
    }
  }
  return [...related.values()]
    .map((s) => sessionActivityItem(hub, s))
    .sort((a, b) => b.at - a.at || a.id.localeCompare(b.id))
    .slice(0, limit)
    .map(({ at: _at, ...item }) => item);
}

/** Compute task progress counts (done/total) from a session's todos or linked task acceptance criteria. */
export function sessionProgress(hub: HubSnapshot, session: Session): { done: number; total: number } | null {
  if (session.todos && session.todos.length > 0) {
    return {
      done: session.todos.filter((t) => t.status === "done").length,
      total: session.todos.length,
    };
  }
  const task = taskOfSession(hub, session);
  if (task && task.acceptance.criteria.length > 0) {
    return {
      done: task.acceptance.criteria.filter((c) => c.met).length,
      total: task.acceptance.criteria.length,
    };
  }
  return null;
}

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
