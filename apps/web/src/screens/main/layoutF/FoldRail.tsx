import { useHub } from "@/model/hub";
import { keeperHome, keeperName, projectKeepers, sessionById, sessionName } from "@/model/selectors";
import type { SessionView } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { ForwardIcon } from "@/ui/icons";
import { StatusDot } from "@/ui/StatusDot";

import type { OpenSession } from "../parts";
import { projectLeaders, waitingTitle } from "./data";
import { ChangesList, PanelHeading, TodoList, WorkerList, changesHeading, todosHeading } from "./TeamBits";

/** 等你 elsewhere shown on the rail before 「还有 N 件 ›」. */
const ELSEWHERE_SHOWN = 2;

/**
 * The context rail beside a Fold's conversation (19-agy F3), 272 px: this
 * project's Keeper and Leaders, one tap to switch; 等你 elsewhere; then the
 * open session's to-dos, Workers and changes. The brief itself stays at
 * the top of the conversation, so it is not said again here (0.4).
 */
export function FoldRail({ session, onOpen, onAllWaiting }: { session: SessionView; onOpen: OpenSession; onAllWaiting: () => void }) {
  const hub = useHub();
  const keeper = session.role === "keeper" ? session : session.role === "leader" ? sessionById(hub, session.parentId) : session.role === "worker" ? sessionById(hub, sessionById(hub, session.parentId)?.parentId) : undefined;
  const keepers = session.project ? projectKeepers(hub, session.project) : [];
  const team = keepers.flatMap((k) => [k, ...projectLeaders(hub, k)]);
  const elsewhere = keeperHome(hub).waiting.filter((s) => s.project !== session.project);
  const lead = session.role === "worker" ? sessionById(hub, session.parentId) : session.role === "leader" ? session : undefined;
  const todos = session.todos ?? [];
  return (
    <aside aria-label="队伍与切换" className="flex w-68 shrink-0 flex-col overflow-y-auto border-l border-border bg-bg pb-4">
      {team.length ? (
        <section aria-label="本仓库">
          <PanelHeading>{session.project}</PanelHeading>
          <ul>
            {team.map((s) => (
              <li key={s.id}>
                <SwitchRow session={s} current={s.id === session.id || (session.role === "worker" && s.id === session.parentId)} name={s.role === "keeper" ? keeperName(hub, s) : sessionName(s)} onOpen={() => onOpen(s.id)} />
              </li>
            ))}
          </ul>
        </section>
      ) : null}
      {elsewhere.length ? (
        <section aria-label="别处等你">
          <PanelHeading>{`别处等你 ${elsewhere.length}`}</PanelHeading>
          <ul>
            {elsewhere.slice(0, ELSEWHERE_SHOWN).map((s) => (
              <li key={s.id}>
                <SwitchRow session={s} current={false} name={waitingTitle(hub, s)} onOpen={() => onOpen(s.id)} />
              </li>
            ))}
            {elsewhere.length > ELSEWHERE_SHOWN ? (
              <li>
                <button type="button" onClick={onAllWaiting} className={ROW}>
                  <span className="min-w-0 flex-1 truncate text-sm text-secondary">还有 {elsewhere.length - ELSEWHERE_SHOWN} 件</span>
                  <ForwardIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
                </button>
              </li>
            ) : null}
          </ul>
        </section>
      ) : null}
      {todos.length ? (
        <section aria-label="待办">
          <PanelHeading>{todosHeading(todos)}</PanelHeading>
          <TodoList todos={todos} />
        </section>
      ) : null}
      {lead ? (
        <section aria-label="Worker">
          <PanelHeading>{`Worker ${lead.workers?.total ?? 0}`}</PanelHeading>
          <WorkerList leader={lead} onOpen={onOpen} />
        </section>
      ) : null}
      {session.role === "leader" || session.role === "solo" ? (
        <section aria-label="改动">
          <PanelHeading>{changesHeading(session)}</PanelHeading>
          <ChangesList session={session} />
        </section>
      ) : null}
      {!keeper && !team.length && !todos.length && !lead ? <p className="px-4 pt-4 text-sm text-secondary">独行的会话没有队伍</p> : null}
    </aside>
  );
}

const ROW =
  "flex min-h-11 w-full cursor-pointer items-center gap-2 px-4 py-1.5 text-left transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus";

/** One session to switch to: avatar, name, its state as a dot and a word read out (4.3). */
function SwitchRow({ session, current, name, onOpen }: { session: SessionView; current: boolean; name: string; onOpen: () => void }) {
  const word = ATTENTION_WORD[session.attention];
  return (
    <button type="button" aria-current={current ? "true" : undefined} aria-label={`${name}，${word}`} onClick={onOpen} className={cn(ROW, current && "bg-selected")}>
      {session.role === "keeper" ? <ProjectAvatar project={session.project} size="xs" /> : <SessionAvatar project={session.project} agent={session.agent} emoji={session.emoji} size="xs" badge={false} />}
      <span className="min-w-0 flex-1 truncate text-sm text-text">{name}</span>
      <span className="flex shrink-0 items-center gap-1 text-xs text-secondary">
        <StatusDot tone={ATTENTION_TONE[session.attention]} />
        {word}
      </span>
    </button>
  );
}
