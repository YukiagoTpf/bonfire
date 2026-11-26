import { useRef, useState } from "react";

import { useHold, useSteadyList } from "@/app/useSteadyList";
import { keeperRow } from "@/model/cards";
import { useHub } from "@/model/hub";
import { isListed, keeperHome, nowSummary, sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";
import { DECK_SHORTCUT_HINT } from "@/ui/SwipeDeck";

import { KeeperRow } from "../../cards/KeeperRow";
import { WaitingCard } from "../../cards/WaitingCard";
import { SessionView } from "../../session/SessionView";
import { ConnectionLine, type OpenSession } from "../parts";
import { FoldOverlay } from "./FoldOverlay";
import { FoldRail } from "./FoldRail";
import { LeaderTile } from "./LeaderTile";
import { MachinePage, ManagePage, NavDrawer, ProjectPage, SoloPage, WaitingPage, type Route } from "./Pages";
import { HomeBar, Layer } from "./Phone";
import { QuickDispatch } from "./QuickDispatch";
import { SuperAgentPane } from "./SuperAgentPane";
import { useShort } from "./useForm";
import { useWaitingQueue } from "./useWaitingQueue";

/** 等你 in the left column before 「还有 N 件」, which opens the rest in place. */
const WAITING_SHOWN = 2;

/**
 * Layout F on a Fold open (19-agy F3, 600–1100 px wide). The home fills
 * the screen in two columns: on the left what needs you (等你, the Keepers,
 * 「跟 Keeper 说」), on the right every running Leader. A session takes the
 * whole screen: the conversation and, from 544 px on, a 272 px rail with
 * this project's Keeper and Leaders to switch to, 等你 elsewhere, the
 * to-dos, Workers and changes. The SuperAgent is a 420 px panel over the
 * right (agy note 4), by a left swipe, the top bar's button or ⌘J.
 */
export function FoldLayout({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const short = useShort();
  const [route, setRoute] = useState<Route>({ kind: "home" });
  // The SuperAgent opens where it lives: the page to the right, not a session in the stack.
  const startsOnSuper = sessionById(hub, initialSession)?.role === "super";
  const [sessionId, setSessionId] = useState(startsOnSuper ? undefined : initialSession);
  const [drawer, setDrawer] = useState(false);
  const [superOpen, setSuperOpen] = useState(startsOnSuper);
  const session = sessionById(hub, sessionId);
  const open: OpenSession = (id) => {
    if (sessionById(hub, id)?.role === "super") setSuperOpen(true);
    else setSessionId(id);
  };
  const home = () => setRoute({ kind: "home" });

  const routePage =
    route.kind === "waiting" ? (
      <WaitingPage onOpen={open} onBack={home} short={short} />
    ) : route.kind === "solo" ? (
      <SoloPage onOpen={open} onBack={home} short={short} />
    ) : route.kind === "project" ? (
      <ProjectPage project={route.id} onOpen={open} onBack={home} short={short} />
    ) : route.kind === "machine" ? (
      <MachinePage name={route.name} onOpen={open} onBack={home} short={short} />
    ) : route.kind === "manage" ? (
      <ManagePage onBack={home} short={short} />
    ) : null;

  const main = (
    <div className="relative h-full min-h-0">
      <Layer hidden={route.kind !== "home" || Boolean(session)}>
        <FoldHome short={short} onOpen={open} onRoute={setRoute} onDrawer={() => setDrawer(true)} onSuper={() => setSuperOpen(true)} />
      </Layer>
      {routePage ? (
        <Layer over hidden={Boolean(session)}>
          {routePage}
        </Layer>
      ) : null}
      {session ? (
        <Layer over>
          <FoldSession session={session} short={short} onBack={() => setSessionId(undefined)} onOpen={open} onAllWaiting={() => {
            setSessionId(undefined);
            setRoute({ kind: "waiting" });
          }} />
        </Layer>
      ) : null}
    </div>
  );

  const fromProject = session && session.role !== "super" && session.project ? session.project : undefined;
  return (
    <div className="h-dvh bg-bg">
      <FoldOverlay
        open={superOpen}
        onOpenChange={setSuperOpen}
        disabled={drawer}
        main={main}
        aside={
          <SuperAgentPane
            project={fromProject}
            headerActions={<IconButton icon={CloseIcon} label="收起 SuperAgent" hint={DECK_SHORTCUT_HINT} onClick={() => setSuperOpen(false)} />}
          />
        }
      />
      <NavDrawer open={drawer} onOpenChange={setDrawer} onRoute={setRoute} />
    </div>
  );
}

function FoldHome({
  short,
  onOpen,
  onRoute,
  onDrawer,
  onSuper,
}: {
  short: boolean;
  onOpen: OpenSession;
  onRoute: (route: Route) => void;
  onDrawer: () => void;
  onSuper: () => void;
}) {
  const hub = useHub();
  const root = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const right = useHold();
  const queue = useWaitingQueue({ held, root });
  const home = keeperHome(hub);
  const keepers = useSteadyList(home.keepers, (s) => s.id, held);
  const [allWaiting, setAllWaiting] = useState(false);
  const shown = allWaiting ? queue.waiting : queue.waiting.slice(0, WAITING_SHOWN);
  const more = queue.waiting.length - shown.length;
  const leaders = hub.sessions.filter((s) => s.role === "leader" && isListed(s));
  const nothingAtAll = hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <HomeBar short={short} summary={nowSummary(hub, { waiting: queue.waiting.length })} onDrawer={onDrawer} onSuper={onSuper} />
      <ConnectionLine />
      <div className="flex min-h-0 flex-1 border-t border-border">
        <section aria-label="要你管的" className="flex min-h-0 w-1/2 min-w-0 flex-col border-r border-border">
          <div ref={root} {...bind} className="min-h-0 flex-1 overflow-y-auto px-3 pb-4">
            <div className="flex flex-col gap-3">
              {shown.length ? (
                <section aria-label="等你" className="flex flex-col gap-3">
                  <SectionHeader inset title="等你" count={queue.waiting.length} />
                  {shown.map((s) => {
                    const data = queue.dataFor(s);
                    return (
                      <div key={s.id} data-waiting={s.id}>
                        <WaitingCard data={data} onOpen={() => onOpen(s.id)} onAnswer={queue.answerOn(s, data)} />
                      </div>
                    );
                  })}
                  {more > 0 ? (
                    <Card padding="none">
                      <ListRow title={`还有 ${more} 件`} chevron label={`还有 ${more} 件等你，在这里展开`} onOpen={() => setAllWaiting(true)} />
                    </Card>
                  ) : null}
                </section>
              ) : nothingAtAll ? null : (
                <p className="px-1 pt-3 text-sm text-secondary">都在自己跑，没有等你的</p>
              )}
              {keepers.length ? (
                <section aria-label="仓库" className="flex flex-col gap-3">
                  <SectionHeader inset title="仓库" count={keepers.length} />
                  <Card padding="none">
                    <ul className="divide-y divide-border">
                      {keepers.map((k) => (
                        <li key={k.id}>
                          <KeeperRow data={keeperRow(hub, k)} onOpen={() => onOpen(k.id)} />
                        </li>
                      ))}
                    </ul>
                  </Card>
                </section>
              ) : null}
              {home.solo.length ? (
                <Card padding="none">
                  <ListRow title={`独行 · ${home.solo.length} 个会话`} chevron label={`独行，${home.solo.length} 个会话`} onOpen={() => onRoute({ kind: "solo" })} />
                </Card>
              ) : null}
              {nothingAtAll ? <EmptyState title="还没有会话" detail="在下面跟 Keeper 说一件事，它会拆成任务、开会话。" /> : null}
            </div>
          </div>
          <QuickDispatch onOpen={onOpen} />
        </section>
        <section aria-label="在跑的 Leader" {...right.bind} className="min-h-0 w-1/2 min-w-0 overflow-y-auto px-3 pb-4">
          <LeaderColumn leaders={leaders} held={right.held} onOpen={onOpen} />
        </section>
      </div>
    </div>
  );
}

/** Every running Leader, by project; a project's name is said once, in its group's title (0.4). */
function LeaderColumn({ leaders, held, onOpen }: { leaders: Session[]; held: boolean; onOpen: OpenSession }) {
  const steady = useSteadyList(
    [...leaders].sort((a, b) => a.project.localeCompare(b.project) || a.startedAt - b.startedAt),
    (s) => s.id,
    held,
  );
  if (steady.length === 0) return <p className="px-1 pt-4 text-sm text-secondary">没有在跑的 Leader</p>;
  const groups: Array<{ project: string; list: Session[] }> = [];
  for (const l of steady) {
    const last = groups.at(-1);
    if (last?.project === l.project) last.list.push(l);
    else groups.push({ project: l.project, list: [l] });
  }
  return (
    <div className="flex flex-col gap-3">
      {groups.map((g, i) => (
        <section key={g.project} aria-label={`${g.project} 在跑的 Leader`} className="flex flex-col gap-3">
          <SectionHeader inset title={g.project} count={g.list.length} trailing={i === 0 ? "在跑的 Leader" : undefined} />
          {g.list.map((l) => (
            <LeaderTile key={l.id} leader={l} onOpen={() => onOpen(l.id)} />
          ))}
        </section>
      ))}
    </div>
  );
}

/** A session on the Fold: the conversation, and the context rail beside it (19-agy F3). */
function FoldSession({ session, short, onBack, onOpen, onAllWaiting }: { session: Session; short: boolean; onBack: () => void; onOpen: OpenSession; onAllWaiting: () => void }) {
  return (
    <div className="flex h-full min-h-0">
      <div className="min-w-0 flex-1">
        <SessionView
          key={session.id}
          sessionId={session.id}
          onBack={onBack}
          onOpenSession={onOpen}
          compactControls="auto"
          shortHeader={short}
          // The rail lists the Workers; a Worker's own page keeps its banner (11.3).
          teamTab={session.role === "worker"}
        />
      </div>
      <FoldRail session={session} onOpen={onOpen} onAllWaiting={onAllWaiting} />
    </div>
  );
}
