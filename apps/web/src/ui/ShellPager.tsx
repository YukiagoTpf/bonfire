import {
  createContext,
  use,
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
  type Ref,
} from "react";

import { cn } from "./cn";
import { pageProgress, settleStrip, stripOffsets, stripPosition, type Strip } from "./shellSwipe";
import { EDGE_GUARD_PX, childTakesDrag, lockAxis, velocityOf, type AxisLock, type Sample } from "./swipe";

/** Whether the page this is in shows: false on the strip's hidden pages, true outside any strip. */
const PaneVisible = createContext(true);

/**
 * Inside a strip's page: false while the page is hidden. Pages hold back
 * what only counts when seen (marking a session seen) until it is true.
 */
export function usePaneVisible(): boolean {
  return use(PaneVisible);
}

function Pane({ visible, children }: { visible: boolean; children: ReactNode }) {
  return <PaneVisible value={visible}>{children}</PaneVisible>;
}

const MAC = typeof navigator !== "undefined" && /Mac|iPhone|iPad/u.test(navigator.platform);

export interface ShellPagerHandle {
  /** -1: the drawer; 0 … the pages. From a button: the focus follows into the drawer and back. */
  go: (index: number) => void;
  index: () => number;
}

export interface ShellPage {
  key: string;
  /** Names the page for screen readers. */
  label: string;
  node: ReactNode;
}

type Listener = (progress: number, animate: boolean) => void;

interface Progress {
  subscribe: (listener: Listener) => () => void;
  current: () => number;
}

const ProgressContext = createContext<Progress | null>(null);

/**
 * Inside a ShellPager: `listener` hears where the pages are, 0 … last,
 * as the finger moves (`animate` false) and as the strip settles (true).
 * For the parts of a shared bar that follow the finger: the switch's
 * thumb, a button that changes with the page.
 */
export function useShellProgress(listener: Listener) {
  const progress = use(ProgressContext);
  const latest = useRef(listener);
  useLayoutEffect(() => {
    latest.current = listener;
  });
  useLayoutEffect(() => {
    if (!progress) return;
    latest.current(progress.current(), false);
    return progress.subscribe((p, animate) => latest.current(p, animate));
  }, [progress]);
}

/** Wheel events further apart than this end a trackpad swipe, in ms. */
const WHEEL_IDLE_MS = 140;

interface Gesture {
  pointerId: number;
  x0: number;
  y0: number;
  lock: AxisLock;
  rest: number;
  strip: Strip;
  samples: Sample[];
  target: Element | null;
}

interface WheelGesture {
  rest: number;
  strip: Strip;
  dx: number;
  samples: Sample[];
  timer: ReturnType<typeof setTimeout> | null;
  /** Settled: the rest of this swipe (the trackpad's momentum) is ignored. */
  done: boolean;
}

/**
 * The app's shell as one strip (layout H): a drawer at the start, then
 * full pages side by side, `header` a bar over the pages that moves with
 * them when the drawer comes in. Index -1 is the drawer.
 *
 * - `gestures="touch"` (phones, a Fold): a sideways drag on a page by a
 *   finger or a pen (never a mouse) moves the strip, one step at most; on release a fling or
 *   half a step commits, else it springs back, with a rubber band at the
 *   ends (shellSwipe.ts). A drag
 *   locks within 30° of the horizontal past 12 px, so lists still scroll;
 *   content that scrolls sideways scrolls first; `data-swipe-ignore`
 *   keeps a drag to its content; touches at the window's left edge are
 *   left to the system's back gesture.
 * - `gestures="wheel"` (a desktop): a two-finger sideways swipe on a
 *   trackpad does the same.
 * - `shortcut`: ⌘J (Ctrl+J) switches between the first two pages.
 *
 * Every page stays mounted, so scroll positions and drafts survive; at
 * rest the ones not shown are inert and out of the reading order (10.3),
 * and pages hear it through usePaneVisible. The drawer comes in over the
 * page it was opened from; a press on the pages' edge, Esc or a swipe
 * puts it away, back to that page. Movement follows the
 * system's reduced motion through the tokens (9.2).
 */
