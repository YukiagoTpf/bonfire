import { useState, type DragEvent, type ReactNode } from "react";

import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AddIcon, CloseIcon, InspectorIcon, ProjectIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { TerminalDock } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { askSpoken } from "../layoutH/useAsks";
import { CTRL, MOD } from "./keys";
import {
  canSplit,
  closePane,
  closeTab,
  defaultTabOf,
  focusedTab,
  isPinnedTab,
  isSmithTab,
  MAX_COLUMNS,
  paneCount,
  PROJECT_TAB,
  showTab,
  SMITH_TAB,
  smithTabOf,
  splitWith,
  tabsOf,
  type PaneAt,
  type RepoLayout,
} from "./layout";
import { sessionState, type IState, type Repo } from "./model";
import { PaneTitle, SessionPane, SmithPane } from "./Panes";
import { STATE_WORDS, StateMark } from "./StateMark";
import type { IAskControls } from "./useIAsks";

const TAB_TYPE = "application/x-bonfire-tab";

type Drop = { kind: "right" } | { kind: "down"; col: number } | { kind: "pane"; at: PaneAt };

const sameDrop = (a: Drop | null, b: Drop) => JSON.stringify(a) === JSON.stringify(b);

/**
 * A workspace in the main area (docs/layout.md 12.5, 12.7):
 * - 40 px bar with project · machine(s)
 * - 32 px tab strip: Smith(s) first (labeled with machine when >1), fixed 「项目」 tab
 *   on canonical projects (first tab when no Smith), Leaders, opened solo sessions.
 * - Up to 2×2 splittable panes (including the 「项目」 tab).
 */
