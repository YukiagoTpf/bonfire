// Thin desktop adapter over the platform-neutral task contract in `@/model/tasks`
// (docs/layout.md 13, docs/multiplatform.md 4.3). Adds only desktop-specific
// shaping: local vs other-machine sections, sidebar project groups, Rhythm bars,
// and hydrated SessionView/TaskView references.

import { scopeForSession } from "@/model/machine";
import { splitProjects } from "@/model/projectGroups";
import { projectById, sessionById, sessionName, sessionProjectKey, taskById } from "@/model/selectors";
import {
  buildTaskModel,
  isSessionBusy,
  isSessionFinished,
  leaderWaitingForWorkers,
  sortTasksByPriority,
  taskCapabilities,
  workerCountsOf,
  workerStateOf,
  type TaskCapabilities,
  type TaskEntry,
  type TaskModelOptions,
  type TaskNeedEntry,
  type TaskNeedKind,
  type TaskNeedLabel,
  type TaskViewState,
  type TaskWorkerEntry,
  type WorkerCounts,
  type WorkerViewState,
} from "@/model/tasks";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { HubSnapshot, SessionView as Session, TaskView } from "@/model/types";
import type { RhythmBar } from "@/ui/agent";

import { desktopAgentLabel } from "./DesktopStartControls";
import { sessionRhythmBars } from "./localOverview";
import { machineGroupsOf, soloSessionsOf, treeReposOf, type MachineGroup, type Repo } from "./model";

export type DesktopTaskState = TaskViewState;
export type DesktopWorkerState = WorkerViewState;
export type DesktopNeedKind = TaskNeedKind;
export type DesktopNeedLabel = TaskNeedLabel;
export type DesktopTaskCapabilities = TaskCapabilities;
export type DesktopModelOptions = TaskModelOptions;
export { leaderWaitingForWorkers, workerCountsOf, workerStateOf };
export type { WorkerCounts };

export interface DesktopWorkerItem extends TaskWorkerEntry {
  session: Session;
  parentLeaderName: string;
  toolCount: number;
}

export interface DesktopTaskItem extends Omit<TaskEntry, "workers"> {
  task?: TaskView;
  projectKey: string;
  projectName: string;
  machineKey?: string;
  keeperName?: string;
  /** Active Leaders in join order (Task.leaderSessionIds). */
  leaders: Session[];
  /** All Leaders ever linked to the task (including individually finished ones). */
  allLeaders: Session[];
  workers: DesktopWorkerItem[];
  beats: RhythmBar[];
}

export interface DesktopNeedItem extends TaskNeedEntry {
  projectKey?: string;
}

export interface DesktopProjectGroup {
  key: string;
  projectId?: string;
  name: string;
  machine: string;
  machineId?: string;
  machineKey?: string;
  where?: string;
  dir?: string;
  keeper?: Session;
  lastKeeper?: Session;
  activeTasks: DesktopTaskItem[];
  doneTasks: DesktopTaskItem[];
  needCount: number;
  hasUnread: boolean;
  keeperWorking: boolean;
  lastActivityAt: number;
}

export interface DesktopMachineSection {
  group: MachineGroup;
  projects: DesktopProjectGroup[];
  quietProjects: DesktopProjectGroup[];
  solo: Session[];
}

export function splitDesktopProjects(groups: readonly DesktopProjectGroup[]) {
  return splitProjects(groups.map((project) => ({
    project,
    id: project.key,
    lastActivityAt: project.lastActivityAt,
    hasUnfinishedTasks: project.activeTasks.length > 0,
    hasNeeds: project.needCount > 0,
    hasUnread: project.hasUnread,
    keeperWorking: project.keeperWorking,
  })));
}

export interface DesktopModel {
  localMachine?: DesktopMachineSection;
  otherMachines: DesktopMachineSection[];
  projects: DesktopProjectGroup[];
  tasks: DesktopTaskItem[];
  doneTasks: DesktopTaskItem[];
  taskById: ReadonlyMap<string, DesktopTaskItem>;
  taskBySessionId: ReadonlyMap<string, DesktopTaskItem>;
  needs: DesktopNeedItem[];
  fireKeeper?: Session;
  fireKeeperWorking: boolean;
  caps: DesktopTaskCapabilities;
}

const EMPTY_SET: ReadonlySet<string> = new Set();

