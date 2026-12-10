/**
 * Step-by-step agent task checklist with progress ring (design-system 6).
 *
 * 24 px numbered spinning step ring and expandable sub-step rail adapted from
 * beautifului (https://github.com/TurboKach/ai-native-react-components,
 * components/task-rows.tsx; MIT License, Copyright (c) 2026 Turbo) and affectui
 * (https://github.com/flohoeller/affectui, components/progress-tracker-clean.tsx;
 * MIT License, Copyright (c) 2026 Florian Höller (adfects)).
 */
import { useState } from "react";

import type { TodoView, WorkflowStep } from "@/model/types";

import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { AlertIcon, DoneIcon, ForwardIcon } from "../icons";
import { FoldSection } from "./FoldPanel";
import { TaskRing } from "./TaskRing";

export type TaskStepStatus = "done" | "running" | "pending" | "error";

export interface TaskListDetail {
  label: string;
  meta?: string;
}

export interface TaskListItem {
  id?: string;
  step?: number;
  label: string;
  status: TaskStepStatus;
  meta?: string;
  defaultOpen?: boolean;
  details?: readonly TaskListDetail[];
}

export interface TaskListProps {
  /** Header title, defaults to 「任务清单」. */
  title?: string;
  items: readonly TaskListItem[];
  /** Override active state on the header TaskRing (defaults to true when any item is running). */
  active?: boolean;
  /** Accessible label for the enclosing section. */
  ariaLabel?: string;
  /** Omit the outer Tray wrapper when already nested inside a card/panel. */
  bare?: boolean;
}

const STEP_SR_WORD: Record<TaskStepStatus, string> = {
  done: "已完成",
  running: "进行中",
  pending: "待执行",
  error: "失败",
};

/** Map `SessionView.todos` to `TaskListItem[]`. */
export function todosToTaskItems(todos: readonly TodoView[]): TaskListItem[] {
  return todos.map((todo, i) => ({
    id: todo.id ?? `todo-${i + 1}`,
    step: i + 1,
    label: todo.text,
    status: todo.status === "in_progress" ? "running" : todo.status,
    meta: todo.status === "done" ? "已完成" : todo.status === "in_progress" ? "进行中" : undefined,
  }));
}

/** Map `WorkflowStep[]` to `TaskListItem[]`. */
export function workflowStepsToTaskItems(steps: readonly WorkflowStep[]): TaskListItem[] {
  return steps.map((step, i) => ({
    id: `${i + 1}:${step.label}`,
    step: i + 1,
    label: step.label,
    status: step.state === "failed" ? "error" : step.state,
  }));
}

const RING_CIRC = 2 * Math.PI * 10.5;
const RING_DASH = `${(RING_CIRC * 0.28).toFixed(2)} ${(RING_CIRC * 0.72).toFixed(2)}`;

function StepBadge({ status, step }: { status: TaskStepStatus; step: number }) {
  if (status === "done") {
    return (
      <span className="inline-grid size-6 shrink-0 place-items-center">
        <span className="inline-grid size-5.5 place-items-center rounded-full bg-ink text-on-ink">
          <DoneIcon aria-hidden className="size-3.5" />
        </span>
      </span>
    );
  }
  if (status === "running") {
    return (
      <span className="relative inline-grid size-6 shrink-0 place-items-center">
        <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true" className="absolute inset-0">
          <circle cx="12" cy="12" r="10.5" fill="none" strokeWidth="1.75" className="stroke-border-strong" />
          <circle
            cx="12"
            cy="12"
            r="10.5"
            fill="none"
            strokeWidth="2"
            strokeLinecap="round"
            strokeDasharray={RING_DASH}
            className="stroke-ember motion-context-spin"
          />
          <circle
            cx="12"
            cy="12"
            r="10.5"
            fill="none"
            strokeWidth="1.75"
            strokeDasharray="3 3"
            className="hidden stroke-ember motion-reduce:block in-[[data-motion-reduce=true]]:block"
          />
        </svg>
        <span className="relative text-xs font-medium text-text tabular-nums">{step}</span>
      </span>
    );
  }
  if (status === "error") {
    return (
      <span className="inline-grid size-6 shrink-0 place-items-center">
        <AlertIcon aria-hidden className="size-4 text-danger" />
      </span>
    );
  }
  return (
    <span className="relative inline-grid size-6 shrink-0 place-items-center">
      <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true" className="absolute inset-0">
        <circle cx="12" cy="12" r="10.5" fill="none" strokeWidth="1.5" className="stroke-border-strong" />
      </svg>
      <span className="relative text-xs font-medium text-tertiary tabular-nums">{step}</span>
    </span>
  );
}

