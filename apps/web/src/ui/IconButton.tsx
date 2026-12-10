import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";
import type { MouseEvent, ReactNode } from "react";

import { installFocusModalityTracker } from "./focusModality";
import { DoneIcon, type Icon } from "./icons";
import { Spinner } from "./Spinner";
import { Tooltip } from "./Tooltip";

installFocusModalityTracker();

const iconButton = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center outline-none select-none press press-icon focus-visible:ring-2 focus-visible:ring-focus/45 disabled:cursor-not-allowed disabled:opacity-45 aria-disabled:cursor-default [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        ghost:
          "text-secondary hover:bg-hover hover:text-text active:bg-selected disabled:hover:bg-transparent disabled:hover:text-secondary disabled:active:bg-transparent aria-disabled:hover:bg-transparent aria-disabled:hover:text-secondary aria-disabled:active:bg-transparent",
        outline:
          "border-hairline border-border-input bg-surface-raised text-secondary bevel-control hover:bg-hover hover:text-text active:bg-selected disabled:hover:bg-surface-raised disabled:hover:text-secondary disabled:active:bg-surface-raised aria-disabled:hover:bg-surface-raised aria-disabled:hover:text-secondary aria-disabled:active:bg-surface-raised",
        secondary:
          "bg-control text-text hover:bg-control-hover active:bg-control-pressed disabled:hover:bg-control disabled:active:bg-control aria-disabled:hover:bg-control aria-disabled:active:bg-control",
        // Send: the session page's one solid button (design-system 2.3).
        primary:
          "bg-ink text-on-ink bevel-primary hover:bg-ink-hover active:bg-ink-pressed disabled:hover:bg-ink disabled:active:bg-ink aria-disabled:hover:bg-ink aria-disabled:active:bg-ink",
        // Stop while the agent works; a solid deep red in both themes (danger-solid).
        danger:
          "bg-danger-solid text-on-danger-solid bevel-primary hover:bg-danger-solid-hover active:bg-danger-solid-hover disabled:hover:bg-danger-solid disabled:active:bg-danger-solid aria-disabled:hover:bg-danger-solid aria-disabled:active:bg-danger-solid",
      },
      size: {
        // 20 px, for removing an attachment chip; a finger still gets 44x44 (2.2).
        compact: "size-5 [&_svg]:size-3 pointer-coarse:after:absolute pointer-coarse:after:-inset-3",
        // Coarse sm is 36 px; -inset-1 expands the invisible hit area to 44x44 (2.1, 2.2).
        sm: "size-ctl-sm [&_svg]:size-4 pointer-coarse:after:absolute pointer-coarse:after:-inset-1",
        // 16 px icon in a 32 px desktop / 44 px touch box keeps icon stroke consistent.
        md: "size-ctl-md [&_svg]:size-4",
      },
      shape: { square: "rounded-md", round: "rounded-full" },
      /** Draws the keyboard focus ring inside the hit box when flush against a clipped edge (TopBar, CodeBlock). */
      insetFocus: {
        false: "focus-visible:ring-offset-2 focus-visible:ring-offset-bg",
        true: "focus-visible:ring-inset",
      },
      previewState: {
        rest: "",
        hover: "",
        active: "scale-94",
        focus: "ring-2 ring-focus/45",
      },
    },
    compoundVariants: [
      { variant: "ghost", previewState: "hover", className: "bg-hover text-text" },
      { variant: "ghost", previewState: "active", className: "bg-selected text-text" },
      { variant: "secondary", previewState: "hover", className: "bg-control-hover" },
      { variant: "secondary", previewState: "active", className: "bg-control-pressed" },
      { variant: "primary", previewState: "hover", className: "bg-ink-hover" },
      { variant: "primary", previewState: "active", className: "bg-ink-pressed" },
      { variant: "danger", previewState: "hover", className: "bg-danger-solid-hover" },
      { variant: "danger", previewState: "active", className: "bg-danger-solid-hover" },
      { insetFocus: false, previewState: "focus", className: "ring-offset-2 ring-offset-bg" },
      { insetFocus: true, previewState: "focus", className: "ring-inset" },
    ],
    defaultVariants: { variant: "ghost", size: "md", shape: "square", insetFocus: false, previewState: "rest" },
  },
);

export type IconButtonProps = Omit<useRender.ComponentProps<"button">, "children"> &
  VariantProps<typeof iconButton> & {
    icon: Icon;
    /** Optional custom icon slot (used by ComposerSendSlot to cross-fade glyphs without unmounting). */
    glyph?: ReactNode;
    /** Verb + object for screen readers and the hover label (ui-guidelines 1.2). */
    label: string;
    busy?: boolean;
    /** It worked (copied): a check for about 2 s, the same size (ui-guidelines 1.12). The caller turns it off. */
    done?: boolean;
    /** Leave out the hover label, e.g. when a menu opens from it. */
    noTooltip?: boolean;
    /** A keyboard shortcut, only in the hover label (ui-guidelines 8.11): 「Esc」. */
    hint?: string;
    /** The same shortcut for assistive technology (aria-keyshortcuts): "Escape". */
    keyShortcuts?: string;
  };

/** A small button is an icon, never one or two words (ui-guidelines 1.1). */
export function IconButton({
  icon: IconGlyph,
  glyph,
  label,
  variant,
  size,
  shape,
  insetFocus,
  previewState,
  busy = false,
  done = false,
  noTooltip = false,
  hint,
  keyShortcuts,
  render,
  onClick,
  ...props
}: IconButtonProps) {
  const own = {
    className: iconButton({ variant, size, shape, insetFocus, previewState }),
    type: render ? undefined : ("button" as const),
    "aria-label": label,
    "aria-keyshortcuts": keyShortcuts,
    "aria-busy": busy || undefined,
    "aria-disabled": busy ? true : undefined,
    onClick: (event: MouseEvent<HTMLButtonElement>) => {
      if (busy) {
        event.preventDefault();
        return;
      }
      onClick?.(event);
    },
    children: (
      <span className="relative inline-flex items-center justify-center">
        {busy ? <Spinner tone="current" /> : done ? <DoneIcon aria-hidden /> : (glyph ?? <IconGlyph aria-hidden />)}
      </span>
    ),
  };
  const element = useRender({ defaultTagName: "button", render, props: mergeProps<"button">(own, props) });
  return noTooltip ? element : <Tooltip label={hint ? `${label}（${hint}）` : label}>{element}</Tooltip>;
}
