import type { DragEvent, ReactNode } from "react";

import { useHub } from "@/model/hub";
import { leaderStatus, type LeaderStatusPart } from "@/model/leaderStatus";
import { sessionName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { cn } from "@/ui/cn";
import { StatusDot } from "@/ui/StatusDot";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";

/** The drag's payload when a row is dragged onto a pane (PC). */
export const DRAG_TYPE = "application/x-bonfire-session";

export function dragSession(event: DragEvent, id: string) {
  event.dataTransfer.setData(DRAG_TYPE, id);
  event.dataTransfer.effectAllowed = "copy";
}

/**
 * A Leader in two short lines: its goal, then what it is doing
 * (LeaderStatusLine: now, to-dos, lines, time, Workers). On the PC a third
 * line, its latest step, one line only (19-pick, agy note 5). The whole row
 * opens it; `mark` is its pane number when pinned (PC).
 */
export function LeaderLine({
  leader,
  selected = false,
  onOpen,
  mark,
  recent = false,
  inset = false,
  draggable = false,
}: {
  leader: Session;
  selected?: boolean;
  onOpen: () => void;
  mark?: ReactNode;
  /** Its latest step as a third line. */
  recent?: boolean;
  /** Under its Keeper, one step in. */
  inset?: boolean;
  draggable?: boolean;
}) {
  const hub = useHub();
  const status = leaderStatus(leader, hub.now);
  const name = sessionName(leader);
  const tone = ATTENTION_TONE[leader.attention];
  const parts: LeaderStatusPart[] = leader.attention === "waiting" ? ["todos", "lines", "time", "workers"] : ["doing", "todos", "lines", "time", "workers"];
  return (
    <div
      draggable={draggable || undefined}
      onDragStart={draggable ? (e) => dragSession(e, leader.id) : undefined}
      className={cn(
        "relative flex min-w-0 items-start gap-2 py-2 pr-3 transition-colors duration-fast",
        inset ? "pl-6" : "pl-4",
        selected ? "bg-selected" : "hover:bg-hover",
      )}
    >
      <button
        type="button"
        aria-label={`${name}，${ATTENTION_WORD[leader.attention]}`}
        aria-current={selected ? "true" : undefined}
        onClick={onOpen}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      <span className="pointer-events-none flex h-5 shrink-0 items-center">
        <StatusDot tone={tone} />
      </span>
      <div className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="flex min-w-0 items-center gap-1.5 text-sm text-text">
          {leader.emoji ? (
            <span aria-hidden className="shrink-0">
              {leader.emoji}
            </span>
          ) : null}
          <span className="min-w-0 flex-1 truncate">{name}</span>
          {leader.attention === "waiting" ? <span className="shrink-0 text-xs text-waiting-text">{ATTENTION_WORD.waiting}</span> : null}
          {mark}
        </p>
        <LeaderStatusLine status={status} parts={parts} />
        {recent && status.recent ? <p className="truncate font-mono text-xs text-secondary">{status.recent}</p> : null}
      </div>
    </div>
  );
}

/** ① to ④: which pane a session is pinned in (PC), drawn so no font turns it into an emoji (ui-guidelines 1.10). */
export function PaneMark({ index, label }: { index: number; label?: string }) {
  return (
    <span
      aria-label={label ?? `在窗格 ${index + 1}`}
      className="inline-flex size-4.5 shrink-0 items-center justify-center rounded-full border border-border-strong text-xs leading-none text-text tabular-nums"
    >
      {index + 1}
    </span>
  );
}
