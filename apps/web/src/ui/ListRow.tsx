import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { ForwardIcon } from "./icons";
import { StatusDot, type StateTone } from "./StatusDot";

const rowShell = cva("group relative flex gap-3 px-4 transition-colors duration-fast", {
  variants: {
    selected: { true: "bg-selected", false: "hover:bg-hover" },
    inset: { true: "pl-8", false: "" },
    // oxlint-disable-next-line bonfire/spacing-scale -- 10 px above and below a row: off the 2.4 scale; moving it changes the layout, so it waits for a decision
    size: { md: "items-center py-2.5", lg: "items-start py-3" },
  },
  defaultVariants: { selected: false, inset: false, size: "md" },
});

/**
 * A session, project or Keeper row (ui-guidelines 7.1): avatar, a one-line
 * title, a subtitle of up to two lines, time and state dot on the right.
 * The whole row opens it, the blank space too (2.3); at most one trailing
 * control (1.4). Screen readers get one element with one name (10.2).
 *
 * `size="lg"` (a Keeper): a larger title and a third line, `detail`, of up
 * to two lines. `qualifier` follows the title and is never cut; it goes to
 * the next line when there is no room (7.7). `aside` is read-only content
 * on the right, at the top (faces). `chevron`: a row that goes somewhere
 * else (「独行 · 3 个会话 ›」).
 */
export function ListRow({
  avatar,
  title,
  qualifier,
  subtitle,
  detail,
  time,
  meta,
  tone,
  aside,
  below,
  chevron = false,
  size = "md",
  selected = false,
  inset = false,
  onOpen,
  label,
  trailing,
  expanded,
}: {
  avatar?: ReactNode;
  title: ReactNode;
  qualifier?: string;
  subtitle?: ReactNode;
  detail?: ReactNode;
  time?: string;
  /** Read-only details by the title (state counts); not a control. */
  meta?: ReactNode;
  tone?: StateTone;
  aside?: ReactNode;
  /** Under the lines, not cut: a row of attachments. */
  below?: ReactNode;
  chevron?: boolean;
  size?: "md" | "lg";
  selected?: boolean;
  /** The second level of a fold, one step in (7.6). */
  inset?: boolean;
  onOpen: () => void;
  /** The row's name for screen readers; defaults to the title. */
  label: string;
  trailing?: ReactNode;
  /** The row opens something right under it (a question answered in place): whether that is open now. */
  expanded?: boolean;
}) {
  const lg = size === "lg";
  return (
    <div className={rowShell({ selected, inset, size })}>
      <button
        type="button"
        aria-label={label}
        aria-current={selected ? "true" : undefined}
        aria-expanded={expanded}
        onClick={onOpen}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      {avatar ? <span className="pointer-events-none">{avatar}</span> : null}
      {/* Large text in a narrow row (under 16 rem of it): the time and dot go
          below the title, which may take two lines (ui-guidelines 3.5). */}
      <span className={cn("pointer-events-none @container flex min-w-0 flex-1 flex-col", lg ? "gap-1" : "gap-0.5")}>
        <span className="flex min-w-0 items-center gap-2 @max-3xs:flex-col @max-3xs:items-start @max-3xs:gap-0.5">
          <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-1.5">
            <span className={cn("min-w-0 truncate text-text @max-3xs:line-clamp-2 @max-3xs:whitespace-normal", lg ? "text-base font-medium" : "text-sm")}>{title}</span>
            {qualifier ? <span className={cn("shrink-0 text-secondary", lg ? "text-sm" : "text-xs")}>· {qualifier}</span> : null}
          </span>
          {meta || time || tone ? (
            <span className="flex shrink-0 items-center gap-2">
              {meta}
              {time ? <span className="text-xs text-secondary tabular-nums">{time}</span> : null}
              {tone ? <StatusDot tone={tone} /> : null}
            </span>
          ) : null}
        </span>
        {subtitle ? <span className="line-clamp-2 text-xs text-secondary">{subtitle}</span> : null}
        {detail ? <span className={cn("line-clamp-2 text-secondary", lg ? "text-sm" : "text-xs")}>{detail}</span> : null}
        {below ? <span className="pt-1">{below}</span> : null}
      </span>
      {aside ? <span className="pointer-events-none flex shrink-0 items-start">{aside}</span> : null}
      {chevron ? <ForwardIcon aria-hidden className="pointer-events-none size-4 shrink-0 self-center text-tertiary" /> : null}
      {trailing ? <span className="relative z-10 -mr-2 shrink-0">{trailing}</span> : null}
    </div>
  );
}
