import { ago } from "@/model/format";
import { Rhythm, StatusMark, type StatusMarkState } from "@/ui/agent";
import { AgentMark } from "@/ui/Avatar";
import { ProjectKeeperIcon, WorkerIcon } from "@/ui/icons";
import { Tooltip } from "@/ui/Tooltip";

import { desktopAgentLabel } from "./DesktopStartControls";
import type { DesktopTaskItem, DesktopTaskState } from "./taskModel";

function taskStateToMark(state: DesktopTaskState): StatusMarkState {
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
    case "idle":
      return "idle";
  }
}

/**
 * Welcome page task card (layout.md 13.4, design-system 4.2, multiplatform 4.1):
 * - Row 1: status mark, title, Shield when started by project Keeper, relative time.
 * - Row 2: Leader agent marks, open Worker count + status marks (error > needs > working), Rhythm strip.
 * - Row 3: preview line (pending/error/live step, or excerpt of latest Leader reply).
 */
export function TaskCard({
  task,
  now,
  onOpen,
}: {
  task: DesktopTaskItem;
  now: number;
  onOpen: (taskId: string) => void;
}) {
  const openWorkerCount = task.counts.total - task.counts.done;
  const relTime = task.lastActivityAt > 0 ? ago(task.lastActivityAt, now) : "";

  return (
    <button
      type="button"
      data-task-card={task.id}
      onClick={() => onOpen(task.id)}
      className="flex w-full cursor-pointer flex-col gap-2 rounded-lg border-hairline border-border bg-surface p-3 text-left outline-none transition-colors duration-fast hover:border-border-strong hover:bg-surface-raised focus-visible:ring-2 focus-visible:ring-focus/45"
    >
      <span className="flex w-full items-center gap-2">
        <StatusMark state={taskStateToMark(task.state)} leading />
        <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{task.title}</span>
        {task.byKeeper ? (
          <Tooltip label={`${task.keeperName ?? `${task.projectName} Keeper`} 开的`}>
            <span data-task-keeper="" className="inline-flex shrink-0 items-center text-tertiary">
              <ProjectKeeperIcon aria-hidden className="size-3.5" />
            </span>
          </Tooltip>
        ) : null}
        {relTime ? (
          <span className="shrink-0 text-xs text-tertiary tabular-nums">{relTime}</span>
        ) : null}
      </span>

      <span className="flex w-full items-center gap-2">
        <span className="flex shrink-0 items-center gap-1">
          {task.leaders.map((leader) => (
            <Tooltip key={leader.id} label={desktopAgentLabel(leader.agent)}>
              <span className="inline-flex items-center">
                <AgentMark agent={leader.agent} />
              </span>
            </Tooltip>
          ))}
        </span>

        {openWorkerCount > 0 ? (
          <span className="flex shrink-0 items-center gap-2">
            <Tooltip label={`${openWorkerCount} 个 Worker`}>
              <span className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums">
                <WorkerIcon aria-hidden className="size-3.5 text-tertiary" />
                {openWorkerCount}
              </span>
            </Tooltip>
            {task.counts.error > 0 ? (
              <Tooltip label={`${task.counts.error} 个出错`}>
                <span className="inline-flex items-center gap-1 text-xs text-danger tabular-nums">
                  <StatusMark state="error" slot={false} />
                  {task.counts.error}
                </span>
              </Tooltip>
            ) : null}
            {task.counts.needs > 0 ? (
              <Tooltip label={`${task.counts.needs} 个待批准`}>
                <span className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums">
                  <StatusMark state="needs" slot={false} />
                  {task.counts.needs}
                </span>
              </Tooltip>
            ) : null}
            {task.counts.working > 0 ? (
              <Tooltip label={`${task.counts.working} 个工作中`}>
                <span className="inline-flex items-center gap-1 text-xs text-secondary tabular-nums">
                  <StatusMark state="working" slot={false} />
                  {task.counts.working}
                </span>
              </Tooltip>
            ) : null}
          </span>
        ) : null}

        <span className="flex-1" />
        {task.beats.length > 0 ? <Rhythm size="sm" hideCaption plain bars={task.beats} /> : null}
      </span>

      {task.previewLine ? (
        <span className="block w-full truncate text-sm text-secondary">{task.previewLine}</span>
      ) : null}
    </button>
  );
}
