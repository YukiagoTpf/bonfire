import { useMemo, useState } from "react";

import { hiddenFireKeeperForList } from "@/model/home";
import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { hasSessionDraft, projectById } from "@/model/selectors";
import { groupOtherSessions, otherSessionState } from "@/model/tasks";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { boardEntryTitle } from "@/screens/board/boardState";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "@/screens/project/ProjectDialogs";
import { SpaceSwitcher } from "@/spaces";
import { useMachineExpansion } from "@/spaces/useMachineExpansion";
import { StatusMark, type StatusMarkState } from "@/ui/agent";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import {
  AddIcon,
  BoardIcon,
  CompleteIcon,
  ExpandIcon,
  NewTaskIcon,
  ProjectIcon,
  ProjectKeeperIcon,
  SettingsIcon,
  SoloIcon,
  SuperAgentIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Kbd } from "@/ui/Kbd";
import { ContextMenu, MenuItem } from "@/ui/Menu";
import { Popover } from "@/ui/Popover";
import { ScrollArea } from "@/ui/ScrollArea";
import { Separator } from "@/ui/Separator";
import { Tooltip } from "@/ui/Tooltip";

import { DraftMark } from "../DraftMark";
import { nameOf } from "../layoutH/names";
import { CountPill } from "../layoutH/SwipeableTaskRow";
import type { StartPageSeed } from "../start/StartPage";
import type { StartRole } from "../start/startPrefs";
import { useOtherSessionExpansion } from "../useOtherSessionExpansion";
import { MOD } from "./keys";
import {
  buildDesktopModel,
  splitDesktopProjects,
  type DesktopMachineSection,
  type DesktopModel,
  type DesktopProjectGroup,
  type DesktopTaskItem,
  type DesktopTaskState,
} from "./taskModel";

/** Which thing the main area shows in layout I. */
export type View =
  | { kind: "local" }
  | { kind: "home" }
  | { kind: "task"; id: string }
  | { kind: "fire-keeper" }
  | { kind: "start"; seed?: StartPageSeed }
  | { kind: "project"; key: string; smithId?: string }
  | { kind: "session"; id: string }
  | { kind: "board"; id: string; sessionId?: string }
  | { kind: "settings" };

function taskStateToMark(state: DesktopTaskState): StatusMarkState {
  switch (state) {
    case "error":
      return "error";
    case "needs":
      return "needs";
    case "working":
      return "working";
    case "new":
      return "unread";
    case "done":
      return "done";
    case "idle":
      return "idle";
  }
}

const rowBase =
  "mx-2 flex min-h-ctl-row items-center rounded-md transition-colors duration-instant hover:bg-hover";

const rowBtn =
  "flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 px-2 text-left text-base text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45";

function SidebarDisclosure({
  kind, id, count, open, onToggle,
}: {
  kind: "done" | "projects";
  id: string;
  count: number;
  open: boolean;
  onToggle: () => void;
}) {
  const Icon = kind === "done" ? CompleteIcon : ProjectIcon;
  return (
    <button
      type="button"
      data-done-toggle={kind === "done" ? id : undefined}
      data-quiet-projects-toggle={kind === "projects" ? id : undefined}
      aria-expanded={open}
      onClick={onToggle}
      className={cn(
        rowBase,
        "cursor-pointer gap-2 px-2 text-left text-sm font-normal text-tertiary outline-none select-none hover:text-secondary focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
      )}
    >
      <span className="inline-flex size-4 shrink-0 items-center justify-center">
        <Icon aria-hidden className="size-3.5 text-tertiary" />
      </span>
      <span className="min-w-0 flex-1 truncate tabular-nums">{kind === "done" ? "已完成" : "其他项目"} {count}</span>
      {kind === "projects" ? (
        <span aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast", !open && "-rotate-90")}>
          <ExpandIcon className="size-3.5" />
        </span>
      ) : null}
    </button>
  );
}

