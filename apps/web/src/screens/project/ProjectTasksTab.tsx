import { useState } from "react";

import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { sessionById } from "@/model/selectors";
import type { ProjectView, SessionView, TaskView } from "@/model/types";
import { TASK_STATE_WORD } from "@/model/words";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Disclosure } from "@/ui/Disclosure";
import { EmptyState } from "@/ui/EmptyState";
import { AlertIcon, DoneIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Reveal } from "@/ui/Reveal";
import { StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";
import { TruncatedPath, TruncatedText } from "@/ui/TruncatedText";
import { copyIconProps, useCopy } from "@/ui/useCopy";

import { nameOf } from "../main/layoutH/names";
import { asks as asksUser } from "../main/layoutI/model";
import { MediaBlock } from "../session/MediaBlock";
import { ledgerTime, partitionTasks, taskAcceptanceSummary } from "./projectState";

/**
 * Project tasks tab (任务, docs/layout.md §12.7):
 * - Reads `hub.tasks` filtered by `projectId` (live via FleetUpdate).
 * - Active tasks ordered waiting -> review -> working -> planning; done/failed
 *   folded at bottom under 「已完成 N 个」 (max 2 nesting levels, 7.6).
 * - Expands in place to Leader link, dir (when different from project primary),
 *   read-only criteria, tools, and evidence via MediaBlock/Lightbox (with neutral
 *   「未看」 tag, never a red dot, 4.3).
 */
export function ProjectTasksTab({
  project,
  highlightTaskId,
  onOpenSession,
  onDispatch,
}: {
  project: ProjectView;
  highlightTaskId?: string;
  onOpenSession: (sessionId: string) => void;
  onDispatch?: () => void;
}) {
  const hub = useHub();
  const canWrite = hub.hub.role === "owner" || hub.hub.role === "limited";
  const all = hub.tasks.filter((t) => t.projectId === project.id);
  const { active, ended } = partitionTasks(all);
  const primaryDir = project.dirs[0] ?? "";

  const [expandedId, setExpandedId] = useState<string | null>(highlightTaskId ?? null);
  const [lastHighlight, setLastHighlight] = useState(highlightTaskId);
  if (highlightTaskId !== lastHighlight) {
    setLastHighlight(highlightTaskId);
    if (highlightTaskId) setExpandedId(highlightTaskId);
  }

  if (all.length === 0) {
    return (
      <EmptyState
        title="还没有任务"
        detail={`给 ${NAMES.keeper(project.name)} 安排任务时，它开的每个 Leader 都会在这里记成一个任务。`}
        action={
          hub.hub.caps.teams && canWrite && onDispatch ? (
            <Button variant="secondary" size="sm" onClick={onDispatch}>
              {`交给 ${NAMES.keeper(project.name)}`}
            </Button>
          ) : undefined
        }
      />
    );
  }

  return (
    <div className="flex flex-col gap-3">
      {active.length > 0 ? (
        <Card padding="none">
          <ul aria-label="进行中的任务" className="divide-y divide-border">
            {active.map((task) => (
              <li key={task.id}>
                <TaskRow
                  task={task}
                  primaryDir={primaryDir}
                  expanded={expandedId === task.id}
                  onToggle={() => setExpandedId((cur) => (cur === task.id ? null : task.id))}
                  onOpenSession={onOpenSession}
                />
              </li>
            ))}
          </ul>
        </Card>
      ) : null}

      {ended.length > 0 ? (
        <Disclosure
          defaultOpen={Boolean(highlightTaskId && ended.some((t) => t.id === highlightTaskId))}
          summary={<span>{`已完成 ${ended.length} 个`}</span>}
        >
          <Card padding="none">
            <ul aria-label="已结束的任务" className="divide-y divide-border">
              {ended.map((task) => (
                <li key={task.id}>
                  <TaskRow
                    task={task}
                    primaryDir={primaryDir}
                    expanded={expandedId === task.id}
                    onToggle={() => setExpandedId((cur) => (cur === task.id ? null : task.id))}
                    onOpenSession={onOpenSession}
                  />
                </li>
              ))}
            </ul>
          </Card>
        </Disclosure>
      ) : null}
    </div>
  );
}

function TaskStateBadge({ task }: { task: TaskView }) {
  const hub = useHub();
  const leader = sessionById(hub, task.leaderSessionId);
  const label = TASK_STATE_WORD[task.state];

  switch (task.state) {
    case "working":
      return (
        <Badge tone="warning">
          <span className="inline-flex items-center gap-1.5">
            <StatusDot tone="working" />
            <span>{label}</span>
          </span>
        </Badge>
      );
    case "waiting": {
      // Red dot ONLY when the linked Leader currently asks the user (docs/layout.md §12.7, 4.3).
      const leaderAsking = Boolean(leader && asksUser(hub, leader));
      return leaderAsking ? (
        <Badge tone="danger">
          <span className="inline-flex items-center gap-1.5">
            <StatusDot tone="waiting" />
            <span>{label}</span>
          </span>
        </Badge>
      ) : (
        <Badge tone="neutral">{label}</Badge>
      );
    }
    case "review":
      return <Badge tone="neutral">{label}</Badge>;
    case "done":
      return (
        <Badge tone="success">
          <span className="inline-flex items-center gap-1">
            <DoneIcon aria-hidden className="size-3.5 shrink-0" />
            <span>{label}</span>
          </span>
        </Badge>
      );
    case "failed":
      return (
        <Badge tone="danger">
          <span className="inline-flex items-center gap-1">
            <AlertIcon aria-hidden className="size-3.5 shrink-0" />
            <span>{label}</span>
          </span>
        </Badge>
      );
    case "interrupted":
      return (
        <Badge tone="warning">
          <span className="inline-flex items-center gap-1">
            <AlertIcon aria-hidden className="size-3.5 shrink-0" />
            <span>{label}</span>
          </span>
        </Badge>
      );
    case "planning":
      return <Badge tone="neutral">{label}</Badge>;
  }
}

function TaskRow({
  task,
  primaryDir,
  expanded,
  onToggle,
  onOpenSession,
}: {
  task: TaskView;
  primaryDir: string;
  expanded: boolean;
  onToggle: () => void;
  onOpenSession: (sessionId: string) => void;
}) {
  const hub = useHub();
  const { state, copy } = useCopy();
  const leader = sessionById(hub, task.leaderSessionId);
  const summary = taskAcceptanceSummary(task);
  const showDir = Boolean(task.dir && task.dir !== primaryDir);

  return (
    <div data-task={task.id} className="flex flex-col">
      <button
        type="button"
        aria-expanded={expanded}
        onClick={onToggle}
        className="flex min-h-ctl-row w-full cursor-pointer flex-col gap-1 px-4 py-3 text-left outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
      >
        <span className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5">
          <TaskStateBadge task={task} />
          <span className="shrink-0 text-xs text-secondary tabular-nums">{ledgerTime(task.updatedAt, hub.now)}</span>
        </span>
        <span className="line-clamp-2 text-base text-text">{task.goal}</span>
        {summary ? <span className="text-xs text-secondary tabular-nums">{summary}</span> : null}
      </button>

      <Reveal open={expanded}>
        <div className="flex flex-col gap-3 border-t border-border px-4 py-3">
          {leader ? (
            <TaskLeaderButton leader={leader} onOpenSession={onOpenSession} />
          ) : task.leaderSessionId ? (
            <TruncatedPath as="p" tone="secondary" size="xs">
              {`Leader：${task.leaderSessionId}`}
            </TruncatedPath>
          ) : null}

          {showDir ? (
            <div className="flex min-w-0 items-center gap-1.5">
              <TruncatedPath as="code" tone="secondary" size="xs" className="min-w-0 flex-1">
                {task.dir}
              </TruncatedPath>
              <IconButton
                {...copyIconProps(state, "复制任务目录", "已复制任务目录")}
                size="sm"
                onClick={() => void copy(task.dir, "已复制任务目录")}
              />
            </div>
          ) : null}

          {task.acceptance.criteria.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              <p className="text-xs text-secondary">验收标准</p>
              <ul aria-label="验收标准" className="flex flex-col gap-1.5">
                {task.acceptance.criteria.map((c) => (
                  <li key={c.text} className="flex items-start gap-2 text-sm">
                    {c.met ? (
                      <DoneIcon aria-label="已满足" className="mt-0.5 size-4 shrink-0 text-new-text" />
                    ) : (
                      <span aria-label="未满足" className="mt-1.5 size-2.5 shrink-0 rounded-full border border-border-strong" />
                    )}
                    <span className={c.met ? "text-text" : "text-secondary"}>{c.text}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          {task.acceptance.tools.length > 0 ? (
            <p className="text-xs text-secondary">{`验证工具：${task.acceptance.tools.join(" · ")}`}</p>
          ) : null}

          {task.acceptance.evidence.length > 0 ? (
            <div className="flex flex-col gap-2">
              <p className="text-xs text-secondary">证据</p>
              <ul aria-label="证据" className="flex flex-col gap-2">
                {task.acceptance.evidence.map((ev) => (
                  <li key={`${ev.blobId}-${ev.note}`} className="flex flex-col gap-1.5 rounded-lg bg-surface p-3">
                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      {ev.kind ? <span className="font-medium text-text">{ev.kind}</span> : null}
                      {ev.note ? <span className="min-w-0 flex-1 text-secondary select-text">{ev.note}</span> : null}
                      {!ev.reviewed ? <Badge tone="neutral">未看</Badge> : null}
                    </div>
                    <MediaBlock files={[ev.attachment]} />
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </div>
      </Reveal>
    </div>
  );
}

function TaskLeaderButton({ leader, onOpenSession }: { leader: SessionView; onOpenSession: (sessionId: string) => void }) {
  const [truncated, setTruncated] = useState(false);
  const label = `Leader：${nameOf(leader)}`;
  return (
    <span className="-ml-2 inline-flex max-w-full">
      <Tooltip label={label} variant="wrap" disabled={!truncated}>
        <Button variant="ghost" size="sm" className="max-w-full" onClick={() => onOpenSession(leader.id)}>
          <TruncatedText focusable={false} noTooltip onTruncatedChange={setTruncated} className="min-w-0">
            {label}
          </TruncatedText>
          <ForwardIcon aria-hidden />
        </Button>
      </Tooltip>
    </span>
  );
}
