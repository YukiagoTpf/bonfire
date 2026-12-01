import { useEffect, useState } from "react";

import { clock } from "@/model/format";
import { useHub, useTransport, useWatchLedger } from "@/model/hub";
import { NAMES } from "@/model/names";
import { projectById, sessionProjectKey } from "@/model/selectors";
import type { ProjectLocationView } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AskKeeperIcon, BackIcon, CopyIcon, DoneIcon, MergeIcon, MoreIcon, PinIcon, RenameIcon, UnpinIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Tabs } from "@/ui/Tabs";

import type { AskControls } from "../main/layoutH/rows";
import { useScrollEdgeKey } from "../main/layoutH/useScrollEdge";
import { ConnectionLine, type OpenSession } from "../main/parts";
import { LedgerLogTab } from "./LedgerLogTab";
import { LedgerNotesTab } from "./LedgerNotesTab";
import { EndedSessionsDisclosure, MergeProjectSheet, ProjectSessionsTab, RenameProjectSheet } from "./ProjectActions";
import { formatLocation } from "./projectState";
import { ProjectTasksTab } from "./ProjectTasksTab";

export type ProjectSegment = "sessions" | "log" | "notes" | "tasks";

export interface ProjectPageProps {
  projectId: string;
  /** "page": Layout H (phone pushed page / Fold right pane) with 4 tabs; "tab": Layout I workspace tab with 3 tabs. */
  mode: "page" | "tab";
  /** Initial segment (H defaults to "sessions", I defaults to "log"). */
  initialTab?: ProjectSegment;
  /** Gallery preview hook: pre-opens the note editor with a simulated conflict banner. */
  initialConflictNoteId?: string;
  /** Gallery preview hook: pre-opens rename or merge sheet. */
  initialSheet?: "rename" | "merge";
  /** Layout H ask controls (needed for the 「会话」 tab). */
  asks?: AskControls;
  /** Back action (shown in header on phone; omitted on Fold right pane and Layout I tab). */
  onBack?: () => void;
  short?: boolean;
  onOpenSession: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onDispatch?: (projectId: string) => void;
}

const MAX_SHOWN_LOCATIONS = 2;

/**
 * L3 Project Page (docs/layout.md §12.7):
 * - Header: avatar, canonical Project.name, copyable locations (2 shown + 「还有 N 处」),
 *   and 「⋯」 menu (派活, 置顶/取消置顶, owner-only 改项目名 & 合并到别的项目…).
 * - Subscribes to `ledger/<id>` when hub supports `ledger`, automatically redirects on
 *   `merged_into`, shows offline cache notice, and degrades cleanly on legacy hubs.
 */
