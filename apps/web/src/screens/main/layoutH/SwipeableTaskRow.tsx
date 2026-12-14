import { useRef, useState, type PointerEvent, type ReactNode } from "react";

import { ago } from "@/model/format";
import { sessionById } from "@/model/selectors";
import type { TaskEntry } from "@/model/tasks";
import type { AgentKind, HubSnapshot } from "@/model/types";
import { StatusMark, type StatusMarkState } from "@/ui/agent";
import { AgentMark } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { CompleteIcon, ProjectKeeperIcon, WorkerIcon } from "@/ui/icons";
import { ContextMenu, MenuItem } from "@/ui/Menu";
import { FLING_PX_PER_S, lockAxis, RUBBER_BAND, velocityOf, type AxisLock, type Sample } from "@/ui/swipe";
import { Tooltip } from "@/ui/Tooltip";

const SWIPE_WIDTH = 80;
const NAV_EDGE_GUARD = 28;

function taskLeadMark(state: TaskEntry["state"]): StatusMarkState {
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
    default:
      return "idle";
  }
}

export function CountPill({
  state,
  count,
  label,
}: {
  state: "error" | "needs" | "working";
  count: number;
  label: string;
}) {
  if (count <= 0) return null;
  return (
    <span
      aria-label={label}
      className={cn(
        "inline-flex shrink-0 items-center gap-1 text-xs tabular-nums",
        state === "error" ? "text-danger" : "text-secondary",
      )}
    >
      <StatusMark state={state} slot={false} />
      <span>{count}</span>
    </span>
  );
}

/**
 * Compact inline agent glyph used on task rows, tabs, and Worker cards
 * (docs/layout.md 14.1, 14.2; phone-src.html `.ag`).
 */
export function AgentCircle({ agent, size = "sm" }: { agent: AgentKind; size?: "xs" | "sm" }) {
  return (
    <span
      aria-hidden
      className={cn(
        "inline-grid shrink-0 place-items-center rounded-full border-hairline border-border-strong bg-surface-sunken text-secondary",
        size === "xs" ? "size-4" : "size-4.5",
      )}
    >
      {/* Logos fill their box; 10 px leaves the same margin inside the circle as iOS AgentMarkBadge. */}
      <AgentMark agent={agent} size="xs" />
    </span>
  );
}

/**
 * Phone home task row with left-swipe 「完成」 reveal and ContextMenu fallback
 * (docs/layout.md 14.1, 14.5; docs/design-system.md 3.5, 4.2, 7.1).
 */
