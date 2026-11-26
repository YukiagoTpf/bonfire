import { useHub } from "@/model/hub";
import { sessionName, taskById, workersOf } from "@/model/selectors";
import type { SessionView, TodoView } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { SessionAvatar } from "@/ui/Avatar";
import { DoneIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { StatusDot } from "@/ui/StatusDot";

import type { OpenSession } from "../parts";

/** A small heading inside a rail or panel: 13 px secondary, as group titles are (layout 11.2). */
export function PanelHeading({ children }: { children: string }) {
  return <h3 className="px-4 pt-4 pb-1 text-xs text-secondary">{children}</h3>;
}

const TODO_WORD: Record<TodoView["status"], string> = { done: "做完了", in_progress: "在做", pending: "还没做" };

/** The agent's to-do list as it wrote it: a check for done, a dot for the one in progress (no spinner, 9.7). */
export function TodoList({ todos }: { todos: TodoView[] }) {
  return (
    <ul className="flex flex-col gap-1 px-4">
      {todos.map((t) => (
        <li key={t.id ?? t.text} className="flex items-start gap-2 text-sm">
          <span className="sr-only">{TODO_WORD[t.status]}：</span>
          <span aria-hidden className="flex size-5 shrink-0 items-center justify-center">
            {t.status === "done" ? (
              <DoneIcon className="size-4 text-new-text" />
            ) : t.status === "in_progress" ? (
              <StatusDot tone="working" />
            ) : (
              <span className="size-2.5 rounded-full border border-border-strong" />
            )}
          </span>
          <span className={t.status === "done" ? "min-w-0 flex-1 text-secondary" : "min-w-0 flex-1 text-text"}>{t.text}</span>
        </li>
      ))}
    </ul>
  );
}

/** A Leader's Workers as rows: what each is on and its state; a tap opens it. */
export function WorkerList({ leader, onOpen }: { leader: SessionView; onOpen: OpenSession }) {
  const hub = useHub();
  const workers = workersOf(hub, leader.id);
  if (workers.length === 0) return <p className="px-4 text-sm text-secondary">还没有 Worker</p>;
  return (
    <ul>
      {workers.map((w) => (
        <li key={w.id}>
          <ListRow
            avatar={<SessionAvatar project={w.project} agent={w.agent} emoji={w.emoji} size="sm" />}
            title={sessionName(w)}
            subtitle={`${ATTENTION_WORD[w.attention]}${w.brief?.now ? ` · ${w.brief.now}` : ""}`}
            tone={ATTENTION_TONE[w.attention]}
            label={`Worker ${sessionName(w)}，${ATTENTION_WORD[w.attention]}`}
            onOpen={() => onOpen(w.id)}
          />
        </li>
      ))}
    </ul>
  );
}

/** What it changed: the task's files when it has a task, else the counts. */
export function ChangesList({ session }: { session: SessionView }) {
  const hub = useHub();
  const task = taskById(hub, session.taskId);
  if (task?.edits.length) {
    return (
      <ul className="flex flex-col gap-1 px-4">
        {task.edits.map((e) => (
          <li key={e.path} className="flex items-center gap-2 font-mono text-xs">
            <span className="min-w-0 flex-1 truncate text-text select-text">{e.path}</span>
            <span className="shrink-0 text-diff-added">+{e.added}</span>
            <span className="shrink-0 text-diff-removed">−{e.removed}</span>
          </li>
        ))}
      </ul>
    );
  }
  if (!session.editedFiles) return <p className="px-4 text-sm text-secondary">还没改文件</p>;
  return (
    <p className="px-4 text-sm text-text tabular-nums">
      {session.editedFiles} 个文件 · <span className="text-diff-added">+{session.linesAdded ?? 0}</span> <span className="text-diff-removed">−{session.linesRemoved ?? 0}</span>
    </p>
  );
}

/** 「改动 +84 −19」 for a heading. */
export function changesHeading(session: SessionView): string {
  const added = session.linesAdded ?? 0;
  const removed = session.linesRemoved ?? 0;
  return added || removed ? `改动 +${added} −${removed}` : "改动";
}

/** 「待办 3/5」 for a heading. */
export function todosHeading(todos: TodoView[]): string {
  return `待办 ${todos.filter((t) => t.status === "done").length}/${todos.length}`;
}
