// The decisions behind the strip's gesture (ShellPager), as pure functions, so they can
// be tested without a DOM. A drag
// locks to one axis past a dead zone, follows the finger with a rubber
// band past the ends, and on release commits on a fling or past half the
// width, else springs back. Content that scrolls sideways scrolls first.

/** Movement below this is not a drag yet, in px. */
export const DEAD_ZONE_PX = 12;
/** A drag within this angle of the horizontal is a page swipe. */
export const MAX_ANGLE_DEG = 30;
/** Release speed that commits however far the drag went, in px/s. */
export const FLING_PX_PER_S = 300;
/** Past the ends the page moves this fraction of the finger. */
export const RUBBER_BAND = 1 / 3;
/** Touches starting this close to the window's left edge belong to the system's back gesture. */
export const EDGE_GUARD_PX = 20;
/** Velocity is measured over the last this many ms of the drag. */
export const VELOCITY_WINDOW_MS = 100;

export type AxisLock = "pending" | "horizontal" | "vertical";

/** Which way a drag goes once it has moved past the dead zone. */
export function lockAxis(dx: number, dy: number, deadZone = DEAD_ZONE_PX, maxAngleDeg = MAX_ANGLE_DEG): AxisLock {
  if (Math.hypot(dx, dy) < deadZone) return "pending";
  const angle = (Math.atan2(Math.abs(dy), Math.abs(dx)) * 180) / Math.PI;
  return angle < maxAngleDeg ? "horizontal" : "vertical";
}

export interface Sample {
  x: number;
  /** ms */
  t: number;
}

/** Speed over the last VELOCITY_WINDOW_MS of the samples, in px/s; 0 with fewer than two. */
export function velocityOf(samples: readonly Sample[], windowMs = VELOCITY_WINDOW_MS): number {
  const last = samples.at(-1);
  if (!last) return 0;
  let first = last;
  for (let i = samples.length - 2; i >= 0; i--) {
    const s = samples[i];
    if (!s || last.t - s.t > windowMs) break;
    first = s;
  }
  const dt = last.t - first.t;
  return dt > 0 ? ((last.x - first.x) / dt) * 1000 : 0;
}

export interface ScrollMetrics {
  scrollLeft: number;
  scrollWidth: number;
  clientWidth: number;
}

/**
 * Whether content that scrolls sideways can still scroll for a finger
 * moving `dx` (left: towards its right end). At its end it hands the
 * gesture over, so the next swipe there turns the page.
 */
export function canScrollFurther({ scrollLeft, scrollWidth, clientWidth }: ScrollMetrics, dx: number): boolean {
  const max = scrollWidth - clientWidth;
  if (max <= 1) return false;
  return dx < 0 ? scrollLeft < max - 1 : dx > 0 ? scrollLeft > 1 : false;
}

/** Marks content that handles its own sideways drags: the deck never takes a swipe that starts in it. */
export const SWIPE_IGNORE_ATTR = "data-swipe-ignore";

/**
 * Whether something between `target` and `root` takes this sideways
 * drag first: it is marked SWIPE_IGNORE_ATTR, or it scrolls sideways and
 * can still go that way.
 */
export function childTakesDrag(target: Element | null, root: Element, dx: number): boolean {
  for (let el = target; el && el !== root; el = el.parentElement) {
    if (el.hasAttribute(SWIPE_IGNORE_ATTR)) return true;
    if (el.scrollWidth > el.clientWidth + 1) {
      const overflow = getComputedStyle(el).overflowX;
      if ((overflow === "auto" || overflow === "scroll") && canScrollFurther(el, dx)) return true;
    }
  }
  return false;
}