export function SwipeableTaskRow({
  hub,
  task,
  selected = false,
  muted = false,
  canFinish = false,
  swipedOpen = false,
  onSwipeOpenChange,
  onOpen,
  onFinish,
}: {
  hub: HubSnapshot;
  task: TaskEntry;
  selected?: boolean;
  muted?: boolean;
  canFinish?: boolean;
  swipedOpen?: boolean;
  onSwipeOpenChange?: (open: boolean) => void;
  onOpen: () => void;
  onFinish?: () => void;
}) {
  const [dragOffset, setDragOffset] = useState<number | null>(null);
  const dragRef = useRef<{
    id: number;
    startX: number;
    startY: number;
    base: number;
    axis: AxisLock;
    samples: Sample[];
  } | null>(null);
  const suppressClickRef = useRef(false);

  const offset = dragOffset ?? (swipedOpen && canFinish ? -SWIPE_WIDTH : 0);
  const leaderBadges = task.leaderIds
    .map((id) => ({ id, agent: sessionById(hub, id)?.agent }))
    .filter((item): item is { id: string; agent: AgentKind } => Boolean(item.agent));
  const badges: Array<{ id: string; agent: AgentKind }> =
    leaderBadges.length > 0 ? leaderBadges : [{ id: `${task.id}:default`, agent: "claude" }];
  const relativeTime = task.lastActivityAt > 0 ? ago(task.lastActivityAt, hub.now) : "";
  const keeperTooltip = task.projectName ? `${task.projectName} Keeper 开的` : "Keeper 开的";

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (!canFinish || !onFinish) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    // Leave left-edge touches to NavStack edge-back gesture (ui-guidelines 8.16).
    if (e.clientX <= NAV_EDGE_GUARD) return;
    dragRef.current = {
      id: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      base: swipedOpen ? -SWIPE_WIDTH : 0,
      axis: "pending",
      samples: [{ x: e.clientX, t: e.timeStamp }],
    };
  };

  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d || d.id !== e.pointerId) return;
    const dx = e.clientX - d.startX;
    const dy = e.clientY - d.startY;
    if (d.axis === "pending") {
      const locked = lockAxis(dx, dy);
      if (locked === "pending") return;
      d.axis = locked;
      if (locked === "vertical") {
        dragRef.current = null;
        return;
      }
      if (e.currentTarget.setPointerCapture) {
        try {
          e.currentTarget.setPointerCapture(e.pointerId);
        } catch {
          // Synthetic events in tests have no active pointer.
        }
      }
    }
    d.samples.push({ x: e.clientX, t: e.timeStamp });
    const raw = d.base + dx;
    const clamped =
      raw > 0
        ? 0
        : raw < -SWIPE_WIDTH
          ? -SWIPE_WIDTH + (raw + SWIPE_WIDTH) * RUBBER_BAND
          : raw;
    setDragOffset(clamped);
    suppressClickRef.current = true;
  };

  const endDrag = (e: PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d || d.id !== e.pointerId) return;
    dragRef.current = null;
    if (d.axis !== "horizontal") {
      setDragOffset(null);
      return;
    }
    const v = velocityOf(d.samples);
    const current = dragOffset ?? d.base;
    const shouldOpen = v < -FLING_PX_PER_S || (v <= FLING_PX_PER_S && current < -SWIPE_WIDTH / 2);
    setDragOffset(null);
    onSwipeOpenChange?.(shouldOpen);
  };

  const handleRowClick = () => {
    if (suppressClickRef.current) {
      suppressClickRef.current = false;
      return;
    }
    if (swipedOpen) {
      onSwipeOpenChange?.(false);
      return;
    }
    onOpen();
  };

  const spokenParts = [
    task.title,
    task.byKeeper ? keeperTooltip : "",
    task.counts.total > 0 ? `${task.counts.total} 个 Worker` : "",
    task.counts.error > 0 ? `${task.counts.error} 个出错` : "",
    task.counts.needs > 0 ? `${task.counts.needs} 个待处理` : "",
    task.counts.working > 0 ? `${task.counts.working} 个工作中` : "",
    task.previewLine,
    relativeTime,
  ].filter(Boolean);

  const showSwipeAction = canFinish && Boolean(onFinish) && (swipedOpen || offset < -0.5);

  const rowBody: ReactNode = (
    <div
      data-task-row={task.id}
      data-swiped={swipedOpen ? "" : undefined}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      className="relative overflow-hidden touch-pan-y"
    >
      {showSwipeAction && onFinish ? (
        <div
          aria-hidden={!swipedOpen && dragOffset === null}
          className="absolute inset-y-0 right-0 flex w-20 items-stretch bg-ink"
        >
          <button
            type="button"
            tabIndex={swipedOpen ? 0 : -1}
            aria-label={`完成任务 ${task.title}`}
            onClick={() => {
              onSwipeOpenChange?.(false);
              onFinish();
            }}
            className="flex flex-1 cursor-pointer items-center justify-center text-sm font-medium text-on-ink outline-none active:bg-ink-pressed focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-on-ink/60"
          >
            完成
          </button>
        </div>
      ) : null}

      <div
        style={{ transform: offset !== 0 ? `translate3d(${offset}px, 0, 0)` : undefined }}
        className={cn(
          "relative bg-surface",
          dragOffset === null && "transition-transform duration-base ease-out",
        )}
      >
        <button
          type="button"
          onClick={handleRowClick}
          aria-label={spokenParts.join("，")}
          className={cn(
            "flex min-h-14 w-full cursor-pointer items-center gap-3 px-3 py-2 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            selected && "bg-selected",
            muted && "text-tertiary",
          )}
        >
        <StatusMark state={taskLeadMark(task.state)} leading pop={task.state === "needs"} />
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <span
              data-row-title=""
              className={cn(
                "min-w-0 truncate text-base font-medium",
                muted ? "text-tertiary" : "text-text",
              )}
            >
              {task.title}
            </span>
            {task.byKeeper ? (
              <Tooltip label={keeperTooltip}>
                <span className="inline-grid shrink-0 place-items-center text-tertiary">
                  <ProjectKeeperIcon aria-hidden className="size-3.5" />
                </span>
              </Tooltip>
            ) : null}
            {relativeTime ? (
              <span className="ml-auto shrink-0 text-xs text-tertiary tabular-nums">{relativeTime}</span>
            ) : null}
          </span>
          <span className="flex min-w-0 items-center gap-1.5 text-sm text-tertiary">
            <span className="inline-flex shrink-0 items-center gap-1">
              {badges.slice(0, 3).map((leader) => (
                <AgentCircle key={leader.id} agent={leader.agent} />
              ))}
            </span>
            {task.counts.total > 0 ? (
              <span
                aria-hidden
                className="inline-flex shrink-0 items-center gap-0.5 text-xs text-secondary tabular-nums"
              >
                <WorkerIcon className="size-3.5" />
                <span>{task.counts.total}</span>
              </span>
            ) : null}
            <CountPill state="error" count={task.counts.error} label={`${task.counts.error} 个出错`} />
            <CountPill state="needs" count={task.counts.needs} label={`${task.counts.needs} 个待处理`} />
            <CountPill state="working" count={task.counts.working} label={`${task.counts.working} 个工作中`} />
            {task.previewLine ? (
              <span className="min-w-0 flex-1 truncate text-xs text-tertiary">{task.previewLine}</span>
            ) : null}
          </span>
        </span>
      </button>
      </div>
    </div>
  );

  if (!canFinish || !onFinish) return rowBody;

  return (
    <ContextMenu trigger={rowBody}>
      <MenuItem onSelect={onOpen}>打开任务</MenuItem>
      <MenuItem icon={CompleteIcon} onSelect={onFinish}>
        完成任务
      </MenuItem>
    </ContextMenu>
  );
}