export const desktopTaskCapabilities = taskCapabilities;
export const sortTasksForWelcome = sortTasksByPriority<DesktopTaskItem>;

function sessionToolCount(hub: HubSnapshot, sessionId: string): number {
  let count = 0;
  for (const turn of hub.details[sessionId]?.turns ?? []) {
    for (const block of turn.blocks) {
      if (block.kind === "tools") count += block.calls.length;
    }
  }
  return count;
}

function repoMatchesLeader(hub: HubSnapshot, repo: Repo, leader: Session): boolean {
  if (repo.leaders.some((l) => l.id === leader.id)) return true;
  const pKey = sessionProjectKey(hub, leader);
  if (repo.projectId) {
    if (pKey !== repo.projectId) return false;
    return !repo.machineKey || repo.machineKey === scopeForSession(hub, leader).key;
  }
  return Boolean(repo.project && leader.project === repo.project && (!repo.machine || leader.machine === repo.machine));
}

function hydrateTask(
  hub: HubSnapshot,
  entry: TaskEntry,
  repos: readonly Repo[],
): { item: DesktopTaskItem; repo?: Repo } {
  const leaders = entry.leaderIds
    .map((id) => sessionById(hub, id))
    .filter((s): s is Session => Boolean(s));
  const allLeaders = entry.allLeaderIds
    .map((id) => sessionById(hub, id))
    .filter((s): s is Session => Boolean(s));
  const primary = leaders[0] ?? allLeaders[0]!;
  const repo = repos.find((r) => repoMatchesLeader(hub, r, primary));
  const parentKeeper =
    entry.byKeeper && primary.parentId ? sessionById(hub, primary.parentId) : undefined;

  const workers: DesktopWorkerItem[] = entry.workers
    .map((w) => {
      const session = sessionById(hub, w.id);
      if (!session) return undefined;
      const parent = sessionById(hub, w.parentLeaderId);
      const rawParentName = parent ? sessionName(parent) : "";
      const parentLeaderName =
        parent && (!rawParentName || rawParentName === entry.title)
          ? desktopAgentLabel(parent.agent)
          : rawParentName;
      return {
        ...w,
        session,
        parentLeaderName,
        toolCount: sessionToolCount(hub, w.id),
      };
    })
    .filter((w): w is DesktopWorkerItem => Boolean(w));

  const item: DesktopTaskItem = {
    ...entry,
    task: taskById(hub, entry.id),
    projectKey: repo?.key ?? entry.projectId ?? primary.project ?? "",
    projectName: repo?.project ?? entry.projectName ?? primary.project ?? "",
    machineKey: repo?.machineKey,
    keeperName: parentKeeper ? sessionName(parentKeeper) : undefined,
    leaders,
    allLeaders,
    workers,
    beats: sessionRhythmBars(hub, primary),
  };
  return { item, repo };
}

/**
 * Builds the desktop layout I model by adapting `@/model/tasks`'s shared
 * TaskModel onto desktop machine/project sections and hydrated session objects.
 */
