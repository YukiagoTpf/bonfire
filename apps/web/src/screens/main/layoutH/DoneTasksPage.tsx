import { ago } from "@/model/format";
import { sessionById } from "@/model/selectors";
import type { TaskEntry } from "@/model/tasks";
import type { AgentKind, HubSnapshot } from "@/model/types";
import { BackButton } from "@/ui/BackButton";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { CompleteIcon } from "@/ui/icons";

import { AgentCircle } from "./SwipeableTaskRow";
import "./safeArea.css";
import { useScrollEdgeKey } from "./useScrollEdge";

/**
 * Pushed page showing finished tasks under a project (docs/layout.md 14.1: 「已完成 N」).
 */
export function DoneTasksPage({
  hub,
  machineName,
  projectName,
  tasks,
  backLabel = "首页",
  onBack,
  onOpenTask,
}: {
  hub: HubSnapshot;
  machineName: string;
  projectName: string;
  tasks: readonly TaskEntry[];
  backLabel?: string;
  onBack: () => void;
  onOpenTask: (task: TaskEntry) => void;
}) {
  const { edge, onScrollCapture } = useScrollEdgeKey(`done:${machineName}:${projectName}`);
  return (
    <div data-done-tasks-page="" className="flex h-full min-h-0 flex-col bg-tray">
      <header
        data-safe-top=""
        className={cn(
          "shrink-0 border-b bg-tray transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="flex h-14 items-center gap-2 px-2">
          <BackButton label={backLabel} ariaLabel={`回到${backLabel}`} onClick={onBack} />
          <div className="flex min-w-0 flex-1 flex-col">
            <h1 className="truncate text-base font-medium text-text">已完成</h1>
            <p className="truncate text-xs text-tertiary">
              {machineName ? `${machineName} · ${projectName}` : projectName}
            </p>
          </div>
        </div>
      </header>
      <div
        onScrollCapture={onScrollCapture}
        data-safe-bottom=""
        className="min-h-0 flex-1 overflow-y-auto px-3 pt-2 pb-8"
      >
        <div className="mx-auto flex max-w-chat flex-col gap-3">
          {tasks.length === 0 ? (
            <p className="px-2 py-8 text-center text-sm text-secondary">没有已完成的任务</p>
          ) : (
            <Card padding="none">
              <ul aria-label="已完成的任务" className="flex flex-col divide-y divide-border">
                {tasks.map((task) => {
                  const leaders = task.allLeaderIds
                    .map((id) => ({ id, agent: sessionById(hub, id)?.agent }))
                    .filter((item): item is { id: string; agent: AgentKind } => Boolean(item.agent));
                  const time = task.lastActivityAt > 0 ? ago(task.lastActivityAt, hub.now) : "";
                  return (
                    <li key={task.id} data-done-task-row={task.id}>
                      <button
                        type="button"
                        onClick={() => onOpenTask(task)}
                        className="flex min-h-14 w-full cursor-pointer items-center gap-3 px-3 py-2 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                      >
                        <CompleteIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
                        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <span className="flex min-w-0 items-center gap-2">
                            <span data-row-title="" className="min-w-0 flex-1 truncate text-base font-medium text-secondary">
                              {task.title}
                            </span>
                            {time ? (
                              <span className="shrink-0 text-xs text-tertiary tabular-nums">{time}</span>
                            ) : null}
                          </span>
                          <span className="flex min-w-0 items-center gap-1.5 text-xs text-tertiary">
                            {leaders.slice(0, 3).map((leader) => (
                              <AgentCircle key={leader.id} agent={leader.agent} size="xs" />
                            ))}
                            {task.previewLine ? <span className="min-w-0 flex-1 truncate">{task.previewLine}</span> : null}
                          </span>
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </Card>
          )}
        </div>
      </div>
    </div>
  );
}