export function ProjectPage({
  projectId,
  mode,
  initialTab,
  initialConflictNoteId,
  initialSheet,
  asks,
  onBack,
  short = false,
  onOpenSession,
  onOpenProject,
  onDispatch,
}: ProjectPageProps) {
  const hub = useHub();
  const transport = useTransport();
  const hasLedger = hub.hub.caps.ledger;
  const isOwner = hub.hub.role === "owner";
  const canWrite = isOwner || hub.hub.role === "limited";

  useWatchLedger(hasLedger ? projectId : undefined);

  const project = projectById(hub, projectId);
  const ledger = hub.ledgers[projectId];
  const defaultTab: ProjectSegment = mode === "page" ? "sessions" : "log";
  const [tab, setTab] = useState<ProjectSegment>(initialTab ?? defaultTab);
  const [highlightTaskId, setHighlightTaskId] = useState<string | undefined>();
  const [allLocations, setAllLocations] = useState(false);
  const [sheet, setSheet] = useState<"rename" | "merge" | null>(initialSheet ?? null);
  const [mergedNotice, setMergedNotice] = useState<string | null>(null);
  const pageScroll = useScrollEdgeKey(mode === "page" ? projectId : undefined);

  // If the hub merged this project into another, switch to target and show confirmation notice (docs/layout.md §12.7).
  const mergedInto = ledger?.mergedInto;
  useEffect(() => {
    if (!mergedInto || mergedInto === projectId) return;
    onOpenProject?.(mergedInto);
  }, [mergedInto, projectId, onOpenProject]);
  const autoMergedNotice = mergedInto && mergedInto !== projectId ? `已合并到 ${projectById(hub, mergedInto)?.name ?? mergedInto}` : null;
  const shownMergedNotice = mergedNotice ?? autoMergedNotice;

  if (!project) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        {mode === "page" && onBack ? (
          <header className={cn("flex shrink-0 items-center gap-2 bg-bg px-2", short ? "h-11" : "h-12")}>
            <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} />
            <h1 className="truncate text-lg font-medium text-text">项目</h1>
          </header>
        ) : null}
        <EmptyState title="这个项目不在了" detail="它可能已被合并到别的项目，或会话都已结束。" />
      </div>
    );
  }

  const effectiveTab: ProjectSegment = !hasLedger ? "sessions" : mode === "tab" && tab === "sessions" ? "log" : tab;
  const endedSessions = hub.sessions
    .filter((s) => sessionProjectKey(hub, s) === project.id && s.role !== "worker" && s.role !== "super" && s.ended)
    .sort((a, b) => b.updatedAt - a.updatedAt);

  const locations: ProjectLocationView[] =
    project.locations.length > 0
      ? project.locations
      : project.dirs.map((dir) => ({
          machineId: project.machines[0] ?? "",
          machineName: project.machines[0] ?? "",
          envId: "native",
          dir,
        }));
  const shownLocations = allLocations ? locations : locations.slice(0, MAX_SHOWN_LOCATIONS);
  const hiddenLocations = locations.length - shownLocations.length;

  const menu = (
    <Menu trigger={<IconButton icon={MoreIcon} size="sm" label={`${project.name} 的更多操作`} noTooltip />}>
      {hub.hub.caps.teams && canWrite && onDispatch ? (
        <MenuItem icon={AskKeeperIcon} onSelect={() => onDispatch(project.id)}>
          {`派活给 ${NAMES.keeper(project.name)}`}
        </MenuItem>
      ) : null}
      <MenuItem
        icon={project.pinned ? UnpinIcon : PinIcon}
        onSelect={() => transport.setProjectPinned(project.id, !project.pinned)}
      >
        {project.pinned ? "取消置顶" : "置顶项目"}
      </MenuItem>
      {hasLedger && isOwner ? (
        <>
          <MenuSeparator />
          <MenuItem icon={RenameIcon} disabled={!hub.hub.connected} onSelect={() => setSheet("rename")}>
            改项目名
          </MenuItem>
          {hub.projects.length >= 2 ? (
            <MenuItem icon={MergeIcon} danger disabled={!hub.hub.connected} onSelect={() => setSheet("merge")}>
              合并到别的项目…
            </MenuItem>
          ) : null}
        </>
      ) : null}
    </Menu>
  );

  const tabItems: Array<{ value: ProjectSegment; label: string }> =
    mode === "page"
      ? [
          { value: "sessions", label: "会话" },
          { value: "log", label: "流水" },
          { value: "notes", label: "沉淀" },
          { value: "tasks", label: "任务" },
        ]
      : [
          { value: "log", label: "流水" },
          { value: "notes", label: "沉淀" },
          { value: "tasks", label: "任务" },
        ];

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      {mode === "page" ? (
        <header
          className={cn(
            "flex shrink-0 items-center gap-2 border-b bg-bg px-2 transition-colors duration-fast ease-out",
            short ? "h-11" : "h-12",
            pageScroll.edge ? "border-border" : "border-transparent",
          )}
        >
          {onBack ? <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} /> : <span className="w-2" />}
          <ProjectAvatar project={project.name} projectId={project.id} repoAvatar={project.repoAvatar} size="sm" />
          <h1 className="min-w-0 flex-1 truncate text-lg font-medium text-text">{project.name}</h1>
          {project.pinned ? <Badge tone="neutral">已置顶</Badge> : null}
          {menu}
        </header>
      ) : null}

      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6" onScrollCapture={pageScroll.onScrollCapture}>
        <div className="mx-auto flex w-full max-w-chat flex-col gap-6">
          {mode === "page" ? <ConnectionLine /> : null}

          {!hub.hub.connected && ledger?.cachedAt ? (
            <p className="px-1 text-xs text-secondary tabular-nums">{`显示的是 ${clock(ledger.cachedAt)} 的缓存，离线时只读。`}</p>
          ) : null}

          {shownMergedNotice ? (
            <Notice tone="info" onDismiss={() => setMergedNotice(null)}>
              {shownMergedNotice}
            </Notice>
          ) : null}

          <section aria-label="项目信息" className="flex flex-col gap-2">
            {mode === "tab" ? (
              <div className="flex items-center gap-2">
                <ProjectAvatar project={project.name} projectId={project.id} repoAvatar={project.repoAvatar} size="sm" />
                <h2 className="min-w-0 flex-1 truncate text-lg font-medium text-text">{project.name}</h2>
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
            <div className="flex max-w-full overflow-x-auto">
              <Tabs label="项目内容" value={effectiveTab} onChange={setTab} items={tabItems} />
            </div>
          ) : null}

          <div key={`${project.id}:${effectiveTab}`} className="motion-fade flex flex-col gap-6">
            {effectiveTab === "sessions" && asks ? <ProjectSessionsTab project={project} asks={asks} onOpen={onOpenSession} /> : null}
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
          </div>

          {mode === "tab" && endedSessions.length > 0 ? (
            <EndedSessionsDisclosure sessions={endedSessions} onOpen={onOpenSession} />
          ) : null}
        </div>
      </div>

      {hasLedger && isOwner ? (
        <>
          <RenameProjectSheet
            key={`rename-${project.id}-${project.rev}`}
            project={project}
            open={sheet === "rename"}
            onOpenChange={(open) => {
              if (!open) setSheet(null);
            }}
          />
          <MergeProjectSheet
            key={`merge-${project.id}`}
            source={project}
            open={sheet === "merge"}
            onOpenChange={(open) => {
              if (!open) setSheet(null);
            }}
            onMerged={(targetId, targetName) => {
              setMergedNotice(`已合并到 ${targetName}`);
              onOpenProject?.(targetId);
            }}
          />
        </>
      ) : null}
    </div>
  );
}

function LocationRow({ loc }: { loc: ProjectLocationView }) {
  const [copied, setCopied] = useState(false);
  const line = formatLocation(loc);
  const copy = () => {
    void navigator.clipboard?.writeText(loc.dir);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  return (
    <li className="flex items-center gap-1.5 text-xs text-secondary">
      <span className="min-w-0 flex-1 truncate font-mono select-text">{line}</span>
      <IconButton
        icon={copied ? DoneIcon : CopyIcon}
        size="sm"
        label={copied ? "已复制路径" : `复制路径 ${loc.dir}`}
        onClick={copy}
      />
    </li>
  );
}
