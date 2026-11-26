import { Collapsible as Base } from "@base-ui/react/collapsible";
import { cva } from "class-variance-authority";
import type { ReactNode } from "react";

import { ForwardIcon } from "./icons";

const trigger = cva(
  "group/disclosure flex w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md text-left outline-none select-none hover:bg-hover pointer-coarse:min-h-11",
  {
    variants: {
      look: {
        // A step of the agent's work: small, secondary (docs/layout.md 11.3).
        quiet: "min-h-7 px-1.5 text-xs text-secondary",
        // A thing that happened (按事分组): a full row.
        row: "min-h-9 px-2 text-sm text-text",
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
  look?: "quiet" | "row";
}) {
  return (
    <Base.Root
      {...(open !== undefined ? { open } : {})}
      {...(defaultOpen !== undefined ? { defaultOpen } : {})}
      onOpenChange={(next) => onOpenChange?.(next)}
    >
      <Base.Trigger className={trigger({ look })}>
        <ForwardIcon
          aria-hidden
          className="size-3.5 shrink-0 text-tertiary transition-transform duration-fast group-data-[panel-open]/disclosure:rotate-90"
        />
        <span className="flex min-w-0 flex-1 items-center gap-1.5">{summary}</span>
      </Base.Trigger>
      <Base.Panel
        hiddenUntilFound
        className="h-(--collapsible-panel-height) overflow-hidden transition-[height] duration-base ease-standard data-ending-style:h-0 data-starting-style:h-0 [&[hidden]:not([hidden='until-found'])]:hidden"
      >
        {children}
      </Base.Panel>
    </Base.Root>
  );
}
