import { cn } from "@/ui/cn";
import { AlertIcon, DoneIcon } from "@/ui/icons";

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
 * Layout I's state marks (docs/layout.md section 12), in a 12 px slot so
 * names line up: a red dot to answer; the `danger` triangle for an error
 * (ui-guidelines 5.10), a different shape from the red dot so the two are
 * never confused; an amber dot at work, still (4.3, 9.1: no loop); an ink
 * dot for done and not yet seen (the row puts its name in bold); nothing
 * when idle; a check on an ended Leader's tab.
 */
export function StateMark({ state, slot = true }: { state: IState; slot?: boolean }) {
  const box = cn("inline-flex shrink-0 items-center justify-center", slot && "w-3");
  switch (state) {
    case "asks":
      return (
        <span aria-hidden data-mark="asks" className={box}>
          <span className="size-2 rounded-full bg-waiting" />
        </span>
      );
    case "error":
      return (
        <span aria-hidden data-mark="error" className={cn(box, "text-danger")}>
          <AlertIcon className="size-3" />
        </span>
      );
    case "working":
      return (
        <span aria-hidden data-mark="working" className={box}>
          <span className="size-2 rounded-full bg-working" />
        </span>
      );
    case "unseen":
      return (
        <span aria-hidden data-mark="unseen" className={box}>
          <span className="size-2 rounded-full bg-ink" />
        </span>
      );
    case "ended":
      return (
        <span aria-hidden data-mark="ended" className={cn(box, "text-secondary")}>
          <DoneIcon className="size-3" />
        </span>
      );
    case "idle":
      return slot ? <span aria-hidden className={box} /> : null;
  }
}