export function Workspace({
  repo,
  layout,
  onLayout,
  asks,
  inspector,
  onInspector,
  onOpenProject,
  onDispatch,
  initialProjectTab,
  initialProjectConflictNoteId,
  initialProjectSheet,
}: {
  repo: Repo;
  layout: RepoLayout;
  onLayout: (update: (layout: RepoLayout) => RepoLayout) => void;
  asks: IAskControls;
  inspector: boolean;
  onInspector: () => void;
  onOpenProject?: (projectId: string) => void;
  /** 「派活」 to a project with no Smith running: the hub starts one (the 派活 sheet). */
  onDispatch: (projectId: string) => void;
  initialProjectTab?: ProjectSegment;
  initialProjectConflictNoteId?: string;
  initialProjectSheet?: "rename" | "merge";
}) {
  const hub = useHub();
  const hasLedger = hub.hub.caps.ledger;
  const [dragging, setDragging] = useState<string | null>(null);
  const [over, setOver] = useState<Drop | null>(null);
  const tabs = tabsOf(layout, repo, hasLedger);
  const focused = focusedTab(layout);
  const panes = paneCount(layout);
  const visible = new Set(layout.grid.flat());
  const smithList = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
  const multiSmith = smithList.length > 1;

  const smithForTab = (key: string): Session | undefined => {
    // With none running, the Smith tab shows the last one (ended), or the way to start one.
    if (key === SMITH_TAB) return smithList[0] ?? repo.lastSmith;
    if (key.startsWith("smith:")) return smithList.find((s) => s.id === key.slice("smith:".length));
    return undefined;
  };

  const tabState = (key: string): IState => {
    if (key === PROJECT_TAB) return "idle";
    if (isSmithTab(key)) {
      const s = smithForTab(key);
      return s ? sessionState(hub, s) : "idle";
    }
    const s = sessionById(hub, key);
    return s ? sessionState(hub, s) : "idle";
  };
  const tabName = (key: string) => {
    if (key === PROJECT_TAB) return "项目";
    if (isSmithTab(key)) {
      const s = smithForTab(key);
      return multiSmith && s ? `${NAMES.keeperWord} · ${s.machine}` : NAMES.keeperWord;
    }
    const s = sessionById(hub, key);
    return s ? nameOf(s) : "不在了";
  };
  const paneTitleOf = (key: string) => {
    if (key === PROJECT_TAB) return `${repo.project} · 项目`;
    if (isSmithTab(key)) {
      const s = smithForTab(key);
      return multiSmith && s ? `${NAMES.keeper(repo.project)} · ${s.machine}` : NAMES.keeper(repo.project);
    }
    return tabName(key);
  };

  const open = (id: string) => {
    const s = sessionById(hub, id);
    if (!s) return;
    if (s.role === "worker" && s.parentId) {
      const leader = s.parentId;
      onLayout((l) => ({ ...showTab(l, leader), worker: { ...l.worker, [leader]: id }, workerFocused: true }));
      return;
    }
    onLayout((l) => showTab(l, s.role === "keeper" ? smithTabOf(repo, id) : id));
  };
  const openWorker = (leaderId: string, workerId: string) => onLayout((l) => ({ ...showTab(l, leaderId), worker: { ...l.worker, [leaderId]: workerId }, workerFocused: true }));

  const drop = (target: Drop) => (e: DragEvent) => {
    const key = e.dataTransfer.getData(TAB_TYPE) || dragging;
    setDragging(null);
    setOver(null);
    if (!key) return;
    e.preventDefault();
    onLayout((l) => {
      if (target.kind === "pane") {
        const grid = l.grid.map((column, c) => column.map((k, r) => (c === target.at.col && r === target.at.row ? key : k)));
        // A tab dropped where it is already shown elsewhere moves: the other pane goes.
        const was = l.grid.flatMap((column, c) => column.map((k, r) => ({ k, c, r }))).find((p) => p.k === key && !(p.c === target.at.col && p.r === target.at.row));
        const placed = { ...l, grid, focus: target.at, workerFocused: false };
        return was ? closePane(placed, { col: was.c, row: was.r }) : placed;
      }
      return splitWith(l, key, target.kind === "right" ? "right" : "down", target.kind === "down" ? target.col : undefined) ?? l;
    });
  };
  const dragOver = (target: Drop) => (e: DragEvent) => {
    if (!dragging && !e.dataTransfer.types.includes(TAB_TYPE)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (!sameDrop(over, target)) setOver(target);
  };

  const zone = (target: Drop, className: string, label: string) => (
    <div
      data-drop={target.kind === "down" ? `down-${target.col}` : target.kind}
      onDragOver={dragOver(target)}
      onDragLeave={() => setOver(null)}
      onDrop={drop(target)}
      className={cn(
        "absolute z-20 flex items-center justify-center rounded-lg border-2 border-dashed text-xs transition-colors duration-fast",
        sameDrop(over, target) ? "border-focus bg-selected text-text" : "border-border-strong bg-surface/80 text-secondary",
        className,
      )}
    >
      {label}
    </div>
  );

  const asking = tabs.filter((k) => tabState(k) === "asks").length;
  const fallbackTab = defaultTabOf(repo, hasLedger);
  const canDispatchToSmith = !repo.isSolo && tabs.includes(SMITH_TAB);
  // A running Smith is told in its own box; with none, the hub starts one.
  const dispatch = () => {
    if (smithList.length === 0) {
      onDispatch(repo.projectId ?? repo.project);
      return;
    }
    onLayout((l) => showTab(l, SMITH_TAB));
    requestAnimationFrame(() => document.querySelector<HTMLTextAreaElement>("[data-smith-pane] textarea")?.focus());
  };

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col">
      <header className="flex h-10 shrink-0 items-center gap-2 border-b border-border bg-surface pr-1 pl-4">
        {!repo.isSolo ? <ProjectAvatar project={repo.project} projectId={repo.projectId} size="xs" /> : null}
        <h1 className="flex min-w-0 flex-1 items-baseline gap-1.5">
          <span className="min-w-0 truncate text-sm font-medium text-text">{repo.project}</span>
          {repo.machine ? <span className="shrink-0 text-xs text-secondary">· {repo.machine}</span> : null}
          {asking ? <span className="sr-only">{`，${askSpoken(asking)}`}</span> : null}
        </h1>
        <IconButton icon={InspectorIcon} size="sm" label={inspector ? "收起检视" : "打开检视：队伍与任务、改动、账本"} hint={`${MOD}I`} aria-pressed={inspector} onClick={onInspector} />
      </header>
      <div role="tablist" aria-label={`${repo.project} 的标签页`} className="flex h-8 shrink-0 items-stretch overflow-x-auto border-b border-border bg-surface-sunken">
        {tabs.map((key, i) => {
          const state = tabState(key);
          const shown = visible.has(key);
          const current = key === focused;
          const name = tabName(key);
          const pinned = isPinnedTab(key);
          const spoken =
            key === PROJECT_TAB
              ? `${repo.project} 项目页${shown && !current ? "，在另一格" : ""}`
              : `${paneTitleOf(key)}，${state === "asks" ? askSpoken() : STATE_WORDS[state]}${shown && !current ? "，在另一格" : ""}`;
          return (
            <div
              key={key}
              draggable
              data-tab={key}
              onDragStart={(e) => {
                e.dataTransfer.setData(TAB_TYPE, key);
                e.dataTransfer.effectAllowed = "move";
                setDragging(key);
              }}
              onDragEnd={() => {
                setDragging(null);
                setOver(null);
              }}
              className={cn(
                "group relative flex max-w-52 shrink-0 items-center border-r border-border text-xs transition-colors duration-fast",
                current ? "bg-bg text-text" : shown ? "bg-surface text-text" : "text-secondary hover:bg-hover",
              )}
            >
              <button
                type="button"
                role="tab"
                aria-selected={current}
                aria-label={spoken}
                onClick={() => onLayout((l) => showTab(l, key))}
                className="flex h-full min-w-0 cursor-pointer items-center gap-1.5 pr-2 pl-3 outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
              >
                {key === PROJECT_TAB ? <ProjectIcon aria-hidden className="size-3.5 shrink-0 text-secondary" /> : <StateMark state={state} />}
                <span className={cn("min-w-0 truncate", state === "unseen" && "font-medium")}>{name}</span>
                {i < 9 ? <span className="sr-only">{`（${CTRL}${i + 1}）`}</span> : null}
              </button>
              {pinned ? (
                <span className="w-1" />
              ) : (
                // Shown on the tab in front and on hover, so a row of tabs is not a row of crosses.
                <span className={cn("flex transition-opacity duration-fast focus-within:opacity-100 group-hover:opacity-100", current ? "opacity-100" : "opacity-0")}>
                  <IconButton icon={CloseIcon} size="sm" label={`关掉「${name}」这个标签（它照样在跑）`} noTooltip onClick={() => onLayout((l) => closeTab(l, key, fallbackTab))} />
                </span>
              )}
              {current && panes > 1 ? <span aria-hidden className="absolute inset-x-0 top-0 h-0.5 bg-focus" /> : null}
            </div>
          );
        })}
        {canDispatchToSmith ? (
          <div className="flex shrink-0 items-center px-1">
            <IconButton
              icon={AddIcon}
              size="sm"
              label={smithList.length > 0 ? `派活：跟 ${NAMES.keeper(repo.project)} 说要做什么` : `派活：开一个 ${NAMES.keeper(repo.project)}`}
              onClick={dispatch}
            />
          </div>
        ) : null}
      </div>
      <div className="relative flex min-h-0 flex-1">
        {layout.grid.map((column, col) => (
          // A column is known by its first tab: a tab shows in one pane at most.
          <div key={column[0]} className={cn("flex min-h-0 min-w-0 flex-1 flex-col", col > 0 && "border-l border-border")}>
            {column.map((key, row) => {
              const at = { col, row };
              const isFocused = layout.focus.col === col && layout.focus.row === row;
              if (layout.zoomed && !isFocused) return null;
              return (
                <Pane
                  key={key}
                  focused={isFocused}
                  split={panes > 1}
                  border={row > 0}
                  onFocus={() => {
                    if (!isFocused) onLayout((l) => ({ ...l, focus: at, workerFocused: false }));
                  }}
                  title={panes > 1 ? <PaneTitle title={paneTitleOf(key)} state={key === PROJECT_TAB ? undefined : tabState(key)} onClose={() => onLayout((l) => closePane(l, at))} /> : null}
                  dropZone={dragging ? zone({ kind: "pane", at }, "inset-8", "放在这一格") : null}
                >
                  {key === PROJECT_TAB && repo.projectId ? (
                    <LazyProjectPage
                      key={repo.projectId}
                      projectId={repo.projectId}
                      mode="tab"
                      initialTab={initialProjectTab}
                      initialConflictNoteId={initialProjectConflictNoteId}
                      initialSheet={initialProjectSheet}
                      onOpenSession={open}
                      onOpenProject={onOpenProject}
                      onDispatch={canDispatchToSmith ? dispatch : undefined}
                    />
                  ) : isSmithTab(key) ? (
                    <div data-smith-pane="" className="h-full min-h-0">
                      <SmithPane repo={repo} smith={smithForTab(key)} asks={asks} onOpen={open} onOpenWorker={openWorker} onOpenProject={onOpenProject} />
                    </div>
                  ) : (
                    <SessionTab id={key} layout={layout} focused={isFocused} onLayout={onLayout} onOpen={open} onOpenProject={onOpenProject} />
                  )}
                </Pane>
              );
            })}
            {dragging && canSplit(layout, "down", col) ? zone({ kind: "down", col }, "inset-x-4 bottom-4 h-16", "拖到这里：在下面分一格") : null}
          </div>
        ))}
        {dragging && layout.grid.length < MAX_COLUMNS ? zone({ kind: "right" }, "inset-y-4 right-4 w-24", "拖到这里：在右边分一格") : null}
      </div>
    </div>
  );
}

