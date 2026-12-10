import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";
import { installFocusModalityTracker } from "./focusModality";
import { ForwardIcon } from "./icons";
import { StatusDot, type StateTone } from "./StatusDot";

installFocusModalityTracker();

// Rows that can reorder skip transition-colors so they do not ghost (design-system 5.2, web-ui 3.3).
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

const leadingSlotClass = cva("pointer-events-none flex shrink-0 items-center justify-center", {
  variants: {
    slot: {
      mark: "size-4",
      avatar: "w-7 pointer-coarse:w-8",
    },
  },
});

/**
 * Standard list row (design-system 3.5):
 * - Fixed leading slot (`leadingSlot`: `"mark"` 16px or `"avatar"` 28px/32px touch;
 *   reserves the slot width even when empty so every row title starts on the same vertical line).
 * - Text column: one-line title (`data-row-title`, weight 500) + at most one secondary subtitle line.
 * - Right-aligned meta (time, counts, tabular-nums) + at most one trailing control (chevron or trailing).
 */
export function ListRow({
  avatar,
  leading,
  leadingSlot,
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
  muted = false,
  inset = false,
  look = "auto",
  previewState,
  onOpen,
  label,
  trailing,
  expanded,
}: {
  avatar?: ReactNode;
  /** Leading status mark or disclosure chevron placed in the fixed leading slot (design-system 3.5). */
  leading?: ReactNode;
  /** Reserves a fixed leading slot width even when `leading` / `avatar` is absent so row titles align. */
  leadingSlot?: "mark" | "avatar";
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
  /** Steps title/subtitle down one text tier (design-system 3.3) for offline or quiet rows instead of opacity. */
  muted?: boolean;
  /** The second level of a fold, one step in (design-system 3.5, ui-guidelines 7.6). */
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

  const leadingContent = leading ?? avatar;
  const resolvedSlot: "mark" | "avatar" | undefined =
    leadingSlot ?? (avatar ? "avatar" : leading ? "mark" : undefined);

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
      {resolvedSlot ? (
        <span
          aria-hidden={!leadingContent ? true : undefined}
          data-row-leading={resolvedSlot}
          className={leadingSlotClass({ slot: resolvedSlot })}
        >
          {leadingContent}
        </span>
      ) : null}
      {/* Large text in a narrow row (under 16 rem of it): the time and dot go
          below the title, which may take two lines (ui-guidelines 3.5). */}
      <span className={cn("pointer-events-none @container flex min-w-0 flex-1 flex-col", lg ? "gap-1" : "gap-0.5")}>
        <span className="flex min-w-0 items-center gap-2 @max-3xs:flex-col @max-3xs:items-start @max-3xs:gap-0.5">
          <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-1.5">
            <span
              data-row-title=""
              className={cn(
                "min-w-0 truncate text-base font-medium @max-3xs:line-clamp-2 @max-3xs:whitespace-normal",
                muted ? "text-secondary" : "text-text",
              )}
            >
              {title}
            </span>
            {qualifier ? (
              <span className={cn("shrink-0", muted ? "text-tertiary" : "text-secondary", lg ? "text-sm" : "text-xs")}>· {qualifier}</span>
            ) : null}
          </span>
          {meta || time || tone ? (
            <span className="flex shrink-0 items-center gap-2">
              {meta}
              {time ? <span className={cn("text-xs tabular-nums", muted ? "text-tertiary" : "text-secondary")}>{time}</span> : null}
              {tone ? <StatusDot tone={tone} /> : null}
            </span>
          ) : null}
        </span>
        {subtitle ? (
          <span className={cn("text-sm", muted ? "text-tertiary" : "text-secondary", lg ? "line-clamp-2" : "truncate")}>{subtitle}</span>
        ) : null}
        {detail ? (
          <span className={cn("line-clamp-2", muted ? "text-tertiary" : "text-secondary", lg ? "text-sm" : "text-xs")}>{detail}</span>
        ) : null}
        {below ? <span className="pt-1">{below}</span> : null}
      </span>
      {aside ? <span className="pointer-events-none flex shrink-0 items-start">{aside}</span> : null}
      {trailing ? (
        <span
          className={cn(
            "relative z-10 shrink-0",
            look === "bleed" ? "-mr-2" : look === "inset" ? "-mr-1" : "-mr-1 in-[.divide-y]:-mr-2 in-[[data-card]]:-mr-2",
          )}
        >
          {trailing}
        </span>
      ) : chevron ? (
        <ForwardIcon
          aria-hidden
          className={cn(
            "pointer-events-none size-3.5 shrink-0 self-center text-tertiary transition-transform duration-fast ease-out",
            expanded && "rotate-90",
          )}
        />
      ) : null}
    </div>
  );
}
