import { useEffect, useState } from "react";

import { clock } from "@/model/format";
import { useHub, useTransport, useWatchLedger } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { projectById, sessionProjectKey } from "@/model/selectors";
import type { ProjectLocationView } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AddIcon, AskKeeperIcon, BackIcon, ChangesIcon, MoreIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";
import { Tooltip } from "@/ui/Tooltip";
import { TruncatedPath, TruncatedText } from "@/ui/TruncatedText";
import { copyIconProps, useCopy } from "@/ui/useCopy";

import { BoardEntryRow } from "../board/BoardEntryRow";
import { boardsForProject } from "../board/boardState";
import { nameOf } from "../main/layoutH/names";
import type { AskControls } from "../main/layoutH/rows";
import "../main/layoutH/safeArea.css";
import { useScreenScroll } from "../main/layoutH/useScreenScroll";
import { useScrollEdgeKey } from "../main/layoutH/useScrollEdge";
import NewSessionForm from "../main/NewSessionForm";
import { ConnectionLine, type OpenSession } from "../main/parts";
import { useForm } from "../main/useForm";
import { LedgerLogTab } from "./LedgerLogTab";
import { LedgerNotesTab } from "./LedgerNotesTab";
import { EndedSessionsDisclosure } from "./ProjectActions";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet } from "./ProjectDialogs";
import { formatLocation } from "./projectState";
import { ProjectTasksTab } from "./ProjectTasksTab";

export type ProjectSegment = "sessions" | "log" | "notes" | "tasks" | "diff";

export interface ProjectPageProps {
  projectId: string;
  /** "page": Layout H (phone pushed page / Fold right pane); "tab": Layout I inspector project view. */
  mode: "page" | "tab";
  /** Initial segment (defaults to "log"). */
  initialTab?: ProjectSegment;
  /** Gallery preview hook: pre-opens the note editor with a simulated conflict banner. */
  initialConflictNoteId?: string;
  /** Gallery preview hook: pre-opens rename or remove dialog. */
  initialSheet?: "rename" | "remove";
  /** Layout H ask controls (kept optional for callers). */
  asks?: AskControls;
  /** Back action (shown in header on phone; omitted on Fold right pane and Layout I inspector). */
  onBack?: () => void;
  short?: boolean;
  /** Render inside Sheet body (drops outer h-full/overflow-y-auto and duplicate horizontal padding). */
  inSheet?: boolean;
  /** Blend into the sunken desktop inspector surface. */
  sunken?: boolean;
  onOpenSession: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onRemoved?: (projectId: string) => void;
  onOpenBoard?: (boardId: string) => void;
  onDispatch?: (projectId: string) => void;
  onNewSession?: (projectId: string) => void;
}

const MAX_SHOWN_LOCATIONS = 2;

/**
 * L3 Project Page (docs/layout.md §12.7):
 * - Header: avatar, canonical Project.name, copyable locations (2 shown + 「还有 N 处」),
 *   and 「⋯」 menu (在这个项目里新建会话, 派活, 置顶/取消置顶, owner-only 改项目名).
 * - Subscribes to `ledger/<id>` when hub supports `ledger`, automatically redirects on
 *   `merged_into` from older hubs, shows offline cache notice, and degrades cleanly on legacy hubs.
 */
