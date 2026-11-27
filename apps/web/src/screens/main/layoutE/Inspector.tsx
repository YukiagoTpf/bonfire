import { useState } from "react";

import { useHub } from "@/model/hub";
import { leadersOf, sessionById, sessionName, taskById, workersOf } from "@/model/selectors";
import type { SessionView as Session, TaskView, TodoView } from "@/model/types";
import { useNames } from "@/model/names";
import { ATTENTION_TONE, TASK_STATE_TONE, TASK_STATE_WORD } from "@/model/words";
import { cn } from "@/ui/cn";
import { DoneIcon } from "@/ui/icons";
import { StateLabel, StatusDot } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";

import { LedgerView, type OpenSession } from "../parts";
import { LeaderTwoLine } from "./pieces";
import { TreeRow } from "./FleetTree";

type InspectorTab = "team" | "changes" | "ledger";

export interface FileEdit {
  path: string;
  added: number;
  removed: number;
}

/** The files a session changed, through its task, or for a Keeper through its Leaders' tasks. */
export function editsOf(snapshot: ReturnType<typeof useHub>, session: Session): FileEdit[] {
  const taskOf = (s: Session | undefined) => taskById(snapshot, s?.taskId);
  const found =
    session.role === "keeper"
      ? leadersOf(snapshot, session.id).map(taskOf)
      : [taskOf(session) ?? (session.role === "worker" ? taskOf(sessionById(snapshot, session.parentId)) : undefined)];
  const tasks = found.filter((t): t is TaskView => t !== undefined);
  const byPath = new Map<string, FileEdit>();
  for (const edit of tasks.flatMap((t) => t.edits)) {
    const was = byPath.get(edit.path);
    byPath.set(edit.path, was ? { path: edit.path, added: was.added + edit.added, removed: was.removed + edit.removed } : { ...edit });
  }
  return [...byPath.values()];
}

/**
 * The desktop session's right column, 380 px (19-agy P1): 队伍与任务 (a
 * Leader's task, to-dos and Workers; a Keeper's Leaders), 改动 (the files
 * and lines), 账本 (the project's ledger). Workers show here only, never
 * on the home page.
 */
export function Inspector({ session, onOpen }: { session: Session; onOpen: OpenSession }) {
  const hub = useHub();
  const [tab, setTab] = useState<InspectorTab>("team");
  const edits = editsOf(hub, session);
  return (
    <aside aria-label="检视" className="flex w-95 shrink-0 flex-col border-l border-border bg-bg">
      <div className="flex min-h-14 items-center border-b border-border px-4">
        <div className="min-w-0 flex-1">
          <Tabs
          stretch
          label="检视的内容"
          value={tab}
          onChange={setTab}
          items={[
            { value: "team", label: "队伍与任务" },
            { value: "changes", label: "改动", ...(edits.length ? { count: edits.length } : {}) },
            { value: "ledger", label: "账本" },
          ]}
          />
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {tab === "team" ? <TeamAndTask session={session} onOpen={onOpen} /> : null}
        {tab === "changes" ? <Changes session={session} edits={edits} /> : null}
        {tab === "ledger" ? (
          session.project ? (
            <div className="py-3">
              <LedgerView projectIds={[session.project]} />
            </div>
          ) : (
            <p className="px-4 py-3 text-sm text-secondary">SuperAgent 不属于哪个项目，没有账本。</p>
          )
        ) : null}
      </div>
    </aside>
  );
}

function Heading({ children }: { children: string }) {
  return <h3 className="px-4 pt-4 pb-1 text-xs text-secondary">{children}</h3>;
}

