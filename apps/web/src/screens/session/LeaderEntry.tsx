import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { cn } from "@/ui/cn";
import { ForwardIcon } from "@/ui/icons";

import { nameOf } from "../main/layoutH/names";
import { sessionState, type IState } from "../main/layoutI/model";
import { STATE_WORDS, StateMark } from "../main/layoutI/StateMark";

const INLINE_STATE_WORD: Record<IState, string> = {
  asks: "等你",
  error: "出错了",
  working: "工作中",
  unseen: "新进展",
  idle: "空闲",
  ended: "已完成",
};

/**
 * Where Smith started a Leader (ia-common rule 3, IA-1 UPDATE): a single dashed-divider
 * event line 「开了 Leader「…」  工作中 ›」 with its state mark and nothing else
 * (no live status card, no answer buttons, no attachments).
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
      className="flex min-h-ctl-sm w-full cursor-pointer items-center gap-2 border-y border-dashed border-border px-1 py-1.5 text-left text-sm text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
    >
      <StateMark state={state} slot={false} />
      <span className="min-w-0 flex-1 truncate">{`开了 Leader「${title}」`}</span>
      <span className={cn("shrink-0 text-xs", state === "asks" ? "font-medium text-waiting-text" : "text-tertiary")}>{stateWord}</span>
      <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
    </button>
  );
}
