import { useEffect, useMemo, useRef, useState, type DragEvent } from "react";

import { ago } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { hasSessionDraft } from "@/model/selectors";
import { failureText } from "@/model/transport";
import type { BoardColumnView, BoardLaneView, BoardView, SessionView } from "@/model/types";
import { DraftMark } from "@/screens/main/DraftMark";
import { nameOf } from "@/screens/main/layoutH/names";
import { useForm } from "@/screens/main/useForm";
import { BackButton } from "@/ui/BackButton";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import { BackIcon, BoardIcon, DoneIcon, MoveCardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem, MenuLabel } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { ShellPager } from "@/ui/ShellPager";
import { StatusDot } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";

import { boardCardSummary, droppableTargets, filterBoardLanes, initialLaneIndex, laneTabValue, STRAY_LANE_KEY } from "./boardState";

const MOVE_TIMEOUT_MS = 15_000;

function readFinePointer(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(pointer: fine)").matches;
}

function useFinePointer(): boolean {
  const [fine, setFine] = useState<boolean>(readFinePointer);
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(pointer: fine)");
    const sync = () => setFine(mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);
  return fine;
}

interface ConfirmMove {
  card: SessionView;
  target: BoardColumnView;
}

function BoardCardTile({
  board,
  card,
  columnId,
  selected,
  moving,
  connected,
  draggableCard,
  onOpen,
  onMove,
  onDragStart,
  onDragEnd,
}: {
  board: BoardView;
  card: SessionView;
  columnId: string;
  selected: boolean;
  moving: boolean;
  connected: boolean;
  draggableCard: boolean;
  onOpen: (sessionId: string) => void;
  onMove: (card: SessionView, target: BoardColumnView) => void;
  onDragStart: (event: DragEvent<HTMLDivElement>, cardId: string, fromColumnId: string) => void;
  onDragEnd: () => void;
}) {
  const hub = useHub();
  const title = nameOf(card);
  const waiting = card.attention === "waiting";
  const summary = boardCardSummary(hub, card);
  const hasDraft = hasSessionDraft(card);
  const targets = droppableTargets(board, columnId);
  const canMove = targets.length > 0;
  const canDrag = draggableCard && canMove && connected && !moving;

  return (
    <div
      data-board-card={card.id}
      draggable={canDrag || undefined}
      onDragStart={canDrag ? (event) => onDragStart(event, card.id, columnId) : undefined}
      onDragEnd={canDrag ? onDragEnd : undefined}
    >
      <Card
        padding="sm"
        accent={waiting ? "waiting" : "none"}
        selected={selected}
        onOpen={() => onOpen(card.id)}
        label={[title, waiting ? "待处理" : "", summary, hasDraft ? "草稿" : ""].filter(Boolean).join("，")}
        trailing={
          canMove ? (
            <Menu
              trigger={
                <IconButton
                  icon={MoveCardIcon}
                  label={`${title} 移到…`}
                  size="sm"
                  variant="ghost"
                  busy={moving}
                  disabled={moving || !connected}
                  noTooltip
                />
              }
            >
              <MenuLabel>移到…</MenuLabel>
              {targets.map((target) => (
                <MenuItem key={target.id} onSelect={() => onMove(card, target)}>
                  {target.name}
                </MenuItem>
              ))}
            </Menu>
          ) : undefined
        }
      >
        <div className="flex flex-col gap-1">
          <div className="flex min-w-0 items-center gap-1.5">
            {card.emoji ? (
              <span aria-hidden className="shrink-0">
                {card.emoji}
              </span>
            ) : null}
            <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{title}</span>
            {hasDraft ? <DraftMark /> : null}
          </div>
          {waiting ? (
            <p className="line-clamp-2 text-sm text-waiting-text">
              <span className="mr-1.5 inline-flex align-middle">
                <StatusDot tone="waiting" />
              </span>
              {summary}
            </p>
          ) : (
            <p className="line-clamp-2 text-sm text-secondary">{summary}</p>
          )}
          <div className="flex items-center gap-2 pt-0.5 text-xs text-tertiary tabular-nums">
            {card.group ? <Badge tone="neutral">{card.group}</Badge> : null}
            <span>{ago(card.updatedAt, hub.now)}</span>
          </div>
        </div>
      </Card>
    </div>
  );
}

