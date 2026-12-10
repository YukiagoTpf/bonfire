import type { TaskCriterionView, TodoView, WorkflowStep } from "@/model/types";

import { cn } from "../cn";

export interface TaskRingProps {
  done: number;
  total: number;
  /** Active work uses ember stroke; idle/settled uses ink stroke (design-system 6). */
  active?: boolean;
  /** Outer SVG diameter in px. Default 24. */
  size?: number;
  /** Custom label next to the ring; defaults to `done/total`. */
  label?: string;
  /** Render only the SVG ring without adjacent text (adds `role="img"` + `aria-label`). */
  hideLabel?: boolean;
}

/** Compute `{ done, total, active }` from `SessionView.todos`. */
export function todosToProgress(todos: readonly TodoView[] | undefined): {
  done: number;
  total: number;
  active: boolean;
} {
  if (!todos || todos.length === 0) return { done: 0, total: 0, active: false };
  const done = todos.filter((t) => t.status === "done").length;
  const active = todos.some((t) => t.status === "in_progress");
  return { done, total: todos.length, active };
}

/** Compute `{ done, total, active }` from `WorkflowStep[]`. */
export function workflowToProgress(steps: readonly WorkflowStep[]): {
  done: number;
  total: number;
  active: boolean;
} {
  const done = steps.filter((s) => s.state === "done").length;
  const active = steps.some((s) => s.state === "running");
  return { done, total: steps.length, active };
}

/** Compute `{ done, total }` from `TaskView.acceptance.criteria`. */
export function taskCriteriaToProgress(criteria: readonly TaskCriterionView[]): {
  done: number;
  total: number;
} {
  return {
    done: criteria.filter((c) => c.met).length,
    total: criteria.length,
  };
}

/**
 * Compact circular task progress ring (design-system 6):
 * displays `done/total` beside an SVG ring whose arc turns ember while active.
 */
export function TaskRing({
  done,
  total,
  active = false,
  size = 24,
  label,
  hideLabel = false,
}: TaskRingProps) {
  const stroke = 2.2;
  const radius = (size - stroke) / 2;
  const circ = 2 * Math.PI * radius;
  const ratio = total > 0 ? Math.max(0, Math.min(1, done / total)) : 0;
  const offset = circ * (1 - ratio);
  const text = label ?? `${done}/${total}`;

  return (
    <span
      data-task-ring=""
      data-active={active ? "true" : "false"}
      role={hideLabel ? "img" : undefined}
      aria-label={hideLabel ? `进度 ${text}` : undefined}
      className="inline-flex shrink-0 items-center gap-1.5 text-sm font-medium text-text"
    >
      <svg
        width={size}
        height={size}
        viewBox={`0 0 ${size} ${size}`}
        aria-hidden="true"
        className="block shrink-0 -rotate-90"
      >
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          strokeWidth={stroke}
          className="stroke-border-strong"
        />
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          strokeWidth={stroke}
          strokeLinecap="round"
          strokeDasharray={circ.toFixed(2)}
          strokeDashoffset={offset.toFixed(2)}
          className={cn("motion-ring-arc", active ? "stroke-ember" : "stroke-ink")}
        />
      </svg>
      {!hideLabel ? <span className="tabular-nums">{text}</span> : null}
    </span>
  );
}
