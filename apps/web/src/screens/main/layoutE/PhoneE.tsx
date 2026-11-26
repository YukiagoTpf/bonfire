import { useRef, useState, type ReactNode } from "react";

import { useHold, useSteadyList } from "@/app/useSteadyList";
import { useHub } from "@/model/hub";
import { keeperHome, keeperName, nowSummary, sessionById, sessionName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { CountBadge } from "@/ui/CountBadge";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { SwipeDeck, type SwipeDeckHandle } from "@/ui/SwipeDeck";

import { SessionView } from "../../session/SessionView";
import { AskKeeperSheet } from "../AskKeeperSheet";
import { AppBar, NoSessions, ProjectTree, type OpenSession } from "../parts";
import { KeeperDispatchRow, LeaderTwoLine, MachinesList, PageTitle, SoloList, SuperAgentPage, SuperButton } from "./pieces";
import { QuickSend, type Sent } from "./QuickSend";
import { TABS, type Tab } from "./tabs";
import { useWaiting } from "./useWaiting";
import { WaitingStrip } from "./WaitingStrip";


/**
 * Layout E on a phone (19-agy M1): the bottom tabs 现在 / 项目 / 电脑;
 * 「现在」 is 等你 as a strip of cards, the Keepers with a dispatch button
 * each, and the running Leaders in two lines. A session opens over the
 * tabs, which stay as they were underneath (scroll, drafts). The
 * SuperAgent is one page to the right of wherever the user is: a left
 * swipe, or the header's button.
 */
export function PhoneE({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const [tab, setTab] = useState<Tab>("now");
  const [openId, setOpenId] = useState<string | undefined>(initialSession);
  const [asking, setAsking] = useState(false);
  const [superOpen, setSuperOpen] = useState(false);
  const deck = useRef<SwipeDeckHandle>(null);
  const session = sessionById(hub, openId);
  const waitingCount = keeperHome(hub).waiting.length;
  const superButton = <SuperButton open={superOpen} onClick={() => deck.current?.toggle()} />;

  const main = (
    <div className="relative h-full min-h-0">
      <div inert={Boolean(session)} aria-hidden={session ? true : undefined} className="flex h-full min-h-0 flex-col bg-bg">
        <div className="min-h-0 flex-1">
          {tab === "now" ? (
            <NowPage onOpen={setOpenId} superButton={superButton} onAskKeeper={() => setAsking(true)} />
          ) : tab === "projects" ? (
            <div className="flex h-full min-h-0 flex-col">
              <PageTitle title="项目" />
              <div className="min-h-0 flex-1 overflow-y-auto">
                <ProjectTree onOpen={setOpenId} />
              </div>
            </div>
          ) : (
            <div className="flex h-full min-h-0 flex-col">
              <PageTitle title="电脑" />
              <div className="min-h-0 flex-1 overflow-y-auto">
                <MachinesList />
              </div>
            </div>
          )}
        </div>
        <TabBar tab={tab} onChange={setTab} waiting={waitingCount} />
      </div>
      {session ? (
        <div className="absolute inset-0 z-10 bg-bg">
          <SessionView
            key={session.id}
            sessionId={session.id}
            teamTab={false}
            compactControls="auto"
            onBack={() => setOpenId(undefined)}
            onOpenSession={setOpenId}
            headerActions={superButton}
          />
        </div>
      ) : null}
    </div>
  );

  return (
    <div className="h-dvh bg-bg">
      <SwipeDeck
        ref={deck}
        mode="pager"
        open={superOpen}
        onOpenChange={setSuperOpen}
        disabled={asking}
        mainLabel={session ? sessionName(session) : TABS.find((t) => t.value === tab)?.label}
        main={main}
        aside={<SuperAgentPage fromProject={session && session.role !== "super" ? session.project || undefined : undefined} onBack={() => deck.current?.close()} />}
      />
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={setOpenId} />
    </div>
  );
}

/** The bottom tabs (iOS TabView, Android NavigationBar): icon over word, 等你's count on 「现在」. */
function TabBar({ tab, onChange, waiting }: { tab: Tab; onChange: (tab: Tab) => void; waiting: number }) {
  return (
    <nav aria-label="标签页" className="flex shrink-0 border-t border-border bg-surface">
      {TABS.map((t) => {
        const IconGlyph = t.icon;
        const current = t.value === tab;
        return (
          <button
            key={t.value}
            type="button"
            aria-current={current ? "page" : undefined}
            aria-label={t.value === "now" && waiting ? `${t.label}，${waiting} 件等你` : t.label}
            onClick={() => onChange(t.value)}
            className={cn(
              "relative flex min-h-13 flex-1 cursor-pointer flex-col items-center justify-center gap-0.5 text-xs outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
              current ? "text-text" : "text-secondary",
            )}
          >
            <span className="relative">
              <IconGlyph aria-hidden className="size-5" fill={current && t.value === "now" ? "currentColor" : "none"} />
              {t.value === "now" && waiting ? (
                <span className="absolute -top-1.5 left-3.5">
                  <CountBadge count={waiting} label={`${waiting} 件等你`} />
                </span>
              ) : null}
            </span>
            <span>{t.label}</span>
          </button>
        );
      })}
    </nav>
  );
}

/** A project's running Leaders on the phone: three shown, then 「还有 N 个」 (19-agy M1). */
const PHONE_FOLD_AFTER = 3;

/**
 * 「现在」 (19-agy M1), from the top: 等你 as a strip, the Keepers (each with
 * its dispatch button), the running Leaders by project in two lines,
 * then 独行 in one row. The dispatch box opens at the foot of the page,
 * over the tabs' edge, and the page stays where it was.
 */
function NowPage({ onOpen, superButton, onAskKeeper }: { onOpen: OpenSession; superButton: ReactNode; onAskKeeper: () => void }) {
  const hub = useHub();
  const home = keeperHome(hub);
  const container = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const { waiting, dataFor, answerOn } = useWaiting({ held, root: container, announce: true });
  const keepers = useSteadyList(home.keepers, (s) => s.id, held);
  const [dispatch, setDispatch] = useState<Session | null>(null);
  const [sent, setSent] = useState<Sent | null>(null);
  const [solo, setSolo] = useState(false);
  const [unfolded, setUnfolded] = useState<ReadonlySet<string>>(new Set());

  if (solo) return <SoloList onOpen={onOpen} onBack={() => setSolo(false)} backLabel="回到现在" />;

  const nothingAtAll = hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);
  const calm = waiting.length === 0 && home.leaderGroups.length === 0;
  const sentTo = sent ? sessionById(hub, sent.keeperId) : undefined;

  return (
    <div className="flex h-full min-h-0 flex-col">
      <AppBar title="现在" trailing={superButton} onAskKeeper={onAskKeeper} summary={nowSummary(hub, { waiting: waiting.length })} />
      <div ref={container} {...bind} className="min-h-0 flex-1 overflow-y-auto pb-6">
        <WaitingStrip waiting={waiting} dataFor={dataFor} answerOn={answerOn} onOpen={onOpen} />

        <div className="flex flex-col gap-3 px-3">
          {keepers.length ? (
            <section aria-label="Keeper" className="flex flex-col gap-2">
              <SectionHeader inset title="Keeper" count={keepers.length} />
              <Card padding="none">
                <ul className="divide-y divide-border">
                  {keepers.map((k) => (
                    <li key={k.id}>
                      <KeeperDispatchRow
                        keeper={k}
                        selected={dispatch?.id === k.id}
                        onOpen={onOpen}
                        onDispatch={(keeper) => {
                          setSent(null);
                          setDispatch(keeper);
                        }}
                      />
                    </li>
                  ))}
                </ul>
              </Card>
            </section>
          ) : null}

          {home.leaderGroups.map((group, index) => {
            const all = unfolded.has(group.project);
            const shown = all ? group.leaders : group.leaders.slice(0, PHONE_FOLD_AFTER);
            const more = group.leaders.length - shown.length;
            return (
              <section key={group.project} aria-label={`${group.project} 在跑的 Leader`} className="flex flex-col gap-2">
                <SectionHeader inset title={group.project} trailing={index === 0 ? "在跑的 Leader" : undefined} />
                <Card padding="none">
                  <ul className="divide-y divide-border">
                    {shown.map((l) => (
                      <li key={l.id}>
                        <LeaderTwoLine leader={l} onOpen={onOpen} />
                      </li>
                    ))}
                    {more > 0 ? (
                      <li>
                        <ListRow
                          title={`还有 ${more} 个`}
                          chevron
                          label={`${group.project} 还有 ${more} 个 Leader`}
                          onOpen={() => setUnfolded((now) => new Set(now).add(group.project))}
                        />
                      </li>
                    ) : null}
                  </ul>
                </Card>
              </section>
            );
          })}

          {nothingAtAll ? (
            <NoSessions onAskKeeper={onAskKeeper} />
          ) : calm ? (
            <p className="px-1 pt-3 text-sm text-secondary">都在自己跑，没有等你的</p>
          ) : null}

          {home.solo.length ? (
            <div className="pt-3">
              <Card padding="none">
                <ListRow title={`独行 · ${home.solo.length} 个会话`} chevron label={`独行，${home.solo.length} 个会话`} onOpen={() => setSolo(true)} />
              </Card>
            </div>
          ) : null}
        </div>
      </div>
      {sent && sentTo ? (
        <div className="border-t border-border bg-surface px-3 py-2">
          <Notice tone="done" onOpen={() => onOpen(sent.keeperId)} onDismiss={() => setSent(null)}>
            {`已发给 ${keeperName(hub, sentTo)}`}
          </Notice>
        </div>
      ) : null}
      {dispatch ? (
        <QuickSend
          key={dispatch.id}
          keeper={dispatch}
          onClose={() => setDispatch(null)}
          onSent={(next) => {
            setDispatch(null);
            setSent(next);
          }}
        />
      ) : null}
    </div>
  );
}
