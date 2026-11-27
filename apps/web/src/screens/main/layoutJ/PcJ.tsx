import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type RefObject } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import { BonfireMark } from "@/ui/BonfireMark";
import { cn } from "@/ui/cn";
import { AddIcon, CloseIcon, MoreIcon, SidebarIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/ui/Menu";
import { Tooltip } from "@/ui/Tooltip";

import { FireKeeperPage } from "../layoutH/FireKeeperPage";
import { H_NAMES } from "../layoutH/names";
import { asking, useAsks } from "../layoutH/useAsks";
import { ConnectionLine } from "../parts";
import { CTL, CTL_HINT, inOverlay, MOD, MOD_HINT, typing } from "./keys";
import { wallTiles } from "./model";
import { Review } from "./Review";
import { Sidebar } from "./Sidebar";
import { Wall } from "./Wall";

/**
 * Whether the wall would be too narrow beside a docked Fire Keeper: less
 * than 26 rem left once the sidebar (15 rem) and the column (22.5 rem)
 * are taken, as with 200% text.
 */
function useSqueezed(root: RefObject<HTMLDivElement | null>, sidebar: boolean): boolean {
  const [squeezed, setSqueezed] = useState(false);
  useLayoutEffect(() => {
    const el = root.current;
    if (!el) return;
    const measure = () => {
      const rem = Number.parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
      setSqueezed(el.clientWidth - (sidebar ? 15 : 0) * rem - 22.5 * rem < 26 * rem);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [root, sidebar]);
  return squeezed;
}

/** A tab is a view (discussion 22, section 6): the wall of everything, one repo's wall, or the review. */
type TabKey = "all" | "review" | `repo:${string}`;

const repoOf = (key: TabKey): string | undefined => (key.startsWith("repo:") ? key.slice(5) : undefined);

function tabLabel(key: TabKey): string {
  if (key === "all") return "全部";
  if (key === "review") return "改动";
  return repoOf(key) ?? "";
}

/**
 * Layout J on a desktop (discussion 22, 方案二「监看墙」): the sidebar
 * (240: search, then computer → repo → Smith and Leaders), the main area
 * with its tabs (「全部」, one per repo, 改动, ＋), and the Fire Keeper
 * docked on the right (360, ⌘J folds it; its 「⋯」 lets it fill the main
 * area). 「全部」 is a wall of tiles: every Leader that works, asks or
 * finished unseen, across repos, plus what the user pinned by dragging
 * it from the sidebar. A tile can fill the wall; a Smith or a Leader
 * opened from the sidebar fills it at once. No inspector: team, changes
 * and ledger are in the enlarged tile's 「⋯」, or the 改动 tab.
 */
export function PcJ({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const asks = useAsks({ announce: true });
  const given = sessionById(hub, initialSession);
  const [tabs, setTabs] = useState<TabKey[]>(["all", "review"]);
  const [active, setActive] = useState<TabKey>("all");
  const [enlarged, setEnlarged] = useState<Partial<Record<TabKey, string>>>(given && given.role !== "super" ? { all: given.id } : {});
  const [pinned, setPinned] = useState<string[]>([]);
  const [keeper, setKeeper] = useState<"open" | "closed" | "full">("open");
  const [sidebar, setSidebar] = useState(true);
  const [focused, setFocused] = useState<string | undefined>();
  const [hiddenAsks, setHiddenAsks] = useState(0);
  const [newChat, setNewChat] = useState(false);
  const search = useRef<HTMLInputElement>(null);
  const main = useRef<HTMLDivElement>(null);
  const root = useRef<HTMLDivElement>(null);
  const squeezed = useSqueezed(root, sidebar);
  const lastJump = useRef<string | undefined>(undefined);

  // With large text the docked column would leave the wall a sliver: open, it takes the main area instead.
  const shown = keeper === "open" && squeezed ? "full" : keeper;
  /** Something on the wall was asked for: the Fire Keeper moves aside (back to its column, or folded when there is no room). */
  const showWall = () => {
    if (shown === "full") setKeeper(squeezed ? "closed" : "open");
  };
  const activeRepo = repoOf(active);
  const big = enlarged[active];

  const openRepo = (project: string) => {
    const key: TabKey = `repo:${project}`;
    setTabs((was) => (was.includes(key) ? was : [...was.filter((k) => k !== "review"), key, ...(was.includes("review") ? (["review"] as const) : [])]));
    setActive(key);
    showWall();
  };

  /** A session fills the wall: in its repo's tab when that one shows, else in 「全部」. The Fire Keeper opens on the right. */
  const open = (id: string) => {
    const s = sessionById(hub, id);
    if (!s) return;
    if (s.role === "super") {
      if (keeper === "closed") setKeeper("open");
      return;
    }
    const target: TabKey = activeRepo === s.project ? active : "all";
    setActive(target);
    setEnlarged((was) => ({ ...was, [target]: id }));
    showWall();
  };

  const closeTab = (key: TabKey) => {
    const at = tabs.indexOf(key);
    const next = tabs.filter((k) => k !== key);
    setTabs(next);
    if (active === key) setActive(next[Math.max(0, at - 1)] ?? "all");
  };

  const pin = (id: string) => {
    setPinned((was) => (was.includes(id) ? was : [...was, id]));
    if (active === "review") setActive("all");
  };
  const unpin = (id: string) => setPinned((was) => was.filter((x) => x !== id));

  const focusTile = (id: string, answer = false) =>
    requestAnimationFrame(() => {
      const tile = main.current?.querySelector<HTMLElement>(`[data-tile="${CSS.escape(id)}"]`);
      const target = (answer ? tile?.querySelector<HTMLElement>("[data-answer]") : null) ?? tile?.querySelector<HTMLElement>("[data-tile-title]");
      target?.focus();
      tile?.scrollIntoView({ block: "nearest" });
    });

  const enlarge = (id: string | undefined) => {
    const was = enlarged[active];
    setEnlarged((now) => ({ ...now, [active]: id }));
    if (id) setFocused(id);
    else if (was) focusTile(was);
  };

  /** ⌃⌥ + an arrow: the nearest tile that way. */
  const moveFocus = (dx: number, dy: number) => {
    const all = [...(main.current?.querySelectorAll<HTMLElement>("[data-tile]") ?? [])];
    if (!all.length) return;
    const from = all.find((el) => el.dataset.tile === focused) ?? all[0];
    if (!from) return;
    const a = from.getBoundingClientRect();
    let best: HTMLElement | undefined;
    let bestScore = Infinity;
    for (const el of all) {
      if (el === from) continue;
      const b = el.getBoundingClientRect();
      const ddx = b.left + b.width / 2 - (a.left + a.width / 2);
      const ddy = b.top + b.height / 2 - (a.top + a.height / 2);
      if ((dx && Math.sign(ddx) !== dx) || (dy && Math.sign(ddy) !== dy)) continue;
      if ((dx && Math.abs(ddx) < 4) || (dy && Math.abs(ddy) < 4)) continue;
      const score = dx ? Math.abs(ddx) + Math.abs(ddy) * 2 : Math.abs(ddy) + Math.abs(ddx) * 2;
      if (score < bestScore) {
        bestScore = score;
        best = el;
      }
    }
    const id = (best ?? (focused ? undefined : from))?.dataset.tile;
    if (id) {
      setFocused(id);
      focusTile(id);
    }
  };

  /** ⌃O: the next thing that asks, the longest waiting first. On 「全部」 its tile's answer takes focus; otherwise it fills the wall. */
  const nextAsk = () => {
    const list = asking(hub);
    if (!list.length) return;
    const at = list.findIndex((s) => s.id === lastJump.current);
    const s = list[(at + 1) % list.length];
    if (!s) return;
    lastJump.current = s.id;
    showWall();
    if (wallTiles(hub, pinned).some((t) => t.id === s.id)) {
      setActive("all");
      setEnlarged((was) => ({ ...was, all: undefined }));
      setFocused(s.id);
      focusTile(s.id, true);
    } else {
      open(s.id);
      // Filling the wall: its pending card, else the input, takes the focus.
      requestAnimationFrame(() =>
        requestAnimationFrame(() => {
          const filled = main.current?.querySelector<HTMLElement>("[data-enlarged]");
          const card = filled?.querySelector<HTMLElement>("[data-pending-card] button");
          (card ?? filled?.querySelector<HTMLElement>("textarea"))?.focus();
          card?.scrollIntoView({ block: "nearest" });
        }),
      );
    }
  };

  const onKey = useEffectEvent((event: KeyboardEvent) => {
    if (event.defaultPrevented || event.isComposing || inOverlay(event.target)) return;
    const mod = MOD(event) && !event.altKey;
    const key = event.key.toLowerCase();
    if (mod && !event.shiftKey && key === "j") {
      event.preventDefault();
      setKeeper((k) => (k === "open" ? "closed" : "open"));
      return;
    }
    if (mod && !event.shiftKey && key === "k") {
      event.preventDefault();
      if (!sidebar) setSidebar(true);
      requestAnimationFrame(() => search.current?.focus());
      return;
    }
    if (mod && !event.shiftKey && key === "b") {
      event.preventDefault();
      setSidebar((v) => !v);
      return;
    }
    if (mod && event.shiftKey && event.key === "Enter") {
      event.preventDefault();
      if (big) enlarge(undefined);
      else if (focused && active !== "review") enlarge(focused);
      return;
    }
    if (event.ctrlKey && event.altKey && !event.metaKey && event.key.startsWith("Arrow")) {
      if (big || active === "review") return;
      event.preventDefault();
      const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[event.key] ?? [0, 0];
      moveFocus(d[0] ?? 0, d[1] ?? 0);
      return;
    }
    if (CTL(event)) {
      const digit = /^Digit([1-9])$/u.exec(event.code);
      if (digit && !event.shiftKey) {
        const tab = tabs[Number(digit[1]) - 1];
        if (tab) {
          event.preventDefault();
          setActive(tab);
        }
        return;
      }
      if (event.code === "BracketLeft" || event.code === "BracketRight") {
        event.preventDefault();
        const by = event.code === "BracketLeft" ? -1 : 1;
        if (event.shiftKey) {
          const projects = hub.projects.map((p) => p.id);
          if (!projects.length) return;
          const at = activeRepo ? projects.indexOf(activeRepo) : by > 0 ? -1 : 0;
          const next = projects[(at + by + projects.length) % projects.length];
          if (next) openRepo(next);
        } else {
          const at = tabs.indexOf(active);
          const next = tabs[(at + by + tabs.length) % tabs.length];
          if (next) setActive(next);
        }
        return;
      }
      if (event.code === "KeyO" && !event.shiftKey) {
        event.preventDefault();
        nextAsk();
        return;
      }
    }
    if (event.key === "Escape" && big && !typing(event.target) && !event.ctrlKey && !event.metaKey && !event.altKey) {
      event.preventDefault();
      enlarge(undefined);
    }
  });
  useEffect(() => {
    const listener = (event: KeyboardEvent) => onKey(event);
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, []);

  const asksOn = (project?: string) => wallTiles(hub, pinned, project).some((t) => asks.askOf(t));
  const dotFor = (key: TabKey): boolean => {
    if (key === "review") return false;
    if (key === active) return hiddenAsks > 0;
    return asksOn(repoOf(key));
  };
  const closedTabs = hub.projects.filter((p) => !tabs.includes(`repo:${p.id}`));

  return (
    <div ref={root} className="flex h-dvh min-h-0 bg-bg">
      {sidebar ? (
        <Sidebar
          searchRef={search}
          current={big}
          repoTab={activeRepo}
          onOpen={(id) => {
            open(id);
            setFocused(id);
          }}
          onRepo={openRepo}
        />
      ) : null}

      <div ref={main} hidden={shown === "full"} className="flex min-w-0 flex-1 flex-col">
        <div className="flex h-10 shrink-0 items-center gap-1 border-b border-border bg-surface px-2">
          {sidebar ? null : <IconButton icon={SidebarIcon} size="sm" label="展开侧栏" hint={`${MOD_HINT}B`} onClick={() => setSidebar(true)} />}
          <div role="tablist" aria-label="视图" className="flex min-w-0 items-center gap-0.5 overflow-x-auto">
            {tabs.map((key, i) => {
              const on = key === active;
              const dot = dotFor(key);
              return (
                <div key={key} className={cn("flex h-8 shrink-0 items-center rounded-md", on ? "bg-selected" : "hover:bg-hover")}>
                  <Tooltip label={i < 9 ? `${tabLabel(key)}（${CTL_HINT}${i + 1}）` : tabLabel(key)}>
                    <button
                      type="button"
                      role="tab"
                      id={`j-tab-${key}`}
                      aria-selected={on}
                      aria-controls="j-panel"
                      aria-label={`${tabLabel(key)}${dot ? "，有要你回答的事不在眼前" : ""}`}
                      onClick={() => setActive(key)}
                      className={cn(
                        "flex h-8 max-w-40 cursor-pointer items-center gap-1.5 rounded-md outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                        key === "all" ? "px-3" : "pr-1 pl-3",
                        // Not merged with the size: tailwind-merge would take text-row for a colour.
                        on ? "text-text" : "text-secondary",
                      )}
                    >
                      <span className="min-w-0 truncate text-row">{tabLabel(key)}</span>
                      {dot ? <span aria-hidden className="size-2 shrink-0 rounded-full bg-waiting" /> : null}
                    </button>
                  </Tooltip>
                  {key === "all" ? null : <IconButton icon={CloseIcon} size="sm" label={`关掉「${tabLabel(key)}」标签页`} onClick={() => closeTab(key)} />}
                </div>
              );
            })}
          </div>
          <Menu align="start" trigger={<IconButton icon={AddIcon} size="sm" label="加一个标签页" noTooltip />}>
            {closedTabs.length ? <MenuLabel>仓库</MenuLabel> : null}
            {closedTabs.map((p) => (
              <MenuItem key={p.id} onSelect={() => openRepo(p.id)}>
                {p.name}
              </MenuItem>
            ))}
            {tabs.includes("review") ? null : (
              <>
                {closedTabs.length ? <MenuSeparator /> : null}
                <MenuItem
                  onSelect={() => {
                    setTabs((was) => [...was, "review"]);
                    setActive("review");
                  }}
                >
                  改动
                </MenuItem>
              </>
            )}
            {!closedTabs.length && tabs.includes("review") ? <MenuLabel>标签页都开着了</MenuLabel> : null}
          </Menu>
          <span className="min-w-0 flex-1" />
          {keeper === "closed" ? (
            <Tooltip label={`展开 ${H_NAMES.superAgent}（${MOD_HINT}J）`}>
              <button
                type="button"
                onClick={() => setKeeper("open")}
                aria-label={`展开 ${H_NAMES.superAgent}`}
                className="flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-row text-text outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
              >
                <BonfireMark size="sm" />
                {H_NAMES.superAgent}
              </button>
            </Tooltip>
          ) : null}
        </div>
        <ConnectionLine />
        <div id="j-panel" role="tabpanel" aria-labelledby={`j-tab-${active}`} className="min-h-0 flex-1">
          {active === "review" ? (
            <Review onOpen={open} />
          ) : (
            <Wall
              key={active}
              project={activeRepo}
              asks={asks}
              pinned={pinned}
              enlarged={big}
              focused={focused}
              onFocus={setFocused}
              onEnlarge={enlarge}
              onPin={pin}
              onUnpin={unpin}
              onOpen={open}
              onHiddenAsks={setHiddenAsks}
            />
          )}
        </div>
      </div>

      <aside
        aria-label={H_NAMES.superAgent}
        hidden={shown === "closed"}
        className={cn("flex min-h-0 flex-col border-l border-border bg-bg", shown === "full" ? "min-w-0 flex-1" : "w-90 shrink-0")}
      >
        <div className="flex h-10 shrink-0 items-center gap-2 border-b border-border bg-surface pr-1 pl-3">
          <BonfireMark size="sm" />
          <h2 className="min-w-0 flex-1 truncate text-row font-medium text-text">{H_NAMES.superAgent}</h2>
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" label={`${H_NAMES.superAgent} 的更多操作`} noTooltip />}>
            <MenuItem onSelect={() => setNewChat(true)}>新对话</MenuItem>
            {squeezed ? null : <MenuItem onSelect={() => setKeeper(keeper === "full" ? "open" : "full")}>{keeper === "full" ? "放回右边" : "铺满主区"}</MenuItem>}
            <MenuItem detail={`${MOD_HINT}J`} onSelect={() => setKeeper("closed")}>
              收起
            </MenuItem>
          </Menu>
        </div>
        <div className={cn("min-h-0 flex-1", shown === "full" && "mx-auto w-full max-w-3xl")}>
          <FireKeeperPage newChat={newChat} onDismissNewChat={() => setNewChat(false)} onOpen={open} />
        </div>
      </aside>
    </div>
  );
}
