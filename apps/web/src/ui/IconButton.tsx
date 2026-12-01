import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";
import type { MouseEvent } from "react";

import { DoneIcon, type Icon } from "./icons";
import { Spinner } from "./Spinner";
import { Tooltip } from "./Tooltip";

const iconButton = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center outline-none select-none press press-icon focus-visible:outline-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-50 aria-disabled:cursor-default [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        ghost:
          "text-secondary hover:bg-hover hover:text-text active:bg-selected disabled:hover:bg-transparent disabled:hover:text-secondary disabled:active:bg-transparent aria-disabled:hover:bg-transparent aria-disabled:hover:text-secondary aria-disabled:active:bg-transparent",
        secondary:
          "border border-border bg-surface text-text shadow-xs before:pointer-events-none before:absolute before:inset-0 before:transition-colors before:duration-fast hover:before:bg-hover active:before:bg-selected disabled:hover:before:bg-transparent disabled:active:before:bg-transparent aria-disabled:hover:before:bg-transparent aria-disabled:active:before:bg-transparent",
        // Send: the session page's one solid button (1.6).
        primary:
          "bg-ink text-on-ink hover:bg-ink-hover active:bg-ink-pressed disabled:hover:bg-ink disabled:active:bg-ink aria-disabled:hover:bg-ink aria-disabled:active:bg-ink",
        // Stop while the agent works (1.6); a solid deep red in both themes (danger-solid).
        danger:
          "bg-danger-solid text-on-danger-solid hover:bg-danger-solid-hover active:bg-danger-solid-hover disabled:hover:bg-danger-solid disabled:active:bg-danger-solid aria-disabled:hover:bg-danger-solid aria-disabled:active:bg-danger-solid",
      },
      size: {
        // 20 px, for removing an attachment chip; a finger still gets 44x44 (2.2).
        compact: "size-5 [&_svg]:size-3 pointer-coarse:after:absolute pointer-coarse:after:-inset-3",
        // Coarse sm is 36 px; -inset-1 expands the invisible hit area to 44x44 (2.1, 2.2).
        sm: "size-ctl-sm [&_svg]:size-4 pointer-coarse:after:absolute pointer-coarse:after:-inset-1",
        // 18 px icon in a 32 px desktop / 44 px touch box keeps visual weight proportional to sm.
        md: "size-ctl-md [&_svg]:size-4.5",
      },
      shape: { square: "rounded-md before:rounded-md", round: "rounded-full before:rounded-full" },
      /** Draws the keyboard focus ring inside the hit box when flush against a clipped edge (TopBar, CodeBlock). */
      insetFocus: {
        false: "focus-visible:outline-offset-2",
        true: "focus-visible:-outline-offset-2",
      },
    },
    defaultVariants: { variant: "ghost", size: "md", shape: "square", insetFocus: false },
  },
);

export type IconButtonProps = Omit<useRender.ComponentProps<"button">, "children"> &
  VariantProps<typeof iconButton> & {
    icon: Icon;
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
  label,
  variant,
  size,
  shape,
  insetFocus,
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
    className: iconButton({ variant, size, shape, insetFocus }),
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
        {busy ? <Spinner tone="current" /> : done ? <DoneIcon aria-hidden /> : <IconGlyph aria-hidden />}
      </span>
    ),
  };
  const element = useRender({ defaultTagName: "button", render, props: mergeProps<"button">(own, props) });
  return noTooltip ? element : <Tooltip label={hint ? `${label}（${hint}）` : label}>{element}</Tooltip>;
}
