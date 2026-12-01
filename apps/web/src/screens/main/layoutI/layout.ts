// A repo's tabs and panes in layout I (docs/layout.md 12.5): pure, so the
// split rules are tested on their own (layout.test.ts).

import type { Repo } from "./model";

/** The primary Smith's tab; additional Smiths in a multi-machine canonical project use `smith:<sessionId>`. */
export const SMITH_TAB = "smith";
/** Fixed 「项目」 tab on canonical projects when hub supports `ledger` (docs/layout.md §12.7). */
export const PROJECT_TAB = "project";

export const smithTabId = (sessionId: string) => `smith:${sessionId}`;
export const isSmithTab = (key: string) => key === SMITH_TAB || key.startsWith("smith:");
export const isPinnedTab = (key: string) => key === PROJECT_TAB || isSmithTab(key);

/** Which tab opens first in a workspace: Smith when one runs, else 「项目」 (ledger) or first solo session. */
export function defaultTabOf(repo: Repo, hasLedger = false): string {
  if (repo.isSolo) return repo.solo[0]?.id ?? repo.leaders[0]?.id ?? SMITH_TAB;
  if (hasLedger) {
    const smithCount = repo.smiths ? repo.smiths.length : repo.smith ? 1 : 0;
    return smithCount > 0 ? SMITH_TAB : PROJECT_TAB;
  }
  return SMITH_TAB;
}

export function smithTabOf(repo: Repo, sessionId: string): string {
  const smiths = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
  const idx = smiths.findIndex((s) => s.id === sessionId);
  return idx <= 0 ? SMITH_TAB : smithTabId(sessionId);
}

export interface PaneAt {
  col: number;
  row: number;
}

/**
 * How one repo's main area is laid out, kept per repo while the page is
 * open (in memory; nothing is saved).
 */
export interface RepoLayout {
  /** Sessions opened as tabs besides the Leaders (a solo session). */
  opened: string[];
  /** Tabs the user closed; the Leader keeps running. Reopened from the Smith's tab. */
  closed: string[];
  /** Columns of panes, each pane one tab: at most 2 columns of at most 2 panes (2×2). */
  grid: string[][];
  focus: PaneAt;
  /** A Leader's Worker open in its read-only split. */
  worker: Record<string, string | undefined>;
  /** The focus is in that Worker split, not the Leader's conversation (the inspector follows it). */
  workerFocused: boolean;
  /** Leaders whose Worker strip is folded. */
  folded: string[];
  /** The focused pane fills the main area. */
  zoomed: boolean;
}

export const MAX_COLUMNS = 2;
export const MAX_ROWS = 2;

export function initialLayout(firstTab = SMITH_TAB): RepoLayout {
  return { opened: [], closed: [], grid: [[firstTab]], focus: { col: 0, row: 0 }, worker: {}, workerFocused: false, folded: [], zoomed: false };
}

/**
 * The repo's tabs in order:
 * - Canonical project (`hasLedger && !repo.isSolo`): Smith tab(s), fixed 「项目」 tab, Leaders,
 *   opened solo sessions. With no Smith running the Smith tab stays: there it is started
 *   (dispatch) or the last one read and resumed (docs/layout.md §12.5, §12.7).
 * - 「独行」 bucket (`repo.isSolo`): its solo & leader sessions.
 * - Legacy hub: Smith, Leaders, opened solo sessions.
 */
export function tabsOf(layout: RepoLayout, repo: Repo, hasLedger = false): string[] {
  const leaders = repo.leaders.map((l) => l.id).filter((id) => !layout.closed.includes(id));
  if (repo.isSolo) {
    const allSolo = repo.solo.map((s) => s.id).filter((id) => !layout.closed.includes(id));
    return [...allSolo, ...leaders];
  }
  const others = layout.opened.filter((id) => !leaders.includes(id) && !layout.closed.includes(id) && repo.solo.some((s) => s.id === id));
  if (hasLedger) {
    const smiths = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
    const smithTabs = smiths.length > 0 ? smiths.map((s, i) => (i === 0 ? SMITH_TAB : smithTabId(s.id))) : [SMITH_TAB];
    return [...smithTabs, PROJECT_TAB, ...leaders, ...others];
  }
  return [SMITH_TAB, ...leaders, ...others];
}

export function paneAt(layout: RepoLayout, at: PaneAt): string | undefined {
  return layout.grid[at.col]?.[at.row];
}

export function focusedTab(layout: RepoLayout): string {
  return paneAt(layout, layout.focus) ?? SMITH_TAB;
}

export function findPane(layout: RepoLayout, key: string): PaneAt | undefined {
  for (const [col, column] of layout.grid.entries()) {
    const row = column.indexOf(key);
    if (row >= 0) return { col, row };
  }
  return undefined;
}

