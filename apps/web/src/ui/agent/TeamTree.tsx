/**
 * Hierarchical team tree: Keeper -> Leader -> Worker (design-system 4.3, 6).
 *
 * Tree guide rails and attention rollup adapted from affectui
 * (https://github.com/flohoeller/affectui, components/tree-view-clean.tsx;
 * MIT License, Copyright (c) 2026 Florian Höller (adfects)).
 */
import { useState, type ReactNode } from "react";

import { elapsed } from "@/model/format";
import type { SessionView } from "@/model/types";

import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { DoneIcon, ForwardIcon, LeaderIcon, LedgerIcon, SoloIcon, WorkerIcon, type Icon } from "../icons";
import { FoldSection } from "./FoldPanel";
import { attentionToStatus, StatusMark, type StatusMarkState } from "./StatusMark";

export type TeamRole = "keeper" | "leader" | "worker" | "solo";

export interface TeamTreeNode {
  id: string;
  role: TeamRole;
  title: string;
  status: StatusMarkState;
  /** Elapsed time shown in `full` mode (omitted in `compact` sidebar mode). */
  elapsed?: string;
  /** Optional explicit worker count for `compact` mode; defaults to `children?.length`. */
  workerCount?: number;
  /** Optional second line under the title (e.g. per-Worker trouble or parent-told status). */
  detail?: ReactNode;
  /** Tone for `detail`: `"waiting"` highlights user-facing trouble. */
  detailTone?: "default" | "waiting";
  /** Optional inline mark beside the title (e.g. draft mark in sidebar). */
  badge?: ReactNode;
  /** Optional secondary line under the title in `compact` mode (e.g. stalled parent-told note). */
  note?: ReactNode;
  /** Highlight title as unread (`font-medium text-text`) in `compact` mode. */
  unseen?: boolean;
  /** Optional explicit accessible label for compact rows. */
  ariaLabel?: string;
  /** Initial expanded state in `full` mode. Default true. */
  defaultOpen?: boolean;
  children?: readonly TeamTreeNode[];
}

export interface TeamTreeCompletedItem {
  id?: string;
  title: string;
  elapsed?: string;
  /** Optional inline mark beside the title (e.g. draft mark on ended Leaders). */
  badge?: ReactNode;
  ariaLabel?: string;
}

export interface TeamTreeProps {
  nodes: readonly TeamTreeNode[];
  /**
   * - `full`: 3 levels (Keeper -> Leader -> Worker) with 1 px guide rails, rollup counts and elapsed time.
   * - `compact`: 2 levels for desktop sidebar (Keeper + Leaders only, Worker count on Leader rows, no elapsed time).
   */
  variant?: "full" | "compact";
  selectedId?: string;
  onSelect?: (id: string) => void;
  completed?: readonly TeamTreeCompletedItem[];
  defaultCompletedOpen?: boolean;
  /** Omit the outer Tray wrapper when already nested inside a sidebar or card. */
  bare?: boolean;
}

const ROLE_ICON: Record<TeamRole, Icon> = {
  keeper: LedgerIcon,
  leader: LeaderIcon,
  worker: WorkerIcon,
  solo: SoloIcon,
};

const ATTN_RANK: Record<StatusMarkState, number> = {
  error: 4,
  needs: 3,
  working: 2,
  unread: 1,
  online: 0,
  done: 0,
  offline: 0,
  idle: 0,
};

interface Rollup {
  effective: StatusMarkState;
  needs: number;
  errors: number;
  workers: number;
}

export function computeTeamRollup(node: TeamTreeNode): Rollup {
  let effective: StatusMarkState = node.status;
  let needs = 0;
  let errors = 0;
  let workers = 0;

  for (const child of node.children ?? []) {
    const sub = computeTeamRollup(child);
    if (ATTN_RANK[sub.effective] > ATTN_RANK[effective]) effective = sub.effective;
    needs += sub.needs + (child.status === "needs" ? 1 : 0);
    errors += sub.errors + (child.status === "error" ? 1 : 0);
    workers += child.role === "worker" ? 1 : sub.workers;
  }

  return {
    effective,
    needs,
    errors,
    workers: node.workerCount ?? workers,
  };
}