export function TeamAndTask({ session, onOpen }: { session: Session; onOpen: OpenSession }) {
  const names = useNames();
  const hub = useHub();
  if (session.role === "keeper") {
    const leaders = leadersOf(hub, session.id);
    return (
      <section aria-label="它派的 Leader">
        <Heading>它派的 Leader</Heading>
        {leaders.length ? (
          <ul className="divide-y divide-border">
            {leaders.map((l) => (
              <li key={l.id}>
                <LeaderTwoLine leader={l} onOpen={onOpen} parts={["doing", "todos", "time", "workers"]} />
              </li>
            ))}
          </ul>
        ) : (
          <p className="px-4 py-2 text-sm text-secondary">没有在跑的 Leader</p>
        )}
      </section>
    );
  }
  const leader = session.role === "worker" ? sessionById(hub, session.parentId) : session;
  const task = taskById(hub, leader?.taskId);
  const workers = leader?.role === "leader" ? workersOf(hub, leader.id) : [];
  return (
    <div className="flex flex-col pb-4">
      {session.role === "worker" && leader ? (
        <>
          <Heading>它的 Leader</Heading>
          <LeaderTwoLine leader={leader} onOpen={onOpen} parts={["doing", "time", "workers"]} />
        </>
      ) : null}
      {task ? (
        <section aria-label="任务" className="flex flex-col gap-2 px-4 pt-4">
          <span className="text-xs text-secondary">任务</span>
          <p className="text-sm text-text">{task.goal}</p>
          <span className="text-xs">
            <StateLabel tone={TASK_STATE_TONE[task.state]}>{task.state === "waiting" ? names.waiting : TASK_STATE_WORD[task.state]}</StateLabel>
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
        </section>
      ) : session.brief ? (
        <section aria-label="简报" className="flex flex-col gap-1 px-4 pt-4">
          <span className="text-xs text-secondary">目标</span>
          <p className="text-sm text-text">{session.brief.goal}</p>
          {session.brief.now ? <p className="text-sm text-secondary">{session.brief.now}</p> : null}
        </section>
      ) : null}
      {(leader ?? session).todos?.length ? <Todos todos={(leader ?? session).todos ?? []} /> : null}
      {leader?.role === "leader" ? (
        <section aria-label="Worker">
          <Heading>{`Worker ${workers.length}`}</Heading>
          {workers.length ? (
            <ul>
              {workers.map((w) => (
                <li key={w.id}>
                  <TreeRow selected={w.id === session.id} label={`Worker ${sessionName(w)}，${names.attention(w.attention)}`} onOpen={() => onOpen(w.id)}>
                    <StatusDot tone={ATTENTION_TONE[w.attention]} />
                    <span className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate text-sm text-text">{sessionName(w)}</span>
                      {w.brief?.now ? <span className="truncate text-xs text-secondary">{w.brief.now}</span> : null}
                    </span>
                    <span className="shrink-0 text-xs text-secondary">{names.attention(w.attention)}</span>
                  </TreeRow>
                </li>
              ))}
            </ul>
          ) : (
            <p className="px-4 py-2 text-sm text-secondary">还没有 Worker</p>
          )}
        </section>
      ) : null}
      {!task && !session.brief && !(leader ?? session).todos?.length && leader?.role !== "leader" ? (
        <p className="px-4 py-3 text-sm text-secondary">独行的会话没有队伍和任务。</p>
      ) : null}
    </div>
  );
}

function Todos({ todos }: { todos: TodoView[] }) {
  const done = todos.filter((t) => t.status === "done").length;
  return (
    <section aria-label="待办">
      <Heading>{`待办 ${done}/${todos.length}`}</Heading>
      <ul className="flex flex-col gap-1 px-4">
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
  if (!files && !added && !removed) return <p className="px-4 py-3 text-sm text-secondary">还没有改动</p>;
  return (
    <section aria-label="改动" className="flex flex-col gap-2 py-3">
      <p className="px-4 text-sm text-text">
        {files} 个文件 · <span className="text-diff-added">+{added}</span> <span className="text-diff-removed">−{removed}</span>
      </p>
      {edits.length ? (
        <ul className="flex flex-col gap-1 px-4">
          {edits.map((e) => (
            <li key={e.path} className="flex items-center gap-2 font-mono text-xs">
              <span className="min-w-0 flex-1 truncate text-text select-text">{e.path}</span>
              <span className="shrink-0 text-diff-added">+{e.added}</span>
              <span className="shrink-0 text-diff-removed">−{e.removed}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="px-4 text-xs text-secondary">逐个文件的改动要等 Firelink 报上来。</p>
      )}
    </section>
  );
}