export function ProjectPage({
  projectId,
  mode,
  initialTab,
  initialConflictNoteId,
  initialSheet,
  asks: _asks,
  onBack,
  short = false,
  inSheet = false,
  sunken = false,
  onOpenSession,
  onOpenProject,
  onRemoved,
  onOpenBoard,
  onDispatch,
  onNewSession,
}: ProjectPageProps) {
  const hub = useHub();
  const newSessionLabel = useForm() === "pc" ? "新建任务" : "新建会话";
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const hasLedger = hub.hub.caps.ledger;
  const isOwner = hub.hub.role === "owner";
  const canWrite = isOwner || hub.hub.role === "limited";
  const canLaunch = isOwner && hub.hub.connected && hub.envs.length > 0;

  useWatchLedger(hasLedger ? projectId : undefined);

  const project = projectById(hub, projectId);
  const projectBoards = project ? boardsForProject(hub, project.id, project.name) : [];
  const ledger = hub.ledgers[projectId];
  const initial = initialTab && initialTab !== "sessions" ? initialTab : "log";
  const [tab, setTab] = useState<ProjectSegment>(initial);
  const [highlightTaskId, setHighlightTaskId] = useState<string | undefined>();
  const [allLocations, setAllLocations] = useState(false);
  const [sheet, setSheet] = useState<"rename" | "remove" | "new-session" | null>(initialSheet ?? null);
  const pageScroll = useScrollEdgeKey(mode === "page" ? projectId : undefined);
  const { scroller, onScroll } = useScreenScroll(`project-page:${mode}:${projectId}`);

  // If the hub merged this project into another, switch to target and show confirmation notice (docs/layout.md §12.7).
  const mergedInto = ledger?.mergedInto;
  useEffect(() => {
    if (!mergedInto || mergedInto === projectId) return;
    onOpenProject?.(mergedInto);
  }, [mergedInto, projectId, onOpenProject]);
  const shownMergedNotice = mergedInto && mergedInto !== projectId ? `已合并到 ${projectById(hub, mergedInto)?.name ?? mergedInto}` : null;

  if (!project) {
    return (
      <div className={cn("flex h-full min-h-0 flex-col", sunken ? "bg-surface-sunken" : "bg-bg")}>
        {mode === "page" && onBack ? (
          <header data-safe-top="" className="shrink-0 bg-bg">
            <div className={cn("flex items-center gap-2 px-2", short ? "min-h-11 py-1" : "min-h-12 py-1")}>
              <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} />
              <h1 className="truncate text-lg font-medium text-text">项目</h1>
            </div>
          </header>
        ) : null}
        <EmptyState title="这个项目不在了" detail="这个项目现在不在项目列表里，或会话都已结束。" />
      </div>
    );
  }

  const effectiveTab: ProjectSegment = !hasLedger ? "sessions" : tab === "sessions" ? "log" : tab;
  // Ended Leaders live under each project's 「已完成 N」 in the tree; only ended solo sessions appear here.
  const endedSessions = hub.sessions
    .filter((s) => !s.paneUnverified && sessionProjectKey(hub, s) === project.id && s.role === "solo" && s.ended)
    .sort((a, b) => b.updatedAt - a.updatedAt);

  const locations: ProjectLocationView[] =
    project.locations.length > 0
      ? project.locations
      : project.dirs.map((dir) => {
          const machineRef = project.machines[0] ?? "";
          const machine = hub.machines.find((item) => item.id === machineRef || item.name === machineRef);
          return {
            machineId: machine?.id ?? machineRef,
            machineName: machine?.name ?? machineRef,
            envId: "native",
            dir,
          };
        });
  const shownLocations = allLocations ? locations : locations.slice(0, MAX_SHOWN_LOCATIONS);
  const hiddenLocations = locations.length - shownLocations.length;

  const menu = (
    <Menu trigger={<IconButton icon={MoreIcon} size="sm" label={`${project.name} 的更多操作`} noTooltip />}>
      <ProjectMenuItems
        project={project}
        topItems={
          <>
            {canLaunch ? (
              <MenuItem
                icon={AddIcon}
                onSelect={() => {
                  if (onNewSession) onNewSession(project.id);
                  else setSheet("new-session");
                }}
              >
                在这个项目里{newSessionLabel}
              </MenuItem>
            ) : null}
            {hub.hub.caps.teams && canWrite && onDispatch ? (
              <MenuItem icon={AskKeeperIcon} onSelect={() => onDispatch(project.id)}>
                {`派活给 ${NAMES.keeper(project.name)}`}
              </MenuItem>
            ) : null}
          </>
        }
        onRename={() => setSheet("rename")}
        onRemove={() => setSheet("remove")}
      />
    </Menu>
  );

  // Collect file edits across tasks and session totals for the project 「改动」 tab.
  const projectEditsMap = new Map<string, { path: string; added: number; removed: number }>();
  for (const task of hub.tasks) {
    if (task.projectId !== project.id) continue;
    for (const edit of task.edits ?? []) {
      const prev = projectEditsMap.get(edit.path);
      projectEditsMap.set(edit.path, prev ? { path: edit.path, added: prev.added + edit.added, removed: prev.removed + edit.removed } : { ...edit });
    }
  }
  const projectEdits = [...projectEditsMap.values()];
  const changedSessions = hub.sessions.filter(
    (s) => !s.paneUnverified && sessionProjectKey(hub, s) === project.id && s.role !== "super" && ((s.editedFiles ?? 0) > 0 || (s.linesAdded ?? 0) > 0 || (s.linesRemoved ?? 0) > 0),
  );
  const projectEditCount = projectEdits.length || changedSessions.reduce((sum, s) => sum + (s.editedFiles ?? 0), 0);

  const tabItems: Array<{ value: ProjectSegment; label: string; count?: number }> = [
    { value: "log", label: "流水" },
    { value: "notes", label: "沉淀" },
    { value: "tasks", label: "任务" },
    { value: "diff", label: "改动", ...(projectEditCount > 0 ? { count: projectEditCount } : {}) },
  ];

  return (
    <div className={inSheet ? "flex min-w-0 flex-col" : cn("flex h-full min-h-0 flex-col", sunken ? "bg-surface-sunken" : "bg-bg")}>
      {mode === "page" ? (
        <header
          data-safe-top=""
          className={cn(
            "shrink-0 border-b bg-bg transition-colors duration-fast ease-out",
            pageScroll.edge ? "border-border" : "border-transparent",
          )}
        >
          <div className={cn("flex items-center gap-2 px-2", short ? "min-h-11 py-1" : "min-h-12 py-1")}>
            {onBack ? <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} /> : <span className="w-2" />}
            <ProjectAvatar project={project.name} projectId={project.id} repoAvatar={project.repoAvatar} size="sm" />
            <TruncatedText as="h1" size="lg" weight="medium" tone="text" className="min-w-0 flex-1">
              {project.name}
            </TruncatedText>
            {project.pinned ? <Badge tone="neutral">已置顶</Badge> : null}
            {menu}
          </div>
        </header>
      ) : null}

      <div
        ref={scroller}
        onScroll={inSheet ? undefined : onScroll}
        data-safe-bottom={mode === "page" ? "" : undefined}
        className={inSheet ? "min-w-0" : cn("min-h-0 flex-1 overflow-y-auto", mode === "tab" ? "px-4 py-4" : "px-4 py-6 sm:px-6")}
        onScrollCapture={inSheet ? undefined : pageScroll.onScrollCapture}
      >
        <div className="mx-auto flex w-full max-w-chat flex-col gap-6">
          {mode === "page" ? <ConnectionLine /> : null}

          {!hub.hub.connected && ledger?.cachedAt ? (
            <p className="px-1 text-xs text-secondary tabular-nums">{`显示的是 ${clock(ledger.cachedAt)} 的缓存，离线时只读。`}</p>
          ) : null}

          {shownMergedNotice ? (
            <Notice tone="info">
              {shownMergedNotice}
            </Notice>
          ) : null}

          {projectBoards.length > 0 && onOpenBoard ? (
            <section aria-label="看板">
              <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {projectBoards.map((board) => (
                    <li key={board.id}>
                      <BoardEntryRow board={board} onOpen={onOpenBoard} />
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}

          <section aria-label="项目信息" className="flex flex-col gap-2">
            {mode === "tab" ? (
              <div className="flex items-center gap-2">
                <ProjectAvatar project={project.name} projectId={project.id} repoAvatar={project.repoAvatar} size="sm" />
                <TruncatedText as="h2" size="lg" weight="medium" tone="text" className="min-w-0 flex-1">
                  {project.name}
                </TruncatedText>
                {project.pinned ? <Badge tone="neutral">已置顶</Badge> : null}
                {menu}
              </div>
            ) : null}

            {locations.length > 0 ? (
              <ul aria-label="项目位置" className="flex flex-col gap-1">
                {shownLocations.map((loc) => (
                  <LocationRow key={`${loc.machineId}/${loc.envId}/${loc.dir}`} loc={loc} />
                ))}
                {hiddenLocations > 0 ? (
                  <li>
                    <Button variant="ghost" size="sm" onClick={() => setAllLocations(true)}>
                      {`还有 ${hiddenLocations} 处`}
                    </Button>
                  </li>
                ) : null}
              </ul>
            ) : null}
          </section>

          {hasLedger ? (
            <div className="flex max-w-full overflow-x-auto overflow-y-hidden">
              <Tabs label="项目内容" value={effectiveTab} onChange={setTab} items={tabItems} />
            </div>
          ) : (
            <p className="px-1 text-sm text-secondary">旧版 Firelink 不支持项目流水、沉淀与任务。</p>
          )}

          <div key={`${project.id}:${effectiveTab}`} className="motion-fade flex flex-col gap-6">
            {effectiveTab === "log" ? (
              <LedgerLogTab
                projectId={project.id}
                onOpenSession={onOpenSession}
                onOpenTask={(taskId) => {
                  setHighlightTaskId(taskId);
                  setTab("tasks");
                }}
              />
            ) : null}
            {effectiveTab === "notes" ? <LedgerNotesTab projectId={project.id} initialConflictNoteId={initialConflictNoteId} /> : null}
            {effectiveTab === "tasks" ? (
              <ProjectTasksTab
                project={project}
                highlightTaskId={highlightTaskId}
                onOpenSession={onOpenSession}
                onDispatch={onDispatch ? () => onDispatch(project.id) : undefined}
              />
            ) : null}
            {effectiveTab === "diff" ? (
              <ProjectDiffTab edits={projectEdits} sessions={changedSessions} onOpenSession={onOpenSession} />
            ) : null}
          </div>

          {endedSessions.length > 0 ? (
            <EndedSessionsDisclosure sessions={endedSessions} onOpen={onOpenSession} />
          ) : null}
        </div>
      </div>

      {hasLedger && isOwner ? (
        <RenameProjectSheet
          key={`rename-${project.id}-${project.rev}`}
          project={project}
          open={sheet === "rename"}
          onOpenChange={(open) => {
            if (!open) setSheet(null);
          }}
        />
      ) : null}

      {canRemoveProject(hub.hub) ? (
        <RemoveProjectDialog
          key={`remove-${project.id}`}
          project={project}
          open={sheet === "remove"}
          onOpenChange={(open) => {
            if (!open) setSheet(null);
          }}
          onRemoved={(id) => {
            if (onRemoved) onRemoved(id);
            else onBack?.();
          }}
        />
      ) : null}

      {canLaunch && !onNewSession ? (
        <Sheet
          open={sheet === "new-session"}
          onOpenChange={(open) => {
            if (!open) setSheet(null);
          }}
          title={newSessionLabel}
        >
          {sheet === "new-session" ? (
            <NewSessionForm
              envs={hub.envs}
              machines={hub.machines}
              machineId={localMachine}
              locations={locations}
              transport={transport}
              close={() => setSheet(null)}
              closeLabel="取消"
              opened={(sessionId) => {
                setSheet(null);
                onOpenSession(sessionId);
              }}
            />
          ) : null}
        </Sheet>
      ) : null}
    </div>
  );
}

function ProjectDiffTab({
  edits,
  sessions,
  onOpenSession,
}: {
  edits: Array<{ path: string; added: number; removed: number }>;
  sessions: ReturnType<typeof useHub>["sessions"];
  onOpenSession?: OpenSession;
}) {
  if (edits.length === 0 && sessions.length === 0) {
    return <EmptyState icon={ChangesIcon} title="还没有改动" detail="这个项目改过的文件与增删行数会列在这里。" />;
  }
  return (
    <div className="flex flex-col gap-4">
      {edits.length > 0 ? (
        <ul aria-label="改动的文件" className="flex flex-col gap-1.5">
          {edits.map((e) => (
            <li key={e.path} className="flex min-w-0 items-center gap-2 text-xs">
              <TruncatedPath tone="text" className="min-w-0 flex-1">
                {e.path}
              </TruncatedPath>
              <span className="shrink-0 text-diff-added tabular-nums">+{e.added}</span>
              <span className="shrink-0 text-diff-removed tabular-nums">−{e.removed}</span>
            </li>
          ))}
        </ul>
      ) : null}
      {sessions.length > 0 ? (
        <ul aria-label="有改动的会话" className="flex flex-col gap-1">
          {sessions.map((s) => (
            <li key={s.id} className="flex">
              <SessionDiffRowButton session={s} onOpenSession={onOpenSession} />
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function SessionDiffRowButton({
  session,
  onOpenSession,
}: {
  session: ReturnType<typeof useHub>["sessions"][number];
  onOpenSession?: OpenSession;
}) {
  const [truncated, setTruncated] = useState(false);
  const name = nameOf(session);
  return (
    <Tooltip label={name} variant="wrap" disabled={!truncated}>
      <button
        type="button"
        onClick={() => onOpenSession?.(session.id)}
        className="flex min-h-ctl-md min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs text-secondary outline-none hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
      >
        <TruncatedText tone="text" focusable={false} noTooltip onTruncatedChange={setTruncated} className="min-w-0 flex-1">
          {name}
        </TruncatedText>
        <span className="shrink-0 tabular-nums">
          <span className="text-diff-added">+{session.linesAdded ?? 0}</span>{" "}
          <span className="text-diff-removed">−{session.linesRemoved ?? 0}</span>
        </span>
      </button>
    </Tooltip>
  );
}

function LocationRow({ loc }: { loc: ProjectLocationView }) {
  const { state, copy } = useCopy();
  const line = formatLocation(loc);
  return (
    <li className="flex min-w-0 items-center gap-1.5 text-xs text-secondary">
      <TruncatedPath className="min-w-0 flex-1">{line}</TruncatedPath>
      <IconButton
        {...copyIconProps(state, `复制路径 ${loc.dir}`, "已复制路径")}
        size="sm"
        onClick={() => void copy(loc.dir, "已复制路径")}
      />
    </li>
  );
}
