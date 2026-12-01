import { useRef, useState, type UIEvent } from "react";

/**
 * Whether the page on screen has scrolled from its top, for the shared
 * bar's hairline: at rest the bar and the page are one surface; once the
 * content goes under the bar, a line shows where the bar ends. Listens
 * in the capture phase on the strip, so every page's own scroller counts,
 * keyed by its page (ShellPager's `data-shell-page`). Sideways scrolling
 * (a code block) and things that cannot scroll down are left out.
 */
export function useScrollEdge(page: number): { edge: boolean; onScrollCapture: (event: UIEvent<HTMLElement>) => void } {
  const scrollers = useRef(new Map<number, Set<HTMLElement>>());
  const [scrolled, setScrolled] = useState<ReadonlyMap<number, boolean>>(new Map());
  const onScrollCapture = (event: UIEvent<HTMLElement>) => {
    const target = event.target;
    if (!(target instanceof HTMLElement) || target.scrollHeight <= target.clientHeight + 1) return;
    const owner = target.closest<HTMLElement>("[data-shell-page]")?.dataset.shellPage;
    if (owner === undefined) return;
    const index = Number(owner);
    const set = scrollers.current.get(index) ?? new Set<HTMLElement>();
    if (target.scrollTop > 2) set.add(target);
    else set.delete(target);
    for (const el of set) {
      if (!el.isConnected || el.scrollTop <= 2) set.delete(el);
    }
    scrollers.current.set(index, set);
    const away = set.size > 0;
    if ((scrolled.get(index) ?? false) === away) return;
    setScrolled((now) => new Map(now).set(index, away));
  };
  return { edge: scrolled.get(page) ?? false, onScrollCapture };
}

/**
 * Same capture-phase scroll hairline detector for standalone scrollable panes
 * outside ShellPager (layout I workspace, inspector, leader board, sub-pages).
 * Pass a key (e.g. active repo/tab id) so switching content clears stale edges.
 */
export function useScrollEdgeKey(key = ""): { edge: boolean; onScrollCapture: (event: UIEvent<HTMLElement>) => void } {
  const scrollers = useRef(new Map<string, Set<HTMLElement>>());
  const [scrolled, setScrolled] = useState<ReadonlyMap<string, boolean>>(new Map());
  const onScrollCapture = (event: UIEvent<HTMLElement>) => {
    const target = event.target;
    if (!(target instanceof HTMLElement) || target.scrollHeight <= target.clientHeight + 1) return;
    const set = scrollers.current.get(key) ?? new Set<HTMLElement>();
    if (target.scrollTop > 2) set.add(target);
    else set.delete(target);
    for (const el of set) {
      if (!el.isConnected || el.scrollTop <= 2) set.delete(el);
    }
    scrollers.current.set(key, set);
    const away = set.size > 0;
    if ((scrolled.get(key) ?? false) === away) return;
    setScrolled((now) => new Map(now).set(key, away));
  };
  return { edge: scrolled.get(key) ?? false, onScrollCapture };
}
