import { useEffect, useRef, useState } from "react";

import { useHold, useSteadyList } from "@/app/useSteadyList";
import { useWide } from "@/app/useWide";
import { keeperRow, leaderCard, superAgentCard, waitingCard, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { keeperHome, keeperName, leadersOf, nowSummary, sessionById, sessionName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_WORD } from "@/model/words";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { BackIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { useAnnounce } from "@/ui/LiveRegion";
import { SectionHeader } from "@/ui/SectionHeader";

import { KeeperRow } from "../cards/KeeperRow";
import { LeaderCard } from "../cards/LeaderCard";
import { SuperAgentCard } from "../cards/SuperAgentCard";
import { WaitingCard } from "../cards/WaitingCard";
import { LeaderEntry } from "../session/LeaderEntry";
import { SessionView } from "../session/SessionView";
import { useAnswer } from "../session/useAnswer";
import { AskKeeperSheet } from "./AskKeeperSheet";
import { AppBar, NoSessions, SessionRow, type OpenSession } from "./parts";

/**
 * D: the Keeper first (docs/layout.md 11.2). From the top: the SuperAgent,
 * 等你, the Keepers, the running Leaders by project, and 独行 folded into
 * one row. Workers never show: what they need comes up through their
 * Leader. A Keeper's page is its conversation, with the Leaders it opened
 * as brief cards; a Leader's page is its brief, then its conversation.
 *
 * Under 768 px: one page at a time. From 768 px: the list and the open
 * conversation side by side. From 1280 px, with a Keeper (or one of its
 * Leaders) open: a third column with that Keeper's Leaders.
 *
 * The cards are in src/screens/cards/ and take only data (src/model/cards.ts);
 * this file decides what goes where and what a tap does.
 */
export function LayoutD({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const wide = useWide(768);
  const veryWide = useWide(1280);
  const [selected, setSelected] = useState<string | undefined>(initialSession);
  const [page, setPage] = useState<"home" | "solo">("home");
  const [asking, setAsking] = useState(false);
  const session = sessionById(hub, selected);
  const columnKeeper = session?.role === "keeper" ? session : session?.role === "leader" ? sessionById(hub, session.parentId) : undefined;

  const list = (
    <aside aria-label="现在" className="flex h-full min-h-0 w-full min-w-0 flex-col border-r border-border bg-bg md:w-80 md:shrink-0 xl:w-96">
      {page === "home" ? (
        <Home selectedId={selected} onOpen={setSelected} onSolo={() => setPage("solo")} onAskKeeper={() => setAsking(true)} />
      ) : (
        <SoloList selectedId={selected} onOpen={setSelected} onBack={() => setPage("home")} />
      )}
    </aside>
  );

  const conversation = session ? (
    <SessionView
      key={session.id}
      sessionId={session.id}
      teamTab={false}
      showConnection={!wide}
      onOpenSession={setSelected}
      onBack={wide ? undefined : () => setSelected(undefined)}
    />
  ) : (
    <EmptyState title="选一个 Keeper 或 Leader" detail="左边是要你定的事、各项目的 Keeper 和在跑的 Leader。" />
  );

  if (!wide) {
    return (
      <div className="h-dvh bg-bg">
        {session ? conversation : <div className="flex h-full">{list}</div>}
        <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={setSelected} />
      </div>
    );
  }
  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <div className="flex">{list}</div>
      <main className="min-w-0 flex-1">{conversation}</main>
      {veryWide && columnKeeper ? <KeeperLeaders keeper={columnKeeper} selectedId={selected} onOpen={setSelected} /> : null}
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={setSelected} />
    </div>
  );
}

/** An answered card stays, saying so, about this long before it leaves 等你 (ui-guidelines 5.11, 5.10). */
const ANSWERED_MS = 2000;

function Home({
  selectedId,
  onOpen,
  onSolo,
  onAskKeeper,
}: {
  selectedId?: string;
  onOpen: OpenSession;
  onSolo: () => void;
  onAskKeeper: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const home = keeperHome(hub);
  const answerFor = useAnswer();
  const announce = useAnnounce();
  const container = useRef<HTMLDivElement>(null);
  // Cards being answered, and answered ones for ANSWERED_MS: the session and the card as they were when pressed.
  const [answering, setAnswering] = useState<ReadonlyMap<string, { session: Session; data: WaitingCardData }>>(new Map());
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);
  // Nothing moves under the user's hand (7.10): one hold for the whole page.
  const { held, bind } = useHold();
  const waiting = useSteadyList(home.waiting, (s) => s.id, held, new Map([...answering].map(([id, a]) => [id, a.session])));
  const keepers = useSteadyList(home.keepers, (s) => s.id, held);

  // A new 等你 is read out once (10.5, 5.9); those already there when the page opened are not.
  const known = useRef<Set<string> | null>(null);
  useEffect(() => {
    const keys = home.waiting.map((s) => `${s.id}@${s.escalation?.at ?? s.updatedAt}`);
    if (known.current === null) {
      known.current = new Set(keys);
      return;
    }
    home.waiting.forEach((s, i) => {
      const key = keys[i] ?? s.id;
      if (known.current?.has(key)) return;
      known.current?.add(key);
      announce(`${s.project || sessionName(s)}：${waitingCard(hub, s, "home").ask}`);
    });
  });

  /** The card leaves; if the focus was on it, it goes to the next card's answer, else to the next group's title (8.11). */
  const leave = (id: string) => {
    const root = container.current;
    const card = root?.querySelector<HTMLElement>(`[data-waiting="${CSS.escape(id)}"]`);
    if (root && card?.contains(document.activeElement)) {
      const cards = [...root.querySelectorAll<HTMLElement>("[data-waiting]")];
      const at = cards.indexOf(card);
      const next = [...cards.slice(at + 1), ...cards.slice(0, at)][0];
      const target = next?.querySelector<HTMLElement>("[data-answer]") ?? card.closest("section")?.nextElementSibling?.querySelector<HTMLElement>("h2");
      target?.focus();
    }
    release(id);
  };
  const release = (id: string) =>
    setAnswering((now) => {
      const next = new Map(now);
      next.delete(id);
      return next;
    });
  // Held from the press, so the card cannot leave before it says how it went.
  const answerOn = (session: Session, data: WaitingCardData) => (pick: AnswerPick) => {
    setAnswering((now) => new Map(now).set(session.id, { session, data }));
    return answerFor(session)(pick).then(
      () => {
        const timer = setTimeout(() => {
          timers.current.delete(timer);
          leave(session.id);
        }, ANSWERED_MS);
        timers.current.add(timer);
      },
      (e: unknown) => {
        release(session.id);
        throw e;
      },
    );
  };

  const nothingAtAll = hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);
  const calm = waiting.length === 0 && home.leaderGroups.length === 0;
  const agent = home.superAgent;

  return (
    <>
      {/* The summary counts 等你 from the list below, so they never differ (an answered card stays 2 s). */}
      <AppBar title="现在" onAskKeeper={onAskKeeper} summary={nowSummary(hub, { waiting: waiting.length })} />
      <div ref={container} {...bind} data-held={held ? "" : undefined} className="min-h-0 flex-1 overflow-y-auto px-3 pb-6">
        <div className="flex flex-col gap-3">
          {agent ? (
            <div className="pt-1">
              <SuperAgentCard
                data={superAgentCard(hub, agent)}
                selected={selectedId === agent.id}
                onOpen={() => onOpen(agent.id)}
                onNote={(text) => transport.send(agent.id, text)}
              />
            </div>
          ) : null}

          {waiting.length ? (
            <section aria-label="等你" className="flex flex-col gap-3">
              <SectionHeader inset title="等你" count={waiting.length} />
              {waiting.map((s) => {
                const data = answering.get(s.id)?.data ?? waitingCard(hub, s, "home");
                return (
                  <div key={s.id} data-waiting={s.id}>
                    <WaitingCard data={data} selected={s.id === selectedId} onOpen={() => onOpen(s.id)} onAnswer={answerOn(s, data)} />
                  </div>
                );
              })}
            </section>
          ) : null}

          {keepers.length ? (
            <section aria-label="Keeper" className="flex flex-col gap-3">
              <SectionHeader inset title="Keeper" count={keepers.length} />
              <Card padding="none">
                <ul className="divide-y divide-border">
                  {keepers.map((k) => (
                    <li key={k.id}>
                      <KeeperRow data={keeperRow(hub, k)} selected={k.id === selectedId} onOpen={() => onOpen(k.id)} />
                    </li>
                  ))}
                </ul>
              </Card>
            </section>
          ) : null}

          {home.leaderGroups.map((group, index) => (
            <LeaderGroup key={group.project} project={group.project} leaders={group.leaders} first={index === 0} held={held} selectedId={selectedId} onOpen={onOpen} />
          ))}

          {nothingAtAll ? (
            <NoSessions onAskKeeper={onAskKeeper} />
          ) : calm ? (
            <p className="px-1 pt-2 text-sm text-secondary">都在自己跑，没有等你的</p>
          ) : null}

          {home.solo.length ? (
            <Card padding="none">
              <ListRow title={`独行 · ${home.solo.length} 个会话`} chevron label={`独行，${home.solo.length} 个会话`} onOpen={onSolo} />
            </Card>
          ) : null}
        </div>
      </div>
    </>
  );
}

const FOLD_AFTER = 4;

/** A project's running Leaders: four shown, the rest behind 「还有 N 个」 (layout 11.2). */
function LeaderGroup({
  project,
  leaders,
  first,
  held,
  selectedId,
  onOpen,
}: {
  project: string;
  leaders: Session[];
  first: boolean;
  /** The user's hand is on the list: cards keep their places (7.10). */
  held: boolean;
  selectedId?: string;
  onOpen: OpenSession;
}) {
  const hub = useHub();
  const [all, setAll] = useState(false);
  const steady = useSteadyList(leaders, (l) => l.id, held);
  const shown = all ? steady : steady.slice(0, FOLD_AFTER);
  return (
    <section aria-label={`${project} 在跑的 Leader`} className="flex flex-col gap-3">
      <SectionHeader inset title={project} trailing={first ? "在跑的 Leader" : undefined} />
      {shown.map((l) => (
        <LeaderCard key={l.id} data={leaderCard(hub, l)} selected={l.id === selectedId} onOpen={() => onOpen(l.id)} />
      ))}
      {steady.length > shown.length ? (
        <Card padding="none">
          <ListRow title={`还有 ${steady.length - shown.length} 个`} chevron label={`${project} 还有 ${steady.length - shown.length} 个 Leader`} onOpen={() => setAll(true)} />
        </Card>
      ) : null}
    </section>
  );
}

/** 独行: sessions without a team, by attention (docs/layout.md 11.2). */
function SoloList({ selectedId, onOpen, onBack }: { selectedId?: string; onOpen: OpenSession; onBack: () => void }) {
  const hub = useHub();
  const solo = keeperHome(hub).solo;
  const groups = (["new", "working", "quiet"] as const)
    .map((attention) => ({ attention, list: solo.filter((s) => s.attention === attention) }))
    .filter((g) => g.list.length);
  return (
    <>
      <div className="flex min-h-14 items-center gap-2 px-2 py-2">
        <IconButton icon={BackIcon} label="回到现在" onClick={onBack} />
        <span className="text-base font-medium text-text">独行</span>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        {groups.map((g) => (
          <section key={g.attention} aria-label={ATTENTION_WORD[g.attention]}>
            <SectionHeader title={g.attention === "quiet" ? "安静" : ATTENTION_WORD[g.attention]} count={g.list.length} />
            <ul>
              {g.list.map((s) => (
                <li key={s.id}>
                  <SessionRow session={s} selected={s.id === selectedId} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </>
  );
}

/** From 1280 px: the open Keeper's Leaders beside the conversation. */
function KeeperLeaders({ keeper, selectedId, onOpen }: { keeper: Session; selectedId?: string; onOpen: OpenSession }) {
  const hub = useHub();
  const leaders = leadersOf(hub, keeper.id);
  const name = keeperName(hub, keeper);
  return (
    <aside aria-label={`${name} 派的 Leader`} className="flex w-80 shrink-0 flex-col border-l border-border bg-bg">
      <div className="flex min-h-14 items-center px-4">
        <h2 className="min-w-0 flex-1 truncate text-sm text-text">{name} 派的 Leader</h2>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-3 pb-6">
        {leaders.length ? (
          leaders.map((l) => <LeaderEntry key={l.id} leader={l} selected={l.id === selectedId} onOpen={onOpen} />)
        ) : (
          <p className="px-1 text-sm text-secondary">还没有在跑的 Leader</p>
        )}
      </div>
    </aside>
  );
}

