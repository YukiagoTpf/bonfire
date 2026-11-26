import type { Ref } from "react";

import { useHub } from "@/model/hub";
import { leadersOf, sessionById, sessionName, taskById } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { InspectorIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Tabs } from "@/ui/Tabs";

import { LeaderEntry } from "../../session/LeaderEntry";
import { SessionStateLine } from "../../session/SessionParts";
import { SessionView as SessionPage } from "../../session/SessionView";
import { LedgerView, TaskPanel, type OpenSession } from "../parts";
import { ChangesList, PanelHeading, TodoList, WorkerList, changesHeading, todosHeading } from "./TeamBits";

export type PaneTab = "talk" | "team" | "ledger";

/**
 * The desktop's right column (19-pick C1 with agy note 2): the selected
 * item's whole session, with 对话 / 队伍·改动 / 账本 on top. The
 * conversation stays mounted under the other tabs, so its scroll and
 * draft survive. Its pills fold into one line: 540 px is too narrow for
 * five (agy note 2).
 */
export function PcRightPane({
  sessionId,
  tab,
  narrow,
  onTab,
  onCollapse,
  onOpen,
  ref,
}: {
  sessionId?: string;
  tab: PaneTab;
  /** 420 instead of 540: the SuperAgent is pinned beside it, or the window is under 1280. */
  narrow: boolean;
  onTab: (tab: PaneTab) => void;
  onCollapse: () => void;
  onOpen: OpenSession;
  ref?: Ref<HTMLElement>;
}) {
  const hub = useHub();
  const session = sessionById(hub, sessionId);
  const items: Array<{ value: PaneTab; label: string }> = [{ value: "talk", label: "对话" }];
  if (session && session.role !== "super") items.push({ value: "team", label: "队伍·改动" });
  items.push({ value: "ledger", label: "账本" });
  const shown = items.some((i) => i.value === tab) ? tab : "talk";
  return (
    <aside ref={ref} aria-label="选中的会话" className={cn("flex min-h-0 shrink-0 flex-col border-l border-border bg-bg", narrow ? "w-105" : "w-105 xl:w-135")}>
      <div className="flex min-h-11 items-center gap-2 border-b border-border px-3">
        {session ? <Tabs label="对话、队伍和改动、账本" value={shown} onChange={onTab} items={items} /> : null}
        <span className="flex-1" />
        <IconButton icon={InspectorIcon} label="收起右栏" size="sm" onClick={onCollapse} />
      </div>
      {session ? (
        <div className="relative min-h-0 flex-1">
          <div hidden={shown !== "talk"} className="h-full">
            <SessionPage
              key={session.id}
              sessionId={session.id}
              showConnection={false}
              compactControls
              teamTab={session.role === "worker"}
              onOpenSession={onOpen}
            />
          </div>
          {shown === "team" ? <TeamPanel session={session} onOpen={onOpen} /> : null}
          {shown === "ledger" ? (
            <div className="h-full overflow-y-auto py-3">
              <LedgerView projectIds={session.role === "super" ? hub.projects.map((p) => p.id) : [session.project]} />
            </div>
          ) : null}
        </div>
      ) : (
        <EmptyState title="选一个 Keeper 或 Leader" detail="中间每一行点一下，它的会话就在这里。" />
      )}
    </aside>
  );
}

/** 队伍·改动: who works under it, its to-dos, and what it changed with the task's acceptance. */
function TeamPanel({ session, onOpen }: { session: SessionView; onOpen: OpenSession }) {
  const hub = useHub();
  const task = taskById(hub, session.taskId);
  const todos = session.todos ?? [];
  return (
    <div className="h-full overflow-y-auto pb-6">
      <div className="flex flex-col gap-0.5 px-4 pt-3">
        <h2 className="truncate text-base font-medium text-text">{sessionName(session)}</h2>
        <SessionStateLine session={session} />
      </div>
      {session.role === "keeper" ? (
        <section aria-label="它开的 Leader">
          <PanelHeading>它开的 Leader</PanelHeading>
          <div className="flex flex-col gap-3 px-3">
            {leadersOf(hub, session.id).map((l) => (
              <LeaderEntry key={l.id} leader={l} onOpen={onOpen} />
            ))}
          </div>
        </section>
      ) : null}
      {session.role === "leader" ? (
        <section aria-label="Worker">
          <PanelHeading>{`Worker ${session.workers?.total ?? 0}`}</PanelHeading>
          <WorkerList leader={session} onOpen={onOpen} />
        </section>
      ) : null}
      {todos.length ? (
        <section aria-label="待办">
          <PanelHeading>{todosHeading(todos)}</PanelHeading>
          <TodoList todos={todos} />
        </section>
      ) : null}
      {task ? (
        <TaskPanel task={task} />
      ) : session.role !== "keeper" ? (
        <section aria-label="改动">
          <PanelHeading>{changesHeading(session)}</PanelHeading>
          <ChangesList session={session} />
        </section>
      ) : null}
    </div>
  );
}
