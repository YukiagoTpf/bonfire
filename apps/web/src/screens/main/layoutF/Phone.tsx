import { useRef, useState, type ReactNode } from "react";

import { useHold, useSteadyList } from "@/app/useSteadyList";
import { useHub } from "@/model/hub";
import { keeperHome, nowSummary, sessionById } from "@/model/selectors";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { SidebarIcon, SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { SectionHeader } from "@/ui/SectionHeader";
import { DECK_SHORTCUT_HINT, SwipeDeck } from "@/ui/SwipeDeck";

import { WaitingCard } from "../../cards/WaitingCard";
import { SessionView } from "../../session/SessionView";
import { ConnectionLine, type OpenSession } from "../parts";
import { MachinePage, ManagePage, NavDrawer, ProjectPage, SoloPage, WaitingPage, type Route } from "./Pages";
import { PulseCard } from "./PulseCard";
import { QuickDispatch } from "./QuickDispatch";
import { SuperAgentPane } from "./SuperAgentPane";
import { useShort } from "./useForm";
import { useWaitingQueue } from "./useWaitingQueue";

/** 等你 on the phone's home before 「还有 N 件 ›」 (19-pick F). */
const WAITING_SHOWN = 2;

/**
 * Layout F on a phone (19-pick F, 19-agy M2 with 19-claude P1): no tab
 * bar. 「现在」 is the home: 等你 stacked, two at most; a 仓库脉搏卡 per
 * Keeper with its running Leaders; and, always at the foot, 「跟 Keeper
 * 说」 with a project chip. 项目, 电脑 and 管理 are in a drawer from the top
 * left. The SuperAgent is the page to the right of whatever shows: a left
 * swipe on the home or a session brings it in (SwipeDeck pager).
 *
 * Pages stack over the home and leave it mounted, so its scroll and the
 * draft in the quick-dispatch line survive a visit to a session.
 */
export function PhoneLayout({ initialSession }: { initialSession?: string }) {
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
        <PhoneHome short={short} onOpen={open} onRoute={setRoute} onDrawer={() => setDrawer(true)} onSuper={() => setSuperOpen(true)} />
      </Layer>
      {routePage ? (
        <Layer over hidden={Boolean(session)}>
          {routePage}
        </Layer>
      ) : null}
      {session ? (
        <Layer over>
          <SessionView key={session.id} sessionId={session.id} onBack={() => setSessionId(undefined)} onOpenSession={open} compactControls="auto" shortHeader={short} />
        </Layer>
      ) : null}
    </div>
  );

  const fromProject = session && session.role !== "super" && session.project ? session.project : undefined;
  return (
    <div className="h-dvh bg-bg">
      <SwipeDeck
        mode="pager"
        open={superOpen}
        onOpenChange={setSuperOpen}
        disabled={drawer}
        mainLabel={session ? "会话" : "现在"}
        main={main}
        aside={<SuperAgentPane project={fromProject} onBack={() => setSuperOpen(false)} />}
      />
      <NavDrawer open={drawer} onOpenChange={setDrawer} onRoute={setRoute} />
    </div>
  );
}

/** A page in the stack: covered ones stay mounted but inert and out of the reading order (10.3). */
export function Layer({ hidden = false, over = false, children }: { hidden?: boolean; over?: boolean; children: ReactNode }) {
  return (
    // Each layer is its own stacking context: a card's raised buttons must not show through the page above it.
    <div inert={hidden} aria-hidden={hidden ? true : undefined} className={over ? "absolute inset-0 isolate z-10 bg-bg" : "isolate h-full min-h-0"}>
      {children}
    </div>
  );
}

/** The home's top bar: the drawer on the left, 「现在」 and its summary, the SuperAgent on the right. */
export function HomeBar({ short, summary, onDrawer, onSuper }: { short: boolean; summary: string; onDrawer: () => void; onSuper: () => void }) {
  return (
    <header className={short ? "flex min-h-12 items-center gap-1 px-2 py-1" : "flex min-h-14 items-center gap-1 px-2 py-2"}>
      <IconButton icon={SidebarIcon} label="打开项目、电脑和管理" onClick={onDrawer} />
      <div className="flex min-w-0 flex-1 flex-col px-1">
        <h1 className="text-base font-medium text-text">现在</h1>
        {summary ? <span className="truncate text-xs text-secondary">{summary}</span> : null}
      </div>
      <IconButton icon={SuperAgentIcon} label="打开 SuperAgent" hint={DECK_SHORTCUT_HINT} onClick={onSuper} />
    </header>
  );
}

function PhoneHome({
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
  // Nothing moves under the user's hand (7.10): one hold for the whole page.
  const { held, bind } = useHold();
  const queue = useWaitingQueue({ held, root });
  const home = keeperHome(hub);
  const keepers = useSteadyList(home.keepers, (s) => s.id, held);
  const shown = queue.waiting.slice(0, WAITING_SHOWN);
  const more = queue.waiting.length - shown.length;
  const nothingAtAll = hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <HomeBar short={short} summary={nowSummary(hub, { waiting: queue.waiting.length })} onDrawer={onDrawer} onSuper={onSuper} />
      <ConnectionLine />
      <div ref={root} {...bind} data-held={held ? "" : undefined} className="min-h-0 flex-1 overflow-y-auto px-3 pb-4">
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
                  <ListRow title={`还有 ${more} 件`} chevron label={`还有 ${more} 件等你`} onOpen={() => onRoute({ kind: "waiting" })} />
                </Card>
              ) : null}
            </section>
          ) : nothingAtAll ? null : (
            <p className="px-1 pt-3 text-sm text-secondary">都在自己跑，没有等你的</p>
          )}

          {keepers.length ? (
            <section aria-label="仓库" className="flex flex-col gap-3">
              <SectionHeader inset title="仓库" count={keepers.length} />
              {keepers.map((k) => (
                <PulseCard key={k.id} keeper={k} held={held} onOpen={onOpen} onMore={() => onRoute({ kind: "project", id: k.project })} />
              ))}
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
    </div>
  );
}
