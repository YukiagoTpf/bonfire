import { useState } from "react";

import { modelName } from "@/model/format";
import { sessionById } from "@/model/selectors";
import type { TaskWorkerEntry, WorkerCounts } from "@/model/tasks";
import type { AgentKind, AttachmentView, HubSnapshot } from "@/model/types";
import { agentName } from "@/model/words";
import { StatusMark, type StatusMarkState } from "@/ui/agent";
import { cn } from "@/ui/cn";
import { DoneIcon, DurationIcon, ExpandIcon, ProjectKeeperIcon, ToolIcon, WorkerIcon } from "@/ui/icons";

import { MediaBlock } from "../../session/MediaBlock";
import { AgentCircle, CountPill } from "./SwipeableTaskRow";

const pad2 = (n: number) => String(n).padStart(2, "0");

/** Format seconds into compact `m:ss` (or `h:mm:ss`) for Worker cards (layout 13.5, 14.2). */
export function formatWorkerElapsed(sec: number): string {
  const safe = Math.max(0, Math.floor(sec));
  const hours = Math.floor(safe / 3600);
  const minutes = Math.floor((safe % 3600) / 60);
  const seconds = safe % 60;
  if (hours > 0) return `${hours}:${pad2(minutes)}:${pad2(seconds)}`;
  return `${minutes}:${pad2(seconds)}`;
}

/** Count tool calls recorded across a Worker's visible turns (layout 13.5). */
export function workerToolCount(hub: HubSnapshot, workerId: string): number {
  const detail = hub.details[workerId];
  if (!detail) return 0;
  let total = 0;
  for (const turn of detail.turns) {
    for (const block of turn.blocks) {
      if (block.kind === "tools") total += block.calls.length;
    }
  }
  return total;
}

export interface WorkerStatusDisplay {
  mark: StatusMarkState;
  text?: string;
  tone: "needs" | "error" | "default";
  ariaLabel: string;
}

/** Platform-neutral status presentation for a Worker card (layout 13.5, 14.2, design-system 4.2). */
export function workerStatusDisplay(entry: TaskWorkerEntry): WorkerStatusDisplay {
  switch (entry.state) {
    case "needs":
      return { mark: "needs", text: "待批准", tone: "needs", ariaLabel: "待批准" };
    case "error":
      return { mark: "error", text: "出错", tone: "error", ariaLabel: "出错" };
    case "working": {
      const elapsed = formatWorkerElapsed(entry.elapsedSec);
      return { mark: "working", text: elapsed, tone: "default", ariaLabel: `工作中 ${elapsed}` };
    }
    case "stopped":
      return { mark: "idle", text: "已中断", tone: "default", ariaLabel: "已中断" };
    case "done":
      return { mark: "done", tone: "default", ariaLabel: "已完成" };
  }
}

/**
 * Worker status card shared between inline Leader transcript turns and the
 * Worker bottom sheet list (docs/layout.md 13.5, 14.2; design-system 7.2).
 */
