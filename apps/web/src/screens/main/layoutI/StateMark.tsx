import { useEffect, useRef } from "react";

import { cn } from "@/ui/cn";
import { DoneIcon } from "@/ui/icons";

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

const BREATH_MS = 2400;

/**
 * Layout I's state marks (discussion 22, section 7), in an 8 px slot so
 * names line up: a red dot to answer; a red 「!」 for an error, a different
 * shape from the dot on purpose; a green dot at work that breathes; an
 * ink dot for done and not yet seen (the row puts its name in bold);
 * nothing when idle; a check on an ended Leader's tab.
 *
 * The breathing is the one loop besides the spinner: discussion 22 asks
 * for it to tell running from waiting at a glance, which departs from
 * ui-guidelines 9.1 for this candidate only. It stops for 「减弱动态效果」
 * (9.2): the dot then stays still.
 */
export function StateMark({ state, slot = true }: { state: IState; slot?: boolean }) {
  const dot = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const element = dot.current;
    if (state !== "working" || !element || typeof element.animate !== "function") return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const breath = element.animate([{ opacity: 1 }, { opacity: 0.35 }, { opacity: 1 }], { duration: BREATH_MS, iterations: Number.POSITIVE_INFINITY, easing: "ease-in-out" });
    return () => breath.cancel();
  }, [state]);
  const box = cn("inline-flex shrink-0 items-center justify-center", slot && "w-2");
  switch (state) {
    case "asks":
      return (
        <span aria-hidden data-mark="asks" className={box}>
          <span className="size-2 rounded-full bg-waiting" />
        </span>
      );
    case "error":
      return (
        <span aria-hidden data-mark="error" className={cn(box, "text-xs leading-none font-medium text-danger")}>
          !
        </span>
      );
    case "working":
      return (
        <span aria-hidden data-mark="working" className={box}>
          <span ref={dot} className="size-2 rounded-full bg-new" />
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
        <span aria-hidden data-mark="ended" className={cn("inline-flex shrink-0 items-center justify-center text-secondary", slot && "w-3")}>
          <DoneIcon className="size-3" />
        </span>
      );
    case "idle":
      return slot ? <span aria-hidden className={box} /> : null;
  }
}
