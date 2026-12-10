import { mergeProps } from "@base-ui/react/merge-props";
import { useRender } from "@base-ui/react/use-render";
import type { ReactNode } from "react";

import { cn } from "./cn";

export type KbdProps = useRender.ComponentProps<"kbd">;

/** Keyboard shortcut key cap (e.g. ⌘, K, Esc). */
export function Kbd({ render, ...props }: KbdProps) {
  return useRender({
    defaultTagName: "kbd",
    render,
    props: mergeProps<"kbd">(
      {
        className:
          "inline-flex h-4 min-w-4 shrink-0 items-center justify-center rounded-xs border-hairline border-border-input bg-surface-sunken px-1 font-mono text-2xs font-medium text-secondary shadow-xs select-none",
      },
      props,
    ),
  });
}

/** Groups a multi-key shortcut sequence tightly together. */
export function KbdGroup({ className, children }: { className?: string; children: ReactNode }) {
  return <span className={cn("inline-flex items-center gap-0.5", className)}>{children}</span>;
}
