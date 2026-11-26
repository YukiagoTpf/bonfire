import { useRef, useState } from "react";

import { useHold, useSteadyList } from "@/app/useSteadyList";
import { keeperRow } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { keeperHome, keeperName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { LineInput } from "@/ui/LineInput";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";

import { StateText } from "../../cards/StateText";
import { WaitingCard } from "../../cards/WaitingCard";
import { NoSessions, type OpenSession } from "../parts";
import { fleetBranches } from "./FleetTree";
import { LeaderTable } from "./LeaderTable";
import { useWaiting } from "./useWaiting";

/** Cards shown before 「全部 N 件」: two rows of three. */
const BAND_FOLD_AFTER = 6;
/** Keeper cards shown before 「全部 N 个」: one row. */
const KEEPERS_FOLD_AFTER = 3;

/**
 * The desktop's home, 「态势台」 (19-agy P1): a band of 等你 cards answered
 * in place; the Keepers as cards, each with a line to dispatch to it;
 * the Leader table; 独行 in one row. Nothing here needs a page opened.
 */
export function Overview({ onOpen, onSolo, onAskKeeper }: { onOpen: OpenSession; onSolo: () => void; onAskKeeper: () => void }) {
  const hub = useHub();
  const home = keeperHome(hub);
  const container = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const { waiting, dataFor, answerOn } = useWaiting({ held, root: container, announce: true });
  const keepers = useSteadyList(home.keepers, (s) => s.id, held);
  const [allWaiting, setAllWaiting] = useState(false);
  const [allKeepers, setAllKeepers] = useState(false);
  const leaders = fleetBranches(hub).flatMap((b) => [...b.keepers.flatMap((k) => k.leaders), ...b.orphans]);
  const steadyLeaders = useSteadyList(leaders, (s) => s.id, held);
  const shownWaiting = allWaiting ? waiting : waiting.slice(0, BAND_FOLD_AFTER);
  const shownKeepers = allKeepers ? keepers : keepers.slice(0, KEEPERS_FOLD_AFTER);
  const nothingAtAll = hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);

  return (
    <div ref={container} {...bind} className="h-full min-h-0 overflow-y-auto">
      <div className="@container mx-auto flex max-w-7xl flex-col gap-6 px-6 pt-2 pb-8">
        {waiting.length ? (
          <section aria-label="等你" className="flex flex-col gap-2">
            <SectionHeader
              inset
              title="等你"
              count={waiting.length}
              trailing={
                waiting.length > BAND_FOLD_AFTER ? (
                  <Button size="sm" variant="ghost" onClick={() => setAllWaiting((v) => !v)}>
                    {allWaiting ? "收起等你" : `显示全部 ${waiting.length} 件`}
                  </Button>
                ) : undefined
              }
            />
            <div className="grid gap-3 @3xl:grid-cols-2 @5xl:grid-cols-3">
              {shownWaiting.map((s) => {
                const data = dataFor(s);
                return (
                  <div key={s.id} data-waiting={s.id}>
                    <WaitingCard data={data} onOpen={() => onOpen(s.id)} onAnswer={answerOn(s, data)} />
                  </div>
                );
              })}
            </div>
          </section>
        ) : null}

        {keepers.length ? (
          <section aria-label="Keeper" className="flex flex-col gap-2">
            <SectionHeader
              inset
              title="Keeper"
              count={keepers.length}
              trailing={
                keepers.length > KEEPERS_FOLD_AFTER ? (
                  <Button size="sm" variant="ghost" onClick={() => setAllKeepers((v) => !v)}>
                    {allKeepers ? "收起 Keeper" : `显示全部 ${keepers.length} 个`}
                  </Button>
                ) : undefined
              }
            />
            <div className="grid gap-3 @3xl:grid-cols-2 @5xl:grid-cols-3">
              {shownKeepers.map((k) => (
                <KeeperCard key={k.id} keeper={k} onOpen={onOpen} />
              ))}
            </div>
          </section>
        ) : null}

        <LeaderTable leaders={steadyLeaders} onOpen={onOpen} />

        {nothingAtAll ? (
          <NoSessions onAskKeeper={onAskKeeper} />
        ) : waiting.length === 0 && leaders.length === 0 ? (
          <p className="px-1 text-sm text-secondary">都在自己跑，没有等你的</p>
        ) : null}

        {home.solo.length ? (
          <Card padding="none">
            <ListRow title={`独行 · ${home.solo.length} 个会话`} chevron label={`独行，${home.solo.length} 个会话`} onOpen={onSolo} />
          </Card>
        ) : null}
      </div>
    </div>
  );
}

/**
 * A Keeper as a card (19-agy P1's corridor): who and where, its state,
 * what it is on, its Leaders' faces; and a line to tell it something,
 * Enter to send (3.6), without leaving the page. The card opens its
 * conversation; the line is its own control.
 */
function KeeperCard({ keeper, onOpen }: { keeper: Session; onOpen: OpenSession }) {
  const hub = useHub();
  const transport = useTransport();
  const data = keeperRow(hub, keeper);
  const name = keeperName(hub, keeper);
  const [draft, setDraft] = useState("");
  const [result, setResult] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  return (
    <Card
      onOpen={() => onOpen(keeper.id)}
      label={`${name}，${data.state.text}${data.state.detail ? `，${data.state.detail}` : ""}`}
      footer={
        <div className="flex flex-col gap-2">
          <LineInput
            value={draft}
            onChange={setDraft}
            placeholder={`跟 ${keeper.project} Keeper 说`}
            sendLabel={`发给 ${name}`}
            onSend={(text) => {
              setResult(null);
              transport.send(keeper.id, text).then(
                () => setResult({ tone: "done", text: `已发给 ${name}` }),
                (e: unknown) => {
                  setDraft(text);
                  setResult({ tone: "error", text: `没发出去：${e instanceof Error ? e.message : String(e)}` });
                },
              );
            }}
          />
          {result ? (
            <Notice tone={result.tone} onDismiss={() => setResult(null)}>
              {result.text}
            </Notice>
          ) : null}
        </div>
      }
    >
      <div className="flex min-w-0 items-start gap-3">
        <ProjectAvatar project={data.project} />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <p className="flex min-w-0 flex-wrap items-baseline gap-x-1.5">
            <span className="min-w-0 truncate text-base font-medium text-text">{data.name}</span>
            {data.where ? <span className="shrink-0 text-sm text-secondary">· {data.where}</span> : null}
          </p>
          <StateText state={data.state} />
          <p className="truncate text-sm text-secondary">{data.words || " "}</p>
        </div>
        {data.faces.length ? (
          <span aria-hidden className="flex shrink-0 items-center gap-1">
            {data.faces.map((face) => (
              <SessionAvatar key={face.id} project={face.project} agent={face.agent} emoji={face.emoji} size="xs" badge={false} />
            ))}
            {data.moreFaces ? <span className="text-xs text-secondary">+{data.moreFaces}</span> : null}
          </span>
        ) : null}
      </div>
    </Card>
  );
}
