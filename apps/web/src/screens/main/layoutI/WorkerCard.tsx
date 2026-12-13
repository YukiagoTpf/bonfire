import { elapsed, modelName } from "@/model/format";
import type { WorkerCounts } from "@/model/tasks";
import { StatusMark } from "@/ui/agent";
import { AgentMark } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { Elapsed } from "@/ui/Elapsed";
import { DoneIcon, DurationIcon, ForwardIcon, ToolIcon, WorkerIcon } from "@/ui/icons";
import { Tooltip } from "@/ui/Tooltip";
import { useState } from "react";

import { desktopAgentLabel } from "./DesktopStartControls";
import type { DesktopWorkerItem } from "./taskModel";

/** Compact status mark + count badges for Workers (error > needs > working). */
export function WorkerStatusMarks({ counts }: { counts: Pick<WorkerCounts, "error" | "needs" | "working"> }) {
  if (counts.error === 0 && counts.needs === 0 && counts.working === 0) return null;
  return (
    <span className="inline-flex shrink-0 items-center gap-2">
      {counts.error > 0 ? (
        <Tooltip label={`${counts.error} 个出错`}>
          <span className="inline-flex items-center gap-1 text-xs text-danger tabular-nums">
            <StatusMark state="error" slot={false} />
            {counts.error}
          </span>
        </Tooltip>
      ) : null}
      {counts.needs > 0 ? (
        <Tooltip label={`${counts.needs} 个待批准`}>
          <span className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums">
            <StatusMark state="needs" slot={false} />
            {counts.needs}
          </span>
        </Tooltip>
      ) : null}
      {counts.working > 0 ? (
        <Tooltip label={`${counts.working} 个工作中`}>
          <span className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums">
            <StatusMark state="working" slot={false} />
            {counts.working}
          </span>
        </Tooltip>
      ) : null}
    </span>
  );
}

/**
 * Task header Worker count pill (layout.md 13.5, multiplatform 3.5):
 * hidden when a task has 0 Workers; shows Hammer + total + per-state marks
 * (or DoneIcon + count when every Worker is finished).
 */
export function WorkerCountPill({
  counts,
  active = false,
  onClick,
}: {
  counts: WorkerCounts;
  active?: boolean;
  onClick: () => void;
}) {
  if (counts.total === 0) return null;
  const allDone = counts.live === 0 && counts.done > 0;
  return (
    <Tooltip label="Worker">
      <button
        type="button"
        data-worker-count-pill=""
        aria-pressed={active}
        onClick={onClick}
        className={cn(
          "inline-flex h-ctl-sm shrink-0 cursor-pointer items-center gap-1.5 rounded-full border-hairline border-border px-2 text-sm text-text outline-none select-none transition-colors duration-fast hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45",
          active ? "border-border-strong bg-selected font-medium" : "bg-surface",
        )}
      >
        <WorkerIcon aria-hidden className="size-3.5 text-secondary" />
        <span className="tabular-nums">{counts.total}</span>
        {counts.live > 0 ? (
          <WorkerStatusMarks counts={counts} />
        ) : allDone ? (
          <Tooltip label={`${counts.done} 个已完成`}>
            <span className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums">
              <StatusMark state="done" slot={false} />
              {counts.done}
            </span>
          </Tooltip>
        ) : null}
      </button>
    </Tooltip>
  );
}

/**
 * Worker status card shared between Leader inline launch blocks (layout.md 13.5)
 * and the Worker right panel (layout.md 13.6).
 */
export function WorkerCard({
  worker,
  now,
  selected = false,
  showOwnerLeader = false,
  onSelect,
}: {
  worker: DesktopWorkerItem;
  now: number;
  selected?: boolean;
  showOwnerLeader?: boolean;
  onSelect: (workerId: string) => void;
}) {
  const { session, state } = worker;
  const modelText = [
    desktopAgentLabel(session.agent),
    session.model ? modelName(session.model) : "",
    session.effort ?? "",
  ]
    .filter(Boolean)
    .join(" · ");

  const elapsedStart = session.turnStartedAt ?? session.updatedAt;
  const staticDuration = worker.elapsedSec > 0 ? elapsed(worker.elapsedSec * 1000) : "";

  let stateNode = null;
  if (state === "working") {
    stateNode = (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums">
        <StatusMark state="working" slot={false} />
        <Elapsed since={elapsedStart} now={now} format={elapsed} />
      </span>
    );
  } else if (state === "needs") {
    stateNode = (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-waiting-text">
        <StatusMark state="needs" slot={false} />
        <span>待批准</span>
      </span>
    );
  } else if (state === "error") {
    stateNode = (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-danger">
        <StatusMark state="error" slot={false} />
        <span>出错</span>
      </span>
    );
  } else if (state === "stopped") {
    stateNode = <span className="shrink-0 text-xs text-secondary">已中断</span>;
  } else {
    stateNode = (
      <Tooltip label="已完成">
        <span className="inline-flex shrink-0 items-center">
          <StatusMark state="done" slot={false} />
        </span>
      </Tooltip>
    );
  }

  return (
    <button
      type="button"
      data-worker-card={worker.id}
      data-worker-state={state}
      aria-pressed={selected || undefined}
      onClick={() => onSelect(worker.id)}
      className={cn(
        "flex w-full cursor-pointer flex-col gap-1 rounded-lg border-hairline px-3 py-2 text-left outline-none transition-colors duration-fast focus-visible:ring-2 focus-visible:ring-focus/45",
        selected
          ? "border-border-strong bg-selected"
          : worker.closed
            ? "border-border bg-surface-sunken hover:bg-hover"
            : "border-border bg-surface hover:border-border-strong hover:bg-surface-raised",
      )}
    >
      <span className="flex w-full min-w-0 items-center gap-2">
        <AgentMark agent={session.agent} />
        <span
          className={cn(
            "min-w-0 flex-1 truncate text-sm font-medium",
            worker.closed ? "text-secondary" : "text-text",
          )}
        >
          {worker.title}
        </span>
        {stateNode}
      </span>

      <span className="flex w-full flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-secondary">
        <span className="min-w-0 truncate">{modelText}</span>
        {worker.toolCount > 0 ? (
          <Tooltip label={`${worker.toolCount} 次工具调用`}>
            <span className="inline-flex shrink-0 items-center gap-1 tabular-nums">
              <ToolIcon aria-hidden className="size-3 text-tertiary" />
              {worker.toolCount}
            </span>
          </Tooltip>
        ) : null}
        {state !== "working" && staticDuration ? (
          <Tooltip label="用时">
            <span className="inline-flex shrink-0 items-center gap-1 tabular-nums">
              <DurationIcon aria-hidden className="size-3 text-tertiary" />
              {staticDuration}
            </span>
          </Tooltip>
        ) : null}
        {showOwnerLeader && worker.parentLeaderName ? (
          <Tooltip label={`Leader：${worker.parentLeaderName}`}>
            <span className="truncate text-tertiary">{worker.parentLeaderName}</span>
          </Tooltip>
        ) : null}
      </span>

      {worker.latestLine ? (
        <span
          className={cn(
            "block w-full truncate text-xs",
            state === "error" ? "text-danger" : "text-secondary",
          )}
        >
          {worker.latestLine}
        </span>
      ) : null}
    </button>
  );
}