/** Map a project's live sessions into `TeamTreeNode[]` (Keeper -> Leaders -> Workers). */
export function sessionsToTeamTree(sessions: readonly SessionView[], now?: number): TeamTreeNode[] {
  const toNode = (s: SessionView, children?: TeamTreeNode[]): TeamTreeNode => {
    const hasError = Boolean(s.trouble || (s.workers?.failed ?? 0) > 0);
    const status = attentionToStatus(s.attention, { error: hasError, ended: s.ended });
    const since = s.turnStartedAt ?? s.startedAt;
    const elapsedText = now !== undefined && since ? elapsed(Math.max(0, now - since)) : undefined;
    const role: TeamRole = s.role === "super" ? "keeper" : s.role;
    return {
      id: s.id,
      role,
      title: s.title,
      status,
      elapsed: elapsedText,
      workerCount: s.workers?.total,
      defaultOpen: true,
      children,
    };
  };

  const workersByLeader = new Map<string, TeamTreeNode[]>();
  for (const s of sessions) {
    if (s.role !== "worker" || !s.parentId) continue;
    const list = workersByLeader.get(s.parentId) ?? [];
    list.push(toNode(s));
    workersByLeader.set(s.parentId, list);
  }

  const leaders = sessions
    .filter((s) => s.role === "leader" && !s.ended)
    .map((l) => toNode(l, workersByLeader.get(l.id)));

  const keepers = sessions.filter((s) => s.role === "keeper" && !s.ended);
  if (keepers.length > 0) {
    return keepers.map((k, idx) => toNode(k, idx === 0 ? leaders : undefined));
  }
  return leaders;
}

function hasSelectedDescendant(node: TeamTreeNode, selectedId?: string): boolean {
  if (!selectedId) return false;
  for (const ch of node.children ?? []) {
    if (ch.id === selectedId || hasSelectedDescendant(ch, selectedId)) return true;
  }
  return false;
}

function FullTreeNode({
  node,
  selectedId,
  onSelect,
}: {
  node: TeamTreeNode;
  selectedId?: string;
  onSelect?: (id: string) => void;
}) {
  const hasKids = Boolean(node.children && node.children.length > 0);
  const [open, setOpen] = useState(node.defaultOpen !== false);
  const rollup = computeTeamRollup(node);
  const selected = selectedId === node.id;
  const activeRail = hasSelectedDescendant(node, selectedId);
  const RoleIcon = ROLE_ICON[node.role];

  const rollupParts: string[] = [];
  if (rollup.errors > 0) rollupParts.push(`${rollup.errors} 出错`);
  if (rollup.needs > 0) rollupParts.push(`${rollup.needs} 个待处理`);

  const rowTrigger = (
    <button
      type="button"
      aria-current={selected ? "true" : undefined}
      onClick={() => onSelect?.(node.id)}
      className={cn(
        "flex min-h-ctl-row w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left transition-colors duration-instant ease-out outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
        selected ? "bg-selected text-text" : "text-text hover:bg-hover active:bg-selected",
      )}
    >
      <span className="inline-grid size-4 shrink-0 place-items-center">
        {hasKids ? (
          <ForwardIcon
            aria-hidden
            className={cn(
              "size-3.5 text-tertiary transition-transform duration-fast ease-out",
              open && "rotate-90",
            )}
          />
        ) : null}
      </span>
      <span className="inline-grid size-4 shrink-0 place-items-center text-secondary">
        <RoleIcon aria-hidden className="size-3.5" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span
          className={cn(
            "min-w-0 truncate font-medium",
            node.role === "worker" ? "text-sm" : "text-base",
          )}
        >
          {node.title}
        </span>
        {node.detail ? (
          <span
            data-tree-detail=""
            className={cn(
              "min-w-0 truncate text-xs",
              node.detailTone === "waiting" ? "text-waiting-text" : "text-secondary",
            )}
          >
            {node.detail}
          </span>
        ) : null}
      </span>
      {rollupParts.length > 0 ? (
        <span className="shrink-0 text-xs text-secondary tabular-nums whitespace-nowrap">
          {rollupParts.join(" · ")}
        </span>
      ) : null}
      {node.elapsed ? (
        <span className="shrink-0 text-xs text-tertiary tabular-nums whitespace-nowrap">
          {node.elapsed}
        </span>
      ) : null}
      <StatusMark state={rollup.effective} />
    </button>
  );

  if (!hasKids || !node.children) {
    return (
      <div data-tree-node={node.role} className="min-w-0">
        {rowTrigger}
      </div>
    );
  }

  return (
    <div data-tree-node={node.role} className="min-w-0">
      <FoldSection open={open} onOpenChange={setOpen} trigger={rowTrigger}>
        <div
          className={cn(
            "ml-4 border-l pl-3 transition-colors duration-fast ease-out",
            activeRail ? "border-border-strong" : "border-border",
          )}
        >
          {node.children.map((child) => (
            <FullTreeNode
              key={child.id}
              node={child}
              selectedId={selectedId}
              onSelect={onSelect}
            />
          ))}
        </div>
      </FoldSection>
    </div>
  );
}

