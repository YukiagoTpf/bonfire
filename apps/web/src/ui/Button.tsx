/**
 * Text button primitive (design-system 2.3, 3.6, 4.1, 5.1).
 *
 * Tactile bevel and press shadow inversion adapted from coss-ui
 * (https://github.com/cosscom/ui, packages/ui/src/components/button.tsx;
 * MIT License, Copyright (c) 2025 coss.com and Origin UI).
 */
import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";
import type { MouseEvent } from "react";

import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon } from "./icons";
import { Spinner } from "./Spinner";

installFocusModalityTracker();

// Control sizes and type follow the pointer via tokens (web-ui 3.1); sm expands
// its invisible touch hit area on coarse pointers to keep >= 44 px (2.1, 2.2).
// Tactile bevel & press discipline adapted from coss-ui (MIT, button.tsx).
const button = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap font-medium outline-none select-none press focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:cursor-not-allowed disabled:opacity-45 aria-disabled:cursor-default [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        // The one solid button on a screen (design-system 2.3).
        primary:
          "bg-ink text-on-ink bevel-primary hover:bg-ink-hover active:bg-ink-pressed disabled:hover:bg-ink disabled:active:bg-ink aria-disabled:hover:bg-ink aria-disabled:active:bg-ink",
        // Machined surface button with hairline rim and top specular highlight (coss-ui craft).
        outline:
          "border-hairline border-border-input bg-surface-raised text-text bevel-control hover:bg-hover active:bg-selected disabled:hover:bg-surface-raised disabled:active:bg-surface-raised aria-disabled:hover:bg-surface-raised aria-disabled:active:bg-surface-raised",
        // Secondary: subtle ink-alpha fill without borders.
        secondary:
          "bg-control text-text hover:bg-control-hover active:bg-control-pressed disabled:hover:bg-control disabled:active:bg-control aria-disabled:hover:bg-control aria-disabled:active:bg-control",
        ghost:
          "text-text hover:bg-hover active:bg-selected disabled:hover:bg-transparent disabled:active:bg-transparent aria-disabled:hover:bg-transparent aria-disabled:active:bg-transparent",
        // Confirming something that cannot be undone (6.1); a solid deep red in both themes (danger-solid).
        danger:
          "bg-danger-solid text-on-danger-solid bevel-primary hover:bg-danger-solid-hover active:bg-danger-solid-hover disabled:hover:bg-danger-solid disabled:active:bg-danger-solid aria-disabled:hover:bg-danger-solid aria-disabled:active:bg-danger-solid",
      },
      size: {
        sm: "h-ctl-sm px-3 text-sm [&_svg]:size-3.5 pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1",
        md: "h-ctl-md px-3 text-sm [&_svg]:size-4",
        lg: "h-ctl-lg px-4 text-base [&_svg]:size-4",
      },
      shape: {
        default: "rounded-md",
        pill: "rounded-full",
      },
      /** Static visual state override for primitive gallery inspection. */
      previewState: {
        rest: "",
        hover: "",
        active: "scale-97",
        focus: "ring-2 ring-focus/45 ring-offset-2 ring-offset-bg",
      },
    },
    compoundVariants: [
      { variant: "primary", previewState: "hover", className: "bg-ink-hover" },
      { variant: "primary", previewState: "active", className: "bg-ink-pressed" },
      { variant: "outline", previewState: "hover", className: "bg-hover" },
      { variant: "outline", previewState: "active", className: "bg-selected" },
      { variant: "secondary", previewState: "hover", className: "bg-control-hover" },
      { variant: "secondary", previewState: "active", className: "bg-control-pressed" },
      { variant: "ghost", previewState: "hover", className: "bg-hover" },
      { variant: "ghost", previewState: "active", className: "bg-selected" },
      { variant: "danger", previewState: "hover", className: "bg-danger-solid-hover" },
      { variant: "danger", previewState: "active", className: "bg-danger-solid-hover" },
    ],
    defaultVariants: { variant: "secondary", size: "md", shape: "default", previewState: "rest" },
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
export function Button({
  variant,
  size,
  shape,
  previewState,
  busy = false,
  done,
  render,
  children,
  onClick,
  ...props
}: ButtonProps) {
  const own = {
    className: button({ variant, size, shape, previewState }),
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
    // Label, busy spinner and done receipt share one 1x1 grid cell so width stays locked
    // while motion-btn-slot crossfades and scales cleanly between states (design-system 5.1).
    // While busy, the label stays opacity-0 (not visibility:hidden) so screen readers keep its name.
    children: (
      <span className="relative grid min-w-0 max-w-full items-center justify-items-center">
        <span
          data-slot-state={done !== undefined || busy ? "hidden" : "visible"}
          aria-hidden={done !== undefined ? true : undefined}
          className="col-start-1 row-start-1 inline-flex min-w-0 max-w-full items-center gap-1.5 motion-btn-slot"
        >
          {children}
        </span>
        <span
          data-slot-state={done !== undefined ? "done" : "hidden"}
          aria-hidden={done === undefined ? true : undefined}
          className="col-start-1 row-start-1 inline-flex items-center gap-1.5 motion-btn-slot"
        >
          {done !== undefined ? (
            <>
              <DoneIcon aria-hidden />
              {done}
            </>
          ) : null}
        </span>
        <span
          data-slot-state={busy && done === undefined ? "visible" : "hidden"}
          aria-hidden={!busy || done !== undefined ? true : undefined}
          className="col-start-1 row-start-1 flex items-center justify-center motion-btn-slot"
        >
          {busy ? <Spinner size={size === "sm" ? "sm" : "md"} tone="current" /> : null}
        </span>
      </span>
    ),
  };
  return useRender({ defaultTagName: "button", render, props: mergeProps<"button">(own, props) });
}