/**
 * Completed Workers fold row (layout.md 13.5 & 13.6, multiplatform 3.5):
 * Hammer + Check + count (or 「已完成 N」 in list mode); clicks open to show cards.
 */
export function CompletedWorkersRow({
  workers,
  now,
  selectedWorkerId,
  showOwnerLeader = false,
  labelMode = "icons",
  onSelect,
}: {
  workers: readonly DesktopWorkerItem[];
  now: number;
  selectedWorkerId?: string;
  showOwnerLeader?: boolean;
  labelMode?: "icons" | "text";
  onSelect: (workerId: string) => void;
}) {
  const [open, setOpen] = useState(false);
  if (workers.length === 0) return null;

  return (
    <div data-completed-workers={workers.length} className="flex flex-col gap-1.5">
      <Tooltip label={`${workers.length} 个已完成`}>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
          className="inline-flex min-h-ctl-sm w-fit cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-xs text-secondary outline-none select-none transition-colors duration-fast hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45"
        >
          <span
            className={cn(
              "inline-flex size-4 shrink-0 items-center justify-center transition-transform duration-fast",
              open && "rotate-90",
            )}
          >
            <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
          </span>
          {labelMode === "text" ? (
            <span className="tabular-nums">{`已完成 ${workers.length}`}</span>
          ) : (
            <span className="inline-flex items-center gap-1 tabular-nums">
              <WorkerIcon aria-hidden className="size-3.5 text-tertiary" />
              <DoneIcon aria-hidden className="size-3.5 text-tertiary" />
              <span>{workers.length}</span>
            </span>
          )}
        </button>
      </Tooltip>
      {open ? (
        <div className="flex flex-col gap-1.5">
          {workers.map((worker) => (
            <WorkerCard
              key={worker.id}
              worker={worker}
              now={now}
              selected={selectedWorkerId === worker.id}
              showOwnerLeader={showOwnerLeader}
              onSelect={onSelect}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}

/** Inline Workers group placed right after the Leader turn that launched them (layout.md 13.5). */
export function LaunchedWorkersBlock({
  workerIds,
  workerById,
  now,
  selectedWorkerId,
  showOwnerLeader = false,
  onSelect,
}: {
  workerIds: readonly string[];
  workerById: ReadonlyMap<string, DesktopWorkerItem>;
  now: number;
  selectedWorkerId?: string;
  showOwnerLeader?: boolean;
  onSelect: (workerId: string) => void;
}) {
  const items = workerIds
    .map((id) => workerById.get(id))
    .filter((w): w is DesktopWorkerItem => Boolean(w));
  if (items.length === 0) return null;

  const open = items.filter((w) => !w.closed);
  const closed = items.filter((w) => w.closed);

  return (
    <div data-launched-workers="" className="flex flex-col gap-2">
      {open.map((worker) => (
        <WorkerCard
          key={worker.id}
          worker={worker}
          now={now}
          selected={selectedWorkerId === worker.id}
          showOwnerLeader={showOwnerLeader}
          onSelect={onSelect}
        />
      ))}
      {closed.length > 0 ? (
        <CompletedWorkersRow
          workers={closed}
          now={now}
          selectedWorkerId={selectedWorkerId}
          showOwnerLeader={showOwnerLeader}
          onSelect={onSelect}
        />
      ) : null}
    </div>
  );
}

/**
 * End-of-timeline waiting indicator when Leader finished its turn while its
 * Workers are still active (layout.md 13.5, design-system 4.2).
 */
export function WaitingForWorkersLine({
  counts,
}: {
  counts: Pick<WorkerCounts, "error" | "needs" | "working">;
}) {
  return (
    <div
      data-waiting-for-workers=""
      className="flex items-center gap-2 py-1 text-xs text-secondary"
    >
      <span aria-hidden className="inline-flex items-center gap-1">
        <span className="size-1.5 rounded-full bg-ember" />
        <span className="size-1.5 rounded-full bg-ember" />
        <span className="size-1.5 rounded-full bg-ember" />
      </span>
      <span>在等 Worker</span>
      <WorkerStatusMarks counts={counts} />
    </div>
  );
}
