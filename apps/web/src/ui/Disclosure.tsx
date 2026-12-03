import { Collapsible as Base } from "@base-ui/react/collapsible";
import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { installFocusModalityTracker } from "./focusModality";
import { ForwardIcon } from "./icons";

installFocusModalityTracker();

const trigger = cva(
  "group/disclosure relative flex w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md text-left outline-none transition-colors duration-fast select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
  {
    variants: {
      look: {
        // A step of the agent's work: small, secondary (docs/layout.md 11.3).
        // Invisible hit-area expansion keeps coarse touch targets >= 44 px without changing fine height.
        quiet:
          "min-h-ctl-xs px-1.5 text-sm text-secondary hover:text-text pointer-coarse:before:absolute pointer-coarse:before:inset-x-0 pointer-coarse:before:-inset-y-1.5",
        // A thing that happened (按事分组): a full row.
        row: "min-h-ctl-row px-2 text-sm text-text",
        // Docked panel header (e.g. Layout I bottom drawer).
        dock: "min-h-ctl-sm shrink-0 rounded-none px-4 text-xs font-medium text-secondary hover:text-text",
      },
    },
    defaultVariants: { look: "quiet" },
  },
);

/**
 * Something folded: its one-line summary is the button; the chevron turns
 * when open. Two levels at most (ui-guidelines 7.6). Opening and closing
 * slide the height (duration-base); reduced motion makes it instant
 * (9.2). Folded content stays in the page, so the browser's find can
 * reach it and opens the fold.
 */
export function Disclosure({
  summary,
  children,
  open,
  defaultOpen,
  onOpenChange,
  look,
}: {
  summary: ReactNode;
  children: ReactNode;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  look?: "quiet" | "row" | "dock";
}) {
  const dock = look === "dock";
  return (
    <Base.Root
      {...(open !== undefined ? { open } : {})}
      {...(defaultOpen !== undefined ? { defaultOpen } : {})}
      onOpenChange={(next) => onOpenChange?.(next)}
      className={dock ? "flex min-h-0 flex-initial flex-col" : undefined}
    >
      <Base.Trigger className={trigger({ look })}>
        <ForwardIcon
          aria-hidden
          className="size-3.5 shrink-0 text-tertiary transition-transform duration-fast ease-standard group-data-[panel-open]/disclosure:rotate-90"
        />
        <span className="flex min-w-0 flex-1 items-center gap-1.5">{summary}</span>
      </Base.Trigger>
      <Base.Panel
        hiddenUntilFound
        className={
          dock
            ? "motion-collapse flex min-h-0 flex-initial flex-col overflow-hidden [&[hidden]:not([hidden='until-found'])]:hidden"
            : "motion-collapse [&[hidden]:not([hidden='until-found'])]:hidden"
        }
      >
        {children}
      </Base.Panel>
    </Base.Root>
  );
}