export function PhoneWorkerCard({
  hub,
  entry,
  parentLeaderName,
  onOpen,
}: {
  hub: HubSnapshot;
  entry: TaskWorkerEntry;
  /** Shown only when a task has multiple Leaders so users see which Leader owns this Worker. */
  parentLeaderName?: string;
  onOpen: (workerId: string) => void;
}) {
  const session = sessionById(hub, entry.id);
  const agent: AgentKind = session?.agent ?? "claude";
  const status = workerStatusDisplay(entry);
  const toolCount = workerToolCount(hub, entry.id);
  const shortModel = session?.model ? modelName(session.model) : undefined;
  const effort = session?.effort && session.effort !== "default" ? session.effort : undefined;
  const showElapsedMeta = entry.state !== "working" && entry.elapsedSec > 0;
  const modelText = [session ? agentName(agent) : undefined, shortModel, effort]
    .filter(Boolean)
    .join(" · ");
  const ownerLeader = parentLeaderName?.trim() || undefined;
  const hasMetaRow = Boolean(modelText || toolCount > 0 || showElapsedMeta || ownerLeader);

  const spoken = [
    entry.title,
    status.ariaLabel,
    ownerLeader ? `属于 ${ownerLeader}` : "",
    entry.latestLine,
  ]
    .filter(Boolean)
    .join("，");

  return (
    <button
      type="button"
      data-worker-card={entry.id}
      data-worker-state={entry.state}
      aria-label={spoken}
      onClick={() => onOpen(entry.id)}
      className="flex w-full cursor-pointer items-start gap-2 rounded-lg border-hairline border-border bg-surface px-3 py-2 text-left shadow-xs outline-none select-none press hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
    >
      <span className="mt-0.5 shrink-0">
        <AgentCircle agent={agent} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2">
          <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">{entry.title}</span>
          <span
            className={cn(
              "inline-flex shrink-0 items-center gap-1 text-xs tabular-nums",
              status.tone === "error"
                ? "text-danger"
                : status.tone === "needs"
                  ? "text-text"
                  : "text-secondary",
            )}
          >
            {status.mark !== "idle" ? <StatusMark state={status.mark} slot={false} /> : null}
            {status.text ? <span>{status.text}</span> : null}
          </span>
        </span>
        {hasMetaRow ? (
          <span
            data-worker-meta=""
            className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-tertiary tabular-nums"
          >
            {modelText ? <span className="truncate">{modelText}</span> : null}
            {toolCount > 0 ? (
              <span aria-hidden className="inline-flex shrink-0 items-center gap-0.5">
                <ToolIcon className="size-3" />
                <span>{toolCount}</span>
              </span>
            ) : null}
            {showElapsedMeta ? (
              <span aria-hidden className="inline-flex shrink-0 items-center gap-0.5">
                <DurationIcon className="size-3" />
                <span>{formatWorkerElapsed(entry.elapsedSec)}</span>
              </span>
            ) : null}
            {ownerLeader ? (
              <span data-worker-owner-leader="" className="truncate">
                {ownerLeader}
              </span>
            ) : null}
          </span>
        ) : null}
        {entry.latestLine ? (
          <span
            className={cn(
              "truncate text-xs",
              entry.state === "error" ? "text-danger" : "text-tertiary",
            )}
          >
            {entry.latestLine}
          </span>
        ) : null}
      </span>
    </button>
  );
}

/**
 * Collapsible completed-Workers row (docs/layout.md 13.5, 14.2):
 * - `inline`: inside Leader transcript (`› [WorkerIcon] [DoneIcon] N`)
 * - `sheet`: inside Worker bottom sheet list (`› 已完成 N`)
 */
