import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import { cva, type VariantProps } from "class-variance-authority";
import type { MouseEvent } from "react";

import { DoneIcon, type Icon } from "./icons";
import { Spinner } from "./Spinner";
import { Tooltip } from "./Tooltip";

const iconButton = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center rounded-lg outline-none transition-colors duration-fast disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        ghost: "text-secondary hover:bg-hover hover:text-text",
        secondary: "border border-border bg-surface text-text hover:bg-hover",
        // Send: the session page's one solid button (1.6).
        primary: "bg-ink text-on-ink hover:bg-ink/88",
        // Stop while the agent works (1.6).
        danger: "bg-danger text-on-danger hover:bg-danger/88",
      },
      size: {
        compact: "size-5 pointer-coarse:size-11 [&_svg]:size-3",
        sm: "size-7 pointer-coarse:size-11 [&_svg]:size-4",
        md: "size-9 pointer-coarse:size-11 [&_svg]:size-5",
      },
      shape: { square: "", round: "rounded-full" },
    },
    defaultVariants: { variant: "ghost", size: "md", shape: "square" },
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
    className: iconButton({ variant, size, shape }),
    type: render ? undefined : ("button" as const),
    "aria-label": label,
    "aria-keyshortcuts": keyShortcuts,
    "aria-busy": busy || undefined,
    onClick: (event: MouseEvent<HTMLButtonElement>) => {
      if (busy) {
        event.preventDefault();
        return;
      }
      onClick?.(event);
    },
    children: busy ? <Spinner tone="current" /> : done ? <DoneIcon aria-hidden /> : <IconGlyph aria-hidden />,
  };
  const element = useRender({ defaultTagName: "button", render, props: mergeProps<"button">(own, props) });
  return noTooltip ? element : <Tooltip label={hint ? `${label}（${hint}）` : label}>{element}</Tooltip>;
}