function ColumnBody({
  board,
  lane,
  selectedSessionId,
  movingIds,
  connected,
  draggableCards,
  onOpenSession,
  onMove,
  onDragStart,
  onDragEnd,
}: {
  board: BoardView;
  lane: BoardLaneView;
  selectedSessionId?: string;
  movingIds: ReadonlySet<string>;
  connected: boolean;
  draggableCards: boolean;
  onOpenSession: (sessionId: string) => void;
  onMove: (card: SessionView, target: BoardColumnView) => void;
  onDragStart: (event: DragEvent<HTMLDivElement>, cardId: string, fromColumnId: string) => void;
  onDragEnd: () => void;
}) {
  if (lane.cards.length === 0) {
    return (
      <div className="flex flex-1 items-center justify-center px-3 py-6 text-center text-sm text-tertiary">
        这一列没有卡片
      </div>
    );
  }
  return (
    <ul className="flex flex-col gap-2">
      {lane.cards.map((card) => (
        <li key={card.id}>
          <BoardCardTile
            board={board}
            card={card}
            columnId={lane.column.id}
            selected={selectedSessionId === card.id}
            moving={movingIds.has(card.id)}
            connected={connected}
            draggableCard={draggableCards}
            onOpen={onOpenSession}
            onMove={onMove}
            onDragStart={onDragStart}
            onDragEnd={onDragEnd}
          />
        </li>
      ))}
    </ul>
  );
}

/**
 * Plugin Kanban board (`BoardView`):
 * - Narrow windows (<600 px): column pill tabs with card counts + swipeable `ShellPager`, starting at the first waiting/non-empty column.
 * - Wide windows (>=600 px): horizontal scrollable columns (`min-w-66`), optional pointer drag-and-drop to droppable columns.
 * - Card tap opens its session; card `「移到…」` offers only droppable target columns and prompts via `ConfirmDialog` for confirm columns.
 */
