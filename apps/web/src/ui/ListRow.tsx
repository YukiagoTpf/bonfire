import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { ForwardIcon } from "./icons";
import { StatusDot, type StateTone } from "./StatusDot";

installFocusModalityTracker();

// Rows that can reorder skip transition-colors so they do not ghost (web-ui 3.3).
// Sidebar / standalone rows sit inset with rounded corners; rows inside divided
// lists or cards stay full-bleed so dividers touch the container edges.
const rowShell = cva("group relative flex min-h-ctl-row gap-3", {
  variants: {
    selected: { true: "bg-selected", false: "hover:bg-hover active:bg-selected" },
    look: {
      auto: "mx-1 rounded-md px-2 in-[.divide-y]:mx-0 in-[.divide-y]:rounded-none in-[.divide-y]:px-4 in-[[data-card]]:mx-0 in-[[data-card]]:rounded-none in-[[data-card]]:px-4",
      inset: "mx-1 rounded-md px-2",
      bleed: "px-4",
    },
    size: {
      md: "items-center py-1.5",
      lg: "items-start py-3",
    },
    previewState: {
      rest: "",
      hover: "bg-hover",
      active: "bg-selected",
      focus: "",
    },
  },
  defaultVariants: { selected: false, look: "auto", size: "md", previewState: "rest" },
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
 * else; with `expanded` it folds open in place and turns down. `look`: `"auto"` renders rounded-inset rows
 * in standalone/sidebar lists and full-bleed inside divided lists or cards.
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
  look = "auto",
  previewState,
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
  /** Row edge style: `"auto"` keeps full-bleed inside divided lists/cards and rounded-inset elsewhere. */
  look?: "auto" | "inset" | "bleed";
  /** Static visual state override for primitive gallery inspection. */
  previewState?: "rest" | "hover" | "active" | "focus";
  onOpen: () => void;
  /** The row's name for screen readers; defaults to the title. */
  label: string;
  trailing?: ReactNode;
  /** The row opens something right under it (a question answered in place): whether that is open now. */
  expanded?: boolean;
}) {
  const lg = size === "lg";
  const bleedClass =
    look === "bleed"
      ? "rounded-none"
      : look === "inset"
        ? "rounded-md"
        : "rounded-md in-[.divide-y]:rounded-none in-[[data-card]]:rounded-none";
  return (
    <div
      data-list-row=""
      className={cn(
        rowShell({ selected, look, size, previewState }),
        inset && (look === "auto" ? "pl-8 in-[.divide-y]:pl-8 in-[[data-card]]:pl-8" : "pl-8"),
      )}
    >
      <button
        type="button"
        aria-label={label}
        aria-current={selected ? "true" : undefined}
        aria-expanded={expanded}
        onClick={onOpen}
        className={cn(
          "absolute inset-0 cursor-pointer outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
          previewState === "focus" && "ring-2 ring-inset ring-focus/45",
          bleedClass,
        )}
      />
      {avatar ? <span data-row-leading="" className="pointer-events-none">{avatar}</span> : null}
      {/* Large text in a narrow row (under 16 rem of it): the time and dot go
          below the title, which may take two lines (ui-guidelines 3.5). */}
      <span className={cn("pointer-events-none @container flex min-w-0 flex-1 flex-col", lg ? "gap-1" : "gap-0.5")}>
        <span className="flex min-w-0 items-center gap-2 @max-3xs:flex-col @max-3xs:items-start @max-3xs:gap-0.5">
          <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-1.5">
            <span data-row-title="" className={cn("min-w-0 truncate text-base text-text @max-3xs:line-clamp-2 @max-3xs:whitespace-normal", lg && "font-medium")}>
              {title}
            </span>
            {qualifier ? <span className={cn("shrink-0 text-secondary", lg ? "text-sm" : "text-xs")}>· {qualifier}</span> : null}
          </span>
          {meta || time || tone ? (
            <span className="flex shrink-0 items-center gap-2">
              {meta}
              {time ? <span className="text-xs text-tertiary tabular-nums">{time}</span> : null}
              {tone ? <StatusDot tone={tone} /> : null}
            </span>
          ) : null}
        </span>
        {subtitle ? <span className="line-clamp-2 text-sm text-secondary">{subtitle}</span> : null}
        {detail ? <span className={cn("line-clamp-2 text-secondary", lg ? "text-sm" : "text-xs")}>{detail}</span> : null}
        {below ? <span className="pt-1">{below}</span> : null}
      </span>
      {aside ? <span className="pointer-events-none flex shrink-0 items-start">{aside}</span> : null}
      {chevron ? (
        <ForwardIcon
          aria-hidden
          className={cn(
            "pointer-events-none size-3.5 shrink-0 self-center text-tertiary transition-transform duration-fast ease-standard",
            expanded && "rotate-90",
          )}
        />
      ) : null}
      {trailing ? (
        <span
          className={cn(
            "relative z-10 shrink-0",
            look === "bleed" ? "-mr-2" : look === "inset" ? "-mr-1" : "-mr-1 in-[.divide-y]:-mr-2 in-[[data-card]]:-mr-2",
          )}
        >
          {trailing}
        </span>
      ) : null}
    </div>
  );
}
