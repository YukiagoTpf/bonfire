import { useEffect, useState } from "react";

import { keeperRow } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { leaderStatus, leaderStatusSpoken, ALL_LEADER_STATUS_PARTS } from "@/model/leaderStatus";
import { keeperHome, keeperState } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { Disclosure } from "@/ui/Disclosure";
import { ForwardIcon, InterjectIcon, StopIcon, TodoIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";
import { SectionHeader } from "@/ui/SectionHeader";

import { CardTimeText, StateText } from "../../cards/StateText";
import { INTERJECTED_WORDS, InterjectInput, type Interjected } from "../layoutE/InterjectInput";
import { ConnectionLine, type OpenSession } from "../parts";
import { AskPanel } from "./AskPanel";
import { leaderGroups, NoSessionsH, nothingAtAll } from "./Home";
import { H_NAMES, nameOf, smithName } from "./names";
import { Rise, useArrived } from "./Rise";
import { AskDot, SoloRow, type AskControls } from "./rows";
import { HOME_PAGE } from "./TopBar";
import { ANSWERED_MS, askLine, askSpoken, asksUser } from "./useAsks";

/** Smith cards shown before 「显示全部」: one row. */
const SMITHS_FOLD_AFTER = 3;

/**
 * The desktop's home (layout H; layout E's 态势台 without its 等你 band):
 * a row of Smith cards, each with a line to dispatch to it; under them
 * the Leader monitor, one row each, with 插话, 中断 and 打开 in the row.
 * What asks has a red dot on its own card or row and opens right there.
 * `filter`: one project only (the sidebar's 仓库).
 */
export function PcBoard({ asks, filter, onOpen, onDispatch }: { asks: AskControls; filter: string | null; onOpen: OpenSession; onDispatch: () => void }) {
  const hub = useHub();
  const home = keeperHome(hub);
  const keepers = home.keepers.filter((k) => !filter || k.project === filter);
  const leaders = leaderGroups(hub, filter).flatMap((g) => g.leaders);
  const solo = home.solo.filter((s) => !filter || s.project === filter);
  const soloAll = hub.sessions.filter((s) => s.role === "solo" && asksUser(s) && (!filter || s.project === filter));
  const [allSmiths, setAllSmiths] = useState(false);
  // A Smith that asks is never folded away: its red dot must show.
  const shownSmiths = allSmiths ? keepers : keepers.filter((k, i) => i < SMITHS_FOLD_AFTER || asksUser(k));
  const arrived = useArrived(HOME_PAGE);

  return (
    <div className="h-full min-h-0 overflow-y-auto">
      <ConnectionLine />
      <div className="@container mx-auto flex max-w-7xl flex-col gap-6 px-6 pt-4 pb-8">
        {nothingAtAll(hub) ? <NoSessionsH onDispatch={onDispatch} /> : null}
        {keepers.length ? (
          <Rise arrived={arrived} index={0}>
            <section aria-label="Smith" className="flex flex-col gap-2">
              <SectionHeader
                inset
                title="Smith"
                trailing={
                  keepers.length > SMITHS_FOLD_AFTER ? (
                    <Button size="sm" variant="ghost" onClick={() => setAllSmiths((v) => !v)}>
                      {allSmiths ? "收起 Smith" : `显示全部 ${keepers.length} 个`}
                    </Button>
                  ) : undefined
                }
              />
              <div className="grid items-start gap-3 @3xl:grid-cols-2 @5xl:grid-cols-3">
                {shownSmiths.map((k) => (
                  <SmithCard key={k.id} keeper={k} asks={asks} onOpen={onOpen} />
                ))}
              </div>
            </section>
          </Rise>
        ) : null}

        <Rise arrived={arrived} index={1}>
          <LeaderTable leaders={leaders} asks={asks} onOpen={onOpen} />
        </Rise>

        {solo.length || soloAll.length ? (
          <Card padding="none" elevated>
            <div className="px-2 py-1">
              <Disclosure
                defaultOpen={soloAll.length > 0}
                summary={
                  <span className="inline-flex items-center gap-2">
                    {`独行 · ${new Set([...solo, ...soloAll].map((s) => s.id)).size} 个会话`}
                    {soloAll.length ? <AskDot /> : null}
                  </span>
                }
              >
                <ul className="-mx-2">
                  {[...soloAll, ...solo].map((s) => (
                    <li key={s.id}>
                      <SoloRow session={s} asks={asks} onOpen={onOpen} />
                    </li>
                  ))}
                </ul>
              </Disclosure>
            </div>
          </Card>
        ) : null}
      </div>
    </div>
  );
}

/**
 * A Smith as a card: who and where, its state or, beside a red dot, what
 * it asks; its Leaders' faces; and a line to dispatch to it, Enter to
 * send (3.6). The card opens its conversation, or with a red dot its
 * question right inside it.
 */
function SmithCard({ keeper, asks, onOpen }: { keeper: Session; asks: AskControls; onOpen: OpenSession }) {
  const hub = useHub();
  const transport = useTransport();
  const data = keeperRow(hub, keeper);
  const name = H_NAMES.keeper(keeper.project);
  const ask = asks.askOf(keeper);
  const open = asks.expanded === keeper.id && ask;
  const state = keeperState(hub, keeper);
  const [draft, setDraft] = useState("");
  const [result, setResult] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  return (
    <Card
      elevated
      onOpen={() => (ask ? asks.toggle(keeper.id) : onOpen(keeper.id))}
      label={`${smithName(hub, keeper)}，${ask ? `${askSpoken()}：${askLine(ask.data)}` : state.text}`}
      footer={
        <div className="flex flex-col gap-2">
          <Reveal open={Boolean(open)}>
            {open ? (
              <div className="-mx-4 border-y border-border">
                <AskPanel ask={ask} inset onOpen={() => onOpen(keeper.id)} onClose={asks.collapse} />
              </div>
            ) : null}
          </Reveal>
          <LineInput
            value={draft}
            onChange={setDraft}
            placeholder={`派活给 ${name}`}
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
          <p className="flex min-w-0 flex-wrap items-center gap-x-1.5">
            <span className="min-w-0 truncate text-base font-medium text-text">{name}</span>
            {data.where ? <span className="shrink-0 text-sm text-secondary">· {data.where}</span> : null}
          </p>
          {ask ? (
            // The red dot leads the question, as on the rows.
            <p className="line-clamp-2 text-sm text-secondary">
              <span className="mr-1.5">
                <AskDot inline />
              </span>
              {askLine(ask.data)}
            </p>
          ) : (
            <>
              <StateText state={{ tone: state.tone === "working" ? "working" : "idle", text: state.text }} />
              <p className="truncate text-sm text-secondary">{data.words || " "}</p>
            </>
          )}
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

/**
 * The Leader monitor (layout E's table): every running Leader in one row,
 * 0 steps to see what all of them do: project, goal, what it is on,
 * to-dos, state and time, Workers, lines. In the row: 插话 (a line right
 * under it), 中断 this turn, 打开. A row with a red dot opens its question
 * under it instead of the session. Narrow: the to-dos, then the lines,
 * give way; the words are cut before any number or time (7.8).
 */
function LeaderTable({ leaders, asks, onOpen }: { leaders: Session[]; asks: AskControls; onOpen: OpenSession }) {
  const [talking, setTalking] = useState<string | undefined>();
  if (leaders.length === 0) return null;
  return (
    <section aria-label="在跑的 Leader" className="flex flex-col gap-2">
      <SectionHeader inset title="在跑的 Leader" count={leaders.length} />
      <div className="@container overflow-hidden rounded-xl border border-border bg-surface shadow-card">
        <div aria-hidden className="flex items-center gap-3 border-b border-border px-4 py-2 text-xs text-secondary">
          <span className="w-32 shrink-0">项目</span>
          <span className="min-w-0 flex-1">目标</span>
          <span className="min-w-0 flex-1">在做</span>
          <span className="w-14 shrink-0 @max-4xl:hidden">待办</span>
          <span className="w-32 shrink-0">状态</span>
          <span className="w-16 shrink-0">队伍</span>
          <span className="w-24 shrink-0 @max-3xl:hidden">改动</span>
          <span className="w-28 shrink-0" />
        </div>
        <ul className="divide-y divide-border">
          {leaders.map((l) => (
            <LeaderTableRow key={l.id} leader={l} asks={asks} talking={talking === l.id} onTalk={(on) => setTalking(on ? l.id : undefined)} onOpen={onOpen} />
          ))}
        </ul>
      </div>
    </section>
  );
}

function LeaderTableRow({ leader, asks, talking, onTalk, onOpen }: { leader: Session; asks: AskControls; talking: boolean; onTalk: (on: boolean) => void; onOpen: OpenSession }) {
  const hub = useHub();
  const transport = useTransport();
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [said, setSaid] = useState<Interjected | "stopped" | null>(null);
  useEffect(() => {
    if (!said) return;
    const timer = setTimeout(() => setSaid(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [said]);
  const status = leaderStatus(leader, hub.now);
  const name = nameOf(leader);
  const ask = asks.askOf(leader);
  const open = asks.expanded === leader.id && ask;
  const working = leader.attention === "working";
  const word = ATTENTION_WORD[leader.attention];
  const spoken = leaderStatusSpoken(status, new Set(ALL_LEADER_STATUS_PARTS));
  const at = leader.escalation?.at ?? leader.updatedAt;
  return (
    <li data-row={leader.id}>
      <div className={cn("relative flex min-h-12 items-center gap-3 px-4 py-2 transition-colors duration-fast", open ? "bg-selected" : "hover:bg-hover")}>
        <button
          type="button"
          aria-label={`${name}，${leader.project}，${ask ? `${askSpoken()}：${askLine(ask.data)}` : `${word}${spoken ? `，${spoken}` : ""}`}`}
          aria-expanded={ask ? Boolean(open) : undefined}
          onClick={() => (ask ? asks.toggle(leader.id) : onOpen(leader.id))}
          className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        />
        <span aria-hidden className="pointer-events-none flex w-32 shrink-0 items-center gap-2">
          <ProjectAvatar project={leader.project} size="xs" />
          <span className="min-w-0 truncate text-xs text-secondary">{leader.project}</span>
        </span>
        <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 items-center gap-2">
          <SessionAvatar project={leader.project} agent={leader.agent} emoji={leader.emoji} size="sm" />
          <span className="min-w-0 truncate text-sm text-text">{name}</span>
        </span>
        <span aria-hidden className="pointer-events-none min-w-0 flex-1 truncate text-xs text-secondary">
          {ask ? askLine(ask.data) : status.doing}
        </span>
        <span aria-hidden className="pointer-events-none flex w-14 shrink-0 items-center gap-0.5 text-xs text-secondary tabular-nums @max-4xl:hidden">
          {status.todos ? (
            <>
              <TodoIcon className="size-3.5 shrink-0" />
              {status.todos.done}/{status.todos.total}
            </>
          ) : null}
        </span>
        <span aria-hidden className="pointer-events-none flex w-32 shrink-0 items-center gap-1.5 text-xs text-secondary">
          {ask ? (
            <>
              <AskDot />
              <CardTimeText time={{ since: at, now: hub.now, style: "ago" }} />
            </>
          ) : (
            <StateText state={{ tone: ATTENTION_TONE[leader.attention], text: word, time: status.time }} />
          )}
        </span>
        <span aria-hidden className="pointer-events-none w-16 shrink-0 text-xs text-secondary tabular-nums">
          {status.workers ? (
            <>
              {status.workers.total}W{status.workers.failed ? <span className="text-danger"> · {status.workers.failed} 错</span> : null}
            </>
          ) : null}
        </span>
        <span aria-hidden className="pointer-events-none w-24 shrink-0 text-xs tabular-nums @max-3xl:hidden">
          {status.lines ? (
            <>
              <span className="text-diff-added">+{status.lines.added}</span> <span className="text-diff-removed">−{status.lines.removed}</span>
            </>
          ) : null}
        </span>
        <span className="relative z-10 flex w-28 shrink-0 items-center justify-end gap-0.5">
          <IconButton icon={InterjectIcon} label={`插话给「${name}」`} aria-expanded={talking} variant={talking ? "secondary" : "ghost"} onClick={() => onTalk(!talking)} />
          {leader.caps.interrupt ? (
            <IconButton
              icon={StopIcon}
              label={`中断「${name}」这一轮`}
              disabled={!working}
              busy={stopping}
              onClick={() => {
                setStopping(true);
                setError(null);
                transport
                  .interrupt(leader.id)
                  .then(() => setSaid("stopped"))
                  .catch((e: unknown) => setError(`没中断成：${e instanceof Error ? e.message : String(e)}`))
                  .finally(() => setStopping(false));
              }}
            />
          ) : (
            <span className="size-9" />
          )}
          <IconButton icon={ForwardIcon} label={`打开「${name}」`} onClick={() => onOpen(leader.id)} />
        </span>
      </div>
      <Reveal open={Boolean(open)}>{open ? <AskPanel ask={ask} onOpen={() => onOpen(leader.id)} onClose={asks.collapse} /> : null}</Reveal>
      {talking || said || error ? (
        <div className="flex gap-3 px-4 pb-3">
          <span aria-hidden className="w-32 shrink-0" />
          <div className="flex min-w-0 flex-1 flex-col gap-2">
            {talking ? (
              <InterjectInput
                session={leader}
                onCancel={() => onTalk(false)}
                onSent={(how) => {
                  onTalk(false);
                  setSaid(how);
                }}
              />
            ) : null}
            {said ? <Notice tone="done">{said === "stopped" ? `已中断「${name}」这一轮` : `${INTERJECTED_WORDS[said]}：${name}`}</Notice> : null}
            {error ? (
              <Notice tone="error" onDismiss={() => setError(null)}>
                {error}
              </Notice>
            ) : null}
          </div>
        </div>
      ) : null}
    </li>
  );
}