export function ShellPager({
  pages,
  index,
  onIndexChange,
  drawer,
  drawerLabel = "侧边栏",
  closeDrawerLabel = "收起侧边栏",
  header,
  gestures = "touch",
  disabled = false,
  shortcut = false,
  ref,
}: {
  pages: readonly ShellPage[];
  /** Controlled: -1 the drawer, else the page shown. */
  index: number;
  onIndexChange: (index: number) => void;
  drawer?: ReactNode;
  drawerLabel?: string;
  closeDrawerLabel?: string;
  /** A bar over the pages, shared by them (a switch between them, buttons that follow the page). */
  header?: ReactNode;
  gestures?: "touch" | "wheel" | "none";
  /** No swiping (a page is pushed over it, a sheet is open); the handle and the shortcut still work. */
  disabled?: boolean;
  shortcut?: boolean;
  ref?: Ref<ShellPagerHandle>;
}) {
  const root = useRef<HTMLDivElement>(null);
  const drawerPane = useRef<HTMLElement>(null);
  const stage = useRef<HTMLDivElement>(null);
  const track = useRef<HTMLDivElement>(null);
  const shade = useRef<HTMLDivElement>(null);
  const gesture = useRef<Gesture | null>(null);
  const wheel = useRef<WheelGesture | null>(null);
  const swallowClick = useRef(false);
  const returnFocus = useRef<HTMLElement | null>(null);
  const indexRef = useRef(index);
  const position = useRef(index);
  // The page the drawer came in over: it stays under the drawer and is where putting the drawer away goes.
  const under = useRef(Math.max(0, index));
  const listeners = useRef(new Set<Listener>());
  const hasDrawer = drawer !== undefined;
  const last = pages.length - 1;

  const measure = useCallback((): Strip => {
    const width = root.current?.clientWidth ?? 0;
    return { drawer: hasDrawer ? (drawerPane.current?.offsetWidth ?? 0) : 0, page: width, last };
  }, [hasDrawer, last]);

  /** Puts the strip at `p`, following the finger (no transition) or settling (the spring). */
  const apply = useCallback(
    (p: number, animate: boolean) => {
      position.current = p;
      const strip = measure();
      // While the drawer is in, or a drag that began there runs: the page under it.
      const below = indexRef.current === -1 || gesture.current?.rest === -1 ? under.current : 0;
      const { outer, inner } = stripOffsets(p, strip, below);
      const transition = animate ? "" : "none";
      for (const [element, x] of [
        [drawerPane.current, outer],
        [stage.current, outer + strip.drawer],
        [track.current, inner],
      ] as const) {
        if (!element) continue;
        element.style.transition = transition;
        element.style.transform = `translateX(${x}px)`;
      }
      if (shade.current) {
        shade.current.style.transition = transition;
        shade.current.style.opacity = String(Math.min(1, Math.max(0, -p)));
      }
      const progress = pageProgress(p, strip, below);
      for (const listener of listeners.current) listener(progress, animate);
    },
    [measure],
  );

  // The latest measure, for the progress read from outside the render.
  const measured = useRef(measure);
  useLayoutEffect(() => {
    measured.current = measure;
  }, [measure]);
  const [progress] = useState<Progress>(() => ({
    subscribe: (listener) => {
      listeners.current.add(listener);
      return () => listeners.current.delete(listener);
    },
    current: () => pageProgress(position.current, measured.current(), indexRef.current === -1 ? under.current : 0),
  }));

  // At rest where `index` says; again whenever the window changes size.
  useLayoutEffect(() => {
    const was = indexRef.current;
    indexRef.current = index;
    if (index === -1 && was >= 0) under.current = was;
    if (gesture.current?.lock === "horizontal") return;
    apply(index, was !== index);
  }, [index, apply]);
  useEffect(() => {
    const element = root.current;
    if (!element) return;
    const observer = new ResizeObserver(() => {
      if (gesture.current?.lock !== "horizontal") apply(indexRef.current, false);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [apply]);

  const change = useCallback(
    (next: number) => {
      if (next === indexRef.current) {
        apply(next, true);
        return;
      }
      onIndexChange(next);
      // A controlled owner may say no: then go back to where it says.
      requestAnimationFrame(() => {
        if (indexRef.current !== next && gesture.current === null) apply(indexRef.current, true);
      });
    },
    [apply, onIndexChange],
  );

  /** From a button or a key: the focus goes into the drawer and comes back from it. */
  const go = useCallback(
    (next: number) => {
      const was = indexRef.current;
      if (next === was) return;
      if (next === -1) {
        returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
        requestAnimationFrame(() => drawerPane.current?.focus({ preventScroll: true }));
      } else if (was === -1) {
        const back = returnFocus.current;
        returnFocus.current = null;
        if (back?.isConnected) requestAnimationFrame(() => back.focus({ preventScroll: true }));
      }
      change(next);
    },
    [change],
  );

  useImperativeHandle(ref, () => ({ go, index: () => indexRef.current }), [go]);

  // ⌘J / Ctrl+J between the first two pages; Esc puts the drawer away.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.isComposing) return;
      if (shortcut && (MAC ? event.metaKey : event.ctrlKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "j") {
        event.preventDefault();
        go(indexRef.current === 0 ? 1 : 0);
        return;
      }
      if (event.key === "Escape" && !event.defaultPrevented && indexRef.current === -1) {
        event.preventDefault();
        go(under.current);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [shortcut, go]);

  // A drag the strip took must not scroll the page under it (iOS ignores touch-action on some content).
  useEffect(() => {
    const element = root.current;
    if (!element) return;
    const onTouchMove = (event: TouchEvent) => {
      if (gesture.current?.lock === "horizontal" && event.cancelable) event.preventDefault();
    };
    element.addEventListener("touchmove", onTouchMove, { passive: false });
    return () => element.removeEventListener("touchmove", onTouchMove);
  }, []);

  // A trackpad's two-finger swipe: the wheel's sideways deltas move the strip like a finger.
  const wheels = gestures === "wheel" && !disabled;
  useEffect(() => {
    const element = root.current;
    if (!element || !wheels) return;
    const finish = () => {
      const g = wheel.current;
      if (!g || g.done) {
        wheel.current = null;
        return;
      }
      g.done = true;
      const next = settleStrip({ rest: g.rest, position: position.current, velocity: velocityOf(g.samples), strip: g.strip });
      apply(next, true);
      if (next !== g.rest) change(next);
      // The momentum still coming in belongs to this swipe: wait for it to stop.
      g.timer = setTimeout(() => {
        wheel.current = null;
      }, WHEEL_IDLE_MS);
    };
    const onWheel = (event: WheelEvent) => {
      const g = wheel.current;
      if (g?.done) {
        if (Math.abs(event.deltaX) > 0) event.preventDefault();
        if (g.timer) clearTimeout(g.timer);
        g.timer = setTimeout(() => {
          wheel.current = null;
        }, WHEEL_IDLE_MS);
        return;
      }
      if (!g) {
        if (Math.abs(event.deltaX) <= Math.abs(event.deltaY) || event.ctrlKey) return;
        const target = event.target instanceof Element ? event.target : null;
        if (childTakesDrag(target, element, -event.deltaX)) return;
        if (indexRef.current < 0) return;
        wheel.current = { rest: indexRef.current, strip: measure(), dx: 0, samples: [], timer: null, done: false };
      }
      const w = wheel.current;
      if (!w) return;
      event.preventDefault();
      w.dx -= event.deltaX;
      w.samples.push({ x: w.dx, t: event.timeStamp });
      if (w.samples.length > 20) w.samples.splice(0, w.samples.length - 20);
      apply(stripPosition(w.rest, w.dx, w.strip), false);
      if (w.timer) clearTimeout(w.timer);
      w.timer = setTimeout(finish, WHEEL_IDLE_MS);
    };
    element.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      element.removeEventListener("wheel", onWheel);
      if (wheel.current?.timer) clearTimeout(wheel.current.timer);
      wheel.current = null;
    };
  }, [wheels, apply, change, measure]);

  const swipes = gestures === "touch" && !disabled;

  const onPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    swallowClick.current = false;
    // Only a finger or a pen drags the strip: a mouse drag selects text (a desktop window 600 to 1100 wide).
    if (!swipes || event.pointerType === "mouse" || !event.isPrimary || event.button !== 0 || !root.current) return;
    // The window's left edge belongs to the system's back gesture, except to put the drawer away.
    if (event.clientX < EDGE_GUARD_PX && indexRef.current !== -1) return;
    gesture.current = {
      pointerId: event.pointerId,
      x0: event.clientX,
      y0: event.clientY,
      lock: "pending",
      rest: indexRef.current,
      strip: measure(),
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
      // The keyboard goes down with the drag.
      const focused = document.activeElement;
      if (focused instanceof HTMLElement && (focused.isContentEditable || focused.matches("input, textarea, select"))) focused.blur();
      window.getSelection()?.removeAllRanges();
      root.current.style.userSelect = "none";
    }
    event.preventDefault();
    g.samples.push({ x: event.clientX, t: event.timeStamp });
    if (g.samples.length > 20) g.samples.splice(0, g.samples.length - 20);
    apply(stripPosition(g.rest, dx, g.strip), false);
  };

  const release = (event: ReactPointerEvent<HTMLDivElement>, cancelled: boolean) => {
    const g = gesture.current;
    if (!g || g.pointerId !== event.pointerId) return;
    gesture.current = null;
    if (g.lock !== "horizontal") return;
    swallowClick.current = true;
    if (root.current) root.current.style.userSelect = "";
    // The release counts as a sample: a finger that stopped before lifting did not fling.
    g.samples.push({ x: event.clientX, t: event.timeStamp });
    const next = cancelled ? g.rest : settleStrip({ rest: g.rest, position: position.current, velocity: velocityOf(g.samples), strip: g.strip });
    apply(next, true);
    if (next !== g.rest) {
      if ("vibrate" in navigator) navigator.vibrate(8);
      // Swiping the drawer away goes back to the page it came in over.
      change(g.rest === -1 && next === 0 ? under.current : next);
    }
  };

  const drawerShown = index === -1;
  return (
    <ProgressContext value={progress}>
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
        className={cn("relative h-full min-h-0 overflow-hidden", gestures === "touch" && "touch-pan-y overscroll-x-none")}
      >
        {hasDrawer ? (
          <section
            ref={drawerPane}
            aria-label={drawerLabel}
            tabIndex={-1}
            inert={!drawerShown}
            aria-hidden={drawerShown ? undefined : true}
            className="absolute inset-y-0 left-0 z-10 w-80 max-w-[85%] bg-surface outline-none transition-transform duration-base ease-standard"
          >
            <Pane visible={drawerShown}>{drawer}</Pane>
          </section>
        ) : null}
        <div ref={stage} className="absolute inset-0 flex flex-col transition-transform duration-base ease-standard">
          <div inert={drawerShown} aria-hidden={drawerShown ? true : undefined} className="flex min-h-0 flex-1 flex-col">
            {header}
            <div className="relative min-h-0 flex-1 overflow-hidden">
              <div ref={track} className="flex h-full min-h-0 w-full transition-transform duration-base ease-standard">
                {pages.map((page, i) => {
                  const shown = index === i;
                  return (
                    <section
                      key={page.key}
                      data-shell-page={i}
                      aria-label={page.label}
                      inert={!shown}
                      aria-hidden={shown ? undefined : true}
                      className="h-full min-h-0 w-full min-w-0 shrink-0"
                    >
                      <Pane visible={shown}>{page.node}</Pane>
                    </section>
                  );
                })}
              </div>
            </div>
          </div>
          {hasDrawer ? (
            <div ref={shade} aria-hidden className="pointer-events-none absolute inset-0 bg-overlay/30 opacity-0 transition-opacity duration-base ease-standard" />
          ) : null}
          {drawerShown ? (
            <button
              type="button"
              aria-label={closeDrawerLabel}
              onClick={() => go(under.current)}
              className="absolute inset-0 cursor-default outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
            />
          ) : null}
        </div>
      </div>
    </ProgressContext>
  );
}

/**
 * The switch between a ShellPager's pages in its bar: a segmented control
 * whose thumb follows the finger (useShellProgress). Arrow keys move
 * between the segments. `dot` marks a segment with something to answer
 * there; `dotLabel` says it to screen readers.
 */
export function ShellSegment({
  items,
  value,
  onSelect,
  label,
}: {
  items: ReadonlyArray<{ label: string; dot?: boolean; dotLabel?: string }>;
  value: number;
  onSelect: (index: number) => void;
  label: string;
}) {
  const thumb = useRef<HTMLSpanElement>(null);
  const list = useRef<HTMLDivElement>(null);
  useShellProgress((p, animate) => {
    const element = thumb.current;
    if (!element) return;
    element.style.transition = animate ? "" : "none";
    element.style.transform = `translateX(${p * 100}%)`;
  });
  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const by = event.key === "ArrowRight" ? 1 : event.key === "ArrowLeft" ? -1 : 0;
    if (!by) return;
    event.preventDefault();
    const next = Math.min(items.length - 1, Math.max(0, value + by));
    onSelect(next);
    list.current?.querySelectorAll<HTMLElement>("[role=tab]")[next]?.focus();
  };
  return (
    <div
      ref={list}
      role="tablist"
      aria-label={label}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      className="relative grid min-w-0 auto-cols-fr grid-flow-col rounded-lg bg-surface-sunken p-0.5 outline-none"
    >
      {/* The thumb settles with a small spring when let go or pressed (9.1: it shows the move). */}
      <span aria-hidden className="pointer-events-none absolute inset-y-0.5 left-0.5 flex w-[calc((100%-0.25rem)/var(--segments))] transition-transform duration-slow ease-spring" ref={thumb} style={{ ["--segments" as string]: items.length }}>
        <span className="flex-1 rounded-md bg-surface shadow-thumb dark:bg-surface-raised" />
      </span>
      {items.map((item, i) => {
        const selected = i === value;
        return (
          <button
            key={item.label}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            aria-label={item.dot && item.dotLabel ? `${item.label}，${item.dotLabel}` : item.label}
            onClick={() => onSelect(i)}
            className={cn(
              "relative z-10 inline-flex h-8 min-w-0 cursor-pointer items-center justify-center gap-1.5 rounded-md px-3 text-sm whitespace-nowrap outline-none focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:h-9",
              selected ? "text-text" : "text-secondary",
            )}
          >
            <span className="truncate">{item.label}</span>
            {/* Pops in once when it comes (@starting-style), then stays still. */}
            {item.dot ? <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-waiting transition duration-slow ease-spring starting:scale-0 starting:opacity-0" /> : null}
          </button>
        );
      })}
    </div>
  );
}

/**
 * One place in a ShellPager's bar that shows a different control per page
 * (「新建会话」 on one, 「派活」 on the other): they cross-fade as the pages
 * move. Only the current page's control can be pressed or read.
 */
export function ShellMorph({ items, value }: { items: readonly ReactNode[]; value: number }) {
  const cells = useRef<Array<HTMLSpanElement | null>>([]);
  useShellProgress((p, animate) => {
    cells.current.forEach((cell, i) => {
      if (!cell) return;
      cell.style.transition = animate ? "" : "none";
      cell.style.opacity = String(Math.max(0, 1 - Math.abs(p - i)));
    });
  });
  return (
    <span className="grid shrink-0">
      {items.map((item, i) => {
        const current = i === value;
        return (
          <span
            // oxlint-disable-next-line react/no-array-index-key -- one cell per page, in the pages' fixed order
            key={i}
            ref={(el) => {
              cells.current[i] = el;
            }}
            inert={!current}
            aria-hidden={current ? undefined : true}
            className={cn("col-start-1 row-start-1 transition-opacity duration-base ease-standard", !current && "pointer-events-none")}
          >
            {item}
          </span>
        );
      })}
    </span>
  );
}