function TaskRow({
  item,
  stepNum,
  isLast,
}: {
  item: TaskListItem;
  stepNum: number;
  isLast: boolean;
}) {
  const hasDetails = Boolean(item.details && item.details.length > 0);
  const [open, setOpen] = useState(Boolean(item.defaultOpen) && hasDetails);

  const inner = (
    <>
      <StepBadge status={item.status} step={stepNum} />
      <span
        className={cn(
          "min-w-0 flex-1 break-words text-sm font-medium",
          item.status === "done" ? "text-secondary" : "text-text",
        )}
      >
        {item.label}
      </span>
      <span className="sr-only">{STEP_SR_WORD[item.status]}</span>
      {item.meta ? (
        <span
          className={cn(
            "shrink-0 text-xs tabular-nums",
            item.status === "error" ? "text-danger" : "text-tertiary",
          )}
        >
          {item.meta}
        </span>
      ) : null}
      {hasDetails ? (
        <ForwardIcon
          aria-hidden
          className={cn(
            "size-3.5 shrink-0 text-tertiary transition-transform duration-fast ease-out",
            open && "rotate-90",
          )}
        />
      ) : null}
    </>
  );

  const rowClass =
    "flex min-h-ctl-row w-full min-w-0 items-center gap-2 px-3 py-1.5 text-left transition-colors duration-fast ease-out";

  if (!hasDetails || !item.details) {
    return (
      <li
        data-task-status={item.status}
        className={cn(!isLast && "border-b-hairline border-border")}
      >
        <div className={rowClass}>{inner}</div>
      </li>
    );
  }

  return (
    <li
      data-task-status={item.status}
      className={cn(!isLast && "border-b-hairline border-border")}
    >
      <FoldSection
        open={open}
        onOpenChange={setOpen}
        trigger={
          <button
            type="button"
            className={cn(
              rowClass,
              "cursor-pointer outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            )}
          >
            {inner}
          </button>
        }
      >
        <div className="grid grid-cols-[1.5rem_minmax(0,1fr)] gap-2 px-3 pb-2">
          <span aria-hidden className="mx-auto w-px bg-border" />
          <div className="flex flex-col gap-1 text-xs text-secondary">
            {item.details.map((detail, idx) => (
              <div
                // oxlint-disable-next-line react/no-array-index-key -- sub-step lines may repeat
                key={`${idx}:${detail.label}`}
                className="flex min-w-0 items-center justify-between gap-2"
              >
                <span className="min-w-0 break-words">{detail.label}</span>
                {detail.meta ? (
                  <span className="shrink-0 text-tertiary tabular-nums">{detail.meta}</span>
                ) : null}
              </div>
            ))}
          </div>
        </div>
      </FoldSection>
    </li>
  );
}

/**
 * Step checklist with header TaskRing (design-system 6):
 * running step shows an ember spinning numbered ring (static dashed under
 * reduced motion); completed steps use ink checks without strike-through;
 * step labels wrap rather than truncating.
 */
export function TaskList({
  title = "任务清单",
  items,
  active,
  ariaLabel,
  bare = false,
}: TaskListProps) {
  const doneCount = items.filter((it) => it.status === "done").length;
  const anyRunning = items.some((it) => it.status === "running");

  const card = (
    <Card padding="none">
      <section aria-label={ariaLabel ?? title}>
        <header className="flex items-center justify-between gap-2 border-b-hairline border-border px-3 py-2">
          <h3 className="min-w-0 flex-1 truncate text-sm font-medium text-text">{title}</h3>
          <TaskRing done={doneCount} total={items.length} active={active ?? anyRunning} size={22} />
        </header>
        <ol className="flex flex-col">
          {items.map((item, idx) => (
            <TaskRow
              key={item.id ?? `${item.step ?? idx + 1}:${item.label}`}
              item={item}
              stepNum={item.step ?? idx + 1}
              isLast={idx === items.length - 1}
            />
          ))}
        </ol>
      </section>
    </Card>
  );

  return (
    <div data-task-list="" className="min-w-0">
      {bare ? card : <Tray>{card}</Tray>}
    </div>
  );
}