export function CompletedWorkersFold({
  hub,
  workers,
  variant = "inline",
  leaderNames,
  onOpenWorker,
}: {
  hub: HubSnapshot;
  workers: readonly TaskWorkerEntry[];
  variant?: "inline" | "sheet";
  leaderNames?: ReadonlyMap<string, string>;
  onOpenWorker: (workerId: string) => void;
}) {
  const [open, setOpen] = useState(false);
  if (workers.length === 0) return null;

  return (
    <div data-completed-workers={variant} className="flex flex-col gap-1.5">
      <button
        type="button"
        aria-expanded={open}
        aria-label={`已完成 ${workers.length} 个 Worker`}
        onClick={() => setOpen((cur) => !cur)}
        className="flex min-h-ctl-sm cursor-pointer items-center gap-1.5 self-start rounded-md px-1 text-xs text-tertiary outline-none select-none hover:text-secondary focus-visible:ring-2 focus-visible:ring-focus/45"
      >
        <span
          aria-hidden
          className={cn(
            "inline-grid shrink-0 place-items-center transition-transform duration-fast ease-out",
            open && "rotate-90",
          )}
        >
          <ExpandIcon className="size-3.5" />
        </span>
        {variant === "inline" ? (
          <span className="inline-flex items-center gap-1 tabular-nums">
            <WorkerIcon aria-hidden className="size-3.5" />
            <DoneIcon aria-hidden className="size-3 text-text" />
            <span>{workers.length}</span>
          </span>
        ) : (
          <span className="tabular-nums">已完成 {workers.length}</span>
        )}
      </button>
      {open ? (
        <div className="flex flex-col gap-1.5">
          {workers.map((entry) => (
            <PhoneWorkerCard
              key={entry.id}
              hub={hub}
              entry={entry}
              parentLeaderName={leaderNames?.get(entry.parentLeaderId)}
              onOpen={onOpenWorker}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}

/**
 * Top-bar Worker count pill in TaskScreen (docs/layout.md 13.5, 14.2; multiplatform 3.5).
 * Hidden completely when the task has no Workers.
 */
export function WorkerCountPill({
  counts,
  onClick,
}: {
  counts: WorkerCounts;
  onClick: () => void;
}) {
  if (counts.total === 0) return null;
  const allDone = counts.live === 0 && counts.stopped === 0 && counts.done > 0;
  const spokenParts = [
    `${counts.total} 个 Worker`,
    counts.error > 0 ? `${counts.error} 个出错` : "",
    counts.needs > 0 ? `${counts.needs} 个待处理` : "",
    counts.working > 0 ? `${counts.working} 个工作中` : "",
    allDone ? "全部已完成" : "",
  ].filter(Boolean);

  return (
    <button
      type="button"
      data-worker-count-pill=""
      aria-label={spokenParts.join("，")}
      onClick={onClick}
      className="flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg border-hairline border-border-strong bg-surface px-2 text-xs font-medium text-secondary tabular-nums outline-none select-none press hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45"
    >
      <WorkerIcon aria-hidden className="size-3.5 shrink-0" />
      {allDone ? (
        <span className="inline-flex items-center gap-1 text-text">
          <DoneIcon aria-hidden className="size-3.5" />
          <span>{counts.done}</span>
        </span>
      ) : (
        <>
          <span>{counts.total}</span>
          <CountPill state="error" count={counts.error} label={`${counts.error} 个出错`} />
          <CountPill state="needs" count={counts.needs} label={`${counts.needs} 个待处理`} />
          <CountPill state="working" count={counts.working} label={`${counts.working} 个工作中`} />
        </>
      )}
    </button>
  );
}

/**
 * End-of-transcript line shown when a Leader is idle while Workers are still live
 * (docs/layout.md 13.5, 14.2; design-system 4.2).
 */
export function WaitingForWorkersLine({
  counts,
  onOpenWorkers,
}: {
  counts: { error: number; needs: number; working: number };
  onOpenWorkers?: () => void;
}) {
  const content = (
    <>
      <span aria-hidden className="inline-flex items-center gap-1">
        <span className="size-1.5 rounded-full bg-ember" />
        <span className="size-1.5 rounded-full bg-ember" />
        <span className="size-1.5 rounded-full bg-ember" />
      </span>
      <span className="text-sm font-medium text-secondary">在等 Worker</span>
      <span className="inline-flex items-center gap-2">
        <CountPill state="error" count={counts.error} label={`${counts.error} 个出错`} />
        <CountPill state="needs" count={counts.needs} label={`${counts.needs} 个待处理`} />
        <CountPill state="working" count={counts.working} label={`${counts.working} 个工作中`} />
      </span>
    </>
  );

  if (onOpenWorkers) {
    return (
      <button
        type="button"
        data-waiting-for-workers=""
        onClick={onOpenWorkers}
        className="flex min-h-ctl-sm cursor-pointer items-center gap-2 self-start rounded-md py-1 text-left outline-none select-none hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45"
      >
        {content}
      </button>
    );
  }

  return (
    <div data-waiting-for-workers="" className="flex items-center gap-2 py-1">
      {content}
    </div>
  );
}

export type OriginSender =
  | { kind: "keeper"; name: string }
  | { kind: "leader"; agent: AgentKind; name: string };

/**
 * Left-aligned prompt bubble showing the opening task given by a project Keeper
 * (to a Leader) or by a Leader (to a Worker) (docs/layout.md 13.5, 13.6, 14.2).
 */
export function OriginPromptBubble({
  sender,
  text,
  attachments,
}: {
  sender: OriginSender;
  text: string;
  attachments?: readonly AttachmentView[];
}) {
  const files = attachments ?? [];
  if (!text && files.length === 0) return null;

  return (
    <div data-origin-prompt={sender.kind} className="flex max-w-5/6 flex-col items-start gap-1">
      <div className="flex items-center gap-1.5 px-0.5 text-xs text-secondary">
        {sender.kind === "keeper" ? (
          <ProjectKeeperIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        ) : (
          <AgentCircle agent={sender.agent} size="xs" />
        )}
        <span className="truncate font-medium">{sender.name}</span>
      </div>
      {files.length > 0 ? <MediaBlock files={files} align="start" /> : null}
      {text ? (
        <div className="rounded-bubble border-hairline border-border bg-surface px-4 py-2 text-md break-words whitespace-pre-wrap text-text shadow-xs select-text">
          {text}
        </div>
      ) : null}
    </div>
  );
}
