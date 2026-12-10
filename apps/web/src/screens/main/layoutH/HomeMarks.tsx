import type { HomeMark, NeedKind } from "@/model/home";
import { cn } from "@/ui/cn";
import { AlertIcon } from "@/ui/icons";
import { StatusDot } from "@/ui/StatusDot";

/**
 * Leading 16 px mark for a 「需要你」 row (design-system 3.5, 4.2).
 * TODO(s6-agent-ui): replace with StatusMark from @/ui/agent once wt/s6-agent-ui lands.
 */
export function NeedMark({ kind }: { kind: NeedKind }) {
  if (kind === "error") {
    return (
      <span aria-hidden data-mark="error" className="inline-flex size-4 shrink-0 items-center justify-center text-danger">
        <AlertIcon className="size-3.5" />
      </span>
    );
  }
  return (
    <span aria-hidden data-mark="needs" className="inline-flex size-4 shrink-0 items-center justify-center">
      <span className="motion-pop size-2.5 rounded-full border-2 border-waiting" />
    </span>
  );
}

/**
 * Machine online/offline mark in section headers (design-system 4.2).
 * Online = filled ink dot; offline = hollow tertiary ring.
 * TODO(s6-agent-ui): replace with StatusMark from @/ui/agent once wt/s6-agent-ui lands.
 */
export function MachineOnlineMark({ online }: { online: boolean }) {
  return (
    <span
      aria-hidden
      data-machine-mark={online ? "online" : "offline"}
      className={cn(
        "inline-block size-2 shrink-0 rounded-full",
        online ? "bg-ink" : "border-2 border-tertiary",
      )}
    />
  );
}

/**
 * Rollup status mark on a project row (design-system 4.2, 4.3).
 * Uses secondary text + hollow ring for waiting counts (never a second red badge).
 * TODO(s6-agent-ui): replace with StatusMark from @/ui/agent once wt/s6-agent-ui lands.
 */
export function ProjectRollupMark({ mark, waitingCount = 0 }: { mark: HomeMark; waitingCount?: number }) {
  if (mark === "error") {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums">
        <AlertIcon aria-hidden className="size-3.5 text-danger" />
        {waitingCount > 0 ? <span>{`${waitingCount} 等你`}</span> : null}
      </span>
    );
  }
  if (mark === "needs") {
    return (
      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums">
        <span aria-hidden className="motion-pop inline-block size-2.5 rounded-full border-2 border-waiting" />
        {waitingCount > 0 ? <span>{`${waitingCount} 等你`}</span> : null}
      </span>
    );
  }
  if (mark === "working") {
    return <StatusDot tone="working" />;
  }
  if (mark === "unread") {
    return <StatusDot tone="new" />;
  }
  return null;
}

const RING_RADIUS = 7;
const RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS;

/**
 * Compact task progress ring (`3/5`) on project rows (design-system 6, 7.1).
 * TODO(s6-agent-ui): replace with TaskRing from @/ui/agent once wt/s6-agent-ui lands.
 */
export function InlineTaskRing({ done, total, active }: { done: number; total: number; active: boolean }) {
  if (total <= 0) return null;
  const clamped = Math.max(0, Math.min(done, total));
  const offset = RING_CIRCUMFERENCE * (1 - clamped / total);
  return (
    <span
      data-task-ring={`${clamped}/${total}`}
      className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums"
    >
      <svg aria-hidden viewBox="0 0 20 20" className="size-4 shrink-0">
        <circle cx="10" cy="10" r={RING_RADIUS} fill="none" strokeWidth="2.2" className="stroke-border-strong" />
        <circle
          cx="10"
          cy="10"
          r={RING_RADIUS}
          fill="none"
          strokeWidth="2.2"
          strokeLinecap="round"
          strokeDasharray={RING_CIRCUMFERENCE}
          strokeDashoffset={offset}
          transform="rotate(-90 10 10)"
          className={active ? "stroke-working" : "stroke-ink"}
        />
      </svg>
      <span>{`${clamped}/${total}`}</span>
    </span>
  );
}
