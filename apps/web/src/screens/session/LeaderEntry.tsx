import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { cn } from "@/ui/cn";
import { ForwardIcon } from "@/ui/icons";

import { nameOf } from "../main/layoutH/names";
import { sessionState, type IState } from "../main/layoutI/model";
import { STATE_WORDS, StateMark } from "../main/layoutI/StateMark";

const INLINE_STATE_WORD: Record<IState, string> = {
  asks: "待处理",
  error: "出错了",
  working: "工作中",
  unseen: "新进展",
  idle: "空闲",
  ended: "已完成",
};

/**
 * Where Keeper started a Leader (ia-common rule 3, IA-1 UPDATE): a calm single
 * surface-filled row 「开了 Leader  …  工作中」 with its state mark and
 * hover-revealed chevron (no dashed hairlines).
 */
export function InlineLeader({ sessionId, onOpen }: { sessionId: string; onOpen?: (id: string) => void }) {
  const hub = useHub();
  const leader = sessionById(hub, sessionId);
  if (!leader) return null;
  const state = sessionState(hub, leader);
  const title = nameOf(leader);
  const stateWord = INLINE_STATE_WORD[state];
  return (
    <button
      type="button"
      data-inline-leader={leader.id}
      aria-label={`开了 Leader「${title}」，${STATE_WORDS[state]}`}
      onClick={() => onOpen?.(leader.id)}
      className="group/leader press flex min-h-ctl-row w-full cursor-pointer items-center gap-2 rounded-md bg-surface px-3 text-left text-sm outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
    >
      <StateMark state={state} slot={false} />
      <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
        <span className="shrink-0 text-secondary">开了 Leader</span>
        <span className="min-w-0 truncate font-medium text-text">{title}</span>
      </span>
      <span className={cn("shrink-0 text-xs tabular-nums", state === "asks" ? "font-medium text-waiting-text" : "text-tertiary")}>{stateWord}</span>
      <span
        aria-hidden
        className="inline-flex shrink-0 opacity-0 transition-opacity duration-fast group-hover/leader:opacity-100 group-focus-visible/leader:opacity-100 pointer-coarse:opacity-100"
      >
        <ForwardIcon className="size-3.5 text-tertiary" />
      </span>
    </button>
  );
}