/**
 * Flatten Keeper + Leaders into a strictly 2-level sidebar list (design-system 6):
 * Workers are never expanded as rows; their count sits on the Leader row.
 */
function flattenCompactRows(nodes: readonly TeamTreeNode[]): TeamTreeNode[] {
  const out: TeamTreeNode[] = [];
  for (const node of nodes) {
    if (node.role === "keeper") {
      out.push(node);
      for (const child of node.children ?? []) {
        if (child.role !== "worker") out.push(child);
      }
    } else if (node.role !== "worker") {
      out.push(node);
    }
  }
  return out;
}

/**
 * Team hierarchy tree (design-system 4.3, 6):
 * - `full`: Keeper -> Leader -> Worker with 1 px guide lines and attention rollup.
 * - `compact`: 2-level sidebar variant (Keeper & Leaders only; Worker count on Leader rows).
 */
export function TeamTree({
  nodes,
  variant = "full",
  selectedId,
  onSelect,
  completed = [],
  defaultCompletedOpen = false,
  bare = false,
}: TeamTreeProps) {
  const hasSelectedCompleted = Boolean(selectedId && completed.some((item) => item.id === selectedId));
  const [doneOpen, setDoneOpen] = useState(() => defaultCompletedOpen || hasSelectedCompleted);
  const [prevSelectedCompleted, setPrevSelectedCompleted] = useState(hasSelectedCompleted);
  if (hasSelectedCompleted !== prevSelectedCompleted) {
    setPrevSelectedCompleted(hasSelectedCompleted);
    if (hasSelectedCompleted) setDoneOpen(true);
  }
  const compact = variant === "compact";
  const compactRows = compact ? flattenCompactRows(nodes) : [];

  const doneBlock =
    completed.length > 0 ? (
      <div className="mt-1 border-t-hairline border-border pt-1">
        <FoldSection
          open={doneOpen}
          onOpenChange={setDoneOpen}
          trigger={
            <button
              type="button"
              className="flex min-h-ctl-sm w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left text-xs text-tertiary transition-colors duration-fast ease-out outline-none hover:bg-hover hover:text-secondary active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
            >
              <span className="inline-grid size-4 shrink-0 place-items-center">
                <ForwardIcon
                  aria-hidden
                  className={cn(
                    "size-3.5 text-tertiary transition-transform duration-fast ease-out",
                    doneOpen && "rotate-90",
                  )}
                />
              </span>
              <span className="tabular-nums">已完成 {completed.length}</span>
            </button>
          }
        >
          <ul className={cn("flex flex-col", !compact && "ml-4 border-l border-border pl-3")}>
            {completed.map((item, idx) => {
              const key = item.id ?? `${idx}:${item.title}`;
              const selected = Boolean(item.id && selectedId === item.id);
              const inner = (
                <>
                  <span data-row-leading="mark" className="inline-grid size-4 shrink-0 place-items-center">
                    <DoneIcon aria-hidden className="size-3.5 text-tertiary" />
                  </span>
                  <span data-row-title="" className="min-w-0 flex-1 truncate">{item.title}</span>
                  {item.badge ? <span className="shrink-0">{item.badge}</span> : null}
                  {!compact && item.elapsed ? (
                    <span className="shrink-0 tabular-nums">{item.elapsed}</span>
                  ) : null}
                </>
              );
              if (onSelect && item.id) {
                const targetId = item.id;
                return (
                  <li key={key} className="flex">
                    <button
                      type="button"
                      data-tree-session={targetId}
                      aria-current={selected ? "page" : undefined}
                      aria-label={item.ariaLabel}
                      onClick={() => onSelect(targetId)}
                      className={cn(
                        "flex min-h-ctl-sm w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left text-xs outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                        selected ? "bg-selected text-text" : "text-tertiary hover:bg-hover hover:text-text active:bg-selected",
                      )}
                    >
                      {inner}
                    </button>
                  </li>
                );
              }
              return (
                <li
                  key={key}
                  className="flex min-h-ctl-sm min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-xs text-tertiary"
                >
                  {inner}
                </li>
              );
            })}
          </ul>
        </FoldSection>
      </div>
    ) : null;

  const content = (
    <div data-team-tree={variant} className="flex flex-col p-1.5">
      {compact ? (
        <ul className="flex flex-col">
          {compactRows.map((row) => {
            const rollup = computeTeamRollup(row);
            const selected = selectedId === row.id;
            const RoleIcon = ROLE_ICON[row.role];
            const workerCount = row.role === "leader" ? rollup.workers : 0;
            const unseen = Boolean(row.unseen || row.status === "unread");
            return (
              <li key={row.id} className="flex">
                <button
                  type="button"
                  data-tree-node={row.role}
                  data-tree-session={row.id}
                  aria-current={selected ? "page" : undefined}
                  aria-label={row.ariaLabel}
                  onClick={() => onSelect?.(row.id)}
                  className={cn(
                    "flex min-h-ctl-row w-full min-w-0 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left transition-colors duration-instant ease-out outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                    selected
                      ? "bg-selected text-text"
                      : unseen
                        ? "text-text hover:bg-hover active:bg-selected"
                        : "text-secondary hover:bg-hover hover:text-text active:bg-selected",
                  )}
                >
                  <span data-row-leading="mark" className="inline-grid size-4 shrink-0 place-items-center text-secondary">
                    <RoleIcon aria-hidden className="size-3.5" />
                  </span>
                  {row.note ? (
                    <span className="flex min-w-0 flex-1 flex-col">
                      <span data-row-title="" className={cn("truncate text-sm", (selected || unseen) && "font-medium")}>
                        {row.title}
                      </span>
                      {row.note}
                    </span>
                  ) : (
                    <span data-row-title="" className={cn("min-w-0 flex-1 truncate text-sm", (selected || unseen) && "font-medium")}>
                      {row.title}
                    </span>
                  )}
                  {row.badge ? <span className="shrink-0">{row.badge}</span> : null}
                  <span className="inline-flex shrink-0 items-center gap-1">
                    {workerCount > 0 ? (
                      <span
                        aria-label={`${workerCount} 个 Worker`}
                        className="inline-flex h-4 min-w-4 items-center justify-center rounded-sm bg-surface-sunken px-1 text-2xs font-medium text-secondary tabular-nums"
                      >
                        {workerCount}
                      </span>
                    ) : null}
                    <StatusMark state={rollup.effective} />
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      ) : (
        nodes.map((node) => (
          <FullTreeNode
            key={node.id}
            node={node}
            selectedId={selectedId}
            onSelect={onSelect}
          />
        ))
      )}
      {doneBlock}
    </div>
  );

  if (bare) return content;

  return (
    <Tray>
      <Card padding="none">{content}</Card>
    </Tray>
  );
}
