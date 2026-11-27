// The decisions behind ShellPager's strip, as pure functions: a row of
// pages with an optional drawer at the start. Positions are numbers: -1
// is the drawer, 0 the first page, `last` the last one; in between while
// a finger drags. One gesture moves at most one step from where it began,
// with the rubber band, fling and half-way rules of swipe.ts.

import { FLING_PX_PER_S, RUBBER_BAND } from "./swipe";

export interface Strip {
  /** The drawer's width in px; 0: no drawer. */
  drawer: number;
  /** A page's width in px. */
  page: number;
  /** The last page's index. */
  last: number;
}

/** The lowest position: the drawer, or the first page without one. */
export function firstStop(strip: Strip): number {
  return strip.drawer > 0 ? -1 : 0;
}

/** How many px one step from `from` to `from + 1` takes. */
function stepWidth(strip: Strip, from: number): number {
  return from < 0 && strip.drawer > 0 ? strip.drawer : strip.page;
}

/**
 * The position for a finger `dx` px from where it went down at `rest`
 * (negative: leftwards, towards the next page). It goes one step at most;
 * past that, or past either end, it moves a third as far.
 */
export function stripPosition(rest: number, dx: number, strip: Strip, rubber = RUBBER_BAND): number {
  if (dx <= 0) {
    const width = Math.max(1, stepWidth(strip, rest));
    const bound = Math.min(rest + 1, strip.last);
    const raw = rest + -dx / width;
    return raw <= bound ? raw : bound + (raw - bound) * rubber;
  }
  const width = Math.max(1, stepWidth(strip, rest - 1));
  const bound = Math.max(rest - 1, firstStop(strip));
  const raw = rest - dx / width;
  return raw >= bound ? raw : bound - (bound - raw) * rubber;
}

/**
 * On release, where the strip rests. A fling (|velocity| ≥ 300 px/s)
 * goes one step its way; otherwise past half a step commits; else back
 * to `rest`. `velocity` is negative leftwards, as the finger moves.
 */
export function settleStrip({ rest, position, velocity, strip, fling = FLING_PX_PER_S }: { rest: number; position: number; velocity: number; strip: Strip; fling?: number }): number {
  const clamp = (n: number) => Math.min(strip.last, Math.max(firstStop(strip), n));
  if (Math.abs(velocity) >= fling) return clamp(velocity < 0 ? rest + 1 : rest - 1);
  if (position - rest >= 0.5) return clamp(rest + 1);
  if (rest - position >= 0.5) return clamp(rest - 1);
  return rest;
}

/**
 * Where the two tracks sit for a position, in px: `outer` slides the
 * drawer in from the left (it moves the drawer and the pages together),
 * `inner` moves between pages. Past the ends they keep going, so the
 * rubber band shows.
 *
 * `under`: the page the drawer came in over (a button opens it from any
 * page). It stays under the drawer, so -1 … 0 slide the drawer over that
 * page and putting the drawer away goes back to it.
 */
export function stripOffsets(position: number, strip: Strip, under = 0): { outer: number; inner: number } {
  if (strip.drawer > 0) {
    const reveal = Math.max(0, -position);
    return { outer: -strip.drawer + reveal * strip.drawer, inner: -(under + Math.max(0, position)) * strip.page };
  }
  return { outer: 0, inner: -position * strip.page };
}

/** The pages' share of a position, for a switch that follows the finger: 0 … last, never the drawer; `under` as in stripOffsets. */
export function pageProgress(position: number, strip: Strip, under = 0): number {
  return Math.min(strip.last, Math.max(0, under + Math.max(0, position)));
}
