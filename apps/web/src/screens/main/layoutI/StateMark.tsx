import { StatusMark, type StatusMarkState } from "@/ui/agent";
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

const ISTATE_TO_STATUS: Record<IState, StatusMarkState> = {
  asks: "needs",
  error: "error",
  working: "working",
  unseen: "unread",
  ended: "done",
  idle: "idle",
};

/**
 * Layout I's state marks (design-system 3.5, 4.2), backed by the unified 16×16 `StatusMark`.
 */
export function StateMark({ state, slot = true, leading = false }: { state: IState; slot?: boolean; leading?: boolean }) {
  const mapped = ISTATE_TO_STATUS[state];
  if (state === "idle") {
    return slot ? <StatusMark state="idle" leading={leading} /> : null;
  }
  return (
    <Tooltip label={STATE_WORDS[state]}>
      <span aria-hidden data-mark={state} className="inline-flex shrink-0 items-center justify-center">
        <StatusMark state={mapped} slot={slot} leading={leading} />
      </span>
    </Tooltip>
  );
}
