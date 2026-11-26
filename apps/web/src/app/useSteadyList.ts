import { useEffect, useRef, useState, type PointerEvent, type UIEvent } from "react";

import { steadyOrder } from "./steady";

const SETTLE_MS = 1500;

/**
 * Whether the user's hand is on a list (ui-guidelines 7.10, ui-polish U8's
 * R8): a finger or the mouse down on it, or it scrolling, and 1.5 s after
 * that stops. Spread `bind` on the element that scrolls; give `held` to
 * every useSteadyList inside it, so the whole page holds still at once.
 */
export function useHold() {
  const [held, setHeld] = useState(false);
  const pressing = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const settle = () => {
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setHeld(false), SETTLE_MS);
  };
  const bind = {
    onPointerDown: (_event: PointerEvent) => {
      pressing.current = true;
      clearTimeout(timer.current);
      setHeld(true);
    },
    onPointerUp: (_event: PointerEvent) => {
      pressing.current = false;
      settle();
    },
    onPointerCancel: (_event: PointerEvent) => {
      pressing.current = false;
      settle();
    },
    onScroll: (_event: UIEvent) => {
      setHeld(true);
      if (!pressing.current) settle();
    },
  };
  return { held, bind };
}

interface Shown<T> {
  /** Drawn at least once: from then on a held list keeps this order. */
  init: boolean;
  order: string[];
  /** The data each shown row was last drawn with: kept for rows whose data has left. */
  data: ReadonlyMap<string, T>;
}

/**
 * A list that does not move under the user's hand (ui-guidelines 7.10).
 * Rows keep the place they first had; a change of state only changes their
 * words. While `held` (useHold), nothing comes, goes or moves: the changes
 * wait and land together.
 *
 * `keep`: rows to show whatever the data says, with the item given (a
 * card being answered, then saying 「已允许」 for 2 s after its data left).
 */
export function useSteadyList<T>(items: readonly T[], keyOf: (item: T) => string, held: boolean, keep: ReadonlyMap<string, T> = new Map()): T[] {
  const [shown, setShown] = useState<Shown<T>>({ init: false, order: [], data: new Map() });
  const byKey = new Map(items.map((item) => [keyOf(item), item] as const));
  const present = [...byKey.keys(), ...[...keep.keys()].filter((key) => !byKey.has(key))];
  const order = held && shown.init ? shown.order : steadyOrder(shown.order, present);
  const list = order.flatMap((key) => {
    const item = byKey.get(key) ?? keep.get(key) ?? shown.data.get(key);
    return item === undefined ? [] : [item];
  });
  // Remember what was drawn, for the next update (React's pattern for
  // keeping information from earlier renders).
  const moved = order.length !== shown.order.length || order.some((key, i) => key !== shown.order[i]);
  const redrawn = list.some((item) => shown.data.get(keyOf(item)) !== item);
  if (!shown.init || moved || redrawn) setShown({ init: true, order, data: new Map(list.map((item) => [keyOf(item), item] as const)) });
  return list;
}
