import type { BackgroundTaskView, SessionView } from "./types";

export const MAX_HISTORY_FINISHED = 20;

/** A session that is not running counts as 0 running tasks. */
export function isBackgroundTaskRunning(
  session: Pick<SessionView, "ended">,
  task: Pick<BackgroundTaskView, "state">,
): boolean {
  return !session.ended && task.state === "running";
}

export function effectiveBackgroundState(
  session: Pick<SessionView, "ended">,
  task: Pick<BackgroundTaskView, "state">,
): BackgroundTaskView["state"] {
  return session.ended && task.state === "running" ? "stopped" : task.state;
}

export function runningBackgroundCount(
  session: Pick<SessionView, "ended" | "caps">,
  tasks: readonly BackgroundTaskView[],
): number {
  if (!session.caps.backgroundTasks) return 0;
  let count = 0;
  for (const task of tasks) {
    if (isBackgroundTaskRunning(session, task)) count += 1;
  }
  return count;
}

export function sessionHasBackgroundTasks(
  session: Pick<SessionView, "caps">,
  tasks: readonly BackgroundTaskView[],
): boolean {
  return Boolean(session.caps.backgroundTasks && tasks.length > 0);
}

export interface PartitionedBackgroundTasks {
  running: BackgroundTaskView[];
  finished: BackgroundTaskView[];
  hiddenFinishedCount: number;
}

/** Running tasks first, then up to `maxFinished` finished tasks most recent first. */
export function partitionBackgroundTasks(
  session: Pick<SessionView, "ended">,
  tasks: readonly BackgroundTaskView[],
  maxFinished = MAX_HISTORY_FINISHED,
): PartitionedBackgroundTasks {
  const running: BackgroundTaskView[] = [];
  const finishedAll: BackgroundTaskView[] = [];
  for (const task of tasks) {
    if (isBackgroundTaskRunning(session, task)) running.push(task);
    else finishedAll.push(task);
  }
  finishedAll.sort((a, b) => (b.endedAt ?? b.startedAt) - (a.endedAt ?? a.startedAt));
  const finished = finishedAll.slice(0, maxFinished);
  return {
    running,
    finished,
    hiddenFinishedCount: Math.max(0, finishedAll.length - finished.length),
  };
}
