import { useEffect, useLayoutEffect, useRef, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";

import { cn } from "@/ui/cn";
import { DeckPane } from "@/ui/SwipeDeck";
import { EDGE_GUARD_PX, childTakesDrag, lockAxis, settle, velocityOf, type AxisLock, type Sample } from "@/ui/swipe";

const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);

interface Gesture {
  pointerId: number;
  x0: number;
  y0: number;
  lock: AxisLock;
  /** The panel's width when the drag began. */
  width: number;
  samples: Sample[];
  target: Element | null;
}

/**
 * The SuperAgent on a Fold open, layout F (19-pick, agy note 4): a 420 px
 * panel that comes over the right of the page, leaving the left half (the
 * waiting items, or the conversation) in view. A left swipe anywhere on
 * the page brings it in with the finger; a right swipe on it puts it
 * away. The rules are SwipeDeck's (src/ui/swipe.ts): 30°, 12 px, a fling
 * of 300 px/s or half the panel commits; sideways scrollers scroll first;
 * the window's left edge is the system's. ⌘J (Ctrl+J) toggles; Esc from
 * inside closes. Hidden, the panel is inert and its page is told so.
 */
export function FoldOverlay({
  main,
  aside,
  open,
  onOpenChange,
  disabled = false,
}: {
  main: ReactNode;
  aside: ReactNode;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** No swiping while a sheet is over it. */
  disabled?: boolean;
}) {
  const root = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLElement>(null);
  const gesture = useRef<Gesture | null>(null);
  const swallowClick = useRef(false);
  const openRef = useRef(open);
  const returnFocus = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    openRef.current = open;
    const element = panel.current;
    if (element && gesture.current?.lock !== "horizontal") element.style.translate = "";
  }, [open]);

  // ⌘J / Ctrl+J; the focus follows into the panel and back.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.isComposing) return;
      const shortcut = (MAC ? event.metaKey : event.ctrlKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "j";
      const escape = event.key === "Escape" && openRef.current && !event.defaultPrevented && event.target instanceof Node && panel.current?.contains(event.target);
      if (!shortcut && !escape) return;
      event.preventDefault();
      const next = shortcut ? !openRef.current : false;
      if (next) {
        returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
        requestAnimationFrame(() => panel.current?.focus({ preventScroll: true }));
      } else {
        const back = returnFocus.current;
        returnFocus.current = null;
        if (back?.isConnected) requestAnimationFrame(() => back.focus({ preventScroll: true }));
      }
      onOpenChange(next);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onOpenChange]);

  // A drag the panel took must not scroll the page under it.
  useEffect(() => {
    const element = root.current;
    if (!element) return;
    const onTouchMove = (event: TouchEvent) => {
      if (gesture.current?.lock === "horizontal" && event.cancelable) event.preventDefault();
    };
    element.addEventListener("touchmove", onTouchMove, { passive: false });
    return () => element.removeEventListener("touchmove", onTouchMove);
  }, []);

  /** Where the panel sits for a finger `dx` from where it went down: 0 shown, width hidden. */
  const offsetFor = (dx: number, g: Gesture) => Math.min(g.width, Math.max(0, (openRef.current ? 0 : g.width) + dx));

  const onPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    swallowClick.current = false;
    if (disabled || !event.isPrimary || event.button !== 0 || !panel.current) return;
    if (event.clientX < EDGE_GUARD_PX) return;
    const inPanel = event.target instanceof Node && panel.current.contains(event.target);
    // Closed: a swipe anywhere on the page; open: a swipe on the panel.
    if (openRef.current !== inPanel) return;
    gesture.current = {
      pointerId: event.pointerId,
      x0: event.clientX,
      y0: event.clientY,
      lock: "pending",
      width: panel.current.offsetWidth,
      samples: [{ x: event.clientX, t: event.timeStamp }],
      target: event.target instanceof Element ? event.target : null,
    };
  };

  const onPointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const g = gesture.current;
    if (!g || g.pointerId !== event.pointerId || g.lock === "vertical") return;
    const dx = event.clientX - g.x0;
    if (g.lock === "pending") {
      const lock = lockAxis(dx, event.clientY - g.y0);
      if (lock === "pending") return;
      // Only towards the other state: left to open, right to close.
      const towards = openRef.current ? dx > 0 : dx < 0;
      if (lock === "vertical" || !towards || !root.current || childTakesDrag(g.target, root.current, dx)) {
        gesture.current = null;
        return;
      }
      g.lock = "horizontal";
      root.current.setPointerCapture(event.pointerId);
      const focused = document.activeElement;
      if (focused instanceof HTMLElement && (focused.isContentEditable || focused.matches("input, textarea, select"))) focused.blur();
      window.getSelection()?.removeAllRanges();
      root.current.style.userSelect = "none";
      if (panel.current) panel.current.style.transition = "none";
    }
    event.preventDefault();
    g.samples.push({ x: event.clientX, t: event.timeStamp });
    if (g.samples.length > 20) g.samples.splice(0, g.samples.length - 20);
    // `translate`, not `transform`: the resting classes set the translate property.
    if (panel.current) panel.current.style.translate = `${offsetFor(dx, g)}px 0`;
  };

  const release = (event: ReactPointerEvent<HTMLDivElement>, cancelled: boolean) => {
    const g = gesture.current;
    if (!g || g.pointerId !== event.pointerId) return;
    gesture.current = null;
    if (g.lock !== "horizontal") return;
    swallowClick.current = true;
    const wasOpen = openRef.current;
    const next = cancelled ? wasOpen : settle({ open: wasOpen, dx: event.clientX - g.x0, velocity: velocityOf(g.samples), width: g.width });
    if (root.current) root.current.style.userSelect = "";
    const element = panel.current;
    if (element) {
      element.style.transition = "";
      element.style.translate = "";
    }
    if (next !== wasOpen) {
      if ("vibrate" in navigator) navigator.vibrate(8);
      onOpenChange(next);
    }
  };

  return (
    <div
      ref={root}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={(e) => release(e, false)}
      onPointerCancel={(e) => release(e, true)}
      onClickCapture={(e) => {
        if (!swallowClick.current) return;
        swallowClick.current = false;
        e.preventDefault();
        e.stopPropagation();
      }}
      className="relative h-full min-h-0 touch-pan-y overflow-hidden overscroll-x-none"
    >
      <section aria-label="现在" className="h-full min-h-0">
        {main}
      </section>
      <section
        ref={panel}
        aria-label="SuperAgent"
        tabIndex={-1}
        inert={!open}
        aria-hidden={open ? undefined : true}
        className={cn(
          "absolute inset-y-0 right-0 z-30 w-105 max-w-full border-l border-border bg-bg outline-none transition-transform duration-base ease-standard",
          // No shadow while it waits off the edge: it would show along the page's right side.
          open ? "translate-x-0 shadow-lg" : "translate-x-full",
        )}
      >
        <DeckPane visible={open}>{aside}</DeckPane>
      </section>
    </div>
  );
}
