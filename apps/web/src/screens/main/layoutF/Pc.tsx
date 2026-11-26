import { useEffect, useEffectEvent, useRef, useState } from "react";

import { useHold } from "@/app/useSteadyList";
import { useHub, useTransport } from "@/model/hub";
import { keeperHome, keeperName, nowSummary, projectCounts, sessionById, sessionName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { SuperAgentAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { Disclosure } from "@/ui/Disclosure";
import { EmptyState } from "@/ui/EmptyState";
import { CloseIcon, ComputerIcon, InfoIcon, InspectorIcon, PinIcon, UnpinIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { StateCounts } from "@/ui/StateCounts";
import { StateLabel, StatusDot } from "@/ui/StatusDot";
import { DECK_SHORTCUT_HINT, SwipeDeck, type SwipeDeckHandle } from "@/ui/SwipeDeck";
import { Tooltip } from "@/ui/Tooltip";

import { CardTimeText } from "../../cards/StateText";
import { sendLabel, takesBothWays } from "../../session/SessionParts";
import { AskKeeperSheet } from "../AskKeeperSheet";
import { ConnectionLine, SessionRow } from "../parts";
import { keeperGroups, soloRest, waitingTitle } from "./data";
import { PcKeeperHeader, PcLeaderRow } from "./PcRows";
import { PcRightPane, type PaneTab } from "./PcRightPane";
import { SuperAgentPane } from "./SuperAgentPane";
import { useWaitingQueue } from "./useWaitingQueue";
import { WaitingDetail } from "./WaitingDetail";

type Expanded = { id: string; at: "chips" | "row" } | null;
type RowLine = { id: string; kind: "interject" | "dispatch" } | null;
type RowNote = { tone: NoticeTone; text: string; key: number };

let noteSeq = 0;
const nextKey = () => ++noteSeq;

const KEYS_HINT = "J/K 上下选 · Enter 打开 · I 插话或派活 · . 中断 · A 允许展开的权限";

/**
 * Layout F on a desktop (19-pick C1 with agy note 2): one screen, no
 * overview and session modes. Left, 184: the SuperAgent, filters by
 * project, computers. Middle: 等你 as chips on top, each opening in place
 * before any answer; under them every Keeper with its Leaders, two lines
 * each, with their buttons. Right, 540: the selected item's session, with
 * 对话 / 队伍·改动 / 账本.
 *
 * Keys, from the list (never while a field has the focus, 8.11): J/K
 * select, Enter opens (into the right column's input), I interjects (or
 * dispatches, on a Keeper), . interrupts a running one, A allows the open
 * permission when it can be undone. They are named only in tooltips.
 * ⌘J opens the SuperAgent as a 420 drawer from the right, which can be
 * pinned beside the page.
 */
export function PcLayout({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const transport = useTransport();
  const deck = useRef<SwipeDeckHandle>(null);
  const middle = useRef<HTMLDivElement>(null);
  const right = useRef<HTMLElement>(null);
  const allowRef = useRef<(() => void) | null>(null);
  const { held, bind } = useHold();
  const queue = useWaitingQueue({ held, root: middle });

  const home = keeperHome(hub);
  // The SuperAgent opens where it lives, in its drawer; the right column keeps a team's session.
  const startsOnSuper = sessionById(hub, initialSession)?.role === "super";
  const [selected, setSelected] = useState<string | undefined>(
    () => (startsOnSuper ? undefined : initialSession) ?? home.waiting.find((s) => s.role !== "solo")?.id ?? hub.sessions.find((s) => s.role === "leader" && !s.ended)?.id,
  );
  const [tab, setTab] = useState<PaneTab>("talk");
  const [rightOpen, setRightOpen] = useState(true);
  const [filter, setFilter] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<Expanded>(null);
  const [line, setLine] = useState<RowLine>(null);
  const [notes, setNotes] = useState<ReadonlyMap<string, RowNote>>(new Map());
  const [interrupting, setInterrupting] = useState<string | null>(null);
  const [pinned, setPinned] = useState(false);
  const [superOpen, setSuperOpen] = useState(startsOnSuper);
  const [asking, setAsking] = useState(false);

  const note = (id: string, tone: NoticeTone, text: string) => setNotes((now) => new Map(now).set(id, { tone, text, key: nextKey() }));
  const clearNote = (id: string) =>
    setNotes((now) => {
      const next = new Map(now);
      next.delete(id);
      return next;
    });

  const groups = keeperGroups(hub).filter((g) => !filter || g.project === filter);
  const rowIds = groups.flatMap((g) => [...(g.keeper ? [g.keeper.id] : []), ...g.leaders.map((l) => l.id)]);
  const chips = queue.waiting.filter((s) => !filter || s.project === filter);
  const elsewhere = queue.waiting.length - chips.length;
  const solo = soloRest(hub).filter((s) => !filter || s.project === filter);
  const selectedSession = sessionById(hub, selected);
  // A Worker opened from its Leader's team: the Leader's row stays lit.
  const litId = selectedSession?.role === "worker" ? selectedSession.parentId : selected;

  const select = (id: string, nextTab: PaneTab = "talk") => {
    const s = sessionById(hub, id);
    if (s?.role === "super") {
      deck.current?.open();
      return;
    }
    setSelected(id);
    setTab(nextTab);
    setRightOpen(true);
  };
  /** Into the selected session's input, on the right. */
  const openSelected = () => {
    setRightOpen(true);
    setTab("talk");
    requestAnimationFrame(() => right.current?.querySelector<HTMLTextAreaElement>("textarea")?.focus());
  };
  const onRowSelect = (id: string) => (id === selected && rightOpen && tab === "talk" ? openSelected() : select(id));

  const interrupt = (s: Session) => {
    if (s.attention !== "working" || !s.caps.interrupt || interrupting) return;
    setInterrupting(s.id);
    transport.interrupt(s.id).then(
      () => note(s.id, "done", `已中断「${sessionName(s)}」这一轮`),
      (e: unknown) => note(s.id, "error", e instanceof Error ? e.message : String(e)),
    ).finally(() => setInterrupting(null));
  };
  const sendLine = (s: Session, text: string, other: boolean) => {
    if (s.role === "keeper") {
      transport.askKeeper(s.project, text).then(
        () => note(s.id, "done", `已发给 ${keeperName(hub, s)}`),
        (e: unknown) => note(s.id, "error", `没发出去：${e instanceof Error ? e.message : String(e)}`),
      );
      setLine(null);
      return;
    }
    const way = s.busyDefault;
    const delivery = s.attention === "working" ? (other && takesBothWays(s) ? (way === "steer" ? "after_turn" : "steer") : way) : undefined;
    transport.send(s.id, text, delivery).then(
      () => note(s.id, "done", delivery === "steer" ? "已插进这一轮" : delivery === "after_turn" ? "等这轮结束再发" : "已发出"),
      (e: unknown) => note(s.id, "error", `没发出去：${e instanceof Error ? e.message : String(e)}`),
    );
    setLine(null);
  };

  // The keys (8.11): only from the page or the lists, never while typing, never with a modifier.
  const onKey = useEffectEvent((event: KeyboardEvent) => {
    if (event.defaultPrevented || event.isComposing || event.metaKey || event.ctrlKey || event.altKey) return;
    const target = event.target instanceof HTMLElement ? event.target : null;
    if (target?.closest("input, textarea, select, [contenteditable=''], [contenteditable='true'], [role='dialog'], [role='menu'], [role='listbox']")) return;
    if (target && target !== document.body && !target.closest("[data-f-keys]")) return;
    const s = sessionById(hub, litId);
    const move = (by: number) => {
      if (rowIds.length === 0) return;
      const at = litId ? rowIds.indexOf(litId) : -1;
      const next = rowIds[Math.min(rowIds.length - 1, Math.max(0, at < 0 ? 0 : at + by))];
      if (!next) return;
      select(next, tab === "ledger" ? "ledger" : tab);
      requestAnimationFrame(() => {
        const button = middle.current?.querySelector<HTMLElement>(`[data-f-row="${CSS.escape(next)}"] [data-f-open]`);
        button?.focus();
        button?.scrollIntoView({ block: "nearest" });
      });
    };
    switch (event.key) {
      case "j":
      case "J":
        event.preventDefault();
        move(1);
        return;
      case "k":
      case "K":
        event.preventDefault();
        move(-1);
        return;
      case "Enter":
        // A focused button answers Enter itself (a row's opens it).
        if (target?.closest("button, a")) return;
        event.preventDefault();
        if (litId) openSelected();
        return;
      case "i":
      case "I":
        if (!s) return;
        if (s.role === "keeper" || (s.role === "leader" && s.attention === "working")) {
          event.preventDefault();
          setLine({ id: s.id, kind: s.role === "keeper" ? "dispatch" : "interject" });
        }
        return;
      case ".":
        if (s?.attention === "working") {
          event.preventDefault();
          interrupt(s);
        }
        return;
      case "a":
      case "A":
        if (expanded && allowRef.current) {
          event.preventDefault();
          allowRef.current();
        }
        return;
      case "Escape":
        if (expanded) {
          event.preventDefault();
          setExpanded(null);
        } else if (line) {
          event.preventDefault();
          setLine(null);
        }
        return;
    }
  });
  useEffect(() => {
    const listener = (event: KeyboardEvent) => onKey(event);
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, []);

  // An answered item leaves after 2 s: its open detail goes with it.
  const expandedGone = expanded && !queue.waiting.some((s) => s.id === expanded.id);
  if (expandedGone) setExpanded(null);

  const toggle = (id: string, at: "chips" | "row") => setExpanded((now) => (now?.id === id && now.at === at ? null : { id, at }));

  const detailFor = (s: Session) => {
    const data = queue.dataFor(s);
    return (
      <WaitingDetail
        key={s.id}
        session={s}
        data={data}
        onAnswer={queue.answerOn(s, data)}
        onOpen={() => select(s.id)}
        onClose={() => setExpanded(null)}
        allowRef={allowRef}
      />
    );
  };

  /** What goes under a row: its open question, its line, its note. */
  const under = (s: Session) => {
    const waitingNow = queue.waiting.find((w) => w.id === s.id);
    const n = notes.get(s.id);
    return (
      <>
        {expanded?.at === "row" && expanded.id === s.id && waitingNow ? detailFor(waitingNow) : null}
        {line?.id === s.id ? (
          // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- Esc from the line closes it; the field and button inside take the input
          <div
            className="py-2 pr-3 pl-8"
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                setLine(null);
              }
            }}
          >
            {line.kind === "dispatch" ? (
              <LineInput placeholder={`跟 ${keeperName(hub, s)} 说`} sendLabel={`发给 ${keeperName(hub, s)}`} focusOnMount onSend={(text) => sendLine(s, text, false)} />
            ) : (
              <LineInput
                placeholder={`插话给「${sessionName(s)}」`}
                sendLabel={sendLabel(s)}
                otherLabel={takesBothWays(s) ? (s.busyDefault === "steer" ? "等这轮结束再发" : "立即发送") : undefined}
                focusOnMount
                onSend={(text, other) => sendLine(s, text, Boolean(other))}
              />
            )}
          </div>
        ) : null}
        {n ? (
          <div className="py-1 pr-3 pl-8">
            <Notice key={n.key} tone={n.tone} onDismiss={() => clearNote(s.id)}>
              {n.text}
            </Notice>
          </div>
        ) : null}
      </>
    );
  };

  const main = (
    <div className="flex h-dvh min-h-0 bg-bg">
      <LeftNav filter={filter} onFilter={setFilter} onSuper={() => deck.current?.toggle()} superOpen={superOpen} />
      <main data-f-keys="" aria-label="Leader 一览" className="flex min-h-0 min-w-0 flex-1 flex-col">
        <header className="flex min-h-14 items-center gap-2 border-b border-border px-4 py-2">
          <div className="flex min-w-0 flex-1 flex-col">
            <h1 className="text-base font-medium text-text">现在</h1>
            <span className="truncate text-xs text-secondary">{nowSummary(hub, { waiting: queue.waiting.length })}</span>
          </div>
          <IconButton
            icon={InfoIcon}
            label="用键盘选 Leader"
            hint={KEYS_HINT}
            onClick={() => {
              const id = litId ?? rowIds[0];
              if (id) middle.current?.querySelector<HTMLElement>(`[data-f-row="${CSS.escape(id)}"] [data-f-open]`)?.focus();
            }}
          />
          {rightOpen ? null : <IconButton icon={InspectorIcon} label="展开右栏" onClick={() => setRightOpen(true)} />}
        </header>
        <ConnectionLine />
        <div ref={middle} className="flex min-h-0 flex-1 flex-col">
          {chips.length || elsewhere ? (
            <div className="border-b border-border">
              <div {...bind} className="flex items-center gap-2 overflow-x-auto px-4 py-2">
                <span className="shrink-0 text-xs text-secondary">等你 {chips.length}</span>
                {chips.map((s) => (
                  <WaitingChip key={s.id} session={s} open={expanded?.at === "chips" && expanded.id === s.id} onToggle={() => toggle(s.id, "chips")} />
                ))}
                {filter && elsewhere ? (
                  <button type="button" onClick={() => setFilter(null)} className="h-8 shrink-0 cursor-pointer rounded-full border border-border px-3 text-xs text-secondary hover:bg-hover">
                    别处还有 {elsewhere} 件
                  </button>
                ) : null}
              </div>
              {expanded?.at === "chips"
                ? (() => {
                    const s = queue.waiting.find((w) => w.id === expanded.id);
                    return s ? detailFor(s) : null;
                  })()
                : null}
            </div>
          ) : null}
          <div {...bind} className="min-h-0 flex-1 overflow-y-auto pb-6">
            {groups.length === 0 ? (
              filter ? (
                <p className="px-4 pt-4 text-sm text-secondary">{filter} 没有 Keeper 和 Leader</p>
              ) : (
                <EmptyState
                  title="还没有 Keeper 和 Leader"
                  detail="跟 Keeper 说一件事，它会拆成任务、开 Leader。"
                  action={
                    <Button variant="primary" onClick={() => setAsking(true)}>
                      跟 Keeper 说
                    </Button>
                  }
                />
              )
            ) : null}
            {groups.map((g) => (
              <section key={g.keeper?.id ?? `orphans-${g.project}`} aria-label={g.keeper ? keeperName(hub, g.keeper) : g.project} className="border-b border-border">
                {g.keeper ? (
                  <>
                    <PcKeeperHeader
                      keeper={g.keeper}
                      selected={litId === g.keeper.id}
                      expanded={expanded?.at === "row" && expanded.id === g.keeper.id}
                      onSelect={() => onRowSelect(g.keeper?.id ?? "")}
                      onDispatch={() => setLine({ id: g.keeper?.id ?? "", kind: "dispatch" })}
                      onExpand={() => toggle(g.keeper?.id ?? "", "row")}
                    />
                    {under(g.keeper)}
                  </>
                ) : (
                  <p className="px-4 pt-3 pb-1 text-xs text-secondary">{g.project}</p>
                )}
                <ul aria-label={`${g.keeper ? keeperName(hub, g.keeper) : g.project} 的 Leader`}>
                  {g.leaders.map((l) => (
                    <li key={l.id}>
                      <PcLeaderRow
                        leader={l}
                        selected={litId === l.id}
                        expanded={expanded?.at === "row" && expanded.id === l.id}
                        interrupting={interrupting === l.id}
                        onSelect={() => onRowSelect(l.id)}
                        onInterject={() => setLine({ id: l.id, kind: "interject" })}
                        onInterrupt={() => interrupt(l)}
                        onExpand={() => toggle(l.id, "row")}
                        onReview={() => select(l.id, "team")}
                      />
                      {under(l)}
                    </li>
                  ))}
                </ul>
              </section>
            ))}
            {solo.length ? (
              <div className="px-2 pt-2">
                <Disclosure summary={<span>独行 · {solo.length} 个会话</span>}>
                  <ul className="-mx-2">
                    {solo.map((s) => (
                      <li key={s.id}>
                        <SessionRow session={s} selected={s.id === selected} onOpen={(id) => select(id)} />
                      </li>
                    ))}
                  </ul>
                </Disclosure>
              </div>
            ) : null}
          </div>
        </div>
      </main>
      {rightOpen ? (
        <PcRightPane ref={right} sessionId={selected} tab={tab} narrow={pinned} onTab={setTab} onCollapse={() => setRightOpen(false)} onOpen={(id) => select(id)} />
      ) : null}
    </div>
  );

  const fromProject = selectedSession && selectedSession.role !== "super" && selectedSession.project ? selectedSession.project : undefined;
  return (
    <div className="h-dvh">
      <SwipeDeck
        ref={deck}
        mode="drawer"
        pinned={pinned}
        open={superOpen}
        onOpenChange={setSuperOpen}
        mainLabel="现在"
        main={main}
        aside={
          <SuperAgentPane
            project={fromProject}
            headerActions={
              <>
                <IconButton icon={pinned ? UnpinIcon : PinIcon} label={pinned ? "不再钉在旁边" : "钉在旁边"} onClick={() => setPinned((p) => !p)} />
                <IconButton icon={CloseIcon} label="收起 SuperAgent" hint={DECK_SHORTCUT_HINT} onClick={() => deck.current?.close()} />
              </>
            }
          />
        }
      />
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={(id) => select(id)} />
    </div>
  );
}

/** One 等你 on the chip row: the dot, its name, how long it waited; a press opens it in place (agy note 2). */
function WaitingChip({ session, open, onToggle }: { session: Session; open: boolean; onToggle: () => void }) {
  const hub = useHub();
  const title = waitingTitle(hub, session);
  const at = session.escalation?.at ?? session.updatedAt;
  return (
    <button
      type="button"
      data-waiting-chip={session.id}
      aria-expanded={open}
      aria-label={`等你：${title}`}
      onClick={onToggle}
      className={cn(
        "flex h-8 max-w-60 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-3 text-xs transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
        open ? "border-border-strong bg-selected text-text" : "border-border bg-surface text-text hover:bg-hover",
      )}
    >
      <StatusDot tone="waiting" />
      <span className="min-w-0 truncate">{title}</span>
      <span className="shrink-0 text-secondary">
        <CardTimeText time={{ since: at, now: hub.now, style: "ago" }} />
      </span>
    </button>
  );
}

/** The left column, 184: the SuperAgent, project filters, computers. */
function LeftNav({ filter, onFilter, onSuper, superOpen }: { filter: string | null; onFilter: (project: string | null) => void; onSuper: () => void; superOpen: boolean }) {
  const hub = useHub();
  const leaders = hub.sessions.filter((s) => s.role === "leader" && !s.ended && s.attention !== "archived");
  const allCounts = hub.projects.map((p) => projectCounts(hub, p.id)).reduce((a, c) => ({ waiting: a.waiting + c.waiting, working: a.working + c.working, fresh: a.fresh + c.fresh }), { waiting: 0, working: 0, fresh: 0 });
  return (
    <nav aria-label="SuperAgent、项目和电脑" className="flex w-46 shrink-0 flex-col overflow-y-auto border-r border-border bg-surface-sunken pb-4">
      <div className="p-2">
        <Tooltip label={`SuperAgent（${DECK_SHORTCUT_HINT}）`}>
          <button
            type="button"
            aria-expanded={superOpen}
            onClick={onSuper}
            className="flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm text-text transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
          >
            <SuperAgentAvatar size="sm" />
            <span className="min-w-0 flex-1 truncate">SuperAgent</span>
          </button>
        </Tooltip>
      </div>
      <h2 className="px-4 pt-2 pb-1 text-xs text-secondary">仓库</h2>
      <ul className="flex flex-col px-2">
        <li>
          <FilterRow active={filter === null} label="全部" count={leaders.length} counts={allCounts} onClick={() => onFilter(null)} />
        </li>
        {hub.projects.map((p) => {
          const counts = projectCounts(hub, p.id);
          return (
            <li key={p.id}>
              <FilterRow
                active={filter === p.id}
                label={p.name}
                count={leaders.filter((l) => l.project === p.id).length}
                counts={counts}
                onClick={() => onFilter(filter === p.id ? null : p.id)}
              />
            </li>
          );
        })}
      </ul>
      <h2 className="px-4 pt-4 pb-1 text-xs text-secondary">电脑</h2>
      <ul className="flex flex-col px-2">
        {hub.machines.map((m) => (
          <li key={m.id} className="flex min-h-9 items-center gap-2 px-2 text-sm text-text">
            <ComputerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
            <span className="min-w-0 flex-1 truncate">{m.name}</span>
            <span className="shrink-0 text-xs">
              <StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
            </span>
          </li>
        ))}
      </ul>
    </nav>
  );
}

/** A filter: the project and how many wait on you; pressed when it filters (aria-pressed). */
function FilterRow({
  active,
  label,
  count,
  counts,
  onClick,
}: {
  active: boolean;
  label: string;
  count: number;
  counts?: { waiting: number; working: number; fresh: number };
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      aria-label={`${label}，${count} 个 Leader${counts?.waiting ? `，${counts.waiting} 件等你` : ""}${counts?.working ? `，${counts.working} 个工作中` : ""}`}
      onClick={onClick}
      className={cn(
        "flex min-h-9 w-full cursor-pointer items-center gap-2 rounded-lg px-2 text-left text-sm transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-focus",
        active ? "bg-selected text-text" : "text-text hover:bg-hover",
      )}
    >
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {/* Only 等你: in 184 px more counts would cut the names that tell projects apart (7.7). */}
      {counts?.waiting ? <StateCounts waiting={counts.waiting} working={0} fresh={0} /> : null}
    </button>
  );
}
