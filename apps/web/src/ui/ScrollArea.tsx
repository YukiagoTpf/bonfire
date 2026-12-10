import { ScrollArea as BaseScrollArea } from "@base-ui/react/scroll-area";
import { cva, type VariantProps } from "class-variance-authority";
import type { ReactNode } from "react";

import { cn } from "./cn";

const edgeFadeTop = cva(
  "pointer-events-none absolute inset-x-0 top-0 z-10 h-6 bg-linear-to-b to-transparent opacity-0 transition-opacity duration-fast ease-out group-data-[overflow-y-start]/scroll:opacity-100",
  {
    variants: {
      fadeFrom: {
        bg: "from-bg",
        surface: "from-surface",
        sunken: "from-surface-sunken",
      },
    },
    defaultVariants: { fadeFrom: "surface" },
  },
);

const edgeFadeBottom = cva(
  "pointer-events-none absolute inset-x-0 bottom-0 z-10 h-6 bg-linear-to-t to-transparent opacity-0 transition-opacity duration-fast ease-out group-data-[overflow-y-end]/scroll:opacity-100",
  {
    variants: {
      fadeFrom: {
        bg: "from-bg",
        surface: "from-surface",
        sunken: "from-surface-sunken",
      },
    },
    defaultVariants: { fadeFrom: "surface" },
  },
);

export type ScrollAreaProps = VariantProps<typeof edgeFadeTop> & {
  /** Which scrollbars to render (default "vertical"). */
  orientation?: "vertical" | "horizontal" | "both";
  /** Show top/bottom gradient fade masks whenever content overflows that edge. */
  edgeFade?: boolean;
  /** Accessible label for the scrollable viewport when focusable. */
  "aria-label"?: string;
  className?: string;
  viewportClassName?: string;
  children: ReactNode;
};

/**
 * Scrollable region built on Base UI ScrollArea with thin overlay scrollbars
 * (6 px on fine pointers, widening on hover, fading in on hover/scroll) and an optional
 * top/bottom edge fade mask driven by Base UI's overflow data attributes.
 */
export function ScrollArea({
  orientation = "vertical",
  edgeFade = false,
  fadeFrom,
  "aria-label": ariaLabel,
  className,
  viewportClassName,
  children,
}: ScrollAreaProps) {
  const showVertical = orientation === "vertical" || orientation === "both";
  const showHorizontal = orientation === "horizontal" || orientation === "both";

  return (
    <BaseScrollArea.Root className={cn("group/scroll relative overflow-hidden", className)}>
      {edgeFade ? <div aria-hidden data-edge-fade="top" className={edgeFadeTop({ fadeFrom })} /> : null}
      <BaseScrollArea.Viewport
        aria-label={ariaLabel}
        className={cn(
          "size-full overscroll-contain outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
          viewportClassName,
        )}
      >
        <BaseScrollArea.Content>{children}</BaseScrollArea.Content>
      </BaseScrollArea.Viewport>
      {edgeFade ? <div aria-hidden data-edge-fade="bottom" className={edgeFadeBottom({ fadeFrom })} /> : null}
      {showVertical ? (
        <BaseScrollArea.Scrollbar
          data-overlay-scrollbar=""
          orientation="vertical"
          className="m-0.5 flex w-1.5 touch-none justify-center rounded-full opacity-0 transition-[opacity,width] duration-fast ease-out select-none hover:w-2 hover:opacity-100 pointer-coarse:hidden data-[hovering]:opacity-100 data-[scrolling]:opacity-100"
        >
          <BaseScrollArea.Thumb className="w-full rounded-full bg-border-strong" />
        </BaseScrollArea.Scrollbar>
      ) : null}
      {showHorizontal ? (
        <BaseScrollArea.Scrollbar
          data-overlay-scrollbar=""
          orientation="horizontal"
          className="m-0.5 flex h-1.5 touch-none items-center rounded-full opacity-0 transition-[opacity,height] duration-fast ease-out select-none hover:h-2 hover:opacity-100 pointer-coarse:hidden data-[hovering]:opacity-100 data-[scrolling]:opacity-100"
        >
          <BaseScrollArea.Thumb className="h-full rounded-full bg-border-strong" />
        </BaseScrollArea.Scrollbar>
      ) : null}
      {showVertical && showHorizontal ? <BaseScrollArea.Corner /> : null}
    </BaseScrollArea.Root>
  );
}
