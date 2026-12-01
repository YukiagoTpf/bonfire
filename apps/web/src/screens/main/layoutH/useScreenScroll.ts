import { useLayoutEffect, useRef, type UIEvent } from "react";

import { useActiveSpace, useSpaceManager } from "@/spaces";

const FALLBACK_SCROLLS = new Map<string, number>();

/**
 * Remembers a list or page's scroll offset across navigation pushes, pops and
 * space switches (stored in SpaceManager per space, with an in-memory fallback
 * for standalone gallery demos).
 */
export function useScreenScroll(key: string | undefined, disabled = false) {
  const manager = useSpaceManager();
  const activeSpace = useActiveSpace();
  const spaceId = activeSpace?.id ?? "default";
  const scroller = useRef<HTMLDivElement>(null);
  const restoredKey = useRef<string | null>(null);
  const fullKey = key ? `screen:${key}` : undefined;

  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el || !fullKey || disabled) return;
    const token = `${spaceId}\0${fullKey}`;
    if (restoredKey.current === token) return;
    restoredKey.current = token;
    const saved = manager ? manager.getScroll(spaceId, fullKey) : FALLBACK_SCROLLS.get(token);
    if (saved !== undefined) el.scrollTop = saved;
  }, [disabled, fullKey, manager, spaceId]);

  const onScroll = (event: UIEvent<HTMLDivElement>) => {
    if (!fullKey || disabled) return;
    const top = event.currentTarget.scrollTop;
    if (manager) manager.setScroll(spaceId, fullKey, top);
    else FALLBACK_SCROLLS.set(`${spaceId}\0${fullKey}`, top);
  };

  return { scroller, onScroll };
}
