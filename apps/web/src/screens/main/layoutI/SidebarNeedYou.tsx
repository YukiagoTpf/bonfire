import { useEffect, useMemo, useRef, useState } from "react";

import type { NeedRow } from "@/model/home";
import { homeModelOf } from "@/model/homeSnapshot";
import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { hasSessionDraft } from "@/model/selectors";
import { batchInterruptedTitle } from "@/model/trouble";
import { boardEntryTitle } from "@/screens/board/boardState";
import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { BoardIcon, ForwardIcon } from "@/ui/icons";

import { TroubleText } from "../../session/TroubleNotice";
import { DraftMark } from "../DraftMark";
import { needRowKey } from "../layoutH/RootList";
import { needYouItems, partitionNeedYou, type NeedYouEntry, type NeedYouItem } from "../layoutH/useAsks";

const MAX_SIDEBAR_NEEDS = 3;

type SidebarNeedRow =
  | { key: string; kind: "entry"; entry: NeedYouEntry }
  | { key: string; kind: "board"; boardId: string; title: string; waiting: number };

function rowKeyOf(entry: NeedYouEntry): string {
  return entry.kind === "batch" ? `batch:${entry.group.key}` : `session:${entry.item.session.id}`;
}

/** Derives the DecisionSheet key using the same home-model rows so re-targeted or higher-priority items never fall back to queue[0]. */
export function decisionKeyForNeedItem(homeRows: readonly NeedRow[], item: NeedYouItem): string {
  const match =
    homeRows.find((row) => row.kind !== "board" && row.targetSessionId === item.session.id)
    ?? (item.worker
      ? homeRows.find((row) => row.kind !== "board" && row.worker?.id === item.worker?.id)
      : undefined)
    ?? homeRows.find((row) => row.kind !== "board" && row.worker?.id === item.session.id);
  if (match) return needRowKey(match);
  return needRowKey({ targetSessionId: item.session.id, kind: item.trouble ? "error" : "question" });
}

/**
 * Desktop sidebar 「需要你」 section (design-system 3.5, 4.2, 5.2, 7.4; ui-guidelines 7.10):
 * - Capped at 3 visible rows with an overflow 「还有 N 项」 entry opening the first hidden item.
 * - Holds the one red count badge on desktop (boards counted one per board, matching main).
 * - Freezes row order while hovered so items never jump under the pointer, while still filling
 *   any free slots (< 3) with newly arrived asks; clears freeze on empty list, mouse leave,
 *   pointer outside (portals), window blur, or tab hide.
 */
export function SidebarNeedYou({
  activeSessionId,
  activeBoardId,
  onSelect,
  onSelectBoard,
  onOpenDecision,
}: {
  activeSessionId?: string;
  activeBoardId?: string;
  onSelect: (item: NeedYouItem) => void;
  onSelectBoard?: (boardId: string) => void;
  onOpenDecision?: (key?: string) => void;
}) {
  const hub = useHub();
  const localMachine = useLocalMachine()?.machineId;
  const homeNeedRows = useMemo(() => {
    const model = homeModelOf(hub, { localMachineId: localMachine });
    return [...model.needYou.visible, ...model.needYou.overflow];
  }, [hub, localMachine]);
  const items = needYouItems(hub);
  const entries = partitionNeedYou(items, hub);
  const waitingBoards = onSelectBoard ? hub.boards.filter((b) => b.waiting > 0) : [];
  const waitingCount = entries.length + waitingBoards.length;

  const liveRows: SidebarNeedRow[] = [
    ...entries.map((entry): SidebarNeedRow => ({ key: rowKeyOf(entry), kind: "entry", entry })),
    ...waitingBoards.map((board): SidebarNeedRow => ({
      key: `board:${board.id}`,
      kind: "board",
      boardId: board.id,
      title: boardEntryTitle(board),
      waiting: board.waiting,
    })),
  ];

  // Unmounting when empty guarantees freeze state is always cleared when no rows remain.
  if (liveRows.length === 0) return null;

  return (
    <SidebarNeedYouList
      liveRows={liveRows}
      homeNeedRows={homeNeedRows}
      waitingCount={waitingCount}
      activeSessionId={activeSessionId}
      activeBoardId={activeBoardId}
      onSelect={onSelect}
      onSelectBoard={onSelectBoard}
      onOpenDecision={onOpenDecision}
    />
  );
}