/**
 * Layout I's desktop sidebar, 248 px (layout.md 13.2, design-system 4.2, 7.4):
 * - Permanent 「新建任务 ⌘N」 row + 「Fire Keeper ⌘J」 row at top.
 * - 「本机」 section: projects -> task rows (+12 px indent, Shield for Keeper-started,
 *   live Worker count, hover finish check + right-click menu), collapsible 「已完成 N」,
 *   boards, and collapsible 「其他会话 N」.
 * - Hairline separator + collapsed 「其他电脑」 section.
 * - 「设置」 pinned at bottom.
 * - No pending-needs list, no individual Leader or Worker rows.
 */
export function RepoSidebar({
  view,
  model: providedModel,
  onView,
  onSelectTask,
  onFinishTask,
  onNewTask,
  onNewSession,
  onStartTaskInProject,
  onStartProject,
  onAddProject,
  onProjectRemoved,
}: {
  view: View;
  model?: DesktopModel;
  expanded?: Readonly<Record<string, boolean>>;
  onToggleProject?: (key: string) => void;
  onView: (view: View) => void;
  onSelectTask?: (taskId: string) => void;
  onFinishTask?: (taskId: string, anchor?: HTMLElement | null) => void;
  onNewTask?: () => void;
  onNewSession?: () => void;
  onStartTaskInProject?: (projectId: string) => void;
  onStartProject?: (projectId: string, role: StartRole) => void;
  onAddProject?: () => void;
  onProjectRemoved?: (projectId: string) => void;
}) {
  const hub = useHub();
  const local = useLocalMachine();
  const localMachineId = local?.machineId;
  const derivedModel = useMemo(
    () => providedModel ?? buildDesktopModel(hub, localMachineId),
    [hub, localMachineId, providedModel],
  );
  const machineExpansion = useMachineExpansion(local?.spaceId);

  const [doneExpanded, setDoneExpanded] = useState<Record<string, boolean>>({});
  const [quietExpanded, setQuietExpanded] = useState<Record<string, boolean>>({});
  const otherExpansion = useOtherSessionExpansion();
  const [allSessionsGroup, setAllSessionsGroup] = useState<string | null>(null);
  const [otherMachinesOpen, setOtherMachinesOpen] = useState(false);
  const [menuTarget, setMenuTarget] = useState<{ project: ProjectView; sheet: Exclude<ProjectActionSheet, null> } | null>(null);
  const activeMenuProject = menuTarget ? projectById(hub, menuTarget.project.id) : undefined;

  // Partition sections so local native + local WSL stay inside 「本机」, never 「其他电脑」 (rev1 #8).
  const allSections: DesktopMachineSection[] = useMemo(() => {
    const base = [
      ...(derivedModel.localMachine ? [derivedModel.localMachine] : []),
      ...derivedModel.otherMachines,
    ];
    const seenMachineIds = new Set(base.filter((s) => !s.group.wsl).map((s) => s.group.machineId));
    const extras: DesktopMachineSection[] = hub.machines
      .filter((m) => !seenMachineIds.has(m.id))
      .map((m) => ({
        group: {
          key: `${m.id}/native`,
          machineId: m.id,
          name: m.name,
          label: m.name,
          online: m.online,
          local: Boolean(localMachineId && m.id === localMachineId),
          repos: [],
          solo: [],
          projectCount: 0,
          waitingCount: 0,
          runningCount: 0,
          latestAt: 0,
        },
        projects: [],
        quietProjects: [],
        solo: [],
      }));
    return [...base, ...extras];
  }, [derivedModel.localMachine, derivedModel.otherMachines, hub.machines, localMachineId]);

  const hasLocalId = Boolean(localMachineId);
  const localSections = hasLocalId
    ? allSections.filter((s) => s.group.machineId === localMachineId)
    : allSections.slice(0, 1);
  const otherSections = hasLocalId
    ? allSections.filter((s) => s.group.machineId !== localMachineId)
    : allSections.slice(1);

  const localMachineMissing = hasLocalId && localSections.length === 0;
  const localMachineOffline =
    localMachineMissing || (hasLocalId && localSections.every((s) => !s.group.online));
  const localGroupKey = localSections[0]?.group.key ?? "local";
  // Native and WSL share a single local disclosure and one activity order.
  const localProjects = localSections.length === 1
    ? localSections[0]!
    : splitDesktopProjects(localSections.flatMap((s) => [...s.projects, ...s.quietProjects]));
  const localSolo = localSections.flatMap((s) => s.solo);

  const activeSessionId = view.kind === "session" ? view.id : view.kind === "board" ? view.sessionId : undefined;
  const activeTaskId =
    view.kind === "task"
      ? view.id
      : activeSessionId
        ? derivedModel.taskBySessionId.get(activeSessionId)?.id
        : undefined;

  const openTask = (task: DesktopTaskItem) => {
    if (onSelectTask) {
      onSelectTask(task.id);
      return;
    }
    const primary = task.leaders[0] ?? task.allLeaders[0];
    if (primary) onView({ kind: "session", id: primary.id });
  };

  const handleNewTask = () => {
    if (onNewTask) onNewTask();
    else if (onNewSession) onNewSession();
    else onView({ kind: "local" });
  };

  const handleNewInProject = (project: DesktopProjectGroup) => {
    const id = project.projectId ?? project.key;
    if (onStartTaskInProject) onStartTaskInProject(id);
    else if (onStartProject) onStartProject(id, "leader");
    else handleNewTask();
  };

  const canCreateInProject = Boolean(onStartTaskInProject || onStartProject || onNewTask || onNewSession);
  const canFinish = derivedModel.caps.canFinish && Boolean(onFinishTask);

  const renderTaskRow = (project: DesktopProjectGroup, task: DesktopTaskItem, isDoneRow: boolean) => {
    const selected = activeTaskId === task.id;
    const hasDraft = task.leaders.some((l) => hasSessionDraft(l));
    const showFinish = !isDoneRow && canFinish;

    const row = (
      <div
        key={task.id}
        data-task-row={task.id}
        className={cn("group", rowBase, selected && "bg-selected")}
      >
        <button
          type="button"
          onClick={() => openTask(task)}
          aria-current={selected ? "page" : undefined}
          className={rowBtn}
        >
          <StatusMark state={isDoneRow ? "done" : taskStateToMark(task.state)} leading />
          <span
            className={cn(
              "min-w-0 flex-1 truncate",
              isDoneRow ? "font-normal text-secondary" : selected ? "font-medium text-text" : "font-normal text-text",
            )}
          >
            {task.title}
          </span>
          {hasDraft ? <DraftMark /> : null}
        </button>
        {!isDoneRow && (task.byKeeper || task.counts.live > 0) ? (
          <span
            className={cn(
              "flex shrink-0 items-center gap-1.5 pr-2",
              showFinish && "group-hover:hidden group-focus-within:hidden",
            )}
          >
            {task.byKeeper ? (
              <Tooltip label={`${task.keeperName ?? `${project.name} Keeper`} 开的`}>
                <span data-task-keeper="" className="inline-flex items-center text-tertiary">
                  <ProjectKeeperIcon aria-hidden className="size-3.5" />
                </span>
              </Tooltip>
            ) : null}
            {task.counts.live > 0 ? (
              <Tooltip label={`${task.counts.live} 个 Worker 未完成`}>
                <span data-task-workers={task.id} className="text-xs text-secondary tabular-nums">
                  {task.counts.live}
                </span>
              </Tooltip>
            ) : null}
          </span>
        ) : null}
        {showFinish ? (
          <span className="hidden shrink-0 items-center pr-1 group-hover:inline-flex group-focus-within:inline-flex">
            <IconButton
              icon={CompleteIcon}
              size="compact"
              variant="ghost"
              label="完成任务"
              data-finish-task={task.id}
              onClick={(e) => {
                e.stopPropagation();
                onFinishTask?.(task.id, e.currentTarget);
              }}
            />
          </span>
        ) : null}
      </div>
    );

    if (isDoneRow) return row;

    return (
      <ContextMenu key={task.id} trigger={row}>
        <MenuItem onSelect={() => openTask(task)}>打开</MenuItem>
        {showFinish ? (
          <MenuItem
            icon={CompleteIcon}
            onSelect={() => {
              const rowEl = document.querySelector<HTMLElement>(`[data-task-row="${CSS.escape(task.id)}"]`);
              onFinishTask?.(task.id, rowEl);
            }}
          >
            完成任务
          </MenuItem>
        ) : null}
      </ContextMenu>
    );
  };

  const renderProjectGroup = (project: DesktopProjectGroup) => {
    const selectedProject = view.kind === "project" && view.key === project.key;
    const projectView = project.projectId ? projectById(hub, project.projectId) : undefined;
    const hasMenu = Boolean(projectView && hub.hub.role === "owner");
    const hasSelectedDone = Boolean(activeTaskId && project.doneTasks.some((t) => t.id === activeTaskId));
    const isDoneOpen = hasSelectedDone || Boolean(doneExpanded[project.key]);

    const projectRow = (
      <div
        data-project-row={project.key}
        className={cn("group", rowBase, selectedProject && "bg-selected")}
      >
        <Tooltip label={`${project.name} Keeper`}>
          <button
            type="button"
            data-repo={project.key}
            onClick={() => onView({ kind: "project", key: project.key })}
            aria-current={selectedProject ? "page" : undefined}
            className={cn(rowBtn, "font-medium")}
          >
            <ProjectAvatar project={project.name} projectId={project.projectId} size="xs" leading />
            <span className="min-w-0 flex-1 truncate">{project.name}</span>
          </button>
        </Tooltip>
        {project.needCount > 0 ? (
          <span
            className={cn(
              "flex shrink-0 items-center pr-2",
              canCreateInProject && "group-hover:hidden group-focus-within:hidden",
            )}
          >
            <Tooltip label={`${project.needCount} 项待处理`}>
              <span
                data-project-needs={project.key}
                className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums"
              >
                <StatusMark state="needs" slot={false} />
                {project.needCount}
              </span>
            </Tooltip>
          </span>
        ) : project.hasUnread ? (
          <span
            className={cn(
              "flex shrink-0 items-center pr-2",
              canCreateInProject && "group-hover:hidden group-focus-within:hidden",
            )}
          >
            <StatusMark state="unread" slot={false} />
          </span>
        ) : null}
        {canCreateInProject ? (
          <span className="hidden shrink-0 items-center pr-1 group-hover:inline-flex group-focus-within:inline-flex">
            <IconButton
              icon={AddIcon}
              size="compact"
              variant="ghost"
              label={`在 ${project.name} 新建任务`}
              data-project-add={project.key}
              onClick={(e) => {
                e.stopPropagation();
                handleNewInProject(project);
              }}
            />
          </span>
        ) : null}
      </div>
    );

    return (
      <div key={project.key} className="flex flex-col gap-0.5">
        {hasMenu && projectView ? (
          <ContextMenu trigger={projectRow}>
            <ProjectMenuItems
              project={projectView}
              onRename={() => setMenuTarget({ project: projectView, sheet: "rename" })}
              onRemove={() => setMenuTarget({ project: projectView, sheet: "remove" })}
            />
          </ContextMenu>
        ) : (
          projectRow
        )}
        {project.activeTasks.length > 0 || project.doneTasks.length > 0 ? (
          <div className="flex flex-col gap-0.5 pl-3">
            {project.activeTasks.map((task) => renderTaskRow(project, task, false))}
            {project.doneTasks.length > 0 ? (
              <div className="flex flex-col gap-0.5">
                <SidebarDisclosure
                  kind="done"
                  id={project.key}
                  count={project.doneTasks.length}
                  open={isDoneOpen}
                  onToggle={() => setDoneExpanded((prev) => ({ ...prev, [project.key]: !prev[project.key] }))}
                />
                {isDoneOpen ? project.doneTasks.map((task) => renderTaskRow(project, task, true)) : null}
              </div>
            ) : null}
          </div>
        ) : null}
      </div>
    );
  };

  const renderProjects = (groupKey: string, { projects, quietProjects }: Pick<DesktopMachineSection, "projects" | "quietProjects">) => {
    const open = quietExpanded[groupKey] ?? quietProjects.some((project) =>
      (view.kind === "project" && view.key === project.key) ||
      (activeTaskId && project.doneTasks.some((task) => task.id === activeTaskId)),
    );
    return (
      <>
        {projects.map(renderProjectGroup)}
        {quietProjects.length > 0 ? (
          <SidebarDisclosure
            kind="projects"
            id={groupKey}
            count={quietProjects.length}
            open={open}
            onToggle={() => setQuietExpanded((prev) => ({ ...prev, [groupKey]: !open }))}
          />
        ) : null}
        {open ? quietProjects.map(renderProjectGroup) : null}
      </>
    );
  };

  const renderSoloGroup = (groupKey: string, sessions: readonly Session[]) => {
    if (sessions.length === 0) return null;
    const { otherSessionIds, otherSessionSummary } = groupOtherSessions(hub, sessions);
    const { counts, previewIds, expandedByDefault } = otherSessionSummary;
    const { open, toggle } = otherExpansion(groupKey === "local" ? localGroupKey : groupKey, expandedByDefault);
    const byId = new Map(sessions.map((s) => [s.id, s]));
    const renderSession = (id: string) => {
      const session = byId.get(id)!;
      const selected = activeSessionId === id;
      const state = otherSessionState(hub, session);
      return (
        <div key={id} data-solo-session={id} className={cn(rowBase, selected && "bg-selected")}>
          <button
            type="button"
            onClick={() => {
              setAllSessionsGroup(null);
              onView({ kind: "session", id });
            }}
            aria-current={selected ? "page" : undefined}
            className={rowBtn}
          >
            <StatusMark state={state === "idle" && session.attention === "new" ? "unread" : state} leading />
            <span className={cn("min-w-0 flex-1 truncate", selected ? "font-medium" : "font-normal")}>
              {nameOf(session)}
            </span>
            {hasSessionDraft(session) ? <DraftMark /> : null}
          </button>
        </div>
      );
    };
    return (
      <div className="flex flex-col gap-0.5">
        <Tooltip label="在终端里直接开的会话">
          <button
            type="button"
            data-solo-toggle={groupKey}
            aria-expanded={open}
            onClick={toggle}
            className={cn(
              rowBase,
              "cursor-pointer gap-2 px-2 text-left text-base font-medium text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            )}
          >
            <span className="inline-flex size-4 shrink-0 items-center justify-center text-secondary">
              <SoloIcon aria-hidden className="size-4" />
            </span>
            <span className="min-w-0 flex-1 truncate tabular-nums">其他会话 {sessions.length}</span>
            <CountPill state="error" count={counts.error} label={`${counts.error} 个出错`} />
            <CountPill state="needs" count={counts.needs} label={`${counts.needs} 个待处理`} />
            <CountPill state="working" count={counts.working} label={`${counts.working} 个工作中`} />
            <span aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast", !open && "-rotate-90")}>
              <ExpandIcon className="size-3.5 text-tertiary" />
            </span>
          </button>
        </Tooltip>
        {open ? (
          <div className="flex flex-col gap-0.5 pl-3">
            {previewIds.map(renderSession)}
            {sessions.length > previewIds.length ? (
              <Popover
                open={allSessionsGroup === groupKey}
                onOpenChange={(next) => setAllSessionsGroup(next ? groupKey : null)}
                side="right"
                align="start"
                className="w-80"
                ariaLabel={`全部 ${sessions.length} 个其他会话`}
                trigger={
                  <button type="button" data-all-sessions={groupKey} className={cn(rowBase, "cursor-pointer px-2 text-sm text-secondary")}>
                    全部 {sessions.length} 个其他会话
                  </button>
                }
              >
                <div className="-m-2 flex max-h-80 flex-col gap-0.5 overflow-y-auto">
                  {otherSessionIds.map(renderSession)}
                </div>
              </Popover>
            ) : null}
          </div>
        ) : null}
      </div>
    );
  };

  const newTaskSelected = view.kind === "home" || view.kind === "local" || view.kind === "start";
  const fkSelected = view.kind === "fire-keeper";
  const settingsSelected = view.kind === "settings";
  const hiddenFk = derivedModel.fireKeeper ? undefined : hiddenFireKeeperForList(hub);

  return (
    <aside
      aria-label="导航"
      data-sidebar=""
      className="flex h-full w-62 shrink-0 flex-col overflow-hidden rounded-lg border-hairline border-border bg-surface shadow-card"
    >
      <SpaceSwitcher variant="rail" />
      <ScrollArea
        aria-label="项目与任务列表"
        className="min-h-0 flex-1"
        viewportClassName="*:min-w-0! *:w-full"
        edgeFade
        fadeFrom="surface"
      >
        <nav aria-label="项目与任务" className="flex flex-col gap-0.5 py-2">
          <div data-new-task-row="" className={cn(rowBase, newTaskSelected && "bg-selected")}>
            <Tooltip label={`新建任务（${MOD}N）`}>
              <button
                type="button"
                onClick={handleNewTask}
                aria-current={newTaskSelected ? "page" : undefined}
                className={cn(rowBtn, "font-medium")}
              >
                <span className="inline-flex size-4 shrink-0 items-center justify-center text-text">
                  <NewTaskIcon aria-hidden className="size-4" />
                </span>
                <span className="min-w-0 flex-1 truncate">新建任务</span>
                <Kbd>{`${MOD}N`}</Kbd>
              </button>
            </Tooltip>
          </div>

          <div data-fire-keeper-row="" className={cn(rowBase, fkSelected && "bg-selected")}>
            <Tooltip label={`${NAMES.superAgent}（${MOD}J）`}>
              <button
                type="button"
                onClick={() => onView({ kind: "fire-keeper" })}
                aria-current={fkSelected ? "page" : undefined}
                className={cn(rowBtn, "font-medium")}
              >
                <span className="inline-flex size-4 shrink-0 items-center justify-center text-text">
                  <SuperAgentIcon aria-hidden className="size-4" />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate">{NAMES.superAgent}</span>
                  {hiddenFk ? (
                    <span className="block truncate text-xs font-normal text-tertiary">在电脑上运行，认不出窗格</span>
                  ) : null}
                </span>
                {derivedModel.fireKeeperWorking ? <StatusMark state="working" slot={false} /> : null}
                <Kbd>{`${MOD}J`}</Kbd>
              </button>
            </Tooltip>
          </div>

          <section
            aria-label="本机"
            data-machine-group={localGroupKey}
            data-machine-offline={localMachineOffline ? "" : undefined}
            className="flex flex-col gap-0.5 pt-3"
          >
            <div className="flex items-center justify-between px-4 pb-1">
              <span className="text-xs font-medium text-secondary">本机</span>
              {onAddProject ? (
                <IconButton
                  icon={AddIcon}
                  size="compact"
                  variant="ghost"
                  label="添加项目"
                  onClick={onAddProject}
                />
              ) : null}
            </div>

            {localMachineMissing ? (
              <p className="px-4 py-1 text-xs text-tertiary">本机服务离线</p>
            ) : localProjects.projects.length === 0 && localProjects.quietProjects.length === 0 && onAddProject ? (
              <div className={rowBase}>
                <button
                  type="button"
                  onClick={onAddProject}
                  className={cn(rowBtn, "font-normal text-secondary hover:text-text")}
                >
                  <span className="inline-flex size-4 shrink-0 items-center justify-center">
                    <AddIcon aria-hidden className="size-4" />
                  </span>
                  <span className="min-w-0 flex-1 truncate">添加项目</span>
                </button>
              </div>
            ) : null}

            {renderProjects(localGroupKey, localProjects)}

            {hub.boards.map((board) => {
              const selected = view.kind === "board" && view.id === board.id;
              return (
                <div key={board.id} className={cn(rowBase, selected && "bg-selected")}>
                  <button
                    type="button"
                    onClick={() => onView({ kind: "board", id: board.id })}
                    aria-current={selected ? "page" : undefined}
                    className={cn(rowBtn, "font-medium")}
                  >
                    <span className="inline-flex size-4 shrink-0 items-center justify-center text-secondary">
                      <BoardIcon aria-hidden className="size-4" />
                    </span>
                    <span className="min-w-0 flex-1 truncate">{boardEntryTitle(board)}</span>
                    {board.waiting > 0 ? (
                      <span className="inline-flex shrink-0 items-center gap-1 text-xs font-normal text-secondary tabular-nums">
                        <StatusMark state="needs" slot={false} />
                        {board.waiting}
                      </span>
                    ) : null}
                  </button>
                </div>
              );
            })}

            {renderSoloGroup("local", localSolo)}
          </section>

          {otherSections.length > 0 ? (
            <>
              <div className="my-2 px-2">
                <Separator />
              </div>
              <section aria-label="其他电脑" data-list="其他电脑" className="flex flex-col gap-0.5">
                <button
                  type="button"
                  data-other-machines-toggle=""
                  aria-expanded={otherMachinesOpen}
                  onClick={() => setOtherMachinesOpen((v) => !v)}
                  className={cn(
                    rowBase,
                    "cursor-pointer gap-2 px-2 text-left text-xs font-medium text-secondary outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                  )}
                >
                  <span
                    className={cn(
                      "inline-flex size-4 shrink-0 items-center justify-center transition-transform duration-fast",
                      !otherMachinesOpen && "-rotate-90",
                    )}
                  >
                    <ExpandIcon aria-hidden className="size-3.5" />
                  </span>
                  <span className="min-w-0 flex-1 truncate">其他电脑</span>
                  <span className="shrink-0 font-normal text-tertiary tabular-nums">{otherSections.length}</span>
                </button>
                {otherMachinesOpen ? (
                  <div className="flex flex-col gap-0.5">
                    {otherSections.map((section) => {
                      const g = section.group;
                      const isExpanded = machineExpansion.isExpanded(g.key, false);
                      return (
                        <div
                          key={g.key}
                          data-machine-group={g.key}
                          data-machine-offline={!g.online ? "" : undefined}
                          className="flex flex-col gap-0.5"
                        >
                          <button
                            type="button"
                            data-machine-toggle={g.key}
                            aria-expanded={isExpanded}
                            onClick={() => machineExpansion.toggle(g.key, false)}
                            className={cn(
                              rowBase,
                              "cursor-pointer gap-2 px-2 text-left text-sm font-medium outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                              g.online ? "text-text" : "text-tertiary",
                            )}
                          >
                            <StatusMark state={g.online ? "online" : "offline"} leading />
                            <span className="min-w-0 flex-1 truncate">{g.label}</span>
                            {g.waitingCount > 0 ? (
                              <span className="inline-flex shrink-0 items-center gap-1 text-xs font-normal text-secondary tabular-nums">
                                <StatusMark state="needs" slot={false} />
                                {g.waitingCount}
                              </span>
                            ) : null}
                          </button>
                          {isExpanded ? (
                            <div className="flex flex-col gap-0.5 pl-3">
                              {renderProjects(g.key, section)}
                              {renderSoloGroup(g.key, section.solo)}
                            </div>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                ) : null}
              </section>
            </>
          ) : null}
        </nav>
      </ScrollArea>

      <div className="shrink-0 border-t border-border py-1.5">
        <div className={cn(rowBase, settingsSelected && "bg-selected")}>
          <button
            type="button"
            onClick={() => onView({ kind: "settings" })}
            aria-current={settingsSelected ? "page" : undefined}
            className={cn(rowBtn, "font-normal text-secondary hover:text-text")}
          >
            <span className="inline-flex size-4 shrink-0 items-center justify-center">
              <SettingsIcon aria-hidden className="size-4" />
            </span>
            <span className="min-w-0 flex-1 truncate">设置</span>
          </button>
        </div>
      </div>

      {activeMenuProject ? (
        <>
          <RenameProjectSheet
            project={activeMenuProject}
            open={menuTarget?.sheet === "rename"}
            onOpenChange={(open) => {
              if (!open) setMenuTarget(null);
            }}
          />
          <RemoveProjectDialog
            project={activeMenuProject}
            open={menuTarget?.sheet === "remove"}
            onOpenChange={(open) => {
              if (!open) setMenuTarget(null);
            }}
            onRemoved={() => {
              setMenuTarget(null);
              onProjectRemoved?.(activeMenuProject.id);
            }}
          />
        </>
      ) : null}
    </aside>
  );
}