export function buildDesktopModel(
  hub: HubSnapshot,
  localMachineId?: string,
  options: DesktopModelOptions = {},
): DesktopModel {
  const finishingSessionIds = options.finishingSessionIds ?? EMPTY_SET;
  const base = buildTaskModel(hub, options);

  const repos = treeReposOf(hub, localMachineId);
  const solo = soloSessionsOf(hub, localMachineId).filter((s) => !isSessionFinished(s, finishingSessionIds));
  const machineGroups = machineGroupsOf(hub, repos, solo, localMachineId);

  const tasksByRepoKey = new Map<string, DesktopTaskItem[]>();
  const taskByIdMap = new Map<string, DesktopTaskItem>();
  const taskBySessionId = new Map<string, DesktopTaskItem>();

  const registerTask = (entry: TaskEntry): DesktopTaskItem => {
    const { item, repo } = hydrateTask(hub, entry, repos);
    taskByIdMap.set(item.id, item);
    for (const l of item.allLeaders) taskBySessionId.set(l.id, item);
    for (const w of item.workers) taskBySessionId.set(w.id, item);
    if (repo) {
      const bucket = tasksByRepoKey.get(repo.key);
      if (bucket) bucket.push(item);
      else tasksByRepoKey.set(repo.key, [item]);
    }
    return item;
  };

  const tasks = base.tasks.map(registerTask);
  const doneTasks = base.doneTasks.map(registerTask);

  const repoKeyForSession = (sessionId: string): string | undefined => {
    const byTask = taskBySessionId.get(sessionId);
    if (byTask?.projectKey) return byTask.projectKey;
    const session = sessionById(hub, sessionId);
    if (!session) return undefined;
    return repos.find((r) => r.smith?.id === session.id || repoMatchesLeader(hub, r, session))?.key;
  };

  const needs: DesktopNeedItem[] = base.needs.map((n) => {
    const projectKey = (n.taskId ? taskByIdMap.get(n.taskId)?.projectKey : undefined) ?? repoKeyForSession(n.sessionId);
    return projectKey ? { ...n, projectKey } : { ...n };
  });

  const needsByRepo = new Map<string, { count: number; latest: number }>();
  for (const n of needs) {
    if (!n.projectKey) continue;
    const activity = needsByRepo.get(n.projectKey) ?? { count: 0, latest: 0 };
    activity.count++;
    activity.latest = Math.max(activity.latest, n.since, sessionById(hub, n.sessionId)?.updatedAt ?? 0);
    needsByRepo.set(n.projectKey, activity);
  }

  const projects: DesktopProjectGroup[] = [];
  const projectByKey = new Map<string, DesktopProjectGroup>();

  for (const repo of repos) {
    const bucket = (tasksByRepoKey.get(repo.key) ?? []).sort(
      (a, b) =>
        (a.allLeaders[0]?.startedAt ?? 0) - (b.allLeaders[0]?.startedAt ?? 0) ||
        (a.id < b.id ? -1 : a.id > b.id ? 1 : 0),
    );
    const activeTasks = bucket.filter((t) => !t.done);
    const repoDoneTasks = bucket.filter((t) => t.done);
    const keepers = (repo.smiths ?? (repo.smith ? [repo.smith] : []))
      .filter((s) => !s.ended && !isSessionFinished(s, finishingSessionIds));
    const hasUnread = activeTasks.some((t) => t.state === "new") || keepers.some((s) => s.attention === "new");
    const needActivity = needsByRepo.get(repo.key);
    const lastActivityAt = Math.max(
      projectById(hub, repo.projectId)?.createdAt ?? 0,
      needActivity?.latest ?? 0,
      repo.lastSmith?.updatedAt ?? 0,
      ...keepers.map((s) => Math.max(s.updatedAt, s.turnStartedAt ?? 0)),
      ...bucket.map((t) => t.lastActivityAt),
    );

    const group: DesktopProjectGroup = {
      key: repo.key,
      projectId: repo.projectId,
      name: repo.project,
      machine: repo.machine,
      machineId: repo.machineId,
      machineKey: repo.machineKey,
      where: repo.where,
      dir: repo.dir,
      keeper: repo.smith,
      lastKeeper: repo.lastSmith,
      activeTasks,
      doneTasks: repoDoneTasks,
      needCount: needActivity?.count ?? 0,
      hasUnread,
      keeperWorking: keepers.some(isSessionBusy),
      lastActivityAt,
    };
    projects.push(group);
    projectByKey.set(repo.key, group);
  }

  const sections: DesktopMachineSection[] = machineGroups.map((group) => ({
    group,
    ...splitDesktopProjects(group.repos.map((r) => projectByKey.get(r.key)).filter((p): p is DesktopProjectGroup => Boolean(p))),
    solo: group.solo.filter((s) => !isSessionFinished(s, finishingSessionIds)),
  }));

  const localMachine = sections.find((s) => s.group.local) ?? sections[0];
  const otherMachines = sections.filter((s) => s !== localMachine);

  const fireKeeper = hub.sessions.find((s) => s.role === "super" && !s.paneUnverified && isLiveOrUserTroubled(hub, s));
  const fireKeeperWorking = Boolean(fireKeeper && (isSessionBusy(fireKeeper) || fireKeeper.fireKeeperBusy));

  return {
    localMachine,
    otherMachines,
    projects,
    tasks,
    doneTasks,
    taskById: taskByIdMap,
    taskBySessionId,
    needs,
    fireKeeper,
    fireKeeperWorking,
    caps: taskCapabilities(hub),
  };
}