function Pane({
  focused,
  split,
  border,
  onFocus,
  title,
  dropZone,
  children,
}: {
  focused: boolean;
  split: boolean;
  border: boolean;
  onFocus: () => void;
  title: ReactNode;
  dropZone: ReactNode;
  children: ReactNode;
}) {
  return (
    <div
      data-pane=""
      data-focused={focused ? "" : undefined}
      onPointerDownCapture={onFocus}
      onFocusCapture={onFocus}
      className={cn("relative flex min-h-0 min-w-0 flex-1 flex-col border", split && focused ? "border-focus" : "border-transparent", border && !focused && "border-t-border")}
    >
      {title}
      <div className="min-h-0 flex-1">{children}</div>
      {dropZone}
    </div>
  );
}

function SessionTab({
  id,
  layout,
  focused,
  onLayout,
  onOpen,
  onOpenProject,
}: {
  id: string;
  layout: RepoLayout;
  focused: boolean;
  onLayout: (update: (layout: RepoLayout) => RepoLayout) => void;
  onOpen: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const hub = useHub();
  const session = sessionById(hub, id);
  if (!session) return <EmptyState title="会话不在了" detail="它可能已经被删除，或者在没连上的 Firelink 上。" />;
  return (
    <TerminalDock key={id} sessionId={id}>
      <SessionPane
        session={session}
        worker={layout.worker[id]}
        workerFocused={focused && layout.workerFocused}
        folded={layout.folded.includes(id)}
        onFold={(fold) => onLayout((l) => ({ ...l, folded: fold ? [...l.folded, id] : l.folded.filter((k) => k !== id) }))}
        onWorker={(worker) => onLayout((l) => ({ ...l, worker: { ...l.worker, [id]: worker }, workerFocused: Boolean(worker) }))}
        onWorkerFocus={(inWorker) => onLayout((l) => (l.workerFocused === inWorker ? l : { ...l, workerFocused: inWorker }))}
        onOpen={onOpen}
        onOpenProject={onOpenProject}
      />
    </TerminalDock>
  );
}
