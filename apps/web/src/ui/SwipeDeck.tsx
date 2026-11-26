import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
  type Ref,
} from "react";

import { cn } from "./cn";
import { EDGE_GUARD_PX, childTakesDrag, dragOffset, lockAxis, settle, velocityOf, type AxisLock, type Sample } from "./swipe";

export interface SwipeDeckHandle {
  open: () => void;
  close: () => void;
  toggle: () => void;
  isOpen: () => boolean;
}

/** Whether the page this is in shows: false on SwipeDeck's hidden page, true outside any deck. */
const PaneVisible = createContext(true);

/**
 * Inside a SwipeDeck page: false while the page is hidden. Pages hold
 * back what only counts when seen (marking a session seen) until it is
 * true (docs: the SuperAgent swipe, rule 3).
 */
export function useDeckPaneVisible(): boolean {
  return useContext(PaneVisible);
}

/** For a layout's own two-page container (layout F's Fold overlay): tells the pages inside whether they show. */
export function DeckPane({ visible, children }: { visible: boolean; children: ReactNode }) {
  return <PaneVisible value={visible}>{children}</PaneVisible>;
}

const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);

/** ⌘J on a Mac, Ctrl+J elsewhere: the SuperAgent's shortcut (8.11). */
export const DECK_SHORTCUT_HINT = MAC ? "⌘J" : "Ctrl+J";

interface Gesture {
  pointerId: number;
  x0: number;
  y0: number;
  lock: AxisLock;
  width: number;
  samples: Sample[];
  target: Element | null;
}

/**
 * Two pages side by side, the SuperAgent (`aside`) to the right of the
 * page the user is on (`main`):
 *
 * - `mode="pager"` (phones, a Fold's column): a left swipe on `main`
 *   brings the aside in with the finger, a right swipe on it goes back.
 *   The drag locks within 30° of the horizontal past 12 px; on release a
 *   fling (300 px/s) or half the width commits, else it springs back,
 *   with a rubber band at the ends. Content that scrolls sideways (code,
 *   tables, a card strip) scrolls first and hands over at its end; mark
 *   content that drags itself with `data-swipe-ignore`. Touches at the
 *   window's left edge are left to the system's back gesture.
 * - `mode="drawer"` (desktop): the aside slides in from the right, 420 px
 *   over the page; `pinned` puts it beside the page instead.
 *
 * Both pages stay mounted in either mode, so scroll positions and drafts
 * survive; the hidden one is inert and aria-hidden. A drag closes the
 * keyboard. ⌘J (Ctrl+J) toggles unless `shortcut` is false; Esc closes
 * the unpinned drawer from inside it. Open it from a button with the
 * handle (`ref`) or `open`/`onOpenChange`. Movement follows the system's
 * reduced motion through the tokens (9.2).
 */
