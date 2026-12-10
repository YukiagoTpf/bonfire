import { ScrollArea as BaseScrollArea } from "@base-ui/react/scroll-area";
import type { ReactNode } from "react";

import { cn } from "./cn";

export type ScrollAreaProps = {
  /** Which scrollbars to render (default "vertical"). */
  orientation?: "vertical" | "horizontal" | "both";
  /** Apply the 10-step eased scroll edge fade mask whenever content overflows top or bottom (design-system 3.7). */
  edgeFade?: boolean;
  /** Retained for caller compatibility; eased alpha masking works over every surface automatically. */
  fadeFrom?: "bg" | "surface" | "sunken";
  /** Accessible label for the scrollable viewport when focusable. */
  "aria-label"?: string;
  className?: string;
  viewportClassName?: string;
  children: ReactNode;
};

/**
 * Scrollable region built on Base UI ScrollArea (design-system 3.7):
 * - Desktop: 6 px overlay scrollbar in secondary tone, fading in on hover/scroll.
 * - Touch & phone widths (< 1100 px): scrollbars hidden completely.
 * - `edgeFade`: 10-step eased alpha mask driven by Base UI overflow attributes.
 */
export function ScrollArea({
  orientation = "vertical",
  edgeFade = false,
  "aria-label": ariaLabel,
  className,
  viewportClassName,
  children,
}: ScrollAreaProps) {
  const showVertical = orientation === "vertical" || orientation === "both";
  const showHorizontal = orientation === "horizontal" || orientation === "both";

  return (
    <BaseScrollArea.Root data-scroll-root="" className={cn("group/scroll relative overflow-hidden", className)}>
      <BaseScrollArea.Viewport
        aria-label={ariaLabel}
        data-edge-fade={edgeFade ? "eased" : undefined}
        className={cn(
          "size-full overscroll-contain outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
          viewportClassName,
        )}
      >
        <BaseScrollArea.Content>{children}</BaseScrollArea.Content>
      </BaseScrollArea.Viewport>
      {showVertical ? (
        <BaseScrollArea.Scrollbar
          data-overlay-scrollbar=""
          orientation="vertical"
          className="scrollbar-desktop-only m-0.5 flex w-1.5 touch-none justify-center rounded-full opacity-0 transition-opacity duration-fast ease-out select-none hover:opacity-100 pointer-coarse:hidden data-[hovering]:opacity-100 data-[scrolling]:opacity-100"
        >
          <BaseScrollArea.Thumb className="w-full rounded-full bg-secondary/45" />
        </BaseScrollArea.Scrollbar>
      ) : null}
      {showHorizontal ? (
        <BaseScrollArea.Scrollbar
          data-overlay-scrollbar=""
          orientation="horizontal"
          className="scrollbar-desktop-only m-0.5 flex h-1.5 touch-none items-center rounded-full opacity-0 transition-opacity duration-fast ease-out select-none hover:opacity-100 pointer-coarse:hidden data-[hovering]:opacity-100 data-[scrolling]:opacity-100"
        >
          <BaseScrollArea.Thumb className="h-full rounded-full bg-secondary/45" />
        </BaseScrollArea.Scrollbar>
      ) : null}
      {showVertical && showHorizontal ? <BaseScrollArea.Corner /> : null}
    </BaseScrollArea.Root>
  );
}
