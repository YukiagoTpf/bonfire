import { useMemo, useState } from "react";

import { normalizePathKey } from "@/model/addProject";
import { useHub } from "@/model/hub";
import { relativeToCwd } from "@/model/process";
import { projectById, sessionById, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session, ToolCall } from "@/model/types";
import { TASK_STATE_TONE, TASK_STATE_WORD } from "@/model/words";
import {
  Activity,
  Changes as AgentChanges,
  sessionsToTeamTree,
  TaskList,
  TeamTree,
  todosToTaskItems,
  type ChangeFileItem,
  type TaskListItem,
} from "@/ui/agent";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AlertIcon, CloseIcon, ComputerIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ScrollArea } from "@/ui/ScrollArea";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";
import { TruncatedText } from "@/ui/TruncatedText";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { DockedBackgroundTasks } from "../../session/BackgroundHistory";
import { nameOf } from "../layoutH/names";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { type OpenSession } from "../parts";
import { MOD } from "./keys";
import { teamActivityForSession } from "./localOverview";
import { type Repo } from "./model";

type InspectorTab = "tasks" | "team" | "changes";

/**
 * Layout I's inspector, 340 px, opened with ⌘I (design-system 7.4):
 * - In a Keeper chat (project context): the project's ledger / tasks / changes (LazyProjectPage).
 * - In a Leader, Worker, or solo session: 「任务」「团队」「改动」 tabs built with
 *   TaskList, TeamTree + Activity, and Changes from `@/ui/agent`.
 */
export function IInspector({
  open = true,
  project,
  session,
  onOpen,
  onOpenWorker,
  onOpenProject,
  onProjectRemoved,
  onOpenBoard,
  onDispatch,
  onNewSession,
  onClose,
  initialProjectTab,
  initialProjectConflictNoteId,
  initialProjectSheet,
}: {
  open?: boolean;
  project?: Repo;
  session?: Session;
  onOpen: OpenSession;
  onOpenWorker?: (workerId: string) => void;
  onOpenProject?: (projectId: string) => void;
  onProjectRemoved?: (projectId: string) => void;
  onOpenBoard?: (boardId: string) => void;
  onDispatch?: (projectId: string) => void;
  onNewSession?: (projectId: string) => void;
  onClose: () => void;
  initialProjectTab?: ProjectSegment;
  initialProjectConflictNoteId?: string;
  initialProjectSheet?: "rename" | "remove";
}) {
  const hub = useHub();
  const projectScroll = useScrollEdgeKey(project ? `project:${project.key}` : "none");

  // 1. Keeper chat / Project view -> ProjectPage (流水 / 沉淀 / 任务 / 改动 + computers).
  if (project && (!session || session.role === "keeper")) {
    const hasLedger = Boolean(hub.hub.caps.ledger && project.projectId && projectById(hub, project.projectId));
    return (
      <aside
        data-inspector=""
        aria-label={`检视：${project.project}`}
        className="flex h-full w-85 shrink-0 flex-col overflow-hidden rounded-lg border-hairline border-border bg-surface shadow-card"
      >
        <div
          className={cn(
            "flex h-11 shrink-0 items-center justify-between gap-2 border-b pr-2 pl-4 transition-colors duration-fast ease-out",
            projectScroll.edge ? "border-border" : "border-transparent",
          )}
        >
          <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">项目</span>
          <IconButton icon={CloseIcon} size="sm" variant="ghost" label="收起检视" hint={`${MOD}I`} onClick={onClose} />
        </div>
        <div className="flex min-h-0 flex-1 flex-col" onScrollCapture={projectScroll.onScrollCapture}>
          {hasLedger && project.projectId && open ? (
            <LazyProjectPage
              key={project.projectId}
              projectId={project.projectId}
              mode="tab"
              initialTab={initialProjectTab}
              initialConflictNoteId={initialProjectConflictNoteId}
              initialSheet={initialProjectSheet}
              onOpenSession={onOpen}
              onOpenProject={onOpenProject}
              onRemoved={onProjectRemoved}
              onOpenBoard={onOpenBoard}
              onDispatch={onDispatch}
              onNewSession={onNewSession}
            />
          ) : (
            <ScrollArea
              aria-label="项目信息"
              className="min-h-0 flex-1"
              viewportClassName="*:min-w-0! *:w-full"
              edgeFade
              fadeFrom="surface"
            >
              <div className="flex flex-col gap-2 py-2">
                <SectionHeader title="电脑" />
                {project.machine ? (
                  <div className="flex items-center gap-2 px-4 py-1 text-sm text-text">
                    <ComputerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
                    <TruncatedText className="min-w-0">{project.machine}</TruncatedText>
                  </div>
                ) : (
                  <EmptyState title="还没有电脑信息" />
                )}
              </div>
            </ScrollArea>
          )}
        </div>
        {session ? <DockedBackgroundTasks key={session.id} session={session} /> : null}
      </aside>
    );
  }

  if (!session) return null;

  return (
    <SessionInspectorBody
      key={session.id}
      session={session}
      onOpen={onOpen}
      onOpenWorker={onOpenWorker}
      onClose={onClose}
    />
  );
}

