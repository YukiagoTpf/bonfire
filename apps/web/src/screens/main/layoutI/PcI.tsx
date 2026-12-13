import { use, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";

import { useDesktopToolbar, useRegisterDesktopSearch, useRegisterDesktopTrailing } from "@/desktop/toolbarContext";
import { canAddProject } from "@/model/addProject";
import { fireKeeperForList } from "@/model/home";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectKeepers, sessionById } from "@/model/selectors";
import { buildTaskModel } from "@/model/tasks";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { SpaceSwitcher, SpaceSwitcherInToolbar } from "@/spaces/SpaceSwitcher";
import { StatusMark } from "@/ui/agent";
import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { CloseIcon, ComputerIcon, SearchIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Kbd } from "@/ui/Kbd";
import { useToast } from "@/ui/Toast";

import { BoardPage } from "../../board/BoardPage";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { SessionView } from "../../session/SessionView";
import { TerminalDock, useTerminalActions } from "../../terminal/TerminalOverlay";
import { AddProjectSheet } from "../AddProjectSheet";
import { DecisionSheet } from "../layoutH/DecisionSheet";
import { FinishUndoBar } from "../layoutH/FinishConfirmSheet";
import { fleetLine, FireKeeperPage } from "../layoutH/FireKeeperPage";
import {
  unfinishedMembersOf,
  usePhoneFinish,
  type FinishTarget,
} from "../layoutH/usePhoneFinish";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { ManagePage } from "../ManagePage";
import { PairRequestCards } from "../PairRequests";
import { ConnectionLine, type Place } from "../parts";
import { useReportPlace } from "../place";
import { StartPage, type StartPageSeed } from "../start/StartPage";
import { FinishConfirmPopover } from "./FinishConfirmPopover";
import { IInspector } from "./Inspector";
import { keyAction, MOD } from "./keys";
import { localHealthSummary, pickOverviewMachine } from "./localOverview";
import { LocalStatusSheet } from "./LocalStatusSheet";
import { asks as asksUser, repoOfSession, soloSessionsOf, treeReposOf } from "./model";
import { Palette } from "./Palette";
import { SessionPane, SmithPane } from "./Panes";
import { RepoSidebar, type View } from "./Sidebar";
import { buildDesktopModel, type DesktopNeedItem } from "./taskModel";
import { TaskWorkspace } from "./TaskWorkspace";
import { TitlebarNeeds } from "./TitlebarNeeds";
import { WelcomePage } from "./WelcomePage";
import { WorkerPanel, type WorkerPanelMode } from "./WorkerPanel";

/**
 * Layout I on desktop (layout.md 13, design-system 7.4):
 * - Title bar (Electron via DesktopFrame, or web >= 1100 px inline header):
 *   space switcher, search (⌘K), 「待处理 N」 popover, update pill, 「本机」 on error/offline.
 * - 248 px sidebar: permanent 「新建任务 ⌘N」 + 「Fire Keeper ⌘J」, 「本机」 projects -> tasks,
 *   collapsible 「已完成 N」 and 「其他会话 N」, hairline, collapsed 「其他电脑」, Settings at bottom.
 * - Default landing route: WelcomePage (project picker, composer, pending needs, 2-col task cards).
 */
