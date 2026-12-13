import { useState } from "react";

import {
  effectiveBackgroundState,
  isBackgroundTaskRunning,
  partitionBackgroundTasks,
  sessionHasBackgroundTasks,
} from "@/model/backgroundTasks";
import { duration } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import type { BackgroundTaskView, SessionView } from "@/model/types";
import { cn } from "@/ui/cn";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import { IconButton } from "@/ui/IconButton";
import { BackgroundTaskIcon, MonitorTaskIcon, StopTaskIcon, WakeIcon, WorkflowIcon, type Icon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { SectionHeader } from "@/ui/SectionHeader";
import { Tooltip } from "@/ui/Tooltip";

export const TASK_WORD: Record<BackgroundTaskView["state"], string> = {
  running: "工作中",
  completed: "完成",
  failed: "出错",
  stopped: "已停止",
};

export const BACKGROUND_TASK_KIND: Record<BackgroundTaskView["kind"], { icon: Icon; label?: string }> = {
  shell: { icon: BackgroundTaskIcon },
  agent: { icon: BackgroundTaskIcon },
  monitor: { icon: MonitorTaskIcon },
  workflow: { icon: WorkflowIcon, label: "工作流" },
  schedule: { icon: WakeIcon, label: "定时任务" },
};

export function formatBackgroundTaskTitle(task: Pick<BackgroundTaskView, "kind" | "description">): string {
  const { label } = BACKGROUND_TASK_KIND[task.kind];
  return label ? `${label} · ${task.description}` : task.description;
}

export function useStopBackgroundTask(sessionId: string, onError?: (message: string) => void) {
  const transport = useTransport();
  const [stopping, setStopping] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const stop = async (id: string) => {
    setStopping(id);
    setError(null);
    try {
      await transport.stopTask(sessionId, id);
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      if (onError) onError(message);
      else setError(message);
    } finally {
      setStopping(null);
    }
  };

  return { stopping, error, clearError: () => setError(null), stop };
}

export function BackgroundTaskStatusLabel({
  task,
  state,
  now,
}: {
  task: BackgroundTaskView;
  state: BackgroundTaskView["state"];
  now: number;
}) {
  if (state === "running") {
    return (
      <>
        {TASK_WORD.running}
        {task.startedAt > 0 ? (
          <>
            {" · "}
            <Elapsed since={task.startedAt} now={now} every="minute" format={duration} />
          </>
        ) : null}
      </>
    );
  }
  const hasDuration = Boolean(task.endedAt && task.startedAt > 0 && task.endedAt >= task.startedAt);
  return <>{hasDuration ? `${TASK_WORD[state]} · ${duration((task.endedAt ?? 0) - task.startedAt)}` : TASK_WORD[state]}</>;
}

export function BackgroundTaskStopButton({
  task,
  stopping,
  onStop,
}: {
  task: BackgroundTaskView;
  stopping: string | null;
  onStop: (id: string) => void;
}) {
  const title = formatBackgroundTaskTitle(task);
  return (
    <span className="shrink-0 opacity-0 transition-opacity duration-fast group-hover/bg:opacity-100 group-focus-within/bg:opacity-100 pointer-coarse:opacity-100">
      <IconButton
        icon={StopTaskIcon}
        variant="ghost"
        shape="round"
        label={`停止 ${title}`}
        size="sm"
        busy={stopping === task.id}
        onClick={() => onStop(task.id)}
      />
    </span>
  );
}

/** Shared list body for background tasks used in Layout H Sheet and Layout I Inspector. */
export function BackgroundTaskList({
  session,
  tasks,
  pxClass = "px-4",
  onError,
}: {
  session: SessionView;
  tasks: BackgroundTaskView[];
  pxClass?: "px-2" | "px-4";
  onError?: (message: string) => void;
}) {
  const hub = useHub();
  const { stopping, error, clearError, stop } = useStopBackgroundTask(session.id, onError);
  const { running, finished, hiddenFinishedCount } = partitionBackgroundTasks(session, tasks);
  const ordered = [...running, ...finished];

  return (
    <div className="flex flex-col gap-1">
      {error ? (
        <div className={pxClass}>
          <Notice tone="error" onDismiss={clearError}>
            {error}
          </Notice>
        </div>
      ) : null}
      <ul className={cn("flex flex-col gap-0.5", pxClass === "px-4" ? "px-2" : "px-0")}>
        {ordered.map((task) => {
          const { icon: TaskIcon } = BACKGROUND_TASK_KIND[task.kind];
          const title = formatBackgroundTaskTitle(task);
          const displayState = effectiveBackgroundState(session, task);
          const canStop = isBackgroundTaskRunning(session, task) && session.caps.stopSingleTask;
          return (
            <li key={task.id} className="group/bg flex items-start gap-2 rounded-md px-2 py-1.5 transition-colors duration-fast hover:bg-hover">
              <span className="flex h-5 shrink-0 items-center">
                <TaskIcon aria-hidden className="size-3.5 text-tertiary" />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <Tooltip label={title}>
                    <span className="min-w-0 flex-1 truncate text-sm text-text select-text">{title}</span>
                  </Tooltip>
                  <span className={cn("shrink-0 text-xs tabular-nums", displayState === "failed" ? "text-danger" : "text-secondary")}>
                    <BackgroundTaskStatusLabel task={task} state={displayState} now={hub.now} />
                  </span>
                  {canStop ? <BackgroundTaskStopButton task={task} stopping={stopping} onStop={stop} /> : null}
                </div>
                {task.summary ? (
                  <Tooltip label={task.summary}>
                    <p className="mt-0.5 truncate text-xs text-secondary select-text">{task.summary}</p>
                  </Tooltip>
                ) : null}
              </div>
            </li>
          );
        })}
      </ul>
      {hiddenFinishedCount > 0 ? (
        <p className={cn("pt-1 pb-2 text-xs text-tertiary tabular-nums", pxClass)}>
          {`还有 ${hiddenFinishedCount} 个更早的没列出`}
        </p>
      ) : null}
    </div>
  );
}

/** Titled section rendered inside the Layout H inspector Sheet. */
export function BackgroundTaskHistory({
  session,
  tasks,
  inset = false,
  onError,
}: {
  session: SessionView;
  tasks: BackgroundTaskView[];
  inset?: boolean;
  onError?: (message: string) => void;
}) {
  if (!sessionHasBackgroundTasks(session, tasks)) return null;
  return (
    <section aria-label="后台任务" className="flex flex-col gap-1.5">
      <SectionHeader title="后台任务" count={tasks.length} inset={inset} />
      <BackgroundTaskList session={session} tasks={tasks} pxClass={inset ? "px-2" : "px-4"} onError={onError} />
    </section>
  );
}

/** Collapsible docked bottom part inside Layout I inspector (collapsed by default, max 45% height). */
export function DockedBackgroundTasks({
  session,
  onError,
}: {
  session: SessionView;
  onError?: (message: string) => void;
}) {
  const hub = useHub();
  const [open, setOpen] = useState(false);
  const tasks = hub.details[session.id]?.background ?? [];
  if (!sessionHasBackgroundTasks(session, tasks)) return null;

  return (
    <section aria-label="后台任务" className="flex max-h-9/20 shrink-0 flex-col border-t border-border bg-surface-sunken">
      <Disclosure
        look="dock"
        open={open}
        onOpenChange={setOpen}
        summary={
          <span className="min-w-0 flex-1 truncate text-xs font-medium text-secondary tabular-nums">
            {`后台任务 · ${tasks.length}`}
          </span>
        }
      >
        <ScrollArea
          aria-label="后台任务列表"
          className="min-h-0 flex-initial"
          viewportClassName="*:min-w-0! *:w-full"
          edgeFade
          fadeFrom="sunken"
        >
          <div className="pb-2">
            <BackgroundTaskList session={session} tasks={tasks} pxClass="px-4" onError={onError} />
          </div>
        </ScrollArea>
      </Disclosure>
    </section>
  );
}
