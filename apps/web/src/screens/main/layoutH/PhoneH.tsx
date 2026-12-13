import { useEffect, useMemo, useRef, useState } from "react";

import { canAddProject } from "@/model/addProject";
import { homeModelOf } from "@/model/homeSnapshot";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectById, projectKeepers, sessionById, sessionProjectKey } from "@/model/selectors";
import type { TaskEntry } from "@/model/tasks";
import type { ProjectView } from "@/model/types";
import { useActiveSpace, useSpaces } from "@/spaces";

import type { PluginsInitial } from "../../plugins/PluginsPage";
import { BoardPage } from "../../board/BoardPage";
import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { repoOfSession, treeReposOf, type Repo } from "../layoutI/model";
import { AddProjectSheet } from "../AddProjectSheet";
import type { Place } from "../parts";
import { useReportPlace } from "../place";
import { StartPage, type StartPageSeed } from "../start/StartPage";
import { useShort } from "../useForm";
import { ConversationScreen, NoSmithScreen, WorkerScreen } from "./ConversationScreen";
import { DecisionSheet } from "./DecisionSheet";
import { DispatchSheet, type AddedProjectRequest, type DispatchMode } from "./DispatchSheet";
import { DoneTasksPage } from "./DoneTasksPage";
import { FinishConfirmSheet, FinishUndoBar } from "./FinishConfirmSheet";
import { FireKeeperPage, NO_FIRE_KEEPER_H } from "./FireKeeperPage";
import { nameOf } from "./names";
import { NavStack, type NavFrame } from "./NavStack";
import { RoutePage } from "./Pages";
import { buildPhoneHomeModel, findTaskForSession } from "./phoneModel";
import { PhoneSearchSheet } from "./PhoneSearchSheet";
import { ProjectScreen } from "./ProjectScreen";
import { RootList } from "./RootList";
import { TaskScreen } from "./TaskScreen";
import { useAsks } from "./useAsks";
import type { NeedYouItem } from "./useAsks";
import { usePhoneFinish } from "./usePhoneFinish";

type PhoneFrame =
  | { kind: "start"; seed?: StartPageSeed; backLabel: string }
  | { kind: "task"; taskId: string; initialLeaderId?: string; initialWorkerId?: string; openSeq?: number; backLabel: string }
  | { kind: "project"; repoKey: string }
  | { kind: "project-page"; id: string; tab?: ProjectSegment; conflictNoteId?: string; sheet?: "rename" | "remove" }
  | { kind: "board"; id: string; backLabel: string }
  | { kind: "session"; id: string; backLabel: string; jumpSeq?: number }
  | { kind: "worker"; id: string; backLabel: string }
  | { kind: "fire-keeper"; backLabel: string }
  | { kind: "no-smith"; repoKey: string; backLabel: string }
  | { kind: "done-tasks"; machineId: string; projectId: string; backLabel: string }
  | { kind: "solo"; machineId?: string; backLabel: string }
  | { kind: "manage"; backLabel: string; plugins?: PluginsInitial | true; addSpaceSheet?: boolean }
  | { kind: "machine"; name: string; backLabel: string };

function frameKey(frame: PhoneFrame): string {
  switch (frame.kind) {
    case "start":
      return "start";
    case "task":
      return `task:${frame.taskId}`;
    case "project":
      return `project:${frame.repoKey}`;
    case "project-page":
      return `project-page:${frame.id}`;
    case "board":
      return `board:${frame.id}`;
    case "session":
      return `session:${frame.id}`;
    case "worker":
      return `worker:${frame.id}`;
    case "fire-keeper":
      return "fire-keeper";
    case "no-smith":
      return `no-smith:${frame.repoKey}`;
    case "done-tasks":
      return `done-tasks:${frame.machineId}:${frame.projectId}`;
    case "solo":
      return frame.machineId ? `solo:${frame.machineId}` : "solo";
    case "manage":
      return "manage";
    case "machine":
      return `machine:${frame.name}`;
  }
}