export function SwipeDeck({
  main,
  aside,
  mainLabel,
  asideLabel = "SuperAgent",
  open: controlled,
  defaultOpen = false,
  onOpenChange,
  mode = "pager",
  pinned = false,
  shortcut = true,
  disabled = false,
  ref,
}: {
  main: ReactNode;
  /** The SuperAgent page. */
  aside: ReactNode;
  /** Names the two pages for screen readers. */
  mainLabel?: string;
  asideLabel?: string;
  /** Controlled: whether the aside shows. */
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  mode?: "pager" | "drawer";
  /** Drawer only: beside the page, not over it. */
  pinned?: boolean;
  /** ⌘J / Ctrl+J toggles the aside. Off where another deck on the page owns it. */
  shortcut?: boolean;
  /** No swiping (a sheet is open over it); the handle still works. */
  disabled?: boolean;
  ref?: Ref<SwipeDeckHandle>;
}) {
  const [own, setOwn] = useState(defaultOpen);
  const open = controlled ?? own;
  const root = useRef<HTMLDivElement>(null);
  const track = useRef<HTMLDivElement>(null);
  const asidePane = useRef<HTMLElement>(null);
  const gesture = useRef<Gesture | null>(null);
  const swallowClick = useRef(false);
  const returnFocus = useRef<HTMLElement | null>(null);
  const openRef = useRef(open);
  useLayoutEffect(() => {
    openRef.current = open;
  }, [open]);

  const setOpen = useCallback(
    (next: boolean) => {
      if (next === openRef.current) return;
      if (controlled === undefined) setOwn(next);
      onOpenChange?.(next);
    },
    [controlled, onOpenChange],
  );

  /** From a button or the shortcut: focus follows into the aside and back. */
  const setOpenByCommand = useCallback(
    (next: boolean) => {
      if (next === openRef.current) return;
      if (next) {
        returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
        requestAnimationFrame(() => asidePane.current?.focus({ preventScroll: true }));
      } else {
        const back = returnFocus.current;
        returnFocus.current = null;
        if (back?.isConnected) requestAnimationFrame(() => back.focus({ preventScroll: true }));
      }
      setOpen(next);
    },
    [setOpen],
  );

  useImperativeHandle(
    ref,
    () => ({
      open: () => setOpenByCommand(true),
      close: () => setOpenByCommand(false),
      toggle: () => setOpenByCommand(!openRef.current),
      isOpen: () => openRef.current,
    }),
    [setOpenByCommand],
  );

  // ⌘J / Ctrl+J anywhere; Esc inside the unpinned drawer.
  useEffect(() => {
    if (!shortcut) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.isComposing) return;
      if ((MAC ? event.metaKey : event.ctrlKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "j") {
        event.preventDefault();
        setOpenByCommand(!openRef.current);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [shortcut, setOpenByCommand]);

  // Esc from inside the drawer over the page closes it; inner handlers that used Esc (interrupt) win.
  const escCloses = mode === "drawer" && !pinned && open;
  useEffect(() => {
    if (!escCloses) return;
    // On the window, so React's own handlers inside have run and could take the key.
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented || event.isComposing) return;
      if (!(event.target instanceof Node) || !asidePane.current?.contains(event.target)) return;
      event.preventDefault();
      setOpenByCommand(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [escCloses, setOpenByCommand]);

  // The track's resting place; during a drag it is set from the pointer handlers.
  useLayoutEffect(() => {
    const element = track.current;
    if (!element || gesture.current?.lock === "horizontal") return;
    element.style.transform = mode === "pager" && open ? "translateX(-100%)" : "";
  }, [open, mode]);

  // A drag the deck took must not scroll the page under it (iOS ignores touch-action on some content).
  useEffect(() => {
    const element = root.current;
    if (!element) return;
    const onTouchMove = (event: TouchEvent) => {
      if (gesture.current?.lock === "horizontal" && event.cancelable) event.preventDefault();
    };
    element.addEventListener("touchmove", onTouchMove, { passive: false });
    return () => element.removeEventListener("touchmove", onTouchMove);
  }, []);

  const swipes = mode === "pager" && !disabled;

  const onPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    swallowClick.current = false;
    if (!swipes || !event.isPrimary || event.button !== 0 || !root.current) return;
    if (event.clientX < EDGE_GUARD_PX) return;
    gesture.current = {
      pointerId: event.pointerId,
      x0: event.clientX,
      y0: event.clientY,
      lock: "pending",
      width: root.current.clientWidth,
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
      if (lock === "vertical" || !root.current || childTakesDrag(g.target, root.current, dx)) {
        gesture.current = null;
        return;
      }
      g.lock = "horizontal";
      root.current.setPointerCapture(event.pointerId);
      // The keyboard goes down with the drag (rule 5).
      const focused = document.activeElement;
      if (focused instanceof HTMLElement && (focused.isContentEditable || focused.matches("input, textarea, select"))) focused.blur();
      window.getSelection()?.removeAllRanges();
      root.current.style.userSelect = "none";
      if (track.current) track.current.style.transition = "none";
    }
    event.preventDefault();
    g.samples.push({ x: event.clientX, t: event.timeStamp });
    if (g.samples.length > 20) g.samples.splice(0, g.samples.length - 20);
    if (track.current) track.current.style.transform = `translateX(${dragOffset(dx, openRef.current, g.width)}px)`;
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
    const element = track.current;
    if (element) {
      element.style.transition = "";
      element.style.transform = next ? "translateX(-100%)" : "";
    }
    if (next !== wasOpen) {
      if ("vibrate" in navigator) navigator.vibrate(8);
      setOpen(next);
      // A controlled owner may say no: then go back to where it says.
      requestAnimationFrame(() => {
        if (element && openRef.current !== next && gesture.current === null) element.style.transform = openRef.current ? "translateX(-100%)" : "";
      });
    }
  };

  const drawer = mode === "drawer";
  const asideShown = open;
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
      className={cn("relative h-full min-h-0 overflow-hidden", drawer ? "flex" : "touch-pan-y overscroll-x-none")}
    >
      <div
        ref={track}
        className={cn("flex h-full min-h-0", drawer ? "min-w-0 flex-1" : "w-full transition-transform duration-base ease-standard")}
      >
        <section
          aria-label={mainLabel}
          inert={!drawer && asideShown}
          aria-hidden={!drawer && asideShown ? true : undefined}
          className={cn("h-full min-h-0 min-w-0", drawer ? "flex-1" : "w-full shrink-0")}
        >
          <PaneVisible value={drawer || !asideShown}>{main}</PaneVisible>
        </section>
        <section
          ref={asidePane}
          aria-label={asideLabel}
          tabIndex={-1}
          inert={!asideShown}
          aria-hidden={asideShown ? undefined : true}
          className={cn(
            "h-full min-h-0 outline-none",
            !drawer && "w-full shrink-0",
            drawer && pinned && (asideShown ? "w-105 shrink-0 border-l border-border" : "hidden"),
            drawer &&
              !pinned &&
              cn(
                "absolute inset-y-0 right-0 z-30 w-105 max-w-full border-l border-border bg-bg transition-transform duration-base ease-standard",
                // The shadow only while shown: off the edge it showed along the page's right side.
                asideShown ? "translate-x-0 shadow-lg" : "translate-x-full",
              ),
          )}
        >
          <PaneVisible value={asideShown}>{aside}</PaneVisible>
        </section>
      </div>
    </div>
  );
}
