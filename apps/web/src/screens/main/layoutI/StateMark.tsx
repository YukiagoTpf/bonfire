import { cn } from "@/ui/cn";
import { AlertIcon, DoneIcon } from "@/ui/icons";
import { Tooltip } from "@/ui/Tooltip";

import type { IState } from "./model";

/** What each mark says, for the label of the row it sits on (the mark itself is hidden from screen readers, 4.3). */
export const STATE_WORDS: Record<IState, string> = {
  asks: "要你回答",
  error: "出错了",
  working: "在跑",
  unseen: "做完了，还没看",
  idle: "空闲",
  ended: "已结束",
};

/**
 * Layout I's state marks (docs/layout.md 12.1), in a 12 px slot so names
 * line up. Each has its own shape, so none rests on colour alone (4.3),
 * and its words on hover (the mark itself is hidden from screen readers;
 * the row's label says them):
 *
 * - 要你回答: a red ring, the dot with a hole, so it never reads as the
 *   filled dots;
 * - error: the `danger` triangle (5.10);
 * - at work: an amber dot, still (9.1: no loop);
 * - done and not seen: an ink dot (the row puts its name in bold);
 * - ended: a check, on a Leader's tab; idle: nothing.
 */
export function StateMark({ state, slot = true, leading = false }: { state: IState; slot?: boolean; leading?: boolean }) {
  const box = cn("inline-flex shrink-0 items-center justify-center", slot && "size-2.5");
  const leadingSlot = leading ? "" : undefined;
  const mark = (() => {
    switch (state) {
      case "asks":
        return (
          <span aria-hidden data-row-leading={leadingSlot} data-mark="asks" className={box}>
            <span className="size-2.5 rounded-full border-3 border-waiting" />
          </span>
        );
      case "error":
        return (
          <span aria-hidden data-row-leading={leadingSlot} data-mark="error" className={cn(box, "text-danger")}>
            <AlertIcon className="size-2.5" />
          </span>
        );
      case "working":
        return (
          <span aria-hidden data-row-leading={leadingSlot} data-mark="working" className={box}>
            <span className="size-2 rounded-full bg-working" />
          </span>
        );
      case "unseen":
        return (
          <span aria-hidden data-row-leading={leadingSlot} data-mark="unseen" className={box}>
            <span className="size-2 rounded-full bg-ink" />
          </span>
        );
      case "ended":
        return (
          <span aria-hidden data-row-leading={leadingSlot} data-mark="ended" className={cn(box, "text-secondary")}>
            <DoneIcon className="size-2.5" />
          </span>
        );
      case "idle":
        return null;
    }
  })();
  if (!mark) return slot ? <span aria-hidden data-row-leading={leadingSlot} className={box} /> : null;
  return <Tooltip label={STATE_WORDS[state]}>{mark}</Tooltip>;
}