/**
 * Layout H on a phone (< 600 px, IA-1):
 * - Root: one list (Fire Keeper, 需要你, 项目, 独行).
 * - Pushes: Project screen, Keeper / Leader / Solo / Fire Keeper conversation,
 *   read-only Worker screen, Project ledger/tasks page, 管理/电脑页.
 * - Stack stays mounted underneath for scroll/draft memory and swipe-back peek.
 */
export function PhoneH({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const short = useShort();
  const activeSpace = useActiveSpace();
  const spaces = useSpaces();
  const multiSpace = Boolean(spaces && spaces.visible.length > 1);
  const rootTitle = multiSpace && activeSpace ? activeSpace.name : "Bonfire";

  const [selectedMachineId, setSelectedMachineId] = useState<string>("all");
  const [searchOpen, setSearchOpen] = useState(false);
  const taskByIdRef = useRef<Map<string, TaskEntry>>(new Map());
  const stackRef = useRef<PhoneFrame[]>([]);
  const openSeqRef = useRef(0);
  const finish = usePhoneFinish(hub, transport, {
    findTask: (taskId) => taskByIdRef.current.get(taskId),
    onOptimisticHide: (target) => {
      if (target.kind !== "task") return;
      const cur = stackRef.current;
      const idx = cur.findIndex((f) => f.kind === "task" && f.taskId === target.taskId);
      if (idx < 0) return;
      const snapshot = cur;
      setStack(cur.slice(0, idx));
      return () => setStack(snapshot);
    },
  });
  const phoneModel = useMemo(
    () =>
      buildPhoneHomeModel(hub, {
        selectedMachineId,
        finishingTaskIds: finish.finishingTaskIds,
        finishingSessionIds: finish.finishingSessionIds,
      }),
    [finish.finishingSessionIds, finish.finishingTaskIds, hub, selectedMachineId],
  );
  useEffect(() => {
    taskByIdRef.current = new Map([
      ...phoneModel.tasks.map((t) => [t.id, t] as const),
      ...phoneModel.doneTasks.map((t) => [t.id, t] as const),
    ]);
  }, [phoneModel.doneTasks, phoneModel.tasks]);

  const repos = treeReposOf(hub, localMachine);
  const homeModel = useMemo(() => homeModelOf(hub, { localMachineId: localMachine }), [hub, localMachine]);
  const homeNeeds = useMemo(
    () => [...homeModel.needYou.visible, ...homeModel.needYou.overflow],
    [homeModel.needYou.visible, homeModel.needYou.overflow],
  );
  const asks = useAsks({ announce: true });
  const jumpCounter = useRef(0);

  const [stack, setStack] = useState<PhoneFrame[]>(() => {
    const start: PhoneFrame[] = [];
    if (initial?.start) {
      start.push({
        kind: "start",
        seed: initial.start === true ? undefined : initial.start,
        backLabel: rootTitle,
      });
      return start;
    }
    if (initial?.manage || initial?.plugins || initial?.addSpaceSheet) {
      start.push({
        kind: "manage",
        backLabel: rootTitle,
        plugins: initial.plugins,
        addSpaceSheet: initial.addSpaceSheet,
      });
      return start;
    }
    if (initial?.openFireKeeper || initial?.startFireKeeperSheet || initial?.swapFireKeeperSheet) {
      start.push({ kind: "fire-keeper", backLabel: rootTitle });
      return start;
    }
    if (initial?.board) {
      start.push({ kind: "board", id: initial.board, backLabel: rootTitle });
      return start;
    }
    if (initial?.project) {
      const repo = initial.openSmith ? repos.find((r) => r.projectId === initial.project || r.key === initial.project) : undefined;
      if (repo) {
        const smith = repo.smith ?? repo.lastSmith;
        return [
          { kind: "project", repoKey: repo.key },
          smith ? { kind: "session", id: smith.id, backLabel: repo.project } : { kind: "no-smith", repoKey: repo.key, backLabel: repo.project },
        ];
      }
      start.push({
        kind: "project-page",
        id: initial.project,
        tab: initial.projectTab,
        conflictNoteId: initial.projectConflictNoteId,
        sheet: initial.projectSheet,
      });
      return start;
    }
    if (initial?.session) {
      const target = sessionById(hub, initial.session);
      if (target?.role === "super") {
        start.push({ kind: "fire-keeper", backLabel: rootTitle });
        return start;
      }
      const matched = findTaskForSession(phoneModel, initial.session);
      if (matched) {
        start.push({
          kind: "task",
          taskId: matched.task.id,
          initialLeaderId: matched.leaderId,
          initialWorkerId: matched.workerId,
          backLabel: rootTitle,
        });
        return start;
      }
      const pKey = target ? sessionProjectKey(hub, target) : undefined;
      const pName = pKey ? projectById(hub, pKey)?.name : target?.project;
      const parent = target?.role === "worker" && target.parentId ? sessionById(hub, target.parentId) : undefined;
      start.push({
        kind: "session",
        id: initial.session,
        backLabel: parent ? nameOf(parent) : (pName ?? rootTitle),
      });
    }
    return start;
  });
  useEffect(() => {
    stackRef.current = stack;
  }, [stack]);

  const [dispatching, setDispatching] = useState(false);
  const [dispatchMode, setDispatchMode] = useState<DispatchMode>("keeper");
  const [dispatchProject, setDispatchProject] = useState<string | undefined>();
  const [dispatchSeed, setDispatchSeed] = useState<StartPageSeed | undefined>();
  const [dispatchAddedProject, setDispatchAddedProject] = useState<AddedProjectRequest | undefined>();
  const [decisionOpen, setDecisionOpen] = useState(false);
  const [decisionKey, setDecisionKey] = useState<string | undefined>();
  const canAdd = canAddProject(hub.hub, hub.envs);
  const [addingProject, setAddingProject] = useState(() => Boolean(initial?.addProjectSheet && canAdd));

  const top = stack[stack.length - 1];
  const reportedPlace = useMemo<Place>(() => {
    if (!top) return { page: "fire-keeper" };
    switch (top.kind) {
      case "start":
        return { page: "agents", start: top.seed ?? true };
      case "task": {
        const task = phoneModel.tasks.find((t) => t.id === top.taskId) ?? phoneModel.doneTasks.find((t) => t.id === top.taskId);
        const sessionId = top.initialLeaderId ?? task?.leaderIds[0] ?? task?.allLeaderIds[0];
        return sessionId ? { page: "agents", session: sessionId } : { page: "agents" };
      }
      case "fire-keeper":
        return { page: "fire-keeper", openFireKeeper: true };
      case "session":
      case "worker":
        return { page: "agents", session: top.id };
      case "project": {
        const repo = repos.find((r) => r.key === top.repoKey);
        return { page: "agents", project: repo?.projectId ?? repo?.key };
      }
      case "project-page":
        return { page: "agents", project: top.id, projectTab: top.tab };
      case "board":
        return { page: "agents", board: top.id };
      case "no-smith": {
        const repo = repos.find((r) => r.key === top.repoKey);
        return { page: "agents", project: repo?.projectId ?? repo?.key };
      }
      case "manage":
        return { page: "fire-keeper", manage: true };
      default:
        return { page: "agents" };
    }
  }, [top, repos, phoneModel.tasks, phoneModel.doneTasks]);

  useReportPlace(reportedPlace, initial, onPlace);

  const canLaunch = canOpenNewSession(hub);

  const openStart = (seed?: StartPageSeed) => {
    setDispatchMode("manual");
    setDispatchProject(seed?.projectId);
    setDispatchSeed(seed);
    setDispatching(true);
  };

  const currentScreenBackLabel = (frame: PhoneFrame | undefined): string => {
    if (!frame) return rootTitle;
    switch (frame.kind) {
      case "task": {
        const task = phoneModel.tasks.find((t) => t.id === frame.taskId) ?? phoneModel.doneTasks.find((t) => t.id === frame.taskId);
        return task?.title ?? rootTitle;
      }
      case "project":
        return repos.find((r) => r.key === frame.repoKey)?.project ?? rootTitle;
      case "project-page":
        return projectById(hub, frame.id)?.name ?? rootTitle;
      case "board":
        return `${hub.boards.find((b) => b.id === frame.id)?.name ?? "看板"} 看板`;
      case "session": {
        const s = sessionById(hub, frame.id);
        return s ? nameOf(s) : rootTitle;
      }
      case "fire-keeper":
        return NAMES.superAgent;
      case "manage":
        return "设置";
      case "done-tasks":
        return "已完成";
      case "solo":
        return "其他会话";
      case "machine":
        return frame.name;
      default:
        return rootTitle;
    }
  };

  const push = (frame: PhoneFrame) => {
    setStack((cur) => {
      const curTop = cur[cur.length - 1];
      if (curTop && frameKey(curTop) === frameKey(frame)) {
        if ((frame.kind === "session" && frame.jumpSeq) || frame.kind === "task") {
          return [...cur.slice(0, -1), { ...curTop, ...frame }];
        }
        return cur;
      }
      return [...cur, frame];
    });
  };

  const pop = () => setStack((cur) => cur.slice(0, -1));

  const frameBelongsToProject = (frame: PhoneFrame, projectId: string): boolean => {
    if (frame.kind === "project-page") return frame.id === projectId;
    if (frame.kind === "project" || frame.kind === "no-smith") {
      const matched = repos.find((r) => r.key === frame.repoKey);
      return (matched?.projectId ?? frame.repoKey) === projectId;
    }
    return false;
  };

  const handleProjectRemoved = (projectId: string) => {
    setStack((cur) => {
      const idx = cur.findIndex((f) => frameBelongsToProject(f, projectId));
      return idx >= 0 ? cur.slice(0, idx) : cur;
    });
  };

  const openSession = (id: string, opts?: { backLabel?: string; jump?: boolean }) => {
    const target = sessionById(hub, id);
    const back = opts?.backLabel ?? currentScreenBackLabel(top);
    if (target?.role === "super") {
      push({ kind: "fire-keeper", backLabel: back });
      return;
    }
    const matched = findTaskForSession(phoneModel, id);
    if (matched) {
      openSeqRef.current += 1;
      push({
        kind: "task",
        taskId: matched.task.id,
        initialLeaderId: matched.leaderId,
        initialWorkerId: matched.workerId,
        openSeq: openSeqRef.current,
        backLabel: back,
      });
      return;
    }
    if (target?.role === "worker") {
      push({ kind: "worker", id, backLabel: back });
      return;
    }
    if (opts?.jump) jumpCounter.current += 1;
    push({
      kind: "session",
      id,
      backLabel: back,
      jumpSeq: opts?.jump ? jumpCounter.current : undefined,
    });
  };

  const openDispatch = (projectId?: string) => {
    setDispatchMode("keeper");
    setDispatchProject(projectId);
    setDispatchSeed(selectedMachineId !== "all" ? { machineId: selectedMachineId, projectId } : undefined);
    setDispatching(true);
  };

  const openTask = (task: TaskEntry, opts?: { leaderId?: string; workerId?: string }) => {
    openSeqRef.current += 1;
    push({
      kind: "task",
      taskId: task.id,
      initialLeaderId: opts?.leaderId ?? task.leaderIds[0] ?? task.allLeaderIds[0],
      initialWorkerId: opts?.workerId,
      openSeq: openSeqRef.current,
      backLabel: currentScreenBackLabel(top),
    });
  };

  const openDecision = (key?: string) => {
    setDecisionKey(key);
    setDecisionOpen(true);
  };

  const openProjectScreen = (repo: Repo) => {
    push({ kind: "project", repoKey: repo.key });
  };

  const openProjectDetail = (projectId: string, tab?: ProjectSegment) => {
    if (!tab) {
      const matched = repos.find((r) => r.projectId === projectId || r.key === projectId);
      if (matched && top?.kind !== "project") {
        push({ kind: "project", repoKey: matched.key });
        return;
      }
    }
    push({ kind: "project-page", id: projectId, tab });
  };

  const handleJumpAsk = (item: NeedYouItem) => {
    openSession(item.session.id, { backLabel: rootTitle, jump: true });
  };

  const openAddedProject = (project: ProjectView | string) => {
    const projectId = typeof project === "string" ? project : project.id;
    setAddingProject(false);
    if (dispatching) {
      setDispatchAddedProject((cur) => ({ projectId, seq: (cur?.seq ?? 0) + 1 }));
      return;
    }
    if (top?.kind === "start") {
      setStack((cur) => cur.map((item) => item.kind === "start" ? { ...item, seed: { ...item.seed, projectId } } : item));
      return;
    }
    const latest = transport.getSnapshot();
    const projectName = (typeof project === "string" ? projectById(latest, projectId)?.name : project.name) ?? projectId;
    const smith =
      projectKeepers(latest, projectId)[0] ??
      latest.sessions
        .filter((s) => sessionProjectKey(latest, s) === projectId && s.role === "keeper")
        .sort((a, b) => a.startedAt - b.startedAt || a.id.localeCompare(b.id))
        .at(-1);
    setStack([
      { kind: "project", repoKey: projectId },
      smith ? { kind: "session", id: smith.id, backLabel: projectName } : { kind: "no-smith", repoKey: projectId, backLabel: projectName },
    ]);
  };

  const frames: NavFrame[] = [
    {
      key: "root",
      node: (
        <RootList
          asks={asks}
          model={homeModel}
          phoneModel={phoneModel}
          selectedMachineId={phoneModel.selectedMachineId}
          onSelectMachine={setSelectedMachineId}
          canFinish={finish.canFinish}
          focus={initial?.rootFocus}
          variant="phone"
          onOpenFireKeeper={() => push({ kind: "fire-keeper", backLabel: rootTitle })}
          onJumpAsk={handleJumpAsk}
          onOpenDecision={openDecision}
          onOpenProject={openProjectScreen}
          onProjectRemoved={handleProjectRemoved}
          onOpenTask={openTask}
          onOpenDoneTasks={(machineId, projectId) =>
            push({ kind: "done-tasks", machineId, projectId, backLabel: rootTitle })
          }
          onFinishTask={(task) =>
            finish.requestFinish({
              kind: "task",
              taskId: task.id,
              title: task.title,
              fallbackSessionId: task.leaderIds[0] ?? task.allLeaderIds[0],
            })
          }
          onOpenSession={(id) => openSession(id, { backLabel: rootTitle })}
          onOpenSolo={(machineId) => push({ kind: "solo", machineId, backLabel: rootTitle })}
          onOpenBoard={(id) => push({ kind: "board", id, backLabel: rootTitle })}
          onOpenMachine={(name) => push({ kind: "machine", name, backLabel: rootTitle })}
          onOpenSearch={() => setSearchOpen(true)}
          onDispatch={() => openDispatch()}
          onStartProject={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
          onAddProject={canAdd ? () => setAddingProject(true) : undefined}
          onManage={() => push({ kind: "manage", backLabel: rootTitle })}
          onOpenPlugins={() => push({ kind: "manage", backLabel: rootTitle, plugins: true })}
        />
      ),
    },
    ...stack.map((frame, index): NavFrame => {
      const key = frameKey(frame);
      const popToHere = () => setStack((cur) => cur.slice(0, index));
      const replaceWithSmith = (id: string, backLabel: string) =>
        setStack((cur) => cur.map((item) => item === frame ? { kind: "session", id, backLabel } : item));
      switch (frame.kind) {
        case "start":
          return {
            key,
            node: (
              <StartPage
                layout="phone"
                seed={frame.seed}
                backLabel={frame.backLabel}
                onBack={popToHere}
                onStarted={(id) => {
                  const latest = transport.getSnapshot();
                  const created = sessionById(latest, id);
                  const createdProject = created ? sessionProjectKey(latest, created) : undefined;
                  const back = (createdProject ? projectById(latest, createdProject)?.name : undefined) ?? frame.backLabel;
                  setStack((cur) => cur.map((item) => item === frame ? { kind: "session", id, backLabel: back } : item));
                }}
                onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
              />
            ),
          };
        case "task": {
          const task =
            phoneModel.tasks.find((t) => t.id === frame.taskId) ??
            phoneModel.doneTasks.find((t) => t.id === frame.taskId);
          return {
            key,
            node: (
              <TaskScreen
                task={task}
                initialLeaderId={frame.initialLeaderId}
                initialWorkerId={frame.initialWorkerId}
                openSeq={frame.openSeq}
                backLabel={frame.backLabel}
                safeTop
                safeBottom
                canFinish={finish.canFinish}
                onBack={popToHere}
                onOpenSession={(id) => openSession(id, { backLabel: task?.title ?? frame.backLabel })}
                onReplaceSession={(id) => openSession(id, { backLabel: frame.backLabel })}
                onOpenProject={openProjectDetail}
                onAddLeader={
                  canLaunch
                    ? (targetTask) =>
                        openStart({
                          projectId: targetTask.projectId,
                          machineId: targetTask.machineId,
                          role: "leader",
                        })
                    : undefined
                }
                onAddWorker={
                  canLaunch
                    ? (targetTask) =>
                        openStart({
                          projectId: targetTask.projectId,
                          machineId: targetTask.machineId,
                          role: "leader",
                        })
                    : undefined
                }
                onFinishTask={(targetTask) =>
                  finish.requestFinish({
                    kind: "task",
                    taskId: targetTask.id,
                    title: targetTask.title,
                    fallbackSessionId: targetTask.leaderIds[0] ?? targetTask.allLeaderIds[0],
                  })
                }
                onFinishSession={(sessionId, title) =>
                  finish.requestFinish({ kind: "session", sessionId, title })
                }
              />
            ),
          };
        }
        case "project": {
          const repo = repos.find((r) => r.key === frame.repoKey);
          const pid = repo?.projectId ?? repo?.project ?? frame.repoKey;
          return {
            key,
            node: repo ? (
              <ProjectScreen
                repo={repo}
                asks={asks}
                backLabel={rootTitle}
                variant="phone"
                onBack={popToHere}
                onOpenSession={(id) => openSession(id, { backLabel: repo.project })}
                onOpenNoSmith={(r) => push({ kind: "no-smith", repoKey: r.key, backLabel: r.project })}
                onOpenProjectTab={(tab) => push({ kind: "project-page", id: pid, tab })}
                onOpenBoard={(id) => push({ kind: "board", id, backLabel: repo.project })}
                onStartProject={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
                onProjectRemoved={handleProjectRemoved}
              />
            ) : (
              <LazyProjectPage
                projectId={pid}
                mode="page"
                asks={asks}
                onBack={popToHere}
                short={short}
                onOpenSession={(id) => openSession(id, { backLabel: rootTitle })}
                onOpenProject={(id) => openProjectDetail(id)}
                onRemoved={handleProjectRemoved}
                onOpenBoard={(id) => push({ kind: "board", id, backLabel: rootTitle })}
                onDispatch={(id) => openDispatch(id)}
                onNewSession={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
              />
            ),
          };
        }
        case "project-page":
          return {
            key,
            node: (
              <LazyProjectPage
                key={frame.id}
                projectId={frame.id}
                mode="page"
                initialTab={frame.tab}
                initialConflictNoteId={frame.conflictNoteId}
                initialSheet={frame.sheet}
                asks={asks}
                onBack={popToHere}
                short={short}
                onOpenSession={(id) => openSession(id, { backLabel: projectById(hub, frame.id)?.name ?? rootTitle })}
                onOpenProject={(id) => openProjectDetail(id)}
                onRemoved={handleProjectRemoved}
                onOpenBoard={(id) => push({ kind: "board", id, backLabel: projectById(hub, frame.id)?.name ?? rootTitle })}
                onDispatch={(id) => openDispatch(id)}
                onNewSession={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
              />
            ),
          };
        case "board": {
          const boardTitle = `${hub.boards.find((b) => b.id === frame.id)?.name ?? "看板"} 看板`;
          return {
            key,
            node: (
              <BoardPage
                boardId={frame.id}
                backLabel={frame.backLabel}
                short={short}
                onBack={popToHere}
                onOpenSession={(id) => openSession(id, { backLabel: boardTitle })}
              />
            ),
          };
        }
        case "session": {
          const session = sessionById(hub, frame.id);
          const sessionBack = frame.backLabel || rootTitle;
          const workerBack = session ? nameOf(session) : sessionBack;
          return {
            key,
            node: (
              <ConversationScreen
                sessionId={frame.id}
                backLabel={sessionBack}
                asks={asks}
                scrollToQuestion={frame.jumpSeq}
                safeTop
                safeBottom
                defaultContextOpen={initial?.contextOpen}
                defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
                defaultWorktreeDeleteConfirm={initial?.worktreeDeleteConfirm}
                composerStopping={initial?.composerStopping}
                onBack={popToHere}
                onOpenSession={(id) => openSession(id, { backLabel: workerBack })}
                onReplaceSession={(id) => replaceWithSmith(id, sessionBack)}
                onOpenWorker={(workerId) => push({ kind: "worker", id: workerId, backLabel: workerBack })}
                onOpenProject={openProjectDetail}
                onOpenStart={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
                onProjectRemoved={handleProjectRemoved}
                onDispatch={(pid) => openDispatch(pid)}
                onSmithStarted={(id) => replaceWithSmith(id, sessionBack)}
              />
            ),
          };
        }
        case "worker":
          return {
            key,
            node: (
              <WorkerScreen
                workerId={frame.id}
                backLabel={frame.backLabel}
                safeTop
                safeBottom
                onBack={popToHere}
                onOpenLeader={popToHere}
                onOpenSession={(id) => openSession(id, { backLabel: frame.backLabel })}
                onReplaceSession={(id) =>
                  setStack((cur) => cur.map((item) => (item === frame ? { kind: "worker", id, backLabel: frame.backLabel } : item)))
                }
              />
            ),
          };
        case "fire-keeper":
          return {
            key,
            node: (
              <FireKeeperPage
                onOpen={(id) => openSession(id, { backLabel: NAMES.superAgent })}
                onOpenProject={(id) => openProjectDetail(id)}
                elsewhere={NO_FIRE_KEEPER_H}
                initialStartSheet={initial?.startFireKeeperSheet}
                initialSwapSheet={initial?.swapFireKeeperSheet}
                onOpenPlugins={() => push({ kind: "manage", backLabel: NAMES.superAgent, plugins: true })}
                onBack={popToHere}
                backLabel={frame.backLabel}
                showHeader
                safeTop
                safeBottom
              />
            ),
          };
        case "no-smith": {
          const canonical = projectById(hub, frame.repoKey);
          const repo = repos.find((r) => r.key === frame.repoKey) ?? {
            key: frame.repoKey,
            project: canonical?.name ?? frame.repoKey,
            projectId: canonical?.id,
            machine: canonical?.machines.join(" · ") ?? "",
          };
          return {
            key,
            node: (
              <NoSmithScreen
                repo={repo}
                backLabel={frame.backLabel}
                safeTop
                safeBottom
                onBack={popToHere}
                onStarted={(id) => replaceWithSmith(id, frame.backLabel)}
              />
            ),
          };
        }
        case "done-tasks": {
          const machine = phoneModel.machines.find((m) => m.id === frame.machineId);
          const proj = machine?.projects.find((p) => p.id === frame.projectId);
          const doneList = (proj?.doneTaskIds ?? [])
            .map((id) => phoneModel.doneTasks.find((t) => t.id === id))
            .filter((t): t is TaskEntry => Boolean(t));
          return {
            key,
            node: (
              <DoneTasksPage
                hub={hub}
                machineName={machine?.name ?? frame.machineId}
                projectName={proj?.name ?? frame.projectId}
                tasks={doneList}
                backLabel={frame.backLabel}
                onBack={popToHere}
                onOpenTask={openTask}
              />
            ),
          };
        }
        case "solo":
          return {
            key,
            node: (
              <RoutePage
                route={{ kind: "solo", machineId: frame.machineId }}
                asks={asks}
                onOpen={(id) => openSession(id, { backLabel: "其他会话" })}
                onBack={popToHere}
                backLabel={frame.backLabel}
                short={short}
              />
            ),
          };
        case "manage":
          return {
            key,
            node: (
              <RoutePage
                route={{ kind: "manage", plugins: frame.plugins, addSpaceSheet: frame.addSpaceSheet }}
                asks={asks}
                onOpen={(id) => openSession(id, { backLabel: "管理" })}
                onOpenProject={(id) => openProjectDetail(id)}
                onOpenBoard={(id) => push({ kind: "board", id, backLabel: "管理" })}
                onOpenMachine={(name) => push({ kind: "machine", name, backLabel: "管理" })}
                onStartMachine={canLaunch ? (machineId) => openStart({ machineId }) : undefined}
                onBack={popToHere}
                backLabel={frame.backLabel}
                short={short}
              />
            ),
          };
        case "machine":
          return {
            key,
            node: (
              <RoutePage
                route={{ kind: "machine", name: frame.name }}
                asks={asks}
                onOpen={(id) => openSession(id, { backLabel: frame.name })}
                onOpenProject={(id) => openProjectDetail(id)}
                onOpenBoard={(id) => push({ kind: "board", id, backLabel: frame.name })}
                onStartMachine={canLaunch ? (machineId) => openStart({ machineId }) : undefined}
                onBack={popToHere}
                backLabel={frame.backLabel}
                short={short}
              />
            ),
          };
      }
    }),
  ];

  return (
    <div className="relative h-dvh bg-bg">
      <NavStack frames={frames} onPop={pop} />
      <DispatchSheet
        open={dispatching}
        onOpenChange={setDispatching}
        onOpen={(id) => openSession(id, { backLabel: rootTitle })}
        project={dispatchProject}
        initialMode={dispatchMode}
        seed={dispatchSeed}
        addedProject={dispatchAddedProject}
        onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
      />
      <DecisionSheet
        open={decisionOpen}
        initialKey={decisionKey}
        rows={homeNeeds}
        onOpenChange={setDecisionOpen}
        onOpenSession={(id) => openSession(id, { backLabel: rootTitle, jump: true })}
        onOpenBoard={(id) => push({ kind: "board", id, backLabel: rootTitle })}
      />
      <PhoneSearchSheet
        open={searchOpen}
        onOpenChange={setSearchOpen}
        hub={hub}
        model={phoneModel}
        onOpenTask={openTask}
        onOpenProject={(_machineId, projectId) => openProjectDetail(projectId)}
        onOpenSession={(id) => openSession(id, { backLabel: rootTitle })}
        onOpenFireKeeper={() => push({ kind: "fire-keeper", backLabel: rootTitle })}
      />
      <FinishConfirmSheet
        state={finish.confirmState}
        onConfirm={finish.confirmFinish}
        onCancel={finish.cancelConfirm}
      />
      <FinishUndoBar undo={finish.activeUndo} />
      {canAdd ? (
        <AddProjectSheet
          open={addingProject}
          onOpenChange={setAddingProject}
          onAdded={openAddedProject}
          onOpenProject={openAddedProject}
        />
      ) : null}
    </div>
  );
}

export { repoOfSession };
