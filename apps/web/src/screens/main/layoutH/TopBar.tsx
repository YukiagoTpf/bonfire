import { useCallback, useLayoutEffect, useRef, type KeyboardEvent as ReactKeyboardEvent } from "react";

import { NAMES } from "@/model/names";
import { cn } from "@/ui/cn";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, AskKeeperIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ShellMorph, useShellProgress } from "@/ui/ShellPager";

import { AGENTS_PAGE } from "./names";
import "./topBar.css";
import { capsuleTapAction, capsuleThumbFrame } from "./topBarLogic";

/** The pages of layout H's strip, in order: the Fire Keeper, then the home. */
export const FIRE_KEEPER_PAGE = 0;
export const HOME_PAGE = 1;
export const PAGE_LABELS = [NAMES.superAgent, AGENTS_PAGE] as const;

/**
 * Layout H's shared bar over its two pages (docs/layout.md 12.3):
 * - No left sidebar button; a balancing spacer keeps the middle capsule centered.
 * - Middle capsule: round Fire Keeper avatar on the left, 「Agents」 (with its
 *   waiting red dot) on the right, thumb sliding smoothly with the finger.
 *   Tapping the avatar while already on Fire Keeper opens the sidebar; a
 *   dedicated screen-reader 「打开侧边栏」 action sits on the capsule.
 * - Right button morphs from 「新建会话」 to 「派活」 as the pages move.
 */
export function TopBar({
  page,
  onPage,
  onSidebar,
  onNewChat,
  onDispatch,
  homeDot,
  short: _short,
  sidebarOpen = false,
  edge = false,
}: {
  page: number;
  onPage: (page: number) => void;
  /** None when the sidebar is always visible. */
  onSidebar?: () => void;
  onNewChat: () => void;
  onDispatch: () => void;
  /** Something on the home page waits for an answer: a red dot on 「Agents」. */
  homeDot: boolean;
  short?: boolean;
  sidebarOpen?: boolean;
  /** The page under it has scrolled: a hairline shows where the bar ends (useScrollEdge). */
  edge?: boolean;
}) {
  const hasSidebar = Boolean(onSidebar);

  const handleCapsuleSelect = (tappedPage: number) => {
    const action = capsuleTapAction({
      currentPage: page,
      tappedPage,
      hasSidebar,
      sidebarOpen,
    });
    if (action === "open-sidebar") onSidebar?.();
    else if (action === "go-fire-keeper") onPage(FIRE_KEEPER_PAGE);
    else onPage(HOME_PAGE);
  };

  return (
    // The page's own colour: at rest the bar and the page read as one surface.
    <header
      data-top-bar=""
      className={cn(
        "shrink-0 border-b bg-bg px-2 transition-colors duration-fast ease-out",
        edge ? "border-border" : "border-transparent",
      )}
    >
      <div className="flex h-11 items-center justify-between gap-2">
        {/* Balances the right action button so the middle capsule stays centered. */}
        <span aria-hidden className="size-ctl-md shrink-0" />
        <div className="flex min-w-0 flex-1 justify-center">
          <TopBarCapsule
            page={page}
            homeDot={homeDot}
            hasSidebar={hasSidebar}
            sidebarOpen={sidebarOpen}
            onSelect={handleCapsuleSelect}
            onSidebar={onSidebar}
          />
        </div>
        <ShellMorph
          value={page}
          items={[
            <IconButton
              key="new"
              icon={AddIcon}
              label={`跟 ${NAMES.superAgent} 新建会话`}
              insetFocus
              onClick={onNewChat}
            />,
            <IconButton
              key="dispatch"
              icon={AskKeeperIcon}
              label="派活给一个 Smith"
              insetFocus
              onClick={onDispatch}
            />,
          ]}
        />
      </div>
    </header>
  );
}

/**
 * The F28 capsule switch: left a round Fire Keeper avatar, right 「Agents」 +
 * waiting red dot, with a finger-following sliding thumb and an accessible
 * 「打开侧边栏」 control.
 */
