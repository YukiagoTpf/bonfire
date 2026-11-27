import { useEffect, useLayoutEffect, useRef, useState, type DragEvent, type RefObject } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { cn } from "@/ui/cn";
import { PinIcon } from "@/ui/icons";

import type { AskControls } from "../layoutH/rows";
import { Enlarged } from "./Enlarged";
import { wallTiles } from "./model";
import { Tile } from "./Tile";

/** The drag's payload: a session id, from a sidebar row. */
export const DRAG_TYPE = "application/x-bonfire-session";

const accepts = (e: DragEvent) => e.dataTransfer.types.includes(DRAG_TYPE);

/** Tiles per row by the wall's width (discussion 22, section 6): two at 840, three at 1200. */
function columnsFor(width: number): number {
  if (width < 640) return 1;
  if (width < 1100) return 2;
  if (width < 1560) return 3;
  return 4;
}

/** A tile's height: about 402 at 900 high, two rows to a screen, never under 320. */
function rowHeightFor(height: number): number {
  return Math.max(320, Math.min(402, Math.floor((height - 12 * 3) / 2)));
}

function useBox(ref: RefObject<HTMLElement | null>) {
  const [box, setBox] = useState({ width: 840, height: 860 });
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setBox({ width: el.clientWidth, height: el.clientHeight });
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return box;
}

/**
 * A wall (discussion 22, section 6): 「全部」 (no `project`) or one
 * project's, as a grid of tiles, with a last cell to drop a Leader on to
 * pin it. One tile can fill the wall (`enlarged`). `onHiddenAsks` says
 * how many tiles with a question are out of sight, for the tab's red dot.
 */
export function Wall({
  project,
  asks,
  pinned,
  enlarged,
  focused,
  onFocus,
  onEnlarge,
  onPin,
  onUnpin,
  onOpen,
  onHiddenAsks,
}: {
  project?: string;
  asks: AskControls;
  pinned: readonly string[];
  enlarged: string | undefined;
  focused: string | undefined;
  onFocus: (id: string) => void;
  onEnlarge: (id: string | undefined) => void;
  onPin: (id: string) => void;
  onUnpin: (id: string) => void;
  onOpen: (id: string) => void;
  onHiddenAsks: (count: number) => void;
}) {
  const hub = useHub();
  const scroller = useRef<HTMLDivElement>(null);
  const box = useBox(scroller);
  // What has shown stays shown while this wall is open (7.10); it is tidied the next time the tab opens.
  const [kept, setKept] = useState<ReadonlySet<string>>(new Set());
  const tiles = wallTiles(hub, pinned, project, kept);
  const shownKey = tiles.map((t) => t.id).join("\n");
  // Remembered during render (React's "storing information from previous renders"), not in an effect.
  const fresh = tiles.filter((t) => !kept.has(t.id));
  if (fresh.length) setKept(new Set([...kept, ...fresh.map((t) => t.id)]));
  const big = sessionById(hub, enlarged);
  const [dropping, setDropping] = useState(false);
  const pins = new Set(pinned);

  // Which tiles with a question are out of sight: the tab's dot lights only then (section 6).
  const asking = tiles.filter((t) => asks.askOf(t)).map((t) => t.id);
  const [seen, setSeen] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    const root = scroller.current;
    if (!root || big) return;
    const observer = new IntersectionObserver(
      (entries) =>
        setSeen((was) => {
          const next = new Set(was);
          for (const e of entries) {
            const id = (e.target as HTMLElement).dataset.tile ?? "";
            if (e.intersectionRatio > 0.5) next.add(id);
            else next.delete(id);
          }
          return next;
        }),
      { root, threshold: [0, 0.5, 1] },
    );
    for (const id of shownKey.split("\n")) {
      const el = id ? root.querySelector(`[data-tile="${CSS.escape(id)}"]`) : null;
      if (el) observer.observe(el);
    }
    return () => observer.disconnect();
  }, [shownKey, big]);
  const hidden = big ? asking.filter((id) => id !== big.id).length : asking.filter((id) => !seen.has(id)).length;
  useEffect(() => onHiddenAsks(hidden), [hidden, onHiddenAsks]);

  const dropProps = {
    onDragOver: (e: DragEvent) => {
      if (!accepts(e)) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
      setDropping(true);
    },
    onDragLeave: (e: DragEvent) => {
      if (e.currentTarget === e.target) setDropping(false);
    },
    onDrop: (e: DragEvent) => {
      setDropping(false);
      const id = e.dataTransfer.getData(DRAG_TYPE);
      if (!id) return;
      e.preventDefault();
      onPin(id);
    },
  };

  if (big) {
    return (
      <div className="h-full min-h-0 p-3">
        <Enlarged
          key={big.id}
          session={big}
          pinned={pins.has(big.id)}
          onRestore={() => onEnlarge(undefined)}
          onTogglePin={() => (pins.has(big.id) ? onUnpin(big.id) : onPin(big.id))}
          onOpen={onOpen}
        />
      </div>
    );
  }

  const cols = columnsFor(box.width);
  return (
    <div ref={scroller} className="h-full min-h-0 overflow-y-auto" {...dropProps}>
      <div
        className="grid gap-3 p-3"
        style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`, gridAutoRows: `${rowHeightFor(box.height)}px` }}
      >
        {tiles.map((t) => (
          <div key={t.id} data-tile={t.id} onFocusCapture={() => onFocus(t.id)} className="min-h-0 min-w-0">
            <Tile session={t} ask={asks.askOf(t)} focused={focused === t.id} pinned={pins.has(t.id)} onEnlarge={() => onEnlarge(t.id)} onUnpin={() => onUnpin(t.id)} />
          </div>
        ))}
        <div
          data-drop=""
          className={cn(
            "flex min-h-0 flex-col items-center justify-center gap-2 rounded-lg border border-dashed px-6 text-center transition-colors duration-fast",
            dropping ? "border-focus bg-selected" : "border-border",
          )}
        >
          <PinIcon aria-hidden className="size-5 text-secondary" />
          <p className="text-row text-text">{tiles.length ? "拖一个 Leader 到这里钉住" : project ? `${project} 现在没有在跑的 Leader` : "现在没有在跑、要你回答或做完没看的 Leader"}</p>
          <p className="text-xs text-secondary">{tiles.length ? "钉住的做完了也留在墙上" : "从左边拖一个 Leader 过来钉住，或者在侧栏里点开它"}</p>
        </div>
      </div>
    </div>
  );
}
