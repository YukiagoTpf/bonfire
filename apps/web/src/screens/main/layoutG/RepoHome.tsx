import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { cn } from "@/ui/cn";
import { CountBadge } from "@/ui/CountBadge";
import { SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { StatusDot } from "@/ui/StatusDot";
import { DECK_SHORTCUT_HINT } from "@/ui/SwipeDeck";

import { AskKeeperSheet } from "../AskKeeperSheet";
import { ConnectionLine, NoSessions, type OpenSession } from "../parts";
import { elsewhere, type RepoPage } from "./model";
import { KeeperInput, RepoPageBody } from "./RepoPage";

const reducedMotion = () => typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * The phone's home, and the Fold's left half (19-pick G, agy note 1): one
 * page per Keeper, paged left and right; above, a strip of repo chips that
 * scrolls sideways, a fixed red 「别处 N 等你」 that jumps to the next repo
 * with something waiting, and the SuperAgent at the right end. A sideways
 * swipe here only pages repos: the SuperAgent is one tap away instead,
 * since with twelve repos it would be twelve swipes. The bottom input talks
 * to the Keeper of the page on screen.
 */
export function RepoHome({
  pages,
  current,
  onCurrent,
  selectedId,
  onOpen,
  onSuper,
  superOpen,
  showInput = true,
  lineInput = false,
  short,
}: {
  pages: RepoPage[];
  current: number;
  onCurrent: (index: number) => void;
  selectedId?: string;
  onOpen: OpenSession;
  onSuper: () => void;
  superOpen: boolean;
  /** Off where the Keeper's own conversation is on screen beside it (Fold), so it is not said twice (0.4). */
  showInput?: boolean;
  /** The input as one light line (Fold, beside a session's own input). */
  lineInput?: boolean;
  short: boolean;
}) {
  const pager = useRef<HTMLDivElement>(null);
  const [asking, setAsking] = useState(false);
  const at = useRef(current);
  useLayoutEffect(() => {
    at.current = current;
  }, [current]);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const page = pages[current];
  const other = elsewhere(pages, current);

  const goTo = (index: number) => {
    const element = pager.current;
    if (element) element.scrollTo({ left: index * element.clientWidth, behavior: reducedMotion() ? "auto" : "smooth" });
    onCurrent(index);
  };

  // Back on the page (from a session, a resize): the pager shows the current repo.
  useLayoutEffect(() => {
    const element = pager.current;
    if (!element) return;
    const place = () => {
      const left = at.current * element.clientWidth;
      if (Math.abs(element.scrollLeft - left) > 1) element.scrollLeft = left;
    };
    place();
    const observer = new ResizeObserver(place);
    observer.observe(element);
    return () => observer.disconnect();
    // When the width changes or the page is shown again, not on every turn of the page: that would fight the swipe.
  }, []);

  if (pages.length === 0) {
    return (
      <div className="flex h-full flex-col bg-bg">
        <Bar pages={pages} current={current} onPick={goTo} other={other} onSuper={onSuper} superOpen={superOpen} />
        <ConnectionLine />
        <div className="min-h-0 flex-1">
          <NoSessions onAskKeeper={() => setAsking(true)} />
        </div>
        <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={onOpen} />
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <Bar pages={pages} current={current} onPick={goTo} other={other} onSuper={onSuper} superOpen={superOpen} />
      <ConnectionLine />
      <div
        ref={pager}
        // The pager pages by itself; the SuperAgent deck around it must not take its swipes.
        data-swipe-ignore=""
        onScroll={(e) => {
          const element = e.currentTarget;
          const index = Math.round(element.scrollLeft / Math.max(1, element.clientWidth));
          if (index !== current && index >= 0 && index < pages.length) onCurrent(index);
        }}
        className="flex min-h-0 flex-1 snap-x snap-mandatory overflow-x-auto overflow-y-hidden overscroll-x-contain"
      >
        {pages.map((p, i) => (
          <section
            key={p.key}
            aria-label={`${p.project} Keeper 的页`}
            aria-roledescription="页"
            className="h-full w-full shrink-0 snap-start snap-always overflow-y-auto"
          >
            <RepoPageBody page={p} selectedId={selectedId} onOpen={onOpen} active={i === current} />
          </section>
        ))}
      </div>
      {page && showInput ? (
        <KeeperInput
          key={page.key}
          page={page}
          short={short}
          line={lineInput}
          draft={drafts[page.key] ?? ""}
          onDraft={(text) => setDrafts((d) => ({ ...d, [page.key]: text }))}
          onOpen={onOpen}
        />
      ) : null}
    </div>
  );
}

function Bar({
  pages,
  current,
  onPick,
  other,
  onSuper,
  superOpen,
}: {
  pages: RepoPage[];
  current: number;
  onPick: (index: number) => void;
  other: { count: number; next?: number };
  onSuper: () => void;
  superOpen: boolean;
}) {
  const strip = useRef<HTMLDivElement>(null);
  // The current chip stays in view as the pages turn.
  useEffect(() => {
    const chip = strip.current?.querySelector<HTMLElement>(`[data-chip="${current}"]`);
    chip?.scrollIntoView({ block: "nearest", inline: "nearest", behavior: reducedMotion() ? "auto" : "smooth" });
  }, [current]);
  const next = other.next !== undefined ? pages[other.next] : undefined;
  return (
    <header className="flex min-h-12 items-center gap-1 border-b border-border bg-surface py-1 pr-1 pl-2">
      <nav aria-label="仓库" className="min-w-0 flex-1">
        <div ref={strip} data-swipe-ignore="" className="flex items-center gap-1.5 overflow-x-auto py-1">
          {pages.map((p, i) => {
            const working = p.leaders.some((l) => l.attention === "working");
            const on = i === current;
            return (
              <button
                key={p.key}
                type="button"
                data-chip={i}
                aria-current={on ? "page" : undefined}
                aria-label={`${p.project}${p.where ? ` · ${p.where}` : ""}${p.waiting.length ? `，${p.waiting.length} 件等你` : working ? "，有 Leader 在跑" : ""}`}
                onClick={() => onPick(i)}
                className={cn(
                  "inline-flex h-8 max-w-44 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-3 text-sm outline-none transition-colors duration-fast focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:h-10",
                  on ? "border-border-strong bg-selected text-text" : "border-border bg-surface text-secondary hover:bg-hover",
                )}
              >
                <span className="min-w-0 truncate">{p.project}</span>
                {p.where ? <span className="shrink-0 text-xs text-secondary">· {p.where}</span> : null}
                {p.waiting.length ? <CountBadge count={p.waiting.length} label={`${p.waiting.length} 件等你`} /> : working ? <StatusDot tone="working" /> : null}
              </button>
            );
          })}
        </div>
      </nav>
      {other.count && other.next !== undefined ? (
        <button
          type="button"
          onClick={() => onPick(other.next ?? 0)}
          aria-label={`别的仓库还有 ${other.count} 件等你，跳到 ${next?.project ?? ""}`}
          className="inline-flex h-7 shrink-0 cursor-pointer items-center rounded-full bg-badge px-3 text-xs whitespace-nowrap text-on-badge outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus pointer-coarse:h-9"
        >
          别处 {other.count} 等你
        </button>
      ) : null}
      <IconButton icon={SuperAgentIcon} label={superOpen ? "收起 SuperAgent" : "打开 SuperAgent"} hint={DECK_SHORTCUT_HINT} onClick={onSuper} />
    </header>
  );
}
