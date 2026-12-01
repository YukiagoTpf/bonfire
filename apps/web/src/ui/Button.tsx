import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";
import type { MouseEvent } from "react";

import { cn } from "./cn";
import { DoneIcon } from "./icons";
import { Spinner } from "./Spinner";

// Control sizes and type follow the pointer via tokens (web-ui 3.1); sm expands
// its invisible touch hit area on coarse pointers to keep >= 44 px (2.1, 2.2).
const button = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap rounded-md font-medium outline-none select-none press focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-50 aria-disabled:cursor-default [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        // The one solid button on a screen (1.6).
        primary:
          "bg-ink text-on-ink hover:bg-ink-hover active:bg-ink-pressed disabled:hover:bg-ink disabled:active:bg-ink aria-disabled:hover:bg-ink aria-disabled:active:bg-ink",
        // Hover paints on a before: layer so the button stays opaque over the page in both themes.
        secondary:
          "border border-border bg-surface text-text shadow-xs before:pointer-events-none before:absolute before:inset-0 before:rounded-md before:transition-colors before:duration-fast hover:before:bg-hover active:before:bg-selected disabled:hover:before:bg-transparent disabled:active:before:bg-transparent aria-disabled:hover:before:bg-transparent aria-disabled:active:before:bg-transparent",
        ghost:
          "text-text hover:bg-hover active:bg-selected disabled:hover:bg-transparent disabled:active:bg-transparent aria-disabled:hover:bg-transparent aria-disabled:active:bg-transparent",
        // Confirming something that cannot be undone (6.1); darkened on hover/active with overlay ink.
        danger:
          "bg-danger text-on-danger before:pointer-events-none before:absolute before:inset-0 before:rounded-md before:transition-colors before:duration-fast hover:before:bg-overlay/10 active:before:bg-overlay/15 disabled:hover:before:bg-transparent disabled:active:before:bg-transparent aria-disabled:hover:before:bg-transparent aria-disabled:active:before:bg-transparent",
      },
      size: {
        // oxlint-disable-next-line bonfire/spacing-scale -- 10 px horizontal padding specified for compact sm button
        sm: "h-ctl-sm px-2.5 text-sm [&_svg]:size-3.5 pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1",
        md: "h-ctl-md px-3 text-sm [&_svg]:size-4",
        lg: "h-ctl-lg px-4 text-base [&_svg]:size-4",
      },
    },
    defaultVariants: { variant: "secondary", size: "md" },
  },
);

export type ButtonProps = useRender.ComponentProps<"button"> &
  VariantProps<typeof button> & {
    /** Working on it: a spinner, the same width, no second click (1.8). */
    busy?: boolean;
    /**
     * It went through: a check and these words (「已允许」) in place of the
     * label, the same width, no second click (1.12). The caller turns it
     * off, or takes the button away, after about 2 s.
     */
    done?: string;
  };

/**
 * Words on a button say verb + object (ui-guidelines 1.3) and never wrap
 * (1.7). Pages choose variant and size; placement classes go on the
 * parent.
 */
export function Button({ variant, size, busy = false, done, render, children, onClick, ...props }: ButtonProps) {
  const own = {
    className: button({ variant, size }),
    type: render ? undefined : ("button" as const),
    "aria-busy": busy || undefined,
    "aria-disabled": busy || done ? true : undefined,
    "data-busy": busy ? "" : undefined,
    onClick: (event: MouseEvent<HTMLButtonElement>) => {
      if (busy || done) {
        event.preventDefault();
        return;
      }
      onClick?.(event);
    },
    // The label and the done words share one cell, so the width fits the longer and never changes.
    // Busy, the label is see-through rather than invisible: it stays the
    // button's name for screen readers (visibility: hidden would drop it).
    children: (
      <span className="relative grid items-center justify-items-center">
        <span className={cn("col-start-1 row-start-1 inline-flex items-center gap-1.5", done ? "invisible" : busy && "opacity-0")}>
          {children}
        </span>
        {done !== undefined ? (
          <span className="col-start-1 row-start-1 inline-flex items-center gap-1.5">
            <DoneIcon aria-hidden />
            {done}
          </span>
        ) : null}
        {busy ? (
          <span className="col-start-1 row-start-1 flex items-center justify-center">
            <Spinner size={size === "sm" ? "sm" : "md"} tone="current" />
          </span>
        ) : null}
      </span>
    ),
  };
  return useRender({ defaultTagName: "button", render, props: mergeProps<"button">(own, props) });
}
