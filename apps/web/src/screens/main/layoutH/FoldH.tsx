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
import { useBackHandler } from "@/ui/back";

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
import type { AddedProjectRequest } from "./DispatchSheet";
import { DoneTasksPage } from "./DoneTasksPage";
import { FinishConfirmSheet, FinishUndoBar } from "./FinishConfirmSheet";
import { FireKeeperPage, NO_FIRE_KEEPER_H } from "./FireKeeperPage";
import { nameOf } from "./names";
import { NavStack, type NavFrame } from "./NavStack";
import { NewTaskSheet, type NewTaskSheetMode } from "./NewTaskSheet";
import { RoutePage, SoloPage } from "./Pages";
import { allPhoneProjects, buildPhoneHomeModel, findTaskForSession } from "./phoneModel";
import { PhoneSearchSheet } from "./PhoneSearchSheet";
import { ProjectScreen } from "./ProjectScreen";
import { RootList } from "./RootList";
import { TaskScreen } from "./TaskScreen";
import { useAsks, type NeedYouItem } from "./useAsks";
import { usePhoneFinish } from "./usePhoneFinish";

type LeftFrame =
  | { kind: "project"; repoKey: string }
  | { kind: "done-tasks"; machineId: string; projectId: string }
  | { kind: "solo"; machineId?: string };

type FoldDetail =
  | { kind: "fire-keeper" }
  | { kind: "start"; seed?: StartPageSeed }
  | { kind: "task"; taskId: string; initialLeaderId?: string; initialWorkerId?: string; openSeq?: number }
  | { kind: "session"; id: string; jumpSeq?: number }
  | { kind: "board"; id: string }
  | { kind: "no-smith"; repoKey: string }
  | { kind: "project"; id: string; tab?: ProjectSegment; conflictNoteId?: string; sheet?: "rename" | "remove" }
  | { kind: "manage"; plugins?: PluginsInitial | true; addSpaceSheet?: boolean };

type RightOverlay =
  | { kind: "worker"; id: string; backLabel: string }
  | { kind: "board-session"; id: string; backLabel: string }
  | { kind: "machine"; name: string };

/**
 * Layout H on a Fold's inner screen / portrait tablet (600–1100 px, IA-1):
 * - Left pane (288–320 px): Root list pushing into a Project screen or Solo list.
 * - Right pane (flex-1): Selected Fire Keeper / conversation / ProjectPage / 管理,
 *   with push stack for read-only Worker or 电脑页.
 */
