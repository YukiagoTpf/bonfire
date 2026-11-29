import { useState, type ReactNode } from "react";

import { useHub } from "@/model/hub";
import { leaderStatus, leaderStatusSpoken, ALL_LEADER_STATUS_PARTS, type LeaderStatusPart } from "@/model/leaderStatus";
import { useNames } from "@/model/names";
import { leadersOf, projectById, sessionById, sessionName, sessionProjectKey, taskOfSession, workersOf } from "@/model/selectors";
import type { SessionView as Session, TaskView, TodoView } from "@/model/types";
import { ATTENTION_TONE, TASK_STATE_TONE, TASK_STATE_WORD } from "@/model/words";
import { SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { AlertIcon, CloseIcon, DoneIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { StateLabel } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import { nameOf } from "../layoutH/names";
import { LedgerView, type OpenSession } from "../parts";
import { MOD } from "./keys";
import { sessionState } from "./model";
import { StateMark, STATE_WORDS } from "./StateMark";

type InspectorTab = "team" | "changes" | "ledger";

/**
 * Layout I's inspector, 332 px, opened with ⌘I (docs/layout.md section
 * 12): 队伍与任务, 改动 and 账本 of whatever the focused pane shows, the
 * Smith, a Leader or the Worker open beside it, in a 40 px header.
 */
export function IInspector({
  session,
  onOpen,
  onOpenProject,
  onClose,
}: {
  session: Session;
  onOpen: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onClose: () => void;
}) {
  const hub = useHub();
  const [tab, setTab] = useState<InspectorTab>("team");
  const edits = editsOf(hub, session);
  const projectKey = sessionProjectKey(hub, session);
  const hasProjectPage = Boolean(hub.hub.caps.ledger && onOpenProject && projectKey && projectById(hub, projectKey));
  return (
    <aside aria-label={`检视：${nameOf(session)}`} className="flex w-83 shrink-0 flex-col border-l border-border bg-bg">
      <div className="flex h-10 shrink-0 items-center gap-1 border-b border-border pr-1 pl-3">
        <div className="min-w-0 flex-1">
          <Tabs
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
        <IconButton icon={CloseIcon} size="sm" label="收起检视" hint={`${MOD}I`} onClick={onClose} />
      </div>
      <p className="truncate border-b border-border px-4 py-1.5 text-xs text-secondary">{nameOf(session)}</p>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {tab === "team" ? <TeamAndTask session={session} onOpen={onOpen} /> : null}
        {tab === "changes" ? <Changes session={session} edits={edits} /> : null}
        {tab === "ledger" ? (
          <div className="py-3">
            <LedgerView projectIds={projectKey ? [projectKey] : []} />
          </div>
        ) : null}
      </div>
      {hasProjectPage && projectKey ? (
        <div className="shrink-0 border-t border-border px-3 py-2">
          <Button variant="secondary" size="sm" onClick={() => onOpenProject?.(projectKey)}>
            打开项目页
            <ForwardIcon aria-hidden />
          </Button>
        </div>
      ) : null}
    </aside>
  );
}

interface FileEdit {
  path: string;
  added: number;
  removed: number;
}

/** The files a session changed, through its task, or for a Smith through its Leaders' tasks. */
function editsOf(snapshot: ReturnType<typeof useHub>, session: Session): FileEdit[] {
  const taskOf = (s: Session | undefined) => taskOfSession(snapshot, s);
  const found =
    session.role === "keeper"
      ? leadersOf(snapshot, session.id).map(taskOf)
      : [taskOf(session) ?? (session.role === "worker" ? taskOf(sessionById(snapshot, session.parentId)) : undefined)];
  const tasks = found.filter((t): t is TaskView => t !== undefined);
  const byPath = new Map<string, FileEdit>();
  for (const edit of tasks.flatMap((t) => t.edits ?? [])) {
    const was = byPath.get(edit.path);
    byPath.set(edit.path, was ? { path: edit.path, added: was.added + edit.added, removed: was.removed + edit.removed } : { ...edit });
  }
  return [...byPath.values()];
}

function Heading({ children }: { children: string }) {
  return <h3 className="px-4 pt-4 pb-1 text-xs text-secondary">{children}</h3>;
}

function TeamAndTask({ session, onOpen }: { session: Session; onOpen: OpenSession }) {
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
  const task = taskOfSession(hub, leader);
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
            {task.state === "failed" ? (
              // An error is the danger triangle (5.10), not the red dot that means 要你回答.
              <span className="inline-flex items-center gap-1.5 text-danger">
                <AlertIcon aria-hidden className="size-3.5 shrink-0" />
                {TASK_STATE_WORD.failed}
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
              {workers.map((w) => {
                // The same marks as the Worker strip: an error is the danger triangle, not a red dot (5.10).
                const state = sessionState(hub, w);
                return (
                  <li key={w.id}>
                    <TreeRow selected={w.id === session.id} label={`Worker ${sessionName(w)}，${STATE_WORDS[state]}`} onOpen={() => onOpen(w.id)}>
                      <StateMark state={state} />
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="truncate text-sm text-text">{sessionName(w)}</span>
                        {w.brief?.now ? <span className="truncate text-xs text-secondary">{w.brief.now}</span> : null}
                      </span>
                      <span className="shrink-0 text-xs text-secondary">{STATE_WORDS[state]}</span>
                    </TreeRow>
                  </li>
                );
              })}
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

function Changes({ session, edits }: { session: Session; edits: FileEdit[] }) {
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

/** Which parts a Leader's second line shows: all of them, the words cut first (7.8). */
const LEADER_PARTS: readonly LeaderStatusPart[] = ALL_LEADER_STATUS_PARTS;

/**
 * A Leader in two lines (a Smith's Leaders, a Worker's Leader): its task
 * emoji and goal; its state in words, what it is on, to-dos, lines,
 * time, Workers (LeaderStatusLine). One element for screen readers.
 */
function LeaderTwoLine({
  leader,
  selected = false,
  onOpen,
  project = false,
  parts = LEADER_PARTS,
}: {
  leader: Session;
  selected?: boolean;
  onOpen: OpenSession;
  /** Say the project too: off under a project's title (0.4). */
  project?: boolean;
  parts?: readonly LeaderStatusPart[];
}) {
  const hub = useHub();
  const names = useNames();
  const status = leaderStatus(leader, hub.now);
  const name = sessionName(leader);
  const word = leader.ended ? "熄火" : names.attention(leader.attention);
  const spoken = leaderStatusSpoken(status, new Set(parts));
  return (
    <div className={cn("relative flex min-w-0 items-start gap-3 px-4 py-2 transition-colors duration-fast", selected ? "bg-selected" : "hover:bg-hover")}>
      <button
        type="button"
        aria-label={`${name}${project ? `，${leader.project}` : ""}，${word}${spoken ? `，${spoken}` : ""}`}
        aria-current={selected ? "true" : undefined}
        onClick={() => onOpen(leader.id)}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      <span className="pointer-events-none pt-0.5">
        <SessionAvatar
          project={leader.project}
          projectId={leader.projectId}
          agent={leader.agent}
          model={leader.model}
          emoji={leader.emoji}
          repoAvatar={leader.repoAvatar}
          size="sm"
        />
      </span>
      <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-baseline gap-1.5">
          <span className="min-w-0 truncate text-sm text-text">{name}</span>
          {project ? <span className="shrink-0 text-xs text-secondary">· {leader.project}</span> : null}
        </span>
        <span className="flex min-w-0 items-center gap-1 text-xs">
          <span className="shrink-0">
            <StateLabel tone={leader.ended ? "offline" : ATTENTION_TONE[leader.attention]}>{word}</StateLabel>
          </span>
          <span aria-hidden className="shrink-0 text-secondary">
            ·
          </span>
          <span className="min-w-0 flex-1">
            <LeaderStatusLine status={status} parts={parts} />
          </span>
        </span>
      </span>
    </div>
  );
}

/** One row of the tree: the whole row opens (2.3), one control at its end at most (1.4); `depth` steps in. */
function TreeRow({
  depth = 0,
  selected = false,
  label,
  onOpen,
  children,
  trailing,
}: {
  depth?: 0 | 1 | 2;
  selected?: boolean;
  label: string;
  onOpen: () => void;
  children: ReactNode;
  trailing?: ReactNode;
}) {
  return (
    <div className={cn("relative flex min-h-9 items-center gap-2 pr-1 pl-3 transition-colors duration-fast pointer-coarse:min-h-11", selected ? "bg-selected" : "hover:bg-hover")}>
      <button
        type="button"
        aria-label={label}
        aria-current={selected ? "true" : undefined}
        onClick={onOpen}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      {depth > 0 ? <span aria-hidden className={cn("shrink-0", depth === 1 ? "w-4" : "w-9")} /> : null}
      <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 items-center gap-2">
        {children}
      </span>
      {trailing ? <span className="relative z-10 shrink-0">{trailing}</span> : null}
    </div>
  );
}