function SidebarNeedYouList({
  liveRows,
  homeNeedRows,
  waitingCount,
  activeSessionId,
  activeBoardId,
  onSelect,
  onSelectBoard,
  onOpenDecision,
}: {
  liveRows: SidebarNeedRow[];
  homeNeedRows: readonly NeedRow[];
  waitingCount: number;
  activeSessionId?: string;
  activeBoardId?: string;
  onSelect: (item: NeedYouItem) => void;
  onSelectBoard?: (boardId: string) => void;
  onOpenDecision?: (key?: string) => void;
}) {
  const [frozenKeys, setFrozenKeys] = useState<string[] | null>(null);
  const sectionRef = useRef<HTMLElement>(null);
  const liveKeysRef = useRef<string[]>([]);

  useEffect(() => {
    liveKeysRef.current = liveRows.map((row) => row.key);
  });

  useEffect(() => {
    const el = sectionRef.current;
    if (!el) return;
    const onEnter = () => setFrozenKeys((prev) => prev ?? [...liveKeysRef.current]);
    const clear = () => setFrozenKeys(null);
    const onVisibility = () => {
      if (document.hidden) setFrozenKeys(null);
    };
    el.addEventListener("mouseenter", onEnter);
    el.addEventListener("mouseleave", clear);
    window.addEventListener("blur", clear);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      el.removeEventListener("mouseenter", onEnter);
      el.removeEventListener("mouseleave", clear);
      window.removeEventListener("blur", clear);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  useEffect(() => {
    if (!frozenKeys) return;
    const onPointerMove = (event: PointerEvent) => {
      const el = sectionRef.current;
      if (!el) return;
      if (event.target instanceof Node && !el.contains(event.target)) {
        setFrozenKeys(null);
      }
    };
    document.addEventListener("pointermove", onPointerMove);
    return () => document.removeEventListener("pointermove", onPointerMove);
  }, [frozenKeys]);

  const byKey = new Map(liveRows.map((row) => [row.key, row]));
  let orderedRows: SidebarNeedRow[];
  if (frozenKeys) {
    // Keep hovered rows fixed in their slots; append newly arrived rows so free slots (< 3)
    // fill immediately and hidden overflow rows stay reachable in order.
    const kept = frozenKeys
      .map((key) => byKey.get(key))
      .filter((row): row is SidebarNeedRow => Boolean(row));
    const keptSet = new Set(kept.map((row) => row.key));
    const newcomers = liveRows.filter((row) => !keptSet.has(row.key));
    orderedRows = [...kept, ...newcomers];
  } else {
    orderedRows = liveRows;
  }

  const visibleRows = orderedRows.slice(0, MAX_SIDEBAR_NEEDS);
  const hiddenRows = orderedRows.slice(MAX_SIDEBAR_NEEDS);
  const overflowCount = hiddenRows.length;
  const firstOverflow = hiddenRows[0];

  const openOverflow = () => {
    const target = firstOverflow;
    if (!target) return;
    if (target.kind === "board") {
      onSelectBoard?.(target.boardId);
      return;
    }
    if (target.entry.kind === "batch") {
      const first = target.entry.group.items[0];
      const firstKey = first ? decisionKeyForNeedItem(homeNeedRows, first) : undefined;
      if (onOpenDecision && firstKey) onOpenDecision(firstKey);
      else if (first) onSelect(first);
      return;
    }
    onSelect(target.entry.item);
  };

  return (
    <section
      ref={sectionRef}
      aria-label="需要你"
      data-sidebar-needs=""
      data-frozen={frozenKeys ? "true" : undefined}
      className="flex flex-col"
    >
      <div className="flex items-center justify-between gap-2 px-4 pt-3 pb-1">
        <div className="flex items-center gap-1.5">
          <h2 className="text-xs font-medium text-secondary">需要你</h2>
          <span
            data-needs-badge=""
            className="motion-pop inline-flex min-w-4 items-center justify-center rounded-full bg-badge px-1.5 text-2xs font-medium text-on-badge tabular-nums"
          >
            {waitingCount}
          </span>
        </div>
      </div>
      <ul aria-label="需要你列表" className="flex flex-col gap-0.5">
        {visibleRows.map((row) => {
          if (row.kind === "board") {
            const active = activeBoardId === row.boardId;
            return (
              <li key={row.key} className="flex">
                <button
                  type="button"
                  data-need-you-board={row.boardId}
                  aria-current={active ? "page" : undefined}
                  aria-label={`${row.title}，打开看板`}
                  onClick={() => onSelectBoard?.(row.boardId)}
                  className={cn(
                    "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                    active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                  )}
                >
                  <span data-row-leading="mark" aria-hidden className="inline-grid size-4 shrink-0 place-items-center text-waiting-text">
                    <BoardIcon className="size-3.5" />
                  </span>
                  <span data-row-title="" className="min-w-0 flex-1 truncate text-sm font-medium text-text">
                    {row.title}
                  </span>
                  <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                </button>
              </li>
            );
          }

          if (row.entry.kind === "batch") {
            const group = row.entry.group;
            const batchTitle = batchInterruptedTitle(group.count);
            const memberNames = group.items.map((member) => member.title).join("、");
            const firstMember = group.items[0];
            const firstKey = firstMember ? decisionKeyForNeedItem(homeNeedRows, firstMember) : undefined;
            const active = group.items.some((member) => member.session.id === activeSessionId);
            const openBatch = () => {
              if (onOpenDecision && firstKey) onOpenDecision(firstKey);
              else if (firstMember) onSelect(firstMember);
            };
            return (
              <li
                key={row.key}
                data-batch-interrupted={group.key}
                className={cn(
                  "mx-2 flex min-h-ctl-row items-center gap-1.5 rounded-md pr-1.5",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <button
                  type="button"
                  aria-current={active ? "page" : undefined}
                  aria-label={`${batchTitle}，${memberNames}`}
                  onClick={openBatch}
                  className="flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-start gap-2 rounded-md py-1.5 pl-2 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                >
                  <span className="mt-0.5 inline-flex shrink-0">
                    <StatusMark state="error" leading />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span data-row-title="" className="truncate text-sm font-medium text-text">
                      {batchTitle}
                    </span>
                    <span className="truncate text-xs text-secondary">{memberNames}</span>
                  </span>
                </button>
                <Button
                  size="sm"
                  variant="secondary"
                  aria-label={`处理 ${batchTitle}`}
                  onClick={openBatch}
                >
                  处理
                </Button>
              </li>
            );
          }

          const item = row.entry.item;
          const active = activeSessionId === item.session.id;
          const isError = Boolean(item.trouble);
          const isInterrupted = item.trouble?.kind === "interrupted";
          const openInterrupted = () => {
            if (onOpenDecision) onOpenDecision(decisionKeyForNeedItem(homeNeedRows, item));
            else onSelect(item);
          };
          if (isInterrupted && item.trouble) {
            return (
              <li
                key={row.key}
                className={cn(
                  "mx-2 flex min-h-ctl-row items-center gap-1.5 rounded-md pr-1.5",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <button
                  type="button"
                  data-need-you={item.session.id}
                  aria-current={active ? "page" : undefined}
                  aria-label={`${item.title}，${item.question}${hasSessionDraft(item.session) ? "，草稿" : ""}`}
                  onClick={() => onSelect(item)}
                  className="flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-start gap-2 rounded-md py-1.5 pl-2 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                >
                  <span className="mt-0.5 inline-flex shrink-0">
                    <StatusMark state="error" leading />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span data-row-title="" className="min-w-0 flex-1 truncate text-sm font-medium text-text">
                        {item.title}
                      </span>
                      {hasSessionDraft(item.session) ? <DraftMark /> : null}
                    </span>
                    <span className="truncate text-xs text-secondary">
                      <TroubleText trouble={item.trouble} />
                    </span>
                  </span>
                </button>
                <Button
                  size="sm"
                  variant="secondary"
                  aria-label={`处理 ${item.title}`}
                  onClick={openInterrupted}
                >
                  处理
                </Button>
              </li>
            );
          }
          return (
            <li key={row.key} className="flex">
              <button
                type="button"
                data-need-you={item.session.id}
                aria-current={active ? "page" : undefined}
                aria-label={`${item.title}，${item.where ? `${item.where}，` : ""}${item.question}${hasSessionDraft(item.session) ? "，草稿" : ""}`}
                onClick={() => onSelect(item)}
                className={cn(
                  "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-start gap-2 rounded-md px-2 py-1.5 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <span className="mt-0.5 inline-flex shrink-0">
                  <StatusMark state={isError ? "error" : "needs"} leading />
                </span>
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="flex min-w-0 items-center gap-1.5">
                    <span data-row-title="" className="min-w-0 flex-1 truncate text-sm font-medium text-text">
                      {item.title}
                    </span>
                    {hasSessionDraft(item.session) ? <DraftMark /> : null}
                  </span>
                  <span className="truncate text-xs text-secondary">
                    {item.where ? `${item.where} · ` : null}
                    {item.trouble ? <TroubleText trouble={item.trouble} /> : item.question}
                  </span>
                </span>
              </button>
            </li>
          );
        })}
      </ul>
      {overflowCount > 0 ? (
        <button
          type="button"
          data-needs-overflow=""
          onClick={openOverflow}
          className="mx-2 mt-0.5 flex min-h-ctl-sm cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs font-medium text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          <span data-row-leading="mark" aria-hidden className="inline-grid size-4 shrink-0 place-items-center text-tertiary">
            <ForwardIcon className="size-3" />
          </span>
          <span data-row-title="" className="min-w-0 flex-1 truncate tabular-nums">{`还有 ${overflowCount} 项`}</span>
        </button>
      ) : null}
    </section>
  );
}