function TopBarCapsule({
  page,
  homeDot,
  hasSidebar,
  sidebarOpen,
  onSelect,
  onSidebar,
}: {
  page: number;
  homeDot: boolean;
  hasSidebar: boolean;
  sidebarOpen: boolean;
  onSelect: (index: number) => void;
  onSidebar?: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const thumb = useRef<HTMLSpanElement>(null);
  const tab0 = useRef<HTMLButtonElement>(null);
  const tab1 = useRef<HTMLButtonElement>(null);
  const latestProgress = useRef(page);

  const placeThumb = useCallback((p: number, animate: boolean) => {
    latestProgress.current = p;
    const pill = thumb.current;
    const left = tab0.current;
    const right = tab1.current;
    if (!pill || !left || !right) return;
    const frame = capsuleThumbFrame(p, left.offsetLeft, left.offsetWidth, right.offsetLeft, right.offsetWidth);
    pill.style.transition = animate ? "" : "none";
    pill.style.transform = `translateX(${frame.x}px)`;
    pill.style.width = `${frame.width}px`;
  }, []);

  useShellProgress((p, animate) => {
    placeThumb(p, animate);
  });

  useLayoutEffect(() => {
    placeThumb(latestProgress.current, false);
    const el = list.current;
    const right = tab1.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => placeThumb(latestProgress.current, false));
    observer.observe(el);
    if (right) observer.observe(right);
    return () => observer.disconnect();
  }, [placeThumb]);

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const by = event.key === "ArrowRight" ? 1 : event.key === "ArrowLeft" ? -1 : 0;
    if (!by) return;
    event.preventDefault();
    const next = Math.min(1, Math.max(0, page + by));
    if (next !== page) onSelect(next);
    (next === 0 ? tab0.current : tab1.current)?.focus();
  };

  const fkSelected = page === FIRE_KEEPER_PAGE;
  const agentsSelected = page === HOME_PAGE;
  const fkLabel = fkSelected && hasSidebar ? `${NAMES.superAgent}，当前页，再点打开侧边栏` : NAMES.superAgent;
  const agentsLabel = homeDot ? `${AGENTS_PAGE}，有事要你回答` : AGENTS_PAGE;

  return (
    <div className="relative inline-flex items-center">
      <div
        ref={list}
        role="tablist"
        aria-label={`切换 ${NAMES.superAgent} 和 ${AGENTS_PAGE}`}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        className="relative inline-flex items-center rounded-full bg-surface-sunken p-0.5 outline-none"
      >
        <span
          ref={thumb}
          aria-hidden
          className="pointer-events-none absolute inset-y-0.5 left-0 rounded-full bg-surface shadow-thumb transition-all duration-slow ease-spring dark:bg-surface-raised"
        />
        <button
          ref={tab0}
          type="button"
          role="tab"
          aria-selected={fkSelected}
          tabIndex={fkSelected ? 0 : -1}
          aria-label={fkLabel}
          onClick={() => onSelect(FIRE_KEEPER_PAGE)}
          className={cn(
            "relative z-10 inline-flex size-ctl-sm shrink-0 cursor-pointer items-center justify-center rounded-full transition-opacity duration-fast outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
            fkSelected ? "text-text" : "opacity-80 hover:opacity-100 active:opacity-90",
          )}
        >
          <FireKeeperAvatar size="capsule" />
        </button>
        <button
          ref={tab1}
          type="button"
          role="tab"
          aria-selected={agentsSelected}
          tabIndex={agentsSelected ? 0 : -1}
          aria-label={agentsLabel}
          onClick={() => onSelect(HOME_PAGE)}
          className={cn(
            "relative z-10 inline-flex h-ctl-sm shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-full px-3 text-sm whitespace-nowrap transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
            agentsSelected ? "font-medium text-text" : "text-secondary hover:text-text active:text-text",
          )}
        >
          <span>{AGENTS_PAGE}</span>
          {homeDot ? (
            <span
              aria-hidden
              data-agents-dot=""
              className="size-1.5 shrink-0 rounded-full bg-waiting transition duration-slow ease-spring starting:scale-0 starting:opacity-0"
            />
          ) : null}
        </button>
      </div>
      {onSidebar ? (
        <button
          type="button"
          aria-expanded={sidebarOpen}
          onClick={onSidebar}
          className="sr-only focus:not-sr-only focus:absolute focus:top-full focus:left-1/2 focus:z-20 focus:mt-1 focus:-translate-x-1/2 focus:rounded-full focus:border focus:border-border focus:bg-surface focus:px-3 focus:py-1.5 focus:text-xs focus:whitespace-nowrap focus:text-text focus:shadow-card focus:outline-2 focus:outline-focus"
        >
          打开侧边栏
        </button>
      ) : null}
    </div>
  );
}
