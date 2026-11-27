import { AddIcon, AskKeeperIcon, NowIcon } from "@/ui/icons";
import { cn } from "@/ui/cn";
import { IconButton } from "@/ui/IconButton";
import { ShellMorph, ShellSegment } from "@/ui/ShellPager";
import { DECK_SHORTCUT_HINT } from "@/ui/SwipeDeck";

import { AGENTS_PAGE, H_NAMES } from "./names";

/** The pages of layout H's strip, in order: the Fire Keeper, then the home. */
export const FIRE_KEEPER_PAGE = 0;
export const HOME_PAGE = 1;
export const PAGE_LABELS = [H_NAMES.superAgent, AGENTS_PAGE] as const;

/**
 * Layout H's shared bar over its two pages (discussion 20): the avatar
 * that opens the sidebar on the left (none on a desktop, where the
 * sidebar stays); in the middle 「Fire Keeper | Agents」, its thumb following
 * the finger; on the right one button that turns from 「新建会话」 (11.8) into
 * 「派活」 as the pages move. One bar for both pages, so nothing overlaps
 * while they slide. ⌘J switches pages: named only in the hover label (8.11).
 */
export function TopBar({
  page,
  onPage,
  onSidebar,
  onNewChat,
  onDispatch,
  homeDot,
  short,
  sidebarOpen = false,
  edge = false,
}: {
  page: number;
  onPage: (page: number) => void;
  /** None: the sidebar is always there. */
  onSidebar?: () => void;
  onNewChat: () => void;
  onDispatch: () => void;
  /** Something on the home page waits for an answer: a red dot on 「Agents」. */
  homeDot: boolean;
  short: boolean;
  sidebarOpen?: boolean;
  /** The page under it has scrolled: a hairline shows where the bar ends (useScrollEdge). */
  edge?: boolean;
}) {
  return (
    // Large text on a phone (under 20 rem of it): the switch takes a line of its own under the buttons (3.5).
    // The page's own colour: at rest the bar and the page read as one surface.
    <header className={cn("@container shrink-0 border-b bg-bg px-2 transition-colors duration-base", short ? "py-1" : "py-2", edge ? "border-border" : "border-transparent")}>
      <div className="flex min-h-10 flex-wrap items-center gap-x-2 gap-y-1">
        {onSidebar ? (
          <IconButton icon={NowIcon} variant="secondary" shape="round" label="打开侧边栏：项目、电脑和管理" aria-expanded={sidebarOpen} onClick={onSidebar} />
        ) : (
          <span className="w-2" />
        )}
        <div className="flex min-w-0 flex-1 justify-center @max-xs:order-last @max-xs:basis-full">
          <div className="w-full max-w-60 @max-xs:max-w-none">
            <ShellSegment
              label={`切换 ${H_NAMES.superAgent} 和 ${AGENTS_PAGE}（${DECK_SHORTCUT_HINT}）`}
              value={page}
              onSelect={onPage}
              items={[{ label: PAGE_LABELS[0] }, { label: PAGE_LABELS[1], dot: homeDot, dotLabel: "有事要你回答" }]}
            />
          </div>
        </div>
        <span className="ml-auto">
          <ShellMorph
            value={page}
            items={[
              <IconButton key="new" icon={AddIcon} label={`跟 ${H_NAMES.superAgent} 新建会话`} onClick={onNewChat} />,
              <IconButton key="dispatch" icon={AskKeeperIcon} label="派活给一个 Smith" onClick={onDispatch} />,
            ]}
          />
        </span>
      </div>
    </header>
  );
}
