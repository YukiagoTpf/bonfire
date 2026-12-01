import type { ReactNode } from "react";

import type { Icon } from "./icons";

/**
 * A page with nothing to show says how things are and what to do next
 * (ui-guidelines 5.1): 「都在自己跑，没有要你回答的」 and a button. Never
 * 「暂无数据」.
 */
export function EmptyState({
  icon: IconGlyph,
  title,
  detail,
  action,
}: {
  icon?: Icon;
  title: string;
  detail?: string;
  action?: ReactNode;
}) {
  return (
    // oxlint-disable-next-line bonfire/spacing-scale -- 48 px above and below an empty state: off the 2.4 scale; moving it changes the layout, so it waits for a decision
    <div className="flex flex-col items-center gap-2 px-6 py-12 text-center motion-appear">
      {IconGlyph ? (
        <span aria-hidden className="mb-1 flex size-10 items-center justify-center rounded-lg bg-surface-sunken text-tertiary">
          <IconGlyph className="size-5" />
        </span>
      ) : null}
      <p className="text-base font-medium text-text">{title}</p>
      {detail ? <p className="max-w-80 text-sm text-secondary">{detail}</p> : null}
      {action ? <div className="mt-3">{action}</div> : null}
    </div>
  );
}