export function paneCount(layout: RepoLayout): number {
  return layout.grid.reduce((n, c) => n + c.length, 0);
}

function reopen(layout: RepoLayout, key: string): Pick<RepoLayout, "opened" | "closed"> {
  if (isPinnedTab(key)) return { opened: layout.opened, closed: layout.closed };
  return { opened: layout.opened.includes(key) ? layout.opened : [...layout.opened, key], closed: layout.closed.filter((k) => k !== key) };
}

/** Show a tab: where it already shows, focus that pane; else put it in the focused pane. Reopens a closed tab. */
export function showTab(layout: RepoLayout, key: string): RepoLayout {
  const at = findPane(layout, key);
  if (at) return { ...layout, ...reopen(layout, key), focus: at, workerFocused: false };
  const grid = layout.grid.map((column, col) => column.map((k, row) => (col === layout.focus.col && row === layout.focus.row ? key : k)));
  return { ...layout, ...reopen(layout, key), grid, workerFocused: false };
}

/** Remove the pane at `at`; the last pane is never removed. Empty columns go. */
export function closePane(layout: RepoLayout, at: PaneAt): RepoLayout {
  if (paneCount(layout) <= 1) return layout;
  const grid = layout.grid.map((column, col) => (col === at.col ? column.filter((_, row) => row !== at.row) : column)).filter((c) => c.length > 0);
  const col = Math.min(at.col, grid.length - 1);
  const row = Math.min(at.col === col ? at.row : 0, (grid[col]?.length ?? 1) - 1);
  return { ...layout, grid, focus: { col, row }, zoomed: false, workerFocused: false };
}

/** Close a tab: the session keeps running. A pane showing it goes, or shows the fallback tab when it is the only one. */
export function closeTab(layout: RepoLayout, key: string, fallbackTab = SMITH_TAB): RepoLayout {
  if (isPinnedTab(key)) return layout;
  let next: RepoLayout = { ...layout, closed: layout.closed.includes(key) ? layout.closed : [...layout.closed, key], opened: layout.opened.filter((k) => k !== key) };
  for (let at = findPane(next, key); at; at = findPane(next, key)) {
    if (paneCount(next) > 1) next = closePane(next, at);
    else next = { ...next, grid: [[fallbackTab]], focus: { col: 0, row: 0 } };
  }
  return next;
}

/** Whether another pane fits: to the right (a second column) or under a column. */
export function canSplit(layout: RepoLayout, to: "right" | "down", col = layout.focus.col): boolean {
  if (to === "right") return layout.grid.length < MAX_COLUMNS || (layout.grid[MAX_COLUMNS - 1]?.length ?? 0) < MAX_ROWS;
  return (layout.grid[col]?.length ?? MAX_ROWS) < MAX_ROWS;
}

/**
 * Split with `key` (a tab dragged to an edge, or ⌘\): to the right adds a
 * second column, or when there is one, a pane under it; down adds a pane
 * under column `col`. A tab already showing moves. Null when it does not fit.
 */
export function splitWith(layout: RepoLayout, key: string, to: "right" | "down", col = layout.focus.col): RepoLayout | null {
  const from = findPane(layout, key);
  let base = layout;
  if (from) {
    // The only pane cannot split off itself; a pane that moves leaves its place first.
    if (paneCount(layout) <= 1) return null;
    base = closePane(layout, from);
    if (base.grid.length < layout.grid.length && from.col < col) col -= 1;
  }
  if (!canSplit(base, to, col)) return null;
  base = { ...base, ...reopen(base, key) };
  if (to === "right" && base.grid.length < MAX_COLUMNS) {
    return { ...base, grid: [...base.grid, [key]], focus: { col: base.grid.length, row: 0 }, zoomed: false, workerFocused: false };
  }
  const target = to === "right" ? MAX_COLUMNS - 1 : col;
  const grid = base.grid.map((column, c) => (c === target ? [...column, key] : column));
  return { ...base, grid, focus: { col: target, row: (grid[target]?.length ?? 1) - 1 }, zoomed: false, workerFocused: false };
}

/** Move the focus to the pane beside it, if there is one. */
export function moveFocus(layout: RepoLayout, to: "left" | "right" | "up" | "down"): RepoLayout {
  const { col, row } = layout.focus;
  let next = layout.focus;
  if (to === "left" && col > 0) next = { col: col - 1, row: Math.min(row, (layout.grid[col - 1]?.length ?? 1) - 1) };
  if (to === "right" && col < layout.grid.length - 1) next = { col: col + 1, row: Math.min(row, (layout.grid[col + 1]?.length ?? 1) - 1) };
  if (to === "up" && row > 0) next = { col, row: row - 1 };
  if (to === "down" && row < (layout.grid[col]?.length ?? 1) - 1) next = { col, row: row + 1 };
  return next === layout.focus ? layout : { ...layout, focus: next, workerFocused: false };
}
