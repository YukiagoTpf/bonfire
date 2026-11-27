import type { ReactNode } from "react";

/**
 * A page with nothing to show says how things are and what to do next
 * (ui-guidelines 5.1): 「都在自己跑，没有要你回答的」 and a button. Never
 * 「暂无数据」.
 */
export function EmptyState({ title, detail, action }: { title: string; detail?: string; action?: ReactNode }) {
  return (
    // oxlint-disable-next-line bonfire/spacing-scale -- 48 px above and below an empty state: off the 2.4 scale; moving it changes the layout, so it waits for a decision
    <div className="flex flex-col items-center gap-2 px-6 py-12 text-center">
      <p className="text-base text-text">{title}</p>
      {detail ? <p className="max-w-80 text-sm text-secondary">{detail}</p> : null}
      {action ? <div className="mt-3">{action}</div> : null}
    </div>
  );
}
