import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";
import type { MouseEvent } from "react";

import { cn } from "./cn";
import { DoneIcon } from "./icons";
import { Spinner } from "./Spinner";

// Touch screens get 44 px targets (ui-guidelines 2.1); desktop toolbars
// stay compact.
const button = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap rounded-lg font-medium outline-none transition-colors duration-fast select-none disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        // The one solid button on a screen (1.6).
        primary: "bg-ink text-on-ink hover:bg-ink/88",
        secondary: "border border-border bg-surface text-text hover:bg-hover",
        ghost: "text-text hover:bg-hover",
        // Confirming something that cannot be undone (6.1).
        danger: "bg-danger text-on-danger hover:bg-danger/88",
      },
      size: {
        // oxlint-disable-next-line bonfire/spacing-scale -- 10 px inside a small button: off the 2.4 scale; moving it changes the layout, so it waits for a decision
        sm: "h-7 px-2.5 text-xs pointer-coarse:h-11 pointer-coarse:px-3 pointer-coarse:text-sm",
        // oxlint-disable-next-line bonfire/spacing-scale -- 14 px inside a button: off the 2.4 scale; moving it changes the layout, so it waits for a decision
        md: "h-9 px-3.5 text-sm pointer-coarse:h-11 pointer-coarse:px-4",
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
    "aria-disabled": done ? true : undefined,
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
      <span className="grid items-center justify-items-center">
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
            <Spinner tone="current" />
          </span>
        ) : null}
      </span>
    ),
  };
  return useRender({ defaultTagName: "button", render, props: mergeProps<"button">(own, props) });
}
