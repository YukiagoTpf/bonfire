import type { ReactNode } from "react";

import { cn } from "./cn";

/**
 * A group's title: small, secondary, the same colour for every group on a
 * page (ui-guidelines 7.3), with an optional count and one trailing thing
 * (a word, or a control). `inset`: over a list of cards, lined up with
 * them. The title can take the focus from code (not by Tab), for when the
 * card above it leaves (8.11).
 */
export function SectionHeader({ title, count, trailing, inset = false }: { title: string; count?: number; trailing?: ReactNode; inset?: boolean }) {
  return (
    <div className={cn("flex min-h-ctl-xs items-center gap-2", inset ? "px-1 pt-3" : "px-4 pt-4 pb-1")}>
      <h2 tabIndex={-1} className="min-w-0 flex-1 truncate text-xs font-medium text-secondary outline-none">
        {title}
        {count !== undefined ? <span className="ml-1.5 font-normal text-tertiary tabular-nums">{count}</span> : null}
      </h2>
      {trailing ? <span className="flex shrink-0 items-center gap-1 text-xs text-secondary">{trailing}</span> : null}
    </div>
  );
}
