import { useState } from "react";

import { sessionHasBackgroundTasks } from "@/model/backgroundTasks";
import { useHub } from "@/model/hub";
import { projectById, sessionById, taskOfSession } from "@/model/selectors";
import type { SessionView as Session, TodoView } from "@/model/types";
import { TASK_STATE_TONE, TASK_STATE_WORD } from "@/model/words";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AlertIcon, CloseIcon, ComputerIcon, DoneIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ScrollArea } from "@/ui/ScrollArea";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";
import { TruncatedPath, TruncatedText } from "@/ui/TruncatedText";

import { LazyProjectPage } from "../../project/LazyProjectPage";
import type { ProjectSegment } from "../../project/ProjectPage";
import { DockedBackgroundTasks } from "../../session/BackgroundHistory";
import { nameOf } from "../layoutH/names";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { type OpenSession } from "../parts";
import { MOD } from "./keys";
import { type Repo } from "./model";

type LeaderInspectorTab = "checklist" | "changes";

/**
 * Layout I's inspector, 332 px, opened with ⌘I (IA-1 UPDATE, ia-common rule 4):
 * - In a Keeper chat (project context): the project's ledger / tasks / changes (LazyProjectPage).
 * - In a Leader (or its Worker): its 清单 N/M (checklist/task criteria) and 改动 only (no Workers or 账本).
 * - In a 独行 session: 改动 only.
 */
