import { useLayoutEffect, useRef, useState, type UIEvent } from "react";

import { useTransport } from "@/model/hub";
import { failureText } from "@/model/transport";
import { useActiveSpace, useSpaceManager } from "@/spaces";
import { Button } from "@/ui/Button";
import { Notice } from "@/ui/Notice";

/**
 * The scrollTop that keeps the same turn at the same viewport offset when
 * older turns (or the top button) change the content height above it.
 */
export function preservedScrollTop(before: { scrollTop: number; scrollHeight: number }, afterScrollHeight: number): number {
  return Math.max(0, before.scrollTop + (afterScrollHeight - before.scrollHeight));
}

interface ScrollHold {
  scrollTop: number;
  scrollHeight: number;
  /** True while loadEarlier is in flight; cleared one layout pass after it settles. */
  active: boolean;
}

/**
 * Scroll controller for a conversation timeline:
 * - follows the bottom while the user is near it;
 * - leaves them alone after they scroll up;
 * - while loading earlier turns above, anchors scrollTop by the scrollHeight
 *   delta so prepended turns and expanding items keep the viewport steady.
 */
export function useSessionScroll(sessionId: string) {
  const manager = useSpaceManager();
  const activeSpace = useActiveSpace();
  const spaceId = activeSpace?.id ?? "default";
  const scroller = useRef<HTMLDivElement>(null);
  const nearBottom = useRef(true);
  const hold = useRef<ScrollHold | null>(null);
  const lastKey = useRef<string | null>(null);
  const scrollKey = `${spaceId}\0${sessionId}`;

  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el) return;
    if (lastKey.current !== scrollKey) {
      lastKey.current = scrollKey;
      hold.current = null;
      const saved = manager?.getScroll(spaceId, sessionId);
      if (saved !== undefined) {
        el.scrollTop = saved;
        nearBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
      } else {
        nearBottom.current = true;
        el.scrollTop = el.scrollHeight;
      }
      return;
    }
    if (hold.current) {
      const nextTop = preservedScrollTop(hold.current, el.scrollHeight);
      el.scrollTop = nextTop;
      nearBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
      if (hold.current.active) {
        hold.current = { scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, active: true };
      } else {
        hold.current = null;
      }
      return;
    }
    if (nearBottom.current) el.scrollTop = el.scrollHeight;
  });

  const onScroll = (e: UIEvent<HTMLDivElement>) => {
    const el = e.currentTarget;
    if (hold.current) {
      if (hold.current.active) hold.current.scrollTop = el.scrollTop;
      else hold.current = null;
    }
    nearBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
    if (manager) manager.setScroll(spaceId, sessionId, el.scrollTop);
  };

  const beginHold = () => {
    const el = scroller.current;
    if (!el) return;
    nearBottom.current = false;
    hold.current = { scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, active: true };
  };

  const endHold = () => {
    if (hold.current) hold.current.active = false;
  };

  return { scroller, onScroll, beginHold, endHold };
}

/**
 * Top-of-timeline trigger to page older turns/items on demand (protocol §6.3,
 * ui-guidelines 1.3, 1.8, 5.4, 5.10). Keyed by sessionId at the call site so
 * state resets cleanly when switching sessions.
 */
export function EarlierTurns({
  sessionId,
  hasEarlier,
  onBeforeLoad,
  onAfterLoad,
}: {
  sessionId: string;
  hasEarlier?: boolean;
  onBeforeLoad: () => void;
  onAfterLoad: () => void;
}) {
  const transport = useTransport();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!hasEarlier && !error) return null;

  const load = async () => {
    if (loading) return;
    setLoading(true);
    setError(null);
    onBeforeLoad();
    try {
      await transport.loadEarlier(sessionId);
    } catch (e) {
      setError(failureText("没加载到更早的对话", e));
    } finally {
      onAfterLoad();
      setLoading(false);
    }
  };

  return (
    <div className="flex flex-col items-center gap-2">
      {hasEarlier ? (
        <Button size="sm" variant="secondary" busy={loading} onClick={() => void load()}>
          加载更早的对话
        </Button>
      ) : null}
      {error ? (
        <div className="w-full">
          <Notice tone="error" onRetry={() => void load()} retryLabel="重试加载更早的对话">
            {error}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}
