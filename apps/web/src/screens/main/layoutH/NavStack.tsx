import { useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";

import { useBackHandler } from "@/ui/back";
import { cn } from "@/ui/cn";
import { PaneVisible } from "@/ui/paneVisible";
import { childTakesDrag, lockAxis, velocityOf, type AxisLock, type Sample } from "@/ui/swipe";

export interface NavFrame {
  key: string;
  node: ReactNode;
}

const SWIPE_EDGE_PX = 28;
const POP_DISTANCE_RATIO = 0.35;
const POP_VELOCITY_PX_S = 300;

interface SwipeBackGesture {
  pointerId: number;
  x0: number;
  y0: number;
  lock: AxisLock;
  width: number;
  samples: Sample[];
  target: Element | null;
}

/**
 * Push/pop navigation stack for mobile and Fold right-pane details:
 * - Keeps lower frames mounted (with `inert` + `aria-hidden` + `invisible` at rest)
 *   so scroll positions and unsaved drafts survive pushes and pops.
 * - Slides pushed frames in from the trailing edge (`starting:translate-x-full`).
 * - Supports touch/pen edge-swipe-back from the left 28 px edge, dimming the
 *   layer underneath and popping when dragged past 35% or flung >= 300 px/s.
 */
export function NavStack({
  frames,
  onPop,
  disabled = false,
  className,
}: {
  frames: readonly NavFrame[];
  onPop: () => void;
  disabled?: boolean;
  className?: string;
}) {
  const root = useRef<HTMLDivElement>(null);
  const topLayer = useRef<HTMLDivElement>(null);
  const scrim = useRef<HTMLDivElement>(null);
  const gesture = useRef<SwipeBackGesture | null>(null);
  const [dragging, setDragging] = useState(false);
  // Frames present on initial mount appear in place without sliding in from offscreen.
  const [initialKeys] = useState(() => new Set(frames.map((f) => f.key)));

  const count = frames.length;
  const canSwipeBack = count > 1 && !disabled;
  useBackHandler(count > 1 ? frames.at(-1)?.key : undefined, () => {
    if (!disabled && !dragging) onPop();
    return true;
  }, "page");

  const setDragOffset = (dx: number, animate: boolean) => {
    const el = topLayer.current;
    const width = root.current?.clientWidth || 1;
    const clamped = Math.max(0, Math.min(width, dx));
    if (el) {
      el.style.transition = animate ? "" : "none";
      el.style.transform = clamped > 0 ? `translateX(${clamped}px)` : "";
    }
    if (scrim.current) {
      scrim.current.style.transition = animate ? "" : "none";
      scrim.current.style.opacity = String(Math.max(0, 1 - clamped / width));
    }
  };

  const resetDragStyles = () => {
    if (topLayer.current) {
      topLayer.current.style.transition = "";
      topLayer.current.style.transform = "";
    }
    if (scrim.current) {
      scrim.current.style.transition = "";
      scrim.current.style.opacity = "";
    }
  };

  const onPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!canSwipeBack || event.pointerType === "mouse" || !event.isPrimary || event.button !== 0 || !root.current) return;
    const rect = root.current.getBoundingClientRect();
    if (event.clientX - rect.left > SWIPE_EDGE_PX) return;
    gesture.current = {
      pointerId: event.pointerId,
      x0: event.clientX,
      y0: event.clientY,
      lock: "pending",
      width: rect.width || 1,
      samples: [{ x: event.clientX, t: event.timeStamp }],
      target: event.target instanceof Element ? event.target : null,
    };
  };

  const onPointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const g = gesture.current;
    if (!g || g.pointerId !== event.pointerId || g.lock === "vertical") return;
    const dx = event.clientX - g.x0;
    const dy = event.clientY - g.y0;
    if (g.lock === "pending") {
      const lock = lockAxis(dx, dy);
      if (lock === "pending") return;
      if (lock === "vertical" || dx < 0 || !root.current || childTakesDrag(g.target, root.current, dx)) {
        gesture.current = null;
        return;
      }
      g.lock = "horizontal";
      setDragging(true);
      root.current.setPointerCapture(event.pointerId);
      const focused = document.activeElement;
      if (focused instanceof HTMLElement && (focused.isContentEditable || focused.matches("input, textarea, select"))) focused.blur();
      window.getSelection()?.removeAllRanges();
    }
    event.preventDefault();
    g.samples.push({ x: event.clientX, t: event.timeStamp });
    if (g.samples.length > 20) g.samples.splice(0, g.samples.length - 20);
    setDragOffset(dx, false);
  };

  const finishSwipe = (event: ReactPointerEvent<HTMLDivElement>, cancelled: boolean) => {
    const g = gesture.current;
    if (!g || g.pointerId !== event.pointerId) return;
    gesture.current = null;
    if (g.lock !== "horizontal") return;
    const dx = Math.max(0, event.clientX - g.x0);
    g.samples.push({ x: event.clientX, t: event.timeStamp });
    const vx = velocityOf(g.samples);
    const shouldPop = !cancelled && (dx >= g.width * POP_DISTANCE_RATIO || vx >= POP_VELOCITY_PX_S);
    if (!shouldPop) {
      setDragOffset(0, true);
      setDragging(false);
      return;
    }
    if ("vibrate" in navigator) navigator.vibrate(8);
    setDragOffset(g.width, true);
    const reduced = typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    window.setTimeout(() => {
      resetDragStyles();
      setDragging(false);
      onPop();
    }, reduced ? 0 : 180);
  };

  return (
    <div
      ref={root}
      data-nav-stack=""
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={(e) => finishSwipe(e, false)}
      onPointerCancel={(e) => finishSwipe(e, true)}
      className={cn("relative h-full min-h-0 overflow-hidden bg-bg touch-pan-y overscroll-x-none", className)}
    >
      {frames.map((frame, index) => {
        const isTop = index === count - 1;
        const isUnderTop = index === count - 2;
        const isBase = index === 0;
        const animatePush = !isBase && !initialKeys.has(frame.key);
        const peeking = dragging && isUnderTop;
        const hidden = !isTop;
        return (
          <div
            key={frame.key}
            ref={isTop && !isBase ? topLayer : undefined}
            data-nav-layer={isTop ? "top" : isUnderTop ? "under" : "deep"}
            inert={hidden}
            aria-hidden={hidden ? true : undefined}
            className={cn(
              isBase
                ? "isolate h-full min-h-0"
                : animatePush
                  ? "absolute inset-0 isolate z-10 bg-bg shadow-dialog transition-transform duration-base ease-out starting:translate-x-full"
                  : "absolute inset-0 isolate z-10 bg-bg shadow-dialog transition-transform duration-base ease-out",
              hidden && !peeking && "invisible",
            )}
          >
            <PaneVisible value={isTop}>{frame.node}</PaneVisible>
            {peeking ? (
              <div
                ref={scrim}
                aria-hidden
                className="pointer-events-none absolute inset-0 z-20 bg-scrim transition-opacity duration-base ease-out"
              />
            ) : null}
          </div>
        );
      })}
    </div>
  );
}