export function FoldH({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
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
  const detailRef = useRef<FoldDetail>({ kind: "fire-keeper" });
  const openSeqRef = useRef(0);
  const finish = usePhoneFinish(hub, transport, {
    findTask: (taskId) => taskByIdRef.current.get(taskId),
    onOptimisticHide: (target) => {
      if (target.kind !== "task") return;
      const cur = detailRef.current;
      if (cur.kind !== "task" || cur.taskId !== target.taskId) return;
      const snapshot = cur;
      setDetail({ kind: "fire-keeper" });
      return () => setDetail(snapshot);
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
  const initialSmithRepo = initial?.openSmith ? repos.find((r) => r.projectId === initial.project || r.key === initial.project) : undefined;

  const [leftStack, setLeftStack] = useState<LeftFrame[]>(() => {
    if (initialSmithRepo) return [{ kind: "project", repoKey: initialSmithRepo.key }];
    if (initial?.session && !findTaskForSession(phoneModel, initial.session)) {
      const repo = repoOfSession(hub, repos, initial.session);
      if (repo) return [{ kind: "project", repoKey: repo.key }];
    }
    return [];
  });

  const [detail, setDetail] = useState<FoldDetail>(() => {
    if (initial?.start) {
      return { kind: "start", seed: initial.start === true ? undefined : initial.start };
    }
    if (initial?.manage || initial?.plugins || initial?.addSpaceSheet) {
      return { kind: "manage", plugins: initial.plugins, addSpaceSheet: initial.addSpaceSheet };
    }
    if (initial?.board) {
      return { kind: "board", id: initial.board };
    }
    if (initialSmithRepo) {
      const smith = initialSmithRepo.smith ?? initialSmithRepo.lastSmith;
      return smith ? { kind: "session", id: smith.id } : { kind: "no-smith", repoKey: initialSmithRepo.key };
    }
    if (initial?.project) {
      return {
        kind: "project",
        id: initial.project,
        tab: initial.projectTab,
        conflictNoteId: initial.projectConflictNoteId,
        sheet: initial.projectSheet,
      };
    }
    if (initial?.session) {
      const s = sessionById(hub, initial.session);
      if (s?.role === "super") return { kind: "fire-keeper" };
      const matched = findTaskForSession(phoneModel, initial.session);
      if (matched) {
        return {
          kind: "task",
          taskId: matched.task.id,
          initialLeaderId: matched.leaderId,
          initialWorkerId: matched.workerId,
        };
      }
      return { kind: "session", id: initial.session };
    }
    return { kind: "fire-keeper" };
  });
  useEffect(() => {
    detailRef.current = detail;
  }, [detail]);

  const [rightOverlay, setRightOverlay] = useState<RightOverlay | null>(null);
  useBackHandler(!leftStack.length && !rightOverlay && detail.kind !== "fire-keeper", () => {
    setDetail({ kind: "fire-keeper" });
    return true;
  }, "page");

  const [newTaskOpen, setNewTaskOpen] = useState(false);
  const [newTaskMode, setNewTaskMode] = useState<NewTaskSheetMode>({ kind: "task" });
  const [dispatchAddedProject, setDispatchAddedProject] = useState<AddedProjectRequest | undefined>();
  const [decisionOpen, setDecisionOpen] = useState(false);
  const [decisionKey, setDecisionKey] = useState<string | undefined>();
  const canAdd = canAddProject(hub.hub, hub.envs);
  const [addingProject, setAddingProject] = useState(() => Boolean(initial?.addProjectSheet && canAdd));

  const reportedPlace = useMemo<Place>(() => {
    if (rightOverlay?.kind === "worker" || rightOverlay?.kind === "board-session") return { page: "agents", session: rightOverlay.id };
    switch (detail.kind) {
      case "start":
        return { page: "agents", start: detail.seed ?? true };
      case "task": {
        const task = phoneModel.tasks.find((t) => t.id === detail.taskId) ?? phoneModel.doneTasks.find((t) => t.id === detail.taskId);
        const sessionId = detail.initialLeaderId ?? task?.leaderIds[0] ?? task?.allLeaderIds[0];
        return sessionId ? { page: "agents", session: sessionId } : { page: "agents" };
      }
      case "fire-keeper":
        return { page: "fire-keeper", ...(initial?.openFireKeeper ? { openFireKeeper: true } : {}) };
      case "session":
        return { page: "agents", session: detail.id };
      case "board":
        return { page: "agents", board: detail.id };
      case "project":
        return { page: "agents", project: detail.id, projectTab: detail.tab };
      case "no-smith": {
        const repo = repos.find((r) => r.key === detail.repoKey);
        return { page: "agents", project: repo?.projectId ?? repo?.key };
      }
      case "manage":
        return { page: "fire-keeper", manage: true };
    }
  }, [detail, rightOverlay, repos, initial?.openFireKeeper, phoneModel.tasks, phoneModel.doneTasks]);

  useReportPlace(reportedPlace, initial, onPlace);

  const canLaunch = canOpenNewSession(hub);

  const openStart = (seed?: StartPageSeed) => {
    setRightOverlay(null);
    setDetail({ kind: "start", seed });
  };

  const openDispatch = (projectId?: string) => {
    setNewTaskMode({
      kind: "task",
      projectId,
      machineId: selectedMachineId !== "all" ? selectedMachineId : undefined,
    });
    setNewTaskOpen(true);
  };

  const openAddLeader = (task: TaskEntry) => {
    setNewTaskMode({ kind: "leader", task });
    setNewTaskOpen(true);
  };

  const openAddWorker = (task: TaskEntry, parentLeaderId?: string) => {
    setNewTaskMode({ kind: "worker", task, defaultParentLeaderId: parentLeaderId });
    setNewTaskOpen(true);
  };

  const openDecision = (key?: string) => {
    setDecisionKey(key);
    setDecisionOpen(true);
  };

  const openSession = (id: string, opts?: { jump?: boolean }) => {
    if (asks.expanded === id) asks.collapse();
    const latest = transport.getSnapshot();
    const s = sessionById(latest, id) ?? sessionById(hub, id);
    if (s?.role === "super") {
      setRightOverlay(null);
      setDetail({ kind: "fire-keeper" });
      return;
    }
    const latestModel = buildPhoneHomeModel(latest, { selectedMachineId });
    const matched = findTaskForSession(latestModel, id) ?? findTaskForSession(phoneModel, id);
    if (matched) {
      setRightOverlay(null);
      openSeqRef.current += 1;
      setDetail({
        kind: "task",
        taskId: matched.task.id,
        initialLeaderId: matched.leaderId,
        initialWorkerId: matched.workerId,
        openSeq: openSeqRef.current,
      });
      return;
    }
    if (s?.role === "worker") {
      const parent = s.parentId ? sessionById(hub, s.parentId) : undefined;
      if (parent) {
        setDetail({ kind: "session", id: parent.id });
        setRightOverlay({ kind: "worker", id: s.id, backLabel: nameOf(parent) });
      } else {
        setRightOverlay({ kind: "worker", id: s.id, backLabel: rootTitle });
      }
      return;
    }
    setRightOverlay(null);
    if (opts?.jump) jumpCounter.current += 1;
    setDetail({ kind: "session", id, jumpSeq: opts?.jump ? jumpCounter.current : undefined });
  };
  const replaceWithSmith = (id: string) =>
    setDetail((current) => current === detail ? { kind: "session", id } : current);

  const openTask = (task: TaskEntry, opts?: { leaderId?: string; workerId?: string }) => {
    setRightOverlay(null);
    openSeqRef.current += 1;
    setDetail({
      kind: "task",
      taskId: task.id,
      initialLeaderId: opts?.leaderId ?? task.leaderIds[0] ?? task.allLeaderIds[0],
      initialWorkerId: opts?.workerId,
      openSeq: openSeqRef.current,
    });
  };

  const openProjectFromRoot = (repo: Repo) => {
    setLeftStack([{ kind: "project", repoKey: repo.key }]);
    const liveSmith = repo.smith ?? repo.smiths?.[0];
    if (liveSmith) openSession(liveSmith.id);
    else if (repo.lastSmith) openSession(repo.lastSmith.id);
    else {
      setRightOverlay(null);
      setDetail({ kind: "no-smith", repoKey: repo.key });
    }
  };

  const openProjectPage = (projectId: string, tab?: ProjectSegment) => {
    setRightOverlay(null);
    setDetail({ kind: "project", id: projectId, tab });
  };

  const leftFrameBelongsToProject = (frame: LeftFrame, projectId: string): boolean => {
    if (frame.kind !== "project") return false;
    const matched = repos.find((r) => r.key === frame.repoKey);
    return (matched?.projectId ?? frame.repoKey) === projectId;
  };

  const handleProjectRemoved = (projectId: string) => {
    const hadLeftFrame = leftStack.some((f) => leftFrameBelongsToProject(f, projectId));
    setLeftStack((cur) => {
      const idx = cur.findIndex((f) => leftFrameBelongsToProject(f, projectId));
      return idx >= 0 ? cur.slice(0, idx) : cur;
    });
    setDetail((cur) => {
      if (cur.kind === "project" && cur.id === projectId) return { kind: "fire-keeper" };
      if (cur.kind === "no-smith") {
        const matched = repos.find((r) => r.key === cur.repoKey);
        if ((matched?.projectId ?? cur.repoKey) === projectId) return { kind: "fire-keeper" };
      }
      if (cur.kind === "session" && hadLeftFrame) {
        const s = sessionById(hub, cur.id);
        if (s?.role === "keeper") return { kind: "fire-keeper" };
      }
      return cur;
    });
    setRightOverlay(null);
  };

  const openAddedProject = (project: ProjectView | string) => {
    const projectId = typeof project === "string" ? project : project.id;
    setAddingProject(false);
    if (newTaskOpen) {
      setDispatchAddedProject((cur) => ({ projectId, seq: (cur?.seq ?? 0) + 1 }));
      return;
    }
    if (detail.kind === "start") {
      setDetail({ kind: "start", seed: { ...detail.seed, projectId } });
      return;
    }
    const latest = transport.getSnapshot();
    const smith =
      projectKeepers(latest, projectId)[0] ??
      latest.sessions
        .filter((s) => sessionProjectKey(latest, s) === projectId && s.role === "keeper")
        .sort((a, b) => a.startedAt - b.startedAt || a.id.localeCompare(b.id))
        .at(-1);
    setLeftStack([{ kind: "project", repoKey: projectId }]);
    setRightOverlay(null);
    setDetail(smith ? { kind: "session", id: smith.id } : { kind: "no-smith", repoKey: projectId });
  };

  const handleJumpAsk = (item: NeedYouItem) => {
    const repo = repoOfSession(hub, repos, item.session.id);
    if (repo) setLeftStack([{ kind: "project", repoKey: repo.key }]);
    openSession(item.session.id, { jump: true });
  };

  const selectedSessionId = detail.kind === "session" ? detail.id : undefined;
  const selectedTaskId = detail.kind === "task" && !rightOverlay ? detail.taskId : undefined;
  const topLeft = leftStack[leftStack.length - 1];
  const selectedProjectKey = topLeft?.kind === "project" ? topLeft.repoKey : undefined;

  const leftFrames: NavFrame[] = [
    {
      key: "fold-root",
      node: (
        <RootList
          asks={asks}
          model={homeModel}
          phoneModel={phoneModel}
          selectedMachineId={phoneModel.selectedMachineId}
          onSelectMachine={setSelectedMachineId}
          canFinish={finish.canFinish}
          focus={initial?.rootFocus}
          variant="fold"
          selectedFireKeeper={detail.kind === "fire-keeper" && !rightOverlay}
          selectedSessionId={selectedSessionId}
          selectedTaskId={selectedTaskId}
          selectedProjectKey={selectedProjectKey}
          selectedBoardId={detail.kind === "board" && !rightOverlay ? detail.id : undefined}
          onOpenFireKeeper={() => {
            setRightOverlay(null);
            setDetail({ kind: "fire-keeper" });
          }}
          onJumpAsk={handleJumpAsk}
          onOpenDecision={openDecision}
          onOpenProject={openProjectFromRoot}
          onProjectRemoved={handleProjectRemoved}
          onOpenTask={openTask}
          onOpenDoneTasks={(machineId, projectId) => setLeftStack([{ kind: "done-tasks", machineId, projectId }])}
          onFinishTask={(task) =>
            finish.requestFinish({
              kind: "task",
              taskId: task.id,
              title: task.title,
              fallbackSessionId: task.leaderIds[0] ?? task.allLeaderIds[0],
            })
          }
          onOpenSession={(id) => openSession(id)}
          onOpenSolo={(machineId) => setLeftStack([{ kind: "solo", machineId }])}
          onOpenBoard={(id) => {
            setRightOverlay(null);
            setDetail({ kind: "board", id });
          }}
          onOpenMachine={(name) => setRightOverlay({ kind: "machine", name })}
          onOpenSearch={() => setSearchOpen(true)}
          onDispatch={() => openDispatch()}
          onStartProject={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
          onAddProject={canAdd ? () => setAddingProject(true) : undefined}
          onManage={() => {
            setRightOverlay(null);
            setDetail({ kind: "manage" });
          }}
          onOpenPlugins={() => {
            setRightOverlay(null);
            setDetail({ kind: "manage", plugins: true });
          }}
        />
      ),
    },
    ...leftStack.map((frame, index): NavFrame => {
      const popToHere = () => setLeftStack((cur) => cur.slice(0, index));
      if (frame.kind === "done-tasks") {
        const machine = phoneModel.machines.find((m) => m.id === frame.machineId);
        const proj = machine && allPhoneProjects(machine).find((p) => p.id === frame.projectId);
        const doneList = (proj?.doneTaskIds ?? [])
          .map((id) => phoneModel.doneTasks.find((t) => t.id === id))
          .filter((t): t is TaskEntry => Boolean(t));
        return {
          key: `fold-done:${frame.machineId}:${frame.projectId}`,
          node: (
            <DoneTasksPage
              hub={hub}
              machineName={machine?.name ?? frame.machineId}
              projectName={proj?.name ?? frame.projectId}
              tasks={doneList}
              backLabel={rootTitle}
              onBack={popToHere}
              onOpenTask={openTask}
            />
          ),
        };
      }
      if (frame.kind === "solo") {
        return {
          key: frame.machineId ? `fold-solo:${frame.machineId}` : "fold-solo",
          node: (
            <SoloPage
              asks={asks}
              machineId={frame.machineId}
              onOpen={(id) => openSession(id)}
              onBack={popToHere}
              backLabel={rootTitle}
              short={short}
            />
          ),
        };
      }
      const repo = repos.find((r) => r.key === frame.repoKey);
      const pid = repo?.projectId ?? repo?.project ?? frame.repoKey;
      return {
        key: `fold-project:${frame.repoKey}`,
        node: repo ? (
          <ProjectScreen
            repo={repo}
            asks={asks}
            backLabel={rootTitle}
            variant="fold"
            selectedSessionId={selectedSessionId}
            selectedProjectTab={detail.kind === "project" && detail.id === pid ? (detail.tab ?? "log") : undefined}
            onBack={popToHere}
            onOpenSession={(id) => openSession(id)}
            onOpenNoSmith={(r) => {
              setRightOverlay(null);
              setDetail({ kind: "no-smith", repoKey: r.key });
            }}
            onOpenProjectTab={(tab) => openProjectPage(pid, tab)}
            onOpenBoard={(id) => {
              setRightOverlay(null);
              setDetail({ kind: "board", id });
            }}
            onStartProject={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
            onProjectRemoved={handleProjectRemoved}
          />
        ) : (
          <SoloPage asks={asks} onOpen={(id) => openSession(id)} onBack={popToHere} backLabel={rootTitle} short={short} />
        ),
      };
    }),
  ];

  let rightBase;
  switch (detail.kind) {
    case "start":
      rightBase = (
        <StartPage
          layout="fold"
          seed={detail.seed}
          onStarted={(id) => {
            const latest = transport.getSnapshot();
            const created = sessionById(latest, id);
            if (created?.role === "leader") {
              const latestRepos = treeReposOf(latest, localMachine);
              const repo = repoOfSession(latest, latestRepos, id);
              if (repo) setLeftStack([{ kind: "project", repoKey: repo.key }]);
            }
            openSession(id);
          }}
          onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
        />
      );
      break;
    case "task": {
      const task =
        phoneModel.tasks.find((t) => t.id === detail.taskId) ??
        phoneModel.doneTasks.find((t) => t.id === detail.taskId);
      rightBase = (
        <TaskScreen
          key={detail.taskId}
          task={task}
          initialLeaderId={detail.initialLeaderId}
          initialWorkerId={detail.initialWorkerId}
          openSeq={detail.openSeq}
          containedSheets
          canFinish={finish.canFinish}
          onOpenSession={(id) => openSession(id)}
          onReplaceSession={(id) => openSession(id)}
          onOpenProject={(id, tab) => openProjectPage(id, tab)}
          onAddLeader={canLaunch ? openAddLeader : undefined}
          onAddWorker={canLaunch ? openAddWorker : undefined}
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
      );
      break;
    }
    case "fire-keeper":
      rightBase = (
        <FireKeeperPage
          onOpen={(id) => openSession(id)}
          onOpenProject={(id) => openProjectPage(id)}
          elsewhere={NO_FIRE_KEEPER_H}
          initialStartSheet={initial?.startFireKeeperSheet}
          initialSwapSheet={initial?.swapFireKeeperSheet}
          onOpenPlugins={() => {
            setRightOverlay(null);
            setDetail({ kind: "manage", plugins: true });
          }}
          showHeader
          showConnection={false}
        />
      );
      break;
    case "board": {
      const boardName = hub.boards.find((b) => b.id === detail.id)?.name ?? "看板";
      rightBase = (
        <BoardPage
          boardId={detail.id}
          selectedSessionId={rightOverlay?.kind === "board-session" ? rightOverlay.id : undefined}
          short={short}
          onOpenSession={(id) => setRightOverlay({ kind: "board-session", id, backLabel: `${boardName} 看板` })}
        />
      );
      break;
    }
    case "session": {
      const s = sessionById(hub, detail.id);
      const leaderLabel = s ? nameOf(s) : rootTitle;
      rightBase = (
        <ConversationScreen
          sessionId={detail.id}
          asks={asks}
          scrollToQuestion={detail.jumpSeq}
          defaultContextOpen={initial?.contextOpen}
          defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
          defaultWorktreeDeleteConfirm={initial?.worktreeDeleteConfirm}
          composerStopping={initial?.composerStopping}
          onOpenSession={(id) => openSession(id)}
          onReplaceSession={replaceWithSmith}
          onOpenWorker={(workerId) => setRightOverlay({ kind: "worker", id: workerId, backLabel: leaderLabel })}
          onOpenProject={(id, tab) => openProjectPage(id, tab)}
          onOpenStart={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
          onProjectRemoved={handleProjectRemoved}
          onDispatch={(pid) => openDispatch(pid)}
          onSmithStarted={replaceWithSmith}
        />
      );
      break;
    }
    case "no-smith": {
      const canonical = projectById(hub, detail.repoKey);
      const repo = repos.find((r) => r.key === detail.repoKey) ?? {
        key: detail.repoKey,
        project: canonical?.name ?? detail.repoKey,
        projectId: canonical?.id,
        machine: canonical?.machines.join(" · ") ?? "",
      };
      rightBase = (
        <NoSmithScreen
          repo={repo}
          backLabel={NAMES.superAgent}
          onBack={() => setDetail({ kind: "fire-keeper" })}
          onStarted={replaceWithSmith}
        />
      );
      break;
    }
    case "project":
      rightBase = (
        <LazyProjectPage
          key={detail.id}
          projectId={detail.id}
          mode="page"
          initialTab={detail.tab}
          initialConflictNoteId={detail.conflictNoteId}
          initialSheet={detail.sheet}
          asks={asks}
          short={short}
          onOpenSession={(id) => openSession(id)}
          onOpenProject={(id) => openProjectPage(id)}
          onRemoved={handleProjectRemoved}
          onOpenBoard={(id) => {
            setRightOverlay(null);
            setDetail({ kind: "board", id });
          }}
          onDispatch={(id) => openDispatch(id)}
          onNewSession={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
        />
      );
      break;
    case "manage":
      rightBase = (
        <RoutePage
          route={{ kind: "manage", plugins: detail.plugins, addSpaceSheet: detail.addSpaceSheet }}
          asks={asks}
          onOpen={(id) => openSession(id)}
          onOpenProject={(id) => openProjectPage(id)}
          onOpenBoard={(id) => {
            setRightOverlay(null);
            setDetail({ kind: "board", id });
          }}
          onOpenMachine={(name) => setRightOverlay({ kind: "machine", name })}
          onStartMachine={canLaunch ? (machineId) => openStart({ machineId }) : undefined}
          onBack={() => setDetail({ kind: "fire-keeper" })}
          short={short}
        />
      );
      break;
  }

  const rightFrames: NavFrame[] = [
    { key: "fold-right-base", node: rightBase },
    ...(rightOverlay
      ? [
          rightOverlay.kind === "worker"
            ? {
                key: `fold-worker:${rightOverlay.id}`,
                node: (
                  <WorkerScreen
                    workerId={rightOverlay.id}
                    backLabel={rightOverlay.backLabel}
                    onBack={() => setRightOverlay(null)}
                    onOpenLeader={() => setRightOverlay(null)}
                    onOpenSession={(id) => openSession(id)}
                    onReplaceSession={(id) =>
                      setRightOverlay((current) => (current === rightOverlay ? { ...rightOverlay, id } : current))
                    }
                  />
                ),
              }
            : rightOverlay.kind === "board-session"
              ? {
                  key: `fold-board-session:${rightOverlay.id}`,
                  node: (
                    <ConversationScreen
                      sessionId={rightOverlay.id}
                      backLabel={rightOverlay.backLabel}
                      asks={asks}
                      defaultContextOpen={initial?.contextOpen}
                      defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
                      defaultWorktreeDeleteConfirm={initial?.worktreeDeleteConfirm}
                      composerStopping={initial?.composerStopping}
                      onBack={() => setRightOverlay(null)}
                      onOpenSession={(id) => openSession(id)}
                      onReplaceSession={(id) => setRightOverlay((current) => (current === rightOverlay ? { ...rightOverlay, id } : current))}
                      onOpenWorker={(workerId) => setRightOverlay({ kind: "worker", id: workerId, backLabel: rightOverlay.backLabel })}
                      onOpenProject={(id, tab) => openProjectPage(id, tab)}
                      onOpenStart={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
                      onDispatch={(pid) => openDispatch(pid)}
                      onSmithStarted={(id) => setRightOverlay((current) => current === rightOverlay ? { ...rightOverlay, id } : current)}
                    />
                  ),
                }
              : {
                  key: `fold-machine:${rightOverlay.name}`,
                  node: (
                    <RoutePage
                      route={{ kind: "machine", name: rightOverlay.name }}
                      asks={asks}
                      onOpen={(id) => openSession(id)}
                      onOpenProject={(id) => openProjectPage(id)}
                      onOpenBoard={(id) => {
                        setRightOverlay(null);
                        setDetail({ kind: "board", id });
                      }}
                      onStartMachine={canLaunch ? (machineId) => openStart({ machineId }) : undefined}
                      onBack={() => setRightOverlay(null)}
                      backLabel="管理"
                      short={short}
                    />
                  ),
                },
        ]
      : []),
  ];

  return (
    <div className="relative flex h-dvh bg-bg">
      <div className="flex min-h-0 w-72 shrink-0 flex-col border-r border-border bg-surface-sunken lg:w-80">
        <NavStack className="flex-1" frames={leftFrames} onPop={() => setLeftStack((cur) => cur.slice(0, -1))} />
      </div>
      <main className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-bg">
        <NavStack className="flex-1" frames={rightFrames} onPop={() => setRightOverlay(null)} />
      </main>
      <NewTaskSheet
        open={newTaskOpen}
        mode={newTaskMode}
        onOpenChange={setNewTaskOpen}
        onOpen={(id) => openSession(id)}
        addedProject={dispatchAddedProject}
        onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
      />
      <DecisionSheet
        open={decisionOpen}
        initialKey={decisionKey}
        rows={homeNeeds}
        onOpenChange={setDecisionOpen}
        onOpenSession={(id) => openSession(id, { jump: true })}
        onOpenBoard={(id) => {
          setRightOverlay(null);
          setDetail({ kind: "board", id });
        }}
      />
      <PhoneSearchSheet
        open={searchOpen}
        onOpenChange={setSearchOpen}
        hub={hub}
        model={phoneModel}
        onOpenTask={openTask}
        onOpenProject={(_machineId, projectId) => openProjectPage(projectId)}
        onOpenSession={(id) => openSession(id)}
        onOpenFireKeeper={() => {
          setRightOverlay(null);
          setDetail({ kind: "fire-keeper" });
        }}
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