export function PcI({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const local = useLocalMachine();
  const localMachine = local?.machineId;
  const inElectronToolbar = use(SpaceSwitcherInToolbar);
  const desktopToolbar = useDesktopToolbar();
  const repos = treeReposOf(hub, localMachine);
  const soloSessions = soloSessionsOf(hub, localMachine);
  const given = sessionById(hub, initial?.session);
  const initialProjectRepo = initial?.project ? repos.find((r) => r.projectId === initial.project || r.key === initial.project) : undefined;
  const givenRepo = given && given.role !== "super" && given.role !== "solo" ? repoOfSession(hub, repos, given.id) : undefined;

  const initialDesktopModel = useMemo(() => buildDesktopModel(hub, localMachine), [hub, localMachine]);
  const initialTaskForGiven = given ? initialDesktopModel.taskBySessionId.get(given.id) : undefined;

  const [view, setView] = useState<View>(() => {
    if (initial?.start) return { kind: "start", seed: initial.start === true ? undefined : initial.start };
    if (initial?.manage || initial?.plugins || initial?.addSpaceSheet) return { kind: "settings" };
    if (initial?.board) return { kind: "board", id: initial.board, sessionId: initial.session };
    if (initialProjectRepo) return { kind: "project", key: initialProjectRepo.key };
    if (given?.role === "super") return { kind: "fire-keeper" };
    if (given && initial?.page === "agents") {
      if (given.role === "keeper" && givenRepo) return { kind: "project", key: givenRepo.key, smithId: given.id };
      if (initialTaskForGiven) return { kind: "task", id: initialTaskForGiven.id };
      const givenParent = given.role === "worker" && given.parentId ? sessionById(hub, given.parentId) : undefined;
      if (givenParent && !givenParent.paneUnverified) return { kind: "session", id: givenParent.id };
      return { kind: "session", id: given.id };
    }
    if (initial?.openFireKeeper || initial?.page === "fire-keeper") return { kind: "fire-keeper" };
    return { kind: "home" };
  });

  const [expanded, setExpanded] = useState<Record<string, boolean>>(() => {
    const startProject =
      initialProjectRepo?.key ??
      (given && initial?.page === "agents" && given.role !== "super" ? givenRepo?.key : undefined);
    return startProject ? { [startProject]: true } : {};
  });

  const [openWorkers, setOpenWorkers] = useState<Record<string, string | undefined>>(() => {
    const givenParent = given?.role === "worker" && given.parentId ? sessionById(hub, given.parentId) : undefined;
    return givenParent && !givenParent.paneUnverified && initial?.page === "agents" ? { [givenParent.id]: given!.id } : {};
  });
  const [workerFocused, setWorkerFocused] = useState(() => {
    const givenParent = given?.role === "worker" && given.parentId ? sessionById(hub, given.parentId) : undefined;
    return Boolean(givenParent && !givenParent.paneUnverified && initial?.page === "agents");
  });

  const [lastTarget, setLastTarget] = useState<Extract<View, { kind: "home" | "task" | "project" | "session" }>>(() => {
    if (initialProjectRepo) return { kind: "project", key: initialProjectRepo.key };
    if (given && initial?.page === "agents" && given.role !== "super") {
      if (given.role === "keeper" && givenRepo) return { kind: "project", key: givenRepo.key, smithId: given.id };
      if (initialTaskForGiven) return { kind: "task", id: initialTaskForGiven.id };
      const givenParent = given.role === "worker" && given.parentId ? sessionById(hub, given.parentId) : undefined;
      if (givenParent && !givenParent.paneUnverified) return { kind: "session", id: givenParent.id };
      return { kind: "session", id: given.id };
    }
    return { kind: "home" };
  });
  const [focusedLeaderByTask, setFocusedLeaderByTask] = useState<Record<string, string | undefined>>(() => {
    if (!initialTaskForGiven || !given || initial?.page !== "agents") return {};
    if (given.role === "leader") return { [initialTaskForGiven.id]: given.id };
    if (given.role === "worker" && given.parentId) return { [initialTaskForGiven.id]: given.parentId };
    return {};
  });
  const [taskWorkerPanel, setTaskWorkerPanel] = useState<Record<string, WorkerPanelMode | undefined>>(() => {
    if (!initialTaskForGiven) return {};
    if (initial?.workerPanel) {
      return {
        [initialTaskForGiven.id]:
          initial.workerPanel === "list"
            ? { kind: "list" }
            : { kind: "worker", workerId: initial.workerPanel },
      };
    }
    if (!given || initial?.page !== "agents") return {};
    if (given.role === "worker") return { [initialTaskForGiven.id]: { kind: "worker", workerId: given.id } };
    return {};
  });
  const [workerPanelFocusSignal, setWorkerPanelFocusSignal] = useState(0);

  const [inspector, setInspector] = useState(() =>
    Boolean(
      initialProjectRepo &&
        ((initial?.projectTab && initial.projectTab !== "sessions") || initial?.projectConflictNoteId || initial?.projectSheet),
    ),
  );
  const [sidebar, setSidebar] = useState(true);
  const [palette, setPalette] = useState(false);
  const [webLocalDrawer, setWebLocalDrawer] = useState(false);
  const [decision, setDecision] = useState<{ open: boolean; key?: string }>({ open: false });
  const [openPlugins, setOpenPlugins] = useState(() => Boolean(initial?.plugins));
  const [homeSeed, setHomeSeed] = useState<{ seed?: StartPageSeed; seq: number }>({ seq: 0 });
  const canAdd = canAddProject(hub.hub, hub.envs);
  const [addingProject, setAddingProject] = useState(() => Boolean(initial?.addProjectSheet && canAdd));
  const [pendingOpen, setPendingOpen] = useState<string>();
  const [finishAnchor, setFinishAnchor] = useState<HTMLElement | null>(null);
  const fkEdge = useScrollEdgeKey(view.kind === "fire-keeper" ? "fire-keeper" : undefined);

  const hubRef = useRef(hub);
  const navSnapshotRef = useRef({
    view,
    lastTarget,
    taskWorkerPanel,
    focusedLeaderByTask,
    workerFocused,
    inspector,
  });
  useLayoutEffect(() => {
    hubRef.current = hub;
    navSnapshotRef.current = {
      view,
      lastTarget,
      taskWorkerPanel,
      focusedLeaderByTask,
      workerFocused,
      inspector,
    };
  });

  const finish = usePhoneFinish(hub, transport, {
    findTask: (taskId) => buildTaskModel(hubRef.current).tasks.find((t) => t.id === taskId),
    initialConfirm: initial?.finishConfirm
      ? () => {
          if (!initialTaskForGiven) return null;
          const target: FinishTarget = {
            kind: "task",
            taskId: initialTaskForGiven.id,
            title: initialTaskForGiven.title,
            fallbackSessionId: initialTaskForGiven.leaders[0]?.id,
          };
          const members = unfinishedMembersOf(hub, target);
          return members.length > 0 ? { target, members } : null;
        }
      : null,
    onOptimisticHide: (target: FinishTarget) => {
      const saved = {
        view: navSnapshotRef.current.view,
        lastTarget: navSnapshotRef.current.lastTarget,
        taskWorkerPanel: navSnapshotRef.current.taskWorkerPanel,
        focusedLeaderByTask: navSnapshotRef.current.focusedLeaderByTask,
        workerFocused: navSnapshotRef.current.workerFocused,
        inspector: navSnapshotRef.current.inspector,
      };
      if (target.kind === "task") {
        if (saved.view.kind === "task" && saved.view.id === target.taskId) {
          setView({ kind: "home" });
          setLastTarget({ kind: "home" });
          setInspector(false);
          setWorkerFocused(false);
        }
      } else if (saved.view.kind === "task") {
        const curTaskId = saved.view.id;
        const curPanel = saved.taskWorkerPanel[curTaskId];
        const curTask = buildTaskModel(hubRef.current).tasks.find((t) => t.id === curTaskId);
        if (curPanel?.kind === "worker" && curPanel.workerId === target.sessionId) {
          setTaskWorkerPanel((prev) => ({ ...prev, [curTaskId]: { kind: "list" } }));
          setWorkerFocused(false);
        } else if (curTask && curTask.leaderIds.includes(target.sessionId)) {
          const remainingLeaders = curTask.leaderIds.filter((id) => id !== target.sessionId);
          if (remainingLeaders.length === 0) {
            setView({ kind: "home" });
            setLastTarget({ kind: "home" });
            setInspector(false);
            setWorkerFocused(false);
          } else {
            setFocusedLeaderByTask((prev) => ({ ...prev, [curTaskId]: remainingLeaders[0] }));
            if (curPanel?.kind === "worker") {
              const openW = sessionById(hubRef.current, curPanel.workerId);
              if (openW?.parentId === target.sessionId) {
                setTaskWorkerPanel((prev) => ({ ...prev, [curTaskId]: undefined }));
                setWorkerFocused(false);
              }
            }
          }
        }
      }
      return () => {
        setView(saved.view);
        setLastTarget(saved.lastTarget);
        setTaskWorkerPanel(saved.taskWorkerPanel);
        setFocusedLeaderByTask(saved.focusedLeaderByTask);
        setWorkerFocused(saved.workerFocused);
        setInspector(saved.inspector);
      };
    },
  });

  const desktopModel = useMemo(
    () =>
      buildDesktopModel(hub, localMachine, {
        finishingTaskIds: finish.finishingTaskIds,
        finishingSessionIds: finish.finishingSessionIds,
      }),
    [finish.finishingSessionIds, finish.finishingTaskIds, hub, localMachine],
  );

  const openPalette = () => setPalette(true);
  useRegisterDesktopSearch(openPalette);

  const selectNeedRef = useRef<(item: DesktopNeedItem) => void>(() => undefined);
  const titlebarNeedsNode = useMemo(
    () => (
      <TitlebarNeeds
        needs={desktopModel.needs}
        onSelect={(item) => selectNeedRef.current(item)}
      />
    ),
    [desktopModel.needs],
  );
  useRegisterDesktopTrailing(titlebarNeedsNode);

  const openLocalDrawer = () => {
    if (desktopToolbar?.openLocal) {
      desktopToolbar.openLocal();
    } else {
      setWebLocalDrawer(true);
    }
  };

  const activeTask = view.kind === "task" ? desktopModel.taskById.get(view.id) : undefined;
  const activeRepo =
    view.kind === "project"
      ? repos.find((r) => r.key === view.key)
      : view.kind === "task" && activeTask
        ? repos.find((r) => r.key === activeTask.projectKey || (activeTask.projectId && r.projectId === activeTask.projectId))
        : view.kind === "session"
          ? repoOfSession(hub, repos, view.id)
          : undefined;
  const activeSession = view.kind === "session" ? sessionById(hub, view.id) : undefined;
  const activeSmith =
    view.kind === "project" && activeRepo
      ? (view.smithId ? (activeRepo.smiths?.find((s) => s.id === view.smithId) ?? sessionById(hub, view.smithId)) : undefined) ??
        activeRepo.smith ??
        activeRepo.lastSmith
      : undefined;

  const ensureExpanded = (key: string | undefined) => {
    if (!key) return;
    setExpanded((prev) => (prev[key] ? prev : { ...prev, [key]: true }));
  };

  const goHome = (seed?: StartPageSeed) => {
    const next: View = { kind: "home" };
    if (seed) setHomeSeed((prev) => ({ seed, seq: prev.seq + 1 }));
    setLastTarget(next);
    setView(next);
    setInspector(false);
    setWorkerFocused(false);
  };

  const goProject = (key: string, smithId?: string, openInspector?: boolean) => {
    const next: View = { kind: "project", key, smithId };
    ensureExpanded(key);
    setLastTarget(next);
    setView(next);
    setWorkerFocused(false);
    if (openInspector !== undefined) setInspector(openInspector);
  };

  const openTask = (taskId: string, opts?: { leaderId?: string; workerId?: string }) => {
    const target = desktopModel.taskById.get(taskId);
    if (!target) return;
    if (target.projectKey) ensureExpanded(target.projectKey);
    if (opts?.leaderId) {
      setFocusedLeaderByTask((prev) => ({ ...prev, [taskId]: opts.leaderId }));
    }
    if (opts?.workerId) {
      setTaskWorkerPanel((prev) => ({ ...prev, [taskId]: { kind: "worker", workerId: opts.workerId! } }));
      setWorkerFocused(true);
      setInspector(false);
    } else {
      setWorkerFocused(false);
    }
    const next: View = { kind: "task", id: taskId };
    setLastTarget(next);
    setView(next);
  };

  const openSession = (id: string) => {
    const target = sessionById(hub, id);
    if (!target) {
      setPendingOpen(id);
      return;
    }
    setPendingOpen(undefined);
    if (target.role === "super") {
      setView({ kind: "fire-keeper" });
      return;
    }
    if (target.role === "keeper") {
      const repo = repoOfSession(hub, repos, target.id);
      if (repo && !repo.isSolo) {
        goProject(repo.key, target.id);
        return;
      }
    }
    if (target.role === "leader") {
      const task = desktopModel.taskBySessionId.get(target.id);
      if (task) {
        openTask(task.id, { leaderId: target.id });
        return;
      }
    }
    if (target.role === "worker" && target.parentId) {
      const parent = sessionById(hub, target.parentId);
      if (parent && !parent.paneUnverified) {
        const task = desktopModel.taskBySessionId.get(parent.id);
        if (task) {
          openTask(task.id, { leaderId: parent.id, workerId: target.id });
          return;
        }
        const leaderId = parent.id;
        const repo = repoOfSession(hub, repos, leaderId);
        if (repo && !repo.isSolo) ensureExpanded(repo.key);
        setOpenWorkers((prev) => ({ ...prev, [leaderId]: target.id }));
        setWorkerFocused(true);
        setInspector(false);
        const next: View = { kind: "session", id: leaderId };
        setLastTarget(next);
        setView(next);
        return;
      }
    }
    const repo = target.role === "leader" ? repoOfSession(hub, repos, target.id) : undefined;
    if (repo && !repo.isSolo) ensureExpanded(repo.key);
    setWorkerFocused(false);
    const next: View = { kind: "session", id: target.id };
    setLastTarget(next);
    setView(next);
  };

  const jumpToQuestion = (id: string) => {
    openSession(id);
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        const el = document.querySelector<HTMLElement>(
          "[data-pane][data-focused] [data-pinned-ask] button, [data-pane][data-focused] [data-trouble-notice] button, [data-pane][data-focused] [data-pending-card] button, [data-pane][data-focused] [data-ask] button",
        );
        el?.scrollIntoView({ block: "nearest" });
        el?.focus();
      }),
    );
  };

  useLayoutEffect(() => {
    selectNeedRef.current = (item) => jumpToQuestion(item.sessionId);
  });

  const handleSidebarFinishTask = (taskId: string, anchor?: HTMLElement | null) => {
    const target = desktopModel.taskById.get(taskId);
    if (!target || !finish.canFinish) return;
    setFinishAnchor(anchor ?? null);
    finish.requestFinish({
      kind: "task",
      taskId: target.id,
      title: target.title,
      fallbackSessionId: target.leaders[0]?.id,
    });
  };

  const handleFinishSession = (sessionId: string, label: string, anchor?: HTMLElement | null) => {
    if (!finish.canFinish) return;
    setFinishAnchor(anchor ?? null);
    finish.requestFinish({
      kind: "session",
      sessionId,
      title: label,
    });
  };

  const pending = sessionById(hub, pendingOpen);
  if (pending && !(hub.hub.caps.ledger && pending.role === "keeper" && !pending.projectId)) openSession(pending.id);

  const openProjectPage = (projectId: string) => {
    const target = repos.find((r) => r.projectId === projectId || r.key === projectId);
    if (!target) return;
    goProject(target.key, undefined, true);
  };

  const openSmithProject = (projectKey: string) => {
    const target = repos.find((r) => r.key === projectKey) ?? repos.find((r) => r.projectId === projectKey);
    if (target) goProject(target.key);
  };

  const handleProjectRemoved = (projectId: string) => {
    setExpanded((prev) => {
      if (!(projectId in prev)) return prev;
      const next = { ...prev };
      delete next[projectId];
      return next;
    });
    setLastTarget((cur) => (cur.kind === "project" && cur.key === projectId ? { kind: "home" } : cur));
    if (view.kind === "project" && (activeRepo?.projectId === projectId || view.key === projectId)) {
      setInspector(false);
      setView({ kind: "home" });
    }
  };

  const openStart = (seed?: StartPageSeed) => {
    setInspector(false);
    setView({ kind: "start", seed });
  };

  const openAddedProject = (project: ProjectView | string) => {
    const projectId = typeof project === "string" ? project : project.id;
    setAddingProject(false);
    if (view.kind === "start") {
      setView({ kind: "start", seed: { ...view.seed, projectId } });
      return;
    }
    if (view.kind === "home" || view.kind === "local") {
      setHomeSeed((prev) => ({ seed: { projectId }, seq: prev.seq + 1 }));
      return;
    }
    const latest = transport.getSnapshot();
    const smith = projectKeepers(latest, projectId)[0];
    goProject(projectId, smith?.id);
  };

  const focusedSession: Session | undefined = (() => {
    if (view.kind === "project") return activeSmith;
    if (view.kind === "task" && activeTask) {
      const panel = taskWorkerPanel[activeTask.id];
      const workerId = workerFocused && panel?.kind === "worker" ? panel.workerId : undefined;
      if (workerId) {
        const ws = sessionById(hub, workerId);
        if (ws) return ws;
      }
      const focusedLeaderId = focusedLeaderByTask[activeTask.id];
      return (
        activeTask.leaders.find((l) => l.id === focusedLeaderId) ??
        activeTask.leaders[0] ??
        activeTask.allLeaders[0]
      );
    }
    if (view.kind === "session" && activeSession) {
      const workerId = workerFocused ? openWorkers[activeSession.id] : undefined;
      return sessionById(hub, workerId) ?? activeSession;
    }
    return undefined;
  })();

  useReportPlace(
    {
      page: view.kind === "home" || view.kind === "local" ? "local" : view.kind === "fire-keeper" ? "fire-keeper" : "agents",
      session:
        view.kind === "project"
          ? activeSmith?.id
          : view.kind === "board"
            ? view.sessionId
            : view.kind === "session" || view.kind === "task"
              ? focusedSession?.id
              : undefined,
      board: view.kind === "board" ? view.id : undefined,
      project: view.kind === "project" && inspector ? activeRepo?.projectId : undefined,
      ...(view.kind === "start" ? { start: view.seed ?? true } : {}),
    },
    initial,
    onPlace,
  );

  const canLaunch = canOpenNewSession(hub);

  const keyRef = useRef<(e: KeyboardEvent) => void>(() => undefined);
  const onKey = (e: KeyboardEvent) => {
    if (e.target instanceof Element && e.target.closest("[data-terminal-page]")) return;
    const hasOpenOverlay = Boolean(
      document.querySelector('[role="dialog"], [role="alertdialog"], dialog[open], [role="menu"], [data-popover-popup]'),
    );
    const action = keyAction(e);
    if (!action) {
      // Esc fallback priority (layout.md 13.9): after pickers, popovers, approval confirm,
      // and empty busy composer interrupt, close right panel (WorkerPanel) or IInspector.
      if (
        e.key === "Escape" &&
        !e.isComposing &&
        !e.defaultPrevented &&
        !e.metaKey &&
        !e.ctrlKey &&
        !e.altKey &&
        !hasOpenOverlay
      ) {
        if (view.kind === "task" && activeTask && taskWorkerPanel[activeTask.id]) {
          e.preventDefault();
          setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: undefined }));
          setWorkerFocused(false);
          return;
        }
        if (view.kind === "session" && activeSession && openWorkers[activeSession.id]) {
          e.preventDefault();
          setOpenWorkers((prev) => ({ ...prev, [activeSession.id]: undefined }));
          setWorkerFocused(false);
          return;
        }
        if (inspector) {
          e.preventDefault();
          setInspector(false);
        }
      }
      return;
    }
    if (hasOpenOverlay && action.kind !== "palette") return;
    if (action.kind === "new-start") {
      e.preventDefault();
      goHome({ projectId: activeRepo?.projectId ?? activeRepo?.key });
      return;
    }
    e.preventDefault();
    switch (action.kind) {
      case "fire-keeper":
        if (view.kind === "fire-keeper") {
          if (lastTarget.kind === "project") goProject(lastTarget.key, lastTarget.smithId);
          else if (lastTarget.kind === "task") openTask(lastTarget.id);
          else if (lastTarget.kind === "session") openSession(lastTarget.id);
          else goHome();
        } else {
          setView({ kind: "fire-keeper" });
        }
        return;
      case "palette":
        setPalette((v) => !v);
        return;
      case "sidebar":
        setSidebar((v) => !v);
        return;
      case "inspector":
        setInspector((v) => {
          const next = !v;
          if (next && view.kind === "task" && activeTask) {
            setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: undefined }));
            setWorkerFocused(false);
          }
          return next;
        });
        return;
      case "repo-step": {
        if (repos.length === 0) return;
        const at = activeRepo ? repos.indexOf(activeRepo) : -1;
        const next = repos[(at + action.by + repos.length) % repos.length];
        if (next) goProject(next.key);
        return;
      }
      case "next-ask": {
        const candidates: Session[] = [
          ...repos.flatMap((r) => [
            ...(r.smiths && r.smiths.length > 0 ? r.smiths : r.smith ? [r.smith] : []),
            ...r.leaders.filter((l) => isLiveOrUserTroubled(hub, l)),
          ]),
          ...soloSessions,
        ].filter((s) => asksUser(hub, s));
        if (candidates.length === 0) return;
        const currentId = view.kind === "project" ? activeSmith?.id : view.kind === "session" ? activeSession?.id : undefined;
        const at = currentId ? candidates.findIndex((s) => s.id === currentId) : -1;
        const next = candidates[(at + 1) % candidates.length];
        if (!next) return;
        jumpToQuestion(next.id);
        return;
      }
    }
  };
  useLayoutEffect(() => {
    keyRef.current = onKey;
  });
  useEffect(() => {
    const listener = (e: KeyboardEvent) => keyRef.current(e);
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, []);

  const onView = (next: View) => {
    setPendingOpen(undefined);
    if (next.kind === "local" || next.kind === "home") {
      goHome();
      return;
    }
    if (next.kind === "project") {
      goProject(next.key, next.smithId);
      return;
    }
    if (next.kind === "task") {
      openTask(next.id);
      return;
    }
    if (next.kind === "session") {
      openSession(next.id);
      return;
    }
    setView(next);
  };

  const overviewSelection = useMemo(
    () => pickOverviewMachine(hub, localMachine, { inDesktop: local?.inDesktop }),
    [hub, local?.inDesktop, localMachine],
  );
  const overviewHealth = useMemo(
    () => localHealthSummary(hub, overviewSelection.machine),
    [hub, overviewSelection.machine],
  );
  const localUnhealthy = Boolean(
    overviewSelection.isLocal &&
      (!overviewHealth.daemonOnline ||
        overviewHealth.herdrEnvs.some((e) => !e.online && e.hostState !== "ready") ||
        overviewHealth.runtimeEnvs.some((e) => !e.online && e.hostState !== "ready")),
  );
  const localNavLabel = overviewSelection.machine
    ? overviewSelection.isLocal
      ? `本机 · ${overviewSelection.machine.name}`
      : overviewSelection.machine.name
    : "本机";

  let main;
  if (view.kind === "home" || view.kind === "local") {
    main = (
      <WelcomePage
        key={`home:${homeSeed.seq}`}
        model={desktopModel}
        seed={homeSeed.seed}
        onStarted={openSession}
        onOpenProjectKeeper={(projectKey, smithId) => goProject(projectKey, smithId)}
        onOpenTask={openTask}
        onSelectNeed={(item) => jumpToQuestion(item.sessionId)}
        onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
      />
    );
  } else if (view.kind === "fire-keeper") {
    const line = fleetLine(hub);
    const smithRepo = repos.find((r) => r.key === activeRepo?.key && r.smith) ?? repos.find((r) => r.smith);
    const hasProjects = repos.length > 0;
    const elsewhere = {
      detail: `${NAMES.superAgent} 未开启。可从左侧项目新建任务，交给 ${NAMES.keeperWord}。`,
      label: smithRepo ? `去 ${NAMES.keeper(smithRepo.project)}` : hasProjects ? "新建任务" : "",
      go: smithRepo ? () => goProject(smithRepo.key) : hasProjects ? () => goHome() : undefined,
    };
    const activeSuper = fireKeeperForList(hub);
    main = (
      <TerminalDock sessionId={activeSuper?.id}>
        <div className="flex h-full min-h-0 flex-col">
          <header
            className={cn(
              "flex h-11 shrink-0 items-center gap-2 border-b bg-bg pr-2 pl-4 transition-colors duration-fast ease-out",
              fkEdge.edge ? "border-border" : "border-transparent",
            )}
          >
            <FireKeeperAvatar size="xs" />
            <h1 className="shrink-0 text-base font-medium text-text">{NAMES.superAgent}</h1>
            {line ? <span className="min-w-0 flex-1 truncate text-sm text-secondary tabular-nums">· {line}</span> : <span className="flex-1" />}
            <FireKeeperTerminalButtons session={activeSuper} />
          </header>
          <div className="min-h-0 flex-1" onScrollCapture={fkEdge.onScrollCapture}>
            <FireKeeperPage
              terminalInHeader
              onOpen={openSession}
              onOpenProject={openProjectPage}
              elsewhere={elsewhere}
              initialStartSheet={initial?.startFireKeeperSheet}
              initialSwapSheet={initial?.swapFireKeeperSheet}
              onOpenPlugins={() => {
                setOpenPlugins(true);
                setView({ kind: "settings" });
              }}
              showConnection={false}
            />
          </div>
        </div>
      </TerminalDock>
    );
  } else if (view.kind === "start") {
    main = (
      <StartPage
        layout="desktop"
        seed={view.seed}
        onStarted={openSession}
        onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
      />
    );
  } else if (view.kind === "settings") {
    main = (
      <ManagePage
        onBack={() => {
          setOpenPlugins(false);
          if (lastTarget.kind === "project") goProject(lastTarget.key, lastTarget.smithId);
          else if (lastTarget.kind === "task") openTask(lastTarget.id);
          else if (lastTarget.kind === "session") openSession(lastTarget.id);
          else goHome();
        }}
        short={false}
        initialPlugins={initial?.plugins ?? (openPlugins ? true : undefined)}
        initialAddSpace={initial?.addSpaceSheet}
        onOpenBoard={(id) => setView({ kind: "board", id })}
        onStartMachine={(machineId) => openStart({ machineId })}
      />
    );
  } else if (view.kind === "board") {
    const boardSession = view.sessionId ? sessionById(hub, view.sessionId) : undefined;
    main = (
      <div className="flex h-full min-h-0">
        <div className="min-w-0 flex-1">
          <BoardPage
            boardId={view.id}
            layout="wide"
            selectedSessionId={boardSession?.id}
            onOpenSession={(id) => setView({ kind: "board", id: view.id, sessionId: id })}
          />
        </div>
        {boardSession ? (
          <aside aria-label="看板卡片会话" data-board-session-pane="" className="flex min-h-0 w-96 shrink-0 flex-col border-l border-border bg-bg xl:w-120">
            <SessionView
              sessionId={boardSession.id}
              compactControls
              headerActions={
                <IconButton
                  icon={CloseIcon}
                  label="关闭会话窗格"
                  size="sm"
                  variant="ghost"
                  onClick={() => setView({ kind: "board", id: view.id })}
                />
              }
              onOpenSession={openSession}
              onReplaceSession={(id) => setView({ kind: "board", id: view.id, sessionId: id })}
              onOpenProject={openProjectPage}
              defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
              showConnection={false}
            />
          </aside>
        ) : null}
      </div>
    );
  } else if (view.kind === "task" && activeTask) {
    const panelMode = taskWorkerPanel[activeTask.id];
    const openWorkerId = panelMode?.kind === "worker" ? panelMode.workerId : undefined;
    const handleLeaderCreated = (created: Session) => {
      setFocusedLeaderByTask((prev) => ({ ...prev, [activeTask.id]: created.id }));
      setWorkerFocused(false);
    };
    const handleWorkerCreated = () => {
      setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: { kind: "list" } }));
      setWorkerFocused(false);
      setInspector(false);
    };
    const finishLeader = finish.canFinish
      ? (leaderId: string, anchor?: HTMLElement | null) => {
          const l = activeTask.allLeaders.find((item) => item.id === leaderId);
          handleFinishSession(leaderId, l?.title || activeTask.title, anchor);
        }
      : undefined;
    const finishWorker = finish.canFinish
      ? (workerId: string, anchor?: HTMLElement | null) => {
          const w = activeTask.workers.find((item) => item.id === workerId);
          handleFinishSession(workerId, w?.title || "Worker", anchor);
        }
      : undefined;

    main = (
      <TaskWorkspace
        task={activeTask}
        caps={desktopModel.caps}
        focusedLeaderId={focusedLeaderByTask[activeTask.id]}
        openWorkerId={openWorkerId}
        workerPanelOpen={Boolean(panelMode)}
        inspector={inspector}
        rightPanel={
          panelMode ? (
            <WorkerPanel
              task={activeTask}
              mode={panelMode}
              caps={desktopModel.caps}
              focused={workerFocused}
              focusSignal={workerPanelFocusSignal}
              defaultOwnerLeaderId={focusedLeaderByTask[activeTask.id] ?? activeTask.leaders[0]?.id}
              onModeChange={(next) => {
                setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: next }));
                setWorkerFocused(next.kind === "worker");
                setInspector(false);
              }}
              onFocus={() => setWorkerFocused(true)}
              onClose={() => {
                setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: undefined }));
                setWorkerFocused(false);
              }}
              onWorkerCreated={desktopModel.caps.canAddWorker ? handleWorkerCreated : undefined}
              onFinishWorker={finishWorker}
              onOpenSession={openSession}
              onReplaceSession={openSession}
              defaultContextOpen={initial?.contextOpen}
              composerStopping={initial?.composerStopping}
            />
          ) : undefined
        }
        onFocusLeader={(leaderId) => {
          setFocusedLeaderByTask((prev) => ({ ...prev, [activeTask.id]: leaderId }));
          setWorkerFocused(false);
        }}
        onToggleWorkerPanel={() => {
          setTaskWorkerPanel((prev) => {
            const cur = prev[activeTask.id];
            if (cur?.kind === "list") return { ...prev, [activeTask.id]: undefined };
            return { ...prev, [activeTask.id]: { kind: "list" } };
          });
          setWorkerFocused(false);
          setInspector(false);
        }}
        onOpenWorker={(workerId) => {
          setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: { kind: "worker", workerId } }));
          setWorkerFocused(true);
          setInspector(false);
        }}
        onFocusWorker={() => {
          setWorkerFocused(true);
          setWorkerPanelFocusSignal((n) => n + 1);
        }}
        onOpenSession={openSession}
        onReplaceSession={openSession}
        onLeaderCreated={desktopModel.caps.canAddLeader ? handleLeaderCreated : undefined}
        onWorkerCreated={desktopModel.caps.canAddWorker ? handleWorkerCreated : undefined}
        defaultCreateOpen={initial?.createOpen}
        onFinishTask={
          finish.canFinish ? (anchor) => handleSidebarFinishTask(activeTask.id, anchor) : undefined
        }
        onFinishLeader={finishLeader}
        onInspector={() => {
          setInspector((v) => {
            const next = !v;
            if (next) {
              setTaskWorkerPanel((prev) => ({ ...prev, [activeTask.id]: undefined }));
              setWorkerFocused(false);
            }
            return next;
          });
        }}
        defaultContextOpen={initial?.contextOpen}
        composerStopping={initial?.composerStopping}
      />
    );
  } else if (view.kind === "project" && activeRepo) {
    main = (
      <SmithPane
        key={activeRepo.key}
        repo={activeRepo}
        smithId={view.smithId}
        onSelectSmith={(smithId) => goProject(activeRepo.key, smithId)}
        inspector={inspector}
        onInspector={() => setInspector((v) => !v)}
        onOpen={openSession}
        onReplaceSession={openSession}
        onOpenProject={openProjectPage}
        defaultContextOpen={initial?.contextOpen}
        defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
        composerStopping={initial?.composerStopping}
      />
    );
  } else if (view.kind === "session" && activeSession) {
    main = (
      <SessionPane
        session={activeSession}
        worker={openWorkers[activeSession.id]}
        workerFocused={workerFocused}
        inspector={inspector}
        onInspector={() => setInspector((v) => !v)}
        onWorker={(worker) => {
          setOpenWorkers((prev) => ({ ...prev, [activeSession.id]: worker }));
          setWorkerFocused(Boolean(worker));
          if (worker) setInspector(false);
        }}
        onWorkerFocus={setWorkerFocused}
        onOpen={openSession}
        onReplaceSession={openSession}
        onOpenSmith={openSmithProject}
        onOpenProject={openProjectPage}
        defaultContextOpen={initial?.contextOpen}
        defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
        defaultWorktreeDeleteConfirm={initial?.worktreeDeleteConfirm}
        composerStopping={initial?.composerStopping}
      />
    );
  } else {
    main = <EmptyState title="这个项目或会话不在了" detail="它的会话可能已经结束或被合并。" />;
  }

  const showInspector =
    inspector &&
    ((view.kind === "project" && Boolean(activeRepo)) ||
      ((view.kind === "session" || view.kind === "task") && Boolean(focusedSession)));
  const viewFadeKey =
    view.kind === "project"
      ? `project:${activeRepo?.key ?? ""}`
      : view.kind === "task"
        ? `task:${activeTask?.id ?? view.id}`
        : view.kind === "board"
          ? `board:${view.id}`
          : view.kind === "session"
            ? `session:${activeSession?.id ?? ""}`
            : view.kind;

  return (
    <div className="flex h-dvh min-h-0 flex-col bg-tray">
      {!inElectronToolbar ? (
        <header
          data-web-desktop-titlebar=""
          className="flex h-11 shrink-0 items-center gap-3 bg-tray px-3 text-text select-none"
        >
          <span className="flex shrink-0 items-center gap-2 text-sm font-medium text-text">
            <BonfireMark size="sm" />
            <span>Bonfire</span>
          </span>
          <SpaceSwitcher variant="toolbar" />
          <Button size="sm" variant="ghost" onClick={openPalette} aria-label="搜索或跳转" data-desktop-search="">
            <SearchIcon aria-hidden className="size-3.5 text-secondary" />
            <span className="text-secondary">搜索</span>
            <Kbd>{`${MOD}K`}</Kbd>
          </Button>
          <span className="flex-1" />
          {titlebarNeedsNode}
          {localUnhealthy ? (
            <Button
              size="sm"
              variant="outline"
              onClick={openLocalDrawer}
              aria-haspopup="dialog"
              data-desktop-local-btn=""
            >
              <ComputerIcon aria-hidden />
              <StatusMark state={overviewHealth.daemonOnline ? "error" : "offline"} slot={false} />
              本机
            </Button>
          ) : null}
        </header>
      ) : null}
      <div className={cn("flex min-h-0 flex-1 gap-2 px-2 pb-2", inElectronToolbar && "pt-2")}>
        <div
          data-sidebar-open={sidebar ? "" : undefined}
          inert={!sidebar || undefined}
          aria-hidden={!sidebar || undefined}
          className={cn(
            "h-full shrink-0 overflow-hidden transition-all duration-slow ease-standard",
            sidebar ? "visible w-62 opacity-100" : "invisible w-0 opacity-0",
          )}
        >
          <SpaceSwitcherInToolbar value>
            <RepoSidebar
              view={view}
              model={desktopModel}
              expanded={expanded}
              onToggleProject={(key) => setExpanded((prev) => ({ ...prev, [key]: !prev[key] }))}
              onView={onView}
              onSelectTask={openTask}
              onFinishTask={desktopModel.caps.canFinish ? handleSidebarFinishTask : undefined}
              onNewTask={() => goHome({ projectId: activeRepo?.projectId ?? activeRepo?.key })}
              onStartTaskInProject={(projectId) => goHome({ projectId })}
              onStartProject={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
              onAddProject={canAdd ? () => setAddingProject(true) : undefined}
              onProjectRemoved={handleProjectRemoved}
            />
          </SpaceSwitcherInToolbar>
        </div>
        <main className="flex min-w-0 flex-1 flex-col overflow-hidden rounded-lg border-hairline border-border bg-bg shadow-card">
          <ConnectionLine />
          {view.kind !== "settings" ? <PairRequestCards /> : null}
          {view.kind === "project" || view.kind === "session" || view.kind === "task" || view.kind === "home" || view.kind === "local" ? (
            <HubPluginApprovalNotice
              onOpen={() => {
                setOpenPlugins(true);
                setView({ kind: "settings" });
              }}
            />
          ) : null}
          <div key={viewFadeKey} className="motion-fade min-h-0 flex-1">
            {main}
          </div>
        </main>
        <div
          data-inspector-open={showInspector ? "" : undefined}
          inert={!showInspector || undefined}
          aria-hidden={!showInspector || undefined}
          className={cn(
            "h-full shrink-0 overflow-hidden transition-all duration-slow ease-standard",
            showInspector ? "visible w-85 opacity-100" : "invisible w-0 opacity-0",
          )}
        >
          {showInspector ? (
            <IInspector
              key={view.kind === "project" ? `project:${activeRepo?.key ?? ""}` : `session:${focusedSession?.id ?? ""}`}
              open={showInspector}
              project={view.kind === "project" ? activeRepo : undefined}
              session={focusedSession}
              onOpen={openSession}
              onOpenWorker={(workerId) => {
                if (activeSession?.role !== "leader") {
                  openSession(workerId);
                  return;
                }
                setOpenWorkers((prev) => ({ ...prev, [activeSession.id]: workerId }));
                setWorkerFocused(true);
                setInspector(false);
              }}
              onOpenProject={openProjectPage}
              onProjectRemoved={handleProjectRemoved}
              onOpenBoard={(id) => setView({ kind: "board", id })}
              onDispatch={(project) => goHome({ projectId: project })}
              onNewSession={canLaunch ? (projectId) => goHome({ projectId }) : undefined}
              onClose={() => setInspector(false)}
              initialProjectTab={initial?.projectTab}
              initialProjectConflictNoteId={initial?.projectConflictNoteId}
              initialProjectSheet={initial?.projectSheet}
            />
          ) : null}
        </div>
      </div>
      <Palette
        open={palette}
        onOpenChange={setPalette}
        repos={repos}
        soloSessions={soloSessions}
        onLocal={() => goHome()}
        localLabel={localNavLabel}
        onRepo={(key) => goProject(key)}
        onProjectPage={(key) => goProject(key, undefined, true)}
        onStart={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
        onBoard={(id) => setView({ kind: "board", id })}
        onSession={openSession}
        onFireKeeper={() => setView({ kind: "fire-keeper" })}
      />
      <DecisionSheet
        open={decision.open}
        initialKey={decision.key}
        onOpenChange={(next) => setDecision((prev) => ({ ...prev, open: next }))}
        onOpenSession={(id) => jumpToQuestion(id)}
        onOpenBoard={(id) => setView({ kind: "board", id })}
      />
      {!inElectronToolbar ? (
        <LocalStatusSheet open={webLocalDrawer} onOpenChange={setWebLocalDrawer} />
      ) : null}
      {canAdd ? (
        <AddProjectSheet
          open={addingProject}
          onOpenChange={setAddingProject}
          onAdded={openAddedProject}
          onOpenProject={openAddedProject}
        />
      ) : null}
      <FinishConfirmPopover
        state={finish.confirmState}
        anchor={finishAnchor}
        onConfirm={() => {
          setFinishAnchor(null);
          finish.confirmFinish();
        }}
        onCancel={() => {
          setFinishAnchor(null);
          finish.cancelConfirm();
        }}
      />
      <FinishUndoBar undo={finish.activeUndo} />
    </div>
  );
}

/**
 * Layout I's Fire Keeper header: 「打开终端」 and 「回到电脑」 beside its name, as
 * on a session pane's header, instead of a row of their own under it. Inside
 * the page's terminal dock; what they report comes up as a toast.
 */
function FireKeeperTerminalButtons({ session }: { session?: Session }) {
  const toast = useToast();
  const terminal = useTerminalActions(session, (tone, text) => (tone === "error" ? toast.error(text) : toast.done(text)));
  return (
    <>
      {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
      {terminal.focus ? <IconButton icon={ComputerIcon} label="回到电脑" size="sm" variant="ghost" disabled={terminal.busy} onClick={terminal.focus} /> : null}
    </>
  );
}
