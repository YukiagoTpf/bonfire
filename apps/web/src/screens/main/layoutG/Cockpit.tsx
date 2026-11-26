import { useRef, useState, type ReactNode } from "react";

import { useHold } from "@/app/useSteadyList";
import { keeperRow, type AnswerPick, type WaitingCardData } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { keeperHome, lastWords, nowSummary, sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar, SuperAgentAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { ExpandIcon, InspectorIcon, PinIcon, SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { StatusDot } from "@/ui/StatusDot";
import { DECK_SHORTCUT_HINT, SwipeDeck, type SwipeDeckHandle } from "@/ui/SwipeDeck";
import { Tabs } from "@/ui/Tabs";

import { AnsweredLine } from "../../cards/AnsweredLine";
import { AnswerButtons } from "../../cards/AnswerButtons";
import { StateText } from "../../cards/StateText";
import { useCardAnswer } from "../../cards/useCardAnswer";
import { SessionView } from "../../session/SessionView";
import { ConnectionLine } from "../parts";
import { dragSession, LeaderLine, PaneMark } from "./LeaderLine";
import { LeanPane } from "./LeanPane";
import { fleet, repoPages, type RepoPage } from "./model";
import { SuperPane } from "./SuperPane";
import { moveFocusOn, useWaiting } from "./useWaiting";

export type StageMode = "overview" | "single" | "split" | "quad";

const MODES: ReadonlyArray<{ value: StageMode; label: string }> = [
  { value: "overview", label: "总览" },
  { value: "single", label: "单窗" },
  { value: "split", label: "双分屏" },
  { value: "quad", label: "四宫格" },
];

const PANE_SLOTS = ["pane-1", "pane-2", "pane-3", "pane-4"] as const;

const SHOWN: Record<StageMode, number> = { overview: 0, single: 1, split: 2, quad: 4 };

type Panes = [string | undefined, string | undefined, string | undefined, string | undefined];

/** Panes to start with: the session asked for, then the Leaders at work, waiting ones first. */
function firstPanes(sessions: readonly Session[], initial: string | undefined): Panes {
  const leaders = sessions.filter((s) => s.role === "leader" && !s.ended && s.attention !== "archived");
  const order = [...leaders.filter((s) => s.attention === "waiting"), ...leaders.filter((s) => s.attention === "working"), ...leaders];
  const ids = [...new Set([initial, ...order.map((s) => s.id)].filter((id): id is string => Boolean(id)))];
  return [ids[0], ids[1], ids[2], ids[3]];
}

/**
 * Layout G on a PC (19-agy P2, agy note 5): the multi-pane cockpit.
 * Left, 280 px: what waits on the user (a permission that can be undone is
 * allowed in one click), then the Keepers and every Leader at work, two
 * rich lines each, numbered when they sit in a pane. The stage, 1160 px,
 * switches between 总览 (every repo: dispatch to its Keeper, its
 * Leaders), 单窗 (one full session), 双分屏 and 四宫格 (lean monitors).
 * A click on the left pins into the focused pane; a drag pins into the
 * pane it is dropped on. The SuperAgent is a 420 px drawer on ⌘J, which
 * can be pinned beside the stage, or put into a pane.
 */
export function Cockpit({ initialSession, startMode = "split" }: { initialSession?: string; startMode?: StageMode }) {
  const hub = useHub();
  const deck = useRef<SwipeDeckHandle>(null);
  const [mode, setMode] = useState<StageMode>(startMode);
  const [panes, setPanes] = useState<Panes>(() => firstPanes(hub.sessions, initialSession));
  const [focus, setFocus] = useState(0);
  const [superOpen, setSuperOpen] = useState(false);
  const [superPinned, setSuperPinned] = useState(false);
  const pages = repoPages(hub);
  const shown = SHOWN[mode];
  const superId = hub.sessions.find((s) => s.role === "super")?.id;

  /** From the left column: show it. Already in a pane: focus that. In 总览: open it in one pane. */
  const pin = (id: string) => {
    if (mode === "overview") {
      setPanes((p) => [id, p[1], p[2], p[3]].map((x, i) => (i > 0 && x === id ? p[0] : x)) as Panes);
      setFocus(0);
      setMode("single");
      return;
    }
    const at = panes.slice(0, shown).indexOf(id);
    if (at >= 0) {
      setFocus(at);
      return;
    }
    const empty = panes.slice(0, shown).indexOf(undefined);
    const target = empty >= 0 ? empty : Math.min(focus, shown - 1);
    put(target, id);
  };

  /** Puts `id` into pane `target`; if it sat in another pane, the two swap. */
  const put = (target: number, id: string) => {
    setPanes((p) => {
      const next = [...p] as Panes;
      const from = next.indexOf(id);
      if (from >= 0 && from !== target) next[from] = next[target];
      next[target] = id;
      return next;
    });
    setFocus(target);
  };

  const switchMode = (next: StageMode) => {
    setMode(next);
    if (SHOWN[next] && focus >= SHOWN[next]) setFocus(0);
  };

  const clear = (index: number) => setPanes((p) => p.map((x, i) => (i === index ? undefined : x)) as Panes);

  const expand = (index: number) => {
    const id = panes[index];
    if (!id) return;
    put(0, id);
    setMode("single");
  };

  const marks = new Map<string, number>();
  panes.slice(0, shown).forEach((id, i) => {
    if (id) marks.set(id, i);
  });

  const stage = (() => {
    if (mode === "overview") return <Overview pages={pages} marks={marks} onPin={pin} />;
    if (mode === "single") {
      const id = panes[focus] ?? panes[0];
      return id && sessionById(hub, id) ? (
        <SessionView key={id} sessionId={id} teamTab={false} showConnection={false} onOpenSession={pin} />
      ) : (
        <EmptyState title="从左边点一个 Keeper 或 Leader" detail="它会在这里打开；切到双分屏、四宫格可以同时盯几个。" />
      );
    }
    return (
      <div className={cn("grid h-full min-h-0 gap-2 p-2", mode === "quad" ? "grid-cols-2 grid-rows-2" : "grid-cols-2 grid-rows-1")}>
        {PANE_SLOTS.slice(0, shown).map((slot, i) => {
          const id = panes[i];
          return (
            <LeanPane
              // A new session in a pane starts its own scroll.
              key={`${slot}:${id ?? ""}`}
              sessionId={id}
              index={i}
              focused={i === focus}
              onFocus={() => setFocus(i)}
              onExpand={() => expand(i)}
              onClear={() => clear(i)}
              onDropSession={(dropped) => put(i, dropped)}
            />
          );
        })}
      </div>
    );
  })();

  const main = (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-12 shrink-0 items-center gap-3 border-b border-border bg-surface px-4">
        <span className="shrink-0 text-base font-medium text-text">Bonfire</span>
        <Tabs label="主舞台的排法" value={mode} onChange={switchMode} items={MODES} />
        <span className="min-w-0 flex-1 truncate text-xs text-secondary">{nowSummary(hub)}</span>
        <IconButton icon={SuperAgentIcon} label={superOpen ? "收起 SuperAgent" : "打开 SuperAgent"} hint={DECK_SHORTCUT_HINT} onClick={() => deck.current?.toggle()} />
      </header>
      <ConnectionLine />
      <div className="flex min-h-0 flex-1">
        <Fleet pages={pages} marks={marks} superId={superId} onPin={pin} onSuper={() => deck.current?.open()} />
        <main aria-label="主舞台" className="min-w-0 flex-1">
          {stage}
        </main>
      </div>
    </div>
  );

  return (
    <div className="h-dvh">
      <SwipeDeck
        ref={deck}
        mode="drawer"
        pinned={superPinned}
        open={superOpen}
        onOpenChange={setSuperOpen}
        mainLabel="指挥舱"
        main={main}
        aside={
          <SuperPane
            headerActions={
              <>
                {superId && mode !== "overview" ? (
                  <IconButton
                    icon={PinIcon}
                    label={`把 SuperAgent 放进窗格 ${Math.min(focus, Math.max(shown, 1) - 1) + 1}`}
                    onClick={() => {
                      put(Math.min(focus, Math.max(shown, 1) - 1), superId);
                      if (!superPinned) deck.current?.close();
                    }}
                  />
                ) : null}
                <IconButton
                  icon={InspectorIcon}
                  aria-pressed={superPinned}
                  label={superPinned ? "不再把 SuperAgent 钉在旁边" : "把 SuperAgent 钉在旁边"}
                  onClick={() => setSuperPinned((p) => !p)}
                />
              </>
            }
          />
        }
      />
    </div>
  );
}

// --- The left column -----------------------------------------------------

/** The queue shows this many, the rest behind 「还有 N 件」, so the Leaders stay in sight below it. */
const QUEUE_FOLD = 4;

function Fleet({
  pages,
  marks,
  superId,
  onPin,
  onSuper,
}: {
  pages: RepoPage[];
  marks: ReadonlyMap<string, number>;
  superId?: string;
  onPin: (id: string) => void;
  onSuper: () => void;
}) {
  const hub = useHub();
  const root = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const waiting = keeperHome(hub).waiting;
  const queue = useWaiting(waiting, held, "queue", (id) => moveFocusOn(root.current, id));
  const groups = fleet(hub, pages);
  const [allWaiting, setAllWaiting] = useState(false);
  const mark = (id: string) => {
    const at = marks.get(id);
    return at === undefined ? undefined : <PaneMark index={at} />;
  };
  return (
    <nav aria-label="等你、Keeper 和 Leader" className="flex w-70 shrink-0 flex-col border-r border-border bg-bg">
      <div ref={root} {...bind} className="min-h-0 flex-1 overflow-y-auto pb-4">
        {queue.shown.length ? (
          <section aria-label="等你" className="flex flex-col gap-1.5 px-2">
            <SectionHeader inset title="等你" count={queue.shown.length} />
            {(allWaiting ? queue.shown : queue.shown.slice(0, QUEUE_FOLD)).map((s) => {
              const data = queue.dataFor(s);
              return <QueueRow key={s.id} session={s} data={data} mark={mark(s.id)} onPin={() => onPin(s.id)} onAnswer={queue.answerOn(s, data)} />;
            })}
            {queue.shown.length > QUEUE_FOLD ? (
              <button
                type="button"
                aria-expanded={allWaiting}
                onClick={() => setAllWaiting((a) => !a)}
                className="flex min-h-8 cursor-pointer items-center gap-1 rounded-lg px-2 text-xs text-secondary outline-none hover:bg-hover hover:text-text focus-visible:outline-2 focus-visible:outline-focus"
              >
                {allWaiting ? "收起" : `还有 ${queue.shown.length - QUEUE_FOLD} 件`}
                <span aria-hidden className={cn("inline-flex transition-transform duration-fast", allWaiting && "rotate-180")}>
                  <ExpandIcon className="size-3.5" />
                </span>
              </button>
            ) : null}
          </section>
        ) : null}

        {superId ? (
          <div data-after-waiting="" className="px-2 pt-3">
            <SuperRow superId={superId} onOpen={onSuper} />
          </div>
        ) : null}

        {groups.map(({ page, leaders }) => (
          <section key={page.key} aria-label={`${page.project} 的队伍`} className="pt-2">
            {page.keeper ? (
              <KeeperLine keeper={page.keeper} mark={mark(page.keeper.id)} onPin={() => page.keeper && onPin(page.keeper.id)} />
            ) : (
              <p className="flex items-center gap-2 px-3 py-2 text-sm text-secondary">
                <ProjectAvatar project={page.project} size="xs" />
                {page.project}
              </p>
            )}
            {leaders.length ? (
              <ul>
                {leaders.map((l) => (
                  <li key={l.id}>
                    <LeaderLine leader={l} inset draggable selected={marks.has(l.id)} mark={mark(l.id)} onOpen={() => onPin(l.id)} />
                  </li>
                ))}
              </ul>
            ) : null}
          </section>
        ))}
      </div>
    </nav>
  );
}

/** A Keeper in two lines: name and state; what it is on. Drags into a pane. */
function KeeperLine({ keeper, mark, onPin }: { keeper: Session; mark?: ReactNode; onPin: () => void }) {
  const hub = useHub();
  const row = keeperRow(hub, keeper);
  return (
    <div draggable onDragStart={(e) => dragSession(e, keeper.id)} className={cn("relative flex min-w-0 items-start gap-2 py-2 pr-3 pl-3 transition-colors duration-fast", mark ? "bg-selected" : "hover:bg-hover")}>
      <button
        type="button"
        aria-label={`${row.name}${row.where ? ` · ${row.where}` : ""}，${row.state.text}`}
        onClick={onPin}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      <span className="pointer-events-none">
        <ProjectAvatar project={keeper.project} size="sm" />
      </span>
      <div className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="flex min-w-0 items-center gap-1.5 text-sm text-text">
          <span className="min-w-0 truncate">{row.name}</span>
          {row.where ? <span className="shrink-0 text-xs text-secondary">· {row.where}</span> : null}
          <span className="flex-1" />
          {mark}
        </p>
        <StateText state={{ tone: row.state.tone, text: row.state.text }} />
        {row.words ? <p className="truncate text-xs text-secondary">{row.words}</p> : null}
      </div>
    </div>
  );
}

function SuperRow({ superId, onOpen }: { superId: string; onOpen: () => void }) {
  const hub = useHub();
  const words = lastWords(hub, superId);
  return (
    <div draggable onDragStart={(e) => dragSession(e, superId)} className="relative flex min-w-0 items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 hover:bg-hover">
      <button
        type="button"
        aria-label="打开 SuperAgent"
        onClick={onOpen}
        className="absolute inset-0 cursor-pointer rounded-lg outline-none focus-visible:outline-2 focus-visible:outline-focus"
      />
      <span className="pointer-events-none">
        <SuperAgentAvatar size="sm" />
      </span>
      <span className="pointer-events-none flex min-w-0 flex-1 flex-col">
        <span className="text-sm text-text">SuperAgent</span>
        {words ? <span className="truncate text-xs text-secondary">{words}</span> : null}
      </span>
      <span className="pointer-events-none shrink-0 text-xs text-secondary">{DECK_SHORTCUT_HINT}</span>
    </div>
  );
}

/**
 * One thing waiting, compact for the 280 px column: what and where, what
 * it asks, the answer button. A permission that can be undone is allowed
 * in one click; one that cannot opens in a pane first (waitingData). The
 * outcome stays on the row for 2 s; a failure says so under it (5.11).
 */
function QueueRow({
  session,
  data,
  mark,
  onPin,
  onAnswer,
}: {
  session: Session;
  data: WaitingCardData;
  mark?: ReactNode;
  onPin: () => void;
  onAnswer: (pick: AnswerPick) => Promise<void>;
}) {
  const { state, send, dismiss } = useCardAnswer(data, onAnswer);
  return (
    <div data-waiting={session.id} draggable onDragStart={(e) => dragSession(e, session.id)} className="relative flex flex-col gap-1.5 rounded-lg border border-border bg-surface py-2 pr-2 pl-3">
      <span aria-hidden className="absolute inset-y-2 left-0 w-0.5 rounded-full bg-waiting" />
      <button
        type="button"
        aria-label={`${data.title}，${state.kind === "done" ? state.line : `等你，${data.ask}${data.code ? ` ${data.code}` : ""}`}`}
        onClick={onPin}
        className="absolute inset-0 cursor-pointer rounded-lg outline-none focus-visible:outline-2 focus-visible:outline-focus"
      />
      <div className="pointer-events-none flex min-w-0 items-center gap-1.5">
        {data.emoji ? (
          <span aria-hidden className="shrink-0 text-sm">
            {data.emoji}
          </span>
        ) : null}
        <span className="min-w-0 flex-1 truncate text-sm text-text">{data.title}</span>
        {mark}
      </div>
      <div className="flex min-w-0 items-end gap-2">
        <div className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
          {state.kind === "done" ? (
            <AnsweredLine text={state.line} />
          ) : (
            <p className="truncate text-xs text-secondary">
              {data.ask}
              {data.code ? <> <span className="font-mono text-text">{data.code}</span></> : null}
            </p>
          )}
          <StateText state={data.meta} />
        </div>
        <div className="relative z-10 shrink-0">
          <AnswerButtons answer={data.answer} state={state} onAnswer={(pick) => void send(pick)} onOpen={onPin} />
        </div>
      </div>
      {state.kind === "failed" ? (
        <div className="relative z-10">
          <Notice tone="error" onDismiss={dismiss}>
            {state.text}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}

// --- 总览 ---------------------------------------------------------------

/** Every repo at once: its Keeper with a line to dispatch to it, and its Leaders with their latest step. */
function Overview({ pages, marks, onPin }: { pages: RepoPage[]; marks: ReadonlyMap<string, number>; onPin: (id: string) => void }) {
  return (
    <div className="@container h-full overflow-y-auto p-4">
      <div className="grid grid-cols-1 items-start gap-3 @2xl:grid-cols-2 @5xl:grid-cols-3">
        {pages.map((page) => (
          <RepoCard key={page.key} page={page} marks={marks} onPin={onPin} />
        ))}
      </div>
    </div>
  );
}

function RepoCard({ page, marks, onPin }: { page: RepoPage; marks: ReadonlyMap<string, number>; onPin: (id: string) => void }) {
  const transport = useTransport();
  const [sent, setSent] = useState<string | null>(null);
  const keeper = page.keeper;
  const leaders = keeper ? [...page.waiting.filter((s) => s.role === "leader" && s.parentId === keeper.id), ...page.leaders] : page.leaders;
  return (
    <section aria-label={`${page.project}`} className="flex min-w-0 flex-col rounded-xl border border-border bg-surface">
      {keeper ? <KeeperLine keeper={keeper} onPin={() => onPin(keeper.id)} /> : <p className="px-3 py-2 text-sm text-text">{page.project}</p>}
      <div className="flex flex-col gap-1.5 px-3 pb-2">
        {sent ? (
          <Notice tone="done" onDismiss={() => setSent(null)}>
            {sent}
          </Notice>
        ) : null}
        <LineInput
          placeholder={`跟 ${page.project} Keeper 说`}
          sendLabel={`发给 ${page.project} Keeper`}
          onSend={(text) => {
            void transport.askKeeper(page.project, text).then(() => setSent(`已发给 ${page.project} Keeper`));
          }}
        />
      </div>
      {leaders.length ? (
        <ul className="border-t border-border py-1">
          {leaders.map((l) => (
            <li key={l.id}>
              <LeaderLine leader={l} recent draggable selected={marks.has(l.id)} onOpen={() => onPin(l.id)} />
            </li>
          ))}
        </ul>
      ) : (
        <p className="flex items-center gap-2 border-t border-border px-4 py-2 text-xs text-secondary">
          <StatusDot tone="idle" />
          没有在跑的 Leader
        </p>
      )}
    </section>
  );
}