function SessionInspectorBody({
  session,
  onOpen,
  onOpenWorker,
  onClose,
}: {
  session: Session;
  onOpen: OpenSession;
  onOpenWorker?: (workerId: string) => void;
  onClose: () => void;
}) {
  const hub = useHub();
  const defaultTab: InspectorTab = session.role === "solo" ? "changes" : "tasks";
  const [tab, setTab] = useState<InspectorTab>(defaultTab);
  const { edge, onScrollCapture } = useScrollEdgeKey(`${session.id}:${tab}`);

  const edits = useMemo(() => editsOf(hub, session), [hub, session]);
  const changeFiles = useMemo(() => sessionChangeFiles(hub, session, edits), [edits, hub, session]);
  const fileCount = changeFiles.length || session.editedFiles || 0;

  return (
    <aside
      data-inspector=""
      aria-label={`检视：${nameOf(session)}`}
      className="flex h-full w-85 shrink-0 flex-col overflow-hidden rounded-lg border-hairline border-border bg-surface shadow-card"
    >
      <div
        className={cn(
          "flex h-11 shrink-0 items-center gap-1 border-b pr-2 pl-3 transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="min-w-0 flex-1">
          <Tabs
            label="检视的内容"
            value={tab}
            onChange={(next) => setTab(next as InspectorTab)}
            items={[
              { value: "tasks", label: "任务" },
              { value: "team", label: "团队" },
              { value: "changes", label: "改动", ...(fileCount ? { count: fileCount } : {}) },
            ]}
          />
        </div>
        <IconButton icon={CloseIcon} size="sm" variant="ghost" label="收起检视" hint={`${MOD}I`} onClick={onClose} />
      </div>
      <div className="px-4 pt-3 pb-1">
        <TruncatedText as="p" size="xs" tone="secondary" className="w-full">
          {nameOf(session)}
        </TruncatedText>
      </div>
      <div className="flex min-h-0 flex-1 flex-col" onScrollCapture={onScrollCapture}>
        <ScrollArea
          aria-label="检视内容"
          className="min-h-0 flex-1"
          viewportClassName="*:min-w-0! *:w-full"
          edgeFade
          fadeFrom="surface"
        >
          <div key={`${session.id}:${tab}`} className="motion-fade flex flex-col gap-4 px-3 pb-4">
            {tab === "tasks" ? (
              <LeaderChecklist session={session} />
            ) : tab === "team" ? (
              <SessionTeamPanel session={session} onOpen={onOpen} onOpenWorker={onOpenWorker} />
            ) : (
              <Changes session={session} edits={edits} files={changeFiles} />
            )}
          </div>
        </ScrollArea>
      </div>
      <DockedBackgroundTasks key={session.id} session={session} />
    </aside>
  );
}

export interface FileEdit {
  path: string;
  added: number;
  removed: number;
}

/** The files a Leader or solo session changed, through its task. */
export function editsOf(snapshot: ReturnType<typeof useHub>, session: Session): FileEdit[] {
  const task = taskOfSession(snapshot, session) ?? (session.role === "worker" ? taskOfSession(snapshot, sessionById(snapshot, session.parentId)) : undefined);
  if (!task) return [];
  const byPath = new Map<string, FileEdit>();
  for (const edit of task.edits ?? []) {
    const was = byPath.get(edit.path);
    byPath.set(edit.path, was ? { path: edit.path, added: was.added + edit.added, removed: was.removed + edit.removed } : { ...edit });
  }
  return [...byPath.values()];
}

function isWindowsLikePath(path: string | undefined): boolean {
  if (!path) return false;
  return /^[A-Za-z]:[/\\]/u.test(path) || path.includes("\\");
}

function normalizeEditKey(rawPath: string, cwd?: string): { key: string; displayPath: string } {
  const trimmed = rawPath.trim();
  const win = isWindowsLikePath(cwd) || isWindowsLikePath(trimmed);
  const rel = relativeToCwd(trimmed, cwd);
  const slashRel = rel.replace(/\\/gu, "/").replace(/^(?:\.\/)+/u, "");
  const baseKey = normalizePathKey(slashRel);
  return {
    key: win ? baseKey.toLowerCase() : baseKey,
    displayPath: slashRel || trimmed,
  };
}

/**
 * Aggregate per-file edits across task edits and turn/subagent edit calls:
 * - Normalise paths against `session.cwd` so each file is listed once.
 * - Sum +/− across multiple edits to the same file and join diffs with `\n@@\n`
 *   (matching `model/process.ts` `turnFileEdits`).
 */
export function sessionChangeFiles(hub: HubSnapshot, session: Session, edits: readonly FileEdit[]): ChangeFileItem[] {
  interface MutableChange {
    id: string;
    path: string;
    fullPath: string;
    fromTask: boolean;
    added: number;
    removed: number;
    toolAdded: number;
    toolRemoved: number;
    diffs: string[];
  }
  const byKey = new Map<string, MutableChange>();

  for (const e of edits) {
    const trimmed = e.path.trim();
    if (!trimmed) continue;
    const { key, displayPath } = normalizeEditKey(trimmed, session.cwd);
    const existing = byKey.get(key);
    if (existing) {
      existing.added += e.added;
      existing.removed += e.removed;
    } else {
      byKey.set(key, {
        id: key,
        path: displayPath,
        fullPath: trimmed,
        fromTask: true,
        added: e.added,
        removed: e.removed,
        toolAdded: 0,
        toolRemoved: 0,
        diffs: [],
      });
    }
  }

  const takeCall = (call: ToolCall) => {
    if (call.kind !== "edit" || call.failed) return;
    const trimmed = call.summary.trim();
    if (!trimmed && !call.diff && !call.added && !call.removed) return;
    const { key, displayPath } = trimmed
      ? normalizeEditKey(trimmed, session.cwd)
      : { key: call.id, displayPath: "未命名文件" };
    let entry = byKey.get(key);
    if (!entry) {
      entry = {
        id: key,
        path: displayPath,
        fullPath: trimmed || displayPath,
        fromTask: false,
        added: 0,
        removed: 0,
        toolAdded: 0,
        toolRemoved: 0,
        diffs: [],
      };
      byKey.set(key, entry);
    }
    entry.toolAdded += call.added ?? 0;
    entry.toolRemoved += call.removed ?? 0;
    if (call.diff) entry.diffs.push(call.diff.replace(/\n$/u, ""));
  };

  const turns = hub.details[session.id]?.turns ?? [];
  for (const turn of turns) {
    for (const block of turn.blocks) {
      if (block.kind === "tools" || block.kind === "subagent") {
        for (const call of block.calls) takeCall(call);
      }
    }
  }

  return [...byKey.values()].map((e): ChangeFileItem => {
    const useTaskTotals = e.fromTask && (e.added > 0 || e.removed > 0);
    return {
      id: e.id,
      path: e.path,
      fullPath: e.fullPath,
      added: useTaskTotals ? e.added : e.toolAdded,
      removed: useTaskTotals ? e.removed : e.toolRemoved,
      ...(e.diffs.length > 0 ? { diff: e.diffs.join("\n@@\n") } : {}),
    };
  });
}

export function LeaderChecklist({ session }: { session: Session }) {
  const hub = useHub();
  const leader = session.role === "worker" ? sessionById(hub, session.parentId) : session;
  const task = taskOfSession(hub, leader);
  const todos = (leader ?? session).todos ?? [];
  const todoItems: TaskListItem[] = todosToTaskItems(todos);
  const criteriaItems: TaskListItem[] = (task?.acceptance.criteria ?? []).map((c, idx) => ({
    id: `crit-${idx + 1}`,
    step: idx + 1,
    label: c.text,
    status: c.met ? "done" : "pending",
  }));

  if (todoItems.length === 0 && !task && !session.brief) {
    return <EmptyState title="还没有任务" detail="这个会话的待办和验收步骤会列在这里。" />;
  }

  return (
    <div className="flex flex-col gap-4">
      {todoItems.length > 0 ? (
        <TaskList
          bare
          title="待办"
          items={todoItems}
          active={(leader ?? session).attention === "working"}
        />
      ) : null}
      {task ? (
        <section aria-label="任务" className="flex flex-col gap-2">
          <div className="flex flex-col gap-1 px-1">
            <p className="text-base font-medium text-text">{task.goal}</p>
            <span className="text-xs">
              {task.state === "failed" ? (
                <span className="inline-flex items-center gap-1.5 text-danger">
                  <AlertIcon aria-hidden className="size-3.5 shrink-0" />
                  {TASK_STATE_WORD.failed}
                </span>
              ) : task.state === "interrupted" ? (
                <span className="inline-flex items-center gap-1.5 text-warning">
                  <AlertIcon aria-hidden className="size-3.5 shrink-0" />
                  {TASK_STATE_WORD.interrupted}
                </span>
              ) : (
                <StateLabel tone={TASK_STATE_TONE[task.state]}>{TASK_STATE_WORD[task.state]}</StateLabel>
              )}
            </span>
          </div>
          {criteriaItems.length > 0 ? (
            <TaskList bare title="验收" items={criteriaItems} />
          ) : null}
        </section>
      ) : session.brief ? (
        <section aria-label="简报" className="flex flex-col gap-1 px-1">
          <SectionHeader title="目标" />
          <p className="px-3 text-base text-text">{session.brief.goal}</p>
          {session.brief.now ? <p className="px-3 text-sm text-secondary">{session.brief.now}</p> : null}
        </section>
      ) : null}
    </div>
  );
}

function SessionTeamPanel({
  session,
  onOpen,
  onOpenWorker,
}: {
  session: Session;
  onOpen: OpenSession;
  onOpenWorker?: (workerId: string) => void;
}) {
  const hub = useHub();
  const leader = session.role === "worker" ? sessionById(hub, session.parentId) ?? session : session;
  const projectKey = sessionProjectKey(hub, leader);
  const teamSessions = new Map<string, Session>();
  if (projectKey) {
    for (const s of hub.sessions) {
      if (s.role === "super" || s.attention === "archived") continue;
      if (sessionProjectKey(hub, s) === projectKey) teamSessions.set(s.id, s);
    }
  }
  teamSessions.set(leader.id, leader);
  for (const w of workersOf(hub, leader.id)) teamSessions.set(w.id, w);

  const nodes = sessionsToTeamTree([...teamSessions.values()], hub.now);
  const activities = teamActivityForSession(hub, session);

  const handleSelect = (id: string) => {
    const picked = sessionById(hub, id);
    if (picked?.role === "worker" && onOpenWorker) {
      onOpenWorker(id);
      return;
    }
    onOpen(id);
  };

  return (
    <div className="flex flex-col gap-4">
      <section aria-label="团队结构" className="flex flex-col gap-2">
        <h3 className="px-1 text-xs font-medium text-secondary">团队结构</h3>
        {nodes.length > 0 ? (
          <TeamTree
            variant="full"
            bare
            nodes={nodes}
            selectedId={session.id}
            onSelect={handleSelect}
          />
        ) : (
          <EmptyState title="独立会话" detail="这个会话目前没有团队成员。" />
        )}
      </section>
      <section aria-label="团队动态" className="flex flex-col gap-2">
        <h3 className="px-1 text-xs font-medium text-secondary">团队动态</h3>
        <Activity bare items={activities} emptyText="还没有团队动态" />
      </section>
    </div>
  );
}

export function Changes({
  session,
  edits,
  files: precomputedFiles,
}: {
  session: Session;
  edits: FileEdit[];
  /** Precomputed in `SessionInspectorBody` so file edits are aggregated once per render. */
  files?: ChangeFileItem[];
}) {
  const hub = useHub();
  const files = useMemo(
    () => precomputedFiles ?? sessionChangeFiles(hub, session, edits),
    [edits, hub, precomputedFiles, session],
  );
  const added = files.length ? files.reduce((n, e) => n + e.added, 0) : (session.linesAdded ?? 0);
  const removed = files.length ? files.reduce((n, e) => n + e.removed, 0) : (session.linesRemoved ?? 0);
  const count = files.length || session.editedFiles || 0;

  if (!count && !added && !removed) {
    return <EmptyState title="还没有改动" detail="改过的文件和增删行数会列在这里。" />;
  }

  if (files.length === 0) {
    return (
      <section aria-label="改动" className="flex flex-col gap-2">
        <SectionHeader
          title="改动"
          count={count}
          trailing={
            <span className="tabular-nums">
              <span className="text-diff-added">+{added}</span> <span className="text-diff-removed">−{removed}</span>
            </span>
          }
        />
        <p className="px-3 text-xs text-secondary tabular-nums">{`改了 ${count} 个文件`}</p>
      </section>
    );
  }

  return (
    <AgentChanges
      bare
      truncatePath
      title={`改动 · ${count} 个文件`}
      totalAdded={added}
      totalRemoved={removed}
      files={files}
    />
  );
}