export function IInspector({
  open = true,
  project,
  session,
  onOpen,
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
  const [tab, setTab] = useState<LeaderInspectorTab>("checklist");
  const targetKey = project ? `project:${project.key}` : session?.id ?? "none";
  const { edge, onScrollCapture } = useScrollEdgeKey(`${targetKey}:${tab}`);

  // 1. Keeper chat / Project view -> ProjectPage (流水 / 沉淀 / 任务 / 改动 + computers).
  if (project && (!session || session.role === "keeper")) {
    const hasLedger = Boolean(hub.hub.caps.ledger && project.projectId && projectById(hub, project.projectId));
    return (
      <aside data-sunken="" aria-label={`检视：${project.project}`} className="flex h-full w-83 shrink-0 flex-col border-l border-border bg-surface-sunken">
        <div
          className={cn(
            "flex h-11 shrink-0 items-center justify-between gap-2 border-b pr-2 pl-4 transition-colors duration-fast ease-out",
            edge ? "border-border" : "border-transparent",
          )}
        >
          <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">项目</span>
          <IconButton icon={CloseIcon} size="sm" variant="ghost" label="收起检视" hint={`${MOD}I`} onClick={onClose} />
        </div>
        <div className="flex min-h-0 flex-1 flex-col" onScrollCapture={onScrollCapture}>
          {hasLedger && project.projectId && open ? (
            <LazyProjectPage
              key={project.projectId}
              projectId={project.projectId}
              mode="tab"
              sunken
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
              fadeFrom="sunken"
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

  const edits = editsOf(hub, session);
  const fileCount = edits.length || session.editedFiles || 0;

  // 2. 独行 session -> 改动 only.
  if (session.role === "solo") {
    const soloBgTasks = hub.details[session.id]?.background ?? [];
    const soloTitle = fileCount === 0 && sessionHasBackgroundTasks(session, soloBgTasks) ? "检视" : "改动";
    return (
      <aside data-sunken="" aria-label={`检视：${nameOf(session)}`} className="flex h-full w-83 shrink-0 flex-col border-l border-border bg-surface-sunken">
        <div
          className={cn(
            "flex h-11 shrink-0 items-center justify-between gap-2 border-b pr-2 pl-4 transition-colors duration-fast ease-out",
            edge ? "border-border" : "border-transparent",
          )}
        >
          <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">{soloTitle}</span>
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
            fadeFrom="sunken"
          >
            <div key={session.id} className="motion-fade pb-4">
              <Changes session={session} edits={edits} />
            </div>
          </ScrollArea>
        </div>
        <DockedBackgroundTasks key={session.id} session={session} />
      </aside>
    );
  }

  // 3. Leader (or focused Worker) -> 清单 N/M and 改动 only.
  const leader = session.role === "worker" ? sessionById(hub, session.parentId) : session;
  const todos = (leader ?? session).todos ?? [];
  const doneTodos = todos.filter((t) => t.status === "done").length;
  const checklistLabel = todos.length > 0 ? `清单 ${doneTodos}/${todos.length}` : "清单";

  return (
    <aside data-sunken="" aria-label={`检视：${nameOf(session)}`} className="flex h-full w-83 shrink-0 flex-col border-l border-border bg-surface-sunken">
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
            onChange={setTab}
            items={[
              { value: "checklist", label: checklistLabel },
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
          fadeFrom="sunken"
        >
          <div key={`${session.id}:${tab}`} className="motion-fade pb-4">
            {tab === "checklist" ? <LeaderChecklist session={session} /> : <Changes session={session} edits={edits} />}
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

export function LeaderChecklist({ session }: { session: Session }) {
  const hub = useHub();
  const leader = session.role === "worker" ? sessionById(hub, session.parentId) : session;
  const task = taskOfSession(hub, leader);
  const todos = (leader ?? session).todos ?? [];
  return (
    <div className="flex flex-col">
      {todos.length ? <Todos todos={todos} /> : null}
      {task ? (
        <section aria-label="任务">
          <SectionHeader title="任务" />
          <div className="flex flex-col gap-2 px-4 pt-1">
            <p className="text-base text-text">{task.goal}</p>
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
            <ul aria-label="验收" className="flex flex-col gap-1.5 pt-1">
              {task.acceptance.criteria.map((c) => (
                <li key={c.text} className="flex items-start gap-2 text-sm">
                  {c.met ? (
                    <DoneIcon aria-label="已达到" className="mt-0.5 size-4 shrink-0 text-new-text" />
                  ) : (
                    <span aria-label="还没达到" className="mt-1.5 size-2.5 shrink-0 rounded-full border border-border-strong" />
                  )}
                  <span className={c.met ? "text-text" : "text-secondary"}>{c.text}</span>
                </li>
              ))}
            </ul>
          </div>
        </section>
      ) : session.brief ? (
        <section aria-label="简报">
          <SectionHeader title="目标" />
          <div className="flex flex-col gap-1 px-4 pt-1">
            <p className="text-base text-text">{session.brief.goal}</p>
            {session.brief.now ? <p className="text-sm text-secondary">{session.brief.now}</p> : null}
          </div>
        </section>
      ) : null}
      {!task && !session.brief && todos.length === 0 ? (
        <EmptyState title="还没有清单" detail="这个会话的待办和任务会列在这里。" />
      ) : null}
    </div>
  );
}

function Todos({ todos }: { todos: TodoView[] }) {
  const done = todos.filter((t) => t.status === "done").length;
  return (
    <section aria-label="待办">
      <SectionHeader title="待办" trailing={<span className="tabular-nums">{`${done}/${todos.length}`}</span>} />
      <ul className="flex flex-col gap-1.5 px-4 pt-1">
        {todos.map((t, i) => (
          <li key={t.id ?? `${i}-${t.text}`} className="flex items-start gap-2 text-sm">
            {t.status === "done" ? (
              <DoneIcon aria-label="做完了" className="mt-0.5 size-4 shrink-0 text-new-text" />
            ) : (
              <span
                aria-label={t.status === "in_progress" ? "在做" : "还没做"}
                className={cn("mt-1.5 size-2.5 shrink-0 rounded-full border", t.status === "in_progress" ? "border-working bg-working" : "border-border-strong")}
              />
            )}
            <span className={t.status === "done" ? "text-secondary" : "text-text"}>{t.text}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

export function Changes({ session, edits }: { session: Session; edits: FileEdit[] }) {
  const added = edits.length ? edits.reduce((n, e) => n + e.added, 0) : (session.linesAdded ?? 0);
  const removed = edits.length ? edits.reduce((n, e) => n + e.removed, 0) : (session.linesRemoved ?? 0);
  const files = edits.length || session.editedFiles || 0;
  if (!files && !added && !removed) return <EmptyState title="还没有改动" detail="改过的文件和增删行数会列在这里。" />;
  return (
    <section aria-label="改动" className="flex flex-col gap-2">
      <SectionHeader
        title="改动"
        count={files}
        trailing={
          <span className="tabular-nums">
            <span className="text-diff-added">+{added}</span> <span className="text-diff-removed">−{removed}</span>
          </span>
        }
      />
      {edits.length ? (
        <ul className="flex flex-col gap-1.5 px-4">
          {edits.map((e) => (
            <li key={e.path} className="flex min-w-0 items-center gap-2 font-mono text-xs">
              <TruncatedPath tone="text" className="min-w-0 flex-1">
                {e.path}
              </TruncatedPath>
              <span className="shrink-0 text-diff-added tabular-nums">+{e.added}</span>
              <span className="shrink-0 text-diff-removed tabular-nums">−{e.removed}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="px-4 text-xs text-secondary tabular-nums">{`改了 ${files} 个文件`}</p>
      )}
    </section>
  );
}
