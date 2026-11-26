import { useRef, useState, type ReactNode } from "react";

import { useHold } from "@/app/useSteadyList";
import type { AnswerPick, WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import { keeperHome, keeperState, keeperWhere, sessionName, workersOf } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { ExpandIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { StatusDot, type StateTone } from "@/ui/StatusDot";

import { AnsweredLine } from "../../cards/AnsweredLine";
import { AnswerButtons } from "../../cards/AnswerButtons";
import { useCardAnswer } from "../../cards/useCardAnswer";
import type { OpenSession } from "../parts";
import { useWaiting } from "./useWaiting";

interface ProjectBranch {
  project: string;
  keepers: Array<{ keeper: Session; leaders: Session[] }>;
  /** Leaders whose Keeper is gone. */
  orphans: Session[];
}

const running = (s: Session) => !s.ended && s.attention !== "archived";
const started = (s: Session) => s.turnStartedAt ?? s.startedAt;

/**
 * Project → Keeper → its running Leaders (docs/layout.md 11.5's tree). The
 * order never follows state, so a row stays where it first was (7.10):
 * projects as keeperHome orders the Keepers (pinned first, then by
 * name), Leaders by when they started.
 */
export function fleetBranches(snapshot: HubSnapshot): ProjectBranch[] {
  const keepers = keeperHome(snapshot).keepers;
  const leaders = snapshot.sessions.filter((s) => s.role === "leader" && running(s)).sort((a, b) => started(a) - started(b));
  const order = [...new Set([...keepers.map((k) => k.project), ...leaders.map((l) => l.project).sort()])];
  return order.map((project) => {
    const own = keepers.filter((k) => k.project === project);
    const ids = new Set(own.map((k) => k.id));
    return {
      project,
      keepers: own.map((keeper) => ({ keeper, leaders: leaders.filter((l) => l.parentId === keeper.id) })),
      orphans: leaders.filter((l) => l.project === project && !ids.has(l.parentId ?? "")),
    };
  });
}

/**
 * The fleet as a compact tree (19-agy F1's middle column, P1's left
 * column): 等你 on top (`showWaiting`), answered right there; each
 * Keeper with its Leaders one step in, a Leader's Workers folded under it
 * (7.6); 独行 in one row at the foot. Rows hold no question words or
 * files: those are on the session page (docs/layout.md 11.3).
 */
export function FleetTree({
  selectedId,
  onOpen,
  showWaiting,
  onSolo,
  top,
  announce = false,
}: {
  selectedId?: string;
  onOpen: OpenSession;
  showWaiting: boolean;
  onSolo: () => void;
  /** Rows above everything (the desktop's 「态势总览」). */
  top?: ReactNode;
  /** Read new 等你 out (10.5): only where this tree is the page's one 等你 list. */
  announce?: boolean;
}) {
  const hub = useHub();
  const container = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const { waiting, dataFor, answerOn } = useWaiting({ held, root: container, announce: announce && showWaiting });
  const branches = fleetBranches(hub);
  const solo = keeperHome(hub).solo;
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div ref={container} {...bind} className="min-h-0 flex-1 overflow-y-auto pb-3">
        {top}
        {showWaiting && waiting.length ? (
          <section aria-label="等你" className="pb-1">
            <SectionHeader title="等你" count={waiting.length} />
            <ul>
              {waiting.map((s) => {
                const data = dataFor(s);
                return (
                  <li key={s.id} data-waiting={s.id}>
                    <WaitingTreeRow data={data} selected={s.id === selectedId} onOpen={() => onOpen(s.id)} onAnswer={answerOn(s, data)} />
                  </li>
                );
              })}
            </ul>
          </section>
        ) : null}
        {branches.length ? (
          <section aria-label="项目与队伍">
            <SectionHeader title="项目与队伍" />
            <ul className="flex flex-col gap-1">
              {branches.map((b) => (
                <li key={b.project}>
                  <ul>
                    {b.keepers.map(({ keeper, leaders }) => (
                      <li key={keeper.id}>
                        <KeeperTreeRow keeper={keeper} selected={keeper.id === selectedId} onOpen={onOpen} />
                        <LeaderBranch leaders={leaders} selectedId={selectedId} onOpen={onOpen} />
                      </li>
                    ))}
                    {b.orphans.length ? (
                      <li>
                        <div className="flex min-h-8 items-center gap-2 px-3">
                          <ProjectAvatar project={b.project} size="xs" />
                          <span className="truncate text-xs text-secondary">{b.project}</span>
                        </div>
                        <LeaderBranch leaders={b.orphans} selectedId={selectedId} onOpen={onOpen} />
                      </li>
                    ) : null}
                  </ul>
                </li>
              ))}
            </ul>
          </section>
        ) : null}
      </div>
      {solo.length ? (
        <div className="shrink-0 border-t border-border">
          <ListRow title={`独行 · ${solo.length} 个会话`} chevron label={`独行，${solo.length} 个会话`} onOpen={onSolo} />
        </div>
      ) : null}
    </div>
  );
}

/** One row of the tree: the whole row opens (2.3), one control at its end at most (1.4); `depth` steps in. */
export function TreeRow({
  depth = 0,
  selected = false,
  label,
  onOpen,
  children,
  trailing,
}: {
  depth?: 0 | 1 | 2;
  selected?: boolean;
  label: string;
  onOpen: () => void;
  children: ReactNode;
  trailing?: ReactNode;
}) {
  return (
    <div className={cn("relative flex min-h-9 items-center gap-2 pr-1 pl-3 transition-colors duration-fast pointer-coarse:min-h-11", selected ? "bg-selected" : "hover:bg-hover")}>
      <button
        type="button"
        aria-label={label}
        aria-current={selected ? "true" : undefined}
        onClick={onOpen}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      {depth > 0 ? <span aria-hidden className={cn("shrink-0", depth === 1 ? "w-4" : "w-9")} /> : null}
      <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 items-center gap-2">
        {children}
      </span>
      {trailing ? <span className="relative z-10 shrink-0">{trailing}</span> : null}
    </div>
  );
}

function KeeperTreeRow({ keeper, selected, onOpen }: { keeper: Session; selected: boolean; onOpen: OpenSession }) {
  const hub = useHub();
  const state = keeperState(hub, keeper);
  const where = keeperWhere(hub, keeper);
  const tone: StateTone = state.tone;
  return (
    <TreeRow selected={selected} label={`${keeper.project} Keeper${where ? ` · ${where}` : ""}，${state.text}`} onOpen={() => onOpen(keeper.id)}>
      <ProjectAvatar project={keeper.project} size="xs" />
      <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-1">
        <span className="min-w-0 truncate text-sm text-text">{keeper.project} Keeper</span>
        {where ? <span className="shrink-0 text-xs text-secondary">· {where}</span> : null}
      </span>
      <StatusDot tone={tone} />
    </TreeRow>
  );
}

/** A Keeper's Leaders, one step in; a Leader's Workers fold under it, closed at first (7.6). */
function LeaderBranch({ leaders, selectedId, onOpen }: { leaders: Session[]; selectedId?: string; onOpen: OpenSession }) {
  const hub = useHub();
  const [unfolded, setUnfolded] = useState<ReadonlySet<string>>(new Set());
  if (leaders.length === 0) return null;
  return (
    <ul>
      {leaders.map((l) => {
        const name = sessionName(l);
        const workers = workersOf(hub, l.id).filter(running);
        const failed = l.workers?.failed ?? 0;
        const open = unfolded.has(l.id);
        const word = ATTENTION_WORD[l.attention];
        const toggle = () =>
          setUnfolded((now) => {
            const next = new Set(now);
            if (next.has(l.id)) next.delete(l.id);
            else next.add(l.id);
            return next;
          });
        return (
          <li key={l.id}>
            <TreeRow
              depth={1}
              selected={l.id === selectedId}
              label={`${name}，${word}${workers.length ? `，${workers.length} 个 Worker` : ""}${failed ? `，${failed} 个出错` : ""}`}
              onOpen={() => onOpen(l.id)}
              trailing={
                workers.length ? (
                  <IconButton
                    icon={open ? ExpandIcon : ForwardIcon}
                    size="sm"
                    label={`${open ? "收起" : "展开"}「${name}」的 Worker`}
                    aria-expanded={open}
                    onClick={toggle}
                  />
                ) : undefined
              }
            >
              <StatusDot tone={ATTENTION_TONE[l.attention]} />
              {l.emoji ? <span className="shrink-0 text-sm">{l.emoji}</span> : null}
              <span className="min-w-0 flex-1 truncate text-sm text-text">{name}</span>
              {workers.length ? (
                <span className="shrink-0 text-xs text-secondary tabular-nums">
                  {workers.length}W{failed ? <span className="text-danger"> · {failed} 错</span> : null}
                </span>
              ) : null}
            </TreeRow>
            {open ? (
              <ul>
                {workers.map((w) => (
                  <li key={w.id}>
                    <TreeRow depth={2} selected={w.id === selectedId} label={`Worker ${sessionName(w)}，${ATTENTION_WORD[w.attention]}`} onOpen={() => onOpen(w.id)}>
                      <StatusDot tone={ATTENTION_TONE[w.attention]} />
                      <span className="min-w-0 flex-1 truncate text-xs text-text">{sessionName(w)}</span>
                      <span className="shrink-0 text-xs text-secondary">{ATTENTION_WORD[w.attention]}</span>
                    </TreeRow>
                  </li>
                ))}
              </ul>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

/**
 * 等你 in the tree: the title and what it asks in two lines, the answer
 * at the end (允许, or the quick answers' menu), the outcome right there
 * (5.11). A plan or several questions: the row opens the session.
 */
function WaitingTreeRow({
  data,
  selected,
  onOpen,
  onAnswer,
}: {
  data: WaitingCardData;
  selected: boolean;
  onOpen: () => void;
  onAnswer: (pick: AnswerPick) => Promise<void>;
}) {
  const { state, send, dismiss } = useCardAnswer(data, onAnswer);
  return (
    <div>
      <div className={cn("relative flex items-center gap-2 py-1.5 pr-2 pl-3 transition-colors duration-fast", selected ? "bg-selected" : "hover:bg-hover")}>
        <span aria-hidden className="absolute inset-y-1.5 left-1 w-0.5 rounded-full bg-waiting" />
        <button
          type="button"
          aria-label={`${data.title}，${state.kind === "done" ? state.line : `等你，${data.ask}${data.code ? ` ${data.code}` : ""}`}`}
          aria-current={selected ? "true" : undefined}
          onClick={onOpen}
          className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        />
        <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="truncate text-sm text-text">{data.title}</span>
          {state.kind === "done" ? (
            <AnsweredLine text={state.line} />
          ) : (
            <span className="truncate text-xs text-secondary">
              {data.ask}
              {data.code ? <> <span className="font-mono text-text">{data.code}</span></> : null}
            </span>
          )}
        </span>
        {data.answer.kind !== "open" ? (
          <span className="relative z-10 shrink-0">
            <AnswerButtons answer={data.answer} state={state} onAnswer={(pick) => void send(pick)} onOpen={onOpen} />
          </span>
        ) : null}
      </div>
      {state.kind === "failed" ? (
        <div className="px-3 pb-2">
          <Notice tone="error" onDismiss={dismiss}>
            {state.text}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}