export function BoardPage({
  boardId,
  selectedSessionId,
  onOpenSession,
  onBack,
  backLabel,
  short = false,
  layout,
}: {
  boardId: string;
  selectedSessionId?: string;
  onOpenSession: (sessionId: string) => void;
  onBack?: () => void;
  backLabel?: string;
  short?: boolean;
  /** Override `"phone"` / `"wide"` for gallery frames and tests; defaults to window width (`>= 600 px` -> `"wide"`). */
  layout?: "phone" | "wide";
}) {
  const hub = useHub();
  const transport = useTransport();
  const form = useForm();
  const finePointer = useFinePointer();
  const mode: "phone" | "wide" = layout ?? (form === "phone" ? "phone" : "wide");

  const board = hub.boards.find((b) => b.id === boardId);
  const [groupFilter, setGroupFilter] = useState<{ boardId: string; group: string | null }>({ boardId, group: null });
  const rawGroup = groupFilter.boardId === boardId ? groupFilter.group : null;
  const activeGroup = rawGroup && board?.groups.includes(rawGroup) ? rawGroup : null;

  const [tabState, setTabState] = useState<{ boardId: string; index: number }>(() => ({
    boardId,
    index: board ? initialLaneIndex(board.lanes) : 0,
  }));

  const [movingCards, setMovingCards] = useState<Readonly<Record<string, string>>>({});
  const moveTimersRef = useRef<Map<string, ReturnType<typeof setTimeout>>>(new Map());
  const wideScrollerRef = useRef<HTMLDivElement>(null);
  const columnRefs = useRef<Map<string, HTMLElement>>(new Map());
  const scrolledKeyRef = useRef<string | null>(null);
  const [confirmMove, setConfirmMove] = useState<ConfirmMove | null>(null);
  const [moveError, setMoveError] = useState<string | null>(null);
  const [dragging, setDragging] = useState<{ cardId: string; fromColumnId: string } | null>(null);
  const [dropTargetId, setDropTargetId] = useState<string | null>(null);

  useEffect(() => {
    const timers = moveTimersRef.current;
    return () => {
      for (const timer of timers.values()) clearTimeout(timer);
      timers.clear();
    };
  }, []);

  const lanes = useMemo(() => (board ? filterBoardLanes(board.lanes, activeGroup) : []), [board, activeGroup]);
  const defaultIndex = board ? initialLaneIndex(lanes) : 0;
  const rawIndex = tabState.boardId === boardId ? tabState.index : defaultIndex;
  const activeIndex = lanes.length > 0 ? Math.min(Math.max(rawIndex, 0), lanes.length - 1) : 0;
  const focusKey = lanes[defaultIndex] ? laneTabValue(lanes[defaultIndex].column.id) : null;
  const hasAnyCards = lanes.some((lane) => lane.cards.length > 0);

  useEffect(() => {
    if (mode !== "wide" || !board || !focusKey) {
      if (mode !== "wide") scrolledKeyRef.current = null;
      return;
    }
    if (!hasAnyCards && defaultIndex === 0) return;
    const scrollKey = `${board.id}:${activeGroup ?? ""}`;
    if (scrolledKeyRef.current === scrollKey) return;
    const scroller = wideScrollerRef.current;
    const colEl = columnRefs.current.get(focusKey);
    if (!scroller || !colEl) return;
    scrolledKeyRef.current = scrollKey;
    if (defaultIndex <= 0) {
      scroller.scrollLeft = 0;
      return;
    }
    const maxScroll = Math.max(0, scroller.scrollWidth - scroller.clientWidth);
    if (maxScroll <= 0) return;
    const scrollerRect = scroller.getBoundingClientRect();
    const colRect = colEl.getBoundingClientRect();
    if (colRect.left >= scrollerRect.left && colRect.right <= scrollerRect.right) return;
    const padLeft = Number.parseFloat(getComputedStyle(scroller).paddingLeft) || 0;
    const desired = scroller.scrollLeft + (colRect.left - scrollerRect.left - padLeft);
    scroller.scrollLeft = Math.min(Math.max(0, desired), maxScroll);
  }, [mode, board, focusKey, hasAnyCards, defaultIndex, activeGroup]);

  // Compute cards whose boardColumn already changed cleanly so moving indicator clears without setState-in-effect.
  const movingIds = useMemo(() => {
    const out = new Set<string>();
    if (!board) return out;
    for (const [cardId, fromColumnId] of Object.entries(movingCards)) {
      const stillInOrigin = board.lanes.some(
        (lane) => lane.column.id === fromColumnId && lane.cards.some((card) => card.id === cardId),
      );
      if (stillInOrigin) out.add(cardId);
    }
    return out;
  }, [board, movingCards]);

  function clearMoving(cardId: string) {
    const timer = moveTimersRef.current.get(cardId);
    if (timer) {
      clearTimeout(timer);
      moveTimersRef.current.delete(cardId);
    }
    setMovingCards((prev) => {
      if (!(cardId in prev)) return prev;
      const next = { ...prev };
      delete next[cardId];
      return next;
    });
  }

  async function executeMove(card: SessionView, target: BoardColumnView) {
    const fromColumnId = card.boardColumn ?? "";
    clearMoving(card.id);
    setMoveError(null);
    setMovingCards((prev) => ({ ...prev, [card.id]: fromColumnId }));
    const timer = setTimeout(() => clearMoving(card.id), MOVE_TIMEOUT_MS);
    moveTimersRef.current.set(card.id, timer);
    try {
      await transport.moveCard(card.id, target.id);
    } catch (error) {
      clearMoving(card.id);
      setMoveError(failureText(`没能把「${nameOf(card)}」移到「${target.name}」`, error));
    }
  }

  function requestMove(card: SessionView, target: BoardColumnView) {
    if (!board) return;
    const validTargets = droppableTargets(board, card.boardColumn ?? "");
    if (!validTargets.some((col) => col.id === target.id)) return;
    if (target.confirm) {
      setConfirmMove({ card, target });
      return;
    }
    void executeMove(card, target);
  }

  function onCardDragStart(event: DragEvent<HTMLDivElement>, cardId: string, fromColumnId: string) {
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", cardId);
    setDragging({ cardId, fromColumnId });
  }

  function onCardDragEnd() {
    setDragging(null);
    setDropTargetId(null);
  }

  function onColumnDragOver(event: DragEvent<HTMLElement>, col: BoardColumnView) {
    if (!dragging || !col.droppable || col.id === "" || col.id === dragging.fromColumnId) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    if (dropTargetId !== col.id) setDropTargetId(col.id);
  }

  function onColumnDrop(event: DragEvent<HTMLElement>, col: BoardColumnView) {
    if (!board || !col.droppable || col.id === "") return;
    event.preventDefault();
    const cardId = dragging?.cardId || event.dataTransfer.getData("text/plain");
    onCardDragEnd();
    if (!cardId) return;
    const card = board.lanes.flatMap((lane) => lane.cards).find((c) => c.id === cardId);
    if (!card || (card.boardColumn ?? "") === col.id) return;
    requestMove(card, col);
  }

  const header = (
    <header data-safe-top="" className="shrink-0 border-b border-border bg-bg">
      <div className={cn("flex items-center gap-2 px-2", short ? "min-h-11 py-1" : "min-h-12 py-1")}>
        {onBack ? (
          backLabel ? (
            <BackButton label={backLabel} ariaLabel={`返回 ${backLabel}`} onClick={onBack} maxWidth="sm" />
          ) : (
            <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} />
          )
        ) : (
          <span className="w-2 shrink-0" />
        )}
        <BoardIcon aria-hidden className="size-4 shrink-0 text-secondary" />
        <h1 className="min-w-0 flex-1 truncate text-lg font-medium text-text">{board ? `${board.name} 看板` : "看板"}</h1>
        {board && board.groups.length > 0 ? (
          <Menu
            trigger={
              <Button size="sm" shape="pill" variant={activeGroup ? "primary" : "secondary"}>
                {activeGroup ? `分组：${activeGroup}` : "全部分组"}
              </Button>
            }
          >
            <MenuLabel>按分组筛选</MenuLabel>
            <MenuItem icon={activeGroup === null ? DoneIcon : undefined} inset onSelect={() => setGroupFilter({ boardId, group: null })}>
              全部分组
            </MenuItem>
            {board.groups.map((group) => (
              <MenuItem
                key={group}
                icon={activeGroup === group ? DoneIcon : undefined}
                inset
                onSelect={() => setGroupFilter({ boardId, group })}
              >
                {group}
              </MenuItem>
            ))}
          </Menu>
        ) : null}
      </div>
    </header>
  );

  if (!board) {
    return (
      <div data-board-page={boardId} data-board-layout={mode} className="flex h-full min-h-0 w-full min-w-0 flex-col overflow-x-hidden bg-bg">
        {header}
        <EmptyState icon={BoardIcon} title="没有这个看板" detail="这个环境可能已离线或移除。" />
      </div>
    );
  }

  const activeLane = lanes[activeIndex];

  return (
    <div data-board-page={board.id} data-board-layout={mode} className="flex h-full min-h-0 w-full min-w-0 flex-col overflow-x-hidden bg-bg">
      {header}
      {moveError ? (
        <div className="shrink-0 px-4 pt-2">
          <Notice tone="error" onDismiss={() => setMoveError(null)}>
            {moveError}
          </Notice>
        </div>
      ) : null}

      {mode === "phone" ? (
        <div className="flex min-h-0 flex-1 flex-col">
          {lanes.length > 0 && activeLane ? (
            <>
              <div className="shrink-0 border-b border-border px-3 py-2">
                <Tabs
                  label="看板列"
                  variant="pills"
                  value={laneTabValue(activeLane.column.id)}
                  onChange={(nextId) => {
                    const idx = lanes.findIndex((lane) => laneTabValue(lane.column.id) === nextId);
                    if (idx >= 0) setTabState({ boardId, index: idx });
                  }}
                  items={lanes.map((lane) => ({
                    value: laneTabValue(lane.column.id),
                    label: lane.column.name,
                    count: lane.cards.length,
                  }))}
                />
              </div>
              <div data-safe-bottom="" className="min-h-0 flex-1">
                <ShellPager
                  index={activeIndex}
                  onIndexChange={(idx) => {
                    if (idx >= 0 && idx < lanes.length) setTabState({ boardId, index: idx });
                  }}
                  gestures="touch"
                  shortcut={false}
                  pages={lanes.map((lane) => ({
                    key: laneTabValue(lane.column.id),
                    label: `${lane.column.name}，${lane.cards.length} 张`,
                    node: (
                      <div
                        data-sunken=""
                        data-board-column={lane.column.id || STRAY_LANE_KEY}
                        className="h-full overflow-y-auto bg-surface-sunken px-4 py-3"
                      >
                        <ColumnBody
                          board={board}
                          lane={lane}
                          selectedSessionId={selectedSessionId}
                          movingIds={movingIds}
                          connected={hub.hub.connected}
                          draggableCards={false}
                          onOpenSession={onOpenSession}
                          onMove={requestMove}
                          onDragStart={onCardDragStart}
                          onDragEnd={onCardDragEnd}
                        />
                      </div>
                    ),
                  }))}
                />
              </div>
            </>
          ) : (
            <EmptyState icon={BoardIcon} title="看板还没有列" />
          )}
        </div>
      ) : (
        <div
          ref={wideScrollerRef}
          data-board-columns=""
          data-safe-bottom=""
          className="relative flex min-h-0 min-w-0 flex-1 gap-4 overflow-x-auto overflow-y-hidden px-4 py-4 sm:px-6"
        >
          {lanes.map((lane) => {
            const colId = lane.column.id || STRAY_LANE_KEY;
            const isDropTarget = dropTargetId === lane.column.id && lane.column.droppable && lane.column.id !== "";
            return (
              <section
                key={colId}
                ref={(el) => {
                  if (el) columnRefs.current.set(colId, el);
                  else columnRefs.current.delete(colId);
                }}
                data-sunken=""
                data-board-column={colId}
                aria-label={lane.column.name}
                className={cn(
                  "flex min-h-0 w-72 min-w-66 shrink-0 flex-col rounded-lg bg-surface-sunken p-3",
                  isDropTarget && "ring-2 ring-focus/45",
                )}
              >
                <div
                  className="flex min-h-0 flex-1 flex-col"
                  onDragOver={(event) => onColumnDragOver(event, lane.column)}
                  onDragLeave={() => {
                    if (dropTargetId === lane.column.id) setDropTargetId(null);
                  }}
                  onDrop={(event) => onColumnDrop(event, lane.column)}
                >
                  <div className="mb-2 flex min-w-0 shrink-0 items-center gap-1.5 px-1">
                    <h2 className="truncate text-sm font-medium text-text">{lane.column.name}</h2>
                    <span className="shrink-0 text-xs text-secondary tabular-nums">{lane.cards.length}</span>
                    {lane.waiting > 0 ? <StatusDot tone="waiting" /> : null}
                  </div>
                  <div className="min-h-0 flex-1 overflow-y-auto touch-manipulation">
                    <ColumnBody
                      board={board}
                      lane={lane}
                      selectedSessionId={selectedSessionId}
                      movingIds={movingIds}
                      connected={hub.hub.connected}
                      draggableCards={finePointer}
                      onOpenSession={onOpenSession}
                      onMove={requestMove}
                      onDragStart={onCardDragStart}
                      onDragEnd={onCardDragEnd}
                    />
                  </div>
                </div>
              </section>
            );
          })}
        </div>
      )}

      <ConfirmDialog
        open={confirmMove !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmMove(null);
        }}
        title={confirmMove ? `把「${nameOf(confirmMove.card)}」移到「${confirmMove.target.name}」？` : ""}
        description={confirmMove?.target.terminal ? "移到这里后，这张卡片会标记为完成。" : undefined}
        confirmLabel={confirmMove ? `移到${confirmMove.target.name}` : "确认"}
        onConfirm={() => {
          const pending = confirmMove;
          setConfirmMove(null);
          if (pending) return executeMove(pending.card, pending.target);
          return Promise.resolve();
        }}
      />
    </div>
  );
}
